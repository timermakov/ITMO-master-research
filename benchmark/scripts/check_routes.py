#!/usr/bin/env python3
import argparse
import json
import sys


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("path")
    parser.add_argument("--slo", action="store_true")
    parser.add_argument("--require-offered", action="store_true")
    args = parser.parse_args()

    with open(args.path, encoding="utf-8") as source:
        payload = json.load(source)
    manifest = payload["manifest"]
    routes = payload.get("routes") or []
    if not routes:
        print("no route results", file=sys.stderr)
        return 1

    status = 0
    for result in routes:
        issues = list(result.get("validationIssues") or [])
        warnings = list(result.get("warnings") or [])
        if manifest.get("protocolVersion") != "4":
            issues.append("protocol_version")
        if not result.get("valid", False):
            issues.append("invalid")
        offered = result.get("offeredRps", 0)
        if args.require_offered and offered < 0.95 * manifest["rps"]:
            issues.append("offered_rps_below_95_percent")
        slo_failed = result.get("errorShare", 0) >= 0.05 or result.get("p99Ns", 0) >= 50_000_000
        if args.slo and slo_failed:
            issues.append("slo")
        if issues:
            status = 1
        summary = {
            "scenario": result.get("scenario"),
            "valid": result.get("valid"),
            "started": result.get("requestsStarted"),
            "offeredRps": round(offered, 2),
            "errorShare": round(result.get("errorShare", 0), 6),
            "p99Ms": round(result.get("p99Ns", 0) / 1e6, 3),
            "serverP99Ms": round(result.get("serverP99Ns", 0) / 1e6, 3),
            "shadowFidelity": round(result.get("shadowFidelity", 0), 3),
            "shadowSent": result.get("shadowSent", 0),
            "shadowErrors": result.get("shadowErrors", 0),
            "shadowDropped": result.get("shadowDropped", 0),
            "errors": result.get("errorBreakdown") or {},
            "errorExamples": result.get("errorExamples") or {},
            "issues": issues,
            "warnings": warnings,
        }
        print(json.dumps(summary, ensure_ascii=False))
    return status


if __name__ == "__main__":
    sys.exit(main())
