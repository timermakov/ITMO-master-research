import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import matplotlib.pyplot as plt

from figures_v4 import plot_route_grid, plot_warmup, warmup_groups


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

    def test_capacity_lower_panel_shows_offered_rps(self):
        value = {
            "group": "capacity", "route": "p", "ratio": 1.0, "valid": True,
            "environmentIssue": False, "rps": 500, "p99Ns": 100_000_000,
            "offeredRps": 350.0, "errorShare": 0.0,
        }
        with tempfile.TemporaryDirectory() as base, patch("figures_v4.plt.close"):
            plot_route_grid([value], str(Path(base, "capacity.png")), "Capacity", show_offered=True)
            figure = plt.gcf()
            self.assertEqual(figure.axes[1].get_ylabel(), "Фактический RPS")
            self.assertEqual(list(figure.axes[1].lines[0].get_ydata()), [350.0])
            plt.close(figure)


if __name__ == "__main__":
    unittest.main()
