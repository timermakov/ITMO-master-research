package groupwarm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/itmo-vkr/dwss/warmkit"
)

type RunConfig struct {
	NodeBinary        string                 `json:"nodeBinary"`
	OutDir            string                 `json:"outDir"`
	SessionID         string                 `json:"sessionId"`
	NodeCount         int                    `json:"nodeCount"`
	BindHost          string                 `json:"bindHost"`
	BasePort          int                    `json:"basePort"`
	Algorithm         warmkit.GroupAlgorithm `json:"algorithm"`
	Fanout            int                    `json:"fanout"`
	RoundIntervalMs   int                    `json:"roundIntervalMs"`
	LossPercent       float64                `json:"lossPercent"`
	LossModel         string                 `json:"lossModel"`
	BurstLength       int                    `json:"burstLength"`
	LatencyMs         int                    `json:"latencyMs"`
	LatencyJitterMs   int                    `json:"latencyJitterMs"`
	HTTPTimeoutMs     int                    `json:"httpTimeoutMs"`
	ReportSeed        int64                  `json:"reportSeed"`
	RandomSeed        int64                  `json:"randomSeed"`
	EventsPerClient   int                    `json:"eventsPerClient"`
	IndexKeys         int                    `json:"indexKeys"`
	WorkItems         int                    `json:"workItems"`
	TaskSeed          int64                  `json:"taskSeed"`
	TaskSamples       int                    `json:"taskSamples"`
	TTL               int                    `json:"ttl"`
	MaxAttempts       int                    `json:"maxAttempts"`
	FailureCount      int                    `json:"failureCount"`
	FailureAtPercent  int                    `json:"failureAtPercent"`
	FailurePolicy     string                 `json:"failurePolicy"`
	Topology          string                 `json:"topology"`
	SourceID          string                 `json:"sourceId"`
	StartupTimeoutMs  int                    `json:"startupTimeoutMs"`
	RunTimeoutMs      int                    `json:"runTimeoutMs"`
	PollIntervalMs    int                    `json:"pollIntervalMs"`
	DirectConcurrency int                    `json:"directConcurrency"`
}

func LoadRunConfig(path string) (RunConfig, error) {
	var cfg RunConfig
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("decode run config: %w", err)
	}
	if cfg.SourceID == "" {
		cfg.SourceID = "node-001"
	}
	if cfg.FailurePolicy == "" {
		cfg.FailurePolicy = "random"
	}
	if cfg.Topology == "" {
		cfg.Topology = "random"
	}
	if cfg.LossModel == "" {
		cfg.LossModel = warmkit.GroupLossIndependent
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c RunConfig) Validate() error {
	if c.NodeBinary == "" || c.OutDir == "" || c.SessionID == "" || c.BindHost == "" {
		return errors.New("nodeBinary, outDir, sessionId and bindHost are required")
	}
	if c.NodeCount < 1 {
		return errors.New("nodeCount must be positive")
	}
	if c.BasePort < 1 || c.BasePort+c.NodeCount-1 > 65535 {
		return errors.New("basePort and nodeCount produce an invalid port range")
	}
	if c.WorkItems < 1 || c.TaskSamples < 1 || c.EventsPerClient < 1 || c.IndexKeys < 1 {
		return errors.New("workItems, taskSamples, eventsPerClient and indexKeys must be positive")
	}
	if c.TTL < 1 || c.MaxAttempts < 1 {
		return errors.New("ttl and maxAttempts must be positive")
	}
	if c.FailureCount < 0 || c.FailureCount >= c.NodeCount {
		return errors.New("failureCount must be in [0,nodeCount)")
	}
	if c.FailureAtPercent < 0 || c.FailureAtPercent >= 100 {
		return errors.New("failureAtPercent must be in [0,100)")
	}
	if c.FailureAtPercent > 0 && c.FailureCount == 0 {
		return errors.New("failureAtPercent requires positive failureCount")
	}
	if c.FailurePolicy != "random" && c.FailurePolicy != "highest-degree" {
		return errors.New("failurePolicy must be random or highest-degree")
	}
	if c.Topology != "random" && c.Topology != "ring" && c.Topology != "grid" {
		return errors.New("topology must be random, ring or grid")
	}
	if c.StartupTimeoutMs < 1 || c.RunTimeoutMs < 1 || c.PollIntervalMs < 1 {
		return errors.New("startupTimeoutMs, runTimeoutMs and pollIntervalMs must be positive")
	}
	if c.DirectConcurrency < 1 {
		return errors.New("directConcurrency must be positive")
	}
	_, err := c.GroupConfig()
	return err
}

func (c RunConfig) GroupConfig() (warmkit.GroupConfig, error) {
	nodes := make([]warmkit.GroupPeer, c.NodeCount)
	for i := range nodes {
		nodes[i] = warmkit.GroupPeer{
			ID:       fmt.Sprintf("node-%03d", i+1),
			HTTPAddr: c.BindHost + ":" + strconv.Itoa(c.BasePort+i),
		}
	}
	if c.Algorithm == warmkit.GroupBroadcast {
		if err := BuildTopology(nodes, c.Topology, c.RandomSeed); err != nil {
			return warmkit.GroupConfig{}, err
		}
	}
	cfg := warmkit.GroupConfig{
		Nodes:           nodes,
		Algorithm:       c.Algorithm,
		Fanout:          c.Fanout,
		RoundIntervalMs: c.RoundIntervalMs,
		LossPercent:     c.LossPercent,
		LossModel:       c.LossModel,
		BurstLength:     c.BurstLength,
		LatencyMs:       c.LatencyMs,
		LatencyJitterMs: c.LatencyJitterMs,
		HTTPTimeoutMs:   c.HTTPTimeoutMs,
		ReportSeed:      c.ReportSeed,
		RandomSeed:      c.RandomSeed,
		EventsPerClient: c.EventsPerClient,
		IndexKeys:       c.IndexKeys,
	}
	return cfg, cfg.Validate()
}
