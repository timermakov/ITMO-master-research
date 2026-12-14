#!/usr/bin/env python3
import argparse
import csv
import hashlib
import json
import statistics
from pathlib import Path


def validate_run(data, trace_hash=None):
    errors = []
    if data.get("protocol") != "l1-mvp-1":
        errors.append("protocol")
    if not data.get("valid"):
        errors.append("invalid")
    if data.get("gitDirty"):
        errors.append("git_dirty")
    work = data.get("work") or {}
    if not work.get("ready") or work.get("completed") != data.get("workItems") or work.get("required") != data.get("workItems"):
        errors.append("work_set")
    if data.get("l1", {}).get("entries") != data.get("workItems"):
        errors.append("l1_entries")
    if trace_hash and data.get("traceSha256") != trace_hash:
        errors.append("trace_hash")
    primary = data.get("primary") or {}
    if primary.get("requests", 0) != primary.get("ok", 0) + primary.get("failed", 0):
        errors.append("request_counts")
    latencies = [primary.get("p50Ms", 0), primary.get("p95Ms", 0), primary.get("p99Ms", 0)]
    if latencies != sorted(latencies):
        errors.append("latency_order")
    if data.get("warmProbe", {}).get("failed") != 0:
        errors.append("warm_probe")
    return errors


def aggregate(rows):
    groups = {}
    for row in rows:
        groups.setdefault((row["rps"], row["mode"]), []).append(row)
    output = []
    fields = ["readyMs", "offeredRps", "p99Ms", "errorShare", "warmProbeP99Ms", "coldBuildP50Ms"]
    for (rps, mode), values in sorted(groups.items()):
        item = {"rps": rps, "mode": mode, "runs": len(values)}
        for field in fields:
            series = [value.get(field, 0) or 0 for value in values]
            item[field + "Median"] = statistics.median(series)
            item[field + "Min"] = min(series)
            item[field + "Max"] = max(series)
        item["sloFailedRuns"] = sum(value["sloFailed"] for value in values)
        output.append(item)
    return output


def load_rows(base, trace_hash=None):
    rows = []
    failures = {}
    for path in sorted(base.glob("rps*/*.json")):
        data = json.loads(path.read_text(encoding="utf-8"))
        errors = validate_run(data, trace_hash)
        if errors:
            failures[str(path)] = errors
        primary = data["primary"]
        rps = data["rps"]
        rows.append({
            "path": str(path.relative_to(base)), "rps": rps, "mode": data["mode"],
            "gitCommit": data["gitCommit"], "traceSha256": data["traceSha256"],
            "readyMs": data["readyMs"], "offeredRps": primary["offeredRps"],
            "p50Ms": primary["p50Ms"], "p95Ms": primary["p95Ms"], "p99Ms": primary["p99Ms"],
            "errorShare": primary["errorShare"], "warmProbeP99Ms": data["warmProbe"]["p99Ms"],
            "coldBuildP50Ms": primary.get("coldBuildP50Ms", 0),
            "sloFailed": (not data["valid"] or primary["errorShare"] >= .05 or primary["p99Ms"] >= 50 or primary["offeredRps"] < .95 * rps),
        })
    return rows, failures


def write_figures(rows, aggregates, out_dir):
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    out_dir.mkdir(parents=True, exist_ok=True)
    labels = {"control": "Контроль", "p": "Маршрут P", "c": "Маршрут C"}
    colors = {"control": "#4c78a8", "p": "#f58518", "c": "#54a24b"}
    rps_values = sorted({row["rps"] for row in rows})
    figures = []
    for name, field, ylabel, title, log_scale in [
        ("ready", "readyMsMedian", "Время готовности, мс", "Построение рабочего набора W", False),
        ("primary_p99", "p99MsMedian", "P99, мс (логарифмическая шкала)", "Задержка основного потока", True),
        ("warm_probe", "warmProbeP99MsMedian", "P99, мс", "Тёплые ответы после готовности", False),
    ]:
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            points = [item for item in aggregates if item["mode"] == mode]
            points.sort(key=lambda item: item["rps"])
            ax.plot([item["rps"] for item in points], [item[field] for item in points], marker="o", label=labels[mode], color=colors[mode])
            raw_field = {"readyMsMedian": "readyMs", "p99MsMedian": "p99Ms", "warmProbeP99MsMedian": "warmProbeP99Ms"}[field]
            for rps in rps_values:
                for value in [row[raw_field] for row in rows if row["rps"] == rps and row["mode"] == mode]:
                    ax.scatter([rps], [value], color=colors[mode], alpha=.25, s=12)
        ax.set_xlabel("Заданный RPS")
        ax.set_ylabel(ylabel)
        ax.set_title(title + " (медиана и отдельные повторы)")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
        fig.tight_layout()
        path = out_dir / f"{name}.png"
        fig.savefig(path, dpi=160)
        plt.close(fig)
        figures.append(path)
    manifest = [{"path": path.name, "sha256": hashlib.sha256(path.read_bytes()).hexdigest()} for path in figures]
    (out_dir / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("base", nargs="?", default="results/l1-mvp")
    parser.add_argument("--trace")
    parser.add_argument("--figures", action="store_true")
    args = parser.parse_args()
    base = Path(args.base)
    trace_hash = hashlib.sha256(Path(args.trace).read_bytes()).hexdigest() if args.trace else None
    rows, failures = load_rows(base, trace_hash)
    if not rows:
        raise SystemExit("no L1 MVP results found")
    aggregates = aggregate(rows)
    analysis = base / "analysis"
    analysis.mkdir(exist_ok=True)
    (analysis / "summary.json").write_text(json.dumps({"runs": rows, "aggregates": aggregates}, ensure_ascii=False, indent=2), encoding="utf-8")
    (analysis / "validation.json").write_text(json.dumps({"runs": len(rows), "failures": failures}, ensure_ascii=False, indent=2), encoding="utf-8")
    with (analysis / "runs.csv").open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=list(rows[0]))
        writer.writeheader()
        writer.writerows(rows)
    if args.figures:
        write_figures(rows, aggregates, base / "figures")
    print(json.dumps({"runs": len(rows), "validationFailures": len(failures), "points": len(aggregates)}, ensure_ascii=False))
    return bool(failures)


if __name__ == "__main__":
    raise SystemExit(main())
