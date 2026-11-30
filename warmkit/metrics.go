package warmkit

import (
	"fmt"
	"net/http"
	"strings"
)

// MetricsHandler exposes warmkit state in Prometheus text format.
func (e *engine) MetricsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		snap := e.Snapshot()
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		var b strings.Builder
		labels := fmt.Sprintf("service=%q,instance=%q", e.cfg.ServiceName, e.cfg.InstanceID)

		b.WriteString("# HELP warmkit_state Current FSM state (1 for the active state).\n")
		b.WriteString("# TYPE warmkit_state gauge\n")
		for _, st := range []State{StateStarting, StateRegistered, StateWarming, StateReady, StateActive, StateFailed} {
			v := 0
			if snap.State == st {
				v = 1
			}
			fmt.Fprintf(&b, "warmkit_state{%s,state=%q} %d\n", labels, st, v)
		}

		fmt.Fprintf(&b, "# HELP warmkit_shadow_count Shadow requests recorded since reset.\n# TYPE warmkit_shadow_count gauge\nwarmkit_shadow_count{%s} %d\n", labels, snap.ShadowCount)
		fmt.Fprintf(&b, "# HELP warmkit_shadow_latency_p95_ns Shadow request latency p95.\n# TYPE warmkit_shadow_latency_p95_ns gauge\nwarmkit_shadow_latency_p95_ns{%s} %d\n", labels, snap.ShadowLatencyP95)
		fmt.Fprintf(&b, "# HELP warmkit_ready_after Ready threshold in shadow requests.\n# TYPE warmkit_ready_after gauge\nwarmkit_ready_after{%s} %d\n", labels, snap.ReadyAfter)
		_, _ = w.Write([]byte(b.String()))
	}
}
