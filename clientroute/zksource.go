package clientroute

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/go-zookeeper/zk"
	"github.com/itmo-vkr/dwss/warmkit"
)

// ZKSource reads instance topology and mirror configuration from ZooKeeper.
// It survives session loss: watchers keep retrying and the source reconnects,
// so the Client falls back to cached snapshots while ZooKeeper is down.
type ZKSource struct {
	endpoints []string
	service   string
	timeout   time.Duration
	onState   func(connected bool)

	mu      sync.Mutex
	conn    *zk.Conn
	resetCh chan struct{}
	closed  bool
}

// NewZKSource dials ZooKeeper lazily on first watch. onState is optional and
// reports session connectivity for metrics.
func NewZKSource(endpoints []string, service string, sessionTimeout time.Duration, onState func(bool)) *ZKSource {
	return &ZKSource{
		endpoints: endpoints,
		service:   service,
		timeout:   sessionTimeout,
		onState:   onState,
		resetCh:   make(chan struct{}),
	}
}

func (z *ZKSource) setConn(conn *zk.Conn, events <-chan zk.Event) {
	z.mu.Lock()
	z.conn = conn
	z.mu.Unlock()
	go z.monitor(conn, events)
}

func (z *ZKSource) monitor(conn *zk.Conn, events <-chan zk.Event) {
	for ev := range events {
		switch ev.State {
		case zk.StateHasSession:
			if z.onState != nil {
				z.onState(true)
			}
		case zk.StateExpired:
			if z.onState != nil {
				z.onState(false)
			}
			conn.Close()
			z.mu.Lock()
			if !z.closed {
				close(z.resetCh)
				z.resetCh = make(chan struct{})
			}
			z.conn = nil
			z.mu.Unlock()
			return
		}
	}
}

func (z *ZKSource) currentConn(ctx context.Context) (*zk.Conn, error) {
	z.mu.Lock()
	conn := z.conn
	closed := z.closed
	z.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("zk source closed")
	}
	if conn != nil {
		return conn, nil
	}
	newConn, events, err := zk.Connect(z.endpoints, z.timeout)
	if err != nil {
		return nil, err
	}
	z.setConn(newConn, events)
	return newConn, nil
}

func (z *ZKSource) resetSignal() <-chan struct{} {
	z.mu.Lock()
	defer z.mu.Unlock()
	return z.resetCh
}

// WatchInstances streams topology snapshots of /services/<service>/instances.
func (z *ZKSource) WatchInstances(ctx context.Context) (<-chan map[string]warmkit.InstanceRecord, error) {
	out := make(chan map[string]warmkit.InstanceRecord, 1)
	path := "/services/" + z.service + "/instances"
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			conn, err := z.currentConn(ctx)
			if err != nil {
				if !sleepOrDone(ctx, time.Second) {
					return
				}
				continue
			}
			children, _, events, err := conn.ChildrenW(path)
			if err != nil {
				if !sleepOrDone(ctx, time.Second) {
					return
				}
				continue
			}
			snap := fetchInstances(conn, path, children)
			select {
			case out <- snap:
			case <-ctx.Done():
				return
			}
			select {
			case <-events:
			case <-z.resetSignal():
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

func fetchInstances(conn *zk.Conn, base string, children []string) map[string]warmkit.InstanceRecord {
	out := make(map[string]warmkit.InstanceRecord, len(children))
	for _, id := range children {
		b, _, err := conn.Get(base + "/" + id)
		if err != nil {
			continue
		}
		var rec warmkit.InstanceRecord
		if json.Unmarshal(b, &rec) == nil {
			out[id] = rec
		}
	}
	return out
}

// WatchMirror streams mirror configuration updates of /config/<service>/mirror.
func (z *ZKSource) WatchMirror(ctx context.Context) (<-chan warmkit.MirrorConfig, error) {
	out := make(chan warmkit.MirrorConfig, 1)
	path := "/config/" + z.service + "/mirror"
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			conn, err := z.currentConn(ctx)
			if err != nil {
				if !sleepOrDone(ctx, time.Second) {
					return
				}
				continue
			}
			b, _, events, err := conn.GetW(path)
			if err != nil {
				if !sleepOrDone(ctx, time.Second) {
					return
				}
				continue
			}
			var cfg warmkit.MirrorConfig
			if len(b) > 0 {
				_ = json.Unmarshal(b, &cfg)
			}
			select {
			case out <- cfg:
			case <-ctx.Done():
				return
			}
			select {
			case <-events:
			case <-z.resetSignal():
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// Close terminates the ZooKeeper connection.
func (z *ZKSource) Close() error {
	z.mu.Lock()
	defer z.mu.Unlock()
	z.closed = true
	if z.conn != nil {
		z.conn.Close()
	}
	return nil
}

func sleepOrDone(ctx context.Context, d time.Duration) bool {
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
