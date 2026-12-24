#!/usr/bin/env python3
import argparse
from collections import defaultdict
from pathlib import Path
import math
import statistics

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt

from analyze_group_warmup import bootstrap_ci, load_results

LABELS = {
    "singlecast": "Singlecast",
    "multicast": "multicast",
    "broadcast": "Flooding",
    "gossip-push": "Gossip push",
    "gossip-push-pull": "Gossip push-pull",
}
COLORS = {
    "singlecast": "#4c78a8",
    "multicast": "#f58518",
    "broadcast": "#54a24b",
    "gossip-push": "#b279a2",
    "gossip-push-pull": "#e45756",
}
plt.rcParams.update({"font.size": 10, "figure.dpi": 160})


def config(result):
    return result["config"]


def select(results, nodes, loss=None, failures=None, fanout=None, algorithms=None):
    selected = []
    for result in results:
        cfg = config(result)
        if cfg["nodeCount"] != nodes:
            continue
        if loss is not None and cfg["lossPercent"] != loss:
            continue
        if failures is not None and cfg["failureCount"] != failures:
            continue
        if fanout is not None and cfg["fanout"] != fanout:
            continue
        if algorithms is not None and cfg["algorithm"] not in algorithms:
            continue
        selected.append(result)
    return selected


def line_plot(results, x_field, path, xlabel, ylabel, title, coverage=False):
    groups = defaultdict(list)
    for result in results:
        cfg = config(result)
        value = result["coverageAlive"] * 100 if coverage else result["t100ReadyNs"] / 1e6
        if not coverage and result["t100ReadyNs"] == 0:
            continue
        groups[(cfg["algorithm"], cfg[x_field])].append(value)
    if not groups:
        return
    fig, ax = plt.subplots(figsize=(7.2, 4.3))
    algorithms = sorted(set(key[0] for key in groups), key=list(LABELS).index)
    unique_x = sorted(set(key[1] for key in groups))
    differences = [right - left for left, right in zip(unique_x, unique_x[1:]) if right > left]
    step = min(differences) if differences else 1
    markers = ("o", "s", "^", "D", "v")
    all_values = [value for values in groups.values() for value in values]
    for algorithm_index, algorithm in enumerate(algorithms):
        xs = sorted(key[1] for key in groups if key[0] == algorithm)
        offset = (algorithm_index - (len(algorithms) - 1) / 2) * step * 0.06
        positions = [x + offset for x in xs]
        means = [statistics.mean(groups[(algorithm, x)]) for x in xs]
        ax.plot(positions, means, marker=markers[algorithm_index], label=LABELS[algorithm], color=COLORS[algorithm])
        for x, position in zip(xs, positions):
            values = groups[(algorithm, x)]
            interval = bootstrap_ci(values)
            if interval:
                low = interval[0]
                high = interval[1]
                ax.fill_between([position], [low], [high], color=COLORS[algorithm], alpha=0.20)
    ax.set_xlabel(xlabel)
    ax.set_ylabel(ylabel)
    ax.set_title(title)
    ax.grid(alpha=0.25)
    if coverage:
        lower = max(0, math.floor(min(all_values) / 10) * 10 - 5)
        ax.set_ylim(lower, 105)
    else:
        ax.set_ylim(bottom=0)
    ax.set_xticks(unique_x)
    ax.set_xlim(min(unique_x) - step * 0.25, max(unique_x) + step * 0.25)
    ax.legend()
    fig.tight_layout()
    fig.savefig(path)
    plt.close(fig)


def coverage_time(results, nodes, path):
    chosen = {}
    for result in select(results, nodes, loss=0, failures=0):
        algorithm = config(result)["algorithm"]
        if algorithm not in chosen:
            chosen[algorithm] = result
    if not chosen:
        return
    fig, axes = plt.subplots(1, 2, figsize=(10.5, 4.1), sharex=True)
    for algorithm, result in chosen.items():
        samples = result["samples"]
        x = [sample["elapsedNs"] / 1e6 for sample in samples]
        alive = [sample["alive"] for sample in samples]
        received = [100 * sample["receivedAlive"] / value if value else 0 for sample, value in zip(samples, alive)]
        ready = [100 * sample["readyAlive"] / value if value else 0 for sample, value in zip(samples, alive)]
        axes[0].plot(x, received, marker="o", label=LABELS[algorithm], color=COLORS[algorithm])
        axes[1].plot(x, ready, marker="o", label=LABELS[algorithm], color=COLORS[algorithm])
    axes[0].set_title("Получили задание")
    axes[1].set_title("Готовы")
    for ax in axes:
        ax.set_xlabel("Время наблюдения, мс")
        ax.set_ylabel("Узлы, %")
        ax.set_ylim(0, 105)
        ax.grid(alpha=0.25)
    axes[0].legend()
    fig.tight_layout()
    fig.savefig(path)
    plt.close(fig)


def message_plot(results, nodes, path):
    selected = select(results, nodes, loss=0, failures=0)
    if not selected:
        return
    algorithms = [name for name in LABELS if any(config(result)["algorithm"] == name for result in selected)]
    sent = []
    duplicates = []
    for algorithm in algorithms:
        subset = [result for result in selected if config(result)["algorithm"] == algorithm]
        sent.append(statistics.mean(result["totalSent"] for result in subset))
        duplicates.append(statistics.mean(result["totalDuplicates"] for result in subset))
    fig, axes = plt.subplots(1, 2, figsize=(10.5, 4.1))
    x = range(len(algorithms))
    axes[0].bar(x, sent, color=[COLORS[name] for name in algorithms])
    axes[1].bar(x, duplicates, color=[COLORS[name] for name in algorithms])
    for ax, title, ylabel in zip(axes, ("HTTP-отправки", "Повторные копии"), ("Сообщения", "Сообщения")):
        ax.set_xticks(list(x), [LABELS[name] for name in algorithms], rotation=18, ha="right")
        ax.set_title(title)
        ax.set_ylabel(ylabel)
        ax.grid(axis="y", alpha=0.25)
    fig.tight_layout()
    fig.savefig(path)
    plt.close(fig)


def control_plot(results, nodes, path):
    selected = select(results, nodes, loss=0, failures=0)
    if not selected:
        return
    algorithms = [name for name in LABELS if any(config(result)["algorithm"] == name for result in selected)]
    shares = []
    for algorithm in algorithms:
        subset = [result for result in selected if config(result)["algorithm"] == algorithm]
        shares.append(100 * statistics.mean(result["controlHits"] / result["aliveNodes"] for result in subset))
    fig, ax = plt.subplots(figsize=(7.2, 4.3))
    x = range(len(algorithms))
    ax.bar(x, shares, color=[COLORS[name] for name in algorithms])
    ax.set_ylim(0, 105)
    ax.set_title("Контрольные чтения из кэша")
    ax.set_ylabel("Попадания, %")
    ax.set_xticks(list(x), [LABELS[name] for name in algorithms], rotation=18, ha="right")
    ax.grid(axis="y", alpha=0.25)
    fig.tight_layout()
    fig.savefig(path)
    plt.close(fig)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    parser.add_argument("--nodes", type=int)
    parser.add_argument("--out", type=Path)
    args = parser.parse_args()
    results = load_results(args.root)
    if not results:
        raise SystemExit("no result.json files found")
    nodes = args.nodes or max(config(result)["nodeCount"] for result in results)
    out = args.out or args.root / "analysis" / "figures"
    out.mkdir(parents=True, exist_ok=True)

    coverage_time(results, nodes, out / "01-coverage-time.png")
    line_plot(select(results, nodes, failures=0), "lossPercent", out / "02-ready-by-loss.png",
              "Потери сообщений, %", "T100, мс", f"Время готовности {nodes} узлов")
    line_plot(select(results, nodes, failures=0), "lossPercent", out / "03-coverage-by-loss.png",
              "Потери сообщений, %", "Готовые живые узлы, %", "Покрытие при потерях", coverage=True)
    failure_loss = 5 if any(config(result)["lossPercent"] == 5 for result in results) else 0
    line_plot(select(results, nodes, loss=failure_loss), "failureCount", out / "04-ready-by-failures.png",
              "Остановленные процессы", "T100, мс", f"Время готовности при отказах и потерях {failure_loss} %")
    line_plot(select(results, nodes, loss=0, failures=0, algorithms=("gossip-push", "gossip-push-pull")),
              "fanout", out / "05-gossip-fanout.png", "Fanout", "T100, мс", "Параметры gossip")
    message_plot(results, nodes, out / "06-message-overhead.png")
    control_plot(results, nodes, out / "07-control-cache.png")
    if len(set(config(result)["nodeCount"] for result in results)) > 1:
        scaling = [result for result in results if config(result)["lossPercent"] == 0 and config(result)["failureCount"] == 0 and config(result)["fanout"] == 2]
        line_plot(scaling, "nodeCount", out / "08-ready-by-nodes.png",
                  "Число процессов", "T100, мс", "Масштабирование")
    print(f"figures saved to {out}")


if __name__ == "__main__":
    main()
