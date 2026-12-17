// Package clientroute implements the client-side mirroring route (route C):
// the client discovers service instances and the mirror configuration from
// ZooKeeper, sends primary requests directly to the active instance and
// asynchronously mirrors a configurable share of requests to the warmup
// instance. The library keeps working on cached topology while ZooKeeper is
// unavailable and re-establishes watches after reconnect.
package clientroute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/itmo-vkr/dwss/warmkit"
)

// ErrNoActiveInstance is returned when the topology snapshot has no usable instance.
var ErrNoActiveInstance = errors.New("clientroute: no active instance")

// Config controls a Client.
type Config struct {
	// ClientID labels Prometheus metrics.
	ClientID string
	// HTTPTimeout bounds one primary request attempt.
	HTTPTimeout time.Duration
	// HTTPMaxConnsPerHost bounds open and idle connections to each instance.
	HTTPMaxConnsPerHost int
	// MaxAttempts bounds primary retries across known instances (>= 1).
	MaxAttempts int
	// ShadowMaxInFlight bounds concurrent shadow requests. Excess copies are dropped.
	ShadowMaxInFlight int
	// ResolveAddr optionally rewrites cluster-internal instance addresses
	// (for clients running outside the cluster network). Nil means identity.
	ResolveAddr func(string) string
}

// Source supplies instance topology and mirror configuration updates.
// Implementations: ZKSource (production) and fakes in tests.
type Source interface {
	WatchInstances(ctx context.Context) (<-chan map[string]warmkit.InstanceRecord, error)
	WatchMirror(ctx context.Context) (<-chan warmkit.MirrorConfig, error)
	Close() error
}

// Client is a fault-tolerant mirroring HTTP client for route C.
type Client struct {
	cfg  Config
	src  Source
	http *http.Client

	randMu sync.Mutex
	rand   *rand.Rand

	mu        sync.RWMutex
	instances map[string]warmkit.InstanceRecord
	mirror    warmkit.MirrorConfig

	metrics *metrics

	readyMu       sync.Mutex
	instancesSeen bool
	mirrorSeen    bool
	readyCh       chan struct{}
	readyOnce     sync.Once
	shadowSlots   chan struct{}

	cancel         context.CancelFunc
	wg             sync.WaitGroup
	shadowWG       sync.WaitGroup
	activeSequence atomic.Uint64
}

// NewClient subscribes to the source and returns a ready client.
func NewClient(ctx context.Context, cfg Config, src Source) (*Client, error) {
	if cfg.ClientID == "" {
		cfg.ClientID = "client"
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 10 * time.Second
	}
	if cfg.HTTPMaxConnsPerHost <= 0 {
		cfg.HTTPMaxConnsPerHost = 64
	}
	if cfg.MaxAttempts < 1 {
		cfg.MaxAttempts = 1
	}
	if cfg.ShadowMaxInFlight <= 0 {
		cfg.ShadowMaxInFlight = 64
	}
	instCh, err := src.WatchInstances(ctx)
	if err != nil {
		return nil, fmt.Errorf("watch instances: %w", err)
	}
	mirrorCh, err := src.WatchMirror(ctx)
	if err != nil {
		return nil, fmt.Errorf("watch mirror: %w", err)
	}
	c := &Client{
		cfg: cfg,
		src: src,
		http: &http.Client{
			Timeout:   cfg.HTTPTimeout,
			Transport: newHTTPTransport(cfg.HTTPMaxConnsPerHost),
		},
		rand:        rand.New(rand.NewSource(time.Now().UnixNano())),
		instances:   map[string]warmkit.InstanceRecord{},
		metrics:     newMetrics(cfg.ClientID),
		readyCh:     make(chan struct{}),
		shadowSlots: make(chan struct{}, cfg.ShadowMaxInFlight),
	}
	watchCtx, cancel := context.WithCancel(context.Background())
	c.cancel = cancel
	c.wg.Add(2)
	go c.consumeInstances(watchCtx, instCh)
	go c.consumeMirror(watchCtx, mirrorCh)
	return c, nil
}

// WaitReady waits for the first topology and mirror snapshots from the source.
func (c *Client) WaitReady(ctx context.Context) error {
	select {
	case <-c.readyCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) markSnapshotReady(instances bool) {
	c.readyMu.Lock()
	if instances {
		c.instancesSeen = true
	} else {
		c.mirrorSeen = true
	}
	ready := c.instancesSeen && c.mirrorSeen
	c.readyMu.Unlock()
	if ready {
		c.readyOnce.Do(func() { close(c.readyCh) })
	}
}

// Close stops watches and releases the source.
func (c *Client) Close() error {
	c.cancel()
	c.wg.Wait()
	c.shadowWG.Wait()
	c.http.CloseIdleConnections()
	return c.src.Close()
}

func (c *Client) consumeInstances(ctx context.Context, ch <-chan map[string]warmkit.InstanceRecord) {
	defer c.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case m, ok := <-ch:
			if !ok {
				return
			}
			c.mu.Lock()
			c.instances = m
			c.mu.Unlock()
			c.markSnapshotReady(true)
		}
	}
}

func (c *Client) consumeMirror(ctx context.Context, ch <-chan warmkit.MirrorConfig) {
	defer c.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case cfg, ok := <-ch:
			if !ok {
				return
			}
			c.mu.Lock()
			c.mirror = cfg
			c.mu.Unlock()
			c.markSnapshotReady(false)
		}
	}
}

// Do issues a primary GET for path (with query) against the active instance and
// asynchronously mirrors it to the warmup instance with the configured probability.
// It returns the primary response status code and latency. Shadow delivery is
// best-effort and never affects the primary result.
func (c *Client) Do(ctx context.Context, path string) (int, time.Duration, error) {
	status, latency, _, err := c.DoDetail(ctx, path)
	return status, latency, err
}

// DoDetail is Do plus the server-side workload duration reported by the service.
func (c *Client) DoDetail(ctx context.Context, path string) (int, time.Duration, int64, error) {
	status, latency, serverNs, _, err := c.DoResponse(ctx, path)
	return status, latency, serverNs, err
}

// DoResponse is DoDetail plus the primary response body.
func (c *Client) DoResponse(ctx context.Context, path string) (int, time.Duration, int64, []byte, error) {
	c.mu.RLock()
	instances := c.instances
	mirror := c.mirror
	c.mu.RUnlock()

	activeID := mirror.ActiveInstanceID
	if ids := mirror.ActiveIDs(); len(ids) > 0 {
		index := (c.activeSequence.Add(1) - 1) % uint64(len(ids))
		activeID = ids[index]
	}
	ordered := orderCandidates(instances, activeID)
	if len(ordered) == 0 {
		c.metrics.requests.With(resultLabel, "no_active").Inc()
		return 0, 0, 0, nil, ErrNoActiveInstance
	}

	attempts := c.cfg.MaxAttempts
	if attempts > len(ordered) {
		attempts = len(ordered)
	}
	start := time.Now()
	var status int
	var serverNs int64
	var responseBody []byte
	var err error
	for i := 0; i < attempts; i++ {
		status, serverNs, responseBody, err = c.get(ctx, "http://"+c.resolve(ordered[i].Addr)+path, false)
		if err == nil && status < 500 {
			break
		}
	}
	latency := time.Since(start)

	switch {
	case err != nil:
		c.metrics.requests.With(resultLabel, "transport_error").Inc()
	case status == 200:
		c.metrics.requests.With(resultLabel, "ok").Inc()
	default:
		c.metrics.requests.With(resultLabel, "bad_status").Inc()
	}
	c.metrics.latency.Observe(latency.Seconds())

	if mirror.Enabled && mirror.Ratio > 0 {
		if target, ok := instances[mirror.TargetInstanceID]; ok && c.draw(mirror.Ratio) {
			select {
			case c.shadowSlots <- struct{}{}:
				c.metrics.shadowSent.Inc()
				c.shadowWG.Add(1)
				go func() {
					defer c.shadowWG.Done()
					defer func() { <-c.shadowSlots }()
					c.shadow(context.Background(), "http://"+c.resolve(target.Addr)+path)
				}()
			default:
				c.metrics.shadowDropped.Inc()
			}
		}
	}
	return status, latency, serverNs, responseBody, err
}

// get issues one GET; for 200 responses it parses the server-side workload
// duration (duration_ns) from the JSON body.
func (c *Client) get(ctx context.Context, url string, shadow bool) (int, int64, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, 0, nil, err
	}
	if shadow {
		req.Header.Set(warmkit.HeaderShadow, warmkit.ShadowValue)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, 0, nil, err
	}
	if shadow || resp.StatusCode != http.StatusOK {
		return resp.StatusCode, 0, payload, nil
	}
	var body struct {
		DurationNs int64 `json:"duration_ns"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		return resp.StatusCode, 0, payload, nil
	}
	return resp.StatusCode, body.DurationNs, payload, nil
}

func (c *Client) shadow(ctx context.Context, url string) {
	status, _, _, err := c.get(ctx, url, true)
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("shadow status %d", status)
	}
	if err != nil {
		c.metrics.shadowErrors.Inc()
	}
}

func (c *Client) draw(ratio float64) bool {
	c.randMu.Lock()
	defer c.randMu.Unlock()
	return c.rand.Float64() < ratio
}

// orderCandidates returns instances with the configured active instance first,
// then the remaining ones sorted by id for deterministic failover.
func orderCandidates(instances map[string]warmkit.InstanceRecord, activeID string) []warmkit.InstanceRecord {
	recs := make([]warmkit.InstanceRecord, 0, len(instances))
	ids := make([]string, 0, len(instances))
	for id := range instances {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	if activeID != "" {
		if rec, ok := instances[activeID]; ok {
			recs = append(recs, rec)
		}
	}
	for _, id := range ids {
		if id == activeID {
			continue
		}
		recs = append(recs, instances[id])
	}
	return recs
}

func (c *Client) resolve(addr string) string {
	if c.cfg.ResolveAddr != nil {
		return c.cfg.ResolveAddr(addr)
	}
	return addr
}

// MetricsHandler exposes client metrics in Prometheus text format.
func (c *Client) MetricsHandler() http.Handler {
	return c.metrics
}

// MirrorConfig returns the last known mirror configuration.
func (c *Client) MirrorConfig() warmkit.MirrorConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.mirror
}

// Instances returns the last known topology snapshot.
func (c *Client) Instances() map[string]warmkit.InstanceRecord {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]warmkit.InstanceRecord, len(c.instances))
	for k, v := range c.instances {
		out[k] = v
	}
	return out
}
