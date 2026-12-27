"""GUI helpers on top of Device.desk (labels from gui/src/lib/i18n/en.ts)."""
import re

import match
import poll
from cluster import DeskError, expect

HEADER = "blackup – "  # first tooltip line, U+2013 (gui/src/lib/desktop.svelte.ts)
ACT = "link|button|toggle button|page tab|menu item|radio button|check box"  # HTML buttons are "button" (R5)
RETRY = (LookupError, DeskError)
ERROR_HEADINGS = ("(Invalid input|Not found|Not possible right now|Something went wrong|"
                  "The daemon is not reachable|Request blocked by the GUI|The daemon did not answer in time|"
                  "The daemon is still starting)")


def _short(xs, n=300):
    r = repr(xs)
    return r if len(r) <= n else r[:n] + "..."


def tray(d):
    return d.desk("tray")


def tray_labels(d):
    return [i["label"] for i in tray(d)["items"]]


def wait_tray(d, state_re, timeout=30):
    want = re.escape(HEADER) + "(?:" + state_re + ")"

    def ok():
        t = tray(d)
        return expect(t, re.fullmatch(want, t["header"], re.I), f"header {t['header']!r}")
    return poll.until(ok, timeout, f"tray header {want!r} on {d.role}", retry_on=RETRY)


def open_window(d):
    d.desk("tray-click", "Open blackup|blackup öffnen")

    def shown():
        ws = d.desk("windows")
        return expect(True, any(w["showing"] for w in ws), f"windows {_short(ws)}")
    poll.until(shown, 15, f"window of {d.role} shown", retry_on=RETRY)


def click(d, name, role=ACT, nth=0, timeout=10):
    return d.desk("click", role, name, "--nth", nth, "--timeout", timeout)


def nav(d, label):
    click(d, label, role="link")


def tab(d, label):
    click(d, label, role="page tab")


def texts(d, pattern=None, contains=False):
    args = ["texts"] + ([pattern] if pattern else []) + (["--contains"] if contains else [])
    return d.desk(*args)


def wait_text(d, pattern, timeout=30, contains=False):
    def ok():
        shown = texts(d)
        hits = match.filter_texts(shown, pattern, contains)
        return expect(hits[0] if hits else None, hits, f"no match, closest {match.closest(shown, pattern)!r}")
    return poll.until(ok, timeout, f"text {pattern!r} on {d.role}", retry_on=RETRY)


def wait_gone(d, pattern, anchor, timeout=30, contains=False):
    """Wait until pattern is no longer shown while anchor (a full-match
    pattern of a text the expected view shows) is: texts only lists SHOWING
    elements, so without the anchor a hidden window would pass vacuously."""
    def gone():
        shown = texts(d)
        if not match.filter_texts(shown, anchor):
            raise LookupError(f"anchor {anchor!r} not shown, closest {match.closest(shown, anchor)!r}")
        hits = match.filter_texts(shown, pattern, contains)
        return expect(True, not hits, f"still shown {_short(hits)}")
    poll.until(gone, timeout, f"text {pattern!r} gone with {anchor!r} shown on {d.role}", retry_on=RETRY)


def open_pool(d, pool):
    open_window(d)
    d.desk("tray-click", re.escape(pool) + " – .+")

    def shown():                           # the pool's heading and "Pool ID", which only the pool view has
        t = texts(d)
        return expect(True, pool in t and "Pool ID" in t, f"texts {_short(t)}")
    poll.until(shown, 15, f"pool view of {pool} on {d.role}", retry_on=RETRY)


def fill(d, name, text):
    return d.desk("fill", name, text)


def rows(d, role="list item"):
    return d.desk("items", role)


def wait_row(d, pattern, timeout=30, role="list item"):
    def ok():
        rs = rows(d, role)
        hit = next((r for r in rs if re.search(pattern, r, re.I)), None)
        return expect(hit, hit, f"rows {_short(rs)}")
    return poll.until(ok, timeout, f"{role} matching {pattern!r} on {d.role}", retry_on=RETRY)


def quit_gui(d):
    d.desk("tray-click", "Quit|Beenden")
    poll.until(lambda: not d.gui_running(), 20, f"GUI of {d.role} quit")


def restart_gui(d):
    d.ctl("gui-start")
    d.wait_ready()
