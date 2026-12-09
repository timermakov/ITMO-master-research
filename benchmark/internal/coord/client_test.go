package coord

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/itmo-vkr/dwss/warmkit"
)

func TestCurrentMirror(t *testing.T) {
	want := warmkit.MirrorConfig{
		Enabled: true, Ratio: 0.35, ActiveInstanceID: "active-1", TargetInstanceID: "warmup-1",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/mirror/config" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(want)
	}))
	defer server.Close()

	got, err := CurrentMirror(server.URL)
	if err != nil {
		t.Fatalf("CurrentMirror: %v", err)
	}
	if got.Enabled != want.Enabled || got.Ratio != want.Ratio ||
		got.ActiveInstanceID != want.ActiveInstanceID || got.TargetInstanceID != want.TargetInstanceID {
		t.Fatalf("config = %+v, want %+v", got, want)
	}
}

func TestBaselineMirror(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut || r.URL.Path != "/v1/mirror/config" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		var cfg warmkit.MirrorConfig
		if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
			t.Fatalf("decode config: %v", err)
		}
		if cfg.Enabled || cfg.Ratio != 0 || cfg.ActiveInstanceID != "active-1" {
			t.Fatalf("config = %+v", cfg)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	if err := BaselineMirror(server.URL, "active-1"); err != nil {
		t.Fatalf("BaselineMirror: %v", err)
	}
}

func TestStartSession(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/warmup/sessions" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode session: %v", err)
		}
		if body["targetInstanceId"] != "warmup-1" || body["activeInstanceId"] != "active-1" || body["readyAfter"] != float64(100) {
			t.Fatalf("session body = %v", body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"session-1"}`))
	}))
	defer server.Close()

	id, err := StartSession(server.URL, "warmup-1", "active-1", 100)
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if id != "session-1" {
		t.Fatalf("id = %q, want session-1", id)
	}
}
