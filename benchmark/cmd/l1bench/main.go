package main

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/itmo-vkr/dwss/benchmark/internal/coord"
	"github.com/itmo-vkr/dwss/warmkit"
)

type traceFile struct {
	Name      string  `json:"name"`
	ClientIDs []int64 `json:"clientIDs"`
}

type workSnapshot struct {
	Required  int        `json:"required"`
	Completed int        `json:"completed"`
	Ready     bool       `json:"ready"`
	ReadyAt   *time.Time `json:"readyAt,omitempty"`
}

type l1Snapshot struct {
	Entries  int   `json:"entries"`
	Bytes    int64 `json:"bytes"`
	Hits     int64 `json:"hits"`
	Misses   int64 `json:"misses"`
	Builds   int64 `json:"builds"`
	InFlight int   `json:"inFlight"`
}

type stateSnapshot struct {
	L1   l1Snapshot   `json:"l1"`
	Work workSnapshot `json:"work"`
}

type stateSample struct {
	ObservedAt time.Time     `json:"observedAt"`
	ElapsedNs  int64         `json:"elapsedNs"`
	State      stateSnapshot `json:"state"`
	Error      string        `json:"error,omitempty"`
}

type reportPayload struct {
	Report struct {
		P50 int64 `json:"p50"`
	} `json:"report"`
	CacheHit bool  `json:"cacheHit"`
	BuildNs  int64 `json:"buildNs"`
}

type metrics struct {
	Requests       int            `json:"requests"`
	OK             int            `json:"ok"`
	Failed         int            `json:"failed"`
	ErrorShare     float64        `json:"errorShare"`
	OfferedRPS     float64        `json:"offeredRps"`
	P50Ms          float64        `json:"p50Ms"`
	P95Ms          float64        `json:"p95Ms"`
	P99Ms          float64        `json:"p99Ms"`
	CacheHits      int            `json:"cacheHits"`
	CacheMisses    int            `json:"cacheMisses"`
	CacheUnknown   int            `json:"cacheUnknown"`
	CacheHitShare  float64        `json:"cacheHitShare"`
	Errors         map[string]int `json:"errors,omitempty"`
	ColdResponses  int            `json:"coldResponses,omitempty"`
	ColdBuildP50Ms float64        `json:"coldBuildP50Ms,omitempty"`
	ColdBuildP95Ms float64        `json:"coldBuildP95Ms,omitempty"`
}

type result struct {
	Protocol           string       `json:"protocol"`
	RunID              string       `json:"runId"`
	Mode               string       `json:"mode"`
	RPS                int          `json:"rps"`
	Clients            int          `json:"clients"`
	IndependentClients bool         `json:"independentClients"`
	TraceName          string       `json:"traceName"`
	TraceSHA256        string       `json:"traceSha256"`
	WorkItems          int          `json:"workItems"`
	StartedAt          time.Time    `json:"startedAt"`
	GitCommit          string       `json:"gitCommit"`
	GitDirty           bool         `json:"gitDirty"`
	GoVersion          string       `json:"goVersion"`
	Valid              bool         `json:"valid"`
	Message            string       `json:"message,omitempty"`
	ReadyMs            int64        `json:"readyMs"`
	ReadyNs            int64        `json:"readyNs"`
	ObservedReadyMs    int64        `json:"observedReadyMs"`
	DrainMs            int64        `json:"drainMs"`
	TrafficReadyMs     int64        `json:"trafficReadyMs"`
	TrafficReady       bool         `json:"trafficReady"`
	ActiveInstanceIDs  []string     `json:"activeInstanceIds"`
	ActiveCount        int          `json:"activeCount"`
	MirrorRatio        float64      `json:"mirrorRatio"`
	HoldSec            float64      `json:"holdSec"`
	Work               workSnapshot `json:"work"`
	L1                 l1Snapshot   `json:"l1"`
	FinalL1            l1Snapshot   `json:"finalL1"`
	Primary            metrics      `json:"primary"`
	Steady             metrics      `json:"steady"`
	WarmProbe          metrics      `json:"warmProbe"`
	RequestsFile       string       `json:"requestsFile"`
	RequestsSHA256     string       `json:"requestsSha256"`
	StatesFile         string       `json:"statesFile"`
	StatesSHA256       string       `json:"statesSha256"`
}

func main() {
	var cfg struct {
		mode, tracePath, out                                string
		activeURL, activeIDs, warmupURL, proxyURL, coordURL string
		zk, service                                         string
		rps, clients, probe                                 int
		probeSLOMs, mirrorRatio                             float64
		maxReady, drainTimeout, timeout, hold               time.Duration
		independent                                         bool
		worker                                              bool
		workerTarget, readyFile, startFile, stopFile        string
	}
	flag.StringVar(&cfg.mode, "mode", "", "control, p, or c")
	flag.StringVar(&cfg.tracePath, "trace", "", "JSON trace with clientIDs")
	flag.StringVar(&cfg.out, "out", "", "output JSON file")
	flag.StringVar(&cfg.activeURL, "active", "http://127.0.0.1:8080", "comma-separated active URLs")
	flag.StringVar(&cfg.activeIDs, "active-ids", "active-1", "comma-separated active instance IDs")
	flag.StringVar(&cfg.warmupURL, "warmup", "http://127.0.0.1:8081", "warmup URL")
	flag.StringVar(&cfg.proxyURL, "proxy", "http://127.0.0.1:8090", "proxy URL")
	flag.StringVar(&cfg.coordURL, "coord", "http://127.0.0.1:8091", "coordinator URL")
	flag.StringVar(&cfg.zk, "zk", "127.0.0.1:2181", "ZooKeeper endpoint")
	flag.StringVar(&cfg.service, "service", "loaded-service", "service name")
	flag.IntVar(&cfg.rps, "rps", 0, "total requests per second")
	flag.IntVar(&cfg.clients, "clients", 4, "logical clients")
	flag.IntVar(&cfg.probe, "probe", 20, "warm direct probe requests")
	flag.Float64Var(&cfg.probeSLOMs, "probe-slo-ms", 100, "warm probe P99 SLO in milliseconds")
	flag.Float64Var(&cfg.mirrorRatio, "mirror-ratio", 1, "shadow mirror ratio in (0, 1]")
	flag.DurationVar(&cfg.maxReady, "max-ready", 60*time.Second, "maximum time to ready")
	flag.DurationVar(&cfg.drainTimeout, "drain-timeout", 10*time.Second, "maximum time to drain report builds")
	flag.DurationVar(&cfg.hold, "hold", 0, "steady-state load duration after readiness")
	flag.DurationVar(&cfg.timeout, "timeout", 10*time.Second, "request timeout")
	flag.BoolVar(&cfg.independent, "independent-clients", false, "run each logical client in a separate process")
	flag.BoolVar(&cfg.worker, "worker", false, "run one load worker process")
	flag.StringVar(&cfg.workerTarget, "worker-target", "", "worker target URL")
	flag.StringVar(&cfg.readyFile, "ready-file", "", "worker ready marker")
	flag.StringVar(&cfg.startFile, "start-file", "", "shared worker start marker")
	flag.StringVar(&cfg.stopFile, "stop-file", "", "shared worker stop marker")
	flag.Parse()
	if cfg.worker {
		if cfg.workerTarget == "" || cfg.readyFile == "" || cfg.startFile == "" || cfg.stopFile == "" {
			fmt.Fprintln(os.Stderr, "worker target and marker files are required")
			os.Exit(2)
		}
		if err := runWorker(cfg.mode, cfg.workerTarget, cfg.tracePath, cfg.out, cfg.rps, cfg.timeout, cfg.zk, cfg.service, splitCSV(cfg.activeURL), splitCSV(cfg.activeIDs), cfg.warmupURL, cfg.readyFile, cfg.startFile, cfg.stopFile); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(cfg.mode, cfg.tracePath, cfg.out, cfg.activeURL, cfg.activeIDs, cfg.warmupURL, cfg.proxyURL, cfg.coordURL, cfg.zk, cfg.service, cfg.rps, cfg.clients, cfg.probe, cfg.probeSLOMs, cfg.mirrorRatio, cfg.maxReady, cfg.drainTimeout, cfg.hold, cfg.timeout, cfg.independent); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(mode, tracePath, out, activeURL, activeIDsCSV, warmupURL, proxyURL, coordURL, zk, service string, rps, clients, probe int, probeSLOMs, mirrorRatio float64, maxReady, drainTimeout, hold, timeout time.Duration, independent bool) error {
	if mode != "control" && mode != "p" && mode != "c" {
		return fmt.Errorf("mode must be control, p, or c")
	}
	if rps < 1 || clients < 1 || clients > rps || probe < 0 || out == "" {
		return fmt.Errorf("invalid rps, clients, probe, or out")
	}
	if hold < 0 || drainTimeout <= 0 || probeSLOMs <= 0 || mirrorRatio <= 0 || mirrorRatio > 1 {
		return fmt.Errorf("invalid hold, drain timeout, probe SLO, or mirror ratio")
	}
	activeURLs := splitCSV(activeURL)
	activeIDs := splitCSV(activeIDsCSV)
	if len(activeIDs) == 0 || len(activeIDs) != len(activeURLs) {
		return fmt.Errorf("active IDs and URLs must be non-empty and have equal length")
	}
	traceBytes, err := os.ReadFile(tracePath)
	if err != nil {
		return err
	}
	var trace traceFile
	if err := json.Unmarshal(traceBytes, &trace); err != nil {
		return err
	}
	if len(trace.ClientIDs) == 0 {
		return fmt.Errorf("trace has no clientIDs")
	}
	seen := make(map[int64]struct{}, len(trace.ClientIDs))
	for _, id := range trace.ClientIDs {
		if id < 0 {
			return fmt.Errorf("trace contains negative clientID")
		}
		if _, ok := seen[id]; ok {
			return fmt.Errorf("trace contains duplicate clientID %d", id)
		}
		seen[id] = struct{}{}
	}
	client := &http.Client{Timeout: timeout}
	if err := coord.BaselineMirror(coordURL, "active-1"); err != nil {
		return err
	}
	defer func() { _ = coord.BaselineMirror(coordURL, "active-1") }()

	target := warmupURL
	if mode == "p" || mode == "c" {
		for _, url := range activeURLs {
			for _, id := range trace.ClientIDs {
				if _, err := getReport(client, url, id); err != nil {
					return fmt.Errorf("prewarm active %s: %w", url, err)
				}
			}
		}
	}
	if err := resetSession(client, target, trace.ClientIDs); err != nil {
		return fmt.Errorf("reset target session: %w", err)
	}
	if mode == "p" || mode == "c" {
		if err := coord.MirrorConfig(coordURL, mirrorConfig(mirrorRatio, activeIDs)); err != nil {
			return fmt.Errorf("enable mirroring: %w", err)
		}
	}

	commit, dirty := gitState()
	startedAt := time.Now().UTC()
	res := result{
		Protocol: "l1-mvp-2", RunID: startedAt.Format("20060102T150405.000000000Z") + "-" + mode,
		Mode: mode, RPS: rps, Clients: clients, IndependentClients: independent,
		TraceName: trace.Name, TraceSHA256: fmt.Sprintf("%x", sha256.Sum256(traceBytes)),
		WorkItems: len(trace.ClientIDs), StartedAt: startedAt, GitCommit: commit,
		GitDirty: dirty, GoVersion: runtime.Version(), HoldSec: hold.Seconds(), MirrorRatio: mirrorRatio,
		ActiveInstanceIDs: append([]string(nil), activeIDs...), ActiveCount: len(activeIDs),
	}
	baseURL := warmupURL
	switch mode {
	case "p":
		baseURL = proxyURL
	case "c":
		baseURL = "http://clientroute"
	}
	startSignal := make(chan struct{})
	stopAttackers, closers, results, err := startAttacks(mode, baseURL, trace.ClientIDs, rps, clients, timeout, zk, service, activeURLs, activeIDs, warmupURL, startSignal, independent, tracePath, out)
	if err != nil {
		return fmt.Errorf("start attacks: %w", err)
	}
	defer func() {
		for _, closeClient := range closers {
			closeClient()
		}
	}()
	start := time.Now()
	close(startSignal)
	readyAt, observedReadyAt, stateSamples, message := waitReady(client, target, start, maxReady)
	stopAttackers()
	allPrimary := <-results
	for _, closeClient := range closers {
		closeClient()
	}
	closers = nil
	res.Valid = !readyAt.IsZero()
	if res.Valid {
		res.ReadyNs = readyAt.Sub(start).Nanoseconds()
		res.ReadyMs = readyAt.Sub(start).Milliseconds()
		res.ObservedReadyMs = observedReadyAt.Sub(start).Milliseconds()
	}
	res.Message = message
	state, stateErr := getState(client, target)
	if stateErr != nil {
		return stateErr
	}
	res.Work = state.Work
	res.L1 = state.L1
	attackDuration := time.Since(start)
	primary := allPrimary
	if res.Valid {
		primary = startedBefore(allPrimary, readyAt)
		attackDuration = readyAt.Sub(start)
	}
	res.Primary = summarize(primary, attackDuration.Seconds())
	drained := false
	var probeRecords []requestRecord
	if res.Valid {
		drainStart := time.Now()
		var drainSamples []stateSample
		drained, drainSamples = waitDrained(client, target, start, drainTimeout)
		res.DrainMs = time.Since(drainStart).Milliseconds()
		stateSamples = append(stateSamples, drainSamples...)
		warm, records, err := warmProbe(client, target, trace.ClientIDs, probe)
		if err != nil {
			return fmt.Errorf("warm probe: %w", err)
		}
		res.WarmProbe = warm
		probeRecords = records
	}
	res.TrafficReady = res.Valid && drained && res.WarmProbe.Failed == 0 && res.WarmProbe.P99Ms < probeSLOMs
	if res.TrafficReady {
		res.TrafficReadyMs = time.Since(start).Milliseconds()
	}
	if res.Valid && !drained {
		if res.Message != "" {
			res.Message += "; "
		}
		res.Message += "report builds did not drain before timeout"
	}

	records := requestRecords(allPrimary, "primary", readyAt, res.Valid)
	records = append(records, probeRecords...)
	if hold > 0 && res.Valid {
		steadySignal := make(chan struct{})
		steadyStopAttackers, steadyClosers, steadyResults, err := startAttacks(mode, baseURL, trace.ClientIDs, rps, clients, timeout, zk, service, activeURLs, activeIDs, warmupURL, steadySignal, independent, tracePath, out)
		if err != nil {
			return fmt.Errorf("start steady attacks: %w", err)
		}
		defer func() {
			for _, closeClient := range steadyClosers {
				closeClient()
			}
		}()
		close(steadySignal)
		time.Sleep(hold)
		steadyStopAttackers()
		steady := <-steadyResults
		res.Steady = summarize(steady, hold.Seconds())
		records = append(records, requestRecords(steady, "steady", time.Time{}, true)...)
		for _, closeClient := range steadyClosers {
			closeClient()
		}
		steadyClosers = nil
	}
	if finalState, err := getState(client, target); err == nil {
		res.FinalL1 = finalState.L1
	} else {
		res.FinalL1 = res.L1
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	requestsName := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out)) + ".requests.json"
	rawData, err := json.MarshalIndent(map[string]any{"runId": res.RunID, "records": records}, "", "  ")
	if err != nil {
		return err
	}
	rawData = append(rawData, '\n')
	if err := os.WriteFile(filepath.Join(filepath.Dir(out), requestsName), rawData, 0o644); err != nil {
		return err
	}
	res.RequestsFile = requestsName
	res.RequestsSHA256 = fmt.Sprintf("%x", sha256.Sum256(rawData))
	statesName := strings.TrimSuffix(filepath.Base(out), filepath.Ext(out)) + ".states.json"
	statesData, err := json.MarshalIndent(map[string]any{"runId": res.RunID, "records": stateSamples}, "", "  ")
	if err != nil {
		return err
	}
	statesData = append(statesData, '\n')
	if err := os.WriteFile(filepath.Join(filepath.Dir(out), statesName), statesData, 0o644); err != nil {
		return err
	}
	res.StatesFile = statesName
	res.StatesSHA256 = fmt.Sprintf("%x", sha256.Sum256(statesData))
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("mode=%s rps=%d valid=%t ready=%dms offered=%.1f p99=%.2fms errors=%d\n", mode, rps, res.Valid, res.ReadyMs, res.Primary.OfferedRPS, res.Primary.P99Ms, res.Primary.Failed)
	return nil
}

func mirrorConfig(ratio float64, activeIDs []string) warmkit.MirrorConfig {
	return warmkit.MirrorConfig{
		Enabled: true, Ratio: ratio, ActiveInstanceID: activeIDs[0], ActiveInstanceIDs: append([]string(nil), activeIDs...), TargetInstanceID: "warmup-1",
	}
}

func splitCSV(raw string) []string {
	var values []string
	for _, item := range strings.Split(raw, ",") {
		if value := strings.TrimSpace(item); value != "" {
			values = append(values, value)
		}
	}
	return values
}

func gitState() (string, bool) {
	commit := "unknown"
	if output, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output(); err == nil {
		commit = strings.TrimSpace(string(output))
	}
	dirty := false
	if output, err := exec.Command("git", "status", "--porcelain").Output(); err == nil {
		dirty = len(strings.TrimSpace(string(output))) > 0
	}
	return commit, dirty
}
