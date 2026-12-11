package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
	vegeta "github.com/tsenart/vegeta/v12/lib"
)

// Attack is one vegeta-driven load client.
type Attack struct {
	atk           *vegeta.Attacker
	tg            vegeta.Targeter
	freq          int
	ShadowMetrics func() clientroute.ShadowMetrics
}

// Stop halts this client's attack (used by failure scenarios to kill one client).
func (a *Attack) Stop() {
	a.atk.Stop()
}

// captureTransport records every request: latency, status, and the server-side
// duration_ns parsed from the response body.
type captureTransport struct {
	base http.RoundTripper
	rec  *Recorder
}

func (t *captureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil {
		t.rec.Add(start, time.Since(start), 0, 0, err)
		return nil, err
	}
	var b []byte
	if resp.Body != nil {
		b, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}
	lat := time.Since(start)
	if err != nil {
		t.rec.Add(start, lat, 0, resp.StatusCode, err)
		return nil, err
	}
	var serverNs int64
	if resp.StatusCode == http.StatusOK {
		var parsed struct {
			DurationNs int64 `json:"duration_ns"`
		}
		_ = json.Unmarshal(b, &parsed)
		serverNs = parsed.DurationNs
	}
	t.rec.Add(start, lat, serverNs, resp.StatusCode, nil)
	resp.Body = io.NopCloser(bytes.NewReader(b))
	return resp, nil
}

func distributeRate(n, rps int) []int {
	if n <= 0 {
		return nil
	}
	rates := make([]int, n)
	base, remainder := rps/n, rps%n
	for i := range rates {
		rates[i] = base
		if i < remainder {
			rates[i]++
		}
	}
	return rates
}

func newHTTPTransport(maxConnsPerHost int) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = maxConnsPerHost
	transport.MaxIdleConnsPerHost = maxConnsPerHost
	transport.MaxConnsPerHost = maxConnsPerHost
	return transport
}

func httpAttacks(baseURL, path string, n, rps int, timeout time.Duration, maxWorkers int, rec *Recorder) []*Attack {
	out := make([]*Attack, 0, n)
	rates := distributeRate(n, rps)
	tg := vegeta.NewStaticTargeter(vegeta.Target{Method: http.MethodGet, URL: baseURL + path})
	for i := 0; i < n; i++ {
		atk := vegeta.NewAttacker(
			vegeta.Client(&http.Client{
				Timeout:   timeout,
				Transport: &captureTransport{base: newHTTPTransport(maxWorkers), rec: rec},
			}),
			vegeta.Workers(uint64(min(10, maxWorkers))),
			vegeta.MaxWorkers(uint64(maxWorkers)),
		)
		out = append(out, &Attack{atk: atk, tg: tg, freq: rates[i]})
	}
	return out
}

// ProxyAttacks builds n vegeta attackers hitting the proxy (route P).
func ProxyAttacks(proxyURL, path string, n, rps int, timeout time.Duration, maxWorkers int, rec *Recorder) []*Attack {
	return httpAttacks(proxyURL, path, n, rps, timeout, maxWorkers, rec)
}

// DirectAttacks builds n vegeta attackers hitting active without routing or mirroring.
func DirectAttacks(activeURL, path string, n, rps int, timeout time.Duration, maxWorkers int, rec *Recorder) []*Attack {
	return httpAttacks(activeURL, path, n, rps, timeout, maxWorkers, rec)
}

// ClientAttacks builds n vegeta attackers routed through clientroute (route C).
func ClientAttacks(ctx context.Context, zkEndpoints []string, service, path string, n, rps int, timeout time.Duration, maxWorkers, shadowMaxInFlight int, resolveAddr func(string) string, rec *Recorder) ([]*Attack, []func(), error) {
	if n < 1 {
		return nil, nil, fmt.Errorf("clients must be >= 1")
	}
	out := make([]*Attack, 0, n)
	closers := make([]func(), 0, n)
	rates := distributeRate(n, rps)
	tg := vegeta.NewStaticTargeter(vegeta.Target{Method: http.MethodGet, URL: "http://clientroute" + path})
	for i := 0; i < n; i++ {
		src := clientroute.NewZKSource(zkEndpoints, service, 10*time.Second, nil)
		c, err := clientroute.NewClient(ctx, clientroute.Config{
			ClientID:            fmt.Sprintf("client-%d", i+1),
			HTTPTimeout:         timeout,
			HTTPMaxConnsPerHost: maxWorkers,
			ShadowMaxInFlight:   shadowMaxInFlight,
			ResolveAddr:         resolveAddr,
		}, src)
		if err != nil {
			for _, cl := range closers {
				cl()
			}
			return nil, nil, err
		}
		readyCtx, cancelReady := context.WithTimeout(ctx, 10*time.Second)
		err = c.WaitReady(readyCtx)
		cancelReady()
		if err == nil && len(c.Instances()) == 0 {
			err = fmt.Errorf("client-%d: initial topology is empty", i+1)
		}
		if err != nil {
			_ = c.Close()
			for _, cl := range closers {
				cl()
			}
			return nil, nil, fmt.Errorf("client-%d initial sync: %w", i+1, err)
		}
		tr := &clientroute.Transport{
			Client: c,
			OnResult: func(res clientroute.Result) {
				rec.Add(res.StartedAt, res.Latency, res.ServerNs, res.Status, res.Err)
			},
		}
		atk := vegeta.NewAttacker(
			vegeta.Client(&http.Client{Transport: tr}),
			vegeta.Workers(uint64(min(10, maxWorkers))),
			vegeta.MaxWorkers(uint64(maxWorkers)),
		)
		out = append(out, &Attack{atk: atk, tg: tg, freq: rates[i], ShadowMetrics: c.ShadowMetrics})
		closers = append(closers, func() { _ = c.Close() })
	}
	return out, closers, nil
}

// RunVegeta drives all attacks at their fixed rates until ctx ends.
func RunVegeta(ctx context.Context, attacks []*Attack) {
	var wg sync.WaitGroup
	for _, a := range attacks {
		if a.freq <= 0 {
			continue
		}
		wg.Add(1)
		go func(a *Attack) {
			defer wg.Done()
			done := make(chan struct{})
			go func() {
				select {
				case <-ctx.Done():
					a.atk.Stop()
				case <-done:
				}
			}()
			for range a.atk.Attack(a.tg, vegeta.Rate{Freq: a.freq, Per: time.Second}, 0, "load") {
				// результаты уже записаны транспортом
			}
			close(done)
		}(a)
	}
	wg.Wait()
}
