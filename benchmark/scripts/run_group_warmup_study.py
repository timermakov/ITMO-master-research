#!/usr/bin/env python3
import argparse
import json
import os
from pathlib import Path
import signal
import subprocess
import threading
import time

ALGORITHMS = ("singlecast", "multicast", "broadcast", "gossip-push", "gossip-push-pull")


def values(raw, cast):
    return [cast(value.strip()) for value in raw.split(",") if value.strip()]


def label(value):
    return str(value).replace(".", "p").replace("-", "m")


def session_name(args, algorithm, loss, failures, fanout, rep):
    name = f"n{args.nodes}-{algorithm}-l{label(loss)}-f{failures}-k{fanout}-r{rep}"
    if args.latency_ms or args.latency_jitter_ms:
        name += f"-lat{args.latency_ms}j{args.latency_jitter_ms}"
    if args.loss_model != "independent":
        name += f"-{args.loss_model}{args.burst_length}"
    if args.failure_at_percent:
        name += f"-fp{args.failure_at_percent}"
    if args.failure_policy != "random":
        name += f"-{args.failure_policy}"
    if args.topology != "random":
        name += f"-{args.topology}"
    return name


def make_config(args, algorithm, loss, failures, fanout, rep, out, base_port):
    seed = args.seed + rep
    return {
        "nodeBinary": str(args.node_binary.resolve()),
        "outDir": str(out.resolve()),
        "sessionId": session_name(args, algorithm, loss, failures, fanout, rep),
        "nodeCount": args.nodes,
        "bindHost": args.bind_host,
        "basePort": base_port,
        "algorithm": algorithm,
        "fanout": fanout,
        "roundIntervalMs": args.round_ms,
        "lossPercent": loss,
        "lossModel": args.loss_model,
        "burstLength": args.burst_length,
        "latencyMs": args.latency_ms,
        "latencyJitterMs": args.latency_jitter_ms,
        "httpTimeoutMs": args.http_timeout_ms,
        "reportSeed": seed,
        "randomSeed": seed,
        "eventsPerClient": args.events_per_client,
        "indexKeys": args.index_keys,
        "workItems": args.work_items,
        "taskSeed": seed,
        "taskSamples": args.task_samples,
        "ttl": args.ttl,
        "maxAttempts": args.max_attempts,
        "failureCount": failures,
        "failureAtPercent": args.failure_at_percent,
        "failurePolicy": args.failure_policy,
        "topology": args.topology,
        "sourceId": args.source_id,
        "startupTimeoutMs": args.startup_timeout_ms,
        "runTimeoutMs": args.run_timeout_ms,
        "pollIntervalMs": args.poll_ms,
        "directConcurrency": args.direct_concurrency,
    }


def sample_linux_resources(stop, path):
    with path.open("a", encoding="utf-8") as target:
        while not stop.is_set():
            sample = {"observedAt": time.time()}
            try:
                output = subprocess.check_output(
                    ["ps", "-C", "group-warmup-node", "-o", "pid=,%cpu=,rss="],
                    text=True,
                    stderr=subprocess.DEVNULL,
                )
                processes = []
                for line in output.splitlines():
                    fields = line.split()
                    if len(fields) == 3:
                        processes.append({"pid": int(fields[0]), "cpuPercent": float(fields[1]), "rssKb": int(fields[2])})
                sample["processes"] = processes
                sample["processCount"] = len(processes)
                sample["rssKb"] = sum(process["rssKb"] for process in processes)
            except (OSError, subprocess.CalledProcessError, ValueError):
                sample["processes"] = []
                sample["processCount"] = 0
                sample["rssKb"] = 0
            target.write(json.dumps(sample) + "\n")
            target.flush()
            stop.wait(0.2)


def execute(bench, config_path, out, startup_ms, run_ms):
    log_path = out / "controller.log"
    resources_path = out / "resources.jsonl"
    stop = threading.Event()
    sampler = None
    if os.name == "posix":
        sampler = threading.Thread(target=sample_linux_resources, args=(stop, resources_path), daemon=True)
        sampler.start()
    try:
        with log_path.open("w", encoding="utf-8") as log:
            kwargs = {}
            if os.name == "nt":
                kwargs["creationflags"] = subprocess.CREATE_NEW_PROCESS_GROUP
            else:
                kwargs["start_new_session"] = True
            process = subprocess.Popen(
                [str(bench), "--config", str(config_path)],
                stdout=log,
                stderr=subprocess.STDOUT,
                **kwargs,
            )
            try:
                process.wait(timeout=(startup_ms + run_ms) / 1000 + 60)
            except subprocess.TimeoutExpired:
                if os.name == "nt":
                    subprocess.run(["taskkill", "/F", "/T", "/PID", str(process.pid)], check=False)
                else:
                    os.killpg(process.pid, signal.SIGKILL)
                process.wait(timeout=10)
                raise
            if process.returncode != 0:
                raise subprocess.CalledProcessError(process.returncode, [str(bench), "--config", str(config_path)])
    finally:
        stop.set()
        if sampler:
            sampler.join(timeout=3)


def has_port_conflict(out):
    text = ""
    for name in ("controller.log", "nodes.log"):
        path = out / name
        if path.exists():
            text += path.read_text(encoding="utf-8", errors="replace")
    return (
        "address already in use" in text
        or "Only one usage of each socket address" in text
        or "health check timeout" in text
    )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--bench", type=Path, required=True)
    parser.add_argument("--node-binary", type=Path, required=True)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--nodes", type=int, default=10)
    parser.add_argument("--algorithms", default=",".join(ALGORITHMS))
    parser.add_argument("--reps", type=int, default=1)
    parser.add_argument("--loss", default="0")
    parser.add_argument("--loss-model", default="independent", choices=("independent", "burst"))
    parser.add_argument("--burst-length", type=int, default=3)
    parser.add_argument("--latency-ms", type=int, default=0)
    parser.add_argument("--latency-jitter-ms", type=int, default=0)
    parser.add_argument("--failures", default="0")
    parser.add_argument("--failure-at-percent", type=int, default=0)
    parser.add_argument("--failure-policy", default="random", choices=("random", "highest-degree"))
    parser.add_argument("--topology", default="random", choices=("random", "ring", "grid"))
    parser.add_argument("--fanouts", default="2")
    parser.add_argument("--work-items", type=int, default=100)
    parser.add_argument("--seed", type=int, default=42)
    parser.add_argument("--bind-host", default="127.0.0.1")
    parser.add_argument("--base-port", type=int, default=18100)
    parser.add_argument("--port-ceiling", type=int, default=32000)
    parser.add_argument("--round-ms", type=int, default=50)
    parser.add_argument("--http-timeout-ms", type=int, default=1000)
    parser.add_argument("--events-per-client", type=int, default=100)
    parser.add_argument("--index-keys", type=int, default=10000)
    parser.add_argument("--task-samples", type=int, default=1000)
    parser.add_argument("--ttl", type=int, default=20)
    parser.add_argument("--max-attempts", type=int, default=2)
    parser.add_argument("--source-id", default="node-001")
    parser.add_argument("--startup-timeout-ms", type=int, default=10000)
    parser.add_argument("--run-timeout-ms", type=int, default=10000)
    parser.add_argument("--poll-ms", type=int, default=50)
    parser.add_argument("--direct-concurrency", type=int, default=16)
    args = parser.parse_args()
    args.bench = args.bench.resolve()
    args.node_binary = args.node_binary.resolve()
    args.out = args.out.resolve()
    args.out.mkdir(parents=True, exist_ok=True)

    algorithms = values(args.algorithms, str)
    unknown = set(algorithms) - set(ALGORITHMS)
    if unknown:
        raise SystemExit(f"unknown algorithms: {sorted(unknown)}")
    losses = values(args.loss, float)
    failures = values(args.failures, int)
    fanouts = values(args.fanouts, int)

    summary_path = args.out / "series.jsonl"
    run_index = 0
    for rep in range(args.reps):
        ordered = algorithms[rep % len(algorithms):] + algorithms[:rep % len(algorithms)]
        for loss in losses:
            for failed in failures:
                for algorithm in ordered:
                    for fanout in fanouts:
                        if fanout != fanouts[0] and algorithm not in ("gossip-push", "gossip-push-pull"):
                            continue
                        session = session_name(args, algorithm, loss, failed, fanout, rep)
                        out = args.out / session
                        out.mkdir(parents=True, exist_ok=True)
                        result_path = out / "result.json"
                        base_port = args.base_port + run_index * (args.nodes + 10)
                        run_index += 1
                        if base_port + args.nodes - 1 > args.port_ceiling:
                            raise SystemExit("port ceiling exceeded; split the series or choose a lower --base-port")
                        if result_path.exists():
                            print(f"skip {session}", flush=True)
                            continue
                        config = make_config(args, algorithm, loss, failed, fanout, rep, out, base_port)
                        config_path = out / "run.json"
                        config_path.write_text(json.dumps(config, indent=2), encoding="utf-8")
                        started = time.monotonic()
                        for port_attempt in range(2):
                            try:
                                execute(args.bench, config_path, out, args.startup_timeout_ms, args.run_timeout_ms)
                                break
                            except subprocess.CalledProcessError:
                                if port_attempt == 1 or not has_port_conflict(out):
                                    raise
                                base_port += args.nodes + 10
                                if base_port + args.nodes - 1 > args.port_ceiling:
                                    raise
                                config["basePort"] = base_port
                                for name in ("controller.log", "nodes.log"):
                                    path = out / name
                                    if path.exists():
                                        path.replace(out / name.replace(".log", "-attempt1.log"))
                                config_path.write_text(json.dumps(config, indent=2), encoding="utf-8")
                                print(f"retry {session} with basePort={base_port}", flush=True)
                        result = json.loads(result_path.read_text(encoding="utf-8"))
                        summary = {
                            "sessionId": result["sessionId"],
                            "algorithm": algorithm,
                            "nodes": args.nodes,
                            "lossPercent": loss,
                            "failureCount": failed,
                            "fanout": fanout,
                            "rep": rep,
                            "seed": args.seed + rep,
                            "aliveNodes": result["aliveNodes"],
                            "readyAlive": result["readyAlive"],
                            "coverageAlive": result["coverageAlive"],
                            "coverageAll": result["coverageAll"],
                            "t50ReadyNs": result["t50ReadyNs"],
                            "t90ReadyNs": result["t90ReadyNs"],
                            "t100ReadyNs": result["t100ReadyNs"],
                            "timedOut": result["timedOut"],
                            "controlHits": result["controlHits"],
                            "totalSent": result["totalSent"],
                            "totalDropped": result["totalDropped"],
                            "totalSendFailures": result["totalSendFailures"],
                            "totalDuplicates": result["totalDuplicates"],
                            "wallSec": round(time.monotonic() - started, 3),
                            "path": str(result_path),
                        }
                        with summary_path.open("a", encoding="utf-8") as target:
                            target.write(json.dumps(summary) + "\n")
                        print(
                            f"{session}: ready={result['readyAlive']}/{result['aliveNodes']} "
                            f"T100={result['t100ReadyNs'] / 1e6:.2f}ms sent={result['totalSent']}",
                            flush=True,
                        )


if __name__ == "__main__":
    main()
