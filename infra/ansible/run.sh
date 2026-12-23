#!/usr/bin/env bash
set -euo pipefail

IMAGE="itmo-vkr-ansible:dev"
normalize_path() {
    if command -v cygpath >/dev/null 2>&1; then
        cygpath -m "$1"
    else
        printf '%s\n' "$1"
    fi
}
ROOT="$(normalize_path "$(cd "$(dirname "$0")" && pwd)")"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
    docker build --tag "$IMAGE" "$ROOT"
fi

SSH_MOUNT=()
TTY=()
if [[ -t 0 ]]; then
    TTY=(-it)
fi
if [[ -d "$HOME/.ssh" ]]; then
    SSH_ROOT="$(normalize_path "$(cd "$HOME/.ssh" && pwd)")"
    SSH_MOUNT=(-v "$SSH_ROOT:/root/.ssh:ro")
fi

MSYS_NO_PATHCONV=1 docker run --rm "${TTY[@]}" \
    -v "$ROOT:/work:ro" \
    "${SSH_MOUNT[@]}" \
    "$IMAGE" "$@"
