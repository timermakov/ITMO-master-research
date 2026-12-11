package experiment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/itmo-vkr/dwss/benchmark/internal/cold"
	"github.com/itmo-vkr/dwss/benchmark/internal/coord"
	"github.com/itmo-vkr/dwss/benchmark/internal/profile"
	"github.com/itmo-vkr/dwss/benchmark/internal/routes"
	"github.com/itmo-vkr/dwss/warmkit"
)

// RunSteadyScenario measures an already warm route at a fixed mirror ratio.
// The stabilization phase is recorded separately and excluded from headline metrics.
func RunSteadyScenario(ctx context.Context, m profile.Manifest, route string, ratio float64) (RouteResult, error) {
	if route == "d" {
		ratio = 0
	}
	res := RouteResult{Scenario: "steady-" + route, Route: route, MirrorRatio: ratio, Clients: m.Clients}
	if err := cold.ResetWarmup(m.WarmupURL); err != nil {
		return res, err
	}
	if err := warmInstance(m.ActiveURL, m.Profile); err != nil {
		return res, fmt.Errorf("warm active: %w", err)
	}
	if err := warmInstance(m.WarmupURL, m.Profile); err != nil {
		return res, fmt.Errorf("warm target: %w", err)
	}
	if err := coord.BaselineMirror(m.CoordURL, m.ActiveInst); err != nil {
		return res, err
	}
	defer func() { _ = coord.BaselineMirror(m.CoordURL, m.ActiveInst) }()

	rec := routes.NewRecorder()
	attacks, closers, err := buildAttacks(ctx, m, route, rec)
	if err != nil {
		return res, err
	}
	defer func() {
		for _, closeClient := range closers {
			closeClient()
		}
	}()
	if ratio > 0 {
		if err := coord.MirrorConfig(m.CoordURL, warmkit.MirrorConfig{
			Enabled: true, Ratio: ratio, ActiveInstanceID: m.ActiveInst, TargetInstanceID: m.TargetInst,
		}); err != nil {
			return res, err
		}
	}

	windowSec := m.FixedWindowSec
	if windowSec <= 0 {
		windowSec = 60
	}
	loadStart := time.Now()
	measureStart := loadStart.Add(time.Duration(m.StabilizeSec) * time.Second)
	windowEnd := measureStart.Add(time.Duration(windowSec) * time.Second)
	res.MeasurementSec = float64(windowSec)

	statCtx, stopStats := context.WithCancel(ctx)
	var statMu sync.Mutex
	var statWG sync.WaitGroup
	statWG.Add(3)
	go func() {
		defer statWG.Done()
		sampleContainers(statCtx, loadStart, &res.ResourceStats, &statMu)
	}()
	go func() {
		defer statWG.Done()
		sampleSelfCPU(statCtx, &res.BenchCPU, &res.BenchRuntime, &statMu)
	}()
	go func() {
		defer statWG.Done()
		sampleMirrorConfig(statCtx, m.CoordURL, loadStart, &res.RatioTimeline, &statMu)
	}()

	loadCtx, cancel := context.WithTimeout(ctx, windowEnd.Sub(loadStart)+m.RequestTimeout()+30*time.Second)
	done := make(chan struct{})
	go func() {
		routes.RunVegeta(loadCtx, attacks)
		close(done)
	}()
	log.Printf("[%s] fixed ratio=%.2f, stabilize=%ds, measure=%ds", res.Scenario, ratio, m.StabilizeSec, windowSec)
	if !sleepUntil(ctx, windowEnd) {
		cancel()
		<-done
		stopStats()
		statWG.Wait()
		return res, ctx.Err()
	}
	cancel()
	<-done
	stopStats()
	statWG.Wait()
	res.LoadgenDurationMs = time.Since(loadStart).Milliseconds()
	collectShadowMetrics(attacks, &res)

	measurement := rec.Phase("steady", measureStart, windowEnd, loadStart)
	res.RequestsStarted = measurement.RequestsStarted
	res.RequestsOK = measurement.RequestsOK
	res.RequestsFailed = measurement.RequestsFailed
	res.ErrorShare = measurement.ErrorShare
	res.P50Ns, res.P95Ns, res.P99Ns = measurement.P50Ns, measurement.P95Ns, measurement.P99Ns
	res.ServerP50Ns, res.ServerP95Ns, res.ServerP99Ns = measurement.ServerP50Ns, measurement.ServerP95Ns, measurement.ServerP99Ns
	res.ErrorBreakdown = measurement.ErrorBreakdown
	res.ErrorExamples = rec.ErrorExamples()
	res.DrainCompleted = rec.DrainCompleted(windowEnd)
	res.Timeline = rec.Timeline(loadStart)
	res.Phases = []routes.PhaseResult{
		rec.Phase("stabilization", loadStart, measureStart, loadStart),
		measurement,
	}
	res.OfferedRPS = float64(res.RequestsStarted) / res.MeasurementSec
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
	if ratio > 0 {
		totalSec := float64(m.StabilizeSec + windowSec)
		res.ShadowExpected = float64(m.RPS) * ratio * totalSec
		if res.ShadowExpected > 0 {
			res.ShadowFidelity = float64(res.ShadowCountAtProbe) / res.ShadowExpected
		}
	}
	log.Printf("[%s] done: started=%d ok=%d fail=%d offered=%.1f RPS p99=%.2fms",
		res.Scenario, res.RequestsStarted, res.RequestsOK, res.RequestsFailed,
		res.OfferedRPS, float64(res.P99Ns)/1e6)
	return res, nil
}

func warmInstance(baseURL string, profile warmkit.WorkloadProfile) error {
	var lastErr error
	for attempt := 1; attempt <= 3; attempt++ {
		if err := warmInstanceOnce(baseURL, profile); err == nil {
			return nil
		} else {
			lastErr = err
		}
		time.Sleep(time.Duration(attempt) * 500 * time.Millisecond)
	}
	return fmt.Errorf("warmup after 3 attempts: %w", lastErr)
}

func warmInstanceOnce(baseURL string, profile warmkit.WorkloadProfile) error {
	body, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(baseURL+"/warmup", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("warmup status %d", resp.StatusCode)
	}
	return WaitWarmWorkload(baseURL, 2*time.Second)
}
