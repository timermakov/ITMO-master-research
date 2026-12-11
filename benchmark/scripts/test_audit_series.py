import json
import tempfile
import unittest
from pathlib import Path

from audit_series import audit


class AuditSeriesTest(unittest.TestCase):
    def test_normalizes_image_order_and_classifies_dirty_files(self):
        with tempfile.TemporaryDirectory() as base:
            for index, images in enumerate((["a", "b"], ["b", "a"])):
                directory = Path(base, str(index))
                directory.mkdir()
                payload = {"manifest": {
                    "gitCommit": "abc", "dockerImages": images,
                    "gitStatus": "M internal/routes/workers_test.go" if index == 0 else "M internal/routes/workers.go",
                }}
                directory.joinpath("routes.json").write_text(json.dumps(payload), encoding="utf-8")
            result = audit(base)
            self.assertEqual(result["normalizedImageSets"], 1)
            self.assertEqual(result["files"], 2)
            self.assertEqual(len(result["productionDirtyStatusCounts"]), 1)


if __name__ == "__main__":
    unittest.main()
