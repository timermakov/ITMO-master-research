package warmkit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

type GroupAlgorithm string

const (
	GroupSinglecast GroupAlgorithm = "singlecast"
	GroupMulticast  GroupAlgorithm = "multicast"
	GroupBroadcast  GroupAlgorithm = "broadcast"
	GroupGossipPush GroupAlgorithm = "gossip-push"
	GroupGossipPull GroupAlgorithm = "gossip-push-pull"
)

const (
	GroupLossIndependent = "independent"
	GroupLossBurst       = "burst"
)

type GroupPeer struct {
	ID        string   `json:"id"`
	HTTPAddr  string   `json:"httpAddr"`
	Neighbors []string `json:"neighbors,omitempty"`
}

type GroupConfig struct {
	Nodes           []GroupPeer    `json:"nodes"`
	Algorithm       GroupAlgorithm `json:"algorithm"`
	Fanout          int            `json:"fanout"`
	RoundIntervalMs int            `json:"roundIntervalMs"`
	LossPercent     float64        `json:"lossPercent"`
	LossModel       string         `json:"lossModel"`
	BurstLength     int            `json:"burstLength"`
	LatencyMs       int            `json:"latencyMs"`
	LatencyJitterMs int            `json:"latencyJitterMs"`
	HTTPTimeoutMs   int            `json:"httpTimeoutMs"`
	ReportSeed      int64          `json:"reportSeed"`
	RandomSeed      int64          `json:"randomSeed"`
	EventsPerClient int            `json:"eventsPerClient"`
	IndexKeys       int            `json:"indexKeys"`
}

type WarmupTask struct {
	SessionID            string          `json:"sessionId"`
	Version              uint64          `json:"version"`
	OriginSentAtUnixNano int64           `json:"originSentAtUnixNano"`
	Profile              WorkloadProfile `json:"profile"`
	ClientIDs            []int64         `json:"clientIDs"`
	TTL                  int             `json:"ttl"`
	MaxAttempts          int             `json:"maxAttempts"`
}

func LoadGroupConfig(path string) (GroupConfig, error) {
	var cfg GroupConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("decode group config: %w", err)
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c GroupConfig) Validate() error {
	if len(c.Nodes) == 0 {
		return errors.New("group nodes are required")
	}
	seen := make(map[string]struct{}, len(c.Nodes))
	addresses := make(map[string]struct{}, len(c.Nodes))
	for _, peer := range c.Nodes {
		if strings.TrimSpace(peer.ID) == "" || strings.TrimSpace(peer.HTTPAddr) == "" {
			return errors.New("group node id and httpAddr are required")
		}
		if _, ok := seen[peer.ID]; ok {
			return fmt.Errorf("duplicate group node %q", peer.ID)
		}
		if _, ok := addresses[peer.HTTPAddr]; ok {
			return fmt.Errorf("duplicate group address %q", peer.HTTPAddr)
		}
		seen[peer.ID] = struct{}{}
		addresses[peer.HTTPAddr] = struct{}{}
		for _, neighbor := range peer.Neighbors {
			if strings.TrimSpace(neighbor) == "" {
				return fmt.Errorf("group node %q has empty neighbor", peer.ID)
			}
			if neighbor == peer.ID {
				return fmt.Errorf("group node %q has itself as neighbor", peer.ID)
			}
		}
	}
	for _, peer := range c.Nodes {
		for _, neighbor := range peer.Neighbors {
			if _, ok := seen[neighbor]; !ok {
				return fmt.Errorf("group node %q has unknown neighbor %q", peer.ID, neighbor)
			}
		}
	}
	switch c.Algorithm {
	case GroupSinglecast, GroupMulticast:
	case GroupBroadcast:
		for _, peer := range c.Nodes {
			if len(peer.Neighbors) == 0 && len(c.Nodes) > 1 {
				return fmt.Errorf("broadcast node %q has no neighbors", peer.ID)
			}
		}
	case GroupGossipPush, GroupGossipPull:
		if c.Fanout < 1 {
			return errors.New("gossip fanout must be positive")
		}
		if c.RoundIntervalMs < 1 {
			return errors.New("gossip roundIntervalMs must be positive")
		}
	default:
		return fmt.Errorf("unknown group algorithm %q", c.Algorithm)
	}
	if c.Fanout < 0 || c.RoundIntervalMs < 0 {
		return errors.New("fanout and roundIntervalMs cannot be negative")
	}
	if c.LossPercent < 0 || c.LossPercent > 100 {
		return fmt.Errorf("lossPercent must be in [0,100], got %v", c.LossPercent)
	}
	if c.LossModel != "" && c.LossModel != GroupLossIndependent && c.LossModel != GroupLossBurst {
		return fmt.Errorf("unknown loss model %q", c.LossModel)
	}
	if c.LossModel == GroupLossBurst && c.BurstLength < 1 {
		return errors.New("burstLength must be positive in burst mode")
	}
	if c.LatencyMs < 0 || c.LatencyJitterMs < 0 {
		return errors.New("latencyMs and latencyJitterMs cannot be negative")
	}
	if c.HTTPTimeoutMs < 1 {
		return errors.New("httpTimeoutMs must be positive")
	}
	if c.EventsPerClient < 1 || c.IndexKeys < 1 {
		return errors.New("eventsPerClient and indexKeys must be positive")
	}
	return nil
}

func (c GroupConfig) Peer(id string) (GroupPeer, bool) {
	for _, peer := range c.Nodes {
		if peer.ID == id {
			return peer, true
		}
	}
	return GroupPeer{}, false
}

func (t WarmupTask) Validate() error {
	if strings.TrimSpace(t.SessionID) == "" {
		return errors.New("warmup sessionId is required")
	}
	if t.Version == 0 {
		return errors.New("warmup version must be positive")
	}
	if t.OriginSentAtUnixNano <= 0 {
		return errors.New("warmup originSentAtUnixNano must be positive")
	}
	if t.Profile.Samples < 1 {
		return errors.New("warmup profile samples must be positive")
	}
	if len(t.ClientIDs) == 0 {
		return errors.New("warmup clientIDs are required")
	}
	seen := make(map[int64]struct{}, len(t.ClientIDs))
	for _, id := range t.ClientIDs {
		if id < 0 {
			return fmt.Errorf("warmup clientID %d is negative", id)
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("duplicate warmup clientID %d", id)
		}
		seen[id] = struct{}{}
	}
	if t.TTL < 1 {
		return errors.New("warmup ttl must be positive")
	}
	if t.MaxAttempts < 1 {
		return errors.New("warmup maxAttempts must be positive")
	}
	return nil
}

func (t WarmupTask) Forward() (WarmupTask, error) {
	if t.TTL <= 1 {
		return WarmupTask{}, errors.New("warmup task ttl exhausted")
	}
	t.TTL--
	t.ClientIDs = append([]int64(nil), t.ClientIDs...)
	return t, nil
}
