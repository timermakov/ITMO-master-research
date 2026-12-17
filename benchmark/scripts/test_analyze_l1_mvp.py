import hashlib
import json
import tempfile
import unittest
from pathlib import Path

from analyze_l1_mvp import aggregate, bootstrap_mean_ci, load_rows, validate_raw, validate_run, validate_states


def valid_run():
    return {
        "protocol": "l1-mvp-2", "valid": True, "gitDirty": False,
        "workItems": 2, "traceSha256": "abc", "runId": "run-1",
        "work": {"required": 2, "completed": 2, "ready": True, "readyAt": "2026-01-01T00:00:01Z"},
        "l1": {"entries": 2, "builds": 2},
        "primary": {"requests": 2, "ok": 2, "failed": 0, "p50Ms": 1, "p95Ms": 2, "p99Ms": 3, "cacheHits": 1, "cacheMisses": 1, "cacheUnknown": 0},
        "warmProbe": {"failed": 0, "requests": 1, "cacheHits": 1},
    }


class AnalyzeL1MVPTest(unittest.TestCase):
    def test_valid_run_and_trace_hash(self):
        self.assertEqual(validate_run(valid_run(), "abc"), [])
        self.assertIn("trace_hash", validate_run(valid_run(), "other"))

    def test_duplicate_or_incomplete_work_is_rejected(self):
        data = valid_run()
        data["work"]["completed"] = 1
        self.assertIn("work_set", validate_run(data))

    def test_slo_timeout_is_a_valid_failed_experiment(self):
        data = valid_run()
        data["valid"] = False
        data["message"] = "work set was not ready before timeout"
        data["work"] = {"required": 2, "completed": 1, "ready": False}
        data["l1"] = {"entries": 1, "builds": 1}
        data["warmProbe"] = {"failed": 0, "requests": 0, "cacheHits": 0}
        self.assertEqual(validate_run(data), [])

    def test_invalid_mirror_ratio_is_rejected(self):
        data = valid_run()
        data["mirrorRatio"] = 1.5
        self.assertIn("mirror_ratio", validate_run(data))

    def test_active_count_must_match_instance_ids(self):
        data = valid_run()
        data["activeInstanceIds"] = ["active-1", "active-2"]
        data["activeCount"] = 1
        self.assertIn("active_instances", validate_run(data))

    def test_aggregate_keeps_range_and_mean_ci(self):
        row = {"rps": 50, "mode": "control", "readyMs": 2000, "offeredRps": 50, "p50Ms": 2, "p95Ms": 4, "p99Ms": 5, "errorShare": 0, "warmProbeP99Ms": 1, "coldBuildP50Ms": 2, "steadyP50Ms": 1, "steadyP95Ms": 2, "steadyP99Ms": 3, "sloFailed": False}
        other = dict(row, readyMs=3000, p99Ms=15)
        result = aggregate([row, other])[0]
        self.assertEqual(result["readyMsMedian"], 2500)
        self.assertEqual(result["p99MsMin"], 5)
        self.assertEqual(result["p99MsMax"], 15)
        self.assertEqual(result["p99MsMean"], 10)
        self.assertEqual(result["p99MsCI95"], [5, 15])

    def test_bootstrap_mean_ci(self):
        low, high = bootstrap_mean_ci([1, 2, 3], iterations=100)
        self.assertTrue(1 <= low <= high <= 3)
        self.assertEqual(bootstrap_mean_ci([1], iterations=100), [None, None])

    def test_raw_validation_and_latency_extraction(self):
        data = valid_run()
        records = [
            {"phase": "primary", "inMeasurement": True, "code": 200, "startedAt": "a", "completedAt": "b", "latencyNs": 1_000_000, "bodyAvailable": True, "cacheHit": True},
            {"phase": "primary", "inMeasurement": True, "code": 200, "startedAt": "b", "completedAt": "c", "latencyNs": 2_000_000, "bodyAvailable": True, "cacheHit": False},
            {"phase": "warm_probe", "startedAt": "c", "completedAt": "d", "latencyNs": 500_000},
        ]
        raw = json.dumps({"runId": "run-1", "records": records}).encode()
        data["requestsSha256"] = hashlib.sha256(raw).hexdigest()
        errors, latencies, count, steady_latencies = validate_raw(data, raw)
        self.assertEqual(errors, [])
        self.assertEqual(latencies, [1, 2])
        self.assertEqual(count, 3)
        self.assertEqual(steady_latencies, [])
        data["requestsSha256"] = "bad"
        self.assertIn("raw_hash", validate_raw(data, raw)[0])

    def test_state_validation(self):
        data = valid_run()
        data["statesSha256"] = ""
        records = [
            {"elapsedNs": 0, "state": {"work": {"ready": False}}},
            {"elapsedNs": 100, "state": {"work": {"ready": True}}},
        ]
        raw = json.dumps({"runId": "run-1", "records": records}).encode()
        data["statesSha256"] = hashlib.sha256(raw).hexdigest()
        errors, got = validate_states(data, raw)
        self.assertEqual(errors, [])
        self.assertEqual(len(got), 2)
        data["statesSha256"] = "bad"
        self.assertIn("states_hash", validate_states(data, raw)[0])

    def test_load_rows_skips_worker_result_files(self):
        with tempfile.TemporaryDirectory() as tmp:
            base = Path(tmp)
            (base / "rps1000").mkdir()
            data = valid_run()
            data.update({
                "rps": 1000, "mode": "c", "readyMs": 100, "trafficReady": True,
                "gitCommit": "test", "holdSec": 0, "mirrorRatio": 1, "activeCount": 1,
            })
            data["primary"].update({"offeredRps": 1000, "errorShare": 0, "cacheHitShare": .5})
            data["warmProbe"]["p99Ms"] = 1
            data["l1"].update({"hits": 1, "misses": 1})
            (base / "rps1000/r1-c.json").write_text(json.dumps(data), encoding="utf-8")
            (base / "rps1000/r1-c.worker-1.json").write_text(json.dumps({"results": []}), encoding="utf-8")
            rows, failures = load_rows(base)
            self.assertEqual(len(rows), 1)
            self.assertEqual(failures, {})


if __name__ == "__main__":
    unittest.main()
