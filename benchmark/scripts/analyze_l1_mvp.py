#!/usr/bin/env python3
import argparse
import csv
import hashlib
import json
import random
import statistics
from pathlib import Path


def validate_run(data, trace_hash=None):
    errors = []
    if data.get("protocol") != "l1-mvp-2":
        errors.append("protocol")
    mirror_ratio = data.get("mirrorRatio", 1.0)
    if mirror_ratio <= 0 or mirror_ratio > 1:
        errors.append("mirror_ratio")
    active_ids = data.get("activeInstanceIds", ["active-1"])
    if not active_ids or data.get("activeCount", 1) != len(active_ids):
        errors.append("active_instances")
    valid = bool(data.get("valid"))
    if not valid and not data.get("message"):
        errors.append("invalid_reason")
    if data.get("gitDirty"):
        errors.append("git_dirty")
    work = data.get("work") or {}
    if valid and (not work.get("ready") or work.get("completed") != data.get("workItems") or work.get("required") != data.get("workItems")):
        errors.append("work_set")
    if not valid and work.get("ready"):
        errors.append("invalid_ready")
    if work.get("ready") and not work.get("readyAt"):
        errors.append("ready_at")
    if valid and data.get("l1", {}).get("entries") != data.get("workItems"):
        errors.append("l1_entries")
    if valid and data.get("l1", {}).get("builds") != data.get("workItems"):
        errors.append("l1_builds")
    if trace_hash and data.get("traceSha256") != trace_hash:
        errors.append("trace_hash")
    primary = data.get("primary") or {}
    if primary.get("requests", 0) != primary.get("ok", 0) + primary.get("failed", 0):
        errors.append("request_counts")
    latencies = [primary.get("p50Ms", 0), primary.get("p95Ms", 0), primary.get("p99Ms", 0)]
    if latencies != sorted(latencies):
        errors.append("latency_order")
    if primary.get("requests", 0) != primary.get("cacheHits", 0) + primary.get("cacheMisses", 0) + primary.get("cacheUnknown", 0):
        errors.append("primary_cache_counts")
    if valid and data.get("warmProbe", {}).get("failed") != 0:
        errors.append("warm_probe")
    if valid and data.get("warmProbe", {}).get("requests") != data.get("warmProbe", {}).get("cacheHits"):
        errors.append("warm_probe_cache")
    if valid and data.get("holdSec", 0) > 0 and data.get("steady", {}).get("requests", 0) <= 0:
        errors.append("steady_missing")
    steady = data.get("steady") or {}
    if steady and steady.get("requests", 0) != steady.get("cacheHits", 0) + steady.get("cacheMisses", 0) + steady.get("cacheUnknown", 0):
        errors.append("steady_cache_counts")
    return errors


def validate_raw(data, raw_bytes):
    errors = []
    if hashlib.sha256(raw_bytes).hexdigest() != data.get("requestsSha256"):
        errors.append("raw_hash")
    try:
        payload = json.loads(raw_bytes)
    except (ValueError, UnicodeDecodeError):
        return ["raw_json"], [], 0, []
    if payload.get("runId") != data.get("runId"):
        errors.append("raw_run_id")
    records = payload.get("records") or []
    primary_count = sum(record.get("phase") == "primary" and record.get("inMeasurement") for record in records)
    probe_count = sum(record.get("phase") == "warm_probe" for record in records)
    steady_count = sum(record.get("phase") == "steady" and record.get("inMeasurement") for record in records)
    if primary_count != data.get("primary", {}).get("requests"):
        errors.append("raw_primary_count")
    if probe_count != data.get("warmProbe", {}).get("requests"):
        errors.append("raw_probe_count")
    if steady_count != data.get("steady", {}).get("requests", 0):
        errors.append("raw_steady_count")
    if any(not record.get("startedAt") or not record.get("completedAt") or record.get("latencyNs", 0) < 0 for record in records):
        errors.append("raw_timestamps")
    measured = [record for record in records if record.get("phase") == "primary" and record.get("inMeasurement")]
    cache_hits = sum(bool(record.get("bodyAvailable")) and bool(record.get("cacheHit")) for record in measured)
    cache_misses = sum(bool(record.get("bodyAvailable")) and not bool(record.get("cacheHit")) for record in measured)
    cache_unknown = sum(not bool(record.get("bodyAvailable")) for record in measured)
    primary = data.get("primary") or {}
    if [cache_hits, cache_misses, cache_unknown] != [primary.get("cacheHits", 0), primary.get("cacheMisses", 0), primary.get("cacheUnknown", 0)]:
        errors.append("raw_cache_counts")
    latencies = [record["latencyNs"] / 1e6 for record in measured if record.get("latencyNs", 0) > 0 and record.get("code") == 200 and not record.get("error")]
    steady_latencies = [
        record["latencyNs"] / 1e6 for record in records
        if record.get("phase") == "steady" and record.get("inMeasurement")
        and record.get("latencyNs", 0) > 0 and record.get("code") == 200 and not record.get("error")
    ]
    return errors, latencies, len(records), steady_latencies


def validate_states(data, raw_bytes):
    errors = []
    if hashlib.sha256(raw_bytes).hexdigest() != data.get("statesSha256"):
        errors.append("states_hash")
    try:
        payload = json.loads(raw_bytes)
    except (ValueError, UnicodeDecodeError):
        return ["states_json"], []
    if payload.get("runId") != data.get("runId"):
        errors.append("states_run_id")
    records = payload.get("records") or []
    elapsed = [record.get("elapsedNs", -1) for record in records]
    if any(value < 0 for value in elapsed) or elapsed != sorted(elapsed):
        errors.append("states_timestamps")
    if data.get("valid") and (not records or not records[-1].get("state", {}).get("work", {}).get("ready")):
        errors.append("states_final_ready")
    return errors, records


def bootstrap_mean_ci(values, iterations=5000):
    if len(values) < 2:
        return [None, None]
    rng = random.Random(42)
    means = []
    for _ in range(iterations):
        means.append(statistics.mean(rng.choice(values) for _ in values))
    means.sort()
    return [means[int(.025 * (iterations - 1))], means[int(.975 * (iterations - 1))]]


def aggregate(rows):
    groups = {}
    for row in rows:
        groups.setdefault((row["rps"], row["mode"]), []).append(row)
    output = []
    fields = [
        "readyMs", "observedReadyMs", "observationDelayMs", "offeredRps", "p99Ms", "errorShare", "warmProbeP99Ms",
        "coldBuildP50Ms", "primaryCacheHitShare", "targetCacheHitShare", "steadyCacheHitShare",
        "steadyP99Ms", "steadyOfferedRps", "steadyErrorShare", "trafficReadyMs", "drainMs",
    ]
    for (rps, mode), values in sorted(groups.items()):
        item = {"rps": rps, "mode": mode, "runs": len(values)}
        for field in fields:
            series = [value.get(field, 0) or 0 for value in values]
            item[field + "Median"] = statistics.median(series)
            item[field + "Min"] = min(series)
            item[field + "Max"] = max(series)
        for field in ("p50Ms", "p95Ms", "p99Ms"):
            series = [value[field] for value in values]
            item[field + "Mean"] = statistics.mean(series)
            item[field + "CI95"] = bootstrap_mean_ci(series)
        for field in ("steadyP50Ms", "steadyP95Ms", "steadyP99Ms"):
            series = [value[field] for value in values]
            item[field + "Mean"] = statistics.mean(series)
            item[field + "CI95"] = bootstrap_mean_ci(series)
        item["sloFailedRuns"] = sum(value["sloFailed"] for value in values)
        output.append(item)
    return output


def load_rows(base, trace_hash=None, require_raw=False):
    rows = []
    failures = {}
    config_path = base / "series-config.json"
    config = json.loads(config_path.read_text(encoding="utf-8")) if config_path.exists() else {}
    slo = config.get("slo") or {"p99Ms": 50, "errorShare": .05, "offeredRatio": .95}
    for path in sorted(base.glob("rps*/*.json")):
        if path.name.endswith((".requests.json", ".states.json")):
            continue
        data = json.loads(path.read_text(encoding="utf-8"))
        if data.get("protocol") != "l1-mvp-2":
            continue
        errors = validate_run(data, trace_hash)
        latencies = []
        steady_latencies = []
        raw_count = 0
        state_count = 0
        states = []
        requests_path = path.parent / data.get("requestsFile", "")
        if data.get("requestsFile") and requests_path.exists():
            raw_bytes = requests_path.read_bytes()
            raw_errors, latencies, raw_count, steady_latencies = validate_raw(data, raw_bytes)
            errors.extend(raw_errors)
        elif require_raw:
            errors.append("raw_missing")
        states_path = path.parent / data.get("statesFile", "")
        if data.get("statesFile") and states_path.exists():
            states_bytes = states_path.read_bytes()
            states_errors, states = validate_states(data, states_bytes)
            state_count = len(states)
            errors.extend(states_errors)
        elif require_raw:
            errors.append("states_missing")
        if errors:
            failures[str(path)] = errors
        primary = data["primary"]
        rps = data["rps"]
        l1 = data["l1"]
        target_known = l1["hits"] + l1["misses"]
        target_hit_share = l1["hits"] / target_known if target_known else 0
        steady = data.get("steady") or {}
        has_steady = steady.get("requests", 0) > 0
        slo_metrics = steady if has_steady else primary
        rows.append({
            "path": str(path.relative_to(base)), "rps": rps, "mode": data["mode"],
            "gitCommit": data["gitCommit"], "traceSha256": data["traceSha256"], "workItems": data["workItems"],
            "readyMs": data["readyMs"], "observedReadyMs": data.get("observedReadyMs", data["readyMs"]),
            "observationDelayMs": data.get("observedReadyMs", data["readyMs"]) - data["readyMs"], "offeredRps": primary["offeredRps"],
            "p50Ms": primary["p50Ms"], "p95Ms": primary["p95Ms"], "p99Ms": primary["p99Ms"],
            "errorShare": primary["errorShare"], "warmProbeP99Ms": data["warmProbe"]["p99Ms"],
            "coldBuildP50Ms": primary.get("coldBuildP50Ms", 0), "rawRecords": raw_count, "stateRecords": state_count,
            "primaryCacheHits": primary["cacheHits"], "primaryCacheMisses": primary["cacheMisses"],
            "primaryCacheUnknown": primary["cacheUnknown"], "primaryCacheHitShare": primary["cacheHitShare"],
            "targetHits": l1["hits"], "targetMisses": l1["misses"], "targetBuilds": l1["builds"],
            "targetCacheHitShare": target_hit_share,
            "steadyP50Ms": steady.get("p50Ms", 0), "steadyP95Ms": steady.get("p95Ms", 0), "steadyP99Ms": steady.get("p99Ms", 0),
            "steadyOfferedRps": steady.get("offeredRps", 0), "steadyErrorShare": steady.get("errorShare", 0),
            "steadyCacheHitShare": steady.get("cacheHitShare", 0), "trafficReadyMs": data.get("trafficReadyMs", 0),
            "drainMs": data.get("drainMs", 0), "trafficReady": data.get("trafficReady", False), "holdSec": data.get("holdSec", 0),
            "mirrorRatio": data.get("mirrorRatio", 1.0), "activeCount": data.get("activeCount", 1),
            "independentClients": data.get("independentClients", False),
            "activeInstanceIds": data.get("activeInstanceIds", ["active-1"]),
            "requestsPath": str(requests_path.relative_to(base)) if data.get("requestsFile") else "",
            "statesPath": str(states_path.relative_to(base)) if data.get("statesFile") else "",
            "sloFailed": (not data["valid"] or not data.get("trafficReady", True) or slo_metrics["errorShare"] >= slo["errorShare"] or slo_metrics["p99Ms"] >= slo["p99Ms"] or slo_metrics["offeredRps"] < slo["offeredRatio"] * rps),
            "_latenciesMs": latencies, "_steadyLatenciesMs": steady_latencies, "_states": states,
        })
    return rows, failures


def public_row(row):
    return {key: value for key, value in row.items() if not key.startswith("_")}


def write_figures(rows, aggregates, out_dir):
    import matplotlib
    matplotlib.use("Agg")
    import matplotlib.pyplot as plt

    out_dir.mkdir(parents=True, exist_ok=True)
    labels = {"control": "Контроль", "p": "Прокси-маршрут", "c": "Клиентское зеркалирование"}
    colors = {"control": "#4c78a8", "p": "#f58518", "c": "#54a24b"}
    rps_values = sorted({row["rps"] for row in rows})
    figures = []

    def save(fig, path):
        fig.tight_layout()
        fig.savefig(path, dpi=160)
        plt.close(fig)
        figures.append(path)

    for name, field, ylabel, title, log_scale in [
        ("ready", "readyMsMedian", "Время готовности, мс", "Построение рабочего набора W", False),
        ("primary_p99", "p99MsMedian", "Response time P99, мс (лог. шкала)", "Сквозное время ответа основного потока", True),
        ("steady_p99", "steadyP99MsMedian", "Response time P99, мс (лог. шкала)", "Steady-фаза после Ready", True),
        ("traffic_ready", "trafficReadyMsMedian", "Время до ReadyForTraffic, мс", "Готовность после дренирования и проб", False),
        ("warm_probe", "warmProbeP99MsMedian", "Response time P99, мс", "Тёплые ответы после готовности", False),
        ("offered_rps", "offeredRpsMedian", "Фактический RPS", "Фактический темп запросов", False),
    ]:
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            ax.plot([item["rps"] for item in points], [item[field] for item in points], marker="o", label=labels[mode], color=colors[mode])
            raw_field = {
                "readyMsMedian": "readyMs", "p99MsMedian": "p99Ms", "steadyP99MsMedian": "steadyP99Ms",
                "trafficReadyMsMedian": "trafficReadyMs", "warmProbeP99MsMedian": "warmProbeP99Ms", "offeredRpsMedian": "offeredRps",
            }[field]
            for rps in rps_values:
                for value in [row[raw_field] for row in rows if row["rps"] == rps and row["mode"] == mode]:
                    ax.scatter([rps], [value], color=colors[mode], alpha=.25, s=12)
        if name == "offered_rps":
            ax.plot(rps_values, rps_values, "--", color="#666666", label="Заданный RPS")
        if name == "ready":
            for work_items in sorted({row["workItems"] for row in rows}):
                ax.plot(rps_values, [1000 * work_items / rps for rps in rps_values], "--", color="#666666", label=f"Нижняя граница M/RPS, M={work_items}")
        ax.set_xlabel("Заданный RPS")
        ax.set_ylabel(ylabel)
        ax.set_title(title + " (медиана и повторы)")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
        save(fig, out_dir / f"{name}.png")

    fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
    for ax, field, label, log_scale in zip(axes, ("p50Ms", "p95Ms", "p99Ms"), ("P50", "P95", "P99"), (False, False, True)):
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            x = [item["rps"] for item in points]
            means = [item[field + "Mean"] for item in points]
            lows = [item[field + "CI95"][0] if item[field + "CI95"][0] is not None else item[field + "Mean"] for item in points]
            highs = [item[field + "CI95"][1] if item[field + "CI95"][1] is not None else item[field + "Mean"] for item in points]
            ax.plot(x, means, marker="o", label=labels[mode], color=colors[mode])
            ax.fill_between(x, lows, highs, color=colors[mode], alpha=.16)
        ax.set_ylabel(f"{label} response time, мс")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
    axes[-1].set_xlabel("Заданный RPS")
    fig.suptitle("Средние квантили по прогонам и bootstrap 95 % CI")
    save(fig, out_dir / "latency_quantiles_ci.png")

    fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
    for ax, field, label, log_scale in zip(axes, ("steadyP50Ms", "steadyP95Ms", "steadyP99Ms"), ("P50", "P95", "P99"), (False, False, True)):
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            x = [item["rps"] for item in points]
            means = [item[field + "Mean"] for item in points]
            lows = [item[field + "CI95"][0] if item[field + "CI95"][0] is not None else item[field + "Mean"] for item in points]
            highs = [item[field + "CI95"][1] if item[field + "CI95"][1] is not None else item[field + "Mean"] for item in points]
            ax.plot(x, means, marker="o", label=labels[mode], color=colors[mode])
            ax.fill_between(x, lows, highs, color=colors[mode], alpha=.16)
        ax.set_ylabel(f"Steady {label}, мс")
        ax.grid(alpha=.25)
        if log_scale:
            ax.set_yscale("log")
        ax.legend()
    axes[-1].set_xlabel("Заданный RPS")
    fig.suptitle("Steady-фаза: средние квантили и bootstrap 95 % CI")
    save(fig, out_dir / "steady_latency_quantiles_ci.png")

    fig, axes = plt.subplots(3, 1, figsize=(9, 10), sharex=True)
    for ax, field, title in [
        (axes[0], "primaryCacheHitShareMedian", "Cache hit share основного потока"),
        (axes[1], "targetCacheHitShareMedian", "Cache hit share прогреваемого экземпляра"),
        (axes[2], "steadyCacheHitShareMedian", "Cache hit share steady-фазы"),
    ]:
        for mode in ("control", "p", "c"):
            points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
            ax.plot([item["rps"] for item in points], [item[field] for item in points], marker="o", label=labels[mode], color=colors[mode])
        ax.set_ylabel("Доля cache hit")
        ax.set_ylim(-0.03, 1.03)
        ax.set_title(title + " (медиана)")
        ax.grid(alpha=.25)
        ax.legend()
    axes[-1].set_xlabel("Заданный RPS")
    save(fig, out_dir / "cache_hit_share.png")

    fig, ax = plt.subplots(figsize=(7.2, 4.2))
    for mode in ("control", "p", "c"):
        points = sorted((item for item in aggregates if item["mode"] == mode), key=lambda item: item["rps"])
        ax.plot([item["rps"] for item in points], [item["observationDelayMsMedian"] for item in points], marker="o", label=labels[mode], color=colors[mode])
    ax.set_xlabel("Заданный RPS")
    ax.set_ylabel("Задержка обнаружения, мс")
    ax.set_title("Разница observedAt и серверного readyAt")
    ax.grid(alpha=.25)
    ax.legend()
    save(fig, out_dir / "ready_observation_delay.png")

    tail_dir = out_dir / "tails"
    tail_dir.mkdir(exist_ok=True)
    for rps in rps_values:
        groups = {mode: [latency for row in rows if row["rps"] == rps and row["mode"] == mode for latency in row["_latenciesMs"]] for mode in ("control", "p", "c")}
        all_values = [value for values in groups.values() for value in values]
        if not all_values:
            continue
        low = max(min(all_values), .001)
        high = max(all_values)
        if high <= low:
            high = low * 10
        bins = [low * (high / low) ** (i / 59) for i in range(60)]
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            if groups[mode]:
                ax.hist(groups[mode], bins=bins, histtype="step", linewidth=1.6, label=labels[mode], color=colors[mode])
        ax.set_xscale("log")
        ax.set_xlabel("Сквозное время ответа, мс (лог. шкала)")
        ax.set_ylabel("Количество успешных запросов")
        ax.set_title(f"Распределение задержек при {rps} RPS, все повторы")
        ax.grid(alpha=.25)
        ax.legend()
        save(fig, tail_dir / f"rps{rps}.png")

    steady_tail_dir = out_dir / "steady_tails"
    steady_tail_dir.mkdir(exist_ok=True)
    for rps in rps_values:
        groups = {mode: [latency for row in rows if row["rps"] == rps and row["mode"] == mode for latency in row["_steadyLatenciesMs"]] for mode in ("control", "p", "c")}
        all_values = [value for values in groups.values() for value in values]
        if not all_values:
            continue
        low = max(min(all_values), .001)
        high = max(all_values)
        if high <= low:
            high = low * 10
        bins = [low * (high / low) ** (i / 59) for i in range(60)]
        fig, ax = plt.subplots(figsize=(7.2, 4.2))
        for mode in ("control", "p", "c"):
            if groups[mode]:
                ax.hist(groups[mode], bins=bins, histtype="step", linewidth=1.6, label=labels[mode], color=colors[mode])
        ax.set_xscale("log")
        ax.set_xlabel("Steady response time, мс (лог. шкала)")
        ax.set_ylabel("Количество успешных запросов")
        ax.set_title(f"Steady-распределение при {rps} RPS, все повторы")
        ax.grid(alpha=.25)
        ax.legend()
        save(fig, steady_tail_dir / f"rps{rps}.png")

    states_dir = out_dir / "states"
    states_dir.mkdir(exist_ok=True)
    for rps in rps_values:
        fig, axes = plt.subplots(3, 1, figsize=(9, 11), sharex=True)
        has_data = False
        for mode in ("control", "p", "c"):
            mode_rows = [row for row in rows if row["rps"] == rps and row["mode"] == mode and row["_states"]]
            if not mode_rows:
                continue
            has_data = True
            series = []
            for row in mode_rows:
                samples = row["_states"]
                x = [sample["elapsedNs"] / 1e6 for sample in samples]
                coverage = []
                hit_share = []
                in_flight = []
                for sample in samples:
                    state = sample.get("state") or {}
                    work = state.get("work") or {}
                    l1 = state.get("l1") or {}
                    required = work.get("required", 0)
                    known = l1.get("hits", 0) + l1.get("misses", 0)
                    coverage.append(work.get("completed", 0) / required if required else 0)
                    hit_share.append(l1.get("hits", 0) / known if known else 0)
                    in_flight.append(l1.get("inFlight", 0))
                series.append((x, coverage, hit_share, in_flight))
                axes[0].plot(x, coverage, color=colors[mode], alpha=.18, linewidth=.8)
                axes[1].plot(x, hit_share, color=colors[mode], alpha=.18, linewidth=.8)
                axes[2].plot(x, in_flight, color=colors[mode], alpha=.18, linewidth=.8)
            max_len = max(len(item[0]) for item in series)
            median_x, median_coverage, median_hits, median_in_flight = [], [], [], []
            for index in range(max_len):
                present = [item for item in series if len(item[0]) > index]
                if not present:
                    continue
                median_x.append(statistics.median(item[0][index] for item in present))
                median_coverage.append(statistics.median(item[1][index] for item in present))
                median_hits.append(statistics.median(item[2][index] for item in present))
                median_in_flight.append(statistics.median(item[3][index] for item in present))
            axes[0].plot(median_x, median_coverage, color=colors[mode], label=labels[mode])
            axes[1].plot(median_x, median_hits, color=colors[mode], label=labels[mode])
            axes[2].plot(median_x, median_in_flight, color=colors[mode], label=labels[mode])
        if not has_data:
            plt.close(fig)
            continue
        axes[0].set_ylabel("completed / required")
        axes[1].set_ylabel("Target cache hit share")
        axes[2].set_ylabel("Построения inFlight")
        axes[-1].set_xlabel("Время от начала атаки, мс")
        axes[0].set_title(f"Состояние целевого L1 при {rps} RPS")
        for ax in axes:
            ax.grid(alpha=.25)
            ax.legend()
        save(fig, states_dir / f"rps{rps}.png")

    manifest = [{"path": str(path.relative_to(out_dir)), "sha256": hashlib.sha256(path.read_bytes()).hexdigest()} for path in figures]
    (out_dir / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")


def write_ci_csv(aggregates, path, prefix=""):
    with path.open("w", encoding="utf-8", newline="") as target:
        writer = csv.writer(target)
        writer.writerow(["rps", "mode", "quantile", "runs", "meanMs", "ci95LowMs", "ci95HighMs"])
        for item in aggregates:
            for quantile in ("P50", "P95", "P99"):
                field = prefix + quantile + "Ms" if prefix else quantile.lower() + "Ms"
                low, high = item[field + "CI95"]
                writer.writerow([item["rps"], item["mode"], quantile, item["runs"], item[field + "Mean"], low, high])


def write_state_csv(rows, path):
    fields = [
        "rps", "mode", "runPath", "observedAt", "elapsedMs", "required", "completed", "coverage",
        "entries", "hits", "misses", "builds", "inFlight", "targetHitShare", "readyAt", "error",
    ]
    with path.open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=fields)
        writer.writeheader()
        for row in rows:
            for sample in row["_states"]:
                state = sample.get("state") or {}
                work = state.get("work") or {}
                l1 = state.get("l1") or {}
                required = work.get("required", 0)
                known = l1.get("hits", 0) + l1.get("misses", 0)
                writer.writerow({
                    "rps": row["rps"], "mode": row["mode"], "runPath": row["path"],
                    "observedAt": sample.get("observedAt", ""), "elapsedMs": sample.get("elapsedNs", 0) / 1e6,
                    "required": required, "completed": work.get("completed", 0),
                    "coverage": work.get("completed", 0) / required if required else 0,
                    "entries": l1.get("entries", 0), "hits": l1.get("hits", 0), "misses": l1.get("misses", 0),
                    "builds": l1.get("builds", 0), "inFlight": l1.get("inFlight", 0),
                    "targetHitShare": l1.get("hits", 0) / known if known else 0,
                    "readyAt": work.get("readyAt", ""), "error": sample.get("error", ""),
                })


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("base", nargs="?", default="results/l1-mvp")
    parser.add_argument("--trace")
    parser.add_argument("--figures", action="store_true")
    parser.add_argument("--require-raw", action="store_true")
    args = parser.parse_args()
    base = Path(args.base)
    trace_hash = hashlib.sha256(Path(args.trace).read_bytes()).hexdigest() if args.trace else None
    rows, failures = load_rows(base, trace_hash, args.require_raw)
    if not rows:
        raise SystemExit("no L1 MVP results found")
    aggregates = aggregate(rows)
    analysis = base / "analysis"
    analysis.mkdir(exist_ok=True)
    public_rows = [public_row(row) for row in rows]
    (analysis / "summary.json").write_text(json.dumps({"runs": public_rows, "aggregates": aggregates}, ensure_ascii=False, indent=2), encoding="utf-8")
    (analysis / "validation.json").write_text(json.dumps({"runs": len(rows), "rawRecords": sum(row["rawRecords"] for row in rows), "stateRecords": sum(row["stateRecords"] for row in rows), "failures": failures}, ensure_ascii=False, indent=2), encoding="utf-8")
    with (analysis / "runs.csv").open("w", encoding="utf-8", newline="") as target:
        writer = csv.DictWriter(target, fieldnames=list(public_rows[0]))
        writer.writeheader()
        writer.writerows(public_rows)
    write_ci_csv(aggregates, analysis / "latency_quantiles_ci.csv")
    write_ci_csv(aggregates, analysis / "steady_latency_quantiles_ci.csv", prefix="steady")
    write_state_csv(rows, analysis / "state_samples.csv")
    if args.figures:
        write_figures(rows, aggregates, base / "figures")
    print(json.dumps({"runs": len(rows), "rawRecords": sum(row["rawRecords"] for row in rows), "stateRecords": sum(row["stateRecords"] for row in rows), "validationFailures": len(failures), "points": len(aggregates)}, ensure_ascii=False))
    return bool(failures)


if __name__ == "__main__":
    raise SystemExit(main())
