#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
set -a
. ./.env.local
set +a
if [[ -n "${DWSS_STUDY_EVENTS_PER_CLIENT:-}" ]]; then
    export DWSS_EVENTS_PER_CLIENT=$DWSS_STUDY_EVENTS_PER_CLIENT
fi
cd benchmark

l1bench_bin=../bin/l1bench
if [[ "$(go env GOOS)" == "windows" ]]; then
    l1bench_bin=../bin/l1bench.exe
fi
go build -o "$l1bench_bin" ./cmd/l1bench
series_id=${DWSS_L1_SERIES_ID:-$(date -u +%Y%m%dT%H%M%SZ)}
base=${DWSS_L1_OUT:-../results/l1-mvp-runs/$series_id}
mkdir -p "$base"
reps=${DWSS_L1_REPS:-3}
clients=${DWSS_L1_CLIENTS:-4}
independent_clients=${DWSS_L1_INDEPENDENT_CLIENTS:-0}
probe=${DWSS_L1_PROBE:-20}
max_ready=${DWSS_L1_MAX_READY_SEC:-60}
hold=${DWSS_L1_HOLD_SEC:-10}
mirror_ratio=${DWSS_L1_MIRROR_RATIO:-1.0}
rps_start=${DWSS_L1_RPS_START:-50}
rps_step=${DWSS_L1_RPS_STEP:-100}
max_rps=${DWSS_L1_MAX_RPS:-0}
rps_grid=${DWSS_L1_RPS_GRID:-}
modes_csv=${DWSS_L1_MODES:-control,p,c}
active_ids=${DWSS_L1_ACTIVE_IDS:-active-1}
active_urls=${DWSS_BENCH_ACTIVE_URLS:-$DWSS_BENCH_ACTIVE_URL}
stop_on_slo=${DWSS_L1_STOP_ON_SLO:-1}
sample_seed=${DWSS_L1_SAMPLE_SEED:-42}
key_space=${DWSS_L1_KEY_SPACE:-1000}
sample_size=${DWSS_L1_SAMPLE_SIZE:-100}
slo_p99_ms=${DWSS_L1_SLO_P99_MS:-100}
slo_error_share=${DWSS_L1_SLO_ERROR_SHARE:-0.05}
slo_offered_ratio=${DWSS_L1_SLO_OFFERED_RATIO:-0.90}
slo_min_failures=${DWSS_L1_SLO_MIN_FAILURES:-$((reps < 2 ? reps : 2))}
IFS=',' read -r -a base_modes <<< "$modes_csv"
export GOMAXPROCS=${DWSS_BENCH_GOMAXPROCS:-4}
independent_args=()
if [[ "$independent_clients" == "1" ]]; then
    independent_args+=("-independent-clients")
fi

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
import datetime, hashlib, json, os, pathlib, subprocess, sys
base, series_id, trace = pathlib.Path(sys.argv[1]), sys.argv[2], pathlib.Path(sys.argv[3])
config = {
    'seriesId': series_id,
    'startedAt': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'trace': str(trace), 'traceSha256': hashlib.sha256(trace.read_bytes()).hexdigest(),
    'rpsGrid': {'start': int(sys.argv[4]), 'step': int(sys.argv[5]), 'max': int(sys.argv[6])},
    'fixedRpsGrid': [int(value) for value in os.environ.get('DWSS_L1_RPS_GRID', '').split(',') if value],
    'repetitions': int(sys.argv[7]), 'clients': int(sys.argv[8]),
    'independentClients': os.environ.get('DWSS_L1_INDEPENDENT_CLIENTS', '0') == '1',
    'workerGOMAXPROCS': os.environ.get('DWSS_L1_WORKER_GOMAXPROCS'),
    'modes': os.environ.get('DWSS_L1_MODES', 'control,p,c').split(','),
    'holdSec': float(os.environ.get('DWSS_L1_HOLD_SEC', '10')),
    'mirrorRatio': float(os.environ.get('DWSS_L1_MIRROR_RATIO', '1.0')),
    'activeInstanceIds': os.environ.get('DWSS_L1_ACTIVE_IDS', 'active-1').split(','),
    'eventsPerClient': int(os.environ.get('DWSS_EVENTS_PER_CLIENT', '20000')),
    'reportStatistic': 'p50',
    'stopOnSlo': os.environ.get('DWSS_L1_STOP_ON_SLO', '1') == '1',
    'sloMinFailures': int(os.environ.get('DWSS_L1_SLO_MIN_FAILURES', str(min(2, int(sys.argv[7]))))),
    'slo': {'p99Ms': float(sys.argv[9]), 'errorShare': float(sys.argv[10]), 'offeredRatio': float(sys.argv[11])},
    'gitCommit': subprocess.check_output(['git', 'rev-parse', '--short', 'HEAD'], text=True).strip(),
}
trace_data = json.loads(trace.read_text(encoding='utf-8'))
if 'sampling' in trace_data:
    config['sampling'] = trace_data['sampling']
(base / 'series-config.json').write_text(json.dumps(config, ensure_ascii=False, indent=2), encoding='utf-8')
print(json.dumps(config, ensure_ascii=False))
PY

run_rps() {
    local rps=$1
    local rep mode i
    measured_rps+=("$rps")
    for ((rep=1; rep<=reps; rep++)); do
        modes=("${base_modes[@]}")
        if ((rep % 2 == 0)); then
            modes=()
            for ((i=${#base_modes[@]}-1; i>=0; i--)); do modes+=("${base_modes[$i]}"); done
        fi
        for mode in "${modes[@]}"; do
            out="$base/rps$rps/r$rep-$mode.json"
            if [[ -f "$out" ]]; then
                echo "[l1] skip existing $out"
                continue
            fi
            echo "[l1] rps=$rps rep=$rep mode=$mode"
            "$l1bench_bin" \
                -mode "$mode" -rps "$rps" -clients "$clients" -trace "$trace" -out "$out" \
                -active "$active_urls" -active-ids "$active_ids" -warmup "$DWSS_BENCH_WARMUP_URL" \
                -proxy "$DWSS_BENCH_PROXY_URL" -coord "$DWSS_BENCH_COORD_URL" \
                -zk "127.0.0.1:${DWSS_ZK_CLIENT_PORT:-2181}" -service "$DWSS_SERVICE_NAME" \
                -probe "$probe" -probe-slo-ms "$slo_p99_ms" -mirror-ratio "$mirror_ratio" -max-ready "${max_ready}s" \
                -drain-timeout 10s -hold "${hold}s" -timeout 10s "${independent_args[@]}"
            sleep 2
        done
    done
}

stop_reason="maximum RPS reached"
measured_rps=()
if [[ -n "$rps_grid" ]]; then
    IFS=',' read -r -a fixed_rps <<< "$rps_grid"
    for rps in "${fixed_rps[@]}"; do run_rps "$rps"; done
    stop_reason="fixed RPS grid completed"
else
    rps=$rps_start
    while true; do
        run_rps "$rps"
        if ((stop_on_slo == 1)); then
            if ! python - "$base" "$rps" "$reps" "$slo_p99_ms" "$slo_error_share" "$slo_offered_ratio" "$modes_csv" "$slo_min_failures" <<'PY'
import json, pathlib, sys
base, rps, reps = pathlib.Path(sys.argv[1]), int(sys.argv[2]), int(sys.argv[3])
slo_p99_ms, slo_error_share, slo_offered_ratio = float(sys.argv[4]), float(sys.argv[5]), float(sys.argv[6])
modes = sys.argv[7].split(',')
min_failures = int(sys.argv[8])
failed = {}
for mode in modes:
    values = []
    for rep in range(1, reps + 1):
        path = base / f'rps{rps}' / f'r{rep}-{mode}.json'
        data = json.loads(path.read_text(encoding='utf-8'))
        measured = data.get('steady') if data.get('holdSec', 0) > 0 and data.get('steady', {}).get('requests', 0) else data['primary']
        bad = (
            not data['valid'] or not data.get('trafficReady', False)
            or measured['errorShare'] >= slo_error_share
            or measured['p99Ms'] >= slo_p99_ms
            or measured['offeredRps'] < slo_offered_ratio * rps
        )
        values.append(bad)
    failed[mode] = values
    print(f'RPS={rps} mode={mode} SLO failures={values}')
if all(sum(values) >= min_failures for values in failed.values()):
    sys.exit(1)
PY
            then
                echo "[l1] all modes violated SLO in at least $slo_min_failures runs at $rps RPS; stop"
                stop_reason="all modes violated SLO at $rps RPS"
                break
            fi
        fi
        if ((max_rps > 0 && rps >= max_rps)); then
            break
        fi
        if ((rps == 50)); then rps=100; else rps=$((rps + rps_step)); fi
    done
fi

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
