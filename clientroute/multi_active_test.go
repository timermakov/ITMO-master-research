package clientroute

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/itmo-vkr/dwss/warmkit"
)

func TestClientDistributesAcrossActiveInstances(t *testing.T) {
	var first, second atomic.Int64
	active1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
	}))
	defer active1.Close()
	active2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		second.Add(1)
	}))
	defer active2.Close()

	src := newFakeSource()
	client := newTestClient(t, src, Config{})
	src.instCh <- map[string]warmkit.InstanceRecord{
		"active-1": {Addr: addrOf(active1), State: warmkit.StateActive, Role: "active"},
		"active-2": {Addr: addrOf(active2), State: warmkit.StateActive, Role: "active"},
	}
	src.mirrorCh <- warmkit.MirrorConfig{ActiveInstanceIDs: []string{"active-1", "active-2"}}
	if err := client.WaitReady(context.Background()); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}
	for i := 0; i < 6; i++ {
		if _, _, err := client.Do(context.Background(), "/report"); err != nil {
			t.Fatalf("Do %d: %v", i, err)
		}
	}
	if first.Load() != 3 || second.Load() != 3 {
		t.Fatalf("active requests = %d/%d, want 3/3", first.Load(), second.Load())
	}
}
