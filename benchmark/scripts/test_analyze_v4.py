import json
import tempfile
import unittest
from pathlib import Path

from analyze_v4 import aggregate, load_runs, mark_shared_environment_issues, paired_deltas


def run(route, p99=1_000_000, server_p99=500_000, valid=True):
    return {
        "path": f"pilot/r1-rps400-c4-steady-{route}-ratio0",
        "group": "pilot", "rep": 1, "scenario": f"steady-{route}",
        "route": route, "rps": 400, "clients": 4, "ratio": 0,
        "valid": valid, "environmentIssue": False,
        "offeredRps": 400, "errorShare": 0, "p50Ns": 500_000,
        "p95Ns": 800_000, "p99Ns": p99, "serverP50Ns": 400_000,
        "serverP99Ns": server_p99, "tReadyMs": 0, "shadowFidelity": 0,
    }


class AnalyzeV4Test(unittest.TestCase):
    def test_shared_environment_issue_excludes_whole_control_group(self):
        runs = [run(route, p99=2_000_000_000) for route in "dpc"]
        runs[0]["serverP99Ns"] = 100_000_000
        excluded = mark_shared_environment_issues(runs)
        self.assertEqual(len(excluded), 3)
        self.assertTrue(all(item["environmentIssue"] for item in runs))
        self.assertEqual(aggregate(runs)[0]["validRuns"], 0)

    def test_route_specific_degradation_is_not_environment_issue(self):
        runs = [run("d"), run("p"), run("c", p99=2_000_000_000)]
        excluded = mark_shared_environment_issues(runs)
        self.assertEqual(excluded, [])
        deltas = paired_deltas(runs)
        self.assertEqual(len(deltas["deltas"]), 1)
        self.assertEqual(deltas["deltas"][0]["p99DeltaNs"], 1_999_000_000)

    def test_paired_deltas_include_nonzero_mirror_ratio(self):
        runs = [run("p"), run("c")]
        for item in runs:
            item["ratio"] = 1.0
        deltas = paired_deltas(runs)
        self.assertEqual(len(deltas["deltas"]), 1)
        self.assertEqual(deltas["deltas"][0]["ratio"], 1.0)

    def test_load_runs_sorts_by_start_time(self):
        with tempfile.TemporaryDirectory() as base:
            for name, started in [("late", "2026-12-10T02:00:00Z"), ("early", "2026-12-10T01:00:00Z")]:
                directory = Path(base, name)
                directory.mkdir()
                payload = {
                    "manifest": {"startedAt": started, "rps": 50, "clients": 1},
                    "routes": [{"scenario": "steady-p", "route": "p", "valid": True}],
                }
                directory.joinpath("routes.json").write_text(json.dumps(payload), encoding="utf-8")
            runs = load_runs(base)
            self.assertEqual([run["startedAt"] for run in runs], ["2026-12-10T01:00:00Z", "2026-12-10T02:00:00Z"])
            self.assertTrue(all(len(run["sha256"]) == 64 for run in runs))


if __name__ == "__main__":
    unittest.main()
