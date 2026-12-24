package warmkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

var ErrGroupMessageLost = errors.New("group message dropped by configured loss")

type GroupSenderStats struct {
	Sent     int64 `json:"sent"`
	Dropped  int64 `json:"dropped"`
	Failures int64 `json:"failures"`
}

type GroupSender struct {
	peers  map[string]GroupPeer
	client *http.Client
	loss   float64

	lossModel      string
	burstLength    int
	burstRemaining int
	latency        time.Duration
	jitter         time.Duration

	randMu sync.Mutex
	rng    *rand.Rand

	sent     atomic.Int64
	dropped  atomic.Int64
	failures atomic.Int64
}

func NewGroupSender(cfg GroupConfig, seed int64) *GroupSender {
	peers := make(map[string]GroupPeer, len(cfg.Nodes))
	for _, peer := range cfg.Nodes {
		peers[peer.ID] = peer
	}
	return &GroupSender{
		peers:       peers,
		client:      &http.Client{Timeout: time.Duration(cfg.HTTPTimeoutMs) * time.Millisecond},
		loss:        cfg.LossPercent / 100,
		lossModel:   cfg.LossModel,
		burstLength: cfg.BurstLength,
		latency:     time.Duration(cfg.LatencyMs) * time.Millisecond,
		jitter:      time.Duration(cfg.LatencyJitterMs) * time.Millisecond,
		rng:         rand.New(rand.NewSource(seed)),
	}
}

func (s *GroupSender) Stats() GroupSenderStats {
	return GroupSenderStats{
		Sent:     s.sent.Load(),
		Dropped:  s.dropped.Load(),
		Failures: s.failures.Load(),
	}
}

func (s *GroupSender) Close() {
	s.client.CloseIdleConnections()
}

func (s *GroupSender) shouldDrop() bool {
	if s.loss == 0 {
		return false
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	if s.burstRemaining > 0 {
		s.burstRemaining--
		return true
	}
	if s.rng.Float64() >= s.loss {
		return false
	}
	if s.lossModel == GroupLossBurst {
		s.burstRemaining = s.burstLength - 1
	}
	return true
}

func (s *GroupSender) networkDelay(ctx context.Context) error {
	delay := s.latency
	if s.jitter > 0 {
		s.randMu.Lock()
		delay += time.Duration(s.rng.Intn(int(s.jitter/time.Millisecond)+1)) * time.Millisecond
		s.randMu.Unlock()
	}
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *GroupSender) Send(ctx context.Context, peerID string, task WarmupTask) error {
	peer, ok := s.peers[peerID]
	if !ok {
		return fmt.Errorf("unknown group peer %q", peerID)
	}
	if s.shouldDrop() {
		s.dropped.Add(1)
		return ErrGroupMessageLost
	}
	if err := s.networkDelay(ctx); err != nil {
		return err
	}
	body, err := json.Marshal(task)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, groupURL(peer)+"/v1/group-warmup/tasks", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		s.failures.Add(1)
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	s.sent.Add(1)
	if resp.StatusCode != http.StatusAccepted {
		s.failures.Add(1)
		return fmt.Errorf("group task to %s returned %s", peerID, resp.Status)
	}
	return nil
}

func (s *GroupSender) SendWithAttempts(ctx context.Context, peerID string, task WarmupTask, attempts int) error {
	if attempts < 1 {
		return errors.New("group send attempts must be positive")
	}
	var last error
	for attempt := 0; attempt < attempts; attempt++ {
		last = s.Send(ctx, peerID, task)
		if last == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return last
}

func (s *GroupSender) Pull(ctx context.Context, peerID string) (WarmupTask, bool, error) {
	peer, ok := s.peers[peerID]
	if !ok {
		return WarmupTask{}, false, fmt.Errorf("unknown group peer %q", peerID)
	}
	if s.shouldDrop() {
		s.dropped.Add(1)
		return WarmupTask{}, false, ErrGroupMessageLost
	}
	if err := s.networkDelay(ctx); err != nil {
		return WarmupTask{}, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, groupURL(peer)+"/v1/group-warmup/sync", nil)
	if err != nil {
		return WarmupTask{}, false, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.failures.Add(1)
		return WarmupTask{}, false, err
	}
	defer func() { _ = resp.Body.Close() }()
	s.sent.Add(1)
	if resp.StatusCode == http.StatusNoContent {
		return WarmupTask{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		s.failures.Add(1)
		return WarmupTask{}, false, fmt.Errorf("group sync from %s returned %s", peerID, resp.Status)
	}
	var task WarmupTask
	if err := json.NewDecoder(resp.Body).Decode(&task); err != nil {
		return WarmupTask{}, false, err
	}
	return task, true, nil
}

func groupURL(peer GroupPeer) string {
	if len(peer.HTTPAddr) >= 7 && peer.HTTPAddr[:7] == "http://" {
		return peer.HTTPAddr
	}
	if len(peer.HTTPAddr) >= 8 && peer.HTTPAddr[:8] == "https://" {
		return peer.HTTPAddr
	}
	return "http://" + peer.HTTPAddr
}
