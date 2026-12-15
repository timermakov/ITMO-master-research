package main

import (
	"net/http"
	"net/http/httptest"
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
	results := []vegeta.Result{{Timestamp: now.Add(-time.Second), Latency: time.Millisecond}, {Timestamp: now.Add(time.Second), Latency: time.Millisecond}}
	filtered := startedBefore(results, now)
	if len(filtered) != 1 {
		t.Fatalf("filtered results = %d, want 1", len(filtered))
	}
}

func TestRequestRecordsPreserveRawRequestData(t *testing.T) {
	start := time.Now()
	results := []vegeta.Result{{
		Timestamp: start, Latency: 2 * time.Millisecond, Code: http.StatusOK,
		URL: "http://service/report?clientID=42", Body: []byte(`{"cacheHit":false,"buildNs":1500000}`),
	}}
	records := requestRecords(results, start.Add(time.Second), true)
	if len(records) != 1 {
		t.Fatalf("records = %d, want 1", len(records))
	}
	record := records[0]
	if record.ClientID != 42 || record.BuildNs != 1_500_000 || record.CacheHit || !record.BodyAvailable || !record.InMeasurement {
		t.Fatalf("record = %+v", record)
	}
	if !record.CompletedAt.Equal(start.Add(2 * time.Millisecond)) {
		t.Fatalf("completedAt = %v", record.CompletedAt)
	}
}

func TestZeroLatencyResultIsPreservedButNotMeasured(t *testing.T) {
	now := time.Now()
	results := []vegeta.Result{{Timestamp: now, Code: http.StatusOK}}
	if got := startedBefore(results, now.Add(time.Second)); len(got) != 0 {
		t.Fatalf("zero-latency result entered measurement window")
	}
	records := requestRecords(results, now.Add(time.Second), true)
	if len(records) != 1 || records[0].InMeasurement {
		t.Fatalf("raw zero-latency record = %+v", records)
	}
	if got := summarize(results, 1); got.Requests != 0 {
		t.Fatalf("zero-latency result entered summary: %+v", got)
	}
}

func TestResetSessionExplicitlyResetsBeforeConfiguring(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if err := resetSession(server.Client(), server.URL, []int64{1, 2}); err != nil {
		t.Fatalf("resetSession: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/reset" || paths[1] != "/session" {
		t.Fatalf("request sequence = %v, want [/reset /session]", paths)
	}
}
