"""Update from the GUI (v0.6 spec 5.2): the installed AppImage and daemon are
replaced from a stand-in for GitHub inside the container (own CA, own hosts
entries), so blackup itself runs exactly as on a user's device."""
import hashlib
import os
import subprocess

import gui
import poll
import pytest
from cluster import HOME, expect

REPO = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..")
BIN = HOME + "/.local/bin"
OLD, NEW, BROKEN = "v90.0.0", "v90.1.0", "v90.2.0"
SERVER = """
import http.server, ssl
s = http.server.ThreadingHTTPServer(("127.0.0.1", 443),
    lambda *a: http.server.SimpleHTTPRequestHandler(*a, directory="/srv/github/www"))
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
c.load_cert_chain("/srv/github/cert.pem", "/srv/github/key.pem")
s.socket = c.wrap_socket(s.socket, server_side=True)
s.serve_forever()
"""
# behind the AppImage's own data: the same program, but another file
MARK = b"\nnew release\n"
BROKEN_DAEMON = """#!/bin/sh
case $1 in
version) echo '{"version":"%s"}' ;;
*) exit 1 ;;
esac
""" % BROKEN


def _write(path, data, mode=0o644):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "wb") as f:
        f.write(data if isinstance(data, bytes) else data.encode())
    os.chmod(path, mode)


def _read(path):
    with open(path, "rb") as f:
        return f.read()


def _build(version, out):
    subprocess.run(["go", "build", "-ldflags", "-X github.com/masteradmin-ch/blackup/internal/version.Version=" + version,
                    "-o", out, "./cmd/blackup"], cwd=REPO, env=dict(os.environ, CGO_ENABLED="0"), check=True, timeout=300)
    return _read(out)


def _publish(d, version):
    """Makes version the latest release of the stand-in."""
    d.sh(f"cd /srv/github/www/repos/masteradmin-ch/blackup/releases && echo '{{\"tag_name\":\"{version}\"}}' >latest", user="root")


@pytest.fixture(scope="module")
def dev(cluster, tmp_path_factory):
    d, tmp = cluster.gui, tmp_path_factory.mktemp("update")
    root = str(tmp / "github")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes",
                    "-days", "2", "-subj", "/CN=desk-e2e", "-addext", "subjectAltName=DNS:github.com,DNS:api.github.com",
                    "-keyout", root + "-key.pem", "-out", root + "-cert.pem"], check=True, capture_output=True, timeout=30)
    for src, dst in (("-key.pem", "/key.pem"), ("-cert.pem", "/cert.pem")):
        _write(root + dst, _read(root + src))
    _write(root + "/server.py", SERVER)
    _write(root + "/www/repos/masteradmin-ch/blackup/releases/latest", "{}")
    appimage = os.path.join(REPO, os.environ.get("APPIMAGE", "bin/blackup-gui.AppImage"))
    common = {"blackup.service.in": _read(REPO + "/packaging/systemd/blackup.service.in"),
              "blackup-gui.desktop.in": _read(REPO + "/packaging/desktop/blackup-gui.desktop.in"),
              "blackup-gui.png": b"png", "blackup-gui-linux-amd64.AppImage": _read(appimage) + MARK}
    for version, program in ((NEW, _build(NEW, str(tmp / "new"))), (BROKEN, BROKEN_DAEMON.encode())):
        files = dict(common, **{"blackup-linux-amd64": program})
        files["SHA256SUMS"] = "".join(f"{hashlib.sha256(b).hexdigest()}  {n}\n" for n, b in files.items()).encode()
        for n, b in files.items():
            _write(f"{root}/www/masteradmin-ch/blackup/releases/download/{version}/{n}", b)
    _build(OLD, str(tmp / "old"))

    def cp(src, dst):
        d.engine.call([d.engine.name, "cp", src, f"{d.container}:{dst}"], timeout=120)
    gui.quit_gui(d)
    d.stop_daemon()
    cp(root, "/srv/github")
    cp(str(tmp / "old"), "/srv/github/blackup")
    cp(appimage, "/srv/github/blackup-gui")
    d.sh(f"""set -e
install -o bk -g bk -m 755 /srv/github/blackup /srv/github/blackup-gui {BIN}/
echo '127.0.0.1 github.com api.github.com' >>/etc/hosts
found=
for b in /etc/ssl/certs/ca-certificates.crt /etc/pki/tls/certs/ca-bundle.crt; do
  if [ -e "$b" ]; then cat /srv/github/cert.pem >>"$b"; found=1; fi
done
[ -n "$found" ] || {{ echo 'no CA bundle' >&2; exit 1; }}
setsid -f python3 -I /srv/github/server.py >/srv/github/log 2>&1 </dev/null""", user="root", timeout=120)
    d.start_daemon()
    d.sh(f"APPIMAGE_EXTRACT_AND_RUN=1 setsid -f {BIN}/blackup-gui >>$HOME/.desk/gui.log 2>&1 </dev/null")
    d.wait_ready()
    _publish(d, NEW)
    return d


def _gui_pids(d):
    return set(d.sh("pgrep -u bk -x blackup-gui || true").split())


def _installed(d):
    return d.cli("version")["version"], d.cli("status")["version"]


def test_01_a_new_version_is_offered_once(cluster, dev):
    d = dev
    assert _installed(d) == (OLD, "blackup " + OLD)
    gui.open_window(d)
    gui.nav(d, "Settings")
    d.desk("find", "paragraph", r"Not checked yet\.", "--timeout", 30)      # "Updates" is below the fold
    gui.click(d, "Check now", role="button")
    gui.wait_text(d, f"Version {NEW} is available")
    assert not [n for n in d.notifications() if NEW in str(n)]              # the daily check is off
    gui.click(d, "Look for a new version once a day", role="check box")
    poll.until(lambda: expect(True, [n for n in d.notifications() if NEW in str(n)], "no notification"), 30,
               "notification about the new version", retry_on=gui.RETRY)
    gui.nav(d, "Overview")
    gui.wait_heading(d, r"No pools yet\.")                                  # "Settings" says the same, so be there first
    gui.wait_text(d, f"Version {NEW} is available")
    assert len([n for n in d.notifications() if NEW in str(n)]) == 1


def test_02_update_replaces_daemon_and_gui(cluster, dev):
    d = dev
    gui.click(d, "Update now", role="button")
    gui.wait_text(d, f"blackup {NEW} is installed", 120)
    assert _installed(d) == (NEW, "blackup " + NEW)
    gui.wait_gone(d, "blackup is not running", f"blackup {NEW} is installed")
    assert d.sh(f"tail -c {len(MARK)} {BIN}/blackup-gui") == MARK.decode()
    old = _gui_pids(d)
    assert old                                                              # never restarts by itself
    gui.click(d, "Restart window", role="button")
    poll.until(lambda: expect(True, _gui_pids(d) and not _gui_pids(d) & old, f"{_gui_pids(d)}, before {old}"), 60,
               "new GUI process", retry_on=gui.RETRY)
    d.wait_ready()

    def shown():
        ws = d.desk("windows")
        return expect(True, any(w["showing"] for w in ws), f"windows {ws}")
    poll.until(shown, 60, "window of the new GUI", retry_on=gui.RETRY)
    gui.wait_heading(d, r"No pools yet\.", 30)                              # the overview, connected
    gui.wait_gone(d, "Version .+ is available", r"No pools yet\.")


def test_03_a_broken_version_goes_back(cluster, dev):
    d = dev
    _publish(d, BROKEN)
    gui.nav(d, "Settings")
    gui.click(d, "Check now", role="button")
    gui.wait_text(d, f"Version {BROKEN} is available")
    gui.click(d, "Update now", role="button")
    gui.wait_text(d, "The update did not work", 120)
    gui.wait_text(d, rf"Version {NEW} is back and running\. Nothing is lost\.")
    assert _installed(d) == (NEW, "blackup " + NEW)
    gui.wait_tray(d, "(?!Not running).+", 30)
    assert not d.sh(f"ls {BIN} | grep -F .new || true").strip()
