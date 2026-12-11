#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
set -a
. ./.env.local
set +a
cd benchmark

export DWSS_BENCH_GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}
export DWSS_BENCH_MAX_WORKERS_PER_CLIENT=64
export DWSS_BENCH_SHADOW_MAX_IN_FLIGHT=64
export DWSS_BENCH_REQUEST_TIMEOUT_MS=10000
export DWSS_BENCH_STABILIZE_SEC=10
export DWSS_BENCH_FIXED_WINDOW_SEC=60
base=${DWSS_V4_OUT:-../results/v4}
analysis="$base/analysis/evidence.json"
if [[ ! -f "$analysis" ]]; then
    echo "missing $analysis; run analyze_v4.py and conclusions_v4.py first" >&2
    exit 1
fi

while read -r rps clients scenario ratio; do
    ratio=${ratio%$'\r'}
    [[ -z "$rps" ]] && continue
    for rep in 4 5; do
        out="$base/steady/r${rep}-rps${rps}-c${clients}-${scenario}-ratio${ratio}"
        if [[ -f "$out/routes.json" ]]; then
            echo "[v4-extra] skip existing $out"
            continue
        fi
        mkdir -p "$out"
        ready=0
        for attempt in $(seq 1 12); do
            if curl --max-time 2 -fsS "$DWSS_BENCH_ACTIVE_URL/state" >/dev/null \
                && curl --max-time 2 -fsS "$DWSS_BENCH_WARMUP_URL/state" >/dev/null \
                && curl --max-time 2 -fsS "$DWSS_BENCH_COORD_URL/healthz" >/dev/null; then
                ready=1
                break
            fi
            sleep 5
        done
        if [[ "$ready" != 1 ]]; then
            echo "stand preflight failed" >&2
            exit 1
        fi
        echo "[v4-extra] rep=$rep rps=$rps clients=$clients scenario=$scenario ratio=$ratio"
        if [[ "${OSTYPE:-}" == msys* ]]; then
            python scripts/tcp_state.py > "$out/tcp-before.json"
        fi
        DWSS_BENCH_RPS=$rps DWSS_BENCH_CLIENTS=$clients DWSS_BENCH_ROUTE_RATIO=$ratio \
            go run ./cmd/bench run --scenarios "$scenario" --out "$out" 2>&1 | tee "$out/run.log"
        if [[ "${OSTYPE:-}" == msys* ]]; then
            python scripts/tcp_state.py > "$out/tcp-after.json"
        fi
        python scripts/check_routes.py "$out/routes.json" | tee "$out/check.json"
        sleep 10
    done
done < <(python - "$analysis" <<'PY'
import json, sys
p = json.load(open(sys.argv[1], encoding="utf-8"))
for item in p.get("highVariance", []):
    print(item["rps"], item["clients"], item["scenario"], f"{item['ratio']:.1f}")
PY
)
