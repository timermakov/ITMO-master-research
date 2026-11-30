"""Рис. 9 — сопоставление итоговых серий НИР 2 и НИР 3 (разные хосты)."""

from __future__ import annotations

from pathlib import Path

import matplotlib.pyplot as plt
import numpy as np

from common.data import SCENARIO_ORDER, load_full_results, summary_us
from common.style import COLORS, SCENARIO_LABELS, apply_thesis_style, save_figure, write_caption

# Итоговая серия НИР 2 (отчёт НИР 2, таблица 8; старый хост, блочный порядок, K=1).
NIR2_P50_US = {"s0-control": 14670.0, "s-ref": 2020.0, "s-dw": 3970.0}
NIR2_CV = {"s0-control": 16.3, "s-ref": 13.1, "s-dw": 18.6}

_SERIES_COLORS = {"nir2": "#7F7F7F", "nir3": "#4C72B0"}


def plot(out_dir: Path, full_path: Path | None = None) -> None:
    apply_thesis_style()
    payload = load_full_results(full_path)
    nir3 = {}
    for name in SCENARIO_ORDER:
        row = next(r for r in payload["results"] if r["scenario"] == name)
        nir3[name] = summary_us(row["summary"])

    labels = [SCENARIO_LABELS[n].replace("\n", " ") for n in SCENARIO_ORDER]
    x = np.arange(len(SCENARIO_ORDER))
    width = 0.36

    fig, (ax_cv, ax_norm) = plt.subplots(1, 2, figsize=(200 / 25.4, 85 / 25.4))

    cv2 = [NIR2_CV[n] for n in SCENARIO_ORDER]
    cv3 = [nir3[n]["cv"] for n in SCENARIO_ORDER]
    ax_cv.bar(x - width / 2, cv2, width, color=_SERIES_COLORS["nir2"], edgecolor="black", linewidth=0.6, label="НИР 2", zorder=3)
    ax_cv.bar(x + width / 2, cv3, width, color=_SERIES_COLORS["nir3"], edgecolor="black", linewidth=0.6, label="НИР 3", zorder=3)
    for i, (a, b) in enumerate(zip(cv2, cv3)):
        ax_cv.text(i - width / 2, a + 0.3, f"{a:.1f}", ha="center", va="bottom", fontsize=6)
        ax_cv.text(i + width / 2, b + 0.35, f"{b:.1f}", ha="center", va="bottom", fontsize=6)
    ax_cv.set_xticks(x)
    ax_cv.set_xticklabels(labels)
    ax_cv.set_ylabel("CV, %")
    ax_cv.set_ylim(0, 22)
    ax_cv.set_title("Воспроизводимость (CV)")
    ax_cv.legend(loc="upper right")

    ref2 = NIR2_P50_US["s-ref"]
    ref3 = nir3["s-ref"]["p50"]
    n2 = [NIR2_P50_US[n] / ref2 for n in SCENARIO_ORDER]
    n3 = [nir3[n]["p50"] / ref3 for n in SCENARIO_ORDER]
    ax_norm.bar(x - width / 2, n2, width, color=_SERIES_COLORS["nir2"], edgecolor="black", linewidth=0.6, label="НИР 2", zorder=3)
    ax_norm.bar(x + width / 2, n3, width, color=_SERIES_COLORS["nir3"], edgecolor="black", linewidth=0.6, label="НИР 3", zorder=3)
    for i, (a, b) in enumerate(zip(n2, n3)):
        ax_norm.text(i - width / 2, a + 0.08, f"{a:.2f}", ha="center", va="bottom", fontsize=6)
        ax_norm.text(i + width / 2, b + 0.08, f"{b:.2f}", ha="center", va="bottom", fontsize=6)
    ax_norm.axhline(1.0, color=COLORS["threshold"], linestyle="--", linewidth=0.8, zorder=2)
    ax_norm.set_xticks(x)
    ax_norm.set_xticklabels(labels)
    ax_norm.set_ylabel(r"$P50(x)\ /\ P50(S_{ref})$")
    ax_norm.set_ylim(0, 8.8)
    ax_norm.set_title("Относительная задержка (к прогретому эталону)")
    ax_norm.legend(loc="upper right")

    stem = "fig09_nir2_vs_nir3"
    save_figure(fig, out_dir, stem)
    write_caption(
        out_dir,
        stem,
        "Рисунок 9 — Сопоставление итоговых серий НИР 2 и НИР 3. Серии получены на разных "
        "хостах, абсолютные задержки несравнимы; показаны коэффициент вариации (слева) и "
        "P50, нормированный на прогретый эталон S_ref (справа). В НИР 3 динамический прогрев "
        "по задержке совпадает с эталоном (1,03 против 1,96), а его CV снижен с 18,6 до 3,3 %.",
    )
