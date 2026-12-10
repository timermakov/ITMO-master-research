import hashlib
import json
import tempfile
import unittest
from pathlib import Path

from verify_hashes import verify


class VerifyHashesTest(unittest.TestCase):
    def test_detects_changed_source(self):
        with tempfile.TemporaryDirectory() as base:
            run_dir = Path(base, "run")
            run_dir.mkdir()
            source = run_dir / "routes.json"
            source.write_text("{}", encoding="utf-8")
            digest = hashlib.sha256(source.read_bytes()).hexdigest()
            analysis = Path(base, "analysis")
            analysis.mkdir()
            analysis.joinpath("summary.json").write_text(json.dumps({
                "runs": [{"path": "run", "sha256": digest}],
            }), encoding="utf-8")
            self.assertEqual(verify(base)["mismatches"], [])
            source.write_text('{"changed":true}', encoding="utf-8")
            self.assertEqual(len(verify(base)["mismatches"]), 1)


if __name__ == "__main__":
    unittest.main()
