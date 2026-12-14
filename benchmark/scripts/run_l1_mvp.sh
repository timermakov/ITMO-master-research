#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
set -a
. ./.env.local
set +a
cd benchmark

go build -o ../bin/l1bench ./cmd/l1bench
series_id=${DWSS_L1_SERIES_ID:-$(date -u +%Y%m%dT%H%M%SZ)}
base=${DWSS_L1_OUT:-../results/l1-mvp-runs/$series_id}
mkdir -p "$base"
reps=${DWSS_L1_REPS:-3}
clients=${DWSS_L1_CLIENTS:-4}
probe=${DWSS_L1_PROBE:-20}
max_ready=${DWSS_L1_MAX_READY_SEC:-60}
rps_start=${DWSS_L1_RPS_START:-50}
rps_step=${DWSS_L1_RPS_STEP:-100}
max_rps=${DWSS_L1_MAX_RPS:-0}
sample_seed=${DWSS_L1_SAMPLE_SEED:-42}
key_space=${DWSS_L1_KEY_SPACE:-1000}
sample_size=${DWSS_L1_SAMPLE_SIZE:-100}
slo_p99_ms=${DWSS_L1_SLO_P99_MS:-100}
slo_error_share=${DWSS_L1_SLO_ERROR_SHARE:-0.05}
slo_offered_ratio=${DWSS_L1_SLO_OFFERED_RATIO:-0.90}
export GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}

if [[ -n "${DWSS_L1_TRACE:-}" ]]; then
    trace=$DWSS_L1_TRACE
else
    trace="$base/resolved-trace.json"
    python - "$trace" "$sample_seed" "$key_space" "$sample_size" <<'PY'
import json, pathlib, random, sys
path, seed, key_space, sample_size = pathlib.Path(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3]), int(sys.argv[4])
if sample_size < 1 or key_space < sample_size:
    raise SystemExit('sample size must be in [1, key space]')
ids = random.Random(seed).sample(range(key_space), sample_size)
payload = {
    'name': f'random-{sample_size}-of-{key_space}-seed-{seed}',
    'description': 'Uniform sample without replacement. Resolved IDs and SHA-256 define the reproducible trace.',
    'sampling': {'seed': seed, 'keySpace': key_space, 'sampleSize': sample_size, 'withReplacement': False},
    'clientIDs': ids,
}
path.write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding='utf-8')
PY
fi

python - "$base" "$series_id" "$trace" "$rps_start" "$rps_step" "$max_rps" "$reps" "$clients" "$slo_p99_ms" "$slo_error_share" "$slo_offered_ratio" <<'PY'
import datetime, hashlib, json, pathlib, subprocess, sys
base, series_id, trace = pathlib.Path(sys.argv[1]), sys.argv[2], pathlib.Path(sys.argv[3])
config = {
    'seriesId': series_id,
    'startedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'trace': str(trace), 'traceSha256': hashlib.sha256(trace.read_bytes()).hexdigest(),
    'rpsGrid': {'start': int(sys.argv[4]), 'step': int(sys.argv[5]), 'max': int(sys.argv[6])},
    'repetitions': int(sys.argv[7]), 'clients': int(sys.argv[8]),
    'slo': {'p99Ms': float(sys.argv[9]), 'errorShare': float(sys.argv[10]), 'offeredRatio': float(sys.argv[11])},
    'gitCommit': subprocess.check_output(['git', 'rev-parse', '--short', 'HEAD'], text=True).strip(),
}
trace_data = json.loads(trace.read_text(encoding='utf-8'))
if 'sampling' in trace_data:
    config['sampling'] = trace_data['sampling']
(base / 'series-config.json').write_text(json.dumps(config, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(config, ensure_ascii=False))
PY

rps=$rps_start
stop_reason="maximum RPS reached"
measured_rps=()
while true; do
    measured_rps+=("$rps")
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
        stop_reason="all modes violated SLO at $rps RPS"
        break
    fi
    if ((max_rps > 0 && rps >= max_rps)); then
        break
    fi
    if ((rps == 50)); then rps=100; else rps=$((rps + rps_step)); fi
done

python - "$base" "$stop_reason" "${measured_rps[@]}" <<'PY'
import datetime, json, pathlib, sys
base = pathlib.Path(sys.argv[1])
payload = {
    'completedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'stopReason': sys.argv[2],
    'measuredRps': [int(value) for value in sys.argv[3:]],
}
(base / 'series-measured.json').write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(payload, ensure_ascii=False))
PY
