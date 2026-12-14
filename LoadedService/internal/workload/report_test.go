package workload

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestReportStore(t *testing.T, events int) (*ReportStore, *int64) {
	t.Helper()
	var requests int64
	source := NewEventSource(42, events)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&requests, 1)
		source.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return NewReportStore(server.URL, 5*time.Second), &requests
}

func TestReportStoreColdWarmAndReset(t *testing.T) {
	store, requests := newTestReportStore(t, 1000)
	cold, err := store.Get(context.Background(), 7)
	if err != nil {
		t.Fatalf("cold Get: %v", err)
	}
	if cold.CacheHit || cold.Report.Samples != 1000 {
		t.Fatalf("unexpected cold result: %+v", cold)
	}
	warm, err := store.Get(context.Background(), 7)
	if err != nil {
		t.Fatalf("warm Get: %v", err)
	}
	if !warm.CacheHit || !reflect.DeepEqual(cold.Report, warm.Report) {
		t.Fatalf("warm report differs from cold report")
	}
	snapshot := store.Snapshot()
	if snapshot.Entries != 1 || snapshot.Hits != 1 || snapshot.Misses != 1 || snapshot.Bytes <= 0 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	store.Reset()
	if got := store.Snapshot(); got.Entries != 0 || got.Bytes != 0 || got.Hits != 0 || got.Misses != 0 {
		t.Fatalf("snapshot after reset = %+v", got)
	}
	if _, err := store.Get(context.Background(), 7); err != nil {
		t.Fatalf("Get after reset: %v", err)
	}
	if got := atomic.LoadInt64(requests); got != 2 {
		t.Fatalf("external requests = %d, want 2", got)
	}
}

func TestReportStoreCoalescesConcurrentColdRequests(t *testing.T) {
	store, requests := newTestReportStore(t, 1000)
	const callers = 16
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan ReportResult, callers)
	errors := make(chan error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := store.Get(context.Background(), 9)
			results <- result
			errors <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatalf("concurrent Get: %v", err)
		}
	}
	var first Report
	for result := range results {
		if first.Samples == 0 {
			first = result.Report
		} else if !reflect.DeepEqual(first, result.Report) {
			t.Fatal("concurrent callers received different reports")
		}
	}
	if got := atomic.LoadInt64(requests); got != 1 {
		t.Fatalf("external requests = %d, want 1", got)
	}
	if got := store.Snapshot().Entries; got != 1 {
		t.Fatalf("L1 entries = %d, want 1", got)
	}
}
