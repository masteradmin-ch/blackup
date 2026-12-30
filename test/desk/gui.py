"""GUI helpers on top of Device.desk (labels from gui/src/lib/i18n/en.ts)."""
import re

import match
import poll
from cluster import DeskError, expect

HEADER = "blackup – "  # first tooltip line, U+2013 (gui/src/lib/desktop.svelte.ts)
ACT = "link|button|toggle button|page tab|menu item|radio button|check box"  # HTML buttons are "button" (R5)
STATUS = "status bar|statusbar"                                                 # role="status" of the page
RETRY = (LookupError, DeskError)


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
    return d.desk("click", role, name, "--nth", nth, "--timeout", timeout, timeout=timeout + 50)


def click_in(d, row, name, role="button", container="list item", timeout=30):
    """Clicks in the first row (or dialog ...) with this text."""
    return d.desk("click-in", container, row, role, name, "--timeout", timeout, timeout=timeout + 50)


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


def wait_heading(d, pattern, timeout=30):
    """A text that must be a heading: the sidebar names every page and pool too."""
    def ok():
        h = d.desk("find", "heading", pattern, "--timeout", 1)
        return expect(True, h["showing"], f"heading {h}")   # find also gives those of a hidden window
    poll.until(ok, timeout, f"heading {pattern!r} on {d.role}", retry_on=RETRY)


def open_pool(d, pool):
    """Opens the pool's page, which starts on the tab "Devices"."""
    open_window(d)
    d.desk("tray-click", re.escape(pool) + " – .+")
    wait_heading(d, re.escape(pool), 15)
    wait_text(d, "Pool ID", 15)            # only the tab "Devices" has it


def open_conflicts(d, pool):
    open_pool(d, pool)
    tab(d, r"Conflicts( \(\d+\))?")        # the count follows once they are loaded


# title of the notice when the hub does not answer; another problem with its list has another one
HUB_AWAY = r"\b[Tt]he hub (?:cannot be reached|took too long)\b"


def quoted(name):
    """Pattern of a name as it stands in a sentence of the explorer."""
    return r"“\s*" + re.escape(name) + r"\s*”"


def open_versions(d, pool):
    """The tab "Earlier versions", which starts with the pool as it is now."""
    open_pool(d, pool)
    tab(d, "Earlier versions")
    wait_text(d, "State: now", 15)


def file_row(name):
    """Pattern of a row in the list of files, also when its history is open."""
    return r"^(?:File|Folder|Link)\s+" + re.escape(name) + r"(?!\S)"


def open_folder(d, name):
    click_in(d, file_row(name), re.escape(name))


def open_history(d, name):
    click_in(d, file_row(name), "History of " + re.escape(name))
    wait_row(d, file_row(name) + r".*\bClose\b", 30)


ANY_PLACE = "(?:on this device|on the hub|in the backup)"


def version(place):
    """Pattern of a version in the open history: "on this device", "on the
    hub" or "in the backup". It starts with its time, unlike the file's row."""
    return r"^(?!(?:File|Folder|Link)\s).*\b" + place + r"\b"


def fill(d, name, text):
    return d.desk("fill", name, text)


def rows(d, role="list item"):
    return d.desk("items", role)


def wait_row(d, pattern, timeout=30, role="list item"):
    """A row with this text, also one below the fold or in a hidden window:
    whether something is in view is for wait_text and wait_heading."""
    def ok():
        rs = rows(d, role)
        hit = next((r for r in rs if re.search(pattern, r, re.I)), None)
        return expect(hit, hit, f"rows {_short(rs)}")
    return poll.until(ok, timeout, f"{role} matching {pattern!r} on {d.role}", retry_on=RETRY)


def wait_status(d, pattern, timeout=60):
    """What the page announces, names in it included."""
    return wait_row(d, pattern, timeout, role=STATUS)


def wait_question(d, title, timeout=60):
    """The text of the dialog with this title."""
    return wait_row(d, title, timeout, role="dialog")


def answer(d, title, button):
    click_in(d, title, button, container="dialog")


def quit_gui(d):
    d.desk("tray-click", "Quit|Beenden")
    poll.until(lambda: not d.gui_running(), 20, f"GUI of {d.role} quit")


def restart_gui(d):
    d.ctl("gui-start")
    d.wait_ready()
