package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
	vegeta "github.com/tsenart/vegeta/v12/lib"
)

type requestRecord struct {
	Phase         string    `json:"phase"`
	StartedAt     time.Time `json:"startedAt"`
	CompletedAt   time.Time `json:"completedAt"`
	LatencyNs     int64     `json:"latencyNs"`
	Code          uint16    `json:"code"`
	Error         string    `json:"error,omitempty"`
	URL           string    `json:"url,omitempty"`
	ClientID      int64     `json:"clientID"`
	BytesIn       uint64    `json:"bytesIn,omitempty"`
	BytesOut      uint64    `json:"bytesOut,omitempty"`
	BodyAvailable bool      `json:"bodyAvailable"`
	CacheHit      bool      `json:"cacheHit"`
	BuildNs       int64     `json:"buildNs,omitempty"`
	InMeasurement bool      `json:"inMeasurement"`
}

func requestRecords(results []vegeta.Result, phase string, readyAt time.Time, valid bool) []requestRecord {
	records := make([]requestRecord, 0, len(results))
	for _, result := range results {
		inMeasurement := valid && result.Latency > 0
		if phase == "primary" {
			inMeasurement = result.Latency > 0 && (!valid || result.Timestamp.Before(readyAt))
		}
		record := requestRecord{
			Phase: phase, StartedAt: result.Timestamp, CompletedAt: result.End(),
			LatencyNs: result.Latency.Nanoseconds(), Code: result.Code, Error: result.Error,
			URL: result.URL, BytesIn: result.BytesIn, BytesOut: result.BytesOut,
			InMeasurement: inMeasurement,
		}
		if parsed, err := url.Parse(result.URL); err == nil {
			record.ClientID, _ = strconv.ParseInt(parsed.Query().Get("clientID"), 10, 64)
		}
		if len(result.Body) > 0 {
			var payload reportPayload
			if json.Unmarshal(result.Body, &payload) == nil {
				record.BodyAvailable = true
				record.CacheHit = payload.CacheHit
				record.BuildNs = payload.BuildNs
			}
		}
		records = append(records, record)
	}
	return records
}

func startAttacks(mode, baseURL string, ids []int64, rps, clients int, timeout time.Duration, zk, service string, activeURLs, activeIDs []string, warmupURL string, startSignal <-chan struct{}, independent bool, tracePath, out string) (func(), []func(), <-chan []vegeta.Result, error) {
	if independent {
		return startProcessAttacks(mode, baseURL, rps, clients, timeout, zk, service, activeURLs, activeIDs, warmupURL, startSignal, tracePath, out)
	}
	rates := distributeRate(clients, rps)
	var sequence atomic.Uint64
	targeter := func(target *vegeta.Target) error {
		index := sequence.Add(1) - 1
		target.Method = http.MethodGet
		target.URL = fmt.Sprintf("%s/report?clientID=%d", baseURL, ids[index%uint64(len(ids))])
		return nil
	}
	attackers := make([]*vegeta.Attacker, 0, clients)
	closers := make([]func(), 0, clients)
	resultChannel := make(chan *vegeta.Result, 1024)
	collected := make(chan []vegeta.Result, 1)
	go func() {
		var results []vegeta.Result
		for item := range resultChannel {
			if item != nil {
				results = append(results, *item)
			}
		}
		collected <- results
	}()
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		httpClient := &http.Client{Timeout: timeout, Transport: newTransport(64)}
		if mode == "c" {
			source := clientroute.NewZKSource([]string{zk}, service, 10*time.Second, nil)
			client, err := clientroute.NewClient(context.Background(), clientroute.Config{
				ClientID: fmt.Sprintf("l1-%d", i+1), HTTPTimeout: timeout,
				HTTPMaxConnsPerHost: 64, ShadowMaxInFlight: 64,
				ResolveAddr: func(addr string) string {
					if resolved, ok := resolveActiveURL(addr, activeIDs, activeURLs); ok {
						return resolved
					}
					return strings.TrimPrefix(warmupURL, "http://")
				},
			}, source)
			if err != nil {
				for _, closeClient := range closers {
					closeClient()
				}
				return nil, nil, nil, err
			}
			readyCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err = client.WaitReady(readyCtx)
			cancel()
			if err == nil && len(client.Instances()) == 0 {
				err = fmt.Errorf("initial topology is empty")
			}
			if err != nil {
				_ = client.Close()
				for _, closeClient := range closers {
					closeClient()
				}
				return nil, nil, nil, fmt.Errorf("client %d initial sync: %w (zk=%q service=%q instances=%d)", i+1, err, zk, service, len(client.Instances()))
			}
			httpClient = &http.Client{Timeout: timeout, Transport: &clientroute.Transport{Client: client}}
			closers = append(closers, func() { _ = client.Close() })
		}
		attacker := vegeta.NewAttacker(
			vegeta.Client(httpClient), vegeta.Workers(10), vegeta.MaxWorkers(64),
		)
		attackers = append(attackers, attacker)
	}
	for i, attacker := range attackers {
		wg.Add(1)
		go func(rate int, attacker *vegeta.Attacker) {
			defer wg.Done()
			<-startSignal
			for result := range attacker.Attack(targeter, vegeta.Rate{Freq: rate, Per: time.Second}, 0, "l1") {
				resultChannel <- result
			}
		}(rates[i], attacker)
	}
	go func() {
		wg.Wait()
		close(resultChannel)
	}()
	stop := func() {
		for _, attacker := range attackers {
			attacker.Stop()
		}
	}
	return stop, closers, collected, nil
}

func resolveActiveURL(addr string, activeIDs, activeURLs []string) (string, bool) {
	host := strings.Split(addr, ":")[0]
	for i, id := range activeIDs {
		if i >= len(activeURLs) {
			break
		}
		matches := host == id || host == "loaded-service-"+id
		if id == "active-1" && host == "loaded-service-active" {
			matches = true
		}
		if matches {
			return strings.TrimPrefix(activeURLs[i], "http://"), true
		}
	}
	return "", false
}

func newTransport(limit int) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = limit
	transport.MaxIdleConnsPerHost = limit
	transport.MaxConnsPerHost = limit
	return transport
}

func distributeRate(clients, rps int) []int {
	rates := make([]int, clients)
	for i := range rates {
		rates[i] = rps / clients
		if i < rps%clients {
			rates[i]++
		}
	}
	return rates
}

func waitReady(client *http.Client, target string, start time.Time, timeout time.Duration) (time.Time, time.Time, []stateSample, string) {
	deadline := start.Add(timeout)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	samples := make([]stateSample, 0, 128)
	for {
		observedAt := time.Now()
		state, err := getState(client, target)
		sample := stateSample{ObservedAt: observedAt.UTC(), ElapsedNs: observedAt.Sub(start).Nanoseconds(), State: state}
		if err != nil {
			sample.Error = err.Error()
		}
		samples = append(samples, sample)
		if err == nil && state.Work.Ready {
			readyAt := observedAt
			if state.Work.ReadyAt != nil {
				readyAt = *state.Work.ReadyAt
			}
			return readyAt, observedAt, samples, ""
		}
		if time.Now().After(deadline) {
			return time.Time{}, time.Time{}, samples, "work set was not ready before timeout"
		}
		<-ticker.C
	}
}

func waitDrained(client *http.Client, target string, start time.Time, timeout time.Duration) (bool, []stateSample) {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	samples := make([]stateSample, 0, 32)
	for {
		observedAt := time.Now()
		state, err := getState(client, target)
		sample := stateSample{ObservedAt: observedAt.UTC(), ElapsedNs: observedAt.Sub(start).Nanoseconds(), State: state}
		if err != nil {
			sample.Error = err.Error()
		}
		samples = append(samples, sample)
		if err == nil && state.L1.InFlight == 0 {
			return true, samples
		}
		if time.Now().After(deadline) {
			return false, samples
		}
		<-ticker.C
	}
}

func resetSession(client *http.Client, target string, ids []int64) error {
	resp, err := client.Post(target+"/reset", "application/json", nil)
	if err != nil {
		return err
	}
	if err := resp.Body.Close(); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("reset status %d", resp.StatusCode)
	}

	body, _ := json.Marshal(map[string]any{"clientIDs": ids})
	resp, err = client.Post(target+"/session", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("session status %d", resp.StatusCode)
	}
	return nil
}

func getState(client *http.Client, target string) (stateSnapshot, error) {
	var state stateSnapshot
	resp, err := client.Get(target + "/state")
	if err != nil {
		return state, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return state, fmt.Errorf("state status %d", resp.StatusCode)
	}
	return state, json.NewDecoder(resp.Body).Decode(&state)
}

func getReport(client *http.Client, target string, id int64) (reportPayload, error) {
	var payload reportPayload
	resp, err := client.Get(fmt.Sprintf("%s/report?clientID=%d", target, id))
	if err != nil {
		return payload, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return payload, fmt.Errorf("report status %d", resp.StatusCode)
	}
	return payload, json.NewDecoder(resp.Body).Decode(&payload)
}

func warmProbe(client *http.Client, target string, ids []int64, count int) (metrics, []requestRecord, error) {
	latencies := make([]float64, 0, count)
	records := make([]requestRecord, 0, count)
	for i := 0; i < count; i++ {
		clientID := ids[i%len(ids)]
		start := time.Now()
		payload, err := getReport(client, target, clientID)
		completed := time.Now()
		if err != nil {
			return metrics{}, nil, err
		}
		if !payload.CacheHit {
			return metrics{}, nil, fmt.Errorf("warm probe received L1 miss for clientID %d", clientID)
		}
		latency := completed.Sub(start)
		latencies = append(latencies, float64(latency.Nanoseconds())/1e6)
		records = append(records, requestRecord{
			Phase: "warm_probe", StartedAt: start, CompletedAt: completed,
			LatencyNs: latency.Nanoseconds(), Code: http.StatusOK, ClientID: clientID,
			BodyAvailable: true, CacheHit: true, BuildNs: payload.BuildNs, InMeasurement: true,
		})
	}
	return metrics{Requests: count, OK: count, CacheHits: count, CacheHitShare: 1, P50Ms: percentile(latencies, .50), P95Ms: percentile(latencies, .95), P99Ms: percentile(latencies, .99)}, records, nil
}

func startedBefore(results []vegeta.Result, end time.Time) []vegeta.Result {
	filtered := make([]vegeta.Result, 0, len(results))
	for _, result := range results {
		if result.Timestamp.Before(end) && result.Latency > 0 {
			filtered = append(filtered, result)
		}
	}
	return filtered
}

func summarize(results []vegeta.Result, durationSec float64) metrics {
	filtered := make([]vegeta.Result, 0, len(results))
	for _, result := range results {
		if result.Latency > 0 {
			filtered = append(filtered, result)
		}
	}
	results = filtered
	m := metrics{Requests: len(results), Errors: map[string]int{}}
	latencies := make([]float64, 0, len(results))
	builds := make([]float64, 0)
	for _, result := range results {
		latencies = append(latencies, float64(result.Latency.Nanoseconds())/1e6)
		if result.Error == "" && result.Code == http.StatusOK {
			m.OK++
		} else {
			m.Failed++
			key := result.Error
			if key == "" {
				key = fmt.Sprintf("http_%d", result.Code)
			}
			m.Errors[key]++
		}
		if len(result.Body) > 0 {
			var payload reportPayload
			if json.Unmarshal(result.Body, &payload) == nil {
				if payload.CacheHit {
					m.CacheHits++
				} else {
					m.CacheMisses++
					if payload.BuildNs > 0 {
						builds = append(builds, float64(payload.BuildNs)/1e6)
					}
				}
			} else {
				m.CacheUnknown++
			}
		} else {
			m.CacheUnknown++
		}
	}
	m.ColdResponses = len(builds)
	m.ColdBuildP50Ms = percentile(builds, .50)
	m.ColdBuildP95Ms = percentile(builds, .95)
	if m.Requests > 0 {
		m.ErrorShare = float64(m.Failed) / float64(m.Requests)
	}
	if known := m.CacheHits + m.CacheMisses; known > 0 {
		m.CacheHitShare = float64(m.CacheHits) / float64(known)
	}
	if durationSec > 0 {
		m.OfferedRPS = float64(m.Requests) / durationSec
	}
	m.P50Ms = percentile(latencies, .50)
	m.P95Ms = percentile(latencies, .95)
	m.P99Ms = percentile(latencies, .99)
	return m
}

func percentile(values []float64, quantile float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	index := int(math.Ceil(quantile*float64(len(values)))) - 1
	if index < 0 {
		index = 0
	}
	return values[index]
}
