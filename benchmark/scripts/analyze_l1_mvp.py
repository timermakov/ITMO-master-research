#!/usr/bin/env python3
import argparse
import csv
import hashlib
import json
import random
import statistics
from pathlib import Path


def validate_run(data, trace_hash=None):
    errors = []
    if data.get("protocol") != "l1-mvp-2":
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


def validate_raw(data, raw_bytes):
    errors = []
    if hashlib.sha256(raw_bytes).hexdigest() != data.get("requestsSha256"):
        errors.append("raw_hash")
    try:
        payload = json.loads(raw_bytes)
    except (ValueError, UnicodeDecodeError):
        return ["raw_json"], [], 0
    if payload.get("runId") != data.get("runId"):
        errors.append("raw_run_id")
    records = payload.get("records") or []
    primary_count = sum(record.get("phase") == "primary" and record.get("inMeasurement") for record in records)
    probe_count = sum(record.get("phase") == "warm_probe" for record in records)
    if primary_count != data.get("primary", {}).get("requests"):
        errors.append("raw_primary_count")
    if probe_count != data.get("warmProbe", {}).get("requests"):
        errors.append("raw_probe_count")
    if any(not record.get("startedAt") or not record.get("completedAt") or record.get("latencyNs", 0) < 0 for record in records):
        errors.append("raw_timestamps")
    latencies = [record["latencyNs"] / 1e6 for record in records if record.get("phase") == "primary" and record.get("inMeasurement") and record.get("latencyNs", 0) > 0 and record.get("code") == 200 and not record.get("error")]
    return errors, latencies, len(records)


def bootstrap_mean_ci(values, iterations=5000):
    if len(values) < 2:
        return [None, None]
    rng = random.Random(42)
    means = []
    for _ in range(iterations):
        means.append(statistics.mean(rng.choice(values) for _ in values))
    means.sort()
    return [means[int(.025 * (iterations - 1))], means[int(.975 * (iterations - 1))]]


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
        for field in ("p50Ms", "p95Ms", "p99Ms"):
            series = [value[field] for value in values]
            item[field + "Mean"] = statistics.mean(series)
            item[field + "CI95"] = bootstrap_mean_ci(series)
        item["sloFailedRuns"] = sum(value["sloFailed"] for value in values)
        output.append(item)
    return output


def load_rows(base, trace_hash=None, require_raw=False):
    rows = []
    failures = {}
    config_path = base / "series-config.json"
    config = json.loads(config_path.read_text(encoding="utf-8")) if config_path.exists() else {}
    slo = config.get("slo") or {"p99Ms": 50, "errorShare": .05, "offeredRatio": .95}
    for path in sorted(base.glob("rps*/*.json")):
        if path.name.endswith((".requests.json", ".states.json")):
            continue
        data = json.loads(path.read_text(encoding="utf-8"))
        errors = validate_run(data, trace_hash)
        latencies = []
        raw_count = 0
        requests_path = path.parent / data.get("requestsFile", "")
        if data.get("requestsFile") and requests_path.exists():
            raw_bytes = requests_path.read_bytes()
            raw_errors, latencies, raw_count = validate_raw(data, raw_bytes)
            errors.extend(raw_errors)
        elif require_raw:
            errors.append("raw_missing")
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
            "coldBuildP50Ms": primary.get("coldBuildP50Ms", 0), "rawRecords": raw_count,
            "requestsPath": str(requests_path.relative_to(base)) if data.get("requestsFile") else "",
            "sloFailed": (not data["valid"] or primary["errorShare"] >= slo["errorShare"] or primary["p99Ms"] >= slo["p99Ms"] or primary["offeredRps"] < slo["offeredRatio"] * rps),
            "_latenciesMs": latencies,
        })
    return rows, failures


def public_row(row):
    return {key: value for key, value in row.items() if not key.startswith("_")}


def write_figures(rows, aggregates, out_dir):
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    out_dir.mkdir(parents=True, exist_ok=True)
    labels = {"control": "Контроль", "p": "Маршрут P", "c": "Маршрут C"}
    colors = {"control": "#4c78a8", "p": "#f58518", "c": "#54a24b"}
    rps_values = sorted({row["rps"] for row in rows})
    figures = []

    def save(fig, path):
        fig.tight_layout()
        fig.savefig(path, dpi=160)
        plt.close(fig)
        figures.append(path)

    for name, field, ylabel, title, log_scale in [
        ("ready", "readyMsMedian", "Время готовности, мс", "Построение рабочего набора W", False),
        ("primary_p99", "p99MsMedian", "Response time P99, мс (лог. шкала)", "Сквозное время ответа основного потока", True),
        ("warm_probe", "warmProbeP99MsMedian", "Response time P99, мс", "Тёплые ответы после готовности", False),
        ("offered_rps", "offeredRpsMedian", "Фактический RPS", "Фактический темп запросов", False),
    ]:
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            ax.plot([item["rps"] for item in points], [item[field] for item in points], marker="o", label=labels[mode], color=colors[mode])
            raw_field = {"readyMsMedian": "readyMs", "p99MsMedian": "p99Ms", "warmProbeP99MsMedian": "warmProbeP99Ms", "offeredRpsMedian": "offeredRps"}[field]
            for rps in rps_values:
                for value in [row[raw_field] for row in rows if row["rps"] == rps and row["mode"] == mode]:
                    ax.scatter([rps], [value], color=colors[mode], alpha=.25, s=12)
        if name == "offered_rps":
            ax.plot(rps_values, rps_values, "--", color="#666666", label="Заданный RPS")
        ax.set_xlabel("Заданный RPS")
        ax.set_ylabel(ylabel)
        ax.set_title(title + " (медиана и повторы)")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
        save(fig, out_dir / f"{name}.png")

    fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
    for ax, field, label, log_scale in zip(axes, ("p50Ms", "p95Ms", "p99Ms"), ("P50", "P95", "P99"), (False, False, True)):
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            x = [item["rps"] for item in points]
            means = [item[field + "Mean"] for item in points]
            lows = [item[field + "CI95"][0] for item in points]
            highs = [item[field + "CI95"][1] for item in points]
            ax.plot(x, means, marker="o", label=labels[mode], color=colors[mode])
            ax.fill_between(x, lows, highs, color=colors[mode], alpha=.16)
        ax.set_ylabel(f"{label} response time, мс")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
    axes[-1].set_xlabel("Заданный RPS")
    fig.suptitle("Средние квантили по прогонам и bootstrap 95 % CI")
    save(fig, out_dir / "latency_quantiles_ci.png")

    tail_dir = out_dir / "tails"
    tail_dir.mkdir(exist_ok=True)
    for rps in rps_values:
        groups = {mode: [latency for row in rows if row["rps"] == rps and row["mode"] == mode for latency in row["_latenciesMs"]] for mode in ("control", "p", "c")}
        all_values = [value for values in groups.values() for value in values]
        if not all_values:
            continue
        low = max(min(all_values), .001)
        high = max(all_values)
        if high <= low:
            high = low * 10
        bins = [low * (high / low) ** (i / 59) for i in range(60)]
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            if groups[mode]:
                ax.hist(groups[mode], bins=bins, histtype="step", linewidth=1.6, label=labels[mode], color=colors[mode])
        ax.set_xscale("log")
        ax.set_xlabel("Сквозное время ответа, мс (лог. шкала)")
        ax.set_ylabel("Количество успешных запросов")
        ax.set_title(f"Распределение задержек при {rps} RPS, все повторы")
        ax.grid(alpha=.25)
        ax.legend()
        save(fig, tail_dir / f"rps{rps}.png")

    manifest = [{"path": str(path.relative_to(out_dir)), "sha256": hashlib.sha256(path.read_bytes()).hexdigest()} for path in figures]
    (out_dir / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")


def write_ci_csv(aggregates, path):
    with path.open("w", encoding="utf-8", newline="") as target:
        writer = csv.writer(target)
        writer.writerow(["rps", "mode", "quantile", "runs", "meanMs", "ci95LowMs", "ci95HighMs"])
        for item in aggregates:
            for field, quantile in (("p50Ms", "P50"), ("p95Ms", "P95"), ("p99Ms", "P99")):
                low, high = item[field + "CI95"]
                writer.writerow([item["rps"], item["mode"], quantile, item["runs"], item[field + "Mean"], low, high])


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("base", nargs="?", default="results/l1-mvp")
    parser.add_argument("--trace")
    parser.add_argument("--figures", action="store_true")
    parser.add_argument("--require-raw", action="store_true")
    args = parser.parse_args()
    base = Path(args.base)
    trace_hash = hashlib.sha256(Path(args.trace).read_bytes()).hexdigest() if args.trace else None
    rows, failures = load_rows(base, trace_hash, args.require_raw)
    if not rows:
        raise SystemExit("no L1 MVP results found")
    aggregates = aggregate(rows)
    analysis = base / "analysis"
    analysis.mkdir(exist_ok=True)
    public_rows = [public_row(row) for row in rows]
    (analysis / "summary.json").write_text(json.dumps({"runs": public_rows, "aggregates": aggregates}, ensure_ascii=False, indent=2), encoding="utf-8")
    (analysis / "validation.json").write_text(json.dumps({"runs": len(rows), "rawRecords": sum(row["rawRecords"] for row in rows), "failures": failures}, ensure_ascii=False, indent=2), encoding="utf-8")
    with (analysis / "runs.csv").open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=list(public_rows[0]))
        writer.writeheader()
        writer.writerows(public_rows)
    write_ci_csv(aggregates, analysis / "latency_quantiles_ci.csv")
    if args.figures:
        write_figures(rows, aggregates, base / "figures")
    print(json.dumps({"runs": len(rows), "rawRecords": sum(row["rawRecords"] for row in rows), "validationFailures": len(failures), "points": len(aggregates)}, ensure_ascii=False))
    return bool(failures)


if __name__ == "__main__":
    raise SystemExit(main())
