#!/usr/bin/env python3
import argparse
import csv
import json
from pathlib import Path
import random
import statistics


def load_results(root):
    results = []
    for path in sorted(Path(root).rglob("result.json")):
        payload = json.loads(path.read_text(encoding="utf-8"))
        payload["_path"] = str(path)
        results.append(payload)
    return results


def flatten(result):
    cfg = result["config"]
    return {
        "sessionId": result["sessionId"],
        "algorithm": cfg["algorithm"],
        "nodes": cfg["nodeCount"],
        "lossPercent": cfg["lossPercent"],
        "failureCount": cfg["failureCount"],
        "fanout": cfg["fanout"],
        "workItems": cfg["workItems"],
        "randomSeed": cfg["randomSeed"],
        "aliveNodes": result["aliveNodes"],
        "receivedAlive": result["receivedAlive"],
        "readyAlive": result["readyAlive"],
        "readyAll": result["readyAll"],
        "coverageAlive": result["coverageAlive"],
        "coverageAll": result["coverageAll"],
        "t50ReadyNs": result["t50ReadyNs"],
        "t90ReadyNs": result["t90ReadyNs"],
        "t100ReadyNs": result["t100ReadyNs"],
        "timedOut": result["timedOut"],
        "controlHits": result["controlHits"],
        "totalSent": result["totalSent"],
        "totalDropped": result["totalDropped"],
        "totalSendFailures": result["totalSendFailures"],
        "totalDuplicates": result["totalDuplicates"],
        "path": result["_path"],
    }


def bootstrap_ci(samples, seed=42, iterations=2000):
    if len(samples) < 2:
        return None
    rng = random.Random(seed)
    n = len(samples)
    means = sorted(statistics.mean(rng.choice(samples) for _ in range(n)) for _ in range(iterations))
    return [means[int(iterations * 0.025)], means[min(iterations - 1, int(iterations * 0.975))]]


def group_runs(runs):
    groups = {}
    for run in runs:
        key = (run["algorithm"], run["nodes"], run["lossPercent"], run["failureCount"], run["fanout"])
        groups.setdefault(key, []).append(run)
    summaries = []
    for key, items in sorted(groups.items()):
        algorithm, nodes, loss, failures, fanout = key
        summary = {
            "algorithm": algorithm,
            "nodes": nodes,
            "lossPercent": loss,
            "failureCount": failures,
            "fanout": fanout,
            "reps": len(items),
            "coverageAliveMean": statistics.mean(item["coverageAlive"] for item in items),
            "controlHitShare": statistics.mean(item["controlHits"] / item["aliveNodes"] for item in items),
            "sentMean": statistics.mean(item["totalSent"] for item in items),
            "duplicatesMean": statistics.mean(item["totalDuplicates"] for item in items),
            "timeouts": sum(bool(item["timedOut"]) for item in items),
        }
        for field in ("t50ReadyNs", "t90ReadyNs", "t100ReadyNs"):
            samples = [item[field] for item in items if item[field] > 0]
            summary[field + "Mean"] = statistics.mean(samples) if samples else 0
            summary[field + "CI95"] = bootstrap_ci(samples) if samples else None
        summaries.append(summary)
    return summaries


def validate(result):
    failures = []
    cfg = result["config"]
    nodes = result["nodes"]
    if len(nodes) != cfg["nodeCount"]:
        failures.append("node result count differs from nodeCount")
    if result["aliveNodes"] != cfg["nodeCount"] - cfg["failureCount"]:
        failures.append("aliveNodes differs from configured failure count")
    if result["readyAlive"] != sum(node["ready"] for node in nodes):
        failures.append("readyAlive differs from node states")
    if result["controlHits"] != sum(node["controlChecked"] and node["controlCacheHit"] for node in nodes):
        failures.append("controlHits differs from node controls")
    for node in nodes:
        if not node["alive"] and node["ready"]:
            failures.append(f"{node['id']}: stopped node is ready")
        if node["ready"]:
            if node["completed"] != cfg["workItems"] or node["required"] != cfg["workItems"]:
                failures.append(f"{node['id']}: ready with incomplete work set")
            if node["indexCold"]:
                failures.append(f"{node['id']}: ready with cold index")
            if not node["controlChecked"] or not node["controlCacheHit"]:
                failures.append(f"{node['id']}: ready without control cache hit")
            if node.get("readyLatencyNs", 0) <= 0:
                failures.append(f"{node['id']}: missing ready latency")
        if node.get("received", False) and node.get("receiveLatencyNs", 0) <= 0:
            failures.append(f"{node['id']}: missing receive latency")
    complete = result["aliveNodes"] > 0 and result["readyAlive"] == result["aliveNodes"]
    if complete != (result["t100ReadyNs"] > 0):
        failures.append("T100 does not match complete coverage")
    if "t100ReceiveNs" in result:
        received_complete = result["aliveNodes"] > 0 and result["receivedAlive"] == result["aliveNodes"]
        if received_complete != (result["t100ReceiveNs"] > 0):
            failures.append("T100 receive does not match complete information coverage")
    return failures


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    results = load_results(args.root)
    if not results:
        raise SystemExit("no result.json files found")
    out = args.out or args.root / "analysis"
    out.mkdir(parents=True, exist_ok=True)
    runs = [flatten(result) for result in results]
    validation = []
    for result in results:
        for failure in validate(result):
            validation.append({"sessionId": result["sessionId"], "failure": failure})

    with (out / "runs.csv").open("w", newline="", encoding="utf-8") as target:
        writer = csv.DictWriter(target, fieldnames=list(runs[0]))
        writer.writeheader()
        writer.writerows(runs)
    summaries = group_runs(runs)
    (out / "summary.json").write_text(json.dumps(summaries, indent=2), encoding="utf-8")
    (out / "validation.json").write_text(json.dumps({"runs": len(results), "failures": validation}, indent=2), encoding="utf-8")
    print(f"analyzed {len(results)} runs; validation failures: {len(validation)}")
    if validation:
        raise SystemExit(1)


if __name__ == "__main__":
    main()
