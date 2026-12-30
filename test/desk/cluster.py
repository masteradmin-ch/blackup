"""Host-side model of one desk-e2e compose project (spec §3)."""
import json
import os
import shlex
import subprocess
import time

import engine as eng
import poll

HERE = os.path.dirname(os.path.abspath(__file__))
HOME = "/home/bk"
POOLS = HOME + "/pools"
RESTORE = HOME + "/restore"
GUI_STATE = HOME + "/.local/state/blackup/gui-state.json"
DESK = "/opt/desk/desk.py"
CTL = "/opt/desk/image/ctl.sh"
COMPOSE = os.path.normpath(os.path.join(HERE, "..", "..", "scripts", "e2e", "desk", "compose.yaml"))


class DeskError(AssertionError):
    def __init__(self, info):
        self.info = info
        super().__init__(f"{info.get('error')}: {info.get('message')} candidates={info.get('candidates', [])}")


def expect(value, ok, seen):
    """Return value if ok, else raise LookupError(seen): poll.until then
    reports what was observed as its last value (spec §6)."""
    if not ok:
        raise LookupError(seen)
    return value


def other(distro):
    return {"fedora": "debian", "debian": "fedora"}[distro]


class Device:
    def __init__(self, role, container, engine, network):
        self.role, self.container, self.engine, self.network = role, container, engine, network
        self._ip = None                            # address before disconnect(), for connect()

    def run(self, argv, timeout=60, check=True, user="bk", input=None):
        argv = eng.exec_argv(self.engine.name, self.container, argv, user=user, stdin=input is not None)
        return self.engine.call(argv, timeout=timeout, check=check, input=input)

    def sh(self, script, timeout=60, check=True, user="bk"):
        return self.run(["bash", "-c", script], timeout=timeout, check=check, user=user).stdout

    def cli(self, *args, timeout=60):
        return json.loads(self.run(["blackup", *args, "--json"], timeout=timeout).stdout)

    def cli_text(self, *args, timeout=60):
        return self.run(["blackup", *args], timeout=timeout).stdout

    def desk(self, *args, timeout=60):
        p = self.run(["python3", "-I", DESK, *[str(a) for a in args]], timeout=timeout, check=False)
        lines = p.stdout.strip().splitlines()
        try:
            out = json.loads(lines[-1])
        except (ValueError, IndexError):
            raise DeskError({"error": "internal", "message": f"no JSON from desk.py: {p.stdout!r} {p.stderr[-500:]!r}"})
        if not out.get("ok"):
            raise DeskError(out)
        return out["result"]

    def write(self, path, content):
        d = shlex.quote(os.path.dirname(path))
        self.run(["bash", "-c", f"mkdir -p {d} && cat > {shlex.quote(path)}"], input=content)

    def read(self, path):
        return self.run(["cat", path]).stdout

    def exists(self, path):
        return self.run(["test", "-e", path], check=False).returncode == 0

    def wait_content(self, path, text, timeout=120):
        def ok():
            c = self.read(path)
            return expect(True, c == text, f"{path} holds {c!r}")
        poll.until(ok, timeout, f"{text!r} in {path} on {self.role}", retry_on=(LookupError, eng.EngineError))

    def wait_absent(self, path, timeout=120):
        """The folder of path must be there: a failed look is not "gone"."""
        d = shlex.quote(os.path.dirname(path))

        def ok():
            names = self.sh(f"ls -A {d}").splitlines()
            return expect(True, os.path.basename(path) not in names, f"{path} is still there")
        poll.until(ok, timeout, f"{path} gone on {self.role}", retry_on=(LookupError, eng.EngineError))

    def stays(self, path, text, seconds=4):
        """Nothing happens to the file for a while; text None: it is not there."""
        end = time.monotonic() + seconds
        while True:
            if text is None:
                self.wait_absent(path, 0)
            else:
                self.wait_content(path, text, 0)
            if time.monotonic() >= end:
                return
            time.sleep(0.5)

    def ctl(self, *args, timeout=60, user="bk"):
        return self.run([CTL, *args], timeout=timeout, user=user).stdout

    def stop_daemon(self):
        self.ctl("daemon-stop")

    def start_daemon(self):
        self.ctl("daemon-start")

    def daemon_running(self):
        return self.run([CTL, "daemon-running"], check=False).returncode == 0

    def gui_running(self):
        return self.run([CTL, "gui-running"], check=False).returncode == 0

    def pool(self, name):
        return self.cli("pool", "show", name)

    def notifications(self):
        txt = self.run(["cat", HOME + "/.desk/notifications.jsonl"], check=False).stdout
        return [json.loads(line) for line in txt.splitlines() if line.strip()]

    def clipboard(self):
        return self.run(["xclip", "-o", "-selection", "clipboard"], check=False).stdout

    def gui_state(self):
        p = self.run(["cat", GUI_STATE], check=False)
        return json.loads(p.stdout) if p.returncode == 0 and p.stdout.strip() else {}

    def disconnect(self):
        if eng.NET_MODE == "disconnect":          # connect() brings the device back with this address
            self._ip = self.engine.call(eng.ip_argv(self.engine.name, self.network, self.container)).stdout.strip()
        self.engine.call(eng.net_argv(self.engine.name, eng.NET_MODE, self.network, self.container, up=False))

    def connect(self):
        self.engine.call(eng.net_argv(self.engine.name, eng.NET_MODE, self.network, self.container, up=True,
                                      ip=self._ip))

    def drop(self):
        self.engine.call(eng.net_argv(self.engine.name, "drop", self.network, self.container, up=False))

    def undrop(self):
        self.engine.call(eng.net_argv(self.engine.name, "drop", self.network, self.container, up=True))

    def wait_ready(self, timeout=120):
        poll.until(lambda: self.run([CTL, "ready"], check=False).returncode == 0, timeout, f"{self.role} stack ready")
        if self.role != "hub":
            poll.until(lambda: self.desk("tray"), timeout, f"tray icon of {self.role}",
                       retry_on=(LookupError, DeskError))


class Cluster:
    def __init__(self, engine, project, distro, out_dir):
        self.engine, self.project, self.distro, self.out_dir = engine, project, distro, out_dir
        net = project + "-net"
        self.gui = Device("gui", project + "-gui", engine, net)
        self.peer = Device("peer", project + "-peer", engine, net)
        self.hub = Device("hub", project + "-hub", engine, net)
        self._env = dict(os.environ, DESK_PROJECT=project, DESK_GUI_DISTRO=distro, DESK_PEER_DISTRO=other(distro))

    def _compose(self, *args, timeout=300):
        argv = eng.compose_argv(self.engine.name, self.project, COMPOSE, *args)
        p = subprocess.run(argv, env=self._env, capture_output=True, text=True, timeout=timeout)
        if p.returncode != 0:
            raise eng.EngineError(f"exit {p.returncode}: {' '.join(argv)}\n{p.stderr[-2000:]}")

    def up(self):
        self._compose("up", "-d")
        for d in (self.hub, self.gui, self.peer):
            d.wait_ready()

    def down(self):
        self._compose("down", "-t", "10")

    def collect(self, dest):
        os.makedirs(dest, exist_ok=True)

        def save(name, text):
            with open(os.path.join(dest, name), "w", encoding="utf-8") as f:
                f.write(text)
        for d in (self.gui, self.peer, self.hub):
            if d.role != "hub":
                for name, args in ((f"{d.role}-tree.txt", ("tree",)), (f"{d.role}-tray.json", ("tray",))):
                    try:
                        r = d.desk(*args, timeout=30)
                        save(name, r if isinstance(r, str) else json.dumps(r, indent=1, ensure_ascii=False))
                    except Exception as e:  # noqa: BLE001 - collect as much as possible
                        save(name + ".error", str(e))
                try:
                    d.desk("screenshot", HOME + "/.desk/shot.png", timeout=30)
                except Exception as e:  # noqa: BLE001
                    save(f"{d.role}-screenshot.error", str(e))
            for src, name in ((HOME + "/.desk", f"{d.role}-desk"),
                              (HOME + "/.local/state/blackup/daemon.log", f"{d.role}-gui-started-daemon.log")):
                try:
                    self.engine.call([self.engine.name, "cp", f"{d.container}:{src}", os.path.join(dest, name)],
                                     check=False, timeout=120)
                except Exception as e:  # noqa: BLE001 - a timed-out copy must not stop the rest
                    save(name + ".error", str(e))
        try:                                                  # sshd -E log, for hub ssh failures
            self.engine.call([self.engine.name, "cp", f"{self.hub.container}:/var/log/sshd.log",
                              os.path.join(dest, "hub-sshd.log")], check=False, timeout=120)
        except Exception as e:  # noqa: BLE001
            save("hub-sshd.log.error", str(e))
        try:
            save("hub-backup-log.txt", self.hub.sh(
                "for p in $(blackup pool list --json | python3 -I -c 'import json,sys;[print(x[\"name\"]) for x in json.load(sys.stdin)]');"
                " do echo \"== $p\"; blackup backup log \"$p\" --limit 0; done", check=False, timeout=60))
        except Exception as e:  # noqa: BLE001 - the hub may be the broken part
            save("hub-backup-log.error", str(e))

    def pair(self, pool):
        """Create pool on gui via the CLI, join it on peer, wait for two members."""
        code = self.gui.cli("pool", "create", pool, "--path", f"{POOLS}/{pool}")["code"]
        self.peer.cli_text("pool", "join", code)
        def two(d):
            n = d.pool(pool)["members"]
            return expect(True, n == 2, f"members {n}")
        for d in (self.gui, self.peer):
            poll.until(lambda d=d: two(d), 120, f"two members of {pool} on {d.role}",
                       retry_on=(LookupError, eng.EngineError))
        return code

    def add_hub(self, pool, code):
        """The hub joins the pool and backs it up; gui can reach it with ssh.
        The key that lets gui ask the hub is not there yet, see allow_gui."""
        h = self.hub
        for d in (self.gui, self.peer, h):
            d.cli_text("notify", "set", "--disk-min-free", "1%")   # no disk alarms from the host's disk
        h.cli_text("backup", "init", "--target", HOME + "/borg")
        h.cli_text("pool", "join", code)

        def member():
            st = h.pool(pool)["status"]
            return expect(True, st == "member", f"status {st!r}")
        poll.until(member, 120, "hub is a member", retry_on=(LookupError, eng.EngineError))
        h.cli_text("device", "addresses", "set", "tcp://hub:22000")
        h.cli_text("pool", "set", pool, "--keep-versions", "30d")
        h.cli_text("backup", "enable", pool)
        self.gui.sh("ssh-keyscan -t ed25519 hub > ~/.ssh/known_hosts 2>/dev/null && test -s ~/.ssh/known_hosts")

    def allow_gui(self, line):
        """line: the authorized_keys line that gui shows."""
        self.hub.run(["bash", "-c", "cat >> ~/.ssh/authorized_keys; chmod 600 ~/.ssh/authorized_keys"],
                     input=line.strip() + "\n")
