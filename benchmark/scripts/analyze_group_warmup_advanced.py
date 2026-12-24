#!/usr/bin/env python3
import argparse
import json
import math
from pathlib import Path
import statistics

from analyze_group_warmup import bootstrap_ci, load_results, validate

ALGORITHMS = ("singlecast", "multicast", "broadcast", "gossip-push", "gossip-push-pull")


def mean_ci(values, scale=1):
    if not values:
        return {"mean": 0, "ci95": None, "n": 0}
    interval = bootstrap_ci(values)
    return {
        "mean": statistics.mean(values) / scale,
        "ci95": None if interval is None else [value / scale for value in interval],
        "n": len(values),
    }


def summarize(results):
    output = {"reps": len(results)}
    for field in ("p50ReceiveNs", "p95ReceiveNs", "p99ReceiveNs", "t100ReceiveNs", "t100ReadyNs"):
        output[field] = mean_ci([result[field] for result in results if result[field] > 0], 1e6)
    for field in ("totalSent", "totalDropped", "totalDuplicates"):
        output[field] = mean_ci([result[field] for result in results])
    output["coverageAlive"] = mean_ci([100 * result["coverageAlive"] for result in results])
    output["completeShare"] = mean_ci([100 * (result["t100ReadyNs"] > 0) for result in results])
    return output


def group(results, field):
    groups = {}
    for result in results:
        groups.setdefault(result["config"][field], []).append(result)
    return {key: summarize(items) for key, items in sorted(groups.items())}


def series(results, prefix):
    return [result for result in results if Path(result["_path"]).parent.parent.name.startswith(prefix)]


def group_nested(results, field):
    groups = {}
    for result in results:
        groups.setdefault(result["config"][field], []).append(result)
    return {key: {"algorithms": group(items, "algorithm")} for key, items in sorted(groups.items())}


def attempts_analysis(results):
    output = {}
    for attempts in (1, 2, 4, 8):
        subset = [result for result in results if result["config"]["maxAttempts"] == attempts]
        probability = 0.2
        success = 1 - probability ** attempts
        output[str(attempts)] = {
            "algorithms": group(subset, "algorithm"),
            "model": {
                "coveragePercent": success * 100,
                "stdCoveragePercent": 100 * math.sqrt(success * (1 - success) / 100),
            },
        }
    return output


def topology_analysis(results):
    output = {}
    for result in results:
        topology = result["config"]["topology"]
        failure = "failure" if result["config"]["failureCount"] else "baseline"
        output.setdefault(topology, {}).setdefault(failure, {"results": []})["results"].append(result)
    for topology, modes in output.items():
        for failure, payload in modes.items():
            payload["summary"] = summarize(payload.pop("results"))
        sample = next(result for result in results if result["config"]["topology"] == topology)
        output[topology]["stats"] = sample["topology"]
        output[topology]["stats"]["ttl"] = sample["config"]["ttl"]
    return output


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    args = parser.parse_args()
    results = load_results(args.root)
    if not results:
        raise SystemExit("no result.json files found")
    failures = [(result["sessionId"], failure) for result in results for failure in validate(result)]
    if failures:
        raise SystemExit(f"validation failed: {failures[:3]}")

    output = {
        "totalRuns": len(load_results(args.root.parent)),
        "advancedRuns": len(results),
        "attempts": attempts_analysis(series(results, "attempts-")),
        "scaling": group_nested(series(results, "scaling-"), "nodeCount"),
        "interval": group_nested(series(results, "interval-"), "roundIntervalMs"),
        "topology": topology_analysis([result for result in series(results, "topology-") if not Path(result["_path"]).parent.parent.name.startswith("topology-ring-ttl")]),
        "topologyTTL": group(series(results, "topology-ring-ttl-"), "ttl"),
        "loss": group_nested(series(results, "loss-"), "lossModel"),
        "failure": {},
        "latency": group_nested(series(results, "latency-"), "latencyMs"),
    }
    for timing in (0, 50):
        for policy in ("random", "highest-degree"):
            subset = [result for result in series(results, "failure-") if result["config"]["failureAtPercent"] == timing and result["config"]["failurePolicy"] == policy and result["config"]["failureCount"] == 20]
            output["failure"][f"{timing}-{policy}"] = {"algorithms": group(subset, "algorithm")}

    out = args.root / "analysis" / "advanced-metrics.json"
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(output, indent=2), encoding="utf-8")
    print(f"saved {out}; runs: {len(results)}")


if __name__ == "__main__":
    main()
