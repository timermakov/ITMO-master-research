#!/usr/bin/env python3
import argparse
import csv
import datetime
import glob
import hashlib
import json
import os
import random
import re
import statistics


def median(values):
    return statistics.median(values) if values else None


def load_runs(base):
    runs = []
    for path in sorted(glob.glob(os.path.join(base, "**", "routes.json"), recursive=True)):
        with open(path, "rb") as source:
            digest = hashlib.sha256(source.read()).hexdigest()
        with open(path, encoding="utf-8") as source:
            payload = json.load(source)
        manifest = payload["manifest"]
        for result in payload.get("routes") or []:
            cpu_samples = result.get("benchCpu") or []
            runtime_samples = result.get("benchRuntime") or []
            relative = os.path.relpath(os.path.dirname(path), base)
            match = re.search(r"r(\d+)-rps(\d+)-c(\d+)-", relative)
            rep = int(match.group(1)) if match else None
            runs.append({
                "path": relative,
                "sha256": digest,
                "group": relative.split(os.sep)[0],
                "rep": rep,
                "startedAt": manifest["startedAt"],
                "gitCommit": manifest.get("gitCommit"),
                "gitDirty": manifest.get("gitDirty"),
                "gomaxprocs": manifest.get("gomaxprocs"),
                "scenario": result["scenario"],
                "route": result["route"],
                "rps": manifest["rps"],
                "clients": manifest["clients"],
                "ratio": result.get("mirrorRatio", 0),
                "valid": result.get("valid", False),
                "validationIssues": result.get("validationIssues") or [],
                "warnings": result.get("warnings") or [],
                "requestsStarted": result.get("requestsStarted", 0),
                "offeredRps": result.get("offeredRps", 0),
                "errorShare": result.get("errorShare", 0),
                "p50Ns": result.get("p50Ns", 0),
                "p95Ns": result.get("p95Ns", 0),
                "p99Ns": result.get("p99Ns", 0),
                "serverP50Ns": result.get("serverP50Ns", 0),
                "serverP99Ns": result.get("serverP99Ns", 0),
                "tReadyMs": result.get("tReadyMs", 0),
                "tFirstNs": result.get("tFirstNs", 0),
                "shadowFidelity": result.get("shadowFidelity", 0),
                "drainCompleted": result.get("drainCompleted", 0),
                "errorBreakdown": result.get("errorBreakdown") or {},
                "errorExamples": result.get("errorExamples") or {},
                "shadowSent": result.get("shadowSent", 0),
                "shadowErrors": result.get("shadowErrors", 0),
                "shadowDropped": result.get("shadowDropped", 0),
                "benchCoresMedian": statistics.median(sample["cores"] for sample in cpu_samples) if cpu_samples else None,
                "goroutinesMax": max((sample["goroutines"] for sample in runtime_samples), default=0),
                "gcPauseDeltaMs": runtime_samples[-1]["gcPauseTotalMs"] - runtime_samples[0]["gcPauseTotalMs"] if len(runtime_samples) > 1 else 0,
                "environmentIssue": False,
            })
    runs.sort(key=lambda run: run["startedAt"])
    return runs


def mark_shared_environment_issues(runs):
    groups = {}
    for run in runs:
        if run["ratio"] == 0 and run["rep"] is not None:
            key = (run["group"], run["rep"], run["rps"], run["clients"])
            groups.setdefault(key, {})[run["route"]] = run
    excluded = []
    for key, routes in groups.items():
        if not all(route in routes for route in "dpc"):
            continue
        group = [routes[route] for route in "dpc"]
        shared_seconds = all(run["p99Ns"] >= 1_000_000_000 for run in group)
        direct_server_slow = routes["d"]["serverP99Ns"] >= 50_000_000
        if shared_seconds and direct_server_slow:
            for run in group:
                run["environmentIssue"] = True
                excluded.append(run["path"])
    return sorted(set(excluded))


def aggregate(runs):
    groups = {}
    for run in runs:
        key = (run["group"], run["scenario"], run["rps"], run["clients"], run["ratio"])
        groups.setdefault(key, []).append(run)
    out = []
    for key, values in sorted(groups.items()):
        clean = [run for run in values if run["valid"] and not run["environmentIssue"]]
        item = {
            "group": key[0], "scenario": key[1], "rps": key[2], "clients": key[3], "ratio": key[4],
            "runs": len(values), "validRuns": len(clean),
            "excludedRuns": len(values) - len(clean),
        }
        for field in ["offeredRps", "errorShare", "p50Ns", "p95Ns", "p99Ns", "serverP50Ns", "serverP99Ns", "tReadyMs", "tFirstNs", "shadowFidelity", "shadowSent", "shadowErrors", "shadowDropped", "benchCoresMedian", "goroutinesMax", "gcPauseDeltaMs"]:
            series = [run.get(field) for run in clean if run.get(field) is not None]
            item[field + "Median"] = median(series)
            item[field + "Min"] = min(series) if series else None
            item[field + "Max"] = max(series) if series else None
        out.append(item)
    return out


def bootstrap_median_ci(values, iterations=5000):
    if len(values) < 2:
        return [None, None]
    rng = random.Random(42)
    medians = []
    for _ in range(iterations):
        medians.append(statistics.median(rng.choice(values) for _ in values))
    medians.sort()
    return [medians[int(0.025 * (iterations - 1))], medians[int(0.975 * (iterations - 1))]]


def paired_deltas(runs):
    groups = {}
    for run in runs:
        if run["route"] in "pc" and run["rep"] is not None:
            key = (run["group"], run["rep"], run["rps"], run["clients"], run["ratio"])
            groups.setdefault(key, {})[run["route"]] = run
    deltas = []
    for key, pair in sorted(groups.items()):
        if not all(route in pair for route in "pc"):
            continue
        p, c = pair["p"], pair["c"]
        if not all(run["valid"] and not run["environmentIssue"] for run in (p, c)):
            continue
        deltas.append({
            "group": key[0], "rep": key[1], "rps": key[2], "clients": key[3], "ratio": key[4],
            "p50DeltaNs": c["p50Ns"] - p["p50Ns"],
            "p99DeltaNs": c["p99Ns"] - p["p99Ns"],
            "errorShareDelta": c["errorShare"] - p["errorShare"],
        })
    summaries = []
    grouped = {}
    for delta in deltas:
        key = (delta["group"], delta["rps"], delta["clients"], delta["ratio"])
        grouped.setdefault(key, []).append(delta)
    for key, values in sorted(grouped.items()):
        p50 = [item["p50DeltaNs"] for item in values]
        p99 = [item["p99DeltaNs"] for item in values]
        summaries.append({
            "group": key[0], "rps": key[1], "clients": key[2], "ratio": key[3], "pairs": len(values),
            "p50DeltaNsMedian": median(p50), "p50DeltaNsCI95": bootstrap_median_ci(p50),
            "p99DeltaNsMedian": median(p99), "p99DeltaNsCI95": bootstrap_median_ci(p99),
            "errorShareDeltaMedian": median([item["errorShareDelta"] for item in values]),
        })
    return {"deltas": deltas, "summaries": summaries}


def write_csv(path, runs):
    fields = [
        "path", "sha256", "group", "rep", "startedAt", "gitCommit", "gitDirty", "gomaxprocs",
        "scenario", "route", "rps", "clients", "ratio", "valid", "environmentIssue",
        "requestsStarted", "offeredRps", "errorShare", "p50Ns", "p95Ns", "p99Ns",
        "serverP50Ns", "serverP99Ns", "tReadyMs", "tFirstNs", "shadowFidelity", "drainCompleted",
        "shadowSent", "shadowErrors", "shadowDropped", "benchCoresMedian", "goroutinesMax", "gcPauseDeltaMs",
    ]
    with open(path, "w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=fields, extrasaction="ignore")
        writer.writeheader()
        writer.writerows(runs)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("base")
    args = parser.parse_args()
    base = os.path.abspath(args.base)
    runs = load_runs(base)
    if not runs:
        raise SystemExit("no routes.json files found")
    excluded = mark_shared_environment_issues(runs)
    output = {
        "generatedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "runs": runs,
        "aggregates": aggregate(runs),
        "paired": paired_deltas(runs),
        "sharedEnvironmentExclusions": excluded,
    }
    out_dir = os.path.join(base, "analysis")
    os.makedirs(out_dir, exist_ok=True)
    with open(os.path.join(out_dir, "summary.json"), "w", encoding="utf-8") as target:
        json.dump(output, target, ensure_ascii=False, indent=2)
    write_csv(os.path.join(out_dir, "runs.csv"), runs)
    print(json.dumps({
        "runs": len(runs), "validRuns": sum(run["valid"] and not run["environmentIssue"] for run in runs),
        "sharedEnvironmentExclusions": len(excluded), "output": out_dir,
    }, ensure_ascii=False))


if __name__ == "__main__":
    main()
