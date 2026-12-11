package experiment

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/itmo-vkr/dwss/benchmark/internal/profile"
	"github.com/itmo-vkr/dwss/warmkit"
)

func TestRunSteadyScenarioExcludesStabilization(t *testing.T) {
	newService := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/work":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"duration_ns":100}`))
			case "/state":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"workload":{"indexCold":false},"warmkit":{"shadowCount":0}}`))
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
	}
	active := newService()
	defer active.Close()
	warmup := newService()
	defer warmup.Close()

	var mu sync.Mutex
	cfg := warmkit.MirrorConfig{}
	coordServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(cfg)
		case http.MethodPut:
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				t.Errorf("decode config: %v", err)
			}
			_ = json.NewEncoder(w).Encode(cfg)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer coordServer.Close()

	m := profile.Manifest{
		ActiveURL: active.URL, WarmupURL: warmup.URL, CoordURL: coordServer.URL,
		ActiveInst: "active-1", TargetInst: "warmup-1",
		Clients: 1, RPS: 5, RequestTimeoutMs: 1000, MaxWorkersPerClient: 2,
		ShadowMaxInFlight: 1, StabilizeSec: 1, FixedWindowSec: 1,
	}
	res, err := RunSteadyScenario(context.Background(), m, "d", 0)
	if err != nil {
		t.Fatalf("RunSteadyScenario: %v", err)
	}
	if !res.Valid || res.RequestsStarted == 0 || res.RequestsFailed != 0 {
		t.Fatalf("result = %+v", res)
	}
	if len(res.Phases) != 2 || res.Phases[0].Name != "stabilization" || res.Phases[1].Name != "steady" {
		t.Fatalf("phases = %+v", res.Phases)
	}
	if res.Phases[0].RequestsStarted == 0 || res.Phases[1].RequestsStarted == 0 {
		t.Fatalf("empty phase: %+v", res.Phases)
	}
	if res.RequestsStarted != res.Phases[1].RequestsStarted {
		t.Fatalf("headline requests include stabilization: %+v", res)
	}
}

func TestWarmInstanceRetries(t *testing.T) {
	var attempts int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/warmup":
			attempt := atomic.AddInt64(&attempts, 1)
			if attempt < 3 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusOK)
		case "/state":
			_, _ = w.Write([]byte(`{"workload":{"indexCold":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	if err := warmInstance(server.URL, warmkit.WorkloadProfile{}); err != nil {
		t.Fatalf("warmInstance: %v", err)
	}
	if got := atomic.LoadInt64(&attempts); got != 3 {
		t.Fatalf("attempts = %d, want 3", got)
	}
}

func TestRunSteadyScenarioRecordsFixedRatio(t *testing.T) {
	newService := func() *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/work":
				_, _ = w.Write([]byte(`{"duration_ns":100}`))
			case "/state":
				_, _ = w.Write([]byte(`{"workload":{"indexCold":false},"warmkit":{"shadowCount":0}}`))
			default:
				w.WriteHeader(http.StatusOK)
			}
		}))
	}
	active := newService()
	defer active.Close()
	warmup := newService()
	defer warmup.Close()

	var mu sync.Mutex
	cfg := warmkit.MirrorConfig{}
	coordServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(cfg)
			return
		}
		if r.Method == http.MethodPut {
			if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
				t.Errorf("decode config: %v", err)
			}
			_ = json.NewEncoder(w).Encode(cfg)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer coordServer.Close()

	m := profile.Manifest{
		ActiveURL: active.URL, WarmupURL: warmup.URL, ProxyURL: active.URL, CoordURL: coordServer.URL,
		ActiveInst: "active-1", TargetInst: "warmup-1",
		Clients: 1, RPS: 5, RequestTimeoutMs: 1000, MaxWorkersPerClient: 2,
		ShadowMaxInFlight: 1, StabilizeSec: 0, FixedWindowSec: 1,
	}
	res, err := RunSteadyScenario(context.Background(), m, "p", 0.3)
	if err != nil {
		t.Fatalf("RunSteadyScenario: %v", err)
	}
	if !res.Valid || res.MirrorRatio != 0.3 {
		t.Fatalf("result = %+v", res)
	}
	foundRatio := false
	for _, sample := range res.RatioTimeline {
		if sample.Enabled && sample.Ratio == 0.3 {
			foundRatio = true
		}
	}
	if !foundRatio {
		t.Fatalf("ratio timeline does not contain 0.3: %+v", res.RatioTimeline)
	}
}
