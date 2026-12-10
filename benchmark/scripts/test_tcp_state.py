import unittest

from tcp_state import parse_netstat


class TcpStateTest(unittest.TestCase):
    def test_counts_time_wait_by_remote_port(self):
        output = """
Active Connections
  Proto  Local Address          Foreign Address        State           PID
  TCP    127.0.0.1:51000        127.0.0.1:8080         TIME_WAIT       100
  TCP    127.0.0.1:51001        127.0.0.1:8080         TIME_WAIT       100
  TCP    127.0.0.1:51002        127.0.0.1:8090         TIME_WAIT       100
  TCP    127.0.0.1:51003        127.0.0.1:8080         ESTABLISHED     100
  TCP    [::1]:51004             [::1]:8081             TIME_WAIT       100
  UDP    0.0.0.0:50000          *:*                                    100
"""
        self.assertEqual(parse_netstat(output), {
            "timeWait": 4,
            "timeWaitByRemotePort": {"8080": 2, "8081": 1, "8090": 1},
        })

    def test_ignores_malformed_lines(self):
        self.assertEqual(parse_netstat("TCP invalid\nnot netstat"), {
            "timeWait": 0,
            "timeWaitByRemotePort": {},
        })


if __name__ == "__main__":
    unittest.main()
