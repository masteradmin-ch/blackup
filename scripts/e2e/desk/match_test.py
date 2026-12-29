import unittest

import match


def layout():
    # GetLayout shape: (id, props, children); root 0
    return (0, {}, [
        (1, {"label": "blackup – Everything is fine", "enabled": False}, []),
        (2, {"type": "separator"}, []),
        (3, {"label": "_Open blackup"}, []),
        (4, {"label": "Pools", "children-display": "submenu"}, [
            (5, {"label": "projects – Up to date"}, []),
            (6, {"label": "gui__e2e – Unknown"}, []),  # dbusmenu escapes a literal "_" as "__"
        ]),
        (7, {"label": "Start blackup", "enabled": False}, []),
        (8, {"label": "Quit"}, []),
    ])


class Flatten(unittest.TestCase):
    def test_order_depth_header_and_separators(self):
        items = match.flatten(layout())
        self.assertEqual([i["label"] for i in items],
                         ["blackup – Everything is fine", "Open blackup", "Pools", "projects – Up to date",
                          "gui_e2e – Unknown", "Start blackup", "Quit"])
        self.assertEqual([i["depth"] for i in items], [1, 1, 1, 2, 2, 1, 1])
        self.assertTrue(items[0]["header"])
        self.assertFalse(any(i["header"] for i in items[1:]))
        self.assertFalse(items[5]["enabled"])

    def test_flatten_skips_invisible(self):
        items = match.flatten((0, {}, [
            (1, {"label": "Open blackup"}, []),
            (2, {"label": "Hidden", "visible": False}, [(3, {"label": "Child"}, [])]),
            (4, {"label": "Shown", "visible": True}, []),
        ]))
        self.assertEqual([i["label"] for i in items], ["Open blackup", "Shown"])

    def test_no_header_when_first_item_enabled(self):
        items = match.flatten((0, {}, [(1, {"label": "Open blackup"}, [])]))
        self.assertFalse(items[0]["header"])


class Norm(unittest.TestCase):
    def test_menu_label_mnemonics(self):
        self.assertEqual(match.menu_label("a__b  _c "), "a_b c")

    def test_norm_keeps_underscores(self):
        self.assertEqual(match.norm(" only_a.txt \n"), "only_a.txt")

    def test_norm_object_replacement_char(self):
        self.assertEqual(match.norm("Restored to ￼"), "Restored to")
        self.assertEqual(match.norm("a￼b"), "a b")


class Matching(unittest.TestCase):
    def test_texts_full_and_contains(self):
        texts = ["Backup", "backup", "Restored to /home/bk/restore/x", "2 of 2 online", "online"]
        self.assertEqual(match.filter_texts(texts, "backup"), ["Backup", "backup"])
        self.assertEqual(match.filter_texts(texts, "online"), ["online"])
        self.assertEqual(match.filter_texts(texts, "Restored to"), [])
        self.assertEqual(match.filter_texts(texts, "Restored to", contains=True), ["Restored to /home/bk/restore/x"])

    def test_pick_full_match_not_prefix(self):
        items = [{"label": "Acknowledge all"}, {"label": "Acknowledge"}]
        self.assertEqual(match.pick(items, "acknowledge")["label"], "Acknowledge")
        with self.assertRaises(match.NotFound):
            match.pick([{"label": "Acknowledge all"}], "Acknowledge")

    def test_closest_candidates(self):
        with self.assertRaises(match.NotFound) as cm:
            match.pick([{"label": "Open blackup"}, {"label": "Quit"}, {"label": "Pools"}], "Open blackups?x")
        self.assertEqual(cm.exception.candidates[0], "Open blackup")

    def test_closest_case_insensitive(self):
        self.assertEqual(match.closest(["Open blackup", "Quit"], "open BLACKUP", n=1), ["Open blackup"])
        self.assertEqual(match.closest(["Open blackup", "Quit"], "QUIT", n=1), ["Quit"])

    def test_closest_falls_back_to_first_labels(self):
        self.assertEqual(match.closest(["a", "b"], "zzzzzz", n=1), ["a"])


if __name__ == "__main__":
    unittest.main()
