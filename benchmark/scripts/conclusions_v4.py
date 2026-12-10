#!/usr/bin/env python3
import argparse
import datetime
import json
import os
import statistics


def high_variance(runs, threshold=0.4):
    groups = {}
    for run in runs:
        if run["group"] != "steady":
            continue
        key = (run["scenario"], run["rps"], run["clients"], run["ratio"])
        groups.setdefault(key, []).append(run["p99Ns"])
    out = []
    for key, values in sorted(groups.items()):
        if len(values) < 2 or statistics.mean(values) == 0:
            continue
        cv = statistics.stdev(values) / statistics.mean(values)
        if cv > threshold:
            out.append({
                "scenario": key[0], "rps": key[1], "clients": key[2], "ratio": key[3],
                "p99NsValues": values, "cv": cv, "suggestedReps": 5,
            })
    return out


def is_slo_failure(item, target_rps):
    return (
        item.get("errorShareMedian") is not None
        and item.get("p99NsMedian") is not None
        and item.get("offeredRpsMedian") is not None
        and (
            item["errorShareMedian"] >= 0.05
            or item["p99NsMedian"] >= 50_000_000
            or item["offeredRpsMedian"] < 0.95 * target_rps
        )
    )


def find_knees(aggregates):
    groups = {}
    for item in aggregates:
        if item["group"] != "capacity" or item["validRuns"] < 2:
            continue
        key = (item["scenario"], item["clients"], item["ratio"])
        groups.setdefault(key, []).append(item)
    knees = []
    for key, points in sorted(groups.items()):
        points.sort(key=lambda item: item["rps"])
        knee = next((item["rps"] for item in points if is_slo_failure(item, item["rps"])), None)
        knees.append({
            "scenario": key[0], "clients": key[1], "ratio": key[2],
            "firstSloFailureRps": knee,
            "lastMeasuredRps": max(item["rps"] for item in points),
            "measuredPoints": len(points),
        })
    return knees


def build_evidence(summary):
    runs = summary["runs"]
    aggregates = summary["aggregates"]
    return {
        "generatedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "coverage": {
            "runs": len(runs),
            "validRuns": sum(run["valid"] and not run["environmentIssue"] for run in runs),
            "groups": sorted(set(run["group"] for run in runs)),
            "commits": sorted(set(run["gitCommit"] for run in runs)),
            "dirtyRuns": sum(bool(run["gitDirty"]) for run in runs),
            "sharedEnvironmentExclusions": len(summary.get("sharedEnvironmentExclusions") or []),
        },
        "knees": find_knees(aggregates),
        "highVariance": high_variance(runs),
        "shadowIssues": [
            {
                "group": item["group"], "scenario": item["scenario"], "rps": item["rps"],
                "clients": item["clients"], "ratio": item["ratio"],
                "shadowErrorsMedian": item.get("shadowErrorsMedian"),
                "shadowDroppedMedian": item.get("shadowDroppedMedian"),
                "shadowFidelityMedian": item.get("shadowFidelityMedian"),
            }
            for item in aggregates
            if (item.get("shadowErrorsMedian") or 0) > 0 or (item.get("shadowDroppedMedian") or 0) > 0
        ],
        "pairedComparisons": summary["paired"]["summaries"],
        "notes": [
            "Колено вычислено по медиане прогонов при не менее чем двух валидных повторах.",
            "Парные разности рассчитаны как C минус P внутри одного повтора.",
            "Одиночные пилотные и диагностические точки не используются как подтверждённые оценки.",
        ],
    }


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("analysis_dir")
    args = parser.parse_args()
    with open(os.path.join(args.analysis_dir, "summary.json"), encoding="utf-8") as source:
        summary = json.load(source)
    evidence = build_evidence(summary)
    path = os.path.join(args.analysis_dir, "evidence.json")
    with open(path, "w", encoding="utf-8") as target:
        json.dump(evidence, target, ensure_ascii=False, indent=2)
    print(json.dumps({"output": path, "knees": len(evidence["knees"]), "shadowIssuePoints": len(evidence["shadowIssues"])}, ensure_ascii=False))


if __name__ == "__main__":
    main()
