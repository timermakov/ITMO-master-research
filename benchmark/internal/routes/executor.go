// Package routes drives load over the two mirroring routes: route P through
// mirror-proxy and route C through the clientroute library.
package routes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/itmo-vkr/dwss/clientroute"
)

// Executor issues one primary request and reports its status plus the
// server-side workload duration when the service reports it (0 otherwise).
type Executor interface {
	Do(ctx context.Context, path string) (status int, serverNs int64, err error)
}

// ProxyExecutor sends requests through mirror-proxy (route P).
type ProxyExecutor struct {
	base   string
	client *http.Client
}

func NewProxyExecutor(proxyURL string) *ProxyExecutor {
	return &ProxyExecutor{base: proxyURL, client: &http.Client{Timeout: 30 * time.Second}}
}

func (e *ProxyExecutor) Do(ctx context.Context, path string) (int, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.base+path, nil)
	if err != nil {
		return 0, 0, err
	}
	resp, err := e.client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode, 0, nil
	}
	var body struct {
		DurationNs int64 `json:"duration_ns"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return resp.StatusCode, 0, nil
	}
	return resp.StatusCode, body.DurationNs, nil
}

// ClientExecutor sends requests via the clientroute library (route C).
type ClientExecutor struct {
	c *clientroute.Client
}

func NewClientExecutor(c *clientroute.Client) *ClientExecutor {
	return &ClientExecutor{c: c}
}

func (e *ClientExecutor) Do(ctx context.Context, path string) (int, int64, error) {
	status, _, serverNs, err := e.c.DoDetail(ctx, path)
	return status, serverNs, err
}

// BuildClientExecutors creates n independent route-C clients. resolveAddr maps
// cluster-internal addresses to host-reachable ones.
func BuildClientExecutors(ctx context.Context, zkEndpoints []string, service string, n int, resolveAddr func(string) string) ([]Executor, []func(), error) {
	if n < 1 {
		return nil, nil, fmt.Errorf("clients must be >= 1")
	}
	execs := make([]Executor, 0, n)
	closers := make([]func(), 0, n)
	for i := 0; i < n; i++ {
		src := clientroute.NewZKSource(zkEndpoints, service, 10*time.Second, nil)
		c, err := clientroute.NewClient(ctx, clientroute.Config{
			ClientID:    fmt.Sprintf("client-%d", i+1),
			ResolveAddr: resolveAddr,
		}, src)
		if err != nil {
			for _, cl := range closers {
				cl()
			}
			return nil, nil, err
		}
		execs = append(execs, NewClientExecutor(c))
		closers = append(closers, func() { _ = c.Close() })
	}
	return execs, closers, nil
}
