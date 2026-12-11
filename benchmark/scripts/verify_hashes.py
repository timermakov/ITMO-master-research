#!/usr/bin/env python3
import hashlib
import json
import os
import sys


def verify(base):
    analysis_path = os.path.join(base, "analysis", "summary.json")
    with open(analysis_path, encoding="utf-8") as source:
        summary = json.load(source)
    missing = []
    mismatches = []
    for run in summary["runs"]:
        path = os.path.join(base, run["path"], "routes.json")
        if not os.path.exists(path):
            missing.append(run["path"])
            continue
        with open(path, "rb") as source:
            digest = hashlib.sha256(source.read()).hexdigest()
        if digest != run["sha256"]:
            mismatches.append({"path": run["path"], "expected": run["sha256"], "actual": digest})
    return {"files": len(summary["runs"]), "missing": missing, "mismatches": mismatches}


def main():
    base = sys.argv[1] if len(sys.argv) > 1 else "results/v4"
    result = verify(base)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return bool(result["missing"] or result["mismatches"])


if __name__ == "__main__":
    sys.exit(main())
