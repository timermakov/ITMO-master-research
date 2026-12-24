import unittest
from types import SimpleNamespace

from analyze_group_warmup import bootstrap_ci, validate
from run_group_warmup_study import make_config


class GroupWarmupAnalysisTest(unittest.TestCase):
    def test_bootstrap_ci_is_reproducible(self):
        self.assertEqual(bootstrap_ci([1, 2, 3, 4]), bootstrap_ci([1, 2, 3, 4]))

    def test_validate_rejects_ready_node_without_cache_hit(self):
        result = {
            "config": {"nodeCount": 1, "failureCount": 0, "workItems": 1},
            "aliveNodes": 1,
            "readyAlive": 1,
            "controlHits": 1,
            "t100ReadyNs": 10,
            "nodes": [{
                "id": "node-001", "alive": True, "ready": True,
                "required": 1, "completed": 1, "indexCold": False,
                "controlChecked": True, "controlCacheHit": False,
                "readyLatencyNs": 10,
            }],
        }
        failures = validate(result)
        self.assertTrue(any("controlHits" in failure for failure in failures))
        self.assertTrue(any("cache hit" in failure for failure in failures))

    def test_make_config_uses_allocated_port_range(self):
        args = SimpleNamespace(
            node_binary=SimpleNamespace(resolve=lambda: "node"),
            seed=42, nodes=10, bind_host="127.0.0.1", round_ms=50,
            loss_model="independent", burst_length=3, latency_ms=0, latency_jitter_ms=0,
            failure_at_percent=0, failure_policy="random", topology="random",
            http_timeout_ms=1000, events_per_client=100, index_keys=10000,
            work_items=100, task_samples=1000, ttl=20, max_attempts=2,
            source_id="node-001", startup_timeout_ms=10000,
            run_timeout_ms=10000, poll_ms=50, direct_concurrency=16,
        )
        out = SimpleNamespace(resolve=lambda: "out")
        config = make_config(args, "singlecast", 0, 0, 2, 0, out, 19000)
        self.assertEqual(config["basePort"], 19000)
        self.assertEqual(config["randomSeed"], 42)
        self.assertEqual(config["reportSeed"], 42)


if __name__ == "__main__":
    unittest.main()
