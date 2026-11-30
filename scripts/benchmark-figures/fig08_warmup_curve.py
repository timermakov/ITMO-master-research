"""Рис. 8 — кривая прогрева: серия из K первых запросов по сценариям."""

from __future__ import annotations

from pathlib import Path

import numpy as np

from common.data import SCENARIO_ORDER, load_full_results, us
from common.style import COLORS, SCENARIO_LABELS, apply_thesis_style, new_figure, save_figure, write_caption

_COLOR_MAP = {"s0-control": COLORS["s0"], "s-ref": COLORS["s_ref"], "s-dw": COLORS["s_dw"]}


def plot(out_dir: Path, full_path: Path | None = None) -> None:
    apply_thesis_style()
    payload = load_full_results(full_path)

    fig, ax = new_figure()
    for name in SCENARIO_ORDER:
        row = next(r for r in payload["results"] if r["scenario"] == name)
        series = [us([s["workloadNs"] for s in run.get("series", [])]) for run in row["runs"]]
        series = [s for s in series if s]
        if not series:
            continue
        k = max(len(s) for s in series)
        padded = [s for s in series if len(s) == k]
        arr = np.array(padded)
        x = np.arange(1, k + 1)
        mean = arr.mean(axis=0)
        lo = np.percentile(arr, 25, axis=0)
        hi = np.percentile(arr, 75, axis=0)
        label = SCENARIO_LABELS[name].replace("\n", " ")
        ax.plot(x, mean, marker="o", markersize=3, linewidth=1.2, color=_COLOR_MAP[name], label=label)
        ax.fill_between(x, lo, hi, color=_COLOR_MAP[name], alpha=0.15, linewidth=0)

    ax.set_xlabel("Номер запроса в серии")
    ax.set_ylabel(r"$T$, мкс")
    ax.set_xticks(x)
    ax.set_title("Кривая прогрева по серии первых запросов")
    ax.legend(loc="upper right")

    stem = "fig08_warmup_curve"
    save_figure(fig, out_dir, stem)
    write_caption(
        out_dir,
        stem,
        "Рисунок 8 — Кривая прогрева: средняя задержка workload по номеру запроса в серии "
        "(K первых контрольных запросов за прогон; линия — среднее по прогонам, "
        "полоса — межквартильный интервал). У холодного сценария задержка первого запроса "
        "выше плато, у прогретых кривая плоская.",
    )
