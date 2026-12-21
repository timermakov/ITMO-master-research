#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

if [[ -z "${VKCLOUD_VM_ID:-}" ]]; then
    echo "VKCLOUD_VM_ID is required" >&2
    exit 2
fi

terraform import vkcs_compute_instance.bench "$VKCLOUD_VM_ID"
