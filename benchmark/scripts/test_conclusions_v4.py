import unittest

from conclusions_v4 import find_knees, high_variance


def point(rps, error=0, p99=1_000_000, offered=None, valid=2):
    return {
        "group": "capacity", "scenario": "steady-c", "clients": 4, "ratio": 1.0,
        "rps": rps, "validRuns": valid, "errorShareMedian": error,
        "p99NsMedian": p99, "offeredRpsMedian": rps if offered is None else offered,
    }


class ConclusionsV4Test(unittest.TestCase):
    def test_knee_uses_first_valid_slo_failure(self):
        aggregates = [point(100), point(200, error=0.06), point(400)]
        knees = find_knees(aggregates)
        self.assertEqual(knees[0]["firstSloFailureRps"], 200)

    def test_single_run_does_not_confirm_knee(self):
        aggregates = [point(100), point(200, error=0.06, valid=1)]
        self.assertIsNone(find_knees(aggregates)[0]["firstSloFailureRps"])

    def test_low_offered_rate_is_slo_failure(self):
        aggregates = [point(100), point(200, offered=180)]
        self.assertEqual(find_knees(aggregates)[0]["firstSloFailureRps"], 200)

    def test_high_variance_marks_points_for_five_reps(self):
        runs = [
            {"group": "steady", "scenario": "steady-c", "rps": 200, "clients": 4, "ratio": 1.0, "p99Ns": 10_000_000},
            {"group": "steady", "scenario": "steady-c", "rps": 200, "clients": 4, "ratio": 1.0, "p99Ns": 130_000_000},
        ]
        result = high_variance(runs)
        self.assertEqual(len(result), 1)
        self.assertEqual(result[0]["suggestedReps"], 5)


if __name__ == "__main__":
    unittest.main()
