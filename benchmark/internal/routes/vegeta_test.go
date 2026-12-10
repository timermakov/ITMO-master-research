package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestCaptureTransportLatencyIncludesResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"duration_ns":`))
		w.(http.Flusher).Flush()
		time.Sleep(50 * time.Millisecond)
		_, _ = w.Write([]byte(`123}`))
	}))
	defer server.Close()

	rec := NewRecorder()
	transport := &captureTransport{base: http.DefaultTransport, rec: rec}
	req := httptest.NewRequest(http.MethodGet, server.URL, nil)
	start := time.Now()
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip: %v", err)
	}
	_ = resp.Body.Close()
	if elapsed := time.Since(start); elapsed < 40*time.Millisecond {
		t.Fatalf("latency excludes body read: %v", elapsed)
	}
	p50, _, _ := rec.ServerPercentiles()
	if p50 != 123 {
		t.Fatalf("server duration = %d, want 123", p50)
	}
	ok, failed := rec.Totals()
	if ok != 1 || failed != 0 {
		t.Fatalf("ok/failed = %d/%d, want 1/0", ok, failed)
	}
}

func TestHTTPTransportPoolMatchesWorkers(t *testing.T) {
	transport := newHTTPTransport(7)
	defer transport.CloseIdleConnections()
	if transport.MaxConnsPerHost != 7 || transport.MaxIdleConnsPerHost != 7 {
		t.Fatalf("per-host limits = %d/%d, want 7", transport.MaxConnsPerHost, transport.MaxIdleConnsPerHost)
	}
	if transport.MaxIdleConns != 7 {
		t.Fatalf("total idle limit = %d, want 7", transport.MaxIdleConns)
	}
	if transport.IdleConnTimeout != 90*time.Second {
		t.Fatalf("idle timeout = %v, want default 90s", transport.IdleConnTimeout)
	}
}

func TestHTTPAttacksMaxWorkersBoundsConcurrency(t *testing.T) {
	var current int64
	var maximum int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		active := atomic.AddInt64(&current, 1)
		defer atomic.AddInt64(&current, -1)
		for {
			old := atomic.LoadInt64(&maximum)
			if active <= old || atomic.CompareAndSwapInt64(&maximum, old, active) {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{"duration_ns":100}`))
	}))
	defer server.Close()

	rec := NewRecorder()
	attacks := httpAttacks(server.URL, "/work", 1, 200, 2*time.Second, 4, rec)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		RunVegeta(ctx, attacks)
		close(done)
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	<-done
	if got := atomic.LoadInt64(&maximum); got > 4 {
		t.Fatalf("concurrent requests = %d, want at most 4", got)
	}
}
