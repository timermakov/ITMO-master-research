#!/usr/bin/env python3
import json
import os
import sys


def slo_failed(result, target_rps):
    if not result.get("valid", False):
        return True
    return (
        result.get("errorShare", 0) >= 0.05
        or result.get("p99Ns", 0) >= 50_000_000
        or result.get("offeredRps", 0) < 0.95 * target_rps
    )


def main():
    if len(sys.argv) != 5:
        raise SystemExit("usage: capacity_stop.py DIR RPS CLIENTS REPS")
    base, rps_raw, clients_raw, reps_raw = sys.argv[1:]
    rps, clients, reps = int(rps_raw), int(clients_raw), int(reps_raw)
    specs = [("steady-d", "0"), ("steady-p", "0"), ("steady-c", "0"), ("steady-p", "1.0"), ("steady-c", "1.0")]
    summary = []
    for scenario, ratio in specs:
        results = []
        for rep in range(1, reps + 1):
            path = os.path.join(base, f"r{rep}-rps{rps}-c{clients}-{scenario}-ratio{ratio}", "routes.json")
            if not os.path.exists(path):
                results.append({"rep": rep, "missing": True})
                continue
            with open(path, encoding="utf-8") as source:
                result = json.load(source)["routes"][0]
            results.append({"rep": rep, "failed": slo_failed(result, rps)})
        complete = len(results) == reps and all("failed" in item for item in results)
        summary.append({"scenario": scenario, "ratio": ratio, "allFailed": complete and all(item["failed"] for item in results), "runs": results})
    print(json.dumps({"rps": rps, "clients": clients, "configurations": summary}, ensure_ascii=False))
    if summary and all(item["allFailed"] for item in summary):
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
