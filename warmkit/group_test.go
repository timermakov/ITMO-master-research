package warmkit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func validGroupConfig() GroupConfig {
	return GroupConfig{
		Nodes: []GroupPeer{
			{ID: "n1", HTTPAddr: "127.0.0.1:11001", Neighbors: []string{"n2"}},
			{ID: "n2", HTTPAddr: "127.0.0.1:11002", Neighbors: []string{"n1"}},
		},
		Algorithm:       GroupBroadcast,
		HTTPTimeoutMs:   1000,
		EventsPerClient: 100,
		IndexKeys:       10000,
	}
}

func validWarmupTask() WarmupTask {
	return WarmupTask{
		SessionID:            "session-1",
		Version:              1,
		OriginSentAtUnixNano: time.Now().UnixNano(),
		Profile:              WorkloadProfile{Seed: 42, Samples: 100},
		ClientIDs:            []int64{0, 1, 2},
		TTL:                  3,
		MaxAttempts:          1,
	}
}

func TestWarmupTaskValidateAndForward(t *testing.T) {
	task := validWarmupTask()
	if err := task.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	forwarded, err := task.Forward()
	if err != nil {
		t.Fatalf("Forward: %v", err)
	}
	if forwarded.TTL != 2 || forwarded.OriginSentAtUnixNano != task.OriginSentAtUnixNano {
		t.Fatalf("forwarded task = %+v", forwarded)
	}
	forwarded.ClientIDs[0] = 99
	if task.ClientIDs[0] != 0 {
		t.Fatal("Forward shares ClientIDs backing array")
	}
	task.ClientIDs[1] = 0
	if err := task.Validate(); err == nil {
		t.Fatal("duplicate clientID accepted")
	}
}

func TestGroupConfigValidation(t *testing.T) {
	cfg := validGroupConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	cfg.Nodes[0].Neighbors = []string{"missing"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown neighbor accepted")
	}
	cfg = validGroupConfig()
	cfg.Algorithm = GroupGossipPush
	if err := cfg.Validate(); err == nil {
		t.Fatal("gossip without fanout accepted")
	}
	cfg.Fanout = 2
	cfg.RoundIntervalMs = 100
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid gossip config: %v", err)
	}
}

func TestGroupSenderSendAndPull(t *testing.T) {
	task := validWarmupTask()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/group-warmup/tasks":
			var got WarmupTask
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("decode task: %v", err)
			}
			if got.SessionID != task.SessionID {
				t.Errorf("session = %q", got.SessionID)
			}
			w.WriteHeader(http.StatusAccepted)
		case "/v1/group-warmup/sync":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(task)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := validGroupConfig()
	cfg.Nodes = []GroupPeer{{ID: "n1", HTTPAddr: strings.TrimPrefix(server.URL, "http://")}}
	sender := NewGroupSender(cfg, 42)
	defer sender.Close()
	if err := sender.Send(context.Background(), "n1", task); err != nil {
		t.Fatalf("Send: %v", err)
	}
	got, ok, err := sender.Pull(context.Background(), "n1")
	if err != nil || !ok || got.SessionID != task.SessionID {
		t.Fatalf("Pull = %+v, %t, %v", got, ok, err)
	}
	stats := sender.Stats()
	if stats.Sent != 2 || stats.Dropped != 0 || stats.Failures != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestGroupSenderBurstLoss(t *testing.T) {
	cfg := validGroupConfig()
	cfg.LossPercent = 100
	cfg.LossModel = GroupLossBurst
	cfg.BurstLength = 3
	sender := NewGroupSender(cfg, 42)
	defer sender.Close()
	for attempt := 0; attempt < 3; attempt++ {
		if err := sender.Send(context.Background(), "n1", validWarmupTask()); !errors.Is(err, ErrGroupMessageLost) {
			t.Fatalf("attempt %d error = %v", attempt, err)
		}
	}
	if got := sender.Stats().Dropped; got != 3 {
		t.Fatalf("dropped = %d, want 3", got)
	}
}

func TestGroupSenderInjectsLoss(t *testing.T) {
	cfg := validGroupConfig()
	cfg.LossPercent = 100
	sender := NewGroupSender(cfg, 42)
	defer sender.Close()
	err := sender.Send(context.Background(), "n1", validWarmupTask())
	if !errors.Is(err, ErrGroupMessageLost) {
		t.Fatalf("Send error = %v", err)
	}
	stats := sender.Stats()
	if stats.Sent != 0 || stats.Dropped != 1 || stats.Failures != 0 {
		t.Fatalf("stats = %+v", stats)
	}
}
