"""Stage 1 of the GUI acceptance, plus language (spec §5, test_stage1.py), and "Open folder"."""
import json
import os
import re
import sys
import time

import engine as eng
import gui
import poll
from cluster import HOME, POOLS, expect

SHARED = "shared"
STATE = {}
I18N = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "gui", "src", "lib", "i18n")


def _i18n(lang):
    """key -> text of gui/src/lib/i18n/<lang>.ts (single-quoted values)."""
    with open(os.path.join(I18N, lang + ".ts"), encoding="utf-8") as f:
        src = f.read()
    return {k: v.replace("\\'", "'") for k, v in re.findall(r"^\s*'([\w.]+)': '((?:[^'\\]|\\.)*)',", src, re.M)}


def _pattern(text):
    """Regex of a label: literal, a {placeholder} matches any text."""
    return ".+".join(re.escape(part) for part in re.split(r"\{\w+\}", text))


def reason_re(lang):
    """The banner's reason line with one of the translated reasons, never a raw one (spec §5)."""
    t = _i18n(lang)
    reasons = [_pattern(v) for k, v in t.items() if k.startswith("banner.down.reason.")]
    assert reasons, f"no banner.down.reason.* in {lang}.ts"
    head, tail = t["banner.down.reason"].split("{reason}")
    return re.escape(head) + "(?:" + "|".join(reasons) + ")" + re.escape(tail)


def _undo(*steps, failing):
    """Run every step even if one fails. While the test itself is failing,
    errors here are only printed so they do not mask the original one."""
    errors = []
    for step in steps:
        try:
            step()
        except Exception as e:  # noqa: BLE001 - the remaining steps still run
            errors.append(e)
            print(f"undo step failed: {e!r}", file=sys.stderr)
    if errors and not failing:
        raise errors[0]


def _tray_has(d, label_re):
    labels = gui.tray_labels(d)
    return expect(True, any(re.fullmatch(label_re, x) for x in labels), f"tray {labels}")


def test_01_start_window_and_tray(cluster):
    d = cluster.gui
    t = gui.wait_tray(d, "Everything is fine", 60)
    labels = [i["label"] for i in t["items"]]
    assert "Open blackup" in labels and "Quit" in labels, labels
    gui.open_window(d)
    gui.wait_heading(d, r"No pools yet\.")
    gui.wait_text(d, r"Create one or join with a code\.")


def test_02_daemon_stopped_from_cli(cluster):
    d = cluster.gui
    d.cli_text("pool", "create", "solo", "--path", f"{POOLS}/solo")
    gui.wait_tray(d, "Everything is fine", 60)
    poll.until(lambda: _tray_has(d, "solo – .+"), 30, "pool solo in the tray", retry_on=gui.RETRY)  # known before
    d.stop_daemon()
    t = gui.wait_tray(d, "Not running", 3)                                     # G5: within 3 s
    assert "solo – Unknown" in [i["label"] for i in t["items"]], t               # G3: stale state in the tray
    assert next(i for i in t["items"] if i["label"] == "Start blackup")["enabled"], t
    gui.open_window(d)
    gui.wait_heading(d, "blackup is not running")
    gui.wait_text(d, reason_re("en"))                                            # translated reason
    gui.wait_text(d, r"The state of the pools is unknown while blackup is not running\.")
    gui.wait_row(d, r"\bsolo\b.*\bUnknown\b", role="table row")                 # the pool row's state


def test_03_start_daemon_from_tray_survives_gui_quit(cluster):
    d = cluster.gui
    try:
        d.desk("tray-click", "Start blackup")                                    # direct spawn, no systemd (G4)
        gui.wait_tray(d, "Everything is fine", 30)
        gui.wait_gone(d, "blackup is not running", anchor="Up to date")          # solo's row, connected view only
        gui.quit_gui(d)
        assert d.daemon_running(), "the GUI-started daemon died with the GUI (G4)"
        assert d.cli("status")["device_name"] == "desk-gui"
    finally:
        d.start_daemon()                                                         # no-op when it survived
        gui.restart_gui(d)


def _pool_names(d):
    names = [p["name"] for p in d.cli("pool", "list")]
    return expect(True, SHARED in names, f"pools {names}")


def _clipboard_is(d, want, code):
    """want: the code, or "" once it is cleared; the secret itself is never reported."""
    clip = d.clipboard()
    seen = "the code" if clip.strip() == code else f"{len(clip)} chars, not the code"
    return expect(True, (clip.strip() == code) if want == code else clip == want, f"clipboard: {seen}")


def test_04_create_pool_in_gui_and_copy_code(cluster):
    d = cluster.gui
    gui.open_window(d)
    gui.nav(d, "Add pool")
    gui.nav(d, "Create a new pool")
    gui.fill(d, "Name", SHARED)
    gui.fill(d, "Folder", f"{POOLS}/{SHARED}")
    gui.click(d, "Create pool", role="button")
    poll.until(lambda: _pool_names(d), 30, "pool shared created", retry_on=(LookupError, eng.EngineError))
    gui.open_pool(d, SHARED)
    gui.click(d, "Invite a device", role="link")
    gui.click(d, "Copy code", role="button")
    code = d.cli("pool", "invite", SHARED)["code"]
    poll.until(lambda: _clipboard_is(d, code, code), 5, "invite code in the clipboard")
    STATE["code"], STATE["copied_at"] = code, time.monotonic()
    gui.wait_text(d, r"Copied\. The clipboard is cleared in 60 seconds\.")


def _members(d, pool, n):
    m = d.pool(pool)["members"]
    return expect(True, m == n, f"members {m}")


def test_05_join_in_gui_b_while_already_connected(cluster):
    a, b = cluster.gui, cluster.peer
    cluster.pair("pre")                                                          # A and B already connected (G6 path)
    gui.open_window(b)
    gui.nav(b, "Add pool")
    gui.nav(b, "Join with a code")
    gui.fill(b, "Invite code", STATE["code"])
    gui.click(b, "Join pool", role="button")
    for d in (a, b):
        poll.until(lambda d=d: _members(d, SHARED, 2), 120, f"two members of shared on {d.role}",
                   retry_on=(LookupError, eng.EngineError))
    gui.open_pool(a, SHARED)
    gui.wait_row(a, r"^desk-peer\b", 30)                                         # G6: name in A's member list
    gui.open_pool(b, SHARED)
    gui.wait_row(b, r"^desk-gui\b", 30)


def _hidden(d):
    ws = d.desk("windows")
    return expect(True, not any(w["showing"] for w in ws), f"windows {ws}")


def test_06_close_window_keeps_process_and_tray(cluster):
    d = cluster.gui
    gui.open_pool(d, SHARED)
    d.desk("close-window", "blackup")
    poll.until(lambda: _hidden(d), 10, "window hidden", retry_on=gui.RETRY)
    assert d.gui_running()
    assert "Open blackup" in gui.tray_labels(d)
    gui.open_window(d)
    gui.wait_heading(d, "Everything is fine")                                    # "Open blackup" opens the Overview
    for pool in ("solo", SHARED, "pre"):                                         # ... with a row for each of the 3 pools
        gui.wait_row(d, rf"\b{pool}\b.*\bUp to date\b", role="table row")
    assert len(gui.rows(d, "table row")) == 4, gui.rows(d, "table row")          # the devices' names are the first


def test_07_language_and_german_daemon_down(cluster):
    d = cluster.gui
    gui.open_window(d)
    gui.nav(d, "Settings")
    ok = False
    try:
        d.desk("select", "Language", "Deutsch")                                 # saved at once, no "Save"
        gui.wait_text(d, "Übersicht", 10)
        poll.until(lambda: _tray_has(d, "blackup öffnen"), 10, "German tray menu", retry_on=gui.RETRY)
        d.stop_daemon()
        t = gui.wait_tray(d, "Läuft nicht", 5)
        assert "solo – Unbekannt" in [i["label"] for i in t["items"]], t       # G5 in the second language
        gui.wait_text(d, "blackup läuft nicht")
        gui.wait_text(d, reason_re("de"))
        ok = True
    finally:
        _undo(lambda: d.desk("select", "Sprache|Language", "Systemsprache|System language"),
              d.start_daemon, failing=not ok)
    gui.wait_text(d, "Overview", 10)
    assert "Open blackup" in gui.tray_labels(d)


def test_08_clipboard_cleared_after_60s(cluster):
    d = cluster.gui
    left = max(5.0, 75.0 - (time.monotonic() - STATE["copied_at"]))
    poll.until(lambda: _clipboard_is(d, "", STATE["code"]), left, "clipboard emptied 60 s after the copy",
               interval=2)


def _conflict_copies(d, pool):
    """Conflict copies in the pool folder; plain ls skips Syncthing's hidden temp files."""
    return d.sh(f"ls {POOLS}/{pool} | grep sync-conflict || true").split()


def _copies_on(d, pool, want_any):
    cs = _conflict_copies(d, pool)
    return expect(True, bool(cs) == want_any, f"conflict copies on {d.role}: {cs!r}")  # never [] (falsy)


def test_09_resolve_conflict_turns_tray_green(cluster):
    a, b = cluster.gui, cluster.peer
    base = f"{POOLS}/{SHARED}/both.txt"
    a.write(base, "base\n")
    poll.until(lambda: expect(True, b.exists(base), "both.txt on B"), 60, "both.txt on B",
               retry_on=(LookupError, eng.EngineError))
    b.stop_daemon()                                                              # B offline: both edits are concurrent
    try:
        b.write(base, "from b\n")
        time.sleep(2)                                                            # A's edit is the newer one
        a.write(base, "from a\n")
    finally:
        b.start_daemon()
    for d in (a, b):
        poll.until(lambda d=d: _copies_on(d, SHARED, True), 180, f"conflict copy on {d.role}",
                   retry_on=(LookupError, eng.EngineError))
    copy = _conflict_copies(a, SHARED)[0]
    gui.wait_tray(a, "One thing needs you", 120)                                 # counted at most once a minute
    gui.open_window(a)
    gui.nav(a, "Overview")
    gui.open_conflicts(a, SHARED)
    gui.wait_row(a, r"\bboth\.txt In use now\b", 60)                                         # the file's entry in the list
    gui.click(a, "Keep the one in use for all", role="button")
    gui.click(a, "Yes, do it", role="button")                                    # the confirm dialog
    gui.wait_tray(a, "Everything is fine", 15)                                   # Refresh, not the 60 s throttle
    gui.wait_text(a, r"Done for 1 file\.", 10, contains=True)
    poll.until(lambda: _copies_on(b, SHARED, False), 120, "conflict copy gone on B",
               retry_on=(LookupError, eng.EngineError))
    assert a.read(base) == "from a\n", a.read(base)                              # current kept
    stashed = a.sh(f"ls -A {POOLS}/{SHARED}/.stversions 2>/dev/null || true").split()
    assert any(s.startswith(copy.removesuffix(".txt") + "~") for s in stashed), stashed  # the copy kept under its own name


XDG_OPEN = HOME + "/.local/bin/xdg-open"          # first in the PATH; the images have no other one
OPENED = HOME + "/.desk/opened.json"
STAND_IN = f"""#!/usr/bin/python3 -I
import json, os, sys
with open({OPENED!r} + ".tmp", "w") as f:
    json.dump({{"args": sys.argv[1:], "env": dict(os.environ)}}, f)
os.rename({OPENED!r} + ".tmp", {OPENED!r})
"""


def _set_xdg_open(d, script):
    d.write(XDG_OPEN, script)
    d.sh(f"chmod 755 {XDG_OPEN}")


def _appimage_env(d):
    """The names of the variables that only the AppImage has set for the GUI."""
    gui_env = d.sh("tr '\\0' '\\n' </proc/$(pgrep -u bk -x blackup-gui)/environ")
    names = [{line.split("=", 1)[0] for line in env.splitlines()} for env in (gui_env, d.sh("env"))]
    # a shell sets the first four; of XDG_DATA_DIRS the folders of the system stay
    return names[0] - names[1] - {"PWD", "OLDPWD", "SHLVL", "_", "XDG_DATA_DIRS"}


def test_10_open_folder_with_kept_files(cluster):
    d = cluster.gui
    # as the daemon keeps ignored files of a folder that was deleted on another device
    kept = f"{POOLS}/solo/.stversions/.blackup-ignored/" + time.strftime("%Y%m%d-%H%M%S", time.gmtime())
    d.write(f"{kept}/House/plan.tmp", "kept")
    _set_xdg_open(d, "#!/bin/sh\nexit 3\n")                                     # as without a file manager
    gui.open_window(d)
    gui.nav(d, r"Messages( \d+)?")
    row = r"^Files of solo that are not synced were kept\b"
    gui.wait_row(d, row + ".*" + re.escape(kept), 60)
    gui.click_in(d, row, "Open folder")
    failed = r"The folder could not be opened: xdg-open ended with exit status: 3"
    gui.wait_text(d, failed, 15)

    _set_xdg_open(d, STAND_IN)
    gui.click_in(d, row, "Open folder")
    opened = json.loads(poll.until(lambda: d.read(OPENED), 15, "xdg-open started", retry_on=eng.EngineError))
    assert opened["args"] == [kept], opened["args"]
    env, bundled = opened["env"], _appimage_env(d)
    assert {"APPDIR", "LD_LIBRARY_PATH"} <= bundled, bundled                     # else the next line proves nothing
    assert not bundled & set(env), sorted(bundled & set(env))
    assert not [k for k, v in env.items() if "/opt/blackup-gui" in v], env
    gui.wait_gone(d, failed, anchor="Open folder")
