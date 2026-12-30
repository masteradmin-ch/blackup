"""Desktop driver for the blackup GUI inside a desk-e2e container: tray over
D-Bus (StatusNotifierItem + dbusmenu), window over AT-SPI, keyboard over
XTest. Prints exactly one JSON line per command (spec §4)."""
import argparse
import json
import os
import re
import struct
import sys
import time
import zlib

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import match  # noqa: E402
import poll  # noqa: E402

APP = "blackup-gui"
CHOOSER_TITLE = "Select Folder"
# WebKit wrappers often without SHOWING; the page itself loses it when scrolled by more than the window's height
TRANSPARENT = {"filler", "scroll pane", "section", "panel", "document web"}
EDIT_ROLES = "entry|spin button|text|password text|combo box"  # combo box: harmless, see _entry
BUTTON_ROLES = "push button|button"  # HTML buttons are `button`, GTK ones may be `push button`


class Disabled(RuntimeError):
    pass


class NoAction(RuntimeError):
    pass


class StaleItem(RuntimeError):
    pass


_G = {}


def _gi():
    if not _G:
        import gi
        gi.require_version("Atspi", "2.0")
        gi.require_version("Gdk", "3.0")
        from gi.repository import Atspi, Gdk, Gio, GLib
        _G.update(Atspi=Atspi, Gdk=Gdk, Gio=Gio, GLib=GLib)
    return _G


def png_bytes(width, height, rowstride, n_channels, pixels):
    """PNG (8 bit RGB or RGBA) of GdkPixbuf pixel data. Pixbuf.savev fails
    in the Fedora container (glycin loader in bwrap), so encode by hand."""
    if n_channels not in (3, 4):
        raise ValueError(f"unsupported channel count {n_channels}")
    row_len = width * n_channels
    raw = b"".join(b"\x00" + bytes(pixels[y * rowstride:y * rowstride + row_len]) for y in range(height))

    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    ctype = 6 if n_channels == 4 else 2
    return (b"\x89PNG\r\n\x1a\n"
            + chunk(b"IHDR", struct.pack(">IIBBBBB", width, height, 8, ctype, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw, 6))
            + chunk(b"IEND", b""))


# ---------------------------------------------------------------- tray (D-Bus)
def _bus():
    g = _gi()
    return g["Gio"].bus_get_sync(g["Gio"].BusType.SESSION, None)


def _call(bus, name, path, iface, method, args, rtype=None):
    g = _gi()
    return bus.call_sync(name, path, iface, method, args,
                         g["GLib"].VariantType(rtype) if rtype else None,
                         g["Gio"].DBusCallFlags.NONE, 5000, None)


def _prop(bus, name, path, iface, prop):
    return _call(bus, name, path, "org.freedesktop.DBus.Properties", "Get",
                 _gi()["GLib"].Variant("(ss)", (iface, prop)), "(v)").unpack()[0]


def tray_item():
    """(bus name, menu path, item path) of the blackup tray icon."""
    g = _gi()
    bus = _bus()
    items = _prop(bus, "org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher",
                  "org.kde.StatusNotifierWatcher", "RegisteredStatusNotifierItems")
    for it in items:
        name, _, path = it.partition("/")
        path = "/" + path
        pid = _call(bus, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus",
                    "GetConnectionUnixProcessID", g["GLib"].Variant("(s)", (name,)), "(u)").unpack()[0]
        try:
            comm = open(f"/proc/{pid}/comm").read().strip()
        except OSError:
            comm = ""
        if comm == APP:
            return name, _prop(bus, name, path, "org.kde.StatusNotifierItem", "Menu"), path
    raise LookupError("blackup tray icon not registered")


def tray_layout():
    name, menu, _ = tray_item()
    _, layout = _call(_bus(), name, menu, "com.canonical.dbusmenu", "GetLayout",
                      _gi()["GLib"].Variant("(iias)", (0, -1, [])), "(u(ia{sv}av))").unpack()
    return match.flatten(layout)


def cmd_tray(a):
    name, _, path = tray_item()
    items = tray_layout()
    try:
        title = _prop(_bus(), name, path, "org.kde.StatusNotifierItem", "Title")
    except Exception:  # noqa: BLE001 - optional property
        title = ""
    return {"header": next((i["label"] for i in items if i["header"]), ""), "items": items, "title": title}


def _tray_event(item_id):
    """Send "clicked" to a dbusmenu item; StaleItem if the menu was rebuilt
    since the id was read (the GUI does that on every status change)."""
    name, menu, _ = tray_item()
    g = _gi()
    try:
        _call(_bus(), name, menu, "com.canonical.dbusmenu", "Event",
              g["GLib"].Variant("(isvu)", (item_id, "clicked", g["GLib"].Variant("i", 0), int(time.time()))))
    except g["GLib"].Error as e:
        if "does not refer to a menu item" in str(e):
            raise StaleItem(str(e)) from e
        raise


def cmd_tray_click(a):
    pattern = a.rest[0]

    def click():
        it = match.pick(tray_layout(), pattern)
        if it["header"] or not it["enabled"]:
            raise Disabled(it["label"])
        _tray_event(it["id"])
        return it["label"]
    try:
        return poll.until(click, a.timeout, "tray item " + pattern, retry_on=(LookupError, StaleItem))
    except poll.Timeout:
        match.pick(tray_layout(), pattern)  # NotFound with the closest labels
        raise


# ---------------------------------------------------------- window (AT-SPI)
def app():
    d = _gi()["Atspi"].get_desktop(0)
    for i in range(d.get_child_count()):
        x = d.get_child_at_index(i)
        try:
            if x is not None and x.get_name() == APP:
                return x
        except Exception:  # noqa: BLE001 - dead accessibles raise GLib.Error
            continue
    raise LookupError("blackup-gui not on the accessibility bus")


def _state(x, name):
    return x.get_state_set().contains(getattr(_gi()["Atspi"].StateType, name))


def text_of(x):
    Atspi = _gi()["Atspi"]
    t = x.get_text_iface()
    return Atspi.Text.get_text(t, 0, Atspi.Text.get_character_count(t)) if t else ""


def label(x):
    return match.norm(x.get_name() or text_of(x) or "")


def walk(root=None, only_showing=True):
    root = root or app()
    stack = [root]
    while stack:
        x = stack.pop()
        try:
            if only_showing and x is not root and not _state(x, "SHOWING") \
                    and x.get_role_name() not in TRANSPARENT:
                continue
            yield x
            n = x.get_child_count()
            stack.extend(x.get_child_at_index(i) for i in reversed(range(n)))
        except Exception:  # noqa: BLE001
            continue


def subtree_text(x):
    """All that x says, in the order it is read: the text of a child stands in
    the place that the text of its parent keeps for it."""
    def read(y):
        try:
            text = text_of(y) or y.get_name() or ""
            children = [read(y.get_child_at_index(i)) for i in range(y.get_child_count())]
        except Exception:  # noqa: BLE001 - it has gone meanwhile
            return ""
        places = min(text.count(match.OBJ), len(children))
        for c in children[:places]:
            text = text.replace(match.OBJ, f" {c.replace(match.OBJ, ' ')} ", 1)
        return " ".join([text.replace(match.OBJ, " "), *children[places:]])
    return match.norm(read(x))


def elements(role_re, name_re=None, root=None, contains=False):
    """Showing matches first; scrolled-out ones only if none is showing."""
    for only in (True, False):
        hits = []
        for x in walk(root, only):
            try:
                if not re.fullmatch(role_re, x.get_role_name()):
                    continue
                if name_re is not None and not match.matches(label(x), name_re, contains):
                    continue
                hits.append(x)
            except Exception:  # noqa: BLE001
                continue
        if hits:
            return hits
    return []


def containers(role_re):
    """All rows, groups ... of a role in the page's order, scrolled-out ones too:
    a list in the sidebar shows whatever else is scrolled out."""
    hits = []
    for x in walk(only_showing=False):
        try:
            if re.fullmatch(role_re, x.get_role_name()):
                hits.append(x)
        except Exception:  # noqa: BLE001
            continue
    return hits


def _wait_on(fn, timeout, what, pattern, candidates):
    """As _wait, for fn that gives (element, more): until the element is on.
    A click on one that is off (disabled or aria-disabled) does nothing."""
    off = None                      # the name of what was found, but off

    def on():
        nonlocal off
        found = fn()                # looked up afresh: the page may have drawn it anew
        if not found:
            off = None
            return None
        try:
            if _state(found[0], "SENSITIVE"):
                return found
            off = label(found[0])
        except Exception:  # noqa: BLE001 - it is being drawn anew: not on yet
            pass
        return None
    try:
        return poll.until(on, timeout, what)
    except poll.Timeout:
        if off is not None:
            raise Disabled(off) from None
        raise match.NotFound(pattern, match.closest(candidates(), pattern)) from None


def _activate(x):
    Atspi = _gi()["Atspi"]
    try:
        Atspi.Component.scroll_to(x.get_component_iface(), Atspi.ScrollType.ANYWHERE)
    except Exception:  # noqa: BLE001 - not every element scrolls
        pass
    act = x.get_action_iface()
    if not act or Atspi.Action.get_n_actions(act) == 0:
        raise NoAction(label(x))
    name = label(x)  # the click may remove the element
    Atspi.Action.do_action(act, 0)
    return name


def _wait(fn, timeout, what, pattern, candidates):
    """poll.until, but a timeout is `not_found` with the closest labels
    (candidates is called only then)."""
    try:
        return poll.until(fn, timeout, what)
    except poll.Timeout:
        raise match.NotFound(pattern, match.closest(candidates(), pattern)) from None


def _labels(role_re, root=None):
    return [label(x) for x in elements(role_re, root=root)]


def first_match(texts, pattern):
    """Index of the first text that contains the regex, or None."""
    return next((i for i, t in enumerate(texts) if re.search(pattern, t, re.I | re.S)), None)


def cmd_click(a):
    role, name = a.rest

    def find():
        hits = elements(role, name)
        return (hits[a.nth], None) if len(hits) > a.nth else None
    x, _ = _wait_on(find, a.timeout, f"{role} {name!r} #{a.nth}", name, lambda: _labels(role))
    return _activate(x)


def cmd_click_in(a):
    crole, ctext, role, name = a.rest

    def find():
        rows = containers(crole)
        i = first_match([subtree_text(c) for c in rows], ctext)
        if i is None:
            return None
        inner = elements(role, name, root=rows[i])  # only the first container, never a later one
        return (inner[0], subtree_text(rows[i])) if inner else None
    x, text = _wait_on(find, a.timeout, f"{role} {name!r} in {crole} containing {ctext!r}",
                       name, lambda: _labels(role))
    _activate(x)  # the click may remove the row: its text was read before
    return text


def _entry(name, timeout):
    def editable():
        hits = [x for x in elements(EDIT_ROLES, name)
                if x.get_role_name() != "combo box" or _state(x, "EDITABLE")]   # never a <select>
        return hits[0] if hits else None
    return _wait(editable, timeout, f"field {name!r}", name, lambda: _labels(EDIT_ROLES))


def cmd_fill(a):
    import xkeys
    name, text = a.rest
    e = _entry(name, a.timeout)
    Atspi = _gi()["Atspi"]
    Atspi.Component.grab_focus(e.get_component_iface())
    time.sleep(0.2)
    xkeys.combo("Control_L", "a")
    xkeys.combo("BackSpace")
    if text:
        xkeys.type_text(text)
    time.sleep(0.2)
    return text_of(e)


def _options(c, option, contains):
    """(option labels, index of the wanted option, index of the selected
    one), read afresh: a language change renames the options."""
    options = [x for x in walk(c, only_showing=False) if x.get_role_name() == "menu item"]
    labels = [label(x) for x in options]
    idx = next((i for i, lab in enumerate(labels) if match.matches(lab, option, contains)), None)
    if idx is None:
        raise match.NotFound(option, match.closest(labels, option))
    # WebKit names the combo box after its <label>; the chosen option carries SELECTED
    here = next((i for i, x in enumerate(options) if _state(x, "SELECTED")), None)
    return labels, idx, here


def cmd_select(a):
    """Choose an option of a <select> (combo box) by keyboard, one step at a
    time. The element is found once by name: choosing a language renames it."""
    import xkeys
    name, option = a.rest
    c = _wait(lambda: (elements("combo box", name) or [None])[0], a.timeout, f"combo box {name!r}",
              name, lambda: _labels("combo box"))
    for _ in range(20):
        labels, idx, here = _options(c, option, a.contains)
        if here == idx:
            return labels[idx]
        # the GUI disables the <select> while it saves, which drops the focus
        poll.until(lambda: _state(c, "SENSITIVE"), a.timeout, f"combo box {name!r} enabled")
        _gi()["Atspi"].Component.grab_focus(c.get_component_iface())
        time.sleep(0.2)
        xkeys.combo("Down" if here is None or here < idx else "Up")
        seen = labels[here] if here is not None else None
        poll.until(lambda: _options(c, option, a.contains)[2] != here, a.timeout,
                   f"combo box {name!r} to leave {seen!r}")
    labels, idx, here = _options(c, option, a.contains)
    raise RuntimeError(f"combo box {name!r} did not reach {labels[idx]!r}, selected {here!r}")


def cmd_texts(a):
    texts = []
    for x in walk():
        try:
            texts.append(label(x))
        except Exception:  # noqa: BLE001
            continue
    out = []
    for t in match.filter_texts(texts, a.rest[0] if a.rest else ".*", a.contains):
        if t and t not in out:
            out.append(t)
    return out


def cmd_items(a):
    return [subtree_text(x) for x in containers(a.rest[0])]


def cmd_names(a):
    """The names of all elements of a role, scrolled-out ones too."""
    role, name = a.rest
    return [n for n in map(label, containers(role)) if match.matches(n, name, a.contains)]


def cmd_find(a):
    role, name = a.rest
    x = _wait(lambda: (elements(role, name) or [None])[0], a.timeout, f"{role} {name!r}",
              name, lambda: _labels(role))
    return {"role": x.get_role_name(), "label": label(x), "enabled": _state(x, "SENSITIVE"),
            "editable": _state(x, "EDITABLE"), "read_only": _state(x, "READ_ONLY"),
            "showing": _state(x, "SHOWING")}


def cmd_windows(a):
    root = app()
    out = []
    for i in range(root.get_child_count()):
        x = root.get_child_at_index(i)
        out.append({"role": x.get_role_name(), "name": x.get_name() or "", "showing": _state(x, "SHOWING")})
    return out


def _chooser():
    root = app()
    for i in range(root.get_child_count()):
        try:
            x = root.get_child_at_index(i)
            role = x.get_role_name()
            if role == "file chooser" or (role == "dialog" and x.get_name() == CHOOSER_TITLE):
                return x
        except Exception:  # noqa: BLE001
            continue
    return None


def _location_entries(dlg):
    return [x for x in walk(dlg) if x.get_role_name() in ("text", "entry")]


def cmd_file_dialog(a):
    import xkeys
    path = a.rest[0]
    dlg = _wait(_chooser, a.timeout, f"file chooser {CHOOSER_TITLE!r}", CHOOSER_TITLE,
                lambda: [x["name"] for x in cmd_windows(a)])
    poll.until(lambda: xkeys.focus_window(re.escape(CHOOSER_TITLE)), a.timeout, "chooser X window")
    Atspi = _gi()["Atspi"]
    ext = Atspi.Component.get_extents(dlg.get_component_iface(), Atspi.CoordType.SCREEN)
    xkeys.move(ext.x + ext.width // 2, ext.y + 20)
    time.sleep(0.3)
    xkeys.combo("Control_L", "l")
    poll.until(lambda: _location_entries(dlg), a.timeout, "location entry in the file chooser")
    xkeys.type_text(path)
    poll.until(lambda: any(text_of(e) == path for e in _location_entries(dlg)), a.timeout,
               f"location entry to hold {path!r}")
    btn = _wait(lambda: (elements(BUTTON_ROLES, "Open|Select", root=dlg) or [None])[0], a.timeout,
                "Open/Select button in the file chooser", "Open|Select", lambda: _labels(BUTTON_ROLES, dlg))
    _activate(btn)
    try:
        closed = bool(poll.until(lambda: _chooser() is None, 5, "file chooser closed"))
    except poll.Timeout:
        closed = False
    return {"closed": closed}


def cmd_close_window(a):
    import xkeys
    return xkeys.close_window(a.rest[0])


def cmd_screenshot(a):
    g = _gi()
    Gdk = g["Gdk"]
    if Gdk.Display.get_default() is None:
        raise RuntimeError("no display for the screenshot")
    root = Gdk.get_default_root_window()
    pb = Gdk.pixbuf_get_from_window(root, 0, 0, root.get_width(), root.get_height())
    if pb is None:
        raise RuntimeError("cannot read the root window")
    with open(a.rest[0], "wb") as f:
        f.write(png_bytes(pb.get_width(), pb.get_height(), pb.get_rowstride(), pb.get_n_channels(),
                          pb.get_pixels()))
    return a.rest[0]


def cmd_tree(a):
    Atspi = _gi()["Atspi"]
    root = app()
    lines = []

    def rec(x, depth):
        try:
            if x is not root and not _state(x, "SHOWING") and x.get_role_name() not in TRANSPARENT:
                return
            act = x.get_action_iface()
            acts = Atspi.Action.get_n_actions(act) if act else 0
            lines.append("  " * depth + f"{x.get_role_name()} {label(x)[:90]!r}" + (" *" if acts else ""))
            for i in range(x.get_child_count()):
                rec(x.get_child_at_index(i), depth + 1)
        except Exception as e:  # noqa: BLE001
            lines.append("  " * depth + f"ERR {e}")
    rec(root, 0)
    return "\n".join(lines)


COMMANDS = {
    "tray": cmd_tray, "tray-click": cmd_tray_click, "click": cmd_click, "click-in": cmd_click_in,
    "fill": cmd_fill, "select": cmd_select, "texts": cmd_texts, "items": cmd_items, "names": cmd_names,
    "find": cmd_find,
    "windows": cmd_windows, "file-dialog": cmd_file_dialog, "close-window": cmd_close_window,
    "screenshot": cmd_screenshot, "tree": cmd_tree,
}


# (min, max) number of positional arguments after the command name
ARITY = {"tray": (0, 0), "tray-click": (1, 1), "click": (2, 2), "click-in": (4, 4), "fill": (2, 2),
         "select": (2, 2), "texts": (0, 1), "items": (1, 1), "names": (2, 2), "find": (2, 2), "windows": (0, 0),
         "file-dialog": (1, 1), "close-window": (1, 1), "screenshot": (1, 1), "tree": (0, 0)}


def parse(argv):
    p = argparse.ArgumentParser(prog="desk.py", add_help=False, exit_on_error=False)
    p.add_argument("cmd")
    p.add_argument("rest", nargs="*")
    p.add_argument("--nth", type=int, default=0)
    p.add_argument("--timeout", type=float, default=10.0)
    p.add_argument("--contains", action="store_true")
    return p.parse_intermixed_args(argv)


def _emit(obj):
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")


def _fail(kind, message, candidates=()):
    _emit({"ok": False, "error": kind, "message": message, "candidates": list(candidates)})


def main(argv, commands=None):
    commands = COMMANDS if commands is None else commands
    try:
        a = parse(argv)
    except (argparse.ArgumentError, SystemExit):
        _fail("usage", "bad arguments")
        return 2
    fn = commands.get(a.cmd)
    if fn is None:
        _fail("usage", f"unknown command {a.cmd!r}", sorted(commands))
        return 2
    lo, hi = ARITY.get(a.cmd, (0, None))
    if len(a.rest) < lo or (hi is not None and len(a.rest) > hi):
        _fail("usage", f"{a.cmd} takes {lo if lo == hi else f'{lo} to {hi}'} argument(s), got {len(a.rest)}")
        return 2
    try:
        _emit({"ok": True, "result": fn(a)})
        return 0
    except match.NotFound as e:
        _fail("not_found", str(e), e.candidates)
    except poll.Timeout as e:
        _fail("timeout", str(e))
    except Disabled as e:
        _fail("disabled", f"{e} is disabled")
    except NoAction as e:
        _fail("no_action", f"{e} has no action")
    except LookupError as e:
        _fail("not_found", str(e))
    except Exception as e:  # noqa: BLE001 - the runner needs the message, not a traceback
        _fail("internal", f"{type(e).__name__}: {e}")
    return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
