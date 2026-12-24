package groupwarm

import (
	"fmt"
	"testing"

	"github.com/itmo-vkr/dwss/warmkit"
)

func TestBuildConnectedTopology(t *testing.T) {
	for _, count := range []int{1, 2, 10, 100} {
		nodes := make([]warmkit.GroupPeer, count)
		for i := range nodes {
			nodes[i].ID = fmt.Sprintf("node-%03d", i+1)
		}
		if err := BuildConnectedTopology(nodes, 42); err != nil {
			t.Fatalf("BuildConnectedTopology(%d): %v", count, err)
		}
		for _, node := range nodes {
			seen := map[string]bool{}
			for _, neighbor := range node.Neighbors {
				if neighbor == node.ID {
					t.Fatalf("self edge on %s", node.ID)
				}
				if seen[neighbor] {
					t.Fatalf("duplicate edge %s -> %s", node.ID, neighbor)
				}
				seen[neighbor] = true
			}
		}
	}
}

func TestTopologyShapesAndFailurePolicy(t *testing.T) {
	nodes := make([]warmkit.GroupPeer, 100)
	for i := range nodes {
		nodes[i].ID = fmt.Sprintf("node-%03d", i+1)
	}
	if err := BuildTopology(nodes, "ring", 42); err != nil {
		t.Fatalf("ring: %v", err)
	}
	ring := MeasureTopology(nodes, "ring")
	if ring.Diameter != 50 || ring.AverageDegree != 2 {
		t.Fatalf("ring stats = %+v", ring)
	}
	if err := BuildTopology(nodes, "grid", 42); err != nil {
		t.Fatalf("grid: %v", err)
	}
	grid := MeasureTopology(nodes, "grid")
	if grid.Diameter != 18 || grid.Diameter >= ring.Diameter {
		t.Fatalf("grid stats = %+v", grid)
	}
	failed := selectFailures(nodes, "node-001", 1, 42, "highest-degree")
	if len(failed) != 1 {
		t.Fatalf("failed = %v", failed)
	}
}

func TestCoverageLatencyRequiresThreshold(t *testing.T) {
	values := []int64{10, 20, 30}
	if got := coverageLatency(values, 4, 0.5); got != 20 {
		t.Fatalf("T50 = %d, want 20", got)
	}
	if got := coverageLatency(values, 4, 1); got != 0 {
		t.Fatalf("T100 with incomplete coverage = %d, want 0", got)
	}
	if got := coverageLatency(values, 3, 1); got != 30 {
		t.Fatalf("T100 = %d, want 30", got)
	}
}

func TestRunConfigGeneratesUniqueNodes(t *testing.T) {
	cfg := RunConfig{
		NodeBinary: "node", OutDir: "out", SessionID: "s1", NodeCount: 10,
		BindHost: "127.0.0.1", BasePort: 12000, Algorithm: warmkit.GroupGossipPush,
		Fanout: 2, RoundIntervalMs: 100, HTTPTimeoutMs: 1000, EventsPerClient: 100,
		IndexKeys: 10000, WorkItems: 100, TaskSamples: 1000, TTL: 20,
		MaxAttempts: 2, StartupTimeoutMs: 5000, RunTimeoutMs: 5000,
		PollIntervalMs: 100, DirectConcurrency: 16,
	}
	group, err := cfg.GroupConfig()
	if err != nil {
		t.Fatalf("GroupConfig: %v", err)
	}
	if len(group.Nodes) != 10 || group.Nodes[0].ID != "node-001" || group.Nodes[9].HTTPAddr != "127.0.0.1:12009" {
		t.Fatalf("generated nodes = %+v", group.Nodes)
	}
}
