package groupwarm

import (
	"errors"
	"fmt"
	"math"
	"math/rand"

	"github.com/itmo-vkr/dwss/warmkit"
)

func BuildTopology(nodes []warmkit.GroupPeer, kind string, seed int64) error {
	switch kind {
	case "", "random":
		return BuildConnectedTopology(nodes, seed)
	case "ring":
		return buildRingTopology(nodes)
	case "grid":
		return buildGridTopology(nodes)
	default:
		return fmt.Errorf("unknown topology %q", kind)
	}
}

func buildRingTopology(nodes []warmkit.GroupPeer) error {
	if len(nodes) == 0 {
		return errors.New("topology requires nodes")
	}
	if len(nodes) == 1 {
		return nil
	}
	for i := range nodes {
		nodes[i].Neighbors = nil
	}
	for i := 0; i < len(nodes); i++ {
		if len(nodes) == 2 && i == 1 {
			continue
		}
		addEdge(&nodes[i], &nodes[(i+1)%len(nodes)])
	}
	return validateConnected(nodes)
}

func buildGridTopology(nodes []warmkit.GroupPeer) error {
	if len(nodes) == 0 {
		return errors.New("topology requires nodes")
	}
	for i := range nodes {
		nodes[i].Neighbors = nil
	}
	columns := int(math.Ceil(math.Sqrt(float64(len(nodes)))))
	for i := range nodes {
		if i%columns != columns-1 && i+1 < len(nodes) {
			addEdge(&nodes[i], &nodes[i+1])
		}
		if i+columns < len(nodes) {
			addEdge(&nodes[i], &nodes[i+columns])
		}
	}
	return validateConnected(nodes)
}

type TopologyStats struct {
	Topology      string  `json:"topology"`
	Edges         int     `json:"edges"`
	AverageDegree float64 `json:"averageDegree"`
	MaxDegree     int     `json:"maxDegree"`
	Diameter      int     `json:"diameter"`
}

func MeasureTopology(nodes []warmkit.GroupPeer, kind string) TopologyStats {
	stats := TopologyStats{Topology: kind}
	if kind == "" {
		stats.Topology = "random"
	}
	byID := make(map[string]int, len(nodes))
	for index, node := range nodes {
		byID[node.ID] = index
		stats.Edges += len(node.Neighbors)
		if len(node.Neighbors) > stats.MaxDegree {
			stats.MaxDegree = len(node.Neighbors)
		}
	}
	stats.Edges /= 2
	if len(nodes) > 0 {
		stats.AverageDegree = 2 * float64(stats.Edges) / float64(len(nodes))
	}
	for start := range nodes {
		distances := make([]int, len(nodes))
		for i := range distances {
			distances[i] = -1
		}
		distances[start] = 0
		queue := []int{start}
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			for _, neighbor := range nodes[current].Neighbors {
				next := byID[neighbor]
				if distances[next] >= 0 {
					continue
				}
				distances[next] = distances[current] + 1
				if distances[next] > stats.Diameter {
					stats.Diameter = distances[next]
				}
				queue = append(queue, next)
			}
		}
	}
	return stats
}

func BuildConnectedTopology(nodes []warmkit.GroupPeer, seed int64) error {
	if len(nodes) == 0 {
		return errors.New("topology requires nodes")
	}
	for i := range nodes {
		nodes[i].Neighbors = nil
	}
	if len(nodes) == 1 {
		return nil
	}
	for i := 0; i < len(nodes); i++ {
		next := (i + 1) % len(nodes)
		if len(nodes) == 2 && i == 1 {
			continue
		}
		addEdge(&nodes[i], &nodes[next])
	}
	rng := rand.New(rand.NewSource(seed))
	for i := 0; i < len(nodes); i++ {
		a := rng.Intn(len(nodes))
		b := rng.Intn(len(nodes))
		if a == b {
			continue
		}
		addEdge(&nodes[a], &nodes[b])
	}
	return validateConnected(nodes)
}

func addEdge(a, b *warmkit.GroupPeer) {
	if !contains(a.Neighbors, b.ID) {
		a.Neighbors = append(a.Neighbors, b.ID)
	}
	if !contains(b.Neighbors, a.ID) {
		b.Neighbors = append(b.Neighbors, a.ID)
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func validateConnected(nodes []warmkit.GroupPeer) error {
	if len(nodes) == 0 {
		return errors.New("topology is empty")
	}
	byID := make(map[string]warmkit.GroupPeer, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	visited := map[string]bool{nodes[0].ID: true}
	queue := []string{nodes[0].ID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		node, ok := byID[id]
		if !ok {
			return fmt.Errorf("topology references unknown node %q", id)
		}
		for _, neighbor := range node.Neighbors {
			if !visited[neighbor] {
				visited[neighbor] = true
				queue = append(queue, neighbor)
			}
		}
	}
	if len(visited) != len(nodes) {
		return fmt.Errorf("topology is disconnected: reached %d of %d", len(visited), len(nodes))
	}
	return nil
}
