#!/usr/bin/env python3
import argparse
import csv
from datetime import datetime
import json
from pathlib import Path

import matplotlib
matplotlib.use("Agg")
import matplotlib.pyplot as plt

LABELS = {"control": "Контроль", "p": "Прокси-маршрут", "c": "Клиентское зеркалирование"}
COLORS = {"control": "#4c78a8", "p": "#f58518", "c": "#54a24b"}


def timestamp(value):
    return datetime.fromisoformat(value.replace("Z", "+00:00"))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", required=True)
    parser.add_argument("--rps", type=int, required=True)
    parser.add_argument("--out", required=True)
    args = parser.parse_args()
    base = Path(args.base)
    out = Path(args.out)
    out.mkdir(parents=True, exist_ok=True)

    fig, axes = plt.subplots(4, 1, figsize=(9, 13), sharex=False)
    table_rows = []
    for index, mode in enumerate(("control", "p", "c")):
        summary_path = base / f"rps{args.rps}" / f"r1-{mode}.json"
        summary = json.loads(summary_path.read_text(encoding="utf-8"))
        raw_path = summary_path.parent / summary["requestsFile"]
        payload = json.loads(raw_path.read_text(encoding="utf-8"))
        records = [record for record in payload["records"] if record.get("phase") == "steady" and record.get("inMeasurement") and record.get("latencyNs", 0) > 0]
        start = min(timestamp(record["startedAt"]) for record in records)
        elapsed = [(timestamp(record["startedAt"]) - start).total_seconds() for record in records]
        latency = [record["latencyNs"] / 1e6 for record in records]
        axes[index].scatter(elapsed, latency, s=4, alpha=.22, color=COLORS[mode])
        axes[index].set_yscale("log")
        axes[index].set_ylabel("Response time, мс")
        axes[index].set_title(LABELS[mode])
        axes[index].grid(alpha=.25)
        bins = {}
        full_seconds = int(max(elapsed))
        for second in elapsed:
            if int(second) < full_seconds:
                bins[int(second)] = bins.get(int(second), 0) + 1
        axes[3].plot(sorted(bins), [bins[key] for key in sorted(bins)], marker="o", markersize=3, color=COLORS[mode], label=LABELS[mode])
        steady = summary["steady"]
        table_rows.append({
            "route": LABELS[mode], "requestedRps": args.rps, "requests": steady["requests"],
            "offeredRps": steady["offeredRps"], "p50Ms": steady["p50Ms"], "p95Ms": steady["p95Ms"],
            "p99Ms": steady["p99Ms"], "errorShare": steady["errorShare"], "cacheHitShare": steady["cacheHitShare"],
            "source": str(summary_path),
        })
        print(LABELS[mode], table_rows[-1])
    axes[2].set_xlabel("Время от первого steady-запроса, с")
    axes[3].set_xlabel("Секундное окно, с")
    axes[3].set_ylabel("Фактический RPS")
    axes[3].set_title("Темп по независимым секундным окнам")
    axes[3].grid(alpha=.25)
    axes[3].legend()
    fig.suptitle(f"Одиночный steady-замер при {args.rps} RPS, seed 42, без усреднения повторов")
    fig.tight_layout()
    figure = out / f"single-steady-rps{args.rps}.png"
    fig.savefig(figure, dpi=160)
    plt.close(fig)
    with (out / f"single-steady-rps{args.rps}.csv").open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=list(table_rows[0]))
        writer.writeheader()
        writer.writerows(table_rows)
    print(figure)


if __name__ == "__main__":
    main()
