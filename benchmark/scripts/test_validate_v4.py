import json
import tempfile
import unittest
from pathlib import Path

from validate_v4 import validate_payload


def payload():
    return {
        "manifest": {"protocolVersion": "4"},
        "routes": [{
            "scenario": "steady-p", "route": "p", "valid": True,
            "requestsStarted": 5, "requestsOk": 5, "requestsFailed": 0,
            "p50Ns": 1, "p95Ns": 2, "p99Ns": 3,
            "serverP50Ns": 1, "serverP95Ns": 2, "serverP99Ns": 3,
            "measurementSec": 60, "mirrorRatio": 0,
            "phases": [{"name": "steady", "startSec": 10, "endSec": 70, "requestsStarted": 5}],
            "timeline": [{"sec": 10, "started": 5}],
        }],
    }


class ValidateV4Test(unittest.TestCase):
    def write(self, value):
        handle = tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", suffix=".json", delete=False)
        with handle:
            json.dump(value, handle)
        self.addCleanup(Path(handle.name).unlink)
        return handle.name

    def test_valid_payload(self):
        self.assertEqual(validate_payload(self.write(payload())), [])

    def test_detects_count_and_window_mismatch(self):
        value = payload()
        value["routes"][0]["requestsStarted"] = 6
        errors = validate_payload(self.write(value))
        self.assertTrue(any("started != ok + failed" in error for error in errors))
        self.assertTrue(any("timeline starts" in error for error in errors))


if __name__ == "__main__":
    unittest.main()
