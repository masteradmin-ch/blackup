"""Finding and bringing back earlier versions in the window, with a real peer
and a real hub with borg."""
import re

import pytest

import engine as eng
import gui
import poll
from cluster import POOLS, DeskError, expect

POOL = "attic"
MANY = 500                                       # as many rows as the list shows at once
CLOCK = r"\d+:\d\d(?::\d\d)? [AP]M"
RETRY = (LookupError, DeskError, eng.EngineError)


def _path(name):
    return f"{POOLS}/{POOL}/{name}"


def _everywhere(devices, contents):
    """contents: what each file holds, None: it is not there."""
    for d in devices:
        for name, text in contents.items():
            if text is None:
                d.wait_absent(_path(name))
            else:
                d.wait_content(_path(name), text)


def _clock(d):
    """The time of day in the words of the window."""
    return d.sh("LC_ALL=C date '+%-I:%M %p'").strip()


@pytest.fixture(scope="module")
def pool(cluster):
    """One backup, and only that one: what is changed later is not in it."""
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    code = cluster.pair(POOL)
    a.cli_text("pool", "set", POOL, "--keep-versions", "7d")
    h.cli_text("backup", "set", "--quiet", "1d", "--max-interval", "2d")
    cluster.add_hub(POOL, code)
    first = {
        "papers/budget.txt": "budget 1", "papers/2025/invoice-4711.txt": "invoice", "papers/other.txt": "other",
        "plans/same.txt": "same", "plans/kitchen.txt": "kitchen 1", "plans/garden.txt": "garden 1",
        "plans/roof.txt": "roof", "letter.txt": "letter 1", "diary.txt": "diary 1",
    }
    for name, text in first.items():
        a.write(_path(name), text)
    a.sh(f"mkdir {_path('many')} && cd {_path('many')} && for i in $(seq -w 1 {MANY}); do echo $i > page-$i.txt; done")
    _everywhere((b, h), first)
    for d in (b, h):
        poll.until(lambda d=d: expect(True, len(d.sh(f"ls {_path('many')}").split()) == MANY, "not all there"),
                   120, f"{MANY} files on {d.role}", retry_on=RETRY)
    a.cli_text("backup", "remote", "set", "bk@hub")
    cluster.allow_gui(a.cli("backup", "remote", "show")["authorized_keys_line"])
    clocks = {_clock(a)}
    h.cli_text("backup", "run", POOL, timeout=300)
    clocks.add(_clock(a))                        # the minute may have changed in between
    st = [s for s in h.cli("backup", "status") if s["pool"] == POOL][0]
    assert st["archives"] == 1, st
    return {"backup_at": "(?:" + "|".join(sorted(clocks)) + ")"}


def _older_state(a, new):
    """new: a file that the folder shown has now, and did not have then."""
    gui.wait_row(a, gui.file_row(new))
    gui.click(a, "Older state", role="button", timeout=60)
    gui.wait_text(a, "This is how the pool looked on .+")

    # The banner is there at once, but the rows are the old ones, on which a click does nothing, until
    # the answer has come.
    def then():
        rows = [r for r in gui.rows(a) if re.match("(?:File|Folder) ", r)]
        return expect(True, rows and not any(re.search(gui.file_row(new), r) for r in rows), rows)
    poll.until(then, 30, f"the rows of then, without {new}", retry_on=RETRY)


def test_01_deleted_on_the_peer_comes_back(cluster, pool):
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    name = "papers/budget.txt"
    changed = b.sh(f"stat -c %Y {_path(name)}")
    b.sh(f"rm {_path(name)} {_path('papers/2025/invoice-4711.txt')}")
    _everywhere((a, h), {name: None, "papers/2025/invoice-4711.txt": None})

    gui.open_versions(a, POOL)
    gui.open_folder(a, "papers")
    # first "Not on this device yet" or "Deleted" alone may show, until the hub has been asked again
    gui.wait_row(a, gui.file_row("budget.txt") + rf".*\bDeleted (?:today|yesterday), {CLOCK}", 150)
    assert not re.search("Deleted", gui.wait_row(a, gui.file_row("other.txt")))

    gui.open_history(a, "budget.txt")
    gui.click_in(a, gui.version("on this device"), "Bring back")
    title = r"\bBring back " + gui.quoted(name) + r"\s*\?"
    q = gui.wait_question(a, title)
    assert "The file comes back to its old place" in q and "all devices in the pool" in q, q
    a.stays(_path(name), None)                   # nothing before the answer
    gui.answer(a, title, "Bring back")
    gui.wait_status(a, gui.quoted(name) + " is back", 60)
    _everywhere((a, b, h), {name: "budget 1"})
    for d in (a, b):
        assert d.sh(f"stat -c %Y {_path(name)}") == changed, f"another time on {d.role}"
    # its row is an ordinary one again
    gui.wait_row(a, gui.file_row("budget.txt") + r"(?!.*(?:Deleted|Not on this device yet))")


def test_02_folder_goes_back_to_the_backup(cluster, pool):
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    b.write(_path("plans/kitchen.txt"), "kitchen 2, changed on the peer")
    a.write(_path("plans/garden.txt"), "garden 2, changed here")
    b.write(_path("plans/cellar.txt"), "new")
    a.sh(f"rm {_path('plans/roof.txt')}")
    after = {"plans/kitchen.txt": "kitchen 2, changed on the peer", "plans/garden.txt": "garden 2, changed here",
             "plans/cellar.txt": "new", "plans/roof.txt": None, "plans/same.txt": "same"}
    _everywhere((a, b, h), after)

    gui.open_versions(a, POOL)
    gui.open_folder(a, "plans")
    _older_state(a, "cellar.txt")
    shown = gui.wait_row(a, gui.file_row("roof.txt"))
    assert "Deleted" not in shown, shown         # it was there then
    _everywhere((a,), after)                     # only looked at

    gui.click(a, "Reset folder", role="button", timeout=60)
    title = r"\bReset " + gui.quoted("plans") + r"\s*\?"
    q = gui.wait_question(a, title)
    for line in (r"The state of .+ is used\.", r"\b1 file comes back\.", r"\b2 files get their old content again\.",
                 r"\b1 file already matches and stays untouched\.", r"\b1 file did not exist then\. It stays and is not deleted\.",
                 r"This applies to all devices in the pool\.", r"for up to 7 days\b"):
        assert re.search(line, q), f"{line!r} is not in {q!r}"
    assert "cannot be restored" not in q, q
    gui.answer(a, title, "Reset")
    gui.wait_status(a, gui.quoted("plans") + " is reset", 120)
    _everywhere((a, b, h), {"plans/kitchen.txt": "kitchen 1", "plans/garden.txt": "garden 1",
                            "plans/cellar.txt": "new", "plans/roof.txt": "roof", "plans/same.txt": "same"})
    names = ["cellar.txt", "garden.txt", "kitchen.txt", "roof.txt", "same.txt"]
    for d in (a, b, h):                          # and nothing else
        found = sorted(d.sh(f"ls -A {_path('plans')}").split())
        assert found == names, f"{d.role}: {found}"
    kept = a.sh(f"cat {_path('.stversions')}/plans/*")                    # as the question promised
    assert "kitchen 2, changed on the peer" in kept and "garden 2, changed here" in kept, kept


def test_03_copy_next_to_it(cluster, pool):
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    stamp = a.sh(f"date -r {_path('letter.txt')} +%Y-%m-%d_%H-%M").strip()        # the version's own time
    b.write(_path("letter.txt"), "letter 2")
    _everywhere((a, h), {"letter.txt": "letter 2"})

    gui.open_versions(a, POOL)
    gui.open_history(a, "letter.txt")
    gui.click_in(a, gui.version("on this device"), "Copy next to it")
    copy = f"letter_{stamp}.txt"
    gui.wait_status(a, "The copy is next to the original: " + gui.quoted(copy), 60)
    gui.wait_row(a, gui.file_row(copy), 5)       # at once: not only with the next refresh, after up to a minute
    _everywhere((a, b, h), {copy: "letter 1", "letter.txt": "letter 2"})
    for d in (a, b):
        names = d.sh(f"ls {_path('')}").split()
        assert [n for n in names if n.startswith("letter")] == sorted(["letter.txt", copy]), names


def test_04_search_finds_a_deleted_file(cluster, pool):
    a = cluster.gui
    gui.open_versions(a, POOL)
    gui.fill(a, "Search the whole pool", "VOICE-47")                      # a part of the name, whatever the case
    row = gui.wait_row(a, gui.file_row("invoice-4711.txt"), 30)
    assert re.search(r"\bin papers / 2025\b.*\bDeleted\b", row), row
    assert "budget" not in " ".join(r for r in gui.rows(a) if re.match("File", r))
    gui.open_history(a, "invoice-4711.txt")
    gui.wait_row(a, gui.version("on this device"))


def test_05_without_the_hub(cluster, pool):
    a, b, h = cluster.gui, cluster.peer, cluster.hub
    a.write(_path("diary.txt"), "diary 2")       # changed here: only the hub has the version before
    a.write(_path("note.txt"), "note")           # in no backup
    _everywhere((b, h), {"diary.txt": "diary 2", "note.txt": "note"})
    list_from = gui.HUB_AWAY + r".*\blist\b.*\b" + pool["backup_at"]     # the time of the last backup
    gui.open_versions(a, POOL)
    gui.open_history(a, "diary.txt")
    hubs = gui.version("(?:on the hub|in the backup)")
    assert "Not possible" not in gui.wait_row(a, hubs)

    h.disconnect()
    try:
        # asked again every minute
        gui.wait_status(a, list_from, 150)
        gui.wait_row(a, hubs + r".*\bNot possible right now\b")
        for button in ("Copy next to it", "Reset"):
            with pytest.raises(DeskError) as e:
                gui.click_in(a, hubs, button, timeout=2)
            assert e.value.info["error"] == "disabled", e.value

        _older_state(a, "note.txt")              # browsing goes on, also in the past
        gui.open_folder(a, "plans")
        gui.wait_row(a, gui.file_row("roof.txt"))
        rows = gui.rows(a)                       # it is the past, not the present
        assert not [r for r in rows if re.search(gui.file_row("cellar.txt"), r)], rows
        gui.click(a, "Back to now", role="button")
        gui.wait_row(a, gui.file_row("cellar.txt"))
        gui.click(a, POOL, role="button")        # the folder above

        gui.open_history(a, "letter.txt")        # what is on this device can be reset
        gui.click_in(a, gui.version("on this device"), "Reset")
        title = r"\bReset " + gui.quoted("letter.txt") + r"\s*\?"
        gui.wait_question(a, title)
        gui.answer(a, title, "Reset")
        gui.wait_status(a, gui.quoted("letter.txt") + " is reset", 60)
        _everywhere((a, b), {"letter.txt": "letter 1"})
    finally:
        h.connect()

    def notice_gone():
        shown = [r for r in gui.rows(a, gui.STATUS) if re.search(list_from, r, re.I)]
        # the button may be scrolled out, but the tab must be there: else nothing would be shown either
        tab = "State: now" in gui.rows(a, "combo box")
        return expect(True, tab and not shown, f"the tab is there: {tab}, still shown: {shown}")
    poll.until(notice_gone, 180, "the notice about the hub gone", retry_on=RETRY)
    gui.open_history(a, "diary.txt")
    gui.click_in(a, hubs, "Reset")
    title = r"\bReset " + gui.quoted("diary.txt") + r"\s*\?"
    gui.wait_question(a, title)
    gui.answer(a, title, "Reset")
    gui.wait_status(a, gui.quoted("diary.txt") + " is reset", 60)
    _everywhere((a, b, h), {"diary.txt": "diary 1", "letter.txt": "letter 1"})


def test_06_row_far_down_is_reachable(cluster, pool):
    a = cluster.gui
    gui.open_versions(a, POOL)
    gui.open_folder(a, "many")

    def buttons():
        # the names of the buttons, which a screen reader reads out
        found = a.desk("names", "button", r"page-\d+\.txt", timeout=120)
        return expect(found, len(found) == MANY, f"{len(found)} of {MANY} rows, the last {found[-1:]}")
    poll.until(buttons, 90, "every row in the accessibility tree", retry_on=RETRY)
    last = f"page-{MANY}.txt"
    assert not a.desk("find", "button", re.escape(last))["showing"]       # it is out of view
    gui.click(a, "History of " + re.escape(last), role="button")          # though out of view, it can be pressed
    gui.wait_text(a, "No earlier versions are known.")                    # its history is open, and in view
    assert a.desk("find", "button", re.escape(last))["showing"]
