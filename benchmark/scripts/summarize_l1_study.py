#!/usr/bin/env python3
import argparse
import csv
import hashlib
import json
import math
import random
import re
import statistics
from collections import defaultdict
from pathlib import Path

MODES = ("control", "p", "c")
MODE_LABELS = {"control": "Контроль", "p": "Прокси-маршрут", "c": "Клиентское зеркалирование"}
COLORS = {"control": "#4c78a8", "p": "#f58518", "c": "#54a24b"}
FIELDS = (
    "readyMs", "observedReadyMs", "observationDelayMs", "p50Ms", "p95Ms", "p99Ms",
    "steadyP50Ms", "steadyP95Ms", "steadyP99Ms", "primaryCacheHitShare", "targetCacheHitShare",
    "steadyCacheHitShare", "coldBuildP50Ms", "trafficReadyMs", "drainMs", "offeredRps",
    "steadyOfferedRps", "errorShare", "steadyErrorShare", "targetHits", "targetMisses", "targetBuilds",
)


def bootstrap_ci(values, iterations=5000):
    if len(values) < 2:
        return [None, None]
    rng = random.Random(42)
    means = sorted(statistics.mean(rng.choice(values) for _ in values) for _ in range(iterations))
    return [means[int(.025 * (iterations - 1))], means[int(.975 * (iterations - 1))]]


def write_csv(path, rows, fields=None):
    if not rows:
        return
    fields = fields or list(rows[0])
    with path.open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=fields, extrasaction="ignore")
        writer.writeheader()
        writer.writerows(rows)


def load_study(root):
    runs = []
    points = []
    failures = {}
    configs = []
    for config_path in sorted(root.rglob("series-config.json")):
        base = config_path.parent
        relative = base.relative_to(root)
        parts = relative.parts
        if len(parts) < 2:
            continue
        config = json.loads(config_path.read_text(encoding="utf-8"))
        analysis_path = base / "analysis/summary.json"
        validation_path = base / "analysis/validation.json"
        if not analysis_path.exists() or not validation_path.exists():
            failures[str(relative)] = ["analysis_missing"]
            continue
        validation = json.loads(validation_path.read_text(encoding="utf-8"))
        if validation.get("failures"):
            failures[str(relative)] = validation["failures"]
        analysis = json.loads(analysis_path.read_text(encoding="utf-8"))
        sampling = config.get("sampling") or {}
        metadata = {
            "stage": parts[0], "group": "/".join(parts[1:-1]), "series": str(relative),
            "seed": sampling.get("seed"), "N": sampling.get("keySpace"), "M": sampling.get("sampleSize"),
            "K": config.get("eventsPerClient"), "holdSec": config.get("holdSec"),
            "mirrorRatio": config.get("mirrorRatio", 1.0),
            "activeCount": len(config.get("activeInstanceIds", ["active-1"])),
        }
        configs.append(dict(metadata, gitCommit=config.get("gitCommit"), path=str(relative)))
        for run in analysis["runs"]:
            runs.append(dict(metadata, **run))
    grouped = defaultdict(list)
    for run in runs:
        key = tuple(run[name] for name in ("stage", "group", "N", "M", "K", "mirrorRatio", "activeCount", "rps", "mode"))
        grouped[key].append(run)
    for key, values in sorted(grouped.items()):
        point = dict(zip(("stage", "group", "N", "M", "K", "mirrorRatio", "activeCount", "rps", "mode"), key))
        point["runs"] = len(values)
        point["seeds"] = sorted({value["seed"] for value in values})
        for field in FIELDS:
            series = [value.get(field, 0) or 0 for value in values]
            point[field + "Mean"] = statistics.mean(series)
            point[field + "Median"] = statistics.median(series)
            point[field + "Min"] = min(series)
            point[field + "Max"] = max(series)
            if field in ("readyMs", "steadyP99Ms", "coldBuildP50Ms", "primaryCacheHitShare", "targetCacheHitShare"):
                point[field + "CI95"] = bootstrap_ci(series)
        point["deliveryLowerBoundMs"] = 1000 * point["M"] / point["rps"]
        point["readyExcessMs"] = point["readyMsMean"] - point["deliveryLowerBoundMs"]
        point["readyToLowerBoundRatio"] = point["readyMsMean"] / point["deliveryLowerBoundMs"]
        point["sloFailedRuns"] = sum(bool(value["sloFailed"]) for value in values)
        points.append(point)
    return runs, points, failures, configs


def save_figure(fig, path, figures):
    fig.tight_layout()
    fig.savefig(path, dpi=160)
    figures.append(path)


def write_figures(root, points, out):
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    out.mkdir(parents=True, exist_ok=True)
    figures = []

    def finish(fig, name):
        save_figure(fig, out / name, figures)
        plt.close(fig)

    screening = [p for p in points if p["stage"] == "screening"]
    if screening:
        fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
        for ax, field, ylabel in zip(axes, ("coldBuildP50Ms", "readyMs", "steadyP99Ms"), ("Cold build P50, мс", "T_warmed, мс", "Steady P99, мс")):
            for mode in sorted({p["mode"] for p in screening}):
                values = sorted((p for p in screening if p["mode"] == mode), key=lambda p: p["K"])
                x = [p["K"] for p in values]
                y = [p[field + "Mean"] for p in values]
                ci_field = field + "CI95"
                lows = [p[ci_field][0] if ci_field in p and p[ci_field][0] is not None else p[field + "Mean"] for p in values]
                highs = [p[ci_field][1] if ci_field in p and p[ci_field][1] is not None else p[field + "Mean"] for p in values]
                ax.errorbar(x, y, yerr=[[max(0, v - l) for v, l in zip(y, lows)], [max(0, h - v) for v, h in zip(y, highs)]], marker="o", capsize=4, color=COLORS[mode], label=MODE_LABELS[mode])
            ax.set_ylabel(ylabel)
            ax.grid(alpha=.25)
            ax.legend()
        axes[-1].set_xlabel("K, событий на отчёт")
        axes[0].set_title("Screening K, N=10000, M=1000, 1000 RPS")
        finish(fig, "screening-k.png")

    for stage, stem, title in [
        ("b-ratio", "ratio", "Масштабирование при M/N=10 %"),
        ("e-m-rps", "m-rps", "Взаимодействие M и RPS при N=10000"),
    ]:
        selected = [p for p in points if p["stage"] == stage]
        if not selected:
            continue
        for field, ylabel, suffix, log_scale in [
            ("readyMs", "T_warmed, мс", "ready", True),
            ("steadyP99Ms", "Steady P99, мс", "steady-p99", True),
            ("targetCacheHitShare", "Target cache hit share", "hit-share", False),
        ]:
            fig, axes = plt.subplots(1, 3, figsize=(15, 4.6), sharey=True)
            for ax, mode in zip(axes, MODES):
                for m in sorted({p["M"] for p in selected}):
                    values = sorted((p for p in selected if p["mode"] == mode and p["M"] == m), key=lambda p: p["rps"])
                    if values:
                        ax.plot([p["rps"] for p in values], [p[field + "Mean"] for p in values], marker="o", label=f"M={m}")
                ax.set_title(MODE_LABELS[mode])
                ax.set_xlabel("RPS")
                ax.grid(alpha=.25)
                if log_scale:
                    ax.set_yscale("log")
                else:
                    ax.set_ylim(-.03, 1.03)
            axes[0].set_ylabel(ylabel)
            axes[-1].legend()
            fig.suptitle(title)
            finish(fig, f"{stem}-{suffix}.png")

    ratio_points = [p for p in points if p["stage"] == "ratio"]
    if ratio_points:
        fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
        for ax, field, ylabel in zip(axes, ("readyMs", "steadyP99Ms", "targetCacheHitShare"), ("T_warmed, мс", "Steady P99, мс", "Target cache hit share")):
            for mode in ("p", "c"):
                values = sorted((p for p in ratio_points if p["mode"] == mode), key=lambda p: p["mirrorRatio"])
                ax.plot([p["mirrorRatio"] for p in values], [p[field + "Mean"] for p in values], marker="o", color=COLORS[mode], label=MODE_LABELS[mode])
            ax.set_ylabel(ylabel)
            ax.grid(alpha=.25)
            ax.legend()
        axes[-1].set_xlabel("Доля зеркалирования")
        axes[0].set_title("Влияние доли зеркалирования при 1000 RPS")
        finish(fig, "mirror-ratio.png")

    multi_points = [p for p in points if p["stage"] == "multi-active"]
    if multi_points:
        fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
        for ax, field, ylabel in zip(axes, ("readyMs", "steadyP99Ms", "targetCacheHitShare"), ("T_warmed, мс", "Steady P99, мс", "Target cache hit share")):
            for mode in ("p", "c"):
                for rps, style in ((1000, "-"), (2000, "--")):
                    values = sorted((p for p in multi_points if p["mode"] == mode and p["rps"] == rps), key=lambda p: p["activeCount"])
                    ax.plot([p["activeCount"] for p in values], [p[field + "Mean"] for p in values], marker="o", linestyle=style, color=COLORS[mode], label=f"{MODE_LABELS[mode]}, {rps} RPS")
            ax.set_ylabel(ylabel)
            ax.grid(alpha=.25)
            ax.legend()
        axes[-1].set_xlabel("Число active, общий RPS распределён между ними")
        axes[0].set_title("Распределение основного потока между active")
        finish(fig, "multi-active.png")

    independence = [p for p in points if p["stage"] == "c-n-independence"]
    if independence:
        fig, axes = plt.subplots(1, 2, figsize=(12, 4.5))
        for ax, field, ylabel in zip(axes, ("readyMs", "steadyP99Ms"), ("T_warmed, мс", "Steady P99, мс")):
            for mode in MODES:
                values = sorted((p for p in independence if p["mode"] == mode), key=lambda p: p["N"])
                ax.plot([p["N"] for p in values], [p[field + "Mean"] for p in values], marker="o", color=COLORS[mode], label=MODE_LABELS[mode])
            ax.set_xscale("log")
            ax.set_xlabel("N при фиксированном M=100")
            ax.set_ylabel(ylabel)
            ax.grid(alpha=.25)
            ax.legend()
        fig.suptitle("Проверка независимости от N")
        finish(fig, "n-independence.png")

    open_rps = [p for p in points if p["stage"] == "a-rps"]
    if open_rps:
        for field, ylabel, suffix in [("readyMs", "T_warmed, мс", "ready"), ("steadyP99Ms", "Steady P99, мс", "steady-p99")]:
            fig, axes = plt.subplots(1, 3, figsize=(15, 4.6), sharey=True)
            for ax, mode in zip(axes, MODES):
                for m in sorted({p["M"] for p in open_rps}):
                    values = sorted((p for p in open_rps if p["mode"] == mode and p["M"] == m), key=lambda p: p["rps"])
                    ax.plot([p["rps"] for p in values], [p[field + "Mean"] for p in values], marker="o", label=f"M={m}")
                ax.set_title(MODE_LABELS[mode])
                ax.set_xlabel("RPS")
                ax.set_yscale("log")
                ax.grid(alpha=.25)
            axes[0].set_ylabel(ylabel)
            axes[-1].legend()
            fig.suptitle("Открытая RPS-сетка при M/N=10 %")
            finish(fig, f"open-rps-{suffix}.png")

    manifest = [{"path": str(path.relative_to(out)), "sha256": hashlib.sha256(path.read_bytes()).hexdigest()} for path in figures]
    (out / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")


def memory_mib(value):
    amount = value.split("/", 1)[0].strip()
    match = re.fullmatch(r"([0-9.]+)\s*([A-Za-z]+)", amount)
    if not match:
        raise ValueError(f"unsupported memory value: {value}")
    number, unit = match.groups()
    factor = {"B": 1 / 1024 / 1024, "KiB": 1 / 1024, "MiB": 1, "GiB": 1024}
    return float(number) * factor[unit]


def load_resources(root):
    grouped = defaultdict(list)
    for path in root.rglob("docker-stats.jsonl"):
        series = str(path.parent.relative_to(root))
        with path.open(encoding="utf-8") as source:
            for line in source:
                try:
                    record = json.loads(line)
                    sample = record["sample"]
                    cpu = float(sample["CPUPerc"].rstrip("%"))
                    memory = memory_mib(sample["MemUsage"])
                    grouped[(series, sample["Name"])].append((cpu, memory))
                except (ValueError, KeyError, TypeError):
                    continue
    rows = []
    for (series, container), values in sorted(grouped.items()):
        cpus = sorted(value[0] for value in values)
        rows.append({
            "series": series, "container": container, "samples": len(values),
            "cpuMeanPct": statistics.mean(cpus), "cpuMaxPct": max(cpus),
            "cpuP95Pct": cpus[max(0, math.ceil(.95 * len(cpus)) - 1)],
            "memoryMaxMiB": max(value[1] for value in values),
        })
    return rows


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("roots", nargs="+")
    parser.add_argument("--out", required=True)
    args = parser.parse_args()
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)
    all_runs, all_points, failures, configs = [], [], {}, []
    all_resources = []
    for root_arg in args.roots:
        root = Path(root_arg)
        runs, points, current_failures, current_configs = load_study(root)
        all_runs.extend(runs)
        all_points.extend(points)
        all_resources.extend(load_resources(root))
        failures.update({str(root / key): value for key, value in current_failures.items()})
        configs.extend(current_configs)
    (out / "validation.json").write_text(json.dumps({"series": len(configs), "runs": len(all_runs), "failures": failures}, ensure_ascii=False, indent=2), encoding="utf-8")
    write_csv(out / "study-runs.csv", all_runs)
    write_csv(out / "study-points.csv", all_points)
    write_csv(out / "study-resources.csv", all_resources)
    for stage, name in [
        ("screening", "screening-k.csv"), ("b-ratio", "ratio-grid.csv"),
        ("c-n-independence", "n-independence.csv"), ("e-m-rps", "m-rps-grid.csv"), ("a-rps", "open-rps.csv"),
        ("ratio", "mirror-ratio.csv"), ("multi-active", "multi-active.csv"),
    ]:
        write_csv(out / name, [p for p in all_points if p["stage"] == stage])
    (out / "study-configs.json").write_text(json.dumps(configs, ensure_ascii=False, indent=2), encoding="utf-8")
    write_figures(out, all_points, out / "figures")
    print(json.dumps({"series": len(configs), "runs": len(all_runs), "points": len(all_points), "failures": len(failures)}, ensure_ascii=False))
    return bool(failures)


if __name__ == "__main__":
    raise SystemExit(main())
