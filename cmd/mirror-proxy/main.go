package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/go-zookeeper/zk"
	"github.com/itmo-vkr/dwss/internal/envcfg"
	"github.com/itmo-vkr/dwss/internal/pprofserver"
	"github.com/itmo-vkr/dwss/warmkit"
)

const (
	envHTTPAddr    = "DWSS_PROXY_HTTP_ADDR"
	envZKEndpoints = "DWSS_PROXY_ZK_ENDPOINTS"
	envServiceName = "DWSS_PROXY_SERVICE_NAME"
	envShutdownSec = "DWSS_PROXY_SHUTDOWN_SEC"
	envAddrMap     = "DWSS_PROXY_ADDR_MAP"
)

// parseAddrMap parses "cluster-addr=host-addr,..." for running the proxy
// outside the cluster network (empty for in-cluster runs).
func parseAddrMap(raw string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) == 2 && parts[0] != "" {
			out[parts[0]] = parts[1]
		}
	}
	return out
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	addr, err := envcfg.Required(envHTTPAddr)
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	endpoints, err := envcfg.RequiredCSV(envZKEndpoints)
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	service, err := envcfg.Required(envServiceName)
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}
	shutdownSec, err := envcfg.RequiredInt(envShutdownSec)
	if err != nil {
		logger.Error("config", slog.String("err", err.Error()))
		os.Exit(1)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pprofSrv, err := pprofserver.StartFromEnv(ctx, logger)
	if err != nil {
		logger.Error("pprof", slog.String("err", err.Error()))
		os.Exit(1)
	}

	conn, events, err := zk.Connect(endpoints, time.Duration(shutdownSec)*time.Second)
	if err != nil {
		logger.Error("zk", slog.String("err", err.Error()))
		os.Exit(1)
	}

	router := newProxyRouter(logger, conn, service)
	router.endpoints = endpoints
	router.sessionTimeout = time.Duration(shutdownSec) * time.Second
	router.addrMap = parseAddrMap(os.Getenv(envAddrMap))
	go router.watchSession(events)
	go router.watchMirror(ctx)
	go router.watchInstances(ctx)

	mux := http.NewServeMux()
	mux.Handle("/", router)
	mux.Handle("GET /metrics", router.MetricsHandler())

	srv := &http.Server{Addr: addr, Handler: mux}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("listen", slog.String("err", err.Error()))
		}
	}()
	logger.Info("mirror-proxy listening", slog.String("addr", addr))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shCtx, shCancel := context.WithTimeout(context.Background(), time.Duration(shutdownSec)*time.Second)
	defer shCancel()
	_ = srv.Shutdown(shCtx)
	if pprofSrv != nil {
		_ = pprofSrv.Stop(shCtx)
	}
}

type proxyRouter struct {
	log     *slog.Logger
	service string

	connPtr        atomic.Pointer[zk.Conn]
	endpoints      []string
	sessionTimeout time.Duration
	addrMap        map[string]string

	mu   sync.RWMutex
	cfg  warmkit.MirrorConfig
	inst map[string]string

	proxyMu sync.Mutex
	proxies map[string]*httputil.ReverseProxy

	requestsOK     int64
	requestsFailed int64
	shadowSent     int64
	shadowErrors   int64
	activeSequence atomic.Uint64
}

func newProxyRouter(log *slog.Logger, conn *zk.Conn, service string) *proxyRouter {
	p := &proxyRouter{
		log:     log,
		service: service,
		inst:    make(map[string]string),
		proxies: make(map[string]*httputil.ReverseProxy),
	}
	p.connPtr.Store(conn)
	return p
}

func (p *proxyRouter) getConn() *zk.Conn {
	return p.connPtr.Load()
}

// watchSession re-dials ZooKeeper when the session expires, so watches recover
// without a proxy restart.
func (p *proxyRouter) watchSession(events <-chan zk.Event) {
	for ev := range events {
		if ev.State != zk.StateExpired {
			continue
		}
		p.log.Warn("zk session expired, reconnecting")
		old := p.getConn()
		old.Close()
		for {
			conn, evCh, err := zk.Connect(p.endpoints, p.sessionTimeout)
			if err != nil {
				p.log.Error("zk redial", slog.String("err", err.Error()))
				time.Sleep(2 * time.Second)
				continue
			}
			p.connPtr.Store(conn)
			p.log.Info("zk session re-established")
			go p.watchSession(evCh)
			return
		}
	}
}

func (p *proxyRouter) watchMirror(ctx context.Context) {
	path := "/config/" + p.service + "/mirror"
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		cfg, err := warmkit.ReadMirrorConfig(p.getConn(), p.service)
		if err == nil {
			p.mu.Lock()
			p.cfg = cfg
			p.mu.Unlock()
		}
		_, _, events, err := p.getConn().GetW(path)
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		select {
		case <-events:
		case <-ctx.Done():
			return
		}
	}
}

func (p *proxyRouter) watchInstances(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		children, _, ch, err := p.getConn().ChildrenW("/services/" + p.service + "/instances")
		if err != nil {
			time.Sleep(time.Second)
			continue
		}
		p.refreshInstances(children)
		select {
		case ev := <-ch:
			if ev.Type == zk.EventNodeChildrenChanged {
				continue
			}
		case <-ctx.Done():
			return
		}
	}
}

func (p *proxyRouter) refreshInstances(children []string) {
	m := make(map[string]string)
	base := "/services/" + p.service + "/instances/"
	for _, id := range children {
		b, _, err := p.getConn().Get(base + id)
		if err != nil {
			continue
		}
		var rec warmkit.InstanceRecord
		if json.Unmarshal(b, &rec) == nil {
			m[id] = rec.Addr
		}
	}
	p.mu.Lock()
	p.inst = m
	p.mu.Unlock()
}

func (p *proxyRouter) activeAddress(cfg warmkit.MirrorConfig, instances map[string]string) (string, bool) {
	available := make([]string, 0, len(cfg.ActiveIDs()))
	for _, id := range cfg.ActiveIDs() {
		if addr := instances[id]; addr != "" {
			available = append(available, addr)
		}
	}
	if len(available) == 0 {
		return "", false
	}
	index := (p.activeSequence.Add(1) - 1) % uint64(len(available))
	return available[index], true
}

func (p *proxyRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.RLock()
	cfg := p.cfg
	inst := p.inst
	p.mu.RUnlock()

	activeAddr, ok := p.activeAddress(cfg, inst)
	if !ok || activeAddr == "" {
		atomic.AddInt64(&p.requestsFailed, 1)
		http.Error(w, "active instance unavailable", http.StatusServiceUnavailable)
		return
	}
	target, err := url.Parse("http://" + p.resolve(activeAddr))
	if err != nil {
		atomic.AddInt64(&p.requestsFailed, 1)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	proxy := p.reverseProxy(target)
	proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, _ error) {
		atomic.AddInt64(&p.requestsFailed, 1)
		rw.WriteHeader(http.StatusBadGateway)
	}
	proxy.ModifyResponse = func(*http.Response) error {
		atomic.AddInt64(&p.requestsOK, 1)
		return nil
	}
	proxy.ServeHTTP(w, r)

	if r.Method == http.MethodGet && cfg.Enabled && cfg.Ratio > 0 {
		if rand.Float64() < cfg.Ratio {
			warmAddr, ok := inst[cfg.TargetInstanceID]
			if ok && warmAddr != "" {
				atomic.AddInt64(&p.shadowSent, 1)
				go p.mirrorRequest(r, warmAddr)
			}
		}
	}
}

// reverseProxy caches one reverse proxy per upstream target; creating it per
// request previously put allocations on the hot path.
func (p *proxyRouter) reverseProxy(target *url.URL) *httputil.ReverseProxy {
	key := target.String()
	p.proxyMu.Lock()
	defer p.proxyMu.Unlock()
	rp, ok := p.proxies[key]
	if !ok {
		rp = httputil.NewSingleHostReverseProxy(target)
		p.proxies[key] = rp
	}
	return rp
}

// resolve maps cluster-internal addresses for host-side runs (empty map in-cluster).
func (p *proxyRouter) resolve(addr string) string {
	if mapped, ok := p.addrMap[addr]; ok {
		return mapped
	}
	return addr
}

func (p *proxyRouter) mirrorRequest(r *http.Request, addr string) {
	u, err := url.Parse("http://" + p.resolve(addr) + r.URL.RequestURI())
	if err != nil {
		return
	}
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		return
	}
	req.Header = r.Header.Clone()
	req.Header.Set(warmkit.HeaderShadow, warmkit.ShadowValue)
	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		atomic.AddInt64(&p.shadowErrors, 1)
		return
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
}

// MetricsHandler exposes proxy counters in Prometheus text format.
func (p *proxyRouter) MetricsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		var b strings.Builder
		labels := fmt.Sprintf("service=%q,route=%q", p.service, "proxy")
		fmt.Fprintf(&b, "# HELP dwss_proxy_requests_total Proxied requests by result.\n# TYPE dwss_proxy_requests_total counter\ndwss_proxy_requests_total{%s,result=\"ok\"} %d\ndwss_proxy_requests_total{%s,result=\"error\"} %d\n",
			labels, atomic.LoadInt64(&p.requestsOK), labels, atomic.LoadInt64(&p.requestsFailed))
		fmt.Fprintf(&b, "# HELP dwss_proxy_shadow_sent_total Shadow copies sent to the warmup instance.\n# TYPE dwss_proxy_shadow_sent_total counter\ndwss_proxy_shadow_sent_total{%s} %d\n",
			labels, atomic.LoadInt64(&p.shadowSent))
		fmt.Fprintf(&b, "# HELP dwss_proxy_shadow_errors_total Shadow copies that failed.\n# TYPE dwss_proxy_shadow_errors_total counter\ndwss_proxy_shadow_errors_total{%s} %d\n",
			labels, atomic.LoadInt64(&p.shadowErrors))
		_, _ = w.Write([]byte(b.String()))
	}
}
