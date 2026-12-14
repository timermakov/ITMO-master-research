package workload

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"
)

const histogramBuckets = 64

type Report struct {
	ClientID  int64    `json:"clientID"`
	Samples   int      `json:"samples"`
	Mean      int64    `json:"mean"`
	P95       int64    `json:"p95"`
	Digest    uint64   `json:"digest"`
	Histogram []uint64 `json:"histogram"`
}

type ReportResult struct {
	Report   Report `json:"report"`
	CacheHit bool   `json:"cacheHit"`
	FetchNs  int64  `json:"fetchNs"`
	BuildNs  int64  `json:"buildNs"`
	LookupNs int64  `json:"lookupNs"`
}

type L1Snapshot struct {
	Entries int   `json:"entries"`
	Bytes   int64 `json:"bytes"`
	Hits    int64 `json:"hits"`
	Misses  int64 `json:"misses"`
}

type reportCall struct {
	done   chan struct{}
	result ReportResult
	err    error
}

type ReportStore struct {
	sourceURL string
	http      *http.Client

	mu       sync.Mutex
	cache    map[int64]Report
	inFlight map[int64]*reportCall
	bytes    int64
	hits     int64
	misses   int64
}

func NewReportStore(sourceURL string, timeout time.Duration) *ReportStore {
	return &ReportStore{
		sourceURL: sourceURL,
		http:      &http.Client{Timeout: timeout},
		cache:     make(map[int64]Report),
		inFlight:  make(map[int64]*reportCall),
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
			call.result.LookupNs = time.Since(start).Nanoseconds()
			return call.result, call.err
		case <-ctx.Done():
			return ReportResult{}, ctx.Err()
		}
	}
	call := &reportCall{done: make(chan struct{})}
	s.inFlight[clientID] = call
	s.mu.Unlock()

	call.result, call.err = s.fetchAndBuild(ctx, clientID)
	s.mu.Lock()
	if call.err == nil {
		s.cache[clientID] = call.result.Report
		s.bytes += reportBytes(call.result.Report)
	}
	delete(s.inFlight, clientID)
	close(call.done)
	s.mu.Unlock()
	call.result.LookupNs = time.Since(start).Nanoseconds()
	return call.result, call.err
}

func (s *ReportStore) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cache = make(map[int64]Report)
	s.bytes = 0
	s.hits = 0
	s.misses = 0
}

func (s *ReportStore) Snapshot() L1Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return L1Snapshot{Entries: len(s.cache), Bytes: s.bytes, Hits: s.hits, Misses: s.misses}
}

func (s *ReportStore) fetchAndBuild(ctx context.Context, clientID int64) (ReportResult, error) {
	fetchStart := time.Now()
	endpoint, err := url.Parse(s.sourceURL)
	if err != nil {
		return ReportResult{}, err
	}
	endpoint.Path = "/events"
	query := endpoint.Query()
	query.Set("clientID", fmt.Sprintf("%d", clientID))
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return ReportResult{}, err
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return ReportResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ReportResult{}, fmt.Errorf("event store status %d", resp.StatusCode)
	}
	var payload EventsResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return ReportResult{}, err
	}
	fetchNs := time.Since(fetchStart).Nanoseconds()
	buildStart := time.Now()
	report := buildReport(payload)
	return ReportResult{
		Report:  report,
		FetchNs: fetchNs,
		BuildNs: time.Since(buildStart).Nanoseconds(),
	}, nil
}

func buildReport(payload EventsResponse) Report {
	values := append([]int64(nil), payload.Values...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	var sum int64
	histogram := make([]uint64, histogramBuckets)
	digest := fnv.New64a()
	for _, value := range values {
		sum += value
		bucket := value * histogramBuckets / 1_000_000
		if bucket >= histogramBuckets {
			bucket = histogramBuckets - 1
		}
		histogram[bucket]++
		_, _ = fmt.Fprintf(digest, "%d,", value)
	}
	mean := int64(0)
	p95 := int64(0)
	if len(values) > 0 {
		mean = sum / int64(len(values))
		p95 = values[(len(values)-1)*95/100]
	}
	return Report{
		ClientID:  payload.ClientID,
		Samples:   len(values),
		Mean:      mean,
		P95:       p95,
		Digest:    digest.Sum64(),
		Histogram: histogram,
	}
}

func reportBytes(report Report) int64 {
	return int64(96 + 8*len(report.Histogram))
}
