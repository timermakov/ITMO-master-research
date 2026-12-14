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
series_id=${DWSS_L1_SERIES_ID:-$(date -u +%Y%m%dT%H%M%SZ)}
base=${DWSS_L1_OUT:-../results/l1-mvp-runs/$series_id}
reps=${DWSS_L1_REPS:-3}
clients=${DWSS_L1_CLIENTS:-4}
probe=${DWSS_L1_PROBE:-20}
max_ready=${DWSS_L1_MAX_READY_SEC:-60}
rps_list=${DWSS_L1_RPS_LIST:-50 100 200 300 400 500 600 700 800 900 1000}
slo_p99_ms=${DWSS_L1_SLO_P99_MS:-100}
slo_error_share=${DWSS_L1_SLO_ERROR_SHARE:-0.05}
slo_offered_ratio=${DWSS_L1_SLO_OFFERED_RATIO:-0.90}
export GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}

python - "$base" "$series_id" "$trace" "$rps_list" "$reps" "$clients" "$slo_p99_ms" "$slo_error_share" "$slo_offered_ratio" <<'PY'
import datetime, hashlib, json, pathlib, subprocess, sys
base, series_id, trace = pathlib.Path(sys.argv[1]), sys.argv[2], pathlib.Path(sys.argv[3])
base.mkdir(parents=True, exist_ok=True)
config = {
    'seriesId': series_id,
    'startedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'trace': str(trace), 'traceSha256': hashlib.sha256(trace.read_bytes()).hexdigest(),
    'rpsList': [int(value) for value in sys.argv[4].split()],
    'repetitions': int(sys.argv[5]), 'clients': int(sys.argv[6]),
    'slo': {'p99Ms': float(sys.argv[7]), 'errorShare': float(sys.argv[8]), 'offeredRatio': float(sys.argv[9])},
    'gitCommit': subprocess.check_output(['git', 'rev-parse', '--short', 'HEAD'], text=True).strip(),
}
(base / 'series-config.json').write_text(json.dumps(config, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(config, ensure_ascii=False))
PY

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
    if ! python - "$base" "$rps" "$reps" "$slo_p99_ms" "$slo_error_share" "$slo_offered_ratio" <<'PY'
import json, pathlib, sys
base, rps, reps = pathlib.Path(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3])
slo_p99_ms, slo_error_share, slo_offered_ratio = float(sys.argv[4]), float(sys.argv[5]), float(sys.argv[6])
failed = {}
for mode in ('control', 'p', 'c'):
    values = []
    for rep in range(1, reps + 1):
        path = base / f'rps{rps}' / f'r{rep}-{mode}.json'
        data = json.loads(path.read_text(encoding='utf-8'))
        bad = (
            not data['valid'] or data['primary']['errorShare'] >= slo_error_share
            or data['primary']['p99Ms'] >= slo_p99_ms
            or data['primary']['offeredRps'] < slo_offered_ratio * rps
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
