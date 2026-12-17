#!/usr/bin/env python3
import argparse
import os
from pathlib import Path

from run_l1_study import command, configure_k, run_series, wait_http, write_manifest


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", required=True)
    parser.add_argument("--cpus", default="1,2,4")
    parser.add_argument("--rps", default="1000,2000")
    parser.add_argument("--seeds", default="42,43,44")
    parser.add_argument("--reps", type=int, default=3)
    parser.add_argument("--hold", type=float, default=10)
    parser.add_argument("--independent-clients", action="store_true")
    parser.add_argument("--interleave", action="store_true", help="alternate CPU configurations between repetitions")
    args = parser.parse_args()
    out = Path(args.out).resolve()
    worker_procs = os.environ.get("DWSS_L1_WORKER_GOMAXPROCS")
    if args.independent_clients and not worker_procs:
        raise SystemExit("DWSS_L1_WORKER_GOMAXPROCS is required with --independent-clients")
    os.environ["DWSS_ACTIVE_CPUS"] = "1.0"
    os.environ["DWSS_ACTIVE_GOMAXPROCS"] = "1"
    os.environ["DWSS_WARMUP_CPUS"] = "1.0"
    os.environ["DWSS_WARMUP_GOMAXPROCS"] = "1"
    if args.independent_clients:
        os.environ["DWSS_L1_INDEPENDENT_CLIENTS"] = "1"
    cpus = [int(value) for value in args.cpus.split(",")]
    seeds = [int(value) for value in args.seeds.split(",")]
    rps_grid = [int(value) for value in args.rps.split(",")]
    if any(value < 1 for value in cpus + seeds + rps_grid) or args.reps < 1 or args.hold <= 0:
        raise SystemExit("CPU, seeds, RPS, reps and hold must be positive")
    write_manifest(out, {
        "stage": "proxy-cpu",
        "K": 20000,
        "N": 10000,
        "M": 1000,
        "RPS": rps_grid,
        "proxyCPUs": cpus,
        "seeds": seeds,
        "reps": args.reps,
        "holdSec": args.hold,
        "independentClients": args.independent_clients,
        "interleaved": args.interleave,
        "workerGOMAXPROCS": worker_procs if args.independent_clients else None,
    })
    def execute_cpu(cpu, reps, round_index=None):
        os.environ["DWSS_PROXY_CPUS"] = f"{cpu}.0"
        os.environ["DWSS_PROXY_GOMAXPROCS"] = str(cpu)
        configure_k(20000, out)
        suffix = f"-round{round_index}" if round_index is not None else ""
        command(
            ["docker", "compose", "-f", "deploy/docker-compose.yml", "--env-file", ".env.local",
             "restart", "loaded-service-active", "loaded-service-warmup"],
            os.environ.copy(), out / f"service-restart-c{cpu}{suffix}.log",
        )
        wait_http(os.environ.get("DWSS_BENCH_ACTIVE_URL", "http://127.0.0.1:8080"))
        wait_http(os.environ.get("DWSS_BENCH_WARMUP_URL", "http://127.0.0.1:8081"))
        wait_http(os.environ.get("DWSS_BENCH_PROXY_URL", "http://127.0.0.1:8090"))
        wait_http(os.environ.get("DWSS_BENCH_COORD_URL", "http://127.0.0.1:8091"))
        name = f"proxy-cpu/c{cpu}" if round_index is None else f"proxy-cpu/round{round_index}/c{cpu}"
        run_series(
            out, name, 20000, 10000, 1000, rps_grid,
            "p", seeds, reps, args.hold, max_ready=120,
        )

    if args.interleave:
        for round_index in range(1, args.reps + 1):
            for cpu in cpus:
                execute_cpu(cpu, 1, round_index)
    else:
        for cpu in cpus:
            execute_cpu(cpu, args.reps)


if __name__ == "__main__":
    main()
