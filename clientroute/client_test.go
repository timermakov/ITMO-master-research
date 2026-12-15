package clientroute

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/itmo-vkr/dwss/warmkit"
)

type fakeSource struct {
	instCh   chan map[string]warmkit.InstanceRecord
	mirrorCh chan warmkit.MirrorConfig
}

func newFakeSource() *fakeSource {
	return &fakeSource{
		instCh:   make(chan map[string]warmkit.InstanceRecord, 4),
		mirrorCh: make(chan warmkit.MirrorConfig, 4),
	}
}

func (f *fakeSource) WatchInstances(context.Context) (<-chan map[string]warmkit.InstanceRecord, error) {
	return f.instCh, nil
}

func (f *fakeSource) WatchMirror(context.Context) (<-chan warmkit.MirrorConfig, error) {
	return f.mirrorCh, nil
}

func (f *fakeSource) Close() error { return nil }

func addrOf(srv *httptest.Server) string {
	return strings.TrimPrefix(srv.URL, "http://")
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func newTestClient(t *testing.T, src *fakeSource, cfg Config) *Client {
	t.Helper()
	if cfg.ClientID == "" {
		cfg.ClientID = "t1"
	}
	c, err := NewClient(context.Background(), cfg, src)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestDoPrimaryAndShadow(t *testing.T) {
	shadowHit := make(chan string, 1)
	warmup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		shadowHit <- r.Header.Get(warmkit.HeaderShadow)
	}))
	defer warmup.Close()
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(warmup), State: warmkit.StateWarming, Role: "warmup"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{Enabled: true, Ratio: 1, ActiveInstanceID: "active-1", TargetInstanceID: "warmup-1"}
	waitFor(t, "topology sync", func() bool { return len(c.Instances()) == 2 })
	waitFor(t, "mirror sync", func() bool { return c.MirrorConfig().Ratio == 1 })

	status, _, err := c.Do(context.Background(), "/work?seed=42&samples=10")
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	select {
	case hdr := <-shadowHit:
		if hdr != warmkit.ShadowValue {
			t.Fatalf("shadow header = %q", hdr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shadow copy did not reach warmup instance")
	}
}

func TestNoShadowWhenDisabled(t *testing.T) {
	var shadowHits int64
	warmup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&shadowHits, 1)
	}))
	defer warmup.Close()
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(warmup), State: warmkit.StateWarming, Role: "warmup"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{Enabled: false, Ratio: 0, ActiveInstanceID: "active-1"}
	waitFor(t, "topology sync", func() bool { return len(c.Instances()) == 2 })

	if _, _, err := c.Do(context.Background(), "/work"); err != nil {
		t.Fatalf("Do: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := atomic.LoadInt64(&shadowHits); n != 0 {
		t.Fatalf("shadow hits = %d, want 0", n)
	}
}

func TestNoActiveInstance(t *testing.T) {
	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	_, _, err := c.Do(context.Background(), "/work")
	if !errors.Is(err, ErrNoActiveInstance) {
		t.Fatalf("err = %v, want ErrNoActiveInstance", err)
	}
}

func TestCachedTopologyWhenSourceDies(t *testing.T) {
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
	}
	waitFor(t, "topology sync", func() bool { return len(c.Instances()) == 1 })

	close(src.instCh)
	close(src.mirrorCh)
	waitFor(t, "watch shutdown", func() bool { return true })

	status, _, err := c.Do(context.Background(), "/work")
	if err != nil {
		t.Fatalf("Do with dead source: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
}

func TestFailoverToSecondInstance(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadAddr := addrOf(dead)
	dead.Close()
	alive := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer alive.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{MaxAttempts: 2, HTTPTimeout: time.Second})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: deadAddr, State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(alive), State: warmkit.StateReady, Role: "warmup"},
	}
	waitFor(t, "topology sync", func() bool { return len(c.Instances()) == 2 })

	status, _, err := c.Do(context.Background(), "/work")
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
}

func TestWaitReadyRequiresInitialSnapshots(t *testing.T) {
	src := newFakeSource()
	c := newTestClient(t, src, Config{})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.WaitReady(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("WaitReady before snapshots: %v", err)
	}

	src.instCh <- map[string]warmkit.InstanceRecord{}
	src.mirrorCh <- warmkit.MirrorConfig{}
	if err := c.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady after snapshots: %v", err)
	}
}

func TestShadowConcurrencyLimitDropsExcessCopies(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	warmup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}))
	defer warmup.Close()
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{ClientID: "limited", ShadowMaxInFlight: 1})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(warmup), State: warmkit.StateWarming, Role: "warmup"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{Enabled: true, Ratio: 1, ActiveInstanceID: "active-1", TargetInstanceID: "warmup-1"}
	if err := c.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	if _, _, err := c.Do(context.Background(), "/work"); err != nil {
		t.Fatalf("first Do: %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("first shadow request did not start")
	}
	if _, _, err := c.Do(context.Background(), "/work"); err != nil {
		t.Fatalf("second Do: %v", err)
	}
	close(release)
	c.shadowWG.Wait()
	snapshot := c.ShadowMetrics()
	if snapshot.Sent != 1 || snapshot.Dropped != 1 || snapshot.Errors != 0 {
		t.Fatalf("shadow metrics = %+v", snapshot)
	}

	rec := httptest.NewRecorder()
	c.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`clientroute_shadow_sent_total{client="limited"} 1`,
		`clientroute_shadow_dropped_total{client="limited"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}

func TestShadowErrorIncludesBadStatus(t *testing.T) {
	warmup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer warmup.Close()
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(warmup), State: warmkit.StateWarming, Role: "warmup"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{Enabled: true, Ratio: 1, ActiveInstanceID: "active-1", TargetInstanceID: "warmup-1"}
	waitFor(t, "mirror sync", func() bool { return c.MirrorConfig().Ratio == 1 })

	if _, _, err := c.Do(context.Background(), "/work"); err != nil {
		t.Fatalf("Do: %v", err)
	}
	waitFor(t, "shadow error", func() bool { return c.ShadowMetrics().Errors == 1 })
}

func TestMetricsHandler(t *testing.T) {
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{ClientID: "m1"})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
	}
	waitFor(t, "topology sync", func() bool { return len(c.Instances()) == 1 })

	if _, _, err := c.Do(context.Background(), "/work"); err != nil {
		t.Fatalf("Do: %v", err)
	}
	rec := httptest.NewRecorder()
	c.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`clientroute_requests_total{client="m1",result="ok"} 1`,
		`clientroute_request_duration_seconds_count{client="m1"} 1`,
		`clientroute_zk_connected{client="m1"} 0`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}

func TestShadowLimitUnderBurst(t *testing.T) {
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	warmup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
	}))
	defer warmup.Close()
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{ShadowMaxInFlight: 2})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
		"warmup-1": {Addr: addrOf(warmup), State: warmkit.StateWarming, Role: "warmup"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{Enabled: true, Ratio: 1, ActiveInstanceID: "active-1", TargetInstanceID: "warmup-1"}
	if err := c.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	baseline := runtime.NumGoroutine()
	for i := 0; i < 50; i++ {
		if _, _, err := c.Do(context.Background(), "/work"); err != nil {
			t.Fatalf("Do %d: %v", i, err)
		}
		if i < 2 {
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("shadow request did not start")
			}
		}
	}
	if got := runtime.NumGoroutine(); got > baseline+20 {
		t.Fatalf("goroutines = %d, baseline = %d, want at most %d", got, baseline, baseline+20)
	}
	snapshot := c.ShadowMetrics()
	if snapshot.Sent != 2 || snapshot.Dropped != 48 {
		t.Fatalf("shadow metrics = %+v, want sent=2 dropped=48", snapshot)
	}
	close(release)
	c.shadowWG.Wait()
}

func TestHTTPConnectionPoolSettings(t *testing.T) {
	for _, test := range []struct {
		name string
		cfg  Config
		want int
	}{
		{name: "default", cfg: Config{}, want: 64},
		{name: "configured", cfg: Config{HTTPMaxConnsPerHost: 7}, want: 7},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := newTestClient(t, newFakeSource(), test.cfg)
			transport, ok := c.http.Transport.(*http.Transport)
			if !ok {
				t.Fatalf("transport type = %T", c.http.Transport)
			}
			if transport.MaxConnsPerHost != test.want || transport.MaxIdleConnsPerHost != test.want {
				t.Fatalf("per-host limits = %d/%d, want %d", transport.MaxConnsPerHost, transport.MaxIdleConnsPerHost, test.want)
			}
			if transport.MaxIdleConns != 2*test.want {
				t.Fatalf("total idle limit = %d, want %d", transport.MaxIdleConns, 2*test.want)
			}
		})
	}
}

func TestPrimaryReusesConnection(t *testing.T) {
	addresses := make(chan string, 3)
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addresses <- r.RemoteAddr
	}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{}
	if err := c.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	var first string
	for i := 0; i < 3; i++ {
		if _, _, err := c.Do(context.Background(), "/work"); err != nil {
			t.Fatalf("Do %d: %v", i, err)
		}
		address := <-addresses
		if i == 0 {
			first = address
		} else if address != first {
			t.Fatalf("request %d used %s, want reused connection %s", i+1, address, first)
		}
	}
}

func TestTransportPreservesPrimaryResponseBody(t *testing.T) {
	const payload = `{"report":{"clientID":7,"samples":100,"p50":42},"cacheHit":true}`
	active := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(payload))
	}))
	defer active.Close()

	src := newFakeSource()
	c := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active), State: warmkit.StateActive, Role: "active"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{}
	if err := c.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://clientroute/report?clientID=7", nil)
	resp, err := (Transport{Client: c}).RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(body) != payload || resp.ContentLength != int64(len(payload)) {
		t.Fatalf("body = %q, contentLength = %d", body, resp.ContentLength)
	}
}
