import unittest

from keys import keysym  # pure, no X libraries: runs everywhere (CI too)


class KeysymTest(unittest.TestCase):
    def test_ascii_is_code_point(self):
        for ch, want in (("a", 0x61), ("A", 0x41), ("2", 0x32), ("/", 0x2f), (" ", 0x20)):
            self.assertEqual(keysym(ch), want, ch)

    def test_at_sign_has_a_keysym(self):
        # "@" was looked up by name and yielded NoSymbol: typed "bk@hub" as "bkhub"
        self.assertEqual(keysym("@"), 0x40)

    def test_newline_is_return(self):
        self.assertEqual(keysym("\n"), 0xff0d)

    def test_latin1_and_unicode(self):
        self.assertEqual(keysym("ä"), 0xe4)
        self.assertEqual(keysym("…"), 0x1002026)


if __name__ == "__main__":
    unittest.main()
