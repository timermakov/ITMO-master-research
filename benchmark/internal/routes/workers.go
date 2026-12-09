package routes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
)

// Event is one finished request.
type Event struct {
	StartedAt    time.Time
	CompletedAt  time.Time
	Latency      time.Duration
	ServerNs     int64
	Status       int
	ErrorClass   string
	ErrorMessage string
	OK           bool
}

// TimelineBucket counts requests by their actual start and completion times.
type TimelineBucket struct {
	Sec       int64 `json:"sec"`
	Started   int64 `json:"started"`
	Completed int64 `json:"completed"`
	OK        int64 `json:"ok"`
	Failed    int64 `json:"failed"`
	P50Ns     int64 `json:"p50Ns"`
	P99Ns     int64 `json:"p99Ns"`
}

// PhaseResult summarizes requests started during one measurement phase.
type PhaseResult struct {
	Name            string           `json:"name"`
	StartSec        float64          `json:"startSec"`
	EndSec          float64          `json:"endSec"`
	RequestsStarted int64            `json:"requestsStarted"`
	RequestsOK      int64            `json:"requestsOk"`
	RequestsFailed  int64            `json:"requestsFailed"`
	ErrorShare      float64          `json:"errorShare"`
	P50Ns           int64            `json:"p50Ns"`
	P95Ns           int64            `json:"p95Ns"`
	P99Ns           int64            `json:"p99Ns"`
	ServerP50Ns     int64            `json:"serverP50Ns"`
	ServerP95Ns     int64            `json:"serverP95Ns"`
	ServerP99Ns     int64            `json:"serverP99Ns"`
	ErrorBreakdown  map[string]int64 `json:"errorBreakdown,omitempty"`
}

// Recorder collects per-request outcomes across workers.
type Recorder struct {
	mu     sync.Mutex
	events []Event
}

func NewRecorder() *Recorder {
	return &Recorder{events: make([]Event, 0, 4096)}
}

func ErrorClass(status int, err error) string {
	if err != nil {
		switch {
		case errors.Is(err, clientroute.ErrNoActiveInstance):
			return "no_active"
		case errors.Is(err, context.DeadlineExceeded):
			return "timeout"
		case errors.Is(err, context.Canceled):
			return "canceled"
		}
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return "timeout"
		}
		return "transport"
	}
	if status == http.StatusOK {
		return "ok"
	}
	if status >= 500 {
		return "http_5xx"
	}
	if status >= 400 {
		return "http_4xx"
	}
	return fmt.Sprintf("http_%d", status)
}

func (r *Recorder) Add(startedAt time.Time, latency time.Duration, serverNs int64, status int, err error) {
	class := ErrorClass(status, err)
	message := ""
	if err != nil {
		message = err.Error()
	} else if class != "ok" {
		message = http.StatusText(status)
	}
	r.mu.Lock()
	r.events = append(r.events, Event{
		StartedAt:    startedAt,
		CompletedAt:  startedAt.Add(latency),
		Latency:      latency,
		ServerNs:     serverNs,
		Status:       status,
		ErrorClass:   class,
		ErrorMessage: message,
		OK:           class == "ok",
	})
	r.mu.Unlock()
}

func (r *Recorder) snapshot(from, to time.Time) []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Event, 0, len(r.events))
	for _, e := range r.events {
		if !from.IsZero() && e.StartedAt.Before(from) {
			continue
		}
		if !to.IsZero() && !e.StartedAt.Before(to) {
			continue
		}
		out = append(out, e)
	}
	return out
}

// Percentiles returns p50/p95/p99 of request latency in nanoseconds.
func (r *Recorder) Percentiles() (int64, int64, int64) {
	return r.PercentilesWindow(time.Time{}, time.Time{})
}

// PercentilesWindow returns latency percentiles for requests started in [from, to).
func (r *Recorder) PercentilesWindow(from, to time.Time) (int64, int64, int64) {
	events := r.snapshot(from, to)
	lat := make([]int64, len(events))
	for i, e := range events {
		lat[i] = int64(e.Latency)
	}
	return percentilesOf(lat)
}

// ServerPercentiles returns percentiles of server-side workload duration.
func (r *Recorder) ServerPercentiles() (int64, int64, int64) {
	return r.ServerPercentilesWindow(time.Time{}, time.Time{})
}

// ServerPercentilesWindow returns server percentiles for requests started in [from, to).
func (r *Recorder) ServerPercentilesWindow(from, to time.Time) (int64, int64, int64) {
	events := r.snapshot(from, to)
	lat := make([]int64, 0, len(events))
	for _, e := range events {
		if e.ServerNs > 0 {
			lat = append(lat, e.ServerNs)
		}
	}
	return percentilesOf(lat)
}

func percentilesOf(lat []int64) (int64, int64, int64) {
	if len(lat) == 0 {
		return 0, 0, 0
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	pick := func(q float64) int64 {
		idx := int(float64(len(lat)-1) * q)
		return lat[idx]
	}
	return pick(0.50), pick(0.95), pick(0.99)
}

// Window counts requests started in [from, to).
func (r *Recorder) Window(from, to time.Time) (ok, failed int64) {
	for _, e := range r.snapshot(from, to) {
		if e.OK {
			ok++
		} else {
			failed++
		}
	}
	return ok, failed
}

// Totals counts all recorded requests.
func (r *Recorder) Totals() (ok, failed int64) {
	return r.Window(time.Time{}, time.Time{})
}

// ErrorBreakdown counts failed requests by error class.
func (r *Recorder) ErrorBreakdown() map[string]int64 {
	out := map[string]int64{}
	for _, e := range r.snapshot(time.Time{}, time.Time{}) {
		if !e.OK {
			out[e.ErrorClass]++
		}
	}
	return out
}

// ErrorExamples returns one representative error message per error class.
func (r *Recorder) ErrorExamples() map[string]string {
	out := map[string]string{}
	for _, e := range r.snapshot(time.Time{}, time.Time{}) {
		if !e.OK {
			if _, exists := out[e.ErrorClass]; !exists {
				out[e.ErrorClass] = e.ErrorMessage
			}
		}
	}
	return out
}

// Phase summarizes requests started in [from, to).
func (r *Recorder) Phase(name string, from, to, origin time.Time) PhaseResult {
	events := r.snapshot(from, to)
	res := PhaseResult{
		Name: name, StartSec: from.Sub(origin).Seconds(), EndSec: to.Sub(origin).Seconds(),
		RequestsStarted: int64(len(events)), ErrorBreakdown: map[string]int64{},
	}
	lat := make([]int64, 0, len(events))
	server := make([]int64, 0, len(events))
	for _, e := range events {
		lat = append(lat, int64(e.Latency))
		if e.ServerNs > 0 {
			server = append(server, e.ServerNs)
		}
		if e.OK {
			res.RequestsOK++
		} else {
			res.RequestsFailed++
			res.ErrorBreakdown[e.ErrorClass]++
		}
	}
	if res.RequestsStarted > 0 {
		res.ErrorShare = float64(res.RequestsFailed) / float64(res.RequestsStarted)
	}
	res.P50Ns, res.P95Ns, res.P99Ns = percentilesOf(lat)
	res.ServerP50Ns, res.ServerP95Ns, res.ServerP99Ns = percentilesOf(server)
	return res
}

// DrainCompleted counts window requests that completed after the window ended.
func (r *Recorder) DrainCompleted(windowEnd time.Time) int64 {
	var count int64
	for _, e := range r.snapshot(time.Time{}, windowEnd) {
		if e.CompletedAt.After(windowEnd) {
			count++
		}
	}
	return count
}

// Timeline returns per-second offered and completed request counts.
func (r *Recorder) Timeline(start time.Time) []TimelineBucket {
	r.mu.Lock()
	defer r.mu.Unlock()
	type bucket struct {
		started   int64
		completed int64
		ok        int64
		failed    int64
		latencies []int64
	}
	buckets := map[int64]*bucket{}
	get := func(sec int64) *bucket {
		b := buckets[sec]
		if b == nil {
			b = &bucket{}
			buckets[sec] = b
		}
		return b
	}
	var maxSec int64
	for _, e := range r.events {
		startSec := int64(e.StartedAt.Sub(start).Seconds())
		if startSec < 0 {
			startSec = 0
		}
		endSec := int64(e.CompletedAt.Sub(start).Seconds())
		if endSec < 0 {
			endSec = 0
		}
		if startSec > maxSec {
			maxSec = startSec
		}
		if endSec > maxSec {
			maxSec = endSec
		}
		get(startSec).started++
		b := get(endSec)
		b.completed++
		b.latencies = append(b.latencies, int64(e.Latency))
		if e.OK {
			b.ok++
		} else {
			b.failed++
		}
	}
	out := make([]TimelineBucket, 0, maxSec+1)
	for sec := int64(0); sec <= maxSec; sec++ {
		b := get(sec)
		p50, _, p99 := percentilesOf(b.latencies)
		out = append(out, TimelineBucket{
			Sec: sec, Started: b.started, Completed: b.completed,
			OK: b.ok, Failed: b.failed, P50Ns: p50, P99Ns: p99,
		})
	}
	return out
}
