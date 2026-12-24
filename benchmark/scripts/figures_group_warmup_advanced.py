#!/usr/bin/env python3
import argparse
import json
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt
import numpy as np

ALGORITHMS = ("singlecast", "multicast", "broadcast", "gossip-push", "gossip-push-pull")
LABELS = {
    "singlecast": "singlecast",
    "multicast": "multicast",
    "broadcast": "flooding",
    "gossip-push": "gossip push",
    "gossip-push-pull": "gossip push-pull",
}
COLORS = {
    "singlecast": "#4c78a8",
    "multicast": "#f58518",
    "broadcast": "#54a24b",
    "gossip-push": "#b279a2",
    "gossip-push-pull": "#e45756",
}
plt.rcParams.update({"font.size": 9, "figure.dpi": 170})


def error(metric):
    if metric["ci95"] is None:
        return [0, 0]
    return [metric["mean"] - metric["ci95"][0], metric["ci95"][1] - metric["mean"]]


def line(ax, x, y, label, color):
    means = [item["mean"] for item in y]
    lows = [item["ci95"][0] if item["ci95"] is not None else item["mean"] for item in y]
    highs = [item["ci95"][1] if item["ci95"] is not None else item["mean"] for item in y]
    ax.errorbar(x, means, yerr=[np.array(means) - np.array(lows), np.array(highs) - np.array(means)],
                marker="o", capsize=3, label=label, color=color)
    ax.grid(alpha=0.22)
    ax.set_axisbelow(True)
    ax.spines[["top", "right"]].set_visible(False)


def attempts(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    attempts = [1, 2, 4, 8]
    expected = [metrics["attempts"][str(k)]["model"]["coveragePercent"] for k in attempts]
    ax.plot(attempts, expected, linestyle="--", marker="o", color="black", label="Модель 1 − p^k")
    for algorithm in ("singlecast", "multicast"):
        values = [metrics["attempts"][str(k)]["algorithms"][algorithm]["coverageAlive"] for k in attempts]
        line(ax, attempts, values, LABELS[algorithm], COLORS[algorithm])
    ax.set_xticks(attempts)
    ax.set_xlabel("Максимум попыток")
    ax.set_ylabel("Готовые узлы, %")
    ax.set_title("Покрытие: вероятностная модель и измерения с 95 % CI")
    ax.legend()
    fig.tight_layout()
    fig.savefig(out / "advanced-01-attempts.png")
    plt.close(fig)


def scaling(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    for algorithm in ALGORITHMS:
        values = [metrics["scaling"][str(n)]["algorithms"][algorithm]["p99ReceiveNs"] for n in (100, 200, 500)]
        line(ax, [100, 200, 500], values, LABELS[algorithm], COLORS[algorithm])
    ax.set_xticks([100, 200, 500])
    ax.set_xlabel("Число процессов")
    ax.set_ylabel("P99 получения, мс")
    ax.set_title("Масштабирование распространения с 95 % CI")
    ax.legend(fontsize=8)
    fig.tight_layout()
    fig.savefig(out / "advanced-02-scaling.png")
    plt.close(fig)


def latency(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    for algorithm in ALGORITHMS:
        values = [metrics["latency"][str(n)]["algorithms"][algorithm]["p99ReceiveNs"] for n in (0, 5, 20)]
        line(ax, [0, 5, 20], values, LABELS[algorithm], COLORS[algorithm])
    ax.set_xticks([0, 5, 20])
    ax.set_xlabel("Базовая задержка, мс")
    ax.set_ylabel("P99 получения, мс")
    ax.set_title("Влияние сетевой задержки с 95 % CI")
    ax.legend(fontsize=8)
    fig.tight_layout()
    fig.savefig(out / "advanced-03-latency.png")
    plt.close(fig)


def loss(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    x = np.arange(len(ALGORITHMS))
    for index, model in enumerate(("independent", "burst")):
        means = []
        lower = []
        upper = []
        for algorithm in ALGORITHMS:
            current = metrics["loss"][model]["algorithms"][algorithm]["coverageAlive"]
            means.append(current["mean"])
            lower.append(current["mean"] - current["ci95"][0])
            upper.append(current["ci95"][1] - current["mean"])
        ax.bar(x + (index - 0.5) * 0.35, means, 0.35, yerr=[lower, upper], capsize=3,
               label=model, color=["#3f88c5", "#e45756"][index])
    ax.set_xticks(x, [LABELS[name] for name in ALGORITHMS], rotation=15, ha="right")
    ax.set_ylabel("Готовые узлы, %")
    ax.set_ylim(0, 110)
    ax.set_title("Независимые и burst-потери с 95 % CI")
    ax.legend()
    ax.grid(axis="y", alpha=0.22)
    fig.tight_layout()
    fig.savefig(out / "advanced-04-loss-models.png")
    plt.close(fig)


def topology(metrics, out):
    fig, axes = plt.subplots(1, 2, figsize=(9.5, 4.0))
    names = ("ring", "grid", "random")
    for ax, mode, title, field in (
        (axes[0], "baseline", "T100 получения", "t100ReceiveNs"),
        (axes[1], "failure", "Готовые живые узлы", "coverageAlive"),
    ):
        values = [metrics["topology"][name]["failure" if mode == "failure" else "baseline"]["summary"][field] for name in names]
        errors = [error(value) for value in values]
        ax.bar(names, [value["mean"] for value in values], yerr=np.array(errors).T, capsize=3, color="#3f88c5")
        ax.set_title(title)
        ax.grid(axis="y", alpha=0.22)
        if field == "coverageAlive":
            ax.set_ylim(0, 110)
            ax.set_yticks([0, 25, 50, 75, 100])
        else:
            ax.set_ylabel("мс")
    fig.tight_layout()
    fig.savefig(out / "advanced-05-topology.png")
    plt.close(fig)


def interval(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    for algorithm in ("gossip-push", "gossip-push-pull"):
        values = [metrics["interval"][str(k)]["algorithms"][algorithm]["p99ReceiveNs"] for k in (10, 25, 50, 100)]
        line(ax, [10, 25, 50, 100], values, LABELS[algorithm], COLORS[algorithm])
    ax.set_xticks([10, 25, 50, 100])
    ax.set_xlabel("Интервал между раундами, мс")
    ax.set_ylabel("P99 получения, мс")
    ax.set_title("Интервал gossip и 95 % CI")
    ax.legend()
    fig.tight_layout()
    fig.savefig(out / "advanced-06-interval.png")
    plt.close(fig)


def ring_ttl(metrics, out):
    fig, ax = plt.subplots(figsize=(7.4, 4.3))
    values = [5, 10, 20, 50, 100]
    expected = [min(100, 2 * value - 1) for value in values]
    ax.plot(values, expected, linestyle="--", marker="o", color="black", label="min(N, 2·TTL − 1)")
    measured = [metrics["topologyTTL"][str(value)]["coverageAlive"] for value in values]
    line(ax, values, measured, "Измерено с 95 % CI", "#3f88c5")
    ax.set_xticks(values)
    ax.set_xlabel("TTL")
    ax.set_ylabel("Узлы с информацией, %")
    ax.set_ylim(0, 105)
    ax.set_title("Flooding в ring: диаметр и TTL")
    ax.legend()
    fig.tight_layout()
    fig.savefig(out / "advanced-07-ring-ttl.png")
    plt.close(fig)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("root", type=Path)
    args = parser.parse_args()
    metrics = json.loads((args.root / "analysis" / "advanced-metrics.json").read_text(encoding="utf-8"))
    out = args.root / "analysis" / "advanced-figures"
    out.mkdir(parents=True, exist_ok=True)
    attempts(metrics, out)
    scaling(metrics, out)
    latency(metrics, out)
    loss(metrics, out)
    topology(metrics, out)
    interval(metrics, out)
    ring_ttl(metrics, out)
    print(f"saved advanced figures to {out}")


if __name__ == "__main__":
    main()
