import contextlib
import io
import subprocess
import unittest

import engine


def which_of(*present):
    return lambda name: f"/usr/bin/{name}" if name in present else None


class Detect(unittest.TestCase):
    def test_prefers_podman(self):
        self.assertEqual(engine.detect({}, which_of("podman", "docker")), "podman")

    def test_falls_back_to_docker(self):
        self.assertEqual(engine.detect({}, which_of("docker")), "docker")

    def test_override(self):
        self.assertEqual(engine.detect({"DESK_ENGINE": "docker"}, which_of("podman", "docker")), "docker")

    def test_override_must_exist(self):
        with self.assertRaises(engine.EngineError):
            engine.detect({"DESK_ENGINE": "docker"}, which_of("podman"))

    def test_bad_override(self):
        with self.assertRaises(engine.EngineError):
            engine.detect({"DESK_ENGINE": "nerdctl"}, which_of("podman"))

    def test_none(self):
        with self.assertRaises(engine.EngineError):
            engine.detect({}, which_of())


class Argv(unittest.TestCase):
    def test_compose_docker(self):
        self.assertEqual(engine.compose_argv("docker", "desk-x", "c.yaml", "up", "-d"),
                         ["docker", "compose", "-p", "desk-x", "-f", "c.yaml", "up", "-d"])

    def test_compose_podman(self):
        self.assertEqual(engine.compose_argv("podman", "desk-x", "c.yaml", "down", which=which_of("podman-compose")),
                         ["podman-compose", "-p", "desk-x", "-f", "c.yaml", "down"])

    def test_compose_podman_missing(self):
        with self.assertRaises(engine.EngineError):
            engine.compose_argv("podman", "p", "c", which=which_of())

    def test_exec(self):
        self.assertEqual(engine.exec_argv("podman", "desk-x-gui", ["blackup", "status"], env={"B": "2", "A": "1"}),
                         ["podman", "exec", "-u", "bk", "-e", "A=1", "-e", "B=2", "desk-x-gui", "blackup", "status"])

    def test_exec_with_stdin(self):
        # without -i, `echo x | podman exec c cat` prints nothing
        self.assertEqual(engine.exec_argv("podman", "c", ["cat"], stdin=True),
                         ["podman", "exec", "-i", "-u", "bk", "c", "cat"])

    def test_net_disconnect(self):
        self.assertEqual(engine.net_argv("podman", "disconnect", "desk-x-net", "desk-x-peer", up=False),
                         ["podman", "network", "disconnect", "desk-x-net", "desk-x-peer"])
        self.assertEqual(engine.net_argv("docker", "disconnect", "n", "c", up=True),
                         ["docker", "network", "connect", "n", "c"])

    def test_net_reconnect_keeps_address(self):
        # the device comes back with its old address, as a laptop back on its WLAN
        self.assertEqual(engine.net_argv("podman", "disconnect", "n", "c", up=True, ip="10.89.2.3"),
                         ["podman", "network", "connect", "--ip", "10.89.2.3", "n", "c"])
        self.assertEqual(engine.net_argv("podman", "disconnect", "n", "c", up=False, ip="10.89.2.3"),
                         ["podman", "network", "disconnect", "n", "c"])

    def test_ip_argv(self):
        self.assertEqual(engine.ip_argv("podman", "desk-x-net", "desk-x-peer"),
                         ["podman", "inspect", "-f", '{{(index .NetworkSettings.Networks "desk-x-net").IPAddress}}',
                          "desk-x-peer"])

    def test_net_link_and_drop(self):
        self.assertEqual(engine.net_argv("podman", "link", "n", "c", up=False),
                         ["podman", "exec", "-u", "root", "c", "/opt/desk/image/ctl.sh", "net-down"])
        self.assertEqual(engine.net_argv("podman", "drop", "n", "c", up=False),
                         ["podman", "exec", "-u", "root", "c", "/opt/desk/image/ctl.sh", "net-drop"])
        self.assertEqual(engine.net_argv("podman", "drop", "n", "c", up=True),
                         ["podman", "exec", "-u", "root", "c", "/opt/desk/image/ctl.sh", "net-undrop"])

    def test_net_unknown_mode(self):
        with self.assertRaises(engine.EngineError):
            engine.net_argv("podman", "cut", "n", "c", up=False)

    def test_cleanup_only_desk_prefix(self):
        out = engine.cleanup_argvs("podman", ["desk-fedora-stage1-gui", "otherapp", "desk-fedora-stage1-net",
                                              "mydesk-1", "desk-smoke-hub"])
        self.assertEqual(out, [["podman", "rm", "-f", "desk-fedora-stage1-gui"],
                               ["podman", "network", "rm", "-f", "desk-fedora-stage1-net"],
                               ["podman", "rm", "-f", "desk-smoke-hub"]])


class Call(unittest.TestCase):
    def test_timeout_names_command(self):
        def run(argv, **kw):
            raise subprocess.TimeoutExpired(argv, kw["timeout"])
        with self.assertRaises(engine.EngineError) as cm:
            engine.Engine("podman", run=run).call(["podman", "ps"], timeout=3)
        self.assertIn("timeout after 3s: podman ps", str(cm.exception))

    def test_nonzero_exit_has_stderr_tail(self):
        def run(argv, **kw):
            return subprocess.CompletedProcess(argv, 2, "", "boom\n")
        with self.assertRaises(engine.EngineError) as cm:
            engine.Engine("podman", run=run).call(["x"])
        self.assertIn("exit 2: x", str(cm.exception))
        self.assertIn("boom", str(cm.exception))

    def test_check_false_returns(self):
        def run(argv, **kw):
            return subprocess.CompletedProcess(argv, 1, "o", "e")
        self.assertEqual(engine.Engine("podman", run=run).call(["x"], check=False).returncode, 1)


class Cleanup(unittest.TestCase):
    def fake(self, fail_on=None):
        calls = []

        def run(argv, **kw):
            calls.append(argv)
            if argv[:2] == ["podman", "ps"]:
                return subprocess.CompletedProcess(argv, 0, "desk-a-gui\nother\ndesk-b-gui\n", "")
            if argv[:3] == ["podman", "network", "ls"]:
                return subprocess.CompletedProcess(argv, 0, "podman\ndesk-a-net\n", "")
            if argv == fail_on:
                raise subprocess.TimeoutExpired(argv, kw["timeout"])
            return subprocess.CompletedProcess(argv, 0, "", "")
        return calls, run

    def test_containers_before_networks(self):
        calls, run = self.fake()
        engine.cleanup("podman", run=run)
        self.assertEqual(calls[2:], [["podman", "rm", "-f", "desk-a-gui"], ["podman", "rm", "-f", "desk-b-gui"],
                                     ["podman", "network", "rm", "-f", "desk-a-net"]])

    def test_continues_after_error(self):
        calls, run = self.fake(fail_on=["podman", "rm", "-f", "desk-a-gui"])
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            engine.cleanup("podman", run=run)
        self.assertIn(["podman", "rm", "-f", "desk-b-gui"], calls)
        self.assertIn(["podman", "network", "rm", "-f", "desk-a-net"], calls)
        self.assertIn("cleanup: timeout", err.getvalue())

    def test_listing_error_is_survived(self):
        def run(argv, **kw):
            raise subprocess.TimeoutExpired(argv, kw["timeout"])
        err = io.StringIO()
        with contextlib.redirect_stderr(err):
            engine.cleanup("podman", run=run)
        self.assertEqual(err.getvalue().count("cleanup: timeout"), 2)


if __name__ == "__main__":
    unittest.main()
