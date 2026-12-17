package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

func TestMirrorConfigRatio(t *testing.T) {
	cfg := mirrorConfig(.25, []string{"active-1"})
	if !cfg.Enabled || cfg.Ratio != .25 || cfg.ActiveInstanceID != "active-1" || len(cfg.ActiveIDs()) != 1 || cfg.TargetInstanceID != "warmup-1" {
		t.Fatalf("mirror config = %+v", cfg)
	}
}

func TestResolveActiveURL(t *testing.T) {
	ids := []string{"active-1", "active-2"}
	urls := []string{"http://127.0.0.1:8080", "http://127.0.0.1:8082"}
	for _, test := range []struct{ addr, want string }{
		{"loaded-service-active:8080", "127.0.0.1:8080"},
		{"loaded-service-active-2:8080", "127.0.0.1:8082"},
		{"active-2:8080", "127.0.0.1:8082"},
	} {
		got, ok := resolveActiveURL(test.addr, ids, urls)
		if !ok || got != test.want {
			t.Fatalf("resolveActiveURL(%q) = %q, %t, want %q", test.addr, got, ok, test.want)
		}
	}
}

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
	if got.ColdResponses != 1 || got.ColdBuildP50Ms != 2 || got.ColdBuildP95Ms != 2 {
		t.Fatalf("cold build summary = %+v", got)
	}
	if got.CacheHits != 0 || got.CacheMisses != 1 || got.CacheUnknown != 1 || got.CacheHitShare != 0 {
		t.Fatalf("cache summary = %+v", got)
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
	records := requestRecords(results, "primary", start.Add(time.Second), true)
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
	records := requestRecords(results, "primary", now.Add(time.Second), true)
	if len(records) != 1 || records[0].InMeasurement {
		t.Fatalf("raw zero-latency record = %+v", records)
	}
	if got := summarize(results, 1); got.Requests != 0 {
		t.Fatalf("zero-latency result entered summary: %+v", got)
	}
}

func TestInvalidRunPreservesAllPrimaryResults(t *testing.T) {
	now := time.Now()
	results := []vegeta.Result{
		{Timestamp: now.Add(-time.Second), Latency: time.Millisecond},
		{Timestamp: now.Add(time.Second), Latency: time.Millisecond},
	}
	records := requestRecords(results, "primary", time.Time{}, false)
	if len(records) != 2 || !records[0].InMeasurement || !records[1].InMeasurement {
		t.Fatalf("invalid-run records = %+v", records)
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

func TestWaitReadyUsesServerTimestampAndStoresSamples(t *testing.T) {
	start := time.Now().Add(-100 * time.Millisecond)
	serverReadyAt := start.Add(25 * time.Millisecond)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"l1":   map[string]any{"entries": 2, "hits": 3, "misses": 2, "builds": 2},
			"work": map[string]any{"required": 2, "completed": 2, "ready": true, "readyAt": serverReadyAt},
		})
	}))
	defer server.Close()

	readyAt, observedAt, samples, message := waitReady(server.Client(), server.URL, start, time.Second)
	if message != "" || !readyAt.Equal(serverReadyAt) {
		t.Fatalf("readyAt = %v, want %v, message = %q", readyAt, serverReadyAt, message)
	}
	if observedAt.Before(readyAt) || len(samples) != 1 || samples[0].State.L1.Builds != 2 {
		t.Fatalf("observedAt = %v, samples = %+v", observedAt, samples)
	}
}
