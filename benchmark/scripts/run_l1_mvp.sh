#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
set -a
. ./.env.local
set +a
cd benchmark

go build -o ../bin/l1bench ./cmd/l1bench
trace=${DWSS_L1_TRACE:-traces/l1-mvp-100.json}
base=${DWSS_L1_OUT:-../results/l1-mvp}
reps=${DWSS_L1_REPS:-3}
clients=${DWSS_L1_CLIENTS:-4}
probe=${DWSS_L1_PROBE:-20}
max_ready=${DWSS_L1_MAX_READY_SEC:-60}
rps_list=${DWSS_L1_RPS_LIST:-50 100 200 300 400 500 600 800}
export GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}

for rps in $rps_list; do
    for ((rep=1; rep<=reps; rep++)); do
        modes=(control p c)
        if ((rep % 2 == 0)); then modes=(c p control); fi
        for mode in "${modes[@]}"; do
            out="$base/rps$rps/r$rep-$mode.json"
            if [[ -f "$out" ]]; then
                echo "[l1] skip existing $out"
                continue
            fi
            echo "[l1] rps=$rps rep=$rep mode=$mode"
            ../bin/l1bench \
                -mode "$mode" -rps "$rps" -clients "$clients" -trace "$trace" -out "$out" \
                -active "$DWSS_BENCH_ACTIVE_URL" -warmup "$DWSS_BENCH_WARMUP_URL" \
                -proxy "$DWSS_BENCH_PROXY_URL" -coord "$DWSS_BENCH_COORD_URL" \
                -zk "127.0.0.1:${DWSS_ZK_CLIENT_PORT:-2181}" -service "$DWSS_SERVICE_NAME" \
                -probe "$probe" -max-ready "${max_ready}s" -timeout 10s
            sleep 2
        done
    done
    if ! python - "$base" "$rps" "$reps" <<'PY'
import json, pathlib, sys
base, rps, reps = pathlib.Path(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3])
failed = {}
for mode in ('control', 'p', 'c'):
    values = []
    for rep in range(1, reps + 1):
        path = base / f'rps{rps}' / f'r{rep}-{mode}.json'
        data = json.loads(path.read_text(encoding='utf-8'))
        bad = (
            not data['valid'] or data['primary']['errorShare'] >= .05
            or data['primary']['p99Ms'] >= 50
            or data['primary']['offeredRps'] < .95 * rps
        )
        values.append(bad)
    failed[mode] = values
    print(f'RPS={rps} mode={mode} SLO failures={values}')
if all(sum(values) >= 2 for values in failed.values()):
    sys.exit(1)
PY
    then
        echo "[l1] all modes violated SLO in at least two runs at $rps RPS; stop"
        break
    fi
done
