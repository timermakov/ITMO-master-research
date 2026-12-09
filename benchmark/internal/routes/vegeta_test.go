package routes

import (
	"net/http"
	"net/http/httptest"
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
