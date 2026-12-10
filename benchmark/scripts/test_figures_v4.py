import tempfile
import unittest
from pathlib import Path

from figures_v4 import plot_warmup, warmup_groups


def run(route, ramp="steps", clients=4, ready_ms=30000):
    return {
        "group": f"warmup-{ramp}", "route": route, "valid": True,
        "clients": clients, "tReadyMs": ready_ms, "environmentIssue": False,
    }


class FiguresV4Test(unittest.TestCase):
    def test_warmup_waits_for_both_routes(self):
        with tempfile.TemporaryDirectory() as base:
            output = Path(base, "warmup.png")
            plot_warmup([run("p")], str(output))
            self.assertFalse(output.exists())
            plot_warmup([run("p"), run("c")], str(output))
            self.assertTrue(output.exists())

    def test_warmup_range_uses_four_clients_only(self):
        groups = warmup_groups([
            run("p", ramp="fixed", clients=1, ready_ms=20000),
            run("p", ramp="fixed", clients=4, ready_ms=10000),
            run("c", ramp="fixed", clients=4, ready_ms=10000),
        ])
        self.assertEqual(groups["fixed"]["p"], [10.0])
        self.assertEqual(groups["fixed"]["c"], [10.0])


if __name__ == "__main__":
    unittest.main()
