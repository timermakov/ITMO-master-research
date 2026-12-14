import hashlib
import json
import unittest

from analyze_l1_mvp import aggregate, bootstrap_mean_ci, validate_raw, validate_run


def valid_run():
    return {
        "protocol": "l1-mvp-1", "valid": True, "gitDirty": False,
        "workItems": 2, "traceSha256": "abc", "runId": "run-1",
        "work": {"required": 2, "completed": 2, "ready": True},
        "l1": {"entries": 2},
        "primary": {"requests": 2, "ok": 2, "failed": 0, "p50Ms": 1, "p95Ms": 2, "p99Ms": 3},
        "warmProbe": {"failed": 0, "requests": 1},
    }


class AnalyzeL1MVPTest(unittest.TestCase):
    def test_valid_run_and_trace_hash(self):
        self.assertEqual(validate_run(valid_run(), "abc"), [])
        self.assertIn("trace_hash", validate_run(valid_run(), "other"))

    def test_duplicate_or_incomplete_work_is_rejected(self):
        data = valid_run()
        data["work"]["completed"] = 1
        self.assertIn("work_set", validate_run(data))

    def test_aggregate_keeps_range_and_mean_ci(self):
        row = {"rps": 50, "mode": "control", "readyMs": 2000, "offeredRps": 50, "p50Ms": 2, "p95Ms": 4, "p99Ms": 5, "errorShare": 0, "warmProbeP99Ms": 1, "coldBuildP50Ms": 2, "sloFailed": False}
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
            {"phase": "primary", "inMeasurement": True, "code": 200, "startedAt": "a", "completedAt": "b", "latencyNs": 1_000_000},
            {"phase": "primary", "inMeasurement": True, "code": 200, "startedAt": "b", "completedAt": "c", "latencyNs": 2_000_000},
            {"phase": "warm_probe", "startedAt": "c", "completedAt": "d", "latencyNs": 500_000},
        ]
        raw = json.dumps({"runId": "run-1", "records": records}).encode()
        data["requestsSha256"] = hashlib.sha256(raw).hexdigest()
        errors, latencies, count = validate_raw(data, raw)
        self.assertEqual(errors, [])
        self.assertEqual(latencies, [1, 2])
        self.assertEqual(count, 3)
        data["requestsSha256"] = "bad"
        self.assertIn("raw_hash", validate_raw(data, raw)[0])


if __name__ == "__main__":
    unittest.main()
