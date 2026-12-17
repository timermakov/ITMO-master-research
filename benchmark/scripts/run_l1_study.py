#!/usr/bin/env python3
import argparse
import datetime
import json
import os
from pathlib import Path
import shutil
import subprocess
import threading
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[2]


def command(args, env, log_path):
    run_args = [str(value) for value in args]
    if os.name == "nt" and run_args[0] == "bash":
        git_executable = shutil.which("git")
        candidates = []
        if git_executable:
            candidates.append(Path(git_executable).resolve().parents[2] / "bin/bash.exe")
        candidates.append(Path(r"C:\Program Files\Git\bin\bash.exe"))
        bash = next((path for path in candidates if path.exists()), None)
        if bash is None:
            raise RuntimeError("Git Bash was not found")
        run_args[0] = str(bash)
    log_path.parent.mkdir(parents=True, exist_ok=True)
    with log_path.open("a", encoding="utf-8") as target:
        target.write(f"\n$ {' '.join(run_args)}\n")
        target.flush()
        subprocess.run(run_args, cwd=ROOT, env=env, stdout=target, stderr=subprocess.STDOUT, check=True)


def wait_http(url, timeout=90):
    deadline = time.time() + timeout
    last_error = None
    while time.time() < deadline:
        try:
            with urllib.request.urlopen(url + "/healthz", timeout=3) as response:
                if response.status == 200:
                    return
        except Exception as error:
            last_error = error
        time.sleep(1)
    raise RuntimeError(f"service is not healthy: {url}: {last_error}")


def configure_k(k, out):
    env = os.environ.copy()
    env["DWSS_EVENTS_PER_CLIENT"] = str(k)
    command(
        ["docker", "compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env.local", "up", "--build", "-d"],
        env, out / f"docker-k{k}.log",
    )
    wait_http(os.environ.get("DWSS_BENCH_ACTIVE_URL", "http://127.0.0.1:8080"))
    wait_http(os.environ.get("DWSS_BENCH_WARMUP_URL", "http://127.0.0.1:8081"))
    print(f"[study] services ready with K={k}", flush=True)


def configure_active_count(count, k, out):
    env = os.environ.copy()
    env["DWSS_EVENTS_PER_CLIENT"] = str(k)
    services = [
        "loaded-service-active", "loaded-service-warmup", "mirror-proxy", "warmup-coordinator",
    ] + [f"loaded-service-active-{index}" for index in range(2, count + 1)]
    command(
        ["docker", "compose", "-f", "deploy/docker-compose.yml", "-f", "deploy/docker-compose.multi-active.yml",
         "--env-file", ".env.local", "up", "--build", "-d"] + services,
        env, out / f"docker-active-{count}.log",
    )
    wait_http(os.environ.get("DWSS_BENCH_ACTIVE_URL", "http://127.0.0.1:8080"))
    wait_http(os.environ.get("DWSS_BENCH_WARMUP_URL", "http://127.0.0.1:8081"))
    for index in range(2, count + 1):
        wait_http(f"http://127.0.0.1:{8080 + index}")
    print(f"[study] {count} active instances ready", flush=True)


def complete(base):
    validation = base / "analysis/validation.json"
    measured = base / "series-measured.json"
    if not validation.exists() or not measured.exists():
        return False
    try:
        return not json.loads(validation.read_text(encoding="utf-8"))["failures"]
    except (ValueError, KeyError):
        return False


def analyze(base):
    command(
        ["python", "benchmark/scripts/analyze_l1_mvp.py", base, "--trace", base / "resolved-trace.json", "--figures", "--require-raw"],
        os.environ.copy(), base / "analysis.log",
    )


def sample_resources(stop, path, active_count=1):
    containers = [
        "deploy-loaded-service-active-1", "deploy-loaded-service-warmup-1",
        "deploy-mirror-proxy-1", "deploy-warmup-coordinator-1", "deploy-zookeeper-1",
    ]
    containers += [f"deploy-loaded-service-active-{index}-1" for index in range(2, active_count + 1)]
    with path.open("a", encoding="utf-8") as target:
        while not stop.is_set():
            observed_at = datetime.datetime.now(datetime.timezone.utc).isoformat()
            try:
                output = subprocess.check_output(
                    ["docker", "stats", "--no-stream", "--format", "{{json .}}"] + containers,
                    cwd=ROOT, env=os.environ.copy(), text=True, stderr=subprocess.STDOUT, timeout=15,
                )
                for line in output.splitlines():
                    if line.strip():
                        target.write(json.dumps({"observedAt": observed_at, "sample": json.loads(line)}, ensure_ascii=False) + "\n")
            except Exception as error:
                target.write(json.dumps({"observedAt": observed_at, "error": str(error)}, ensure_ascii=False) + "\n")
            target.flush()
            stop.wait(1)


def run_series(out, name, k, n, m, rps_grid, modes, seeds, reps, hold, open_rps=False, mirror_ratio=1.0, max_ready=60, active_count=1):
    started = time.monotonic()
    for seed in seeds:
        base = out / name / f"seed{seed}"
        if complete(base):
            print(f"[study] skip complete {base}", flush=True)
            continue
        base.mkdir(parents=True, exist_ok=True)
        env = os.environ.copy()
        active_ids = [f"active-{index}" for index in range(1, active_count + 1)]
        active_urls = [os.environ.get("DWSS_BENCH_ACTIVE_URL", "http://127.0.0.1:8080")]
        active_urls += [f"http://127.0.0.1:{8080 + index}" for index in range(2, active_count + 1)]
        env.update({
            "DWSS_EVENTS_PER_CLIENT": str(k),
            "DWSS_STUDY_EVENTS_PER_CLIENT": str(k),
            "DWSS_L1_OUT": base.as_posix(),
            "DWSS_L1_SERIES_ID": name.replace("/", "-") + f"-seed{seed}",
            "DWSS_L1_SAMPLE_SEED": str(seed),
            "DWSS_L1_KEY_SPACE": str(n),
            "DWSS_L1_SAMPLE_SIZE": str(m),
            "DWSS_L1_MODES": modes,
            "DWSS_L1_REPS": str(reps),
            "DWSS_L1_HOLD_SEC": str(hold),
            "DWSS_L1_MIRROR_RATIO": str(mirror_ratio),
            "DWSS_L1_MAX_READY_SEC": str(max_ready),
            "DWSS_L1_ACTIVE_IDS": ",".join(active_ids),
            "DWSS_BENCH_ACTIVE_URLS": ",".join(active_urls),
            "DWSS_L1_RPS_START": "50",
            "DWSS_L1_RPS_STEP": "100",
            "DWSS_L1_MAX_RPS": "0",
            "DWSS_L1_STOP_ON_SLO": "1" if open_rps else "0",
            "DWSS_L1_SLO_MIN_FAILURES": str(min(2, reps)),
        })
        if open_rps:
            env.pop("DWSS_L1_RPS_GRID", None)
        else:
            env["DWSS_L1_RPS_GRID"] = ",".join(str(value) for value in rps_grid)
        stop_resources = threading.Event()
        resource_thread = threading.Thread(target=sample_resources, args=(stop_resources, base / "docker-stats.jsonl", active_count), daemon=True)
        resource_thread.start()
        try:
            command(["bash", "benchmark/scripts/run_l1_mvp.sh"], env, base / "runner.log")
        finally:
            stop_resources.set()
            resource_thread.join(timeout=20)
        analyze(base)
        progress = {
            "completedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
            "name": name, "seed": seed, "K": k, "N": n, "M": m,
            "rpsGrid": rps_grid, "openRps": open_rps, "modes": modes, "reps": reps, "holdSec": hold,
            "mirrorRatio": mirror_ratio, "maxReadySec": max_ready, "activeCount": active_count,
            "elapsedSec": round(time.monotonic() - started, 3), "path": str(base),
        }
        with (out / "study-progress.jsonl").open("a", encoding="utf-8") as target:
            target.write(json.dumps(progress, ensure_ascii=False) + "\n")
        print(f"[study] completed {base}", flush=True)


def write_manifest(out, payload):
    out.mkdir(parents=True, exist_ok=True)
    commit = subprocess.check_output(["git", "rev-parse", "--short", "HEAD"], cwd=ROOT, text=True).strip()
    payload = dict(payload, gitCommit=commit, startedAt=datetime.datetime.now(datetime.timezone.utc).isoformat())
    (out / "study-config.json").write_text(json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("stage", choices=("screening", "matrices", "ratio", "multi-active"))
    parser.add_argument("--out", required=True)
    parser.add_argument("--k", type=int, default=0)
    parser.add_argument("--hold", type=float, default=10)
    parser.add_argument("--seeds", default="42,43,44")
    parser.add_argument("--stages", default="c,b,e,a")
    parser.add_argument("--modes", default="c")
    parser.add_argument("--ratios", default="0.1,0.25,0.5,0.75,1.0")
    parser.add_argument("--mirror-ratio", type=float, default=1.0)
    args = parser.parse_args()
    out = Path(args.out)
    if not out.is_absolute():
        out = ROOT / out
    seeds = [int(value) for value in args.seeds.split(",")]

    if args.stage == "screening":
        write_manifest(out, {"stage": "screening", "KGrid": [1000, 5000, 20000, 80000], "N": 10000, "M": 1000, "RPS": [1000], "modes": args.modes, "reps": 3, "seeds": [42], "holdSec": args.hold})
        for k in (1000, 5000, 20000, 80000):
            configure_k(k, out)
            run_series(out, f"screening/k{k}", k, 10000, 1000, [1000], args.modes, [42], 3, args.hold)
        return

    if args.stage == "multi-active":
        if args.k <= 0:
            raise SystemExit("--k is required for multi-active")
        if args.mirror_ratio <= 0 or args.mirror_ratio > 1:
            raise SystemExit("--mirror-ratio must be in (0, 1]")
        write_manifest(out, {"stage": "multi-active", "K": args.k, "N": 10000, "M": 1000, "RPS": [1000, 2000], "activeCounts": [2, 3, 4, 5], "mirrorRatio": args.mirror_ratio, "seeds": seeds, "modes": "p,c", "reps": 1, "holdSec": args.hold})
        configure_k(args.k, out)
        for count in (2, 3, 4, 5):
            configure_active_count(count, args.k, out)
            run_series(out, f"multi-active/a{count}", args.k, 10000, 1000, [1000, 2000], "p,c", seeds, 1, args.hold, mirror_ratio=args.mirror_ratio, active_count=count)
        return

    if args.stage == "ratio":
        if args.k <= 0:
            raise SystemExit("--k is required for ratio")
        ratios = [float(value) for value in args.ratios.split(",")]
        if any(value <= 0 or value > 1 for value in ratios):
            raise SystemExit("ratios must be in (0, 1]")
        write_manifest(out, {"stage": "ratio", "K": args.k, "N": 10000, "M": 1000, "RPS": [1000], "ratios": ratios, "seeds": seeds, "modes": "p,c", "reps": 1, "holdSec": args.hold, "maxReadySec": 240})
        configure_k(args.k, out)
        for ratio in ratios:
            label = str(ratio).replace(".", "p")
            run_series(out, f"ratio/r{label}", args.k, 10000, 1000, [1000], "p,c", seeds, 1, args.hold, mirror_ratio=ratio, max_ready=240)
        return

    if args.k <= 0:
        raise SystemExit("--k is required for matrices")
    k = args.k
    stages = args.stages.split(",")
    write_manifest(out, {"stage": "matrices", "K": k, "seeds": seeds, "modes": "control,p,c", "reps": 1, "holdSec": args.hold, "stages": stages})
    configure_k(k, out)

    if "c" in stages:
        for n in (100, 1000, 10000):
            run_series(out, f"c-n-independence/n{n}-m100", k, n, 100, [1000], "control,p,c", seeds, 1, args.hold)
    if "b" in stages:
        for n, m in ((1000, 100), (2000, 200), (5000, 500), (10000, 1000)):
            run_series(out, f"b-ratio/n{n}-m{m}", k, n, m, [500, 1000, 2000], "control,p,c", seeds, 1, args.hold)
    if "e" in stages:
        for m in (100, 500, 1000):
            run_series(out, f"e-m-rps/n10000-m{m}", k, 10000, m, [500, 1000, 2000], "control,p,c", seeds, 1, args.hold)
    if "a" in stages:
        for n, m in ((1000, 100), (10000, 1000)):
            run_series(out, f"a-rps/n{n}-m{m}", k, n, m, [], "control,p,c", seeds, 1, args.hold, open_rps=True)


if __name__ == "__main__":
    main()
