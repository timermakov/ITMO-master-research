import unittest

from capacity_stop import slo_failed


class CapacityStopTest(unittest.TestCase):
    def test_slo_thresholds_and_offered_rate(self):
        healthy = {"valid": True, "errorShare": 0.01, "p99Ns": 10_000_000, "offeredRps": 400}
        self.assertFalse(slo_failed(healthy, 400))
        self.assertTrue(slo_failed({**healthy, "errorShare": 0.05}, 400))
        self.assertTrue(slo_failed({**healthy, "p99Ns": 50_000_000}, 400))
        self.assertTrue(slo_failed({**healthy, "offeredRps": 379}, 400))
        self.assertTrue(slo_failed({**healthy, "valid": False}, 400))


if __name__ == "__main__":
    unittest.main()
