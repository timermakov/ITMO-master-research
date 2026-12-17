package workload

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"
)

func TestReportStoreColdWarmAndReset(t *testing.T) {
	store := NewReportStore(NewEventSource(42, 1000))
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
	if snapshot.Entries != 1 || snapshot.Hits != 1 || snapshot.Misses != 1 || snapshot.Builds != 1 || snapshot.InFlight != 0 || snapshot.Bytes <= 0 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	store.Reset()
	if got := store.Snapshot(); got.Entries != 0 || got.Bytes != 0 || got.Hits != 0 || got.Misses != 0 {
		t.Fatalf("snapshot after reset = %+v", got)
	}
	rebuilt, err := store.Get(context.Background(), 7)
	if err != nil {
		t.Fatalf("Get after reset: %v", err)
	}
	if rebuilt.CacheHit || !reflect.DeepEqual(cold.Report, rebuilt.Report) {
		t.Fatalf("source data changed after reset: %+v", rebuilt)
	}
}

func TestReportStoreCoalescesConcurrentColdRequests(t *testing.T) {
	store := NewReportStore(NewEventSource(42, 1000))
	if err := store.SetWorkSet([]int64{9}); err != nil {
		t.Fatalf("SetWorkSet: %v", err)
	}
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
	if got := store.Snapshot().Entries; got != 1 {
		t.Fatalf("L1 entries = %d, want 1", got)
	}
	if got := store.Snapshot(); got.Builds != 1 || got.Misses < 1 || got.Hits+got.Misses != int64(callers) || got.InFlight != 0 {
		t.Fatalf("L1 build accounting = %+v, want one build and all %d requests accounted", got, callers)
	}
	if got := store.WorkSnapshot(); got.Completed != 1 || !got.Ready || got.ReadyAt == nil {
		t.Fatalf("work snapshot = %+v, want one completed with readyAt", got)
	}
}

func TestWorkSetCountsUniqueMaterializedKeys(t *testing.T) {
	store := NewReportStore(NewEventSource(42, 100))
	if err := store.SetWorkSet([]int64{1, 2, 2, 3}); err != nil {
		t.Fatalf("SetWorkSet: %v", err)
	}
	if got := store.WorkSnapshot(); got.Required != 3 || got.Completed != 0 || got.Ready {
		t.Fatalf("initial work snapshot = %+v", got)
	}
	for _, clientID := range []int64{1, 1, 99, 2} {
		if _, err := store.Get(context.Background(), clientID); err != nil {
			t.Fatalf("Get(%d): %v", clientID, err)
		}
	}
	if got := store.WorkSnapshot(); got.Required != 3 || got.Completed != 2 || got.Ready {
		t.Fatalf("partial work snapshot = %+v", got)
	}
	if _, err := store.Get(context.Background(), 3); err != nil {
		t.Fatalf("Get(3): %v", err)
	}
	if got := store.WorkSnapshot(); got.Completed != 3 || !got.Ready || got.ReadyAt == nil {
		t.Fatalf("completed work snapshot = %+v", got)
	}
	readyAt := *store.WorkSnapshot().ReadyAt
	if _, err := store.Get(context.Background(), 3); err != nil {
		t.Fatalf("duplicate Get(3): %v", err)
	}
	if got := store.WorkSnapshot(); got.ReadyAt == nil || !got.ReadyAt.Equal(readyAt) {
		t.Fatalf("readyAt changed after duplicate request: before %v, after %v", readyAt, got.ReadyAt)
	}
	if _, err := store.Get(context.Background(), 4); err != nil {
		t.Fatalf("Get(4) after ready: %v", err)
	}
	if got := store.WorkSnapshot(); got.Required != 3 || got.Completed != 3 || !got.Ready {
		t.Fatalf("work changed by key outside W: %+v", got)
	}
}

func TestReportStoreComputesMedian(t *testing.T) {
	source := NewEventSource(42, 1000)
	values := source.Events(7)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	middle := len(values) / 2
	want := values[middle-1] + (values[middle]-values[middle-1])/2

	store := NewReportStore(source)
	result, err := store.Get(context.Background(), 7)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if result.Report.P50 != want {
		t.Fatalf("P50 = %d, want median %d", result.Report.P50, want)
	}
}

func TestSetWorkSetIsIdempotentAndRequiresExplicitReset(t *testing.T) {
	store := NewReportStore(NewEventSource(42, 100))
	if err := store.SetWorkSet([]int64{1, 2}); err != nil {
		t.Fatalf("SetWorkSet: %v", err)
	}
	if _, err := store.Get(context.Background(), 1); err != nil {
		t.Fatalf("Get(1): %v", err)
	}
	beforeL1 := store.Snapshot()
	beforeWork := store.WorkSnapshot()

	if err := store.SetWorkSet([]int64{2, 1, 1}); err != nil {
		t.Fatalf("duplicate SetWorkSet: %v", err)
	}
	if got := store.Snapshot(); !reflect.DeepEqual(got, beforeL1) {
		t.Fatalf("duplicate session reset L1: before %+v, after %+v", beforeL1, got)
	}
	if got := store.WorkSnapshot(); !reflect.DeepEqual(got, beforeWork) {
		t.Fatalf("duplicate session changed work: before %+v, after %+v", beforeWork, got)
	}

	if err := store.SetWorkSet([]int64{3}); !errors.Is(err, ErrWorkSetConflict) {
		t.Fatalf("different SetWorkSet error = %v, want ErrWorkSetConflict", err)
	}
	if got := store.Snapshot(); !reflect.DeepEqual(got, beforeL1) {
		t.Fatalf("conflicting session reset L1: before %+v, after %+v", beforeL1, got)
	}

	store.Reset()
	if err := store.SetWorkSet([]int64{3}); err != nil {
		t.Fatalf("SetWorkSet after reset: %v", err)
	}
	if got := store.Snapshot(); got.Entries != 0 || got.Hits != 0 || got.Misses != 0 {
		t.Fatalf("L1 after explicit reset = %+v", got)
	}
	if got := store.WorkSnapshot(); got.Required != 1 || got.Completed != 0 || got.Ready {
		t.Fatalf("work after explicit reset = %+v", got)
	}
}
