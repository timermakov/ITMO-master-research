#!/usr/bin/env bash
set -euo pipefail

mode=${1:?usage: run_v4.sh pilot|steady|warmup|capacity|capacity-final}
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

preflight() {
    for attempt in $(seq 1 12); do
        if curl --max-time 2 -fsS "$DWSS_BENCH_ACTIVE_URL/state" >/dev/null \
            && curl --max-time 2 -fsS "$DWSS_BENCH_WARMUP_URL/state" >/dev/null \
            && curl --max-time 2 -fsS "$DWSS_BENCH_COORD_URL/healthz" >/dev/null; then
            return 0
        fi
        sleep 5
    done
    echo "stand preflight failed" >&2
    return 1
}

record_tcp_state() {
    if [[ "${OSTYPE:-}" == msys* ]]; then
        python scripts/tcp_state.py > "$1/tcp-$2.json"
    fi
}

run_point() {
    local group=$1 rep=$2 rps=$3 clients=$4 scenario=$5 ratio=$6
    local name="r${rep}-rps${rps}-c${clients}-${scenario}-ratio${ratio}"
    local out="$base/$group/$name"
    mkdir -p "$out"
    preflight
    echo "[v4] $group $name"
    record_tcp_state "$out" before
    DWSS_BENCH_RPS=$rps DWSS_BENCH_CLIENTS=$clients DWSS_BENCH_ROUTE_RATIO=$ratio \
        DWSS_BENCH_FIXED_WINDOW_SEC=60 DWSS_BENCH_STABILIZE_SEC=10 \
        go run ./cmd/bench run --scenarios "$scenario" --out "$out" 2>&1 | tee "$out/run.log"
    record_tcp_state "$out" after
    python scripts/check_routes.py "$out/routes.json" | tee "$out/check.json"
    sleep "${DWSS_V4_COOLDOWN_SEC:-10}"
}

run_strict_point() {
    local group=$1 rep=$2 rps=$3 clients=$4 scenario=$5 ratio=$6
    run_point "$group" "$rep" "$rps" "$clients" "$scenario" "$ratio"
    local name="r${rep}-rps${rps}-c${clients}-${scenario}-ratio${ratio}"
    python scripts/check_routes.py "$base/$group/$name/routes.json" --require-offered >/dev/null
}

set_ramp() {
    local ramp=$1
    echo "[v4] coordinator ramp=$ramp"
    cd "$root"
    DWSS_COORD_RAMP_MODE=$ramp DWSS_COORD_RAMP_FIXED=0.3 DWSS_COORD_RAMP_LINEAR_TARGET=1.0 \
        docker compose -f deploy/docker-compose.yml --env-file .env.local \
        up -d --no-deps --force-recreate warmup-coordinator >/dev/null
    cd benchmark
    sleep 2
    export DWSS_BENCH_COORD_RAMP_MODE=$ramp
    export DWSS_BENCH_COORD_RAMP_FIXED=0.3
    export DWSS_BENCH_COORD_RAMP_LINEAR_TARGET=1.0
}

run_warmup_point() {
    local ramp=$1 rep=$2 clients=$3 scenario=$4
    local name="r${rep}-rps50-c${clients}-${scenario}-${ramp}"
    local out="$base/warmup-$ramp/$name"
    mkdir -p "$out"
    preflight
    echo "[v4] warmup $ramp $name"
    record_tcp_state "$out" before
    DWSS_BENCH_RPS=50 DWSS_BENCH_CLIENTS=$clients DWSS_BENCH_FIXED_WINDOW_SEC=0 \
        go run ./cmd/bench run --scenarios "$scenario" --out "$out" 2>&1 | tee "$out/run.log"
    record_tcp_state "$out" after
    python scripts/check_routes.py "$out/routes.json" --require-offered | tee "$out/check.json"
    sleep "${DWSS_V4_COOLDOWN_SEC:-10}"
}

run_capacity_grid() {
    local first_rep=$1 last_rep=$2 rps=$3
    for ((rep=first_rep; rep<=last_rep; rep++)); do
        if ((rep % 2)); then
            specs=("steady-d:0" "steady-p:0" "steady-c:0" "steady-p:1.0" "steady-c:1.0")
        else
            specs=("steady-c:1.0" "steady-p:1.0" "steady-c:0" "steady-p:0" "steady-d:0")
        fi
        for spec in "${specs[@]}"; do
            run_point capacity "$rep" "$rps" 4 "${spec%%:*}" "${spec##*:}"
        done
    done
}

case "$mode" in
    pilot)
        for rps in 50 200 400; do
            for scenario in steady-d steady-p steady-c; do
                run_strict_point pilot 1 "$rps" 4 "$scenario" 0
            done
            for scenario in steady-p steady-c; do
                run_strict_point pilot 1 "$rps" 4 "$scenario" 1.0
            done
        done
        ;;
    steady)
        for rep in 1 2 3; do
            for rps in 50 200; do
                for ratio in 0 0.3 1.0; do
                    scenarios=(steady-p steady-c)
                    if ((rep % 2 == 0)); then scenarios=(steady-c steady-p); fi
                    for scenario in "${scenarios[@]}"; do
                        run_strict_point steady "$rep" "$rps" 4 "$scenario" "$ratio"
                    done
                    if [[ "$ratio" == "0" ]]; then
                        run_strict_point steady "$rep" "$rps" 4 steady-d 0
                    fi
                done
            done
            for clients in 1 2; do
                for rps in 50 200; do
                    for scenario in steady-d steady-p steady-c; do
                        run_strict_point steady "$rep" "$rps" "$clients" "$scenario" 0
                    done
                done
            done
        done
        ;;
    warmup)
        for ramp in steps fixed linear; do
            set_ramp "$ramp"
            for rep in 1 2 3 4 5; do
                for clients in 1 2 4; do
                    scenarios=(route-p route-c)
                    if ((rep % 2 == 0)); then scenarios=(route-c route-p); fi
                    for scenario in "${scenarios[@]}"; do
                        run_warmup_point "$ramp" "$rep" "$clients" "$scenario"
                    done
                done
            done
        done
        ;;
    capacity)
        for rps in ${DWSS_V4_RPS_LIST:-50 100 200 300 400 500 600 800}; do
            run_capacity_grid 1 2 "$rps"
            if python scripts/capacity_stop.py "$base/capacity" "$rps" 4 2; then
                echo "[v4] capacity continues after $rps RPS"
            else
                echo "[v4] all configurations violated SLO in two runs at $rps RPS; stop"
                break
            fi
        done
        ;;
    capacity-final)
        for rps in ${DWSS_V4_RPS_LIST:?set DWSS_V4_RPS_LIST for the knee region}; do
            run_capacity_grid 3 5 "$rps"
        done
        ;;
    *)
        echo "unknown mode: $mode" >&2
        exit 2
        ;;
esac
