"""Hub and network scenarios (spec §5, test_hub_network.py)."""
import re

import pytest

import engine as eng
import gui
import poll
from cluster import HOME, POOLS, DeskError, expect
from marks import fedora_only

POOL = "hn"
DOC = f"{POOLS}/{POOL}/doc.txt"
HUB_PAGE = "Hub & backup"


def _wait_doc(d, text):
    def ok():
        c = d.read(DOC)
        return expect(True, c == text, f"{DOC} holds {c!r}")
    poll.until(ok, 120, f"{text} on {d.role}", retry_on=(LookupError, eng.EngineError))


def _member(h):
    st = h.pool(POOL)["status"]
    return expect(True, st == "member", f"status {st!r}")


@pytest.fixture(scope="module")
def hub(cluster):
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    code = cluster.pair(POOL)
    a.cli_text("pool", "set", POOL, "--keep-versions", "14d")
    for d in (a, b, h):
        d.cli_text("notify", "set", "--disk-min-free", "1%")   # no disk alarms from the host's disk
    h.cli_text("backup", "init", "--target", HOME + "/borg")
    h.cli_text("pool", "join", code)
    poll.until(lambda: _member(h), 120, "hub is a member",
               retry_on=(LookupError, eng.EngineError))
    h.cli_text("device", "addresses", "set", "tcp://hub:22000")
    h.cli_text("pool", "set", POOL, "--keep-versions", "30d")
    h.cli_text("backup", "enable", POOL)
    h.cli_text("notify", "set", "--alarm-after", "30s")
    a.write(DOC, "v1")
    for d in (b, h):
        _wait_doc(d, "v1")
    h.cli_text("backup", "run", POOL, timeout=300)
    b.write(DOC, "v2")                       # a remote change: v1 becomes a local version on A and on the hub
    for d in (a, h):
        _wait_doc(d, "v2")
    a.sh("ssh-keyscan -t ed25519 hub > ~/.ssh/known_hosts 2>/dev/null && test -s ~/.ssh/known_hosts")
    return {"pool": POOL, "code": code, "doc": DOC}


def test_00_hub_fixture(cluster, hub):
    h, a = cluster.hub, cluster.gui
    st = [s for s in h.cli("backup", "status") if s["pool"] == POOL][0]
    assert st["enabled"] and st["archives"] >= 1, st
    local = [f for f in a.cli("pool", "versions", POOL, "doc.txt")["files"] if f["source"] == "local"]
    assert local, "no local version of doc.txt on A"


def test_01_restore_key_line(cluster, hub):
    a, h = cluster.gui, cluster.hub
    gui.open_window(a)
    gui.nav(a, HUB_PAGE)
    gui.fill(a, r"SSH target of the hub \(host, user@host or ssh alias\)", "bk@hub")
    gui.click(a, "Set up", role="button")
    gui.wait_text(a, r"Asks the hub bk@hub\.")

    def key_line():
        v = a.cli("backup", "remote", "show")
        return expect(v.get("authorized_keys_line"), v.get("authorized_keys_line"), f"remote show {v!r}")
    want = poll.until(key_line, 30, "authorized_keys line on A", retry_on=(LookupError, eng.EngineError))
    gui.click(a, "Copy line", role="button")                                     # open until the hub knows the key

    def copied():
        c = a.clipboard().strip()
        return expect(c, c == want.strip(), f"clipboard {c!r}")
    line = poll.until(copied, 5, "authorized_keys line in the clipboard")
    h.run(["bash", "-c", "cat >> ~/.ssh/authorized_keys; chmod 600 ~/.ssh/authorized_keys"], input=line + "\n")

    def hub_versions():
        v = a.cli("pool", "versions", POOL, "doc.txt", timeout=180)
        hs = [f for f in v["files"] if f["source"] == "hub"]
        return expect(hs, hs, f"sources {[f['source'] for f in v['files']]} notes {v['notes']}")
    poll.until(hub_versions, 180, "a hub-sourced version of doc.txt through the copied line",
               retry_on=(LookupError, eng.EngineError))


# The source label of a versions row ("<date> · <source> · <size or files>") as a whole token, so it
# neither depends on the separators nor on the walk order of the flattened row text, but does not
# match "backup" inside a name or path.
BACKUP_SOURCE = r"(?<![\w./-])backup(?![\w./-])"


def test_02_versions_and_dialog_restore(cluster, hub):
    a = cluster.gui
    gui.open_pool(a, POOL)
    gui.tab(a, "Earlier versions")
    gui.wait_heading(a, POOL)                                                    # G8: the name
    gui.fill(a, r"File or folder in the pool \(empty = whole pool\)", "doc.txt")
    gui.click(a, "Show versions", role="button")
    for src in (r"\bon this device\b", r"\bon the hub\b", BACKUP_SOURCE):
        gui.wait_row(a, src, 180)                                               # the source of a version row
    source = r"\bon the hub\b" if cluster.distro == "fedora" else r"\bon this device\b"
    a.sh("rm -rf ~/chosen && mkdir ~/chosen")                                   # --to needs a new or empty folder
    gui.click(a, "a folder I choose", role="radio button")
    gui.click(a, "Choose folder…", role="button")
    assert a.desk("file-dialog", HOME + "/chosen/")["closed"]                    # GTK completes a folder with "/"
    # the chosen folder replaces "No folder chosen." in the fieldset "Restore to". It is part of
    # the fieldset's own text, which its name hides from texts: a whole-word search in the group
    gui.wait_row(a, r"(?:^|\s)" + re.escape(HOME + "/chosen") + r"(?:\s|$)", role="panel")
    a.desk("click-in", "list item", source, "button", "Restore")                # the row button restores at once
    gui.wait_text(a, "Restored to", 300, contains=True)

    def restored():
        c = a.sh("find ~/chosen -type f -name doc.txt -exec cat {} +")
        return expect(True, c == "v1", f"restored content {c!r}")
    poll.until(restored, 30, "restored doc.txt holds v1", retry_on=(LookupError, eng.EngineError))


@fedora_only
def test_03_statistics_bars_have_text(cluster, hub):
    a = cluster.gui
    gui.open_pool(a, POOL)
    gui.tab(a, "Activity")
    gui.tab(a, "Statistics")
    day = r".+: \d+ here, \d+ from others"

    def bars():
        found = gui.texts(a, day)          # only the role="img" day elements carry this text (aria-label)
        return expect(found, len(found) == 7, f"day texts {found!r}")
    poll.until(bars, 30, "seven statistics bars with an accessible text (G7)", retry_on=gui.RETRY)


ONLY_ON_HUB = re.escape("These settings can only be changed on the hub (blackup backup remote-settings allow).")
SAVE = "Save backup settings"


def _open_settings(a):
    """The hub's settings of the pool, folded on a freshly opened page."""
    gui.nav(a, "Overview")
    gui.nav(a, HUB_PAGE)
    poll.until(lambda: gui.click(a, f"Backup settings of {POOL}", role="button"), 120,
               "the hub's row of the pool", retry_on=gui.RETRY)                  # there once the hub has answered


def _save_button(d, timeout=10):
    """The save button, also when scrolled out of view (texts lists only
    showing elements; find falls back to the scrolled-out ones)."""
    return d.desk("find", "button", SAVE, "--timeout", timeout)


def _no_save_button(d):
    try:
        b = _save_button(d, timeout=2)
    except DeskError as e:
        if e.info.get("error") == "not_found":
            return True
        raise
    raise AssertionError(f"save button present: {b!r}")


def settings_entries(h):
    return [e for e in h.cli("backup", "log", POOL, "--limit", "0") if "changed the settings" in e.get("message", "")]


@fedora_only
def test_04_remote_settings_deny_is_read_only(cluster, hub):
    # deny is the hub's default, the state the fixture leaves: nothing to undo
    a, h = cluster.gui, cluster.hub
    h.cli_text("backup", "remote-settings", "deny")
    gui.open_window(a)
    _open_settings(a)
    gui.wait_text(a, ONLY_ON_HUB)
    f = a.desk("find", "entry", "Daily backups to keep")
    assert not f["editable"] or f["read_only"], f
    assert _no_save_button(a)


@fedora_only
def test_05_remote_settings_allow_one_save(cluster, hub):
    a, h = cluster.gui, cluster.hub
    try:
        h.cli_text("backup", "remote-settings", "allow", "--min-keep-daily", "7")
        before = len(settings_entries(h))
        _open_settings(a)                                                        # fresh view: loads "allowed"
        poll.until(lambda: _save_button(a), 30, "the save button of the hub form", retry_on=gui.RETRY)
        gui.fill(a, "Daily backups to keep", "9")
        gui.click(a, SAVE, role="button")                                         # scrolls it into view
        gui.wait_text(a, r"Saved on the hub\.", 120)

        def one_more():
            es = settings_entries(h)
            return expect(es[0] if es else None, len(es) == before + 1,             # backup log: newest first
                          f"{len(es)} settings entries, before {before}: {es[:2]!r}")
        entry = poll.until(one_more, 60, "one settings entry in the hub's backup log",
                           retry_on=(LookupError, eng.EngineError))
        assert re.search(r"\bkeep_daily \d+ → 9\b", entry["message"]), entry
    finally:
        h.cli_text("backup", "remote-settings", "deny")                          # back to the hub's default


ALARM_TITLE = f"Backup of {POOL} is failing"


def unresolved_hub_alarm(a):
    alarms = a.cli("notify", "status", timeout=120)["alarms"]
    hit = next((x for x in alarms if x.get("on_hub") and not x.get("resolved") and x.get("title") == ALARM_TITLE), None)
    return expect(hit, hit, f"alarms {[(x.get('title'), x.get('on_hub'), x.get('resolved')) for x in alarms]!r}")


def _hub_alarm(h, alarm_id):
    return next((x for x in h.cli("notify", "status")["alarms"] if x["id"] == alarm_id), {})


def _alarm_line(a):
    gui.nav(a, r"Messages( \d+)?")                                               # the link carries a badge count
    gui.tab(a, "Now")
    row = gui.wait_row(a, r"(?s)" + re.escape(ALARM_TITLE) + r".*\bProblem since\b", 60)
    line = re.search(r"Problem since .+?(?=\s+(?:" + re.escape(ALARM_TITLE) + r"|Go to|Acknowledge|acknowledged)\b|$)",
                     row, re.S)                                                  # the line of THIS row, once
    assert line, row
    return line.group(0).strip()


@fedora_only
def test_06_hub_alarm_one_line_seen_once_ack(cluster, hub):
    a, h = cluster.gui, cluster.hub
    gui.wait_tray(a, "Everything is fine", 60)                                   # so the alarm is what turns it below
    try:
        h.sh("chmod 000 ~/borg")                                                 # bk is not root: borg is locked out
        h.run(["blackup", "backup", "run", POOL], check=False, timeout=300)
        alarm = poll.until(lambda: unresolved_hub_alarm(a), 150, "hub alarm seen from A (alarm-after 30s)",
                           interval=5, retry_on=(LookupError, eng.EngineError))
        assert "\n" not in alarm["text"], alarm                                  # G11: one line in the daemon too
        gui.open_window(a)
        gui.nav(a, "Overview")
        line = _alarm_line(a)
        assert "Traceback" not in line and len(line) < 300, line                # G11: one short line
        key = "hub:" + alarm["id"]

        def listed_once():
            ks = a.gui_state().get("notified_alarms", [])
            return expect(True, ks.count(key) == 1, f"notified_alarms {ks!r}")
        gui.quit_gui(a)
        gui.restart_gui(a)                                                       # the start loads the alarms at once
        poll.until(listed_once, 60, "gui-state.json lists the hub alarm once")
        gui.quit_gui(a)
        gui.restart_gui(a)
        gui.wait_tray(a, "One thing needs you", 60)                              # without any page asking the hub
        assert f"{POOL} – Needs you" in gui.tray_labels(a), gui.tray_labels(a)
        gui.open_window(a)
        gui.wait_heading(a, "One thing needs you")                               # in view, unlike the row below
        on_overview = "^" + re.escape("On the hub: " + ALARM_TITLE) + r"\b"
        gui.wait_row(a, on_overview + r".*\bProblem since\b", 60)                # "What needs you"
        a.desk("click-in", "list item", on_overview, "link", "View")
        gui.wait_heading(a, "Messages")
        _alarm_line(a)                                                           # the restarted GUI has loaded it
        ks = a.gui_state()["notified_alarms"]
        assert ks.count(key) == 1, ks                                            # ... and did not list it again
        a.desk("click-in", "list item", re.escape(alarm["title"]), "link", "Go to Hub & backup")
        gui.wait_heading(a, HUB_PAGE)                                            # where the cause is
        _alarm_line(a)
        a.desk("click-in", "list item", re.escape(alarm["title"]), "button", "Acknowledge")
        gui.wait_row(a, re.escape(alarm["title"]) + r".*\backnowledged\b", 60)
        gui.wait_tray(a, "Everything is fine", 30)                               # it no longer needs anybody
        gui.nav(a, "Overview")
        gui.wait_heading(a, "Everything is fine")

        def acked_on_hub():
            x = _hub_alarm(h, alarm["id"])
            return expect(True, x.get("acked"), f"hub alarm {x!r}")
        poll.until(acked_on_hub, 60, "the hub shows the alarm as read", retry_on=(LookupError, eng.EngineError))
    finally:
        h.sh("chmod 700 ~/borg")
        h.run(["blackup", "backup", "run", POOL], check=False, timeout=300)

    def healed():                                                                # the next tests start clean
        st = [s for s in h.cli("backup", "status") if s["pool"] == POOL][0]
        x = _hub_alarm(h, alarm["id"])
        return expect(True, not st.get("failing_since") and (not x or x.get("resolved")),  # gone or resolved
                      f"status failing_since={st.get('failing_since')!r} last_error={st.get('last_error')!r}, alarm {x!r}")
    poll.until(healed, 120, "the hub's backup works again and its alarm is resolved",
               retry_on=(LookupError, eng.EngineError))


def conflict_files(d):
    return d.sh(f"ls {POOLS}/{POOL} | grep sync-conflict || true").split()


def conflict_notes(d):
    return [n for n in d.notifications() if n["summary"] == f"blackup: conflict in {POOL}"]


# B's row in A's member list (name, "Online" or when it was last seen, sync
# state; MemberList.svelte): B "Offline", or still "Online" with the
# member.behind text, whichever the GUI shows first (R9: Syncthing keeps a
# disconnected peer online for 43 to 417 s)
PEER_GONE = r"^desk-peer\s+(?:Last seen .+? Offline\b|Online\s+\S+: \d+ files \(.+?\) missing\b)"


@fedora_only
def test_07_peer_offline_while_running(cluster, hub):
    a, b = cluster.gui, cluster.peer
    base = f"{POOLS}/{POOL}"
    a.write(f"{base}/both.txt", "base")
    poll.until(lambda: b.exists(f"{base}/both.txt"), 60, "base on B")
    before = len(conflict_notes(a))
    b.disconnect()
    try:
        a.write(f"{base}/only-a.txt", "a")
        b.write(f"{base}/only-b.txt", "b")
        a.write(f"{base}/both.txt", "from a")
        b.write(f"{base}/both.txt", "from b")
        gui.open_pool(a, POOL)
        gui.wait_row(a, PEER_GONE, 450)
        # the outage was real while the row was seen: A's name stops resolving on B (spec §3;
        # not under the drop mode, where names still resolve), B's file is not on A
        if eng.NET_MODE != "drop":
            assert b.run(["getent", "hosts", "gui"], check=False).returncode != 0, "B still resolves gui"
        assert not a.exists(f"{base}/only-b.txt"), "only-b.txt reached A during the outage"
    finally:
        b.connect()
    for f in ("only-a.txt", "only-b.txt"):
        for d in (a, b):
            poll.until(lambda d=d, f=f: d.exists(f"{base}/{f}"), 180, f"{f} on {d.role}")

    def conflicts():
        cs = conflict_files(a)
        return expect(cs, cs, f"files {a.sh(f'ls {base}').split()!r}")
    poll.until(conflicts, 180, "conflict copy on A", retry_on=(LookupError, eng.EngineError))
    gui.open_conflicts(a, POOL)
    gui.wait_row(a, r"^both\.txt\b", 60)                                         # the file's entry in the conflict list

    def one_note():
        ns = conflict_notes(a)
        return expect(ns[-1], len(ns) == before + 1, f"{len(ns)} conflict notifications, before {before}: {ns[-2:]!r}")
    note = poll.until(one_note, 60, "one conflict notification")
    assert re.fullmatch(r"both\.txt was changed on two devices at the same time\. .*", note["body"]), note
    for c in conflict_files(a):
        a.sh(f"rm -f {base}/{c}")
    gui.wait_tray(a, "Everything is fine", 180)
    gui.wait_tray(b, "Everything is fine", 180)

    def converged():
        ca, cb = a.read(f"{base}/both.txt"), b.read(f"{base}/both.txt")
        return expect(True, ca == cb, f"A {ca!r}, B {cb!r}")
    poll.until(converged, 60, "both.txt converged", retry_on=(LookupError, eng.EngineError))
    assert len(conflict_notes(a)) == before + 1, conflict_notes(a)               # exactly one


# "Hub & backup" has a box of its own for a hub that ssh cannot reach
# (model.ErrHubUnreachable, code hub_unreachable).
HUB_ERROR = "The hub cannot be reached"


def _hub_row(d, timeout):
    """The "on the hub" version row, also when scrolled out of view (find
    falls back to scrolled-out elements)."""
    return d.desk("find", "list item", r".*\bon the hub\b.*", "--timeout", timeout)


def _no_hub_row(d):
    try:
        r = _hub_row(d, 2)
    except DeskError as e:
        if e.info.get("error") == "not_found":
            return True
        raise
    raise AssertionError(f"a hub version row during the outage: {r!r}")


@fedora_only
def test_08_hub_silent_outage(cluster, hub):
    a, h = cluster.gui, cluster.hub
    h.drop()
    try:
        gui.open_pool(a, POOL)
        gui.tab(a, "Earlier versions")
        gui.fill(a, r"File or folder in the pool \(empty = whole pool\)", "doc.txt")
        gui.click(a, "Show versions", role="button")
        gui.wait_text(a, r"\bhub not reachable\b", 90, contains=True)           # the listing's note, no hang
        gui.wait_row(a, r"\bon this device\b", 30)
        assert _no_hub_row(a)
        gui.nav(a, HUB_PAGE)
        gui.wait_text(a, HUB_ERROR, 90)                                         # translated error heading
        gui.wait_text(a, r"\bhub not reachable\b", 30, contains=True)
    finally:
        h.undrop()
    gui.open_pool(a, POOL)
    gui.tab(a, "Earlier versions")
    gui.fill(a, r"File or folder in the pool \(empty = whole pool\)", "doc.txt")

    def hub_listed():                      # ssh and Syncthing need a moment after the outage: list again
        gui.click(a, "Show versions", role="button")
        try:
            return gui.wait_row(a, r"\bon the hub\b", 20)
        except poll.Timeout:
            return None
    poll.until(hub_listed, 180, "hub versions listed again after the outage", retry_on=gui.RETRY)
    assert _hub_row(a, 10)                 # the absence check above can fail: it finds this row
