package experiment

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/itmo-vkr/dwss/benchmark/internal/cold"
	"github.com/itmo-vkr/dwss/benchmark/internal/coord"
	"github.com/itmo-vkr/dwss/benchmark/internal/probe"
	"github.com/itmo-vkr/dwss/benchmark/internal/profile"
	"github.com/itmo-vkr/dwss/benchmark/internal/routes"
)

// RoutePairResult compares routes over paired cycles: one run per route per
// cycle, so host drift hits both routes in the same window.
type RoutePairResult struct {
	Scenario            string      `json:"scenario"`
	Clients             int         `json:"clients"`
	Reps                int         `json:"reps"`
	P                   RouteResult `json:"routeP"`
	C                   RouteResult `json:"routeC"`
	TFirstDeltasNs      []int64     `json:"tFirstDeltasNs"`
	MedianTFirstDeltaNs int64       `json:"medianTFirstDeltaNs"`
	ServerP50DeltasNs   []int64     `json:"serverP50DeltasNs"`
}

// RunRoutesPaired runs route P and C alternately, reps cycles each, and reports
// medians per route plus per-cycle paired deltas (C minus P).
func RunRoutesPaired(ctx context.Context, m profile.Manifest) (RoutePairResult, error) {
	res := RoutePairResult{Scenario: "routes-paired", Clients: m.Clients, Reps: m.RouteReps}
	var pRuns, cRuns []RouteResult
	for cycle := 1; cycle <= m.RouteReps; cycle++ {
		for _, route := range []string{"p", "c"} {
			log.Printf("[routes-paired] cycle %d/%d route %s", cycle, m.RouteReps, route)
			r, err := RunRouteScenario(ctx, m, route)
			if err != nil {
				return res, err
			}
			if route == "p" {
				pRuns = append(pRuns, r)
			} else {
				cRuns = append(cRuns, r)
			}
		}
		res.TFirstDeltasNs = append(res.TFirstDeltasNs, cRuns[len(cRuns)-1].TFirstNs-pRuns[len(pRuns)-1].TFirstNs)
		res.ServerP50DeltasNs = append(res.ServerP50DeltasNs, cRuns[len(cRuns)-1].ServerP50Ns-pRuns[len(pRuns)-1].ServerP50Ns)
	}
	res.P = medianRouteResult(pRuns)
	res.C = medianRouteResult(cRuns)
	res.MedianTFirstDeltaNs = medianInt64(res.TFirstDeltasNs)
	log.Printf("[routes-paired] medians: P tFirst=%dµs serverP50=%dµs | C tFirst=%dµs serverP50=%dµs | median delta tFirst=%dµs",
		res.P.TFirstNs/1000, res.P.ServerP50Ns/1000, res.C.TFirstNs/1000, res.C.ServerP50Ns/1000, res.MedianTFirstDeltaNs/1000)
	return res, nil
}

func medianInt64(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := make([]int64, len(v))
	copy(s, v)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// medianRouteResult aggregates per-cycle results by median of each metric.
func medianRouteResult(runs []RouteResult) RouteResult {
	if len(runs) == 0 {
		return RouteResult{}
	}
	out := RouteResult{
		Scenario: runs[0].Scenario,
		Route:    runs[0].Route,
		Clients:  runs[0].Clients,
	}
	out.TReadyMs = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.TReadyMs }))
	out.MeasurementSec = medianFloat(mapFloat(runs, func(r RouteResult) float64 { return r.MeasurementSec }))
	out.RequestsStarted = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.RequestsStarted }))
	out.OfferedRPS = medianFloat(mapFloat(runs, func(r RouteResult) float64 { return r.OfferedRPS }))
	out.DrainCompleted = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.DrainCompleted }))
	out.Valid = true
	for _, r := range runs {
		if !r.Valid {
			out.Valid = false
		}
	}
	out.TFirstNs = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.TFirstNs }))
	out.P50Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.P50Ns }))
	out.P95Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.P95Ns }))
	out.P99Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.P99Ns }))
	out.ServerP50Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ServerP50Ns }))
	out.ServerP95Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ServerP95Ns }))
	out.ServerP99Ns = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ServerP99Ns }))
	out.RequestsOK = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.RequestsOK }))
	out.RequestsFailed = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.RequestsFailed }))
	out.ShadowCountAtProbe = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ShadowCountAtProbe }))
	total := out.RequestsOK + out.RequestsFailed
	if total > 0 {
		out.ErrorShare = float64(out.RequestsFailed) / float64(total)
	}
	out.ShadowExpected = medianFloat(mapFloat(runs, func(r RouteResult) float64 { return r.ShadowExpected }))
	if out.ShadowExpected > 0 {
		out.ShadowFidelity = float64(out.ShadowCountAtProbe) / out.ShadowExpected
	}
	out.ShadowSent = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ShadowSent }))
	out.ShadowErrors = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ShadowErrors }))
	out.ShadowDropped = medianInt64(mapInt64(runs, func(r RouteResult) int64 { return r.ShadowDropped }))
	return out
}

func mapInt64(runs []RouteResult, f func(RouteResult) int64) []int64 {
	out := make([]int64, len(runs))
	for i, r := range runs {
		out[i] = f(r)
	}
	return out
}

func mapFloat(runs []RouteResult, f func(RouteResult) float64) []float64 {
	out := make([]float64, len(runs))
	for i, r := range runs {
		out[i] = f(r)
	}
	return out
}

func medianFloat(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := make([]float64, len(v))
	copy(s, v)
	sort.Float64s(s)
	return s[len(s)/2]
}

// RatioSample is the coordinator mirror configuration at one point in time.
type RatioSample struct {
	Sec     float64 `json:"sec"`
	Enabled bool    `json:"enabled"`
	Ratio   float64 `json:"ratio"`
	Active  string  `json:"activeInstanceId"`
	Target  string  `json:"targetInstanceId"`
}

// RouteResult is the outcome of one route scenario run (route-p or route-c).
type RouteResult struct {
	Scenario           string                  `json:"scenario"`
	Route              string                  `json:"route"`
	MirrorRatio        float64                 `json:"mirrorRatio"`
	Clients            int                     `json:"clients"`
	SessionID          string                  `json:"sessionId"`
	TReadyMs           int64                   `json:"tReadyMs"`
	LoadgenDurationMs  int64                   `json:"loadgenDurationMs"`
	MeasurementSec     float64                 `json:"measurementSec"`
	RequestsStarted    int64                   `json:"requestsStarted"`
	OfferedRPS         float64                 `json:"offeredRps"`
	DrainCompleted     int64                   `json:"drainCompleted"`
	Valid              bool                    `json:"valid"`
	ValidationIssues   []string                `json:"validationIssues,omitempty"`
	Warnings           []string                `json:"warnings,omitempty"`
	RequestsOK         int64                   `json:"requestsOk"`
	RequestsFailed     int64                   `json:"requestsFailed"`
	ErrorShare         float64                 `json:"errorShare"`
	P50Ns              int64                   `json:"p50Ns"`
	P95Ns              int64                   `json:"p95Ns"`
	P99Ns              int64                   `json:"p99Ns"`
	ShadowCountAtProbe int64                   `json:"shadowCountAtProbe"`
	ShadowExpected     float64                 `json:"shadowExpected"`
	ShadowFidelity     float64                 `json:"shadowFidelity"`
	ShadowSent         int64                   `json:"shadowSent"`
	ShadowErrors       int64                   `json:"shadowErrors"`
	ShadowDropped      int64                   `json:"shadowDropped"`
	ServerP50Ns        int64                   `json:"serverP50Ns"`
	ServerP95Ns        int64                   `json:"serverP95Ns"`
	ServerP99Ns        int64                   `json:"serverP99Ns"`
	TFirstNs           int64                   `json:"tFirstNs"`
	Series             []probe.Sample          `json:"series,omitempty"`
	Timeline           []routes.TimelineBucket `json:"timeline,omitempty"`
	Phases             []routes.PhaseResult    `json:"phases,omitempty"`
	RatioTimeline      []RatioSample           `json:"ratioTimeline,omitempty"`
	ErrorBreakdown     map[string]int64        `json:"errorBreakdown,omitempty"`
	ErrorExamples      map[string]string       `json:"errorExamples,omitempty"`
	ResourceStats      []ContainerStat         `json:"resourceStats,omitempty"`
	BenchCPU           []BenchCPUStat          `json:"benchCpu,omitempty"`
	BenchRuntime       []BenchRuntimeStat      `json:"benchRuntime,omitempty"`
}

// FailureResult is the outcome of one failure scenario (fail-*).
type FailureResult struct {
	Scenario          string  `json:"scenario"`
	Route             string  `json:"route"`
	Clients           int     `json:"clients"`
	PauseSec          int     `json:"pauseSec,omitempty"`
	OKBefore          int64   `json:"okBefore"`
	FailBefore        int64   `json:"failBefore"`
	OKDuring          int64   `json:"okDuring"`
	FailDuring        int64   `json:"failDuring"`
	OKAfter           int64   `json:"okAfter"`
	FailAfter         int64   `json:"failAfter"`
	ErrorShareDuring  float64 `json:"errorShareDuring"`
	Recovered         bool    `json:"recovered"`
	RecoveryDetail    string  `json:"recoveryDetail,omitempty"`
	LoadgenDurationMs int64   `json:"loadgenDurationMs"`
}

// RunRouteScenario measures one mirroring route: reset, warmup session with load
// driven over the route by m.Clients clients, then T_first probe series.
func RunRouteScenario(ctx context.Context, m profile.Manifest, route string) (RouteResult, error) {
	res := RouteResult{Scenario: "route-" + route, Route: route, Clients: m.Clients}
	if err := cold.ResetWarmup(m.WarmupURL); err != nil {
		return res, err
	}
	time.Sleep(200 * time.Millisecond)
	m.Cooldown()
	if err := coord.BaselineMirror(m.CoordURL, m.ActiveInst); err != nil {
		return res, err
	}

	rec := routes.NewRecorder()

	attacks, closers, err := buildAttacks(ctx, m, route, rec)
	if err != nil {
		return res, err
	}
	defer func() {
		for _, cl := range closers {
			cl()
		}
	}()

	sid, err := coord.StartSession(m.CoordURL, m.TargetInst, m.ActiveInst, m.ReadyAfter)
	if err != nil {
		return res, err
	}
	res.SessionID = sid
	sessionStart := time.Now()

	var statMu sync.Mutex
	statCtx, stopStats := context.WithCancel(ctx)
	defer stopStats()
	var statWG sync.WaitGroup
	statWG.Add(3)
	go func() {
		defer statWG.Done()
		sampleContainers(statCtx, sessionStart, &res.ResourceStats, &statMu)
	}()
	go func() {
		defer statWG.Done()
		sampleSelfCPU(statCtx, &res.BenchCPU, &res.BenchRuntime, &statMu)
	}()
	go func() {
		defer statWG.Done()
		sampleMirrorConfig(statCtx, m.CoordURL, sessionStart, &res.RatioTimeline, &statMu)
	}()
	log.Printf("[%s] session %s started; clients=%d rps=%d", res.Scenario, sid, m.Clients, m.RPS)

	loadCtx, cancel := context.WithTimeout(ctx, time.Duration(m.TotalLoadSec()+90)*time.Second)
	done := make(chan struct{})
	go func() {
		routes.RunVegeta(loadCtx, attacks)
		close(done)
	}()

	if err := coord.WaitSessionHolding(m.CoordURL, sid, m.TotalLoadSec()+60); err != nil {
		cancel()
		<-done
		return res, err
	}
	res.TReadyMs = time.Since(sessionStart).Milliseconds()
	log.Printf("[%s] session %s holding at %dms", res.Scenario, sid, res.TReadyMs)

	readyAt := sessionStart.Add(time.Duration(res.TReadyMs) * time.Millisecond)
	windowEnd := readyAt
	if m.FixedWindowSec > 0 {
		windowEnd = sessionStart.Add(time.Duration(m.FixedWindowSec) * time.Second)
		log.Printf("[%s] fixed window: holding load until %ds", res.Scenario, m.FixedWindowSec)
		if !sleepUntil(ctx, windowEnd) {
			cancel()
			<-done
			return res, ctx.Err()
		}
	}

	cancel()
	<-done
	stopStats()
	statWG.Wait()
	res.LoadgenDurationMs = time.Since(sessionStart).Milliseconds()
	collectShadowMetrics(attacks, &res)

	if err := coord.CompleteSession(m.CoordURL, sid); err != nil {
		return res, err
	}
	if err := cold.WaitReady(m.WarmupURL, 120*time.Second); err != nil {
		return res, err
	}
	m.PostLoadSettle()

	measurement := rec.Phase("measurement", sessionStart, windowEnd, sessionStart)
	res.MeasurementSec = windowEnd.Sub(sessionStart).Seconds()
	res.RequestsStarted = measurement.RequestsStarted
	res.RequestsOK = measurement.RequestsOK
	res.RequestsFailed = measurement.RequestsFailed
	res.ErrorShare = measurement.ErrorShare
	res.P50Ns, res.P95Ns, res.P99Ns = measurement.P50Ns, measurement.P95Ns, measurement.P99Ns
	res.ServerP50Ns, res.ServerP95Ns, res.ServerP99Ns = measurement.ServerP50Ns, measurement.ServerP95Ns, measurement.ServerP99Ns
	res.ErrorBreakdown = measurement.ErrorBreakdown
	res.ErrorExamples = rec.ErrorExamples()
	res.DrainCompleted = rec.DrainCompleted(windowEnd)
	res.Timeline = rec.Timeline(sessionStart)
	if res.MeasurementSec > 0 {
		res.OfferedRPS = float64(res.RequestsStarted) / res.MeasurementSec
	}
	if readyAt.After(sessionStart) && windowEnd.After(readyAt) {
		res.Phases = []routes.PhaseResult{
			rec.Phase("warmup", sessionStart, readyAt, sessionStart),
			rec.Phase("hold", readyAt, windowEnd, sessionStart),
		}
	} else {
		res.Phases = []routes.PhaseResult{measurement}
	}
	res.Valid = true
	if res.RequestsStarted == 0 {
		res.Valid = false
		res.ValidationIssues = append(res.ValidationIssues, "no_requests_started")
	}
	if res.ErrorBreakdown["no_active"] > 0 {
		res.Valid = false
		res.ValidationIssues = append(res.ValidationIssues, "client_topology_lost")
	}
	if res.OfferedRPS < 0.95*float64(m.RPS) {
		res.Warnings = append(res.Warnings, "offered_rps_below_95_percent")
	}
	if res.DrainCompleted > 0 {
		res.Warnings = append(res.Warnings, "requests_completed_after_window")
	}

	snap, err := FetchState(m.WarmupURL)
	if err != nil {
		return res, err
	}
	res.ShadowCountAtProbe = snap.Warmkit.ShadowCount
	res.ShadowExpected = expectedShadows(m, res.MeasurementSec, float64(res.TReadyMs)/1000)
	if res.ShadowExpected > 0 {
		res.ShadowFidelity = float64(res.ShadowCountAtProbe) / res.ShadowExpected
	}

	samples, err := probe.TSeries(m.WarmupURL, m.Profile, m.ProbeRequests)
	if err != nil {
		return res, err
	}
	res.Series = samples
	res.TFirstNs = samples[0].WorkloadNs
	log.Printf("[%s] done: tReady=%dms tFirst=%dµs ok=%d fail=%d shadow=%d/%.0f (fidelity %.2f)",
		res.Scenario, res.TReadyMs, res.TFirstNs/1000, res.RequestsOK, res.RequestsFailed,
		res.ShadowCountAtProbe, res.ShadowExpected, res.ShadowFidelity)
	return res, nil
}

func collectShadowMetrics(attacks []*routes.Attack, res *RouteResult) {
	for _, attack := range attacks {
		if attack.ShadowMetrics == nil {
			continue
		}
		snapshot := attack.ShadowMetrics()
		res.ShadowSent += snapshot.Sent
		res.ShadowErrors += snapshot.Errors
		res.ShadowDropped += snapshot.Dropped
	}
	if res.ShadowErrors > 0 {
		res.Warnings = append(res.Warnings, "shadow_request_errors")
	}
	if res.ShadowDropped > 0 {
		res.Warnings = append(res.Warnings, "shadow_requests_dropped")
	}
}

func buildAttacks(ctx context.Context, m profile.Manifest, route string, rec *routes.Recorder) ([]*routes.Attack, []func(), error) {
	path := fmt.Sprintf("/work?seed=%d&samples=%d", m.Seed, m.Samples)
	switch route {
	case "d":
		return routes.DirectAttacks(m.ActiveURL, path, m.Clients, m.RPS, m.RequestTimeout(), m.MaxWorkersPerClient, rec), nil, nil
	case "p":
		return routes.ProxyAttacks(m.ProxyURL, path, m.Clients, m.RPS, m.RequestTimeout(), m.MaxWorkersPerClient, rec), nil, nil
	case "c":
		attacks, closers, err := routes.ClientAttacks(ctx, m.ZKEndpoints, m.ServiceName, path, m.Clients, m.RPS, m.RequestTimeout(), m.MaxWorkersPerClient, m.ShadowMaxInFlight, resolveFromManifest(m), rec)
		if err != nil {
			return nil, nil, err
		}
		return attacks, closers, nil
	default:
		return nil, nil, fmt.Errorf("unknown route %q", route)
	}
}

// resolveFromManifest maps cluster-internal instance addresses to host-reachable
// ones using the manifest URLs (the bench runs outside the compose network).
func resolveFromManifest(m profile.Manifest) func(string) string {
	mapping := map[string]string{}
	if host := hostOf(m.ActiveURL); host != "" {
		mapping["loaded-service-active:8080"] = host
	}
	if host := hostOf(m.WarmupURL); host != "" {
		mapping["loaded-service-warmup:8081"] = host
	}
	return func(addr string) string {
		if h, ok := mapping[addr]; ok {
			return h
		}
		return addr
	}
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// expectedShadows integrates the coordinator ramp over the load duration.
// The coordinator ramps by schedule until the instance is ready (tReadySec),
// then holds ratio 1.0 until the session is completed; the ramp shape follows
// the configured mode: steps, fixed, or linear.
func expectedShadows(m profile.Manifest, elapsedSec, tReadySec float64) float64 {
	parts := strings.Split(m.RampSteps, ",")
	stepsCount := len(parts)
	interval := float64(m.RampIntervalSec)
	rps := float64(m.RPS)
	if stepsCount == 0 || interval <= 0 || rps <= 0 {
		return 0
	}
	ratios := make([]float64, 0, stepsCount)
	for _, p := range parts {
		v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
		if err != nil {
			return 0
		}
		ratios = append(ratios, v)
	}
	ratioAt := func(i int) float64 {
		switch m.RampMode {
		case "fixed":
			return m.RampFixed
		case "linear":
			return m.RampLinearTarget * float64(i+1) / float64(stepsCount)
		default:
			return ratios[i]
		}
	}

	rampTime := tReadySec
	if rampTime > elapsedSec {
		rampTime = elapsedSec
	}
	if maxRamp := float64(stepsCount) * interval; rampTime > maxRamp {
		rampTime = maxRamp
	}
	var expected float64
	for i := 0; i < stepsCount; i++ {
		d := interval
		if rampTime < d {
			d = rampTime
		}
		if d <= 0 {
			break
		}
		expected += rps * ratioAt(i) * d
		rampTime -= interval
	}
	if hold := elapsedSec - tReadySec; hold > 0 {
		expected += rps * hold
	}
	return expected
}

// RunFailureScenario measures route behavior across a failure window:
// 10 s of load, fault injection, recovery, 10 s of post-fault load.
func RunFailureScenario(ctx context.Context, m profile.Manifest, scenario string) (FailureResult, error) {
	res := FailureResult{Scenario: scenario}
	route, err := failureRoute(scenario)
	if err != nil {
		return res, err
	}
	res.Route = route
	res.Clients = m.Clients
	if strings.HasPrefix(scenario, "fail-zk") {
		res.PauseSec = m.ZKPauseSec
	}

	rec := routes.NewRecorder()
	attacks, closers, err := buildAttacks(ctx, m, route, rec)
	if err != nil {
		return res, err
	}
	defer func() {
		for _, cl := range closers {
			cl()
		}
	}()

	loadStart := time.Now()

	failAt := loadStart.Add(10 * time.Second)
	recoverAt := failAt.Add(10 * time.Second)
	if strings.HasPrefix(scenario, "fail-zk") {
		recoverAt = failAt.Add(time.Duration(m.ZKPauseSec) * time.Second)
	}
	endAt := recoverAt.Add(10 * time.Second)

	loadCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		routes.RunVegeta(loadCtx, attacks)
		close(done)
	}()

	var victim *routes.Attack
	if strings.HasPrefix(scenario, "fail-client") && len(attacks) > 1 {
		victim = attacks[len(attacks)-1]
	}

	if !sleepUntil(ctx, failAt) {
		cancel()
		<-done
		return res, ctx.Err()
	}
	injectErr := injectFault(scenario, m, victim)
	if injectErr != nil {
		cancel()
		<-done
		return res, injectErr
	}
	log.Printf("[%s] fault injected at %s", scenario, time.Now().Format(time.RFC3339))

	if !sleepUntil(ctx, recoverAt) {
		cancel()
		<-done
		return res, ctx.Err()
	}
	res.RecoveryDetail = recoverFault(scenario, m)
	res.Recovered = res.RecoveryDetail == ""
	log.Printf("[%s] recovery at %s: %s", scenario, time.Now().Format(time.RFC3339), res.RecoveryDetail)

	sleepUntil(ctx, endAt)
	cancel()
	<-done
	res.LoadgenDurationMs = time.Since(loadStart).Milliseconds()

	res.OKBefore, res.FailBefore = rec.Window(loadStart, failAt)
	res.OKDuring, res.FailDuring = rec.Window(failAt, recoverAt)
	res.OKAfter, res.FailAfter = rec.Window(recoverAt, endAt.Add(2*time.Second))
	if total := res.OKDuring + res.FailDuring; total > 0 {
		res.ErrorShareDuring = float64(res.FailDuring) / float64(total)
	}

	if strings.HasPrefix(scenario, "fail-zk") && m.ZKPauseSec >= 35 {
		res.RecoveryDetail += recoverStackAfterZKLoss()
	}
	log.Printf("[%s] ok before/during/after: %d/%d/%d, errors: %d/%d/%d",
		scenario, res.OKBefore, res.OKDuring, res.OKAfter, res.FailBefore, res.FailDuring, res.FailAfter)
	return res, nil
}

func failureRoute(scenario string) (string, error) {
	switch scenario {
	case "fail-proxy":
		return "p", nil
	case "fail-client-p":
		return "p", nil
	case "fail-client-c":
		return "c", nil
	case "fail-zk-p":
		return "p", nil
	case "fail-zk-c":
		return "c", nil
	default:
		return "", fmt.Errorf("unknown failure scenario %q", scenario)
	}
}

// injectFault applies the failure: stop proxy, stop one client, or pause ZooKeeper.
func injectFault(scenario string, m profile.Manifest, victim *routes.Attack) error {
	switch scenario {
	case "fail-proxy":
		return docker("stop", m.ProxyContainer)
	case "fail-client-p", "fail-client-c":
		if victim != nil {
			victim.Stop()
		}
		return nil
	case "fail-zk-p", "fail-zk-c":
		return docker("pause", m.ZKContainer)
	default:
		return fmt.Errorf("unknown failure scenario %q", scenario)
	}
}

func recoverFault(scenario string, m profile.Manifest) string {
	var err error
	switch scenario {
	case "fail-proxy":
		err = docker("start", m.ProxyContainer)
	case "fail-zk-p", "fail-zk-c":
		err = docker("unpause", m.ZKContainer)
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// recoverStackAfterZKLoss restarts service containers whose ephemeral nodes died
// with the ZK session timeout, then waits for the warmup instance to respond.
func recoverStackAfterZKLoss() string {
	names := os.Getenv("DWSS_BENCH_SERVICE_CONTAINERS")
	if names == "" {
		names = "deploy-loaded-service-active-1,deploy-loaded-service-warmup-1,deploy-mirror-proxy-1,deploy-warmup-coordinator-1"
	}
	for _, name := range strings.Split(names, ",") {
		if err := docker("restart", strings.TrimSpace(name)); err != nil {
			return fmt.Sprintf("; stack recovery failed at %s: %v", name, err)
		}
	}
	return "; stack restarted after zk session loss"
}

func docker(args ...string) error {
	cmd := exec.Command("docker", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func sleepUntil(ctx context.Context, t time.Time) bool {
	d := time.Until(t)
	if d <= 0 {
		return true
	}
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}

func sampleMirrorConfig(ctx context.Context, coordURL string, start time.Time, out *[]RatioSample, mu *sync.Mutex) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		cfg, err := coord.CurrentMirror(coordURL)
		if err == nil {
			mu.Lock()
			*out = append(*out, RatioSample{
				Sec: time.Since(start).Seconds(), Enabled: cfg.Enabled, Ratio: cfg.Ratio,
				Active: cfg.ActiveInstanceID, Target: cfg.TargetInstanceID,
			})
			mu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// ContainerStat is one docker stats sample of a stand container.
type ContainerStat struct {
	Sec        float64 `json:"sec"`
	Name       string  `json:"name"`
	CPUPercent float64 `json:"cpuPercent"`
	MemMiB     float64 `json:"memMiB"`
}

// sampleContainers records docker stats for the stand containers every second
// until ctx ends. Sampling errors are skipped silently (metrics best-effort).
func sampleContainers(ctx context.Context, start time.Time, out *[]ContainerStat, mu *sync.Mutex) {
	names := os.Getenv("DWSS_BENCH_STAT_CONTAINERS")
	if names == "" {
		names = "deploy-loaded-service-active-1,deploy-loaded-service-warmup-1,deploy-mirror-proxy-1"
	}
	containers := strings.Split(names, ",")
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		args := append([]string{"stats", "--no-stream", "--format", "{{json .}}"}, containers...)
		cmd := exec.Command("docker", args...)
		raw, err := cmd.Output()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var row struct {
				Name     string `json:"Name"`
				CPUPerc  string `json:"CPUPerc"`
				MemUsage string `json:"MemUsage"`
			}
			if json.Unmarshal([]byte(line), &row) != nil {
				continue
			}
			cpu, _ := strconv.ParseFloat(strings.TrimSuffix(row.CPUPerc, "%"), 64)
			memParts := strings.Fields(row.MemUsage)
			var mem float64
			if len(memParts) > 0 {
				mem, _ = strconv.ParseFloat(strings.TrimSuffix(memParts[0], "MiB"), 64)
			}
			mu.Lock()
			*out = append(*out, ContainerStat{
				Sec:        time.Since(start).Seconds(),
				Name:       row.Name,
				CPUPercent: cpu,
				MemMiB:     mem,
			})
			mu.Unlock()
		}
	}
}

// BenchCPUStat is one sample of bench CPU usage normalized by real elapsed time.
type BenchCPUStat struct {
	Sec             float64 `json:"sec"`
	ElapsedSec      float64 `json:"elapsedSec"`
	CPUSecondsDelta float64 `json:"cpuSecondsDelta"`
	Cores           float64 `json:"cores"`
}

// BenchRuntimeStat records Go runtime pressure alongside process CPU usage.
type BenchRuntimeStat struct {
	Sec            float64 `json:"sec"`
	Goroutines     int     `json:"goroutines"`
	HeapAllocMiB   float64 `json:"heapAllocMiB"`
	NumGC          uint32  `json:"numGc"`
	GCPauseTotalMs float64 `json:"gcPauseTotalMs"`
}

// sampleSelfCPU records process CPU and Go runtime metrics until ctx ends.
func sampleSelfCPU(ctx context.Context, out *[]BenchCPUStat, runtimeOut *[]BenchRuntimeStat, mu *sync.Mutex) {
	pid := os.Getpid()
	start := time.Now()
	var lastCPU float64
	var lastSample time.Time
	initialized := false
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		cmd := exec.Command("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("(Get-Process -Id %d).CPU", pid))
		raw, err := cmd.Output()
		if err != nil {
			continue
		}
		total, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			continue
		}
		now := time.Now()
		if !initialized {
			initialized = true
			lastCPU = total
			lastSample = now
			continue
		}
		elapsed := now.Sub(lastSample).Seconds()
		if elapsed <= 0 {
			continue
		}
		cpuDelta := total - lastCPU
		lastCPU = total
		lastSample = now
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		mu.Lock()
		*out = append(*out, BenchCPUStat{
			Sec: now.Sub(start).Seconds(), ElapsedSec: elapsed,
			CPUSecondsDelta: cpuDelta, Cores: cpuDelta / elapsed,
		})
		*runtimeOut = append(*runtimeOut, BenchRuntimeStat{
			Sec: now.Sub(start).Seconds(), Goroutines: runtime.NumGoroutine(),
			HeapAllocMiB: float64(mem.HeapAlloc) / (1024 * 1024), NumGC: mem.NumGC,
			GCPauseTotalMs: float64(mem.PauseTotalNs) / 1e6,
		})
		mu.Unlock()
	}
}
