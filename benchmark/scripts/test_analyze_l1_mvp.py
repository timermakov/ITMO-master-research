import unittest

from analyze_l1_mvp import aggregate, validate_run


def valid_run():
    return {
        "protocol": "l1-mvp-1", "valid": True, "gitDirty": False,
        "workItems": 2, "traceSha256": "abc",
        "work": {"required": 2, "completed": 2, "ready": True},
        "l1": {"entries": 2},
        "primary": {"requests": 2, "ok": 2, "failed": 0, "p50Ms": 1, "p95Ms": 2, "p99Ms": 3},
        "warmProbe": {"failed": 0},
    }


class AnalyzeL1MVPTest(unittest.TestCase):
    def test_valid_run_and_trace_hash(self):
        self.assertEqual(validate_run(valid_run(), "abc"), [])
        self.assertIn("trace_hash", validate_run(valid_run(), "other"))

    def test_duplicate_or_incomplete_work_is_rejected(self):
        data = valid_run()
        data["work"]["completed"] = 1
        self.assertIn("work_set", validate_run(data))

    def test_aggregate_keeps_range(self):
        row = {"rps": 50, "mode": "control", "readyMs": 2000, "offeredRps": 50, "p99Ms": 5, "errorShare": 0, "warmProbeP99Ms": 1, "coldBuildP50Ms": 2, "sloFailed": False}
        other = dict(row, readyMs=3000, p99Ms=15)
        result = aggregate([row, other])[0]
        self.assertEqual(result["readyMsMedian"], 2500)
        self.assertEqual(result["p99MsMin"], 5)
        self.assertEqual(result["p99MsMax"], 15)


if __name__ == "__main__":
    unittest.main()
