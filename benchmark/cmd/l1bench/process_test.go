package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	vegeta "github.com/tsenart/vegeta/v12/lib"
)

func TestWorkerResultsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker.json")
	started := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	want := []vegeta.Result{{
		Timestamp: started,
		Latency:   15 * time.Millisecond,
		Code:      200,
		BytesIn:   101,
		BytesOut:  64,
		Body:      []byte(`{"cacheHit":true}`),
	}}
	if err := writeWorkerResults(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := readWorkerResults(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d results", len(got))
	}
	if !got[0].Timestamp.Equal(started) || got[0].Latency != want[0].Latency || got[0].Code != 200 || string(got[0].Body) != string(want[0].Body) {
		t.Fatalf("round trip mismatch: %+v", got[0])
	}
}

func TestWaitForPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ready")
	go func() {
		time.Sleep(30 * time.Millisecond)
		if err := os.WriteFile(path, []byte("ready\n"), 0o644); err != nil {
			t.Error(err)
		}
	}()
	if err := waitForPath(path, time.Second); err != nil {
		t.Fatal(err)
	}
}

func TestWaitForPathTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	if err := waitForPath(path, 20*time.Millisecond); err == nil {
		t.Fatal("expected timeout")
	}
}
