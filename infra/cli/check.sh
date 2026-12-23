#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
OPENSTACK="$ROOT/.venv/Scripts/openstack.exe"
if [[ ! -x "$OPENSTACK" ]]; then
    OPENSTACK="$ROOT/.venv/bin/openstack"
fi
if [[ ! -x "$OPENSTACK" ]]; then
    echo "OpenStack CLI is not installed in infra/.venv" >&2
    exit 2
fi

OPENRC="${VKCLOUD_OPENRC:-$HOME/.config/vkcloud/openrc.sh}"
if [[ ! -f "$OPENRC" ]]; then
    echo "OpenRC file not found: $OPENRC" >&2
    echo "Download openrc v3 in VK Cloud and store it outside the repository." >&2
    exit 2
fi

source "$OPENRC"
"$OPENSTACK" project list
"$OPENSTACK" flavor list
