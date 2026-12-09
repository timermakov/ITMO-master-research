package clientroute

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

const resultLabel = "result"

var latencyBuckets = []float64{0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25}

type counter struct {
	ptr *int64
}

func (c counter) Inc() {
	atomic.AddInt64(c.ptr, 1)
}

type counterVec struct {
	mu   sync.Mutex
	vals map[string]*int64
}

func newCounterVec() *counterVec {
	return &counterVec{vals: map[string]*int64{}}
}

func (v *counterVec) With(label, value string) counter {
	v.mu.Lock()
	defer v.mu.Unlock()
	key := label + "=" + value
	ptr, ok := v.vals[key]
	if !ok {
		ptr = new(int64)
		v.vals[key] = ptr
	}
	return counter{ptr: ptr}
}

func (v *counterVec) snapshot() map[string]int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	out := make(map[string]int64, len(v.vals))
	for k, ptr := range v.vals {
		out[k] = atomic.LoadInt64(ptr)
	}
	return out
}

type histogram struct {
	buckets []int64
	sum     int64 // nanoseconds
	count   int64
}

func (h *histogram) Observe(seconds float64) {
	atomic.AddInt64(&h.count, 1)
	atomic.AddInt64(&h.sum, int64(seconds*1e9))
	for i, b := range latencyBuckets {
		if seconds <= b {
			atomic.AddInt64(&h.buckets[i], 1)
		}
	}
}

// ShadowMetrics is a point-in-time snapshot of shadow delivery outcomes.
type ShadowMetrics struct {
	Sent    int64 `json:"sent"`
	Errors  int64 `json:"errors"`
	Dropped int64 `json:"dropped"`
}

// ShadowMetrics returns shadow delivery counters for this client.
func (c *Client) ShadowMetrics() ShadowMetrics {
	return ShadowMetrics{
		Sent:    atomic.LoadInt64(c.metrics.shadowSent.ptr),
		Errors:  atomic.LoadInt64(c.metrics.shadowErrors.ptr),
		Dropped: atomic.LoadInt64(c.metrics.shadowDropped.ptr),
	}
}

type metrics struct {
	clientID string

	requests      *counterVec
	shadowSent    counter
	shadowErrors  counter
	shadowDropped counter
	latency       *histogram
	zkConnected   int64
}

func newMetrics(clientID string) *metrics {
	return &metrics{
		clientID:      clientID,
		requests:      newCounterVec(),
		shadowSent:    counter{new(int64)},
		shadowErrors:  counter{new(int64)},
		shadowDropped: counter{new(int64)},
		latency:       &histogram{buckets: make([]int64, len(latencyBuckets))},
	}
}

// SetZKConnected updates the zk_connected gauge.
func (m *metrics) SetZKConnected(connected bool) {
	var v int64
	if connected {
		v = 1
	}
	atomic.StoreInt64(&m.zkConnected, v)
}

func (m *metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	var b strings.Builder

	writeCounter := func(name, help string, vec *counterVec) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s counter\n", name, help, name)
		snap := vec.snapshot()
		keys := make([]string, 0, len(snap))
		for k := range snap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "%s{client=%q,%s} %d\n", name, m.clientID, labelPair(k), snap[k])
		}
	}

	writeCounter("clientroute_requests_total", "Primary requests by result.", m.requests)

	b.WriteString("# HELP clientroute_shadow_sent_total Shadow copies sent to the warmup instance.\n")
	b.WriteString("# TYPE clientroute_shadow_sent_total counter\n")
	fmt.Fprintf(&b, "clientroute_shadow_sent_total{client=%q} %d\n", m.clientID, atomic.LoadInt64(m.shadowSent.ptr))
	b.WriteString("# HELP clientroute_shadow_errors_total Shadow copies that failed.\n")
	b.WriteString("# TYPE clientroute_shadow_errors_total counter\n")
	fmt.Fprintf(&b, "clientroute_shadow_errors_total{client=%q} %d\n", m.clientID, atomic.LoadInt64(m.shadowErrors.ptr))

	b.WriteString("# HELP clientroute_shadow_dropped_total Shadow copies dropped at the concurrency limit.\n")
	b.WriteString("# TYPE clientroute_shadow_dropped_total counter\n")
	fmt.Fprintf(&b, "clientroute_shadow_dropped_total{client=%q} %d\n", m.clientID, atomic.LoadInt64(m.shadowDropped.ptr))

	b.WriteString("# HELP clientroute_request_duration_seconds Primary request latency.\n")
	b.WriteString("# TYPE clientroute_request_duration_seconds histogram\n")
	for i, bound := range latencyBuckets {
		fmt.Fprintf(&b, "clientroute_request_duration_seconds_bucket{client=%q,le=\"%g\"} %d\n",
			m.clientID, bound, atomic.LoadInt64(&m.latency.buckets[i]))
	}
	fmt.Fprintf(&b, "clientroute_request_duration_seconds_bucket{client=%q,le=\"+Inf\"} %d\n",
		m.clientID, atomic.LoadInt64(&m.latency.count))
	fmt.Fprintf(&b, "clientroute_request_duration_seconds_sum{client=%q} %g\n",
		m.clientID, float64(atomic.LoadInt64(&m.latency.sum))/1e9)
	fmt.Fprintf(&b, "clientroute_request_duration_seconds_count{client=%q} %d\n",
		m.clientID, atomic.LoadInt64(&m.latency.count))

	b.WriteString("# HELP clientroute_zk_connected Whether the ZooKeeper session is alive.\n")
	b.WriteString("# TYPE clientroute_zk_connected gauge\n")
	fmt.Fprintf(&b, "clientroute_zk_connected{client=%q} %d\n", m.clientID, atomic.LoadInt64(&m.zkConnected))

	_, _ = w.Write([]byte(b.String()))
}

func labelPair(key string) string {
	parts := strings.SplitN(key, "=", 2)
	if len(parts) != 2 {
		return key
	}
	return fmt.Sprintf("%s=%q", parts[0], parts[1])
}
