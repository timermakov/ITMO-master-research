package main

import (
	"net/http"
	"testing"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

func TestDistributeRatePreservesTotal(t *testing.T) {
	got := distributeRate(4, 50)
	want := []int{13, 13, 12, 12}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rates = %v, want %v", got, want)
		}
	}
}

func TestSummarizeIncludesLatencyErrorsAndColdBuild(t *testing.T) {
	results := []vegeta.Result{
		{Code: http.StatusOK, Latency: time.Millisecond, Body: []byte(`{"cacheHit":false,"buildNs":2000000}`)},
		{Code: 0, Latency: 3 * time.Millisecond, Error: "transport"},
	}
	got := summarize(results, 2)
	if got.Requests != 2 || got.OK != 1 || got.Failed != 1 || got.ErrorShare != .5 {
		t.Fatalf("summary = %+v", got)
	}
	if got.OfferedRPS != 1 || got.P50Ms != 1 || got.P99Ms != 3 {
		t.Fatalf("latency/rate summary = %+v", got)
	}
	if got.ColdBuilds != 1 || got.ColdBuildP50Ms != 2 || got.ColdBuildP95Ms != 2 {
		t.Fatalf("cold build summary = %+v", got)
	}
}

func TestStartedBeforeFiltersLateResults(t *testing.T) {
	now := time.Now()
	results := []vegeta.Result{{Timestamp: now.Add(-time.Second)}, {Timestamp: now.Add(time.Second)}}
	filtered := startedBefore(results, now)
	if len(filtered) != 1 {
		t.Fatalf("filtered results = %d, want 1", len(filtered))
	}
}
