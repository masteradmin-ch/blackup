import io
import itertools
import json
import struct
import time
import unittest
import zlib
from contextlib import redirect_stdout
from types import SimpleNamespace
from unittest import mock

import desk
import match
import poll


def run_cmd(argv, impl):
    buf = io.StringIO()
    with redirect_stdout(buf):
        code = desk.main(argv, commands={"x": impl})
    return code, json.loads(buf.getvalue())


def raiser(exc):
    def impl(args):
        raise exc
    return impl


class Envelope(unittest.TestCase):
    def test_ok(self):
        self.assertEqual(run_cmd(["x", "a"], lambda args: args.rest), (0, {"ok": True, "result": ["a"]}))

    def test_not_found_carries_candidates(self):
        code, out = run_cmd(["x"], raiser(match.NotFound("Save", ["Save ignore list", "Save"])))
        self.assertEqual((code, out["error"], out["candidates"]), (1, "not_found", ["Save ignore list", "Save"]))

    def test_error_kinds(self):
        for exc, kind in ((poll.Timeout("timed out after 3s waiting for x; last: None"), "timeout"),
                          (desk.Disabled("Start blackup"), "disabled"),
                          (desk.NoAction("text"), "no_action"),
                          (LookupError("blackup tray icon not registered"), "not_found"),
                          (RuntimeError("boom"), "internal")):
            code, out = run_cmd(["x"], raiser(exc))
            self.assertEqual((code, out["error"]), (1, kind), exc)

    def test_unknown_command_is_usage(self):
        buf = io.StringIO()
        with redirect_stdout(buf):
            code = desk.main(["nope"], commands={})
        self.assertEqual((code, json.loads(buf.getvalue())["error"]), (2, "usage"))

    def test_options(self):
        a = desk.parse(["texts", "Restored to", "--contains", "--timeout", "4"])
        self.assertEqual((a.cmd, a.rest, a.contains, a.timeout, a.nth), ("texts", ["Restored to"], True, 4.0, 0))

    def test_options_before_the_positionals(self):
        a = desk.parse(["click", "--nth", "2", "button", "Open|Select"])
        self.assertEqual((a.cmd, a.rest, a.nth), ("click", ["button", "Open|Select"], 2))


class Arity(unittest.TestCase):
    def test_missing_or_extra_positionals_are_usage_errors(self):
        for argv in (["click", "button"], ["click-in", "list item", "x", "button"], ["fill"],
                     ["tray", "extra"], ["screenshot"]):
            buf = io.StringIO()
            with redirect_stdout(buf):
                code = desk.main(argv)
            out = json.loads(buf.getvalue())
            self.assertEqual((code, out["error"]), (2, "usage"), argv)

    def test_optional_pattern_of_texts(self):
        self.assertEqual(desk.ARITY["texts"], (0, 1))


class FirstMatch(unittest.TestCase):
    def test_first_container_wins_even_if_a_later_one_matches_too(self):
        self.assertEqual(desk.first_match(["alpha Restore", "beta Restore", "gamma"], "Restore"), 0)

    def test_none_when_no_container_matches(self):
        self.assertIsNone(desk.first_match(["alpha", "beta"], "gamma"))

    def test_search_not_fullmatch_and_case_insensitive(self):
        self.assertEqual(desk.first_match(["x", "14.10.2026 ON THE HUB"], "on the hub"), 1)


class Wait(unittest.TestCase):
    def test_timeout_becomes_not_found_with_candidates(self):
        with self.assertRaises(match.NotFound) as cm:
            desk._wait(lambda: None, 0, "button 'Save'", "Save", lambda: ["Save ignore list", "Cancel"])
        self.assertIn("Save ignore list", cm.exception.candidates)

    def test_value_is_returned(self):
        self.assertEqual(desk._wait(lambda: 7, 0, "x", "x", lambda: []), 7)


class ReadingOrder(unittest.TestCase):
    """What a child says stands where the child stands in the text of its parent."""
    def read(self, root):
        with mock.patch.object(desk, "text_of", lambda x: x.text):
            return desk.subtree_text(root)

    def node(self, text, *children, name=""):
        n = Node("section", True, *children)
        n.text = text
        n.get_name = lambda: name
        return n

    def test_children_are_put_in_their_places(self):
        row = self.node("File ￼ 2 B ￼", self.node("￼ is back", self.node("a.txt")), self.node("History"))
        self.assertEqual(self.read(row), "File a.txt is back 2 B History")

    def test_children_without_a_place_follow(self):
        self.assertEqual(self.read(self.node("File ￼", self.node("a"), self.node("b"))), "File a b")
        self.assertEqual(self.read(self.node("", self.node("a"), self.node("", name="b"))), "a b")

    def test_a_name_instead_of_a_text(self):
        self.assertEqual(self.read(self.node("", self.node("shown", name="other"), name="group")), "group shown")


class Node:
    def __init__(self, role, showing, *children):
        self.role, self.showing, self.children = role, showing, children

    def get_role_name(self):
        return self.role

    def get_child_count(self):
        return len(self.children)

    def get_child_at_index(self, i):
        return self.children[i]


class Walk(unittest.TestCase):
    def walked(self, root):
        with mock.patch.object(desk, "_state", lambda x, _name: x.showing):
            return [x.role for x in desk.walk(root)]

    def test_a_page_scrolled_far_down_is_still_read(self):
        page = Node("document web", False, Node("button", True), Node("heading", False, Node("static", True)))
        self.assertEqual(self.walked(Node("frame", True, page)), ["frame", "document web", "button"])

    def test_nothing_of_a_hidden_window_is_read(self):
        page = Node("document web", True, Node("button", True))
        self.assertEqual(self.walked(Node("application", True, Node("frame", False, page))), ["application"])

    def test_click_in_goes_past_a_showing_row_to_the_scrolled_out_one(self):
        def row(name, showing):
            return Node("list item", showing, Node("static " + name, showing), Node("button", showing))
        sidebar, target = row("hn", True), row("backup", False)
        clicked = []
        with mock.patch.object(desk, "_state", lambda x, name: name == "SENSITIVE" or x.showing), \
                mock.patch.object(desk, "app", lambda: Node("frame", True, sidebar, target)), \
                mock.patch.object(desk, "text_of", lambda x: x.role), \
                mock.patch.object(desk, "label", lambda x: x.role), \
                mock.patch.object(desk, "_activate", clicked.append):
            text = desk.cmd_click_in(desk.parse(["click-in", "list item", "backup", "button", "button", "--timeout", "0"]))
        self.assertEqual(text, "list item static backup button")
        self.assertEqual(clicked, [target.children[1]])

    def test_items_have_the_scrolled_out_rows_too(self):
        # the sidebar's list items always show, so "only if none is showing" would never look further
        root = Node("frame", True, Node("list item", True), Node("list item", False, Node("static", False)))
        with mock.patch.object(desk, "_state", lambda x, _name: x.showing), \
                mock.patch.object(desk, "app", lambda: root), \
                mock.patch.object(desk, "text_of", lambda x: x.role):
            self.assertEqual(desk.cmd_items(desk.parse(["items", "list item"])), ["list item", "list item static"])


class FakeGLibError(Exception):
    pass


STALE = ("LIBDBUSMENU-GLIB: GDBus.Error:org.gtk.GDBus.UnmappedGError.Quark._LIBDBUSMENU_2dGLIB.Code0: "
         "The ID supplied 113 does not refer to a menu item we have (0)")


class TrayClick(unittest.TestCase):
    """The GUI rebuilds its tray menu on every status change, so an id read
    from the layout can be gone by the time the Event arrives."""

    def setUp(self):
        self.layouts = []
        self.event_errors = []
        self.events = []
        fake_glib = SimpleNamespace(Error=FakeGLibError, Variant=lambda sig, value: value)
        for target, value in (("tray_layout", self.layout), ("tray_item", lambda: ("n", "/menu", "/item")),
                              ("_bus", lambda: None), ("_gi", lambda: {"GLib": fake_glib}),
                              ("_call", self.call)):
            p = mock.patch.object(desk, target, value)
            p.start()
            self.addCleanup(p.stop)

    def layout(self):
        return self.layouts.pop(0) if len(self.layouts) > 1 else self.layouts[0]

    def call(self, bus, name, path, iface, method, args, rtype=None):
        self.assertEqual(method, "Event")
        self.events.append(args[0])
        if self.event_errors:
            err = self.event_errors.pop(0) if len(self.event_errors) > 1 else self.event_errors[0]
            if err:
                raise err

    @staticmethod
    def menu(open_id):
        return [{"id": 1, "label": "blackup: up to date", "enabled": False, "depth": 1, "header": True},
                {"id": open_id, "label": "Open blackup", "enabled": True, "depth": 1, "header": False}]

    def click(self, timeout):
        return desk.cmd_tray_click(desk.parse(["tray-click", "Open blackup", "--timeout", str(timeout)]))

    def test_stale_id_is_retried_with_the_id_of_the_reread_layout(self):
        self.layouts = [self.menu(113), self.menu(140)]
        self.event_errors = [FakeGLibError(STALE), None]
        self.assertEqual(self.click(5), "Open blackup")
        self.assertEqual(self.events, [113, 140])

    def test_other_event_errors_propagate(self):
        self.layouts = [self.menu(113)]
        self.event_errors = [FakeGLibError("org.freedesktop.DBus.Error.NoReply: timeout")]
        with self.assertRaises(FakeGLibError):
            self.click(5)
        self.assertEqual(self.events, [113])

    def test_persistently_stale_id_times_out_within_the_budget(self):
        self.layouts = [self.menu(113)]
        self.event_errors = [FakeGLibError(STALE)]
        start = time.monotonic()
        with self.assertRaises(poll.Timeout) as cm:
            self.click(0.5)
        self.assertLess(time.monotonic() - start, 2)
        self.assertIn("does not refer to a menu item", str(cm.exception))
        self.assertGreaterEqual(len(self.events), 2)

    def test_disabled_item_is_not_clicked(self):
        self.layouts = [self.menu(113)]
        with self.assertRaises(desk.Disabled):
            desk.cmd_tray_click(desk.parse(["tray-click", "blackup: up to date", "--timeout", "5"]))
        self.assertEqual(self.events, [])


class PngEncoder(unittest.TestCase):
    @staticmethod
    def decode(png):
        """(width, height, color type, filter-stripped rows) of a PNG."""
        assert png[:8] == b"\x89PNG\r\n\x1a\n"
        pos, idat, ihdr = 8, b"", None
        while pos < len(png):
            n, kind = struct.unpack(">I4s", png[pos:pos + 8])
            data = png[pos + 8:pos + 8 + n]
            crc, = struct.unpack(">I", png[pos + 8 + n:pos + 12 + n])
            assert crc == zlib.crc32(kind + data), kind
            if kind == b"IHDR":
                ihdr = struct.unpack(">IIBBBBB", data)
            elif kind == b"IDAT":
                idat += data
            pos += 12 + n
        w, h, depth, ctype, _, _, _ = ihdr
        raw = zlib.decompress(idat)
        bpp = 4 if ctype == 6 else 3
        stride = 1 + w * bpp
        rows = []
        for y in range(h):
            row = raw[y * stride:(y + 1) * stride]
            assert row[0] == 0
            rows.append(row[1:])
        assert len(raw) == h * stride
        return w, h, depth, ctype, rows

    def test_rgb_drops_the_rowstride_padding(self):
        # 2x2 RGB, rowstride 8 (2 padding bytes per row)
        pixels = bytes([1, 2, 3, 4, 5, 6, 0xEE, 0xEE,
                        7, 8, 9, 10, 11, 12, 0xEE, 0xEE])
        w, h, depth, ctype, rows = self.decode(desk.png_bytes(2, 2, 8, 3, pixels))
        self.assertEqual((w, h, depth, ctype), (2, 2, 8, 2))
        self.assertEqual(rows, [bytes([1, 2, 3, 4, 5, 6]), bytes([7, 8, 9, 10, 11, 12])])

    def test_rgba(self):
        pixels = bytes(range(8)) + bytes(range(8, 16))
        w, h, depth, ctype, rows = self.decode(desk.png_bytes(2, 2, 8, 4, pixels))
        self.assertEqual((w, h, depth, ctype), (2, 2, 8, 6))
        self.assertEqual(rows, [bytes(range(8)), bytes(range(8, 16))])

    def test_last_row_may_be_short(self):
        # GdkPixbuf does not pad the last row to the rowstride
        pixels = bytes([1, 2, 3, 0, 0, 0, 0xEE, 0xEE, 4, 5, 6, 0, 0, 0])
        _, _, _, _, rows = self.decode(desk.png_bytes(2, 2, 8, 3, pixels))
        self.assertEqual(rows[1], bytes([4, 5, 6, 0, 0, 0]))

    def test_unsupported_channel_count(self):
        with self.assertRaises(ValueError):
            desk.png_bytes(1, 1, 2, 2, b"\0\0")


class ClickOnlyWhatIsOn(unittest.TestCase):
    """A click on a button that is off does nothing, and says nothing."""
    CLICKS = (["click", "button", "button"], ["click-in", "list item", "button", "button", "button"])

    def click(self, argv, looks, there=lambda: True):
        """looks: what the button says of itself each time, then it is on."""
        looks = iter(looks)
        clicked = []

        def state(x, name):
            if name != "SENSITIVE":
                return x.showing
            now = next(looks, True)
            if isinstance(now, Exception):
                raise now
            return now

        def app():
            return Node("frame", True, Node("list item", True, *([Node("button", True)] if there() else [])))
        buf = io.StringIO()
        with mock.patch.object(desk, "_state", state), \
                mock.patch.object(desk, "app", app), \
                mock.patch.object(desk, "text_of", lambda x: x.role), \
                mock.patch.object(desk, "label", lambda x: x.role), \
                mock.patch.object(desk, "_activate", lambda x: clicked.append(x.role)), \
                redirect_stdout(buf):
            code = desk.main(argv)
        return code, json.loads(buf.getvalue()).get("error"), clicked

    def test_waits_until_it_is_on(self):
        for argv in self.CLICKS:
            self.assertEqual(self.click(argv, [False]), (0, None, ["button"]), argv)

    def test_stays_off(self):
        for argv in self.CLICKS:
            self.assertEqual(self.click([*argv, "--timeout", "0"], itertools.repeat(False)), (1, "disabled", []), argv)

    def test_drawn_anew_while_it_is_looked_at(self):
        for argv in self.CLICKS:
            self.assertEqual(self.click(argv, [RuntimeError("the object is gone")]), (0, None, ["button"]), argv)

    def test_one_deadline_for_finding_it_and_for_being_on(self):
        for argv in self.CLICKS:
            begin = time.monotonic()
            got = self.click([*argv, "--timeout", "1"], itertools.repeat(False), lambda: time.monotonic() - begin > 0.7)
            self.assertEqual(got, (1, "disabled", []), argv)
            self.assertLess(time.monotonic() - begin, 1.6, argv)

    def test_never_there(self):
        for argv in self.CLICKS:
            self.assertEqual(self.click([*argv, "--timeout", "0"], [], lambda: False), (1, "not_found", []), argv)


class Names(unittest.TestCase):
    def test_all_of_the_role_in_order_also_scrolled_out(self):
        root = Node("frame", True, Node("button", True), Node("section", False, Node("button", False)),
                    Node("button", False), Node("link", True))
        names = dict(zip([root.children[0], root.children[1].children[0], root.children[2], root.children[3]],
                         ["a.txt", "b.txt", "Close", "c.txt"]))
        with mock.patch.object(desk, "_state", lambda x, _name: x.showing), \
                mock.patch.object(desk, "app", lambda: root), \
                mock.patch.object(desk, "label", names.get):
            self.assertEqual(desk.cmd_names(desk.parse(["names", "button", r".+\.txt"])), ["a.txt", "b.txt"])


if __name__ == "__main__":
    unittest.main()
