"""Рис. 13-15 — результаты по методике v2 (фиксированное окно 60 с)."""

from __future__ import annotations

import json
import statistics
import sys
from pathlib import Path

import matplotlib.pyplot as plt

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from common.style import apply_thesis_style, save_figure, write_caption

GRID = (1, 2, 4)
RPS_LIST = (50, 100, 200, 400)
_STYLE = {"p": ("#7F7F7F", "o", "-"), "c": ("#4C72B0", "s", "--")}
_ROUTE_LABEL = {"p": "маршрут P (прокси)", "c": "маршрут C (клиент)"}
_ALPHA = {1: 0.45, 2: 0.7, 4: 1.0}


def _med(runs, key):
    return statistics.median(r[key] for r in runs)


def _load_sweep(root: Path) -> dict:
    out = {}
    for rps in RPS_LIST:
        for cl in GRID:
            for rt in ("p", "c"):
                runs = []
                for rep in (1, 2, 3):
                    path = root / "method2" / f"rps-{rps}" / f"grid-r{rep}-c{cl}" / "routes.json"
                    if not path.is_file():
                        continue
                    payload = json.loads(path.read_text(encoding="utf-8"))
                    runs += [r for r in payload["routes"] if r["route"] == rt]
                if runs:
                    out[(rps, cl, rt)] = runs
    return out


def sweep(out_dir: Path, results_root: Path) -> None:
    apply_thesis_style()
    data = _load_sweep(results_root)
    metrics = [
        ("errorShare", 100, "Доля ошибок, %", "Доля ошибок"),
        ("p99Ns", 1e-3, "P99, мкс", "P99 сквозная"),
        ("serverP99Ns", 1e-3, "P99, мкс", "P99 серверная"),
    ]
    fig, axes = plt.subplots(1, 3, figsize=(270 / 25.4, 85 / 25.4))
    for ax, (key, scale, ylabel, title) in zip(axes, metrics):
        for rt in ("p", "c"):
            color, marker, ls = _STYLE[rt]
            for cl in GRID:
                xs = [r for r in RPS_LIST if (r, cl, rt) in data]
                ys = [_med(data[(r, cl, rt)], key) * scale for r in xs]
                ax.plot(xs, ys, marker=marker, markersize=3, linewidth=1.1, linestyle=ls,
                        color=color, alpha=_ALPHA[cl], label=f"{_ROUTE_LABEL[rt]}, {cl} кл.")
        ax.set_xticks(RPS_LIST)
        ax.set_xticklabels([str(r) for r in RPS_LIST])
        ax.minorticks_off()
        ax.set_xlabel("RPS")
        ax.set_ylabel(ylabel)
        ax.set_title(title)
    axes[0].legend(loc="upper left", fontsize=6)

    stem = "fig13_sweep_v2"
    save_figure(fig, out_dir, stem)
    write_caption(out_dir, stem,
                  "Рисунок 6 — Нагрузочное тестирование по фиксированному окну 60 с: доля ошибок, "
                  "сквозная и серверная P99 по росту RPS (медианы трёх прогонов). Маршрут C "
                  "деградирует при 400 RPS на четырёх клиентах, маршрут P устойчив.")


def degradation(out_dir: Path, results_root: Path) -> None:
    apply_thesis_style()
    fig, (ax_tl, ax_cpu) = plt.subplots(1, 2, figsize=(230 / 25.4, 85 / 25.4))

    for rt, label in (("p", "маршрут P"), ("c", "маршрут C")):
        payload = json.loads((results_root / "method2" / "rps-400" / "grid-r1-c4" / "routes.json").read_text(encoding="utf-8"))
        r = next(x for x in payload["routes"] if x["route"] == rt)
        tl = r.get("timeline") or []
        color = _STYLE[rt][0]
        ax_tl.plot([t[0] for t in tl], [t[2] for t in tl], color=color, linewidth=1.2,
                   label=f"{label}: ошибок/с")
    ax_tl.set_xlabel("секунда прогона")
    ax_tl.set_ylabel("ошибок в секунду")
    ax_tl.set_title("Таймлайн ошибок, 400 RPS, 4 клиента")
    ax_tl.legend(loc="upper left", fontsize=7)

    payload = json.loads((results_root / "method2" / "rps-400" / "grid-r1-c4" / "routes.json").read_text(encoding="utf-8"))
    r = next(x for x in payload["routes"] if x["route"] == "c")
    stats = r.get("resourceStats") or []
    names = sorted({s["name"] for s in stats})
    for name in names:
        pts = sorted((s["sec"], s["cpuPercent"]) for s in stats if s["name"] == name)
        ax_cpu.plot([p[0] for p in pts], [p[1] for p in pts], linewidth=1.0,
                    label=name.replace("deploy-", "").replace("-1", ""))
    ax_cpu.set_xlabel("секунда прогона")
    ax_cpu.set_ylabel("CPU, %")
    ax_cpu.set_title("CPU контейнеров, 400 RPS, маршрут C")
    ax_cpu.legend(loc="upper right", fontsize=6)

    stem = "fig14_degradation"
    save_figure(fig, out_dir, stem)
    write_caption(out_dir, stem,
                  "Рисунок 7 — Деградация маршрута C при 400 RPS: ошибки начинаются на 15-й "
                  "секунде стабильной фазы и держатся до конца окна, тогда как CPU контейнеров "
                  "не превышает 60 % — узкое место на стороне клиентских процессов.")


def ramp_modes(out_dir: Path, results_root: Path) -> None:
    apply_thesis_style()
    modes = ("steps", "fixed", "linear")
    labels = ("steps\n(0..1 ступенями)", "fixed\n(0,3)", "linear\n(равномерно до 1,0)")
    tready, err = [], []
    for mode in modes:
        runs = []
        for rep in (1, 2, 3):
            payload = json.loads((results_root / "method2" / f"ramp-{mode}" / f"rep-{rep}" / "routes.json").read_text(encoding="utf-8"))
            runs += [r for r in payload["routes"] if r["route"] == "p"]
        tready.append(statistics.median(r["tReadyMs"] for r in runs) / 1000)
        err.append(statistics.median(r["errorShare"] for r in runs) * 100)

    fig, ax = plt.subplots(figsize=(120 / 25.4, 85 / 25.4))
    import numpy as np
    x = np.arange(len(modes))
    bars = ax.bar(x, tready, width=0.5, color="#4C72B0", edgecolor="black", linewidth=0.6, zorder=3)
    for xi, v in zip(x, tready):
        ax.text(xi, v, f"{v:.0f} с", ha="center", va="bottom", fontsize=8)
    ax.set_xticks(x)
    ax.set_xticklabels(labels, fontsize=7)
    ax.set_ylabel("T_ready, с")
    ax.set_title("Время до готовности по режимам наращивания доли")

    stem = "fig15_ramp_modes"
    save_figure(fig, out_dir, stem)
    write_caption(out_dir, stem,
                  "Рисунок 8 — Время до готовности при трёх режимах наращивания доли "
                  "зеркалирования (50 RPS, 4 клиента): чем больше доля раньше, тем быстрее прогрев.")


if __name__ == "__main__":
    root = Path(sys.argv[1]) if len(sys.argv) > 1 else SCRIPT_DIR.parents[1] / "results"
    out = Path(sys.argv[2]) if len(sys.argv) > 2 else SCRIPT_DIR.parents[1] / "figures" / "nir3-routes"
    sweep(out, root)
    degradation(out, root)
    ramp_modes(out, root)
