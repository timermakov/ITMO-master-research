"""Рис. 12 — нагрузочное тестирование: метрики маршрутов по росту RPS."""

from __future__ import annotations

import json
import statistics
import sys
from pathlib import Path

import matplotlib.pyplot as plt

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from common.style import COLORS, apply_thesis_style, save_figure, write_caption

GRID = (1, 2, 4, 8, 16)
RPS_LIST = (50, 100, 200, 400, 800, 1600)
_SHOW_CLIENTS = (1, 4, 16)
_STYLE = {"p": ("#7F7F7F", "o", "-"), "c": ("#4C72B0", "s", "--")}
_LABELS = {"p": "P", "c": "C"}


def _load_point(root: Path, rps: int, clients: int, route: str) -> dict | None:
    runs = []
    for rep in (1, 2, 3):
        path = root / f"rps-{rps}" / f"grid-r{rep}-c{clients}" / "routes.json"
        if not path.is_file():
            path = root / f"grid-r{rep}-c{clients}" / "routes.json" if rps == 50 else path
        if not path.is_file():
            continue
        payload = json.loads(path.read_text(encoding="utf-8"))
        runs += [r for r in payload["routes"] if r["route"] == route]
    if not runs:
        return None
    return {
        "err": statistics.median(r["errorShare"] for r in runs) * 100,
        "p99": statistics.median(r["p99Ns"] for r in runs) / 1e3,
        "srvP99": statistics.median(r.get("serverP99Ns", 0) for r in runs) / 1e3,
        "tReady": statistics.median(r["tReadyMs"] for r in runs) / 1000,
    }


def plot(out_dir: Path, results_root: Path | None = None) -> None:
    apply_thesis_style()
    root = results_root or (SCRIPT_DIR.parents[1] / "results" / "routes")

    data = {}
    for rps in RPS_LIST:
        for cl in GRID:
            for route in ("p", "c"):
                pt = _load_point(root, rps, cl, route)
                if pt:
                    data[(rps, cl, route)] = pt

    rps_seen = sorted({r for r, _, _ in data})
    fig, axes = plt.subplots(1, 3, figsize=(270 / 25.4, 85 / 25.4))

    def series(metric, ax, title, ylabel):
        for route in ("p", "c"):
            color, marker, ls = _STYLE[route]
            for cl in _SHOW_CLIENTS:
                xs = [r for r in rps_seen if (r, cl, route) in data]
                ys = [data[(r, cl, route)][metric] for r in xs]
                if not xs:
                    continue
                ax.plot(xs, ys, marker=marker, markersize=3, linewidth=1.1, linestyle=ls,
                        color=color, alpha=0.35 + 0.6 * (cl / 16),
                        label=f"маршрут {_LABELS[route]}, {cl} кл.")
        ax.set_xticks(rps_seen)
        ax.set_xticklabels([str(r) for r in rps_seen])
        ax.minorticks_off()
        ax.set_xlabel("RPS")
        ax.set_ylabel(ylabel)
        ax.set_title(title)

    series("err", axes[0], "Доля ошибок", "Ошибки, %")
    series("p99", axes[1], "P99 сквозная", "P99, мкс")
    series("srvP99", axes[2], "P99 серверная", "P99, мкс")
    axes[0].legend(loc="upper left", fontsize=6)

    stem = "fig12_rps_sweep"
    save_figure(fig, out_dir, stem)
    write_caption(
        out_dir,
        stem,
        "Рисунок 6 — Нагрузочное тестирование маршрутов: доля ошибок, сквозная и серверная "
        "задержка P99 по росту частоты запросов (медианы трёх прогонов на точку).",
    )


if __name__ == "__main__":
    plot(Path(sys.argv[1]) if len(sys.argv) > 1 else SCRIPT_DIR.parents[1] / "figures" / "nir3-routes")
