#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
import statistics

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt

from analyze_v4 import load_runs, mark_shared_environment_issues

plt.rcParams.update({"font.size": 9, "figure.dpi": 160})
COLORS = {"d": "#4c78a8", "p": "#f58518", "c": "#54a24b"}
LABELS = {"d": "Direct", "p": "Прокси-маршрут", "c": "Клиентское зеркалирование"}


def medians(runs, field):
    return statistics.median(run[field] for run in runs)


def series(runs, route, ratio, field):
    points = {}
    for run in runs:
        if run["route"] == route and run["ratio"] == ratio and run["valid"] and not run["environmentIssue"]:
            points.setdefault(run["rps"], []).append(run[field])
    return sorted((rps, statistics.median(values)) for rps, values in points.items())


def plot_route_grid(runs, out_path, title, show_offered=False):
    ratios = sorted(set(run["ratio"] for run in runs))
    if not ratios:
        return
    fig, axes = plt.subplots(2, len(ratios), figsize=(4.1 * len(ratios), 6.2), squeeze=False)
    for col, ratio in enumerate(ratios):
        subset = [run for run in runs if run["ratio"] == ratio]
        for route in "dpc":
            p99 = series(subset, route, ratio, "p99Ns")
            lower = series(subset, route, ratio, "offeredRps" if show_offered else "errorShare")
            if p99:
                axes[0][col].plot([x for x, _ in p99], [y / 1e6 for _, y in p99], marker="o", label=LABELS[route], color=COLORS[route])
            if lower:
                scale = 1 if show_offered else 100
                axes[1][col].plot([x for x, _ in lower], [scale * y for _, y in lower], marker="o", label=LABELS[route], color=COLORS[route])
        axes[0][col].set_title(f"Доля {ratio:g}")
        axes[0][col].set_ylabel("P99 сквозной задержки, мс")
        axes[1][col].set_ylabel("Фактический RPS" if show_offered else "Ошибки, %")
        for row in range(2):
            axes[row][col].set_xlabel("Заданный RPS")
            axes[row][col].grid(alpha=0.25)
            axes[row][col].legend()
    fig.suptitle(title)
    fig.tight_layout()
    fig.savefig(out_path)
    plt.close(fig)


def warmup_groups(runs):
    groups = {}
    for run in runs:
        if not run["group"].startswith("warmup-") or not run["valid"] or run.get("clients") != 4:
            continue
        ramp = run["group"].removeprefix("warmup-")
        groups.setdefault(ramp, {}).setdefault(run["route"], []).append(run["tReadyMs"] / 1000)
    return groups


def plot_warmup(runs, out_path):
    groups = warmup_groups(runs)
    if not groups:
        return
    ramps = [
        ramp for ramp in ["steps", "fixed", "linear"]
        if ramp in groups and all(groups[ramp].get(route) for route in "pc")
    ]
    if not ramps:
        return
    fig, ax = plt.subplots(figsize=(7.2, 4.2))
    width = 0.35
    for index, route in enumerate("pc"):
        values = [statistics.median(groups[ramp][route]) for ramp in ramps]
        low = [values[i] - min(groups[ramp][route]) for i, ramp in enumerate(ramps)]
        high = [max(groups[ramp][route]) - values[i] for i, ramp in enumerate(ramps)]
        positions = [i + (index - 0.5) * width for i in range(len(ramps))]
        ax.bar(positions, values, width=width, yerr=[low, high], capsize=4, label=LABELS[route], color=COLORS[route])
    ax.set_xticks(range(len(ramps)), ramps)
    ax.set_ylabel("Время до Ready, с")
    ax.set_xlabel("Режим наращивания доли")
    ax.set_title("Время до Ready при 50 RPS (медиана и диапазон повторов)")
    ax.grid(axis="y", alpha=0.25)
    ax.legend()
    fig.tight_layout()
    fig.savefig(out_path)
    plt.close(fig)


def plot_timeline(path, out_path):
    with open(path, encoding="utf-8") as source:
        payload = json.load(source)
    result = payload["routes"][0]
    timeline = result.get("timeline") or []
    if not timeline:
        return
    sec = [row["sec"] for row in timeline]
    fig, axes = plt.subplots(3, 1, figsize=(8.2, 8.0), sharex=True)
    axes[0].plot(sec, [row["started"] for row in timeline], label="Начато", color="#4c78a8")
    axes[0].plot(sec, [row["completed"] for row in timeline], label="Завершено", color="#f58518")
    axes[0].set_ylabel("Запросов в секунду")
    axes[0].legend()
    axes[1].plot(sec, [row["p99Ns"] / 1e6 for row in timeline], color="#4c78a8")
    axes[1].set_ylabel("P99 по завершениям, мс")
    errors = [100 * row["failed"] / row["completed"] if row["completed"] else 0 for row in timeline]
    axes[2].plot(sec, errors, label="Ошибки, %", color="#e45756")
    ratio = result.get("ratioTimeline") or []
    if ratio:
        axes[2].step([row["sec"] for row in ratio], [100 * row["ratio"] for row in ratio], where="post", label="Доля зеркалирования, %", color="#54a24b")
    axes[2].set_ylabel("Ошибки и доля, %")
    axes[2].set_xlabel("Секунда прогона")
    axes[2].legend()
    for ax in axes:
        ax.grid(alpha=0.25)
    fig.suptitle(f"{result['scenario']}: ход прогона")
    fig.tight_layout()
    fig.savefig(out_path)
    plt.close(fig)


def plot_resource_timeline(path, out_path):
    with open(path, encoding="utf-8") as source:
        result = json.load(source)["routes"][0]
    resources = result.get("resourceStats") or []
    runtime = result.get("benchRuntime") or []
    if not resources and not runtime:
        return
    fig, axes = plt.subplots(3, 1, figsize=(8.2, 8.0), sharex=True)
    for name in sorted(set(row["name"] for row in resources)):
        rows = [row for row in resources if row["name"] == name]
        label = name.replace("deploy-", "").replace("-1", "")
        axes[0].plot([row["sec"] for row in rows], [row["cpuPercent"] for row in rows], label=label)
    cpu = result.get("benchCpu") or []
    if cpu:
        axes[0].plot([row["sec"] for row in cpu], [100 * row["cores"] for row in cpu], label="bench", linestyle="--", color="#e45756")
    axes[0].set_ylabel("CPU, %")
    axes[0].legend(ncol=2)
    if runtime:
        sec = [row["sec"] for row in runtime]
        axes[1].plot(sec, [row["goroutines"] for row in runtime], color="#4c78a8")
        pauses = [0]
        pauses.extend(max(0, runtime[i]["gcPauseTotalMs"] - runtime[i - 1]["gcPauseTotalMs"]) for i in range(1, len(runtime)))
        axes[2].plot(sec, pauses, color="#f58518")
    axes[1].set_ylabel("Goroutines")
    axes[2].set_ylabel("Пауза GC за интервал, мс")
    axes[2].set_xlabel("Секунда прогона")
    for ax in axes:
        ax.grid(alpha=0.25)
    fig.suptitle(f"{result['scenario']}: ресурсы во времени")
    fig.tight_layout()
    fig.savefig(out_path)
    plt.close(fig)


def sha256(path):
    digest = hashlib.sha256()
    with open(path, "rb") as source:
        for chunk in iter(lambda: source.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("base")
    parser.add_argument("--timeline")
    args = parser.parse_args()
    base = os.path.abspath(args.base)
    out_dir = os.path.join(base, "figures")
    os.makedirs(out_dir, exist_ok=True)
    runs = load_runs(base)
    mark_shared_environment_issues(runs)
    outputs = []
    for group, title, name in [
        ("steady", "Прогретый стенд: маршруты и фиксированная доля", "steady_overview.png"),
        ("capacity", "Capacity sweep: деградация по росту RPS", "capacity_overview.png"),
        ("pilot", "Пилот протокола v4", "pilot_overview.png"),
    ]:
        subset = [run for run in runs if run["group"] == group and run["clients"] == 4]
        if subset:
            path = os.path.join(out_dir, name)
            plot_route_grid(subset, path, title, show_offered=group == "capacity")
            outputs.append(path)
    warmup = [run for run in runs if run["group"].startswith("warmup-") and run["clients"] == 4]
    if warmup:
        path = os.path.join(out_dir, "warmup_ramp.png")
        plot_warmup(warmup, path)
        outputs.append(path)
    if args.timeline:
        path = os.path.join(out_dir, "degradation_timeline.png")
        plot_timeline(os.path.abspath(args.timeline), path)
        outputs.append(path)
        resource_path = os.path.join(out_dir, "resource_timeline.png")
        plot_resource_timeline(os.path.abspath(args.timeline), resource_path)
        if os.path.exists(resource_path):
            outputs.append(resource_path)
    manifest = {
        "figures": [{"path": os.path.basename(path), "sha256": sha256(path)} for path in outputs if os.path.exists(path)],
        "sources": [{"path": run["path"], "startedAt": run["startedAt"], "sha256": run["sha256"]} for run in runs],
    }
    with open(os.path.join(out_dir, "manifest.json"), "w", encoding="utf-8") as target:
        json.dump(manifest, target, ensure_ascii=False, indent=2)
    print(json.dumps({"figures": len(outputs), "output": out_dir}, ensure_ascii=False))


if __name__ == "__main__":
    main()
