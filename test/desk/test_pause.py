"""Pausing and resuming from the tray, against a peer that was connected
before (spec v0.7.0 §6). A module of its own, so it has containers of its own."""
import re
import time

import pytest

import engine as eng
import gui
import poll
from cluster import POOLS, DeskError, expect

POOL = "road"
QUIET_S = 15                                     # far longer than a file takes while connected
RETRY = (LookupError, DeskError, eng.EngineError)


@pytest.fixture(scope="module", autouse=True)
def resumed(cluster):
    yield
    cluster.gui.cli_text("resume")               # also after a failure; without a pause it does nothing


def _path(name):
    return f"{POOLS}/{POOL}/{name}"


def _wait_file(d, name, timeout):
    poll.until(lambda: expect(True, d.exists(_path(name)), f"no {name}"), timeout, f"{name} on {d.role}",
               retry_on=RETRY)


def test_01_files_arrive_before_the_pause(cluster):
    a, b = cluster.gui, cluster.peer
    cluster.pair(POOL)
    a.write(_path("before-a.txt"), "a")
    b.write(_path("before-b.txt"), "b")
    _wait_file(b, "before-a.txt", 120)           # the link works, both ways
    _wait_file(a, "before-b.txt", 120)
    t = gui.wait_tray(a, "Everything is fine", 60)
    labels = [i["label"] for i in t["items"]]
    for x in ("Pause", "For 1 hour", "Until tomorrow morning", "Until I resume"):
        assert x in labels, labels
    assert "Resume" not in labels, labels


def test_02_pause_from_the_tray_stops_syncing(cluster):
    a, b = cluster.gui, cluster.peer
    a.desk("tray-click", "Until I resume")
    t = gui.wait_tray(a, "Paused until you resume", 30)
    labels = [i["label"] for i in t["items"]]
    assert "Resume" in labels and "Until I resume" not in labels, labels
    assert f"{POOL} – Paused" in labels, labels

    def stopped():                               # until then a file could still slip through
        s = a.cli("status")
        return expect(True, s["paused"] and not s.get("pause_change"), f"status {s}")
    poll.until(stopped, 60, "Syncthing stopped", retry_on=RETRY)
    assert not a.cli("status").get("paused_until")

    a.write(_path("during-a.txt"), "a")
    b.write(_path("during-b.txt"), "b")
    end = time.monotonic() + QUIET_S
    while time.monotonic() < end:
        # a failed look counts as "not there", so look for a file that is there too
        assert b.exists(_path("before-a.txt")) and a.exists(_path("before-b.txt")), "cannot look into the folders"
        assert not b.exists(_path("during-a.txt")), "sent while paused"
        assert not a.exists(_path("during-b.txt")), "received while paused"
        time.sleep(1)
    assert b.daemon_running()                    # nothing arrived because of the pause, not because the peer was gone

    gui.open_window(a)
    gui.wait_heading(a, "Paused until you resume")
    gui.wait_text(a, r"Changes stay on this device and are transferred afterwards\.")
    gui.wait_row(a, rf"\b{POOL}\b.*\bPaused\b.*\bUnknown\b", role="table row")  # this device, then the peer


def test_03_creating_a_pool_is_refused_and_offers_resume(cluster):
    a = cluster.gui
    gui.open_window(a)
    gui.nav(a, "Add pool")
    gui.nav(a, "Create a new pool")
    gui.fill(a, "Name", "refused")
    gui.fill(a, "Folder", f"{POOLS}/refused")
    gui.click(a, "Create pool", role="button")
    refused = r"Syncing is paused\. This does not work while paused\. Resume first, then try again\."
    gui.wait_text(a, refused)
    gui.wait_row(a, refused + r"\s+Resume$", 10, role="notification|alert")   # the button in it, not the sidebar's
    assert [p["name"] for p in a.cli("pool", "list")] == [POOL]


def test_04_resume_from_the_tray_catches_up(cluster):
    a, b = cluster.gui, cluster.peer
    a.desk("tray-click", "Resume")
    _wait_file(b, "during-a.txt", 180)
    _wait_file(a, "during-b.txt", 180)
    t = gui.wait_tray(a, "Everything is fine", 120)
    labels = [i["label"] for i in t["items"]]
    assert "Until I resume" in labels and "Resume" not in labels, labels
    assert not a.cli("status")["paused"]
    gui.open_window(a)
    gui.wait_heading(a, "Everything is fine", 60)
    gui.wait_row(a, rf"\b{POOL}\b.*\bUp to date\b.*\bUp to date\b", 120, role="table row")
    names = re.findall(r"\S+", a.sh(f"ls {POOLS}/{POOL}"))
    assert not [n for n in names if "sync-conflict" in n], names
