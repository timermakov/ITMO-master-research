package workload

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

type Report struct {
	ClientID int64 `json:"clientID"`
	Samples  int   `json:"samples"`
	P50      int64 `json:"p50"`
}

type ReportResult struct {
	Report   Report `json:"report"`
	CacheHit bool   `json:"cacheHit"`
	BuildNs  int64  `json:"buildNs"`
	LookupNs int64  `json:"lookupNs"`
}

type L1Snapshot struct {
	Entries  int   `json:"entries"`
	Bytes    int64 `json:"bytes"`
	Hits     int64 `json:"hits"`
	Misses   int64 `json:"misses"`
	Builds   int64 `json:"builds"`
	InFlight int   `json:"inFlight"`
}

type reportCall struct {
	done       chan struct{}
	result     ReportResult
	generation uint64
}

type ReportStore struct {
	source *EventSource

	mu         sync.Mutex
	cache      map[int64]Report
	inFlight   map[int64]*reportCall
	bytes      int64
	hits       int64
	misses     int64
	builds     int64
	generation uint64
	required   map[int64]struct{}
	completed  int
	readyAt    time.Time
}

func NewReportStore(source *EventSource) *ReportStore {
	return &ReportStore{
		source:   source,
		cache:    make(map[int64]Report),
		inFlight: make(map[int64]*reportCall),
	}
}

func (s *ReportStore) Get(ctx context.Context, clientID int64) (ReportResult, error) {
	start := time.Now()
	s.mu.Lock()
	if report, ok := s.cache[clientID]; ok {
		s.hits++
		s.mu.Unlock()
		return ReportResult{Report: report, CacheHit: true, LookupNs: time.Since(start).Nanoseconds()}, nil
	}
	s.misses++
	if call, ok := s.inFlight[clientID]; ok {
		s.mu.Unlock()
		select {
		case <-call.done:
			result := call.result
			result.LookupNs = time.Since(start).Nanoseconds()
			return result, nil
		case <-ctx.Done():
			return ReportResult{}, ctx.Err()
		}
	}
	call := &reportCall{done: make(chan struct{}), generation: s.generation}
	s.inFlight[clientID] = call
	s.mu.Unlock()

	call.result = s.build(clientID)
	s.mu.Lock()
	if call.generation == s.generation {
		if _, exists := s.cache[clientID]; !exists {
			s.cache[clientID] = call.result.Report
			s.bytes += reportBytes(call.result.Report)
			s.builds++
			if _, required := s.required[clientID]; required {
				s.completed++
				if s.completed == len(s.required) && s.readyAt.IsZero() {
					s.readyAt = time.Now()
				}
			}
		}
		if current := s.inFlight[clientID]; current == call {
			delete(s.inFlight, clientID)
		}
	}
	call.result.LookupNs = time.Since(start).Nanoseconds()
	close(call.done)
	s.mu.Unlock()
	return call.result, nil
}

func (s *ReportStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.generation++
	s.cache = make(map[int64]Report)
	s.inFlight = make(map[int64]*reportCall)
	s.bytes = 0
	s.hits = 0
	s.misses = 0
	s.builds = 0
	s.completed = 0
	s.required = make(map[int64]struct{})
	s.readyAt = time.Time{}
}

var ErrWorkSetConflict = errors.New("work set is already configured; reset before starting a different session")

func (s *ReportStore) SetWorkSet(clientIDs []int64) error {
	next := make(map[int64]struct{}, len(clientIDs))
	for _, clientID := range clientIDs {
		next[clientID] = struct{}{}
	}
	if len(next) == 0 {
		return errors.New("work set must not be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if sameWorkSet(s.required, next) {
		return nil
	}
	if len(s.required) > 0 {
		return ErrWorkSetConflict
	}
	s.required = next
	s.completed = 0
	for clientID := range next {
		if _, ok := s.cache[clientID]; ok {
			s.completed++
		}
	}
	if s.completed == len(next) {
		s.readyAt = time.Now()
	}
	return nil
}

func sameWorkSet(a, b map[int64]struct{}) bool {
	if len(a) != len(b) {
		return false
	}
	for clientID := range a {
		if _, ok := b[clientID]; !ok {
			return false
		}
	}
	return true
}

type WorkSnapshot struct {
	Required  int        `json:"required"`
	Completed int        `json:"completed"`
	Ready     bool       `json:"ready"`
	ReadyAt   *time.Time `json:"readyAt,omitempty"`
}

func (s *ReportStore) WorkSnapshot() WorkSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	required := len(s.required)
	snapshot := WorkSnapshot{
		Required:  required,
		Completed: s.completed,
		Ready:     required > 0 && s.completed == required,
	}
	if !s.readyAt.IsZero() {
		readyAt := s.readyAt
		snapshot.ReadyAt = &readyAt
	}
	return snapshot
}

func (s *ReportStore) Snapshot() L1Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return L1Snapshot{
		Entries: len(s.cache), Bytes: s.bytes, Hits: s.hits, Misses: s.misses,
		Builds: s.builds, InFlight: len(s.inFlight),
	}
}

func (s *ReportStore) build(clientID int64) ReportResult {
	start := time.Now()
	values := s.source.Events(clientID)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	p50 := int64(0)
	if len(values) > 0 {
		middle := len(values) / 2
		p50 = values[middle]
		if len(values)%2 == 0 {
			p50 = values[middle-1] + (values[middle]-values[middle-1])/2
		}
	}
	return ReportResult{
		Report:  Report{ClientID: clientID, Samples: len(values), P50: p50},
		BuildNs: time.Since(start).Nanoseconds(),
	}
}

func reportBytes(Report) int64 {
	return 64
}
