package routes

import (
	"sort"
	"sync"
	"time"
)

// Event is one finished request.
type Event struct {
	At       time.Time
	Latency  time.Duration
	ServerNs int64
	OK       bool
}

// Recorder collects per-request outcomes across workers.
type Recorder struct {
	mu     sync.Mutex
	events []Event
}

func NewRecorder() *Recorder {
	return &Recorder{events: make([]Event, 0, 4096)}
}

func (r *Recorder) Add(latency time.Duration, serverNs int64, ok bool) {
	r.mu.Lock()
	r.events = append(r.events, Event{At: time.Now(), Latency: latency, ServerNs: serverNs, OK: ok})
	r.mu.Unlock()
}

// Percentiles returns p50/p95/p99 of request latency in nanoseconds.
func (r *Recorder) Percentiles() (int64, int64, int64) {
	r.mu.Lock()
	lat := make([]int64, len(r.events))
	for i, e := range r.events {
		lat[i] = int64(e.Latency)
	}
	r.mu.Unlock()
	return percentilesOf(lat)
}

// ServerPercentiles returns p50/p95/p99 of server-side workload duration
// over events that report it (serverNs > 0).
func (r *Recorder) ServerPercentiles() (int64, int64, int64) {
	r.mu.Lock()
	lat := make([]int64, 0, len(r.events))
	for _, e := range r.events {
		if e.ServerNs > 0 {
			lat = append(lat, e.ServerNs)
		}
	}
	r.mu.Unlock()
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

// Window counts ok/failed requests in [from, to).
func (r *Recorder) Window(from, to time.Time) (ok, failed int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.At.Before(from) || !e.At.Before(to) {
			continue
		}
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
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, e := range r.events {
		if e.OK {
			ok++
		} else {
			failed++
		}
	}
	return ok, failed
}

// Timeline returns per-second (ok, failed) counts relative to start.
func (r *Recorder) Timeline(start time.Time) [][3]int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	buckets := map[int64][2]int64{}
	var maxSec int64
	for _, e := range r.events {
		sec := int64(e.At.Sub(start).Seconds())
		if sec < 0 {
			sec = 0
		}
		if sec > maxSec {
			maxSec = sec
		}
		b := buckets[sec]
		if e.OK {
			b[0]++
		} else {
			b[1]++
		}
		buckets[sec] = b
	}
	out := make([][3]int64, 0, maxSec+1)
	for sec := int64(0); sec <= maxSec; sec++ {
		b := buckets[sec]
		out = append(out, [3]int64{sec, b[0], b[1]})
	}
	return out
}
