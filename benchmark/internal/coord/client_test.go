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
