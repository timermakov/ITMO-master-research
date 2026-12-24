package groupwarm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/itmo-vkr/dwss/LoadedService/internal/workload"
	"github.com/itmo-vkr/dwss/warmkit"
)

type NodeState struct {
	ID                 string `json:"id"`
	SessionID          string `json:"sessionId,omitempty"`
	Version            uint64 `json:"version,omitempty"`
	Received           bool   `json:"received"`
	ReceivedAtUnixNano int64  `json:"receivedAtUnixNano,omitempty"`
	Ready              bool   `json:"ready"`
	ReadyAtUnixNano    int64  `json:"readyAtUnixNano,omitempty"`
	Required           int    `json:"required"`
	Completed          int    `json:"completed"`
	IndexCold          bool   `json:"indexCold"`
	Sent               int64  `json:"sent"`
	Dropped            int64  `json:"dropped"`
	SendFailures       int64  `json:"sendFailures"`
	Duplicates         int64  `json:"duplicates"`
	LastError          string `json:"lastError,omitempty"`
}

type ControlResult struct {
	ClientID          int64 `json:"clientID"`
	CacheHit          bool  `json:"cacheHit"`
	IndexCold         bool  `json:"indexCold"`
	BuildNs           int64 `json:"buildNs"`
	LookupNs          int64 `json:"lookupNs"`
	CheckedAtUnixNano int64 `json:"checkedAtUnixNano"`
}

type Node struct {
	id      string
	cfg     warmkit.GroupConfig
	engine  *workload.Engine
	reports *workload.ReportStore
	sender  *warmkit.GroupSender

	ctx       context.Context
	cancel    context.CancelFunc
	start     chan struct{}
	startOnce sync.Once
	wg        sync.WaitGroup
	runWG     sync.WaitGroup

	randMu sync.Mutex
	rng    *rand.Rand

	mu         sync.RWMutex
	current    *warmkit.WarmupTask
	runCancel  context.CancelFunc
	receivedAt int64
	readyAt    int64
	lastError  string

	duplicates atomic.Int64
}

func NewNode(id string, cfg warmkit.GroupConfig) (*Node, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if _, ok := cfg.Peer(id); !ok {
		return nil, fmt.Errorf("group node %q is absent from config", id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	seed := cfg.RandomSeed + nodeSeed(id)
	n := &Node{
		id:      id,
		cfg:     cfg,
		engine:  workload.New(cfg.IndexKeys),
		reports: workload.NewReportStore(workload.NewEventSource(cfg.ReportSeed, cfg.EventsPerClient)),
		sender:  warmkit.NewGroupSender(cfg, seed),
		ctx:     ctx,
		cancel:  cancel,
		start:   make(chan struct{}),
		rng:     rand.New(rand.NewSource(seed + 1)),
	}
	if cfg.Algorithm == warmkit.GroupGossipPull {
		n.wg.Add(1)
		go n.pullLoop(ctx)
	}
	return n, nil
}

func nodeSeed(id string) int64 {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(id))
	return int64(hash.Sum64() & 0x7fffffffffffffff)
}

func (n *Node) StartWorkers() {
	n.startOnce.Do(func() { close(n.start) })
}

func (n *Node) Close() {
	n.cancel()
	n.mu.Lock()
	if n.runCancel != nil {
		n.runCancel()
	}
	n.mu.Unlock()
	n.runWG.Wait()
	n.wg.Wait()
	n.sender.Close()
}

func (n *Node) AcceptTask(ctx context.Context, task warmkit.WarmupTask) (bool, error) {
	if err := task.Validate(); err != nil {
		return false, err
	}
	n.mu.Lock()
	if n.current != nil {
		current := *n.current
		n.mu.Unlock()
		if current.SessionID == task.SessionID && task.Version <= current.Version {
			n.duplicates.Add(1)
			return false, nil
		}
		return false, errors.New("a different warmup task requires reset")
	}
	if err := n.reports.SetWorkSet(task.ClientIDs); err != nil {
		n.mu.Unlock()
		return false, err
	}
	taskCopy := task
	taskCopy.ClientIDs = append([]int64(nil), task.ClientIDs...)
	n.current = &taskCopy
	n.receivedAt = time.Now().UnixNano()
	runCtx, runCancel := context.WithCancel(n.ctx)
	n.runCancel = runCancel
	n.runWG.Add(2)
	go n.warm(runCtx, taskCopy)
	go n.disseminate(runCtx, taskCopy)
	n.mu.Unlock()
	return true, nil
}

func (n *Node) warm(ctx context.Context, task warmkit.WarmupTask) {
	defer n.runWG.Done()
	n.engine.WarmProfile(task.Profile)
	for _, clientID := range task.ClientIDs {
		if _, err := n.reports.Get(ctx, clientID); err != nil {
			n.recordError(err)
			return
		}
	}
	work := n.reports.WorkSnapshot()
	if work.Ready && work.ReadyAt != nil {
		n.mu.Lock()
		n.readyAt = work.ReadyAt.UnixNano()
		n.mu.Unlock()
	}
}

func (n *Node) disseminate(ctx context.Context, task warmkit.WarmupTask) {
	defer n.runWG.Done()
	switch n.cfg.Algorithm {
	case warmkit.GroupBroadcast:
		n.broadcast(ctx, task)
	case warmkit.GroupGossipPush, warmkit.GroupGossipPull:
		n.gossipLoop(ctx, task)
	}
}

func (n *Node) broadcast(ctx context.Context, task warmkit.WarmupTask) {
	forwarded, err := task.Forward()
	if err != nil {
		return
	}
	peer, _ := n.cfg.Peer(n.id)
	for _, neighbor := range peer.Neighbors {
		if err := n.sender.SendWithAttempts(ctx, neighbor, forwarded, task.MaxAttempts); err != nil && !errors.Is(err, warmkit.ErrGroupMessageLost) {
			n.recordError(err)
		}
	}
}

func (n *Node) gossipLoop(ctx context.Context, task warmkit.WarmupTask) {
	forwarded, err := task.Forward()
	if err != nil {
		return
	}
	n.pushRound(ctx, forwarded)
	ticker := time.NewTicker(time.Duration(n.cfg.RoundIntervalMs) * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			n.pushRound(ctx, forwarded)
		}
	}
}

func (n *Node) pushRound(ctx context.Context, task warmkit.WarmupTask) {
	for _, peerID := range n.randomPeers(n.cfg.Fanout) {
		if err := n.sender.SendWithAttempts(ctx, peerID, task, task.MaxAttempts); err != nil && !errors.Is(err, warmkit.ErrGroupMessageLost) {
			n.recordError(err)
		}
	}
}

func (n *Node) pullLoop(ctx context.Context) {
	defer n.wg.Done()
	select {
	case <-ctx.Done():
		return
	case <-n.start:
	}
	ticker := time.NewTicker(time.Duration(n.cfg.RoundIntervalMs) * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, peerID := range n.randomPeers(n.cfg.Fanout) {
				task, ok, err := n.sender.Pull(ctx, peerID)
				if err != nil {
					if !errors.Is(err, warmkit.ErrGroupMessageLost) {
						n.recordError(err)
					}
					continue
				}
				if ok {
					_, _ = n.AcceptTask(ctx, task)
				}
			}
		}
	}
}

func (n *Node) randomPeers(count int) []string {
	candidates := make([]string, 0, len(n.cfg.Nodes)-1)
	for _, peer := range n.cfg.Nodes {
		if peer.ID != n.id {
			candidates = append(candidates, peer.ID)
		}
	}
	n.randMu.Lock()
	n.rng.Shuffle(len(candidates), func(i, j int) {
		candidates[i], candidates[j] = candidates[j], candidates[i]
	})
	n.randMu.Unlock()
	if count > len(candidates) {
		count = len(candidates)
	}
	return candidates[:count]
}

func (n *Node) recordError(err error) {
	n.mu.Lock()
	n.lastError = err.Error()
	n.mu.Unlock()
}

func (n *Node) State() NodeState {
	n.mu.RLock()
	state := NodeState{
		ID:                 n.id,
		ReceivedAtUnixNano: n.receivedAt,
		ReadyAtUnixNano:    n.readyAt,
		LastError:          n.lastError,
		Duplicates:         n.duplicates.Load(),
	}
	if n.current != nil {
		state.SessionID = n.current.SessionID
		state.Version = n.current.Version
		state.Received = true
	}
	n.mu.RUnlock()
	work := n.reports.WorkSnapshot()
	state.Required = work.Required
	state.Completed = work.Completed
	if state.ReadyAtUnixNano == 0 && work.ReadyAt != nil {
		state.ReadyAtUnixNano = work.ReadyAt.UnixNano()
	}
	state.IndexCold = n.engine.SnapshotState().IndexCold
	state.Ready = work.Ready && !state.IndexCold
	stats := n.sender.Stats()
	state.Sent = stats.Sent
	state.Dropped = stats.Dropped
	state.SendFailures = stats.Failures
	return state
}

func (n *Node) CurrentTask() (warmkit.WarmupTask, bool) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	if n.current == nil {
		return warmkit.WarmupTask{}, false
	}
	task := *n.current
	task.ClientIDs = append([]int64(nil), task.ClientIDs...)
	return task, true
}

func (n *Node) Reset(ctx context.Context) error {
	n.mu.Lock()
	if n.runCancel != nil {
		n.runCancel()
		n.runCancel = nil
	}
	n.current = nil
	n.receivedAt = 0
	n.readyAt = 0
	n.lastError = ""
	n.duplicates.Store(0)
	n.mu.Unlock()
	n.runWG.Wait()
	n.reports.Reset()
	return n.engine.ResetCold()
}

func (n *Node) Control(ctx context.Context, clientID int64) (ControlResult, error) {
	result, err := n.reports.Get(ctx, clientID)
	if err != nil {
		return ControlResult{}, err
	}
	return ControlResult{
		ClientID:          clientID,
		CacheHit:          result.CacheHit,
		IndexCold:         n.engine.SnapshotState().IndexCold,
		BuildNs:           result.BuildNs,
		LookupNs:          result.LookupNs,
		CheckedAtUnixNano: time.Now().UnixNano(),
	}, nil
}

func (n *Node) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("POST /v1/group-warmup/tasks", n.handleTask)
	mux.HandleFunc("POST /v1/group-warmup/start", n.handleStart)
	mux.HandleFunc("GET /v1/group-warmup/sync", n.handleSync)
	mux.HandleFunc("GET /state", n.handleState)
	mux.HandleFunc("POST /reset", n.handleReset)
	mux.HandleFunc("GET /v1/group-warmup/control", n.handleControl)
	return mux
}

func (n *Node) handleTask(w http.ResponseWriter, r *http.Request) {
	var task warmkit.WarmupTask
	if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	accepted, err := n.AcceptTask(r.Context(), task)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]bool{"accepted": accepted})
}

func (n *Node) handleStart(w http.ResponseWriter, _ *http.Request) {
	n.StartWorkers()
	w.WriteHeader(http.StatusOK)
}

func (n *Node) handleSync(w http.ResponseWriter, _ *http.Request) {
	task, ok := n.CurrentTask()
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(task)
}

func (n *Node) handleState(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(n.State())
}

func (n *Node) handleReset(w http.ResponseWriter, r *http.Request) {
	if err := n.Reset(r.Context()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "reset"})
}

func (n *Node) handleControl(w http.ResponseWriter, r *http.Request) {
	clientID, err := strconv.ParseInt(r.URL.Query().Get("clientID"), 10, 64)
	if err != nil || clientID < 0 {
		http.Error(w, "clientID must be a non-negative integer", http.StatusBadRequest)
		return
	}
	result, err := n.Control(r.Context(), clientID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
