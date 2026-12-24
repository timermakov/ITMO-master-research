package groupwarm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"github.com/itmo-vkr/dwss/benchmark/internal/stats"
	"github.com/itmo-vkr/dwss/warmkit"
)

type managedProcess struct {
	cmd     *exec.Cmd
	alive   bool
	stopped bool
}

func (p *managedProcess) stop() {
	if p.stopped {
		return
	}
	p.stopped = true
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	if runtime.GOOS == "windows" {
		return
	}
	done := make(chan error, 1)
	go func() { done <- p.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		slog.Warn("process wait timeout after kill", slog.Int("pid", p.cmd.Process.Pid))
	}
}

type nodeState struct {
	ID                 string `json:"id"`
	SessionID          string `json:"sessionId"`
	Version            uint64 `json:"version"`
	Received           bool   `json:"received"`
	ReceivedAtUnixNano int64  `json:"receivedAtUnixNano"`
	Ready              bool   `json:"ready"`
	ReadyAtUnixNano    int64  `json:"readyAtUnixNano"`
	Required           int    `json:"required"`
	Completed          int    `json:"completed"`
	IndexCold          bool   `json:"indexCold"`
	Sent               int64  `json:"sent"`
	Dropped            int64  `json:"dropped"`
	SendFailures       int64  `json:"sendFailures"`
	Duplicates         int64  `json:"duplicates"`
	LastError          string `json:"lastError"`
}

type controlResult struct {
	CacheHit  bool  `json:"cacheHit"`
	IndexCold bool  `json:"indexCold"`
	BuildNs   int64 `json:"buildNs"`
	LookupNs  int64 `json:"lookupNs"`
}

type NodeResult struct {
	ID               string `json:"id"`
	PID              int    `json:"pid"`
	Alive            bool   `json:"alive"`
	Received         bool   `json:"received"`
	Ready            bool   `json:"ready"`
	ReceiveLatencyNs int64  `json:"receiveLatencyNs,omitempty"`
	ReadyLatencyNs   int64  `json:"readyLatencyNs,omitempty"`
	Required         int    `json:"required"`
	Completed        int    `json:"completed"`
	IndexCold        bool   `json:"indexCold"`
	ControlChecked   bool   `json:"controlChecked"`
	ControlCacheHit  bool   `json:"controlCacheHit"`
	ControlBuildNs   int64  `json:"controlBuildNs,omitempty"`
	ControlLookupNs  int64  `json:"controlLookupNs,omitempty"`
	Sent             int64  `json:"sent"`
	Dropped          int64  `json:"dropped"`
	SendFailures     int64  `json:"sendFailures"`
	Duplicates       int64  `json:"duplicates"`
	LastError        string `json:"lastError,omitempty"`
}

type CoverageSample struct {
	ElapsedNs     int64 `json:"elapsedNs"`
	Alive         int   `json:"alive"`
	ReceivedAlive int   `json:"receivedAlive"`
	ReadyAlive    int   `json:"readyAlive"`
}

type RunResult struct {
	SessionID         string           `json:"sessionId"`
	Config            RunConfig        `json:"config"`
	StartedAt         time.Time        `json:"startedAt"`
	FinishedAt        time.Time        `json:"finishedAt"`
	OriginSentAt      time.Time        `json:"originSentAt"`
	NodeBinarySHA256  string           `json:"nodeBinarySha256"`
	GoVersion         string           `json:"goVersion"`
	Platform          string           `json:"platform"`
	BuildRevision     string           `json:"buildRevision"`
	NumCPU            int              `json:"numCpu"`
	AliveNodes        int              `json:"aliveNodes"`
	ReceivedAlive     int              `json:"receivedAlive"`
	ReadyAlive        int              `json:"readyAlive"`
	ReadyAll          int              `json:"readyAll"`
	CoverageAlive     float64          `json:"coverageAlive"`
	CoverageAll       float64          `json:"coverageAll"`
	TimedOut          bool             `json:"timedOut"`
	T50ReadyNs        int64            `json:"t50ReadyNs"`
	T90ReadyNs        int64            `json:"t90ReadyNs"`
	T100ReadyNs       int64            `json:"t100ReadyNs"`
	P50ReceiveNs      int64            `json:"p50ReceiveNs"`
	P95ReceiveNs      int64            `json:"p95ReceiveNs"`
	P99ReceiveNs      int64            `json:"p99ReceiveNs"`
	T100ReceiveNs     int64            `json:"t100ReceiveNs"`
	P50ReadyNs        int64            `json:"p50ReadyNs"`
	P95ReadyNs        int64            `json:"p95ReadyNs"`
	P99ReadyNs        int64            `json:"p99ReadyNs"`
	Topology          TopologyStats    `json:"topology"`
	ControlHits       int              `json:"controlHits"`
	TotalSent         int64            `json:"totalSent"`
	TotalDropped      int64            `json:"totalDropped"`
	TotalSendFailures int64            `json:"totalSendFailures"`
	TotalDuplicates   int64            `json:"totalDuplicates"`
	Nodes             []NodeResult     `json:"nodes"`
	Samples           []CoverageSample `json:"samples"`
}

func Run(ctx context.Context, cfg RunConfig) (RunResult, error) {
	var result RunResult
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
		return result, err
	}
	group, err := cfg.GroupConfig()
	if err != nil {
		return result, err
	}
	cfg.NodeBinary, err = filepath.Abs(cfg.NodeBinary)
	if err != nil {
		return result, err
	}
	cfg.OutDir, err = filepath.Abs(cfg.OutDir)
	if err != nil {
		return result, err
	}
	if err := os.MkdirAll(cfg.OutDir, 0o755); err != nil {
		return result, err
	}
	clusterPath := filepath.Join(cfg.OutDir, "cluster.json")
	if err := writeJSON(clusterPath, group); err != nil {
		return result, err
	}
	result = RunResult{
		SessionID:     cfg.SessionID,
		Config:        cfg,
		StartedAt:     time.Now(),
		GoVersion:     runtime.Version(),
		Platform:      runtime.GOOS + "/" + runtime.GOARCH,
		NumCPU:        runtime.NumCPU(),
		BuildRevision: buildRevision(),
		Topology:      MeasureTopology(group.Nodes, cfg.Topology),
	}
	if data, err := os.ReadFile(cfg.NodeBinary); err == nil {
		result.NodeBinarySHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	}

	logFile, err := os.Create(filepath.Join(cfg.OutDir, "nodes.log"))
	if err != nil {
		return result, err
	}
	defer func() { _ = logFile.Close() }()
	processes := make(map[string]*managedProcess, len(group.Nodes))
	defer func() {
		for _, process := range processes {
			process.stop()
		}
	}()
	for _, peer := range group.Nodes {
		cmd := exec.Command(cfg.NodeBinary, "--config", clusterPath, "--id", peer.ID)
		cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
		cmd.Stdout = logFile
		cmd.Stderr = logFile
		if err := cmd.Start(); err != nil {
			return result, fmt.Errorf("start %s: %w", peer.ID, err)
		}
		processes[peer.ID] = &managedProcess{cmd: cmd, alive: true}
	}

	httpClient := &http.Client{Timeout: time.Duration(cfg.HTTPTimeoutMs) * time.Millisecond}
	startupCtx, cancelStartup := context.WithTimeout(ctx, time.Duration(cfg.StartupTimeoutMs)*time.Millisecond)
	defer cancelStartup()
	if err := waitAllHealthy(startupCtx, httpClient, group.Nodes); err != nil {
		return result, err
	}
	failed := selectFailures(group.Nodes, cfg.SourceID, cfg.FailureCount, cfg.RandomSeed, cfg.FailurePolicy)
	if cfg.FailureAtPercent == 0 {
		for id := range failed {
			processes[id].alive = false
			processes[id].stop()
		}
	}

	task := warmkit.WarmupTask{
		SessionID:            cfg.SessionID,
		Version:              1,
		OriginSentAtUnixNano: time.Now().UnixNano(),
		Profile:              warmkit.WorkloadProfile{Seed: cfg.TaskSeed, Samples: cfg.TaskSamples},
		ClientIDs:            makeClientIDs(cfg.WorkItems),
		TTL:                  cfg.TTL,
		MaxAttempts:          cfg.MaxAttempts,
	}
	result.OriginSentAt = time.Unix(0, task.OriginSentAtUnixNano)
	alive := alivePeers(group.Nodes, processes)
	if err := startAllWorkers(httpClient, cfg, alive); err != nil {
		return result, err
	}
	sender := warmkit.NewGroupSender(group, cfg.RandomSeed+1)
	defer sender.Close()
	reliableGroup := group
	reliableGroup.LossPercent = 0
	reliableSender := warmkit.NewGroupSender(reliableGroup, cfg.RandomSeed+2)
	defer reliableSender.Close()
	deadline := time.Now().Add(time.Duration(cfg.RunTimeoutMs) * time.Millisecond)
	runCtx, cancelRun := context.WithDeadline(ctx, deadline)
	defer cancelRun()
	directErrors := sendInitial(runCtx, sender, cfg, alive, task, reliableSender)
	states, samples := monitor(httpClient, cfg, group.Nodes, processes, failed, deadline)
	controls := controlAll(httpClient, cfg, alive)

	result.Samples = samples
	result.Nodes = collectNodeResults(group.Nodes, processes, states, controls, directErrors, task)
	result.FinishedAt = time.Now()
	directStats := sender.Stats()
	reliableStats := reliableSender.Stats()
	directStats.Sent += reliableStats.Sent
	directStats.Dropped += reliableStats.Dropped
	directStats.Failures += reliableStats.Failures
	aggregate(&result, directStats)
	if err := writeJSON(filepath.Join(cfg.OutDir, "result.json"), result); err != nil {
		return result, err
	}
	return result, nil
}

func waitAllHealthy(ctx context.Context, client *http.Client, nodes []warmkit.GroupPeer) error {
	errCh := make(chan error, len(nodes))
	var wg sync.WaitGroup
	for _, peer := range nodes {
		wg.Add(1)
		go func(peer warmkit.GroupPeer) {
			defer wg.Done()
			if err := waitHealthy(ctx, client, peer); err != nil {
				errCh <- fmt.Errorf("%s: %w", peer.ID, err)
			}
		}(peer)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return err
	}
	return nil
}

func waitHealthy(ctx context.Context, client *http.Client, peer warmkit.GroupPeer) error {
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+peer.HTTPAddr+"/healthz", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("health check timeout: %w", ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func selectFailures(nodes []warmkit.GroupPeer, sourceID string, count int, seed int64, policy string) map[string]bool {
	candidates := make([]string, 0, len(nodes))
	degrees := make(map[string]int, len(nodes))
	for _, node := range nodes {
		if node.ID != sourceID {
			candidates = append(candidates, node.ID)
			degrees[node.ID] = len(node.Neighbors)
		}
	}
	if policy == "highest-degree" {
		sort.Slice(candidates, func(i, j int) bool {
			if degrees[candidates[i]] == degrees[candidates[j]] {
				return candidates[i] < candidates[j]
			}
			return degrees[candidates[i]] > degrees[candidates[j]]
		})
	} else {
		rng := rand.New(rand.NewSource(seed))
		rng.Shuffle(len(candidates), func(i, j int) { candidates[i], candidates[j] = candidates[j], candidates[i] })
	}
	failed := make(map[string]bool, count)
	for _, id := range candidates[:count] {
		failed[id] = true
	}
	return failed
}

func alivePeers(nodes []warmkit.GroupPeer, processes map[string]*managedProcess) []warmkit.GroupPeer {
	alive := make([]warmkit.GroupPeer, 0, len(nodes))
	for _, peer := range nodes {
		if processes[peer.ID].alive {
			alive = append(alive, peer)
		}
	}
	return alive
}

func startAllWorkers(client *http.Client, cfg RunConfig, alive []warmkit.GroupPeer) error {
	errCh := make(chan error, len(alive))
	sem := make(chan struct{}, cfg.DirectConcurrency)
	var wg sync.WaitGroup
	for _, peer := range alive {
		wg.Add(1)
		go func(peer warmkit.GroupPeer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			resp, err := client.Post("http://"+peer.HTTPAddr+"/v1/group-warmup/start", "application/json", nil)
			if err != nil {
				errCh <- err
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("start workers on %s: %s", peer.ID, resp.Status)
			}
		}(peer)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		return err
	}
	return nil
}

func sendInitial(ctx context.Context, sender *warmkit.GroupSender, cfg RunConfig, alive []warmkit.GroupPeer, task warmkit.WarmupTask, sourceSender *warmkit.GroupSender) map[string]string {
	errorsByNode := make(map[string]string)
	var mu sync.Mutex
	record := func(id string, err error) {
		if err == nil {
			return
		}
		mu.Lock()
		errorsByNode[id] = err.Error()
		mu.Unlock()
	}
	switch cfg.Algorithm {
	case warmkit.GroupSinglecast:
		for _, peer := range alive {
			record(peer.ID, sender.SendWithAttempts(ctx, peer.ID, task, cfg.MaxAttempts))
		}
	case warmkit.GroupMulticast:
		sem := make(chan struct{}, cfg.DirectConcurrency)
		var wg sync.WaitGroup
		for _, peer := range alive {
			wg.Add(1)
			go func(peer warmkit.GroupPeer) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				record(peer.ID, sender.SendWithAttempts(ctx, peer.ID, task, cfg.MaxAttempts))
			}(peer)
		}
		wg.Wait()
	default:
		record(cfg.SourceID, sourceSender.SendWithAttempts(ctx, cfg.SourceID, task, cfg.MaxAttempts))
	}
	return errorsByNode
}

func monitor(client *http.Client, cfg RunConfig, nodes []warmkit.GroupPeer, processes map[string]*managedProcess, failed map[string]bool, deadline time.Time) (map[string]nodeState, []CoverageSample) {
	started := time.Now()
	var samples []CoverageSample
	var states map[string]nodeState
	failureInjected := cfg.FailureAtPercent == 0
	for {
		alive := alivePeers(nodes, processes)
		states = fetchStates(client, cfg, alive)
		sample := CoverageSample{ElapsedNs: time.Since(started).Nanoseconds(), Alive: len(alive)}
		for _, state := range states {
			if state.Received {
				sample.ReceivedAlive++
			}
			if state.Ready {
				sample.ReadyAlive++
			}
		}
		if !failureInjected && sample.Alive > 0 && sample.ReceivedAlive*100 >= cfg.FailureAtPercent*sample.Alive {
			for id := range failed {
				processes[id].alive = false
				processes[id].stop()
			}
			failureInjected = true
			alive = alivePeers(nodes, processes)
			sample.Alive = len(alive)
			states = fetchStates(client, cfg, alive)
			sample.ReceivedAlive = 0
			sample.ReadyAlive = 0
			for _, state := range states {
				if state.Received {
					sample.ReceivedAlive++
				}
				if state.Ready {
					sample.ReadyAlive++
				}
			}
		}
		samples = append(samples, sample)
		if sample.ReadyAlive == len(alive) || time.Now().After(deadline) {
			return states, samples
		}
		time.Sleep(time.Duration(cfg.PollIntervalMs) * time.Millisecond)
	}
}

func fetchStates(client *http.Client, cfg RunConfig, alive []warmkit.GroupPeer) map[string]nodeState {
	states := make(map[string]nodeState, len(alive))
	var mu sync.Mutex
	sem := make(chan struct{}, cfg.DirectConcurrency)
	var wg sync.WaitGroup
	for _, peer := range alive {
		wg.Add(1)
		go func(peer warmkit.GroupPeer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			resp, err := client.Get("http://" + peer.HTTPAddr + "/state")
			if err != nil {
				return
			}
			defer func() { _ = resp.Body.Close() }()
			var state nodeState
			if json.NewDecoder(resp.Body).Decode(&state) == nil {
				mu.Lock()
				states[peer.ID] = state
				mu.Unlock()
			}
		}(peer)
	}
	wg.Wait()
	return states
}

func controlAll(client *http.Client, cfg RunConfig, alive []warmkit.GroupPeer) map[string]controlResult {
	results := make(map[string]controlResult, len(alive))
	var mu sync.Mutex
	sem := make(chan struct{}, cfg.DirectConcurrency)
	var wg sync.WaitGroup
	for _, peer := range alive {
		wg.Add(1)
		go func(peer warmkit.GroupPeer) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			for attempt := 0; attempt < 2; attempt++ {
				resp, err := client.Get("http://" + peer.HTTPAddr + "/v1/group-warmup/control?clientID=0")
				if err != nil {
					continue
				}
				var result controlResult
				decodeErr := json.NewDecoder(resp.Body).Decode(&result)
				_ = resp.Body.Close()
				if decodeErr == nil && resp.StatusCode == http.StatusOK {
					mu.Lock()
					results[peer.ID] = result
					mu.Unlock()
					break
				}
			}
		}(peer)
	}
	wg.Wait()
	return results
}

func collectNodeResults(nodes []warmkit.GroupPeer, processes map[string]*managedProcess, states map[string]nodeState, controls map[string]controlResult, directErrors map[string]string, task warmkit.WarmupTask) []NodeResult {
	results := make([]NodeResult, 0, len(nodes))
	for _, peer := range nodes {
		process := processes[peer.ID]
		result := NodeResult{ID: peer.ID, PID: process.cmd.Process.Pid, Alive: process.alive, LastError: directErrors[peer.ID]}
		state, ok := states[peer.ID]
		if ok {
			result.Received = state.Received
			result.Ready = state.Ready
			result.Required = state.Required
			result.Completed = state.Completed
			result.IndexCold = state.IndexCold
			result.Sent = state.Sent
			result.Dropped = state.Dropped
			result.SendFailures = state.SendFailures
			result.Duplicates = state.Duplicates
			if state.LastError != "" {
				result.LastError = state.LastError
			}
			if state.ReceivedAtUnixNano > task.OriginSentAtUnixNano {
				result.ReceiveLatencyNs = state.ReceivedAtUnixNano - task.OriginSentAtUnixNano
			}
			if state.ReadyAtUnixNano > task.OriginSentAtUnixNano {
				result.ReadyLatencyNs = state.ReadyAtUnixNano - task.OriginSentAtUnixNano
			}
		}
		control, ok := controls[peer.ID]
		if ok {
			result.ControlChecked = true
			result.ControlCacheHit = control.CacheHit
			result.IndexCold = control.IndexCold
			result.ControlBuildNs = control.BuildNs
			result.ControlLookupNs = control.LookupNs
		}
		results = append(results, result)
	}
	return results
}

func aggregate(result *RunResult, directStats warmkit.GroupSenderStats) {
	result.AliveNodes = len(result.Nodes) - result.Config.FailureCount
	result.TotalSent = directStats.Sent
	result.TotalDropped = directStats.Dropped
	result.TotalSendFailures = directStats.Failures
	readyLatencies := make([]int64, 0, len(result.Nodes))
	receiveLatencies := make([]int64, 0, len(result.Nodes))
	for _, node := range result.Nodes {
		result.TotalSent += node.Sent
		result.TotalDropped += node.Dropped
		result.TotalSendFailures += node.SendFailures
		result.TotalDuplicates += node.Duplicates
		if node.Received {
			result.ReceivedAlive++
			if node.ReceiveLatencyNs > 0 {
				receiveLatencies = append(receiveLatencies, node.ReceiveLatencyNs)
			}
		}
		if node.Ready {
			result.ReadyAlive++
			readyLatencies = append(readyLatencies, node.ReadyLatencyNs)
		}
		if node.ControlChecked && node.ControlCacheHit {
			result.ControlHits++
		}
	}
	result.ReadyAll = result.ReadyAlive
	if result.AliveNodes > 0 {
		result.CoverageAlive = float64(result.ReadyAlive) / float64(result.AliveNodes)
	}
	result.CoverageAll = float64(result.ReadyAll) / float64(len(result.Nodes))
	result.TimedOut = result.ReadyAlive < result.AliveNodes
	sort.Slice(readyLatencies, func(i, j int) bool { return readyLatencies[i] < readyLatencies[j] })
	result.T50ReadyNs = coverageLatency(readyLatencies, result.AliveNodes, 0.50)
	result.T90ReadyNs = coverageLatency(readyLatencies, result.AliveNodes, 0.90)
	result.T100ReadyNs = coverageLatency(readyLatencies, result.AliveNodes, 1.00)
	sort.Slice(receiveLatencies, func(i, j int) bool { return receiveLatencies[i] < receiveLatencies[j] })
	result.T100ReceiveNs = coverageLatency(receiveLatencies, result.AliveNodes, 1.00)
	result.P50ReceiveNs = percentileNs(receiveLatencies, 0.50)
	result.P95ReceiveNs = percentileNs(receiveLatencies, 0.95)
	result.P99ReceiveNs = percentileNs(receiveLatencies, 0.99)
	result.P50ReadyNs = percentileNs(readyLatencies, 0.50)
	result.P95ReadyNs = percentileNs(readyLatencies, 0.95)
	result.P99ReadyNs = percentileNs(readyLatencies, 0.99)
}

func percentileNs(sorted []int64, probability float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	values := make([]float64, len(sorted))
	for index, value := range sorted {
		values[index] = float64(value)
	}
	return int64(stats.Percentile(values, probability))
}

func coverageLatency(sorted []int64, alive int, fraction float64) int64 {
	if alive == 0 {
		return 0
	}
	needed := int(float64(alive)*fraction + 0.999999)
	if len(sorted) < needed {
		return 0
	}
	return sorted[needed-1]
}

func makeClientIDs(count int) []int64 {
	ids := make([]int64, count)
	for i := range ids {
		ids[i] = int64(i)
	}
	return ids
}

func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			return setting.Value
		}
	}
	return ""
}
