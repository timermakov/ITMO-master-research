import tempfile
import unittest
from pathlib import Path

from figures_v4 import plot_warmup


def run(route, ramp="steps"):
    return {
        "group": f"warmup-{ramp}", "route": route, "valid": True,
        "tReadyMs": 30000, "environmentIssue": False,
    }


class FiguresV4Test(unittest.TestCase):
    def test_warmup_waits_for_both_routes(self):
        with tempfile.TemporaryDirectory() as base:
            output = Path(base, "warmup.png")
            plot_warmup([run("p")], str(output))
            self.assertFalse(output.exists())
            plot_warmup([run("p"), run("c")], str(output))
            self.assertTrue(output.exists())


if __name__ == "__main__":
    unittest.main()
