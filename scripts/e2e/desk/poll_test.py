import unittest

import poll


class FakeClock:
    def __init__(self):
        self.t = 0.0

    def now(self):
        return self.t

    def sleep(self, s):
        self.t += s


class Until(unittest.TestCase):
    def test_returns_first_truthy_value(self):
        c = FakeClock()
        vals = iter([None, 0, "", "x"])
        self.assertEqual(poll.until(lambda: next(vals), 5, "x", clock=c.now, sleep=c.sleep), "x")

    def test_lookup_error_is_not_yet(self):
        c = FakeClock()
        calls = {"n": 0}

        def fn():
            calls["n"] += 1
            if calls["n"] < 3:
                raise LookupError("no element")
            return 7
        self.assertEqual(poll.until(fn, 5, "element", clock=c.now, sleep=c.sleep), 7)

    def test_timeout_names_what_and_last_value(self):
        c = FakeClock()
        with self.assertRaises(poll.Timeout) as cm:
            poll.until(lambda: [], 2, "two members", interval=0.5, clock=c.now, sleep=c.sleep)
        self.assertEqual(str(cm.exception), "timed out after 2s waiting for two members; last: []")
        self.assertLessEqual(c.t, 2.5)

    def test_other_exceptions_propagate(self):
        with self.assertRaises(ZeroDivisionError):
            poll.until(lambda: 1 / 0, 5, "x")


if __name__ == "__main__":
    unittest.main()
