"""Container engine wrapper for the desktop e2e runner (spec §3): engine
detection, argv building, calls with timeout, cleanup of desk- leftovers."""
import os
import shutil
import subprocess
import sys

# Device-gone mode from the spike (spec §12 i); DESK_NET_MODE overrides.
NET_MODE = os.environ.get("DESK_NET_MODE", "disconnect")
CTL = "/opt/desk/image/ctl.sh"


class EngineError(RuntimeError):
    pass


def detect(env=os.environ, which=shutil.which):
    want = env.get("DESK_ENGINE")
    if want:
        if want not in ("podman", "docker"):
            raise EngineError(f"DESK_ENGINE must be podman or docker, not {want!r}")
        if not which(want):
            raise EngineError(f"DESK_ENGINE={want}, but {want} is not installed")
        return want
    for e in ("podman", "docker"):
        if which(e):
            return e
    raise EngineError("neither podman nor docker is installed")


def compose_argv(engine, project, compose_file, *args, which=shutil.which):
    if engine == "docker":
        base = ["docker", "compose"]
    elif which("podman-compose"):
        base = ["podman-compose"]
    else:
        raise EngineError("podman-compose is not installed")
    return base + ["-p", project, "-f", compose_file, *args]


def exec_argv(engine, container, argv, user="bk", env=None, stdin=False):
    out = [engine, "exec"] + (["-i"] if stdin else []) + ["-u", user]
    for k, v in sorted((env or {}).items()):
        out += ["-e", f"{k}={v}"]
    return out + [container, *argv]


def net_argv(engine, mode, network, container, up, ip=None):
    """ip (disconnect mode, reconnect only): the address to come back with.
    A new address leaves both Syncthing sides on a dead connection until
    their timeouts (minutes); the old one lets it resume (Task 115)."""
    if mode == "disconnect":
        if up:
            return [engine, "network", "connect"] + (["--ip", ip] if ip else []) + [network, container]
        return [engine, "network", "disconnect", network, container]
    if mode == "link":
        return exec_argv(engine, container, [CTL, "net-up" if up else "net-down"], user="root")
    if mode == "drop":
        return exec_argv(engine, container, [CTL, "net-undrop" if up else "net-drop"], user="root")
    raise EngineError(f"unknown network mode {mode!r}")


def ip_argv(engine, network, container):
    return [engine, "inspect", "-f", '{{(index .NetworkSettings.Networks "%s").IPAddress}}' % network, container]


def cleanup_argvs(engine, names):
    out = []
    for n in names:
        if n.startswith("desk-"):
            out.append([engine, "network", "rm", "-f", n] if n.endswith("-net") else [engine, "rm", "-f", n])
    return out


class Engine:
    def __init__(self, name, run=subprocess.run):
        self.name = name
        self._run = run

    def call(self, argv, timeout=60, check=True, input=None):
        try:
            p = self._run(argv, capture_output=True, text=True, timeout=timeout, input=input)
        except subprocess.TimeoutExpired as e:
            raise EngineError(f"timeout after {timeout}s: {' '.join(argv)}") from e
        if check and p.returncode != 0:
            raise EngineError(f"exit {p.returncode}: {' '.join(argv)}\n{(p.stderr or '').strip()[-2000:]}")
        return p


def cleanup(name, run=subprocess.run):
    """Remove desk- containers, then desk- networks. One stuck removal does
    not stop the rest."""
    e = Engine(name, run=run)

    def attempt(argv, **kw):
        try:
            return e.call(argv, check=False, **kw).stdout or ""
        except EngineError as err:
            print(f"cleanup: {err}", file=sys.stderr)
            return ""

    names = attempt([name, "ps", "-a", "--format", "{{.Names}}"]).split()
    names += attempt([name, "network", "ls", "--format", "{{.Name}}"]).split()
    for argv in sorted(cleanup_argvs(name, names), key=lambda a: a[1] == "network"):  # containers first
        attempt(argv, timeout=120)


if __name__ == "__main__":
    engine_name = detect()
    if sys.argv[1:] == ["detect"]:
        print(engine_name)
    elif sys.argv[1:] == ["cleanup"]:
        cleanup(engine_name)
    else:
        sys.exit("usage: engine.py detect|cleanup")
