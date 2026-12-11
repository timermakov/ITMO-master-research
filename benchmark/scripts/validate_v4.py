#!/usr/bin/env python3
import glob
import json
import os
import re
import sys


def validate_payload(path):
    with open(path, encoding="utf-8") as source:
        payload = json.load(source)
    manifest = payload["manifest"]
    errors = []
    if manifest.get("protocolVersion") != "4":
        errors.append("protocol_version")
    for result in payload.get("routes") or []:
        scenario = result.get("scenario", "unknown")
        started = result.get("requestsStarted", 0)
        ok = result.get("requestsOk", 0)
        failed = result.get("requestsFailed", 0)
        if started != ok + failed:
            errors.append(f"{scenario}: started != ok + failed")
        if not result.get("valid", False):
            errors.append(f"{scenario}: invalid")
        latencies = [result.get("p50Ns", 0), result.get("p95Ns", 0), result.get("p99Ns", 0)]
        if latencies != sorted(latencies):
            errors.append(f"{scenario}: latency percentiles are not ordered")
        server = [result.get("serverP50Ns", 0), result.get("serverP95Ns", 0), result.get("serverP99Ns", 0)]
        if server != sorted(server):
            errors.append(f"{scenario}: server percentiles are not ordered")
        breakdown = result.get("errorBreakdown") or {}
        if sum(breakdown.values()) != failed:
            errors.append(f"{scenario}: error breakdown sum mismatch")
        if failed and "errorExamples" in result and not result["errorExamples"]:
            errors.append(f"{scenario}: missing error examples")
        examples = result.get("errorExamples") or {}
        if any("Only one usage of each socket address" in str(example) for example in examples.values()):
            errors.append(f"{scenario}: local TCP port exhaustion")

        phases = result.get("phases") or []
        if scenario.startswith("route-"):
            ready_sec = result.get("tReadyMs", 0) / 1000
            if ready_sec <= 0 or abs(result.get("measurementSec", 0) - ready_sec) > 0.002:
                errors.append(f"{scenario}: measurement window does not match T_ready")
            timeline_started = sum(
                row["started"] for row in result.get("timeline", [])
                if row["sec"] < ready_sec
            )
            late_starts = timeline_started - started
            allowed_late = max(2, manifest.get("rps", 2))
            if late_starts < 0 or late_starts > allowed_late:
                errors.append(f"{scenario}: timeline starts {timeline_started} != window starts {started} (late {late_starts}, allowed {allowed_late})")
            if result.get("tFirstNs", 0) <= 0:
                errors.append(f"{scenario}: missing T_first")
            if result.get("shadowCountAtProbe", 0) < manifest.get("readyAfter", 0):
                errors.append(f"{scenario}: shadow count below readyAfter")
            if result.get("shadowExpected", 0) <= 0 or result.get("shadowFidelity", 0) <= 0:
                errors.append(f"{scenario}: invalid shadow expectation or fidelity")
        if scenario.startswith("steady-"):
            if result.get("measurementSec") != 60:
                errors.append(f"{scenario}: measurement window is not 60 seconds")
            steady = next((phase for phase in phases if phase.get("name") == "steady"), None)
            if steady is None:
                errors.append(f"{scenario}: missing steady phase")
                continue
            begin, end = int(steady["startSec"]), int(steady["endSec"])
            timeline_started = sum(
                row["started"] for row in result.get("timeline", [])
                if begin <= row["sec"] < end
            )
            if timeline_started != started:
                errors.append(f"{scenario}: timeline starts {timeline_started} != window starts {started}")
            if steady.get("requestsStarted") != started:
                errors.append(f"{scenario}: phase starts mismatch")
            ratio = result.get("mirrorRatio", 0)
            if result.get("route") != "d" and ratio > 0:
                if not any(sample.get("enabled") and sample.get("ratio") == ratio for sample in result.get("ratioTimeline", [])):
                    errors.append(f"{scenario}: fixed ratio missing in ratioTimeline")
    return errors


def validate_capacity_paths(paths):
    required = {
        ("steady-d", "0"), ("steady-p", "0"), ("steady-c", "0"),
        ("steady-p", "1.0"), ("steady-c", "1.0"),
    }
    groups = {}
    for path in paths:
        match = re.search(r"r(\d+)-rps(\d+)-c(\d+)-(steady-[dpc])-ratio(0|1\.0)(?:/|\\)routes\.json$", path)
        if not match:
            continue
        key = (int(match.group(1)), int(match.group(2)), int(match.group(3)))
        groups.setdefault(key, set()).add((match.group(4), match.group(5)))
    errors = []
    for (rep, rps, clients), present in sorted(groups.items()):
        missing = sorted(required - present)
        if missing:
            errors.append(f"r{rep} rps{rps} c{clients}: missing {missing}")
        if ("steady-d", "0") not in present:
            errors.append(f"r{rep} rps{rps} c{clients}: missing direct control")
    return errors


def main():
    base = sys.argv[1] if len(sys.argv) > 1 else "results/v4"
    failures = {}
    for path in sorted(glob.glob(os.path.join(base, "**", "routes.json"), recursive=True)):
        errors = validate_payload(path)
        if errors:
            failures[path] = errors
    capacity_errors = validate_capacity_paths(glob.glob(os.path.join(base, "capacity", "**", "routes.json"), recursive=True))
    if capacity_errors and os.environ.get("CAPACITY_COMPLETE") == "1":
        failures["capacity"] = capacity_errors
    print(json.dumps({
        "files": len(glob.glob(os.path.join(base, "**", "routes.json"), recursive=True)),
        "capacityPending": capacity_errors,
        "failures": failures,
    }, ensure_ascii=False, indent=2))
    return bool(failures)


if __name__ == "__main__":
    sys.exit(main())
