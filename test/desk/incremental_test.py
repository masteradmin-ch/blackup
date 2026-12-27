import unittest

from incremental import Incremental


class IncrementalTest(unittest.TestCase):
    def test_skip_after_failure(self):
        inc = Incremental()
        self.assertIsNone(inc.skip_reason("test_stage1"))
        inc.failed("test_stage1", "test_02_daemon_stopped_from_cli")
        inc.failed("test_stage1", "test_03_start_daemon_from_tray")
        self.assertEqual(inc.skip_reason("test_stage1"), "previous step failed: test_02_daemon_stopped_from_cli")
        self.assertIsNone(inc.skip_reason("test_hub_network"))


if __name__ == "__main__":
    unittest.main()
