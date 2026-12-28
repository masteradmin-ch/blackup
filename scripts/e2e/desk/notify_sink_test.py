import json
import unittest

import notify_sink


class Record(unittest.TestCase):
    def test_record_fields_and_urgency(self):
        line = notify_sink.record("blackup", "blackup: conflict in hn", "both.txt was changed on two devices",
                                  {"urgency": 2}, now="2026-10-14T10:00:00Z")
        self.assertEqual(json.loads(line), {"at": "2026-10-14T10:00:00Z", "app": "blackup",
                                            "summary": "blackup: conflict in hn",
                                            "body": "both.txt was changed on two devices", "urgency": 2})

    def test_missing_urgency_is_null(self):
        self.assertIsNone(json.loads(notify_sink.record("a", "s", "b", {}, now="t"))["urgency"])


if __name__ == "__main__":
    unittest.main()
