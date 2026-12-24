package groupwarm

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/itmo-vkr/dwss/warmkit"
)

func nodeTestConfig(algorithm warmkit.GroupAlgorithm) warmkit.GroupConfig {
	return warmkit.GroupConfig{
		Nodes:           []warmkit.GroupPeer{{ID: "n1", HTTPAddr: "127.0.0.1:11001"}},
		Algorithm:       algorithm,
		Fanout:          1,
		RoundIntervalMs: 20,
		HTTPTimeoutMs:   1000,
		ReportSeed:      42,
		RandomSeed:      42,
		EventsPerClient: 100,
		IndexKeys:       10000,
	}
}

func nodeTestTask(ids int) warmkit.WarmupTask {
	clientIDs := make([]int64, ids)
	for i := range clientIDs {
		clientIDs[i] = int64(i)
	}
	return warmkit.WarmupTask{
		SessionID:            "session-1",
		Version:              1,
		OriginSentAtUnixNano: time.Now().UnixNano(),
		Profile:              warmkit.WorkloadProfile{Seed: 42, Samples: 100},
		ClientIDs:            clientIDs,
		TTL:                  3,
		MaxAttempts:          1,
	}
}

func waitNodeReady(t *testing.T, node *Node) NodeState {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state := node.State()
		if state.Ready {
			return state
		}
		if state.LastError != "" {
			t.Fatalf("node error: %s", state.LastError)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("node did not become ready: %+v", node.State())
	return NodeState{}
}

func TestNodeBuildsRealWorkSetAndRejectsDuplicate(t *testing.T) {
	node, err := NewNode("n1", nodeTestConfig(warmkit.GroupSinglecast))
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	defer node.Close()
	task := nodeTestTask(100)
	accepted, err := node.AcceptTask(context.Background(), task)
	if err != nil || !accepted {
		t.Fatalf("AcceptTask = %t, %v", accepted, err)
	}
	state := waitNodeReady(t, node)
	if state.Required != 100 || state.Completed != 100 || state.IndexCold || state.ReceivedAtUnixNano == 0 || state.ReadyAtUnixNano == 0 {
		t.Fatalf("ready state = %+v", state)
	}
	accepted, err = node.AcceptTask(context.Background(), task)
	if err != nil || accepted {
		t.Fatalf("duplicate AcceptTask = %t, %v", accepted, err)
	}
	if got := node.State().Duplicates; got != 1 {
		t.Fatalf("duplicates = %d", got)
	}
	for _, clientID := range task.ClientIDs {
		result, err := node.Control(context.Background(), clientID)
		if err != nil || !result.CacheHit || result.IndexCold {
			t.Fatalf("Control(%d) = %+v, %v", clientID, result, err)
		}
	}
	if err := node.Reset(context.Background()); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	state = node.State()
	if state.Ready || state.Received || state.Required != 0 || state.Completed != 0 || !state.IndexCold {
		t.Fatalf("state after reset = %+v", state)
	}
}

func TestNodeForwardsBroadcastToRealHTTPNode(t *testing.T) {
	server1 := httptest.NewUnstartedServer(nil)
	server2 := httptest.NewUnstartedServer(nil)
	cfg := nodeTestConfig(warmkit.GroupBroadcast)
	cfg.Nodes = []warmkit.GroupPeer{
		{ID: "n1", HTTPAddr: server1.Listener.Addr().String(), Neighbors: []string{"n2"}},
		{ID: "n2", HTTPAddr: server2.Listener.Addr().String(), Neighbors: []string{"n1"}},
	}
	node1, err := NewNode("n1", cfg)
	if err != nil {
		t.Fatalf("NewNode n1: %v", err)
	}
	defer node1.Close()
	node2, err := NewNode("n2", cfg)
	if err != nil {
		t.Fatalf("NewNode n2: %v", err)
	}
	defer node2.Close()
	server1.Config.Handler = node1.Handler()
	server2.Config.Handler = node2.Handler()
	server1.Start()
	defer server1.Close()
	server2.Start()
	defer server2.Close()

	task := nodeTestTask(5)
	task.TTL = 2
	accepted, err := node1.AcceptTask(context.Background(), task)
	if err != nil || !accepted {
		t.Fatalf("AcceptTask = %t, %v", accepted, err)
	}
	waitNodeReady(t, node1)
	state := waitNodeReady(t, node2)
	if state.SessionID != task.SessionID {
		t.Fatalf("forwarded state = %+v", state)
	}
	if got := node1.State().Sent; got != 1 {
		t.Fatalf("n1 sent = %d, want 1", got)
	}
	if got := node2.State().Sent; got != 0 {
		t.Fatalf("n2 sent = %d, want 0 after TTL exhausted", got)
	}
}
