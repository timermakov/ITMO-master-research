package httpserver

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/itmo-vkr/dwss/LoadedService/internal/workload"
)

func TestSessionIsIdempotentAndResetIsExplicit(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	reports := workload.NewReportStore(workload.NewEventSource(42, 100))
	server := New("127.0.0.1:0", "active", logger, workload.New(10), reports, nil)
	testServer := httptest.NewServer(server.mux)
	defer testServer.Close()

	status, _ := request(t, http.MethodPost, testServer.URL+"/session", `{"clientIDs":[1,2]}`)
	if status != http.StatusOK {
		t.Fatalf("initial session status = %d", status)
	}
	status, body := request(t, http.MethodGet, testServer.URL+"/report?clientID=1", "")
	if status != http.StatusOK || !strings.Contains(body, `"p50"`) || strings.Contains(body, `"p95"`) {
		t.Fatalf("report status = %d, body = %s", status, body)
	}

	status, _ = request(t, http.MethodPost, testServer.URL+"/session", `{"clientIDs":[2,1,1]}`)
	if status != http.StatusOK {
		t.Fatalf("duplicate session status = %d", status)
	}
	state := readState(t, testServer.URL)
	if state.L1.Entries != 1 || state.L1.Hits != 0 || state.L1.Misses != 1 || state.L1.Builds != 1 || state.L1.InFlight != 0 {
		t.Fatalf("duplicate session changed L1: %+v", state.L1)
	}
	if state.Work.Required != 2 || state.Work.Completed != 1 || state.Work.Ready {
		t.Fatalf("duplicate session changed work: %+v", state.Work)
	}

	status, _ = request(t, http.MethodPost, testServer.URL+"/session", `{"clientIDs":[3]}`)
	if status != http.StatusConflict {
		t.Fatalf("conflicting session status = %d, want 409", status)
	}
	if got := readState(t, testServer.URL); got.L1.Entries != 1 || got.Work.Required != 2 || got.Work.Completed != 1 {
		t.Fatalf("conflicting session changed state: %+v", got)
	}

	status, _ = request(t, http.MethodPost, testServer.URL+"/reset", "")
	if status != http.StatusOK {
		t.Fatalf("reset status = %d", status)
	}
	state = readState(t, testServer.URL)
	if state.L1.Entries != 0 || state.L1.Hits != 0 || state.L1.Misses != 0 {
		t.Fatalf("L1 after reset: %+v", state.L1)
	}
	if state.Work.Required != 0 || state.Work.Completed != 0 || state.Work.Ready {
		t.Fatalf("work after reset: %+v", state.Work)
	}
}

type stateResponse struct {
	L1   workload.L1Snapshot   `json:"l1"`
	Work workload.WorkSnapshot `json:"work"`
}

func readState(t *testing.T, baseURL string) stateResponse {
	t.Helper()
	status, body := request(t, http.MethodGet, baseURL+"/state", "")
	if status != http.StatusOK {
		t.Fatalf("state status = %d", status)
	}
	var state stateResponse
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	return state
}

func request(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp.StatusCode, string(payload)
}
