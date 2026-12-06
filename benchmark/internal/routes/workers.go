package routes

import (
	"context"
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

// RunWorkers drives n executors in parallel at a combined rate of rps until ctx
// ends. Each worker issues requests sequentially at rps/n.
func RunWorkers(ctx context.Context, execs []Executor, path string, rps int, rec *Recorder) {
	if len(execs) == 0 || rps <= 0 {
		return
	}
	var wg sync.WaitGroup
	for _, ex := range execs {
		wg.Add(1)
		go func(ex Executor) {
			defer wg.Done()
			interval := time.Duration(float64(time.Second) * float64(len(execs)) / float64(rps))
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				start := time.Now()
				status, serverNs, err := ex.Do(ctx, path)
				rec.Add(time.Since(start), serverNs, err == nil && status == 200)
				if d := time.Since(start); d < interval {
					select {
					case <-time.After(interval - d):
					case <-ctx.Done():
						return
					}
				}
			}
		}(ex)
	}
	wg.Wait()
}
