#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
REPS="${ADV_REPS:-10}"
ATTEMPT_REPS="${ATTEMPT_REPS:-30}"

run_study() {
  local name="$1"
  shift
  GROUP_REMOTE_RESULTS="group-warmup-advanced-$name" \
  GROUP_LOCAL_RESULTS="$ROOT/results/group-advanced/$name" \
    bash "$ROOT/benchmark/scripts/run_group_warmup_remote.sh" "$@"
}

for attempts in 1 2 4 8; do
  run_study "attempts-$attempts" --nodes 100 --algorithms singlecast,multicast \
    --reps "$ATTEMPT_REPS" --loss 20 --failures 0 --max-attempts "$attempts" \
    --base-port 15000 --run-timeout-ms 3000 --startup-timeout-ms 20000 --direct-concurrency 32
done

for nodes in 100 200 500; do
  run_study "scaling-$nodes" --nodes "$nodes" --reps "$REPS" --loss 0 --failures 0 \
    --base-port 6000 --run-timeout-ms 10000 --startup-timeout-ms 30000 --direct-concurrency 32
done

for interval in 10 25 50 100; do
  run_study "interval-$interval" --nodes 100 --algorithms gossip-push,gossip-push-pull \
    --reps "$REPS" --loss 0 --failures 0 --round-ms "$interval" \
    --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
done

for topology in ring grid random; do
  run_study "topology-$topology" --nodes 100 --algorithms broadcast \
    --reps "$REPS" --loss 0 --failures 0 --topology "$topology" \
    --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
  run_study "topology-$topology-failure" --nodes 100 --algorithms broadcast \
    --reps "$REPS" --loss 5 --failures 20 --failure-policy highest-degree --topology "$topology" \
    --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
done

for ttl in 5 10 20 50 100; do
  run_study "topology-ring-ttl-$ttl" --nodes 100 --algorithms broadcast \
    --reps "$REPS" --loss 0 --failures 0 --topology ring --ttl "$ttl" \
    --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
done

for model in independent burst; do
  run_study "loss-$model" --nodes 100 --reps "$REPS" --loss 20 --failures 0 \
    --loss-model "$model" --burst-length 5 \
    --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
done

for timing in 0 50; do
  for policy in random highest-degree; do
    run_study "failure-$timing-$policy" --nodes 100 --algorithms broadcast,gossip-push,gossip-push-pull \
      --reps "$REPS" --loss 5 --failures 20 --failure-at-percent "$timing" --failure-policy "$policy" \
      --base-port 15000 --run-timeout-ms 5000 --startup-timeout-ms 20000 --direct-concurrency 32
  done
done

for latency in 0 5 20; do
  run_study "latency-$latency" --nodes 100 --reps "$REPS" --loss 0 --failures 0 \
    --latency-ms "$latency" --latency-jitter-ms 2 \
    --base-port 15000 --run-timeout-ms 15000 --startup-timeout-ms 30000 --direct-concurrency 32
done
