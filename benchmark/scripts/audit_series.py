#!/usr/bin/env python3
import collections
import glob
import hashlib
import json
import os
import sys


def audit(base):
    images = collections.Counter()
    commits = collections.Counter()
    statuses = collections.Counter()
    production_statuses = collections.Counter()
    files = 0
    for path in glob.glob(os.path.join(base, "**", "routes.json"), recursive=True):
        with open(path, encoding="utf-8") as source:
            manifest = json.load(source)["manifest"]
        files += 1
        image_set = sorted(manifest.get("dockerImages") or [])
        images[hashlib.sha256("\n".join(image_set).encode()).hexdigest()] += 1
        commits[manifest.get("gitCommit", "unknown")] += 1
        status = manifest.get("gitStatus", "")
        if status:
            statuses[status] += 1
            for line in status.splitlines():
                path_part = line[3:] if len(line) > 3 else line
                if path_part.endswith(".go") and not path_part.endswith("_test.go"):
                    production_statuses[status] += 1
                    break
    return {
        "files": files,
        "normalizedImageSets": len(images),
        "imageSetCounts": dict(images),
        "commits": dict(commits),
        "dirtyStatusCounts": dict(statuses),
        "productionDirtyStatusCounts": dict(production_statuses),
        "note": "GitDirty does not invalidate a run by itself. Image identity and the nature of each dirty file must be reviewed.",
    }


def main():
    base = sys.argv[1]
    output = sys.argv[2] if len(sys.argv) > 2 else None
    result = audit(base)
    if output:
        os.makedirs(os.path.dirname(output), exist_ok=True)
        with open(output, "w", encoding="utf-8") as target:
            json.dump(result, target, ensure_ascii=False, indent=2)
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return result["normalizedImageSets"] != 1


if __name__ == "__main__":
    sys.exit(main())
