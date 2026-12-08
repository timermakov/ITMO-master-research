package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
	"github.com/itmo-vkr/dwss/clientroute"
)

// Attack is one vegeta-driven load client.
type Attack struct {
	atk  *vegeta.Attacker
	tg   vegeta.Targeter
	freq int
}

// Stop halts this client's attack (used by failure scenarios to kill one client).
func (a *Attack) Stop() {
	a.atk.Stop()
}

// captureTransport records every request: latency, status, and the server-side
// duration_ns parsed from the response body.
type captureTransport struct {
	base http.RoundTripper
	rec  *Recorder
}

func (t *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	lat := time.Since(start)
	if resp == nil {
		t.rec.Add(lat, 0, false)
		return nil, err
	}
	var serverNs int64
	if resp.StatusCode == http.StatusOK && resp.Body != nil {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		var parsed struct {
			DurationNs int64 `json:"duration_ns"`
		}
		_ = json.Unmarshal(b, &parsed)
		serverNs = parsed.DurationNs
		resp.Body = io.NopCloser(bytes.NewReader(b))
	}
	t.rec.Add(lat, serverNs, err == nil && resp.StatusCode == http.StatusOK)
	return resp, err
}

// ProxyAttacks builds n vegeta attackers hitting the proxy (route P).
func ProxyAttacks(proxyURL, path string, n, rps int, rec *Recorder) []*Attack {
	out := make([]*Attack, 0, n)
	tg := vegeta.NewStaticTargeter(vegeta.Target{Method: http.MethodGet, URL: proxyURL + path})
	for i := 0; i < n; i++ {
		atk := vegeta.NewAttacker(vegeta.Client(&http.Client{
			Timeout:   30 * time.Second,
			Transport: &captureTransport{base: http.DefaultTransport, rec: rec},
		}))
		out = append(out, &Attack{atk: atk, tg: tg, freq: rps / n})
	}
	return out
}

// ClientAttacks builds n vegeta attackers routed through clientroute (route C).
func ClientAttacks(ctx context.Context, zkEndpoints []string, service, path string, n, rps int, resolveAddr func(string) string, rec *Recorder) ([]*Attack, []func(), error) {
	if n < 1 {
		return nil, nil, fmt.Errorf("clients must be >= 1")
	}
	out := make([]*Attack, 0, n)
	closers := make([]func(), 0, n)
	tg := vegeta.NewStaticTargeter(vegeta.Target{Method: http.MethodGet, URL: "http://clientroute" + path})
	for i := 0; i < n; i++ {
		src := clientroute.NewZKSource(zkEndpoints, service, 10*time.Second, nil)
		c, err := clientroute.NewClient(ctx, clientroute.Config{
			ClientID:    fmt.Sprintf("client-%d", i+1),
			ResolveAddr: resolveAddr,
		}, src)
		if err != nil {
			for _, cl := range closers {
				cl()
			}
			return nil, nil, err
		}
		tr := &clientroute.Transport{
			Client:   c,
			OnResult: func(lat time.Duration, serverNs int64, ok bool) { rec.Add(lat, serverNs, ok) },
		}
		atk := vegeta.NewAttacker(vegeta.Client(&http.Client{Transport: tr}))
		out = append(out, &Attack{atk: atk, tg: tg, freq: rps / n})
		closers = append(closers, func() { _ = c.Close() })
	}
	return out, closers, nil
}

// RunVegeta drives all attacks at their fixed rates until ctx ends.
func RunVegeta(ctx context.Context, attacks []*Attack) {
	var wg sync.WaitGroup
	for _, a := range attacks {
		if a.freq <= 0 {
			continue
		}
		wg.Add(1)
		go func(a *Attack) {
			defer wg.Done()
			done := make(chan struct{})
			go func() {
				select {
				case <-ctx.Done():
					a.atk.Stop()
				case <-done:
				}
			}()
			for range a.atk.Attack(a.tg, vegeta.Rate{Freq: a.freq, Per: time.Second}, 0, "load") {
				// результаты уже записаны транспортом
			}
			close(done)
		}(a)
	}
	wg.Wait()
}
