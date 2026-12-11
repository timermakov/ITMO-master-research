"""Рис. 10 — сравнение маршрутов P и C по сетке клиентов (T_ready, P99, ошибки)."""

from __future__ import annotations

import json
import sys
from pathlib import Path

import matplotlib.pyplot as plt
import numpy as np

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from common.style import apply_thesis_style, save_figure, write_caption

GRID = (1, 2, 4, 8, 16)
_COLORS = {"p": "#7F7F7F", "c": "#4C72B0"}
_LABELS = {"p": "Маршрут P", "c": "Маршрут C"}


def _load(results_root: Path) -> dict:
    # Каждая точка сетки измеряется тремя прогонами (grid-r{1..3}-c{N}), берутся медианы.
    import statistics
    rows = {}
    for n in GRID:
        for rep in (1, 2, 3):
            path = results_root / f"grid-r{rep}-c{n}" / "routes.json"
            if not path.is_file():
                continue
            payload = json.loads(path.read_text(encoding="utf-8"))
            for r in payload["routes"]:
                rows.setdefault((r["route"], n), []).append(r)
    out = {}
    for key, runs in rows.items():
        out[key] = {
            "runs": len(runs),
            "tReadyMs": statistics.median(r["tReadyMs"] for r in runs),
            "tFirstNs": statistics.median(r["tFirstNs"] for r in runs),
            "p99Ns": statistics.median(r["p99Ns"] for r in runs),
            "serverP99Ns": statistics.median(r.get("serverP99Ns", 0) for r in runs),
            "errorShare": statistics.median(r["errorShare"] for r in runs),
            "shadowFidelity": statistics.median(r["shadowFidelity"] for r in runs),
        }
    return out


def plot(out_dir: Path, results_root: Path | None = None) -> None:
    apply_thesis_style()
    root = results_root or (SCRIPT_DIR.parents[1] / "results" / "routes")
    data = _load(root)

    x = np.arange(len(GRID))
    width = 0.36
    fig, (ax_ready, ax_p99, ax_srv, ax_err) = plt.subplots(1, 4, figsize=(290 / 25.4, 80 / 25.4))

    def bars(ax, values, unit_fmt="{:g}", ylabel=""):
        for i, route in enumerate(("p", "c")):
            vals = [values[(route, n)] for n in GRID]
            offset = (i - 0.5) * width
            ax.bar(x + offset, vals, width * 0.9, color=_COLORS[route], edgecolor="black",
                   linewidth=0.6, label=_LABELS[route], zorder=3)
            for xi, v in zip(x + offset, vals):
                ax.text(xi, v, unit_fmt.format(v), ha="center", va="bottom", fontsize=6)
        ax.set_xticks(x)
        ax.set_xticklabels([str(n) for n in GRID])
        ax.set_xlabel("Клиенты")
        if ylabel:
            ax.set_ylabel(ylabel)

    bars(ax_ready, {k: r["tReadyMs"] / 1000 for k, r in data.items()}, "{:.0f}", "T_ready, с")
    ax_ready.set_title("Время до готовности")
    bars(ax_p99, {k: r["p99Ns"] / 1e3 for k, r in data.items()}, "{:.0f}", "P99, мкс")
    ax_p99.set_title("P99, сквозная")
    bars(ax_srv, {k: r["serverP99Ns"] / 1e3 for k, r in data.items()}, "{:.0f}", "P99, мкс")
    ax_srv.set_title("P99 серверная часть")
    bars(ax_err, {k: r["errorShare"] * 100 for k, r in data.items()}, "{:.2f}", "Ошибки, %")
    ax_err.set_title("Доля ошибок")
    ax_err.legend(loc="upper left")

    stem = "fig10_routes_grid"
    save_figure(fig, out_dir, stem)
    write_caption(
        out_dir,
        stem,
        "Рисунок 4 — Маршруты P (через прокси) и C (клиентский) по сетке клиентов: время "
        "до готовности, сквозная и серверная задержка P99, доля ошибок. T_ready не зависит от маршрута; "
        "ошибки маршрута C растут с числом клиентов из-за переходных состояний при "
        "переключении активного экземпляра.",
    )


if __name__ == "__main__":
    plot(Path(sys.argv[1]) if len(sys.argv) > 1 else SCRIPT_DIR.parents[1] / "figures" / "nir3-routes")
