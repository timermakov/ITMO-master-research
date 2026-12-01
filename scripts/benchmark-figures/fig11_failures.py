"""Рис. 11 — отказные сценарии: доля ошибок в окне отказа и после восстановления."""

from __future__ import annotations

import json
import sys
from pathlib import Path

import matplotlib.pyplot as plt
import numpy as np

SCRIPT_DIR = Path(__file__).resolve().parent
if str(SCRIPT_DIR) not in sys.path:
    sys.path.insert(0, str(SCRIPT_DIR))

from common.style import COLORS, apply_thesis_style, save_figure, write_caption


def _load(results_root: Path) -> list:
    out = []
    for d in ("failures", "failures-zk45"):
        payload = json.loads((results_root / d / "routes.json").read_text(encoding="utf-8"))
        out.extend(payload["failures"])
    return out


def plot(out_dir: Path, results_root: Path | None = None) -> None:
    apply_thesis_style()
    root = results_root or (SCRIPT_DIR.parents[1] / "results" / "routes")
    failures = _load(root)

    names = []
    during = []
    after = []
    for f in failures:
        name = f["scenario"].replace("fail-", "")
        if f["scenario"].startswith("fail-zk"):
            name += f", {f['pauseSec']} с"
        names.append(f"{name}\n({f['route']})")
        total_d = f["okDuring"] + f["failDuring"]
        during.append(f["failDuring"] / total_d * 100 if total_d else 0)
        total_a = f["okAfter"] + f["failAfter"]
        after.append(f["failAfter"] / total_a * 100 if total_a else 0)

    x = np.arange(len(names))
    width = 0.36
    fig, ax = plt.subplots(figsize=(170 / 25.4, 90 / 25.4))
    ax.bar(x - width / 2, during, width * 0.9, color=COLORS["s_dw"], edgecolor="black",
           linewidth=0.6, label="в окне отказа", zorder=3)
    ax.bar(x + width / 2, after, width * 0.9, color=COLORS["threshold"], edgecolor="black",
           linewidth=0.6, label="после восстановления", zorder=3)
    for xi, v in zip(x - width / 2, during):
        ax.text(xi, v, f"{v:.0f}", ha="center", va="bottom", fontsize=6)
    for xi, v in zip(x + width / 2, after):
        ax.text(xi, v, f"{v:.0f}", ha="center", va="bottom", fontsize=6)
    ax.set_xticks(x)
    ax.set_xticklabels(names, fontsize=6)
    ax.set_ylabel("Доля ошибок, %")
    ax.set_title("Отказные сценарии по маршрутам")
    ax.legend(loc="upper right")

    stem = "fig11_failures"
    save_figure(fig, out_dir, stem)
    write_caption(
        out_dir,
        stem,
        "Рисунок 5 — Доля ошибок в отказных сценариях. Остановка прокси кладёт маршрут P; "
        "остановка клиента и короткая пауза ZooKeeper безвредны для обоих; после паузы "
        "45 с (истёкшие сессии) маршрут C работает без ошибок, а маршрут P даёт 88 % "
        "ошибок до перезапуска прокси.",
    )


if __name__ == "__main__":
    plot(Path(sys.argv[1]) if len(sys.argv) > 1 else SCRIPT_DIR.parents[1] / "figures" / "nir3-routes")
