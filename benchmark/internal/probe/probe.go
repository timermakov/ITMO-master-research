package probe

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/itmo-vkr/dwss/warmkit"
)

var httpClient = &http.Client{Timeout: 30 * time.Second}

// Sample holds primary (workload) and secondary (E2E) latency for one probe.
type Sample struct {
	WorkloadNs int64 `json:"workloadNs"`
	E2ENs      int64 `json:"e2eNs"`
}

// TFirst issues one non-shadow GET /work and returns workload + E2E latency.
func TFirst(baseURL string, p warmkit.WorkloadProfile) (Sample, error) {
	u := fmt.Sprintf("%s/work?seed=%d&samples=%d", baseURL, p.Seed, p.Samples)
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return Sample{}, err
	}
	start := time.Now()
	resp, err := httpClient.Do(req)
	if err != nil {
		return Sample{}, err
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	e2e := time.Since(start).Nanoseconds()
	if resp.StatusCode != http.StatusOK {
		return Sample{}, fmt.Errorf("probe status %d", resp.StatusCode)
	}
	var out struct {
		DurationNs int64 `json:"duration_ns"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Sample{E2ENs: e2e}, nil
	}
	workload := out.DurationNs
	if workload <= 0 {
		workload = e2e
	}
	return Sample{WorkloadNs: workload, E2ENs: e2e}, nil
}

// TSeries issues k sequential non-shadow GET /work requests; first is T_first.
func TSeries(baseURL string, p warmkit.WorkloadProfile, k int) ([]Sample, error) {
	if k < 1 {
		k = 1
	}
	out := make([]Sample, 0, k)
	for i := 0; i < k; i++ {
		s, err := TFirst(baseURL, p)
		if err != nil {
			return out, err
		}
		out = append(out, s)
	}
	return out, nil
}
