#!/usr/bin/env bash
set -euo pipefail

mode=${1:?usage: run_v4.sh pilot}
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
set -a
. ./.env.local
set +a
cd benchmark

export DWSS_BENCH_GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}
export DWSS_BENCH_MAX_WORKERS_PER_CLIENT=${DWSS_BENCH_MAX_WORKERS_PER_CLIENT:-64}
export DWSS_BENCH_SHADOW_MAX_IN_FLIGHT=${DWSS_BENCH_SHADOW_MAX_IN_FLIGHT:-64}
export DWSS_BENCH_REQUEST_TIMEOUT_MS=${DWSS_BENCH_REQUEST_TIMEOUT_MS:-10000}
export DWSS_BENCH_STABILIZE_SEC=10
export DWSS_BENCH_FIXED_WINDOW_SEC=60
base=${DWSS_V4_OUT:-../results/v4}

run_point() {
    local group=$1 rep=$2 rps=$3 clients=$4 scenario=$5 ratio=$6
    local name="r${rep}-rps${rps}-c${clients}-${scenario}-ratio${ratio}"
    local out="$base/$group/$name"
    mkdir -p "$out"
    echo "[v4] $group $name"
    DWSS_BENCH_RPS=$rps DWSS_BENCH_CLIENTS=$clients DWSS_BENCH_ROUTE_RATIO=$ratio \
        go run ./cmd/bench run --scenarios "$scenario" --out "$out" 2>&1 | tee "$out/run.log"
    python scripts/check_routes.py "$out/routes.json" --require-offered | tee "$out/check.json"
}

case "$mode" in
    pilot)
        for rps in 50 200 400; do
            for scenario in steady-d steady-p steady-c; do
                run_point pilot 1 "$rps" 4 "$scenario" 0
            done
            for scenario in steady-p steady-c; do
                run_point pilot 1 "$rps" 4 "$scenario" 1.0
            done
        done
        ;;
    *)
        echo "unknown mode: $mode" >&2
        exit 2
        ;;
esac
