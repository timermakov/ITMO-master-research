#!/usr/bin/env python3
import json
import subprocess
from datetime import datetime, timezone


def parse_netstat(output):
    counts = {}
    for line in output.splitlines():
        fields = line.split()
        if len(fields) < 5 or fields[0].upper() != "TCP" or fields[3] != "TIME_WAIT":
            continue
        remote = fields[2]
        if ":" not in remote:
            continue
        port = remote.rsplit(":", 1)[-1]
        if not port.isdigit():
            continue
        counts[port] = counts.get(port, 0) + 1
    return {
        "timeWait": sum(counts.values()),
        "timeWaitByRemotePort": dict(sorted(counts.items(), key=lambda item: int(item[0]))),
    }


def main():
    result = subprocess.run(
        ["netstat", "-ano", "-p", "tcp"],
        check=True,
        capture_output=True,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    payload = parse_netstat(result.stdout)
    payload["observedAt"] = datetime.now(timezone.utc).isoformat()
    print(json.dumps(payload, ensure_ascii=False))


if __name__ == "__main__":
    main()
