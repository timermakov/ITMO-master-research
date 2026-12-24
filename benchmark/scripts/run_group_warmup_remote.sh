#!/usr/bin/env bash
set -euo pipefail

: "${VKCLOUD_SSH_TARGET:?Set VKCLOUD_SSH_TARGET=user@host}"

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
REMOTE_WORK="${GROUP_REMOTE_WORK:-group-warmup}"
REMOTE_RESULTS="${GROUP_REMOTE_RESULTS:-group-warmup-results}"
LOCAL_RESULTS="${GROUP_LOCAL_RESULTS:-$ROOT/results/group-cloud}"
SSH_ARGS=(-o BatchMode=yes -o ConnectTimeout=10)
if [[ -n "${VKCLOUD_SSH_KEY:-}" ]]; then
  SSH_ARGS+=(-i "$VKCLOUD_SSH_KEY")
fi

ssh "${SSH_ARGS[@]}" "$VKCLOUD_SSH_TARGET" "mkdir -p '$REMOTE_WORK' '$REMOTE_RESULTS'"
scp "${SSH_ARGS[@]}" \
  "$ROOT/bin/group-warmup-node-linux-amd64" "$VKCLOUD_SSH_TARGET:$REMOTE_WORK/group-warmup-node"
scp "${SSH_ARGS[@]}" \
  "$ROOT/bin/group-warmup-bench-linux-amd64" "$VKCLOUD_SSH_TARGET:$REMOTE_WORK/group-warmup-bench"
scp "${SSH_ARGS[@]}" \
  "$ROOT/benchmark/scripts/run_group_warmup_study.py" "$VKCLOUD_SSH_TARGET:$REMOTE_WORK/run_group_warmup_study.py"
ssh "${SSH_ARGS[@]}" "$VKCLOUD_SSH_TARGET" "chmod 700 '$REMOTE_WORK/group-warmup-node' '$REMOTE_WORK/group-warmup-bench'"

printf -v RUN_ARGS '%q ' "$@"
ssh "${SSH_ARGS[@]}" "$VKCLOUD_SSH_TARGET" \
  "python3 '$REMOTE_WORK/run_group_warmup_study.py' \
    --bench '$REMOTE_WORK/group-warmup-bench' \
    --node-binary '$REMOTE_WORK/group-warmup-node' \
    --out '$REMOTE_RESULTS' $RUN_ARGS"

mkdir -p "$LOCAL_RESULTS"
scp -r "${SSH_ARGS[@]}" "$VKCLOUD_SSH_TARGET:$REMOTE_RESULTS/." "$LOCAL_RESULTS/"
