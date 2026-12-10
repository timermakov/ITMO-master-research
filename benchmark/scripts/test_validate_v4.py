import json
import tempfile
import unittest
from pathlib import Path

from validate_v4 import validate_capacity_paths, validate_payload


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

    def test_rejects_local_tcp_port_exhaustion(self):
        value = payload()
        value["routes"][0].update({
            "requestsOk": 4,
            "requestsFailed": 1,
            "errorBreakdown": {"transport": 1},
            "errorExamples": {"transport": "connectex: Only one usage of each socket address is normally permitted."},
        })
        errors = validate_payload(self.write(value))
        self.assertIn("steady-p: local TCP port exhaustion", errors)


if __name__ == "__main__":
    unittest.main()

class ValidateWarmupV4Test(unittest.TestCase):
    def test_valid_warmup_payload(self):
        value = payload()
        value["manifest"]["readyAfter"] = 100
        value["routes"][0].update({
            "scenario": "route-p", "measurementSec": 20.0, "tReadyMs": 20000,
            "tFirstNs": 500000, "shadowCountAtProbe": 100,
            "shadowExpected": 100.0, "shadowFidelity": 1.0,
            "phases": [{"name": "measurement", "startSec": 0, "endSec": 20, "requestsStarted": 5}],
            "timeline": [{"sec": 0, "started": 5}],
        })
        handle = tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", suffix=".json", delete=False)
        with handle:
            json.dump(value, handle)
        self.addCleanup(Path(handle.name).unlink)
        self.assertEqual(validate_payload(handle.name), [])

class ValidateCapacityGridTest(unittest.TestCase):
    def test_requires_all_routes_and_direct_control(self):
        paths = [
            "capacity/r1-rps400-c4-steady-d-ratio0/routes.json",
            "capacity/r1-rps400-c4-steady-p-ratio0/routes.json",
            "capacity/r1-rps400-c4-steady-c-ratio0/routes.json",
            "capacity/r1-rps400-c4-steady-p-ratio1.0/routes.json",
            "capacity/r1-rps400-c4-steady-c-ratio1.0/routes.json",
        ]
        self.assertEqual(validate_capacity_paths(paths), [])
        errors = validate_capacity_paths(paths[1:])
        self.assertTrue(errors)

class ValidateWarmupBoundaryTest(unittest.TestCase):
    def test_ready_boundary_late_start_is_limited(self):
        value = payload()
        value["manifest"]["readyAfter"] = 100
        value["routes"][0].update({
            "scenario": "route-p", "measurementSec": 20.0, "tReadyMs": 20000,
            "tFirstNs": 500000, "shadowCountAtProbe": 100,
            "shadowExpected": 100.0, "shadowFidelity": 1.0,
            "phases": [{"name": "measurement", "startSec": 0, "endSec": 20, "requestsStarted": 5}],
        })
        handle = tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", suffix=".json", delete=False)
        with handle:
            json.dump(value, handle)
        self.addCleanup(Path(handle.name).unlink)
        value["routes"][0]["timeline"] = [{"sec": 0, "started": 7}]
        with open(handle.name, "w", encoding="utf-8") as target:
            json.dump(value, target)
        self.assertEqual(validate_payload(handle.name), [])
        value["routes"][0]["timeline"] = [{"sec": 0, "started": 8}]
        with open(handle.name, "w", encoding="utf-8") as target:
            json.dump(value, target)
        self.assertTrue(validate_payload(handle.name))
