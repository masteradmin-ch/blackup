//go:build integration

package integration

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func buildVersion(t *testing.T, version string) []byte {
	t.Helper()
	out := filepath.Join(mkTemp(t, "bkd"), "blackup")
	cmd := exec.Command("go", "build", "-ldflags", "-X github.com/masteradmin-ch/blackup/internal/version.Version="+version, "-o", out, "github.com/masteradmin-ch/blackup/cmd/blackup")
	if msg, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, msg)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	os.RemoveAll(filepath.Dir(out))
	return b
}

// updatable is a node whose v1.0.0 is installed below a test prefix, runs,
// has a pool, and finds release v2.0.0 on a local server.
func updatable(t *testing.T, next []byte) (n *Node, dir string) {
	c := NewCluster(t, 1)
	n = c.Node(0)
	prefix := filepath.Join(n.Home, "pfx")
	n.bin = filepath.Join(prefix, "bin", "blackup")
	if err := os.MkdirAll(filepath.Dir(n.bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.bin, buildVersion(t, "v1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := []byte("[Service]\nExecStart=@BINDIR@/blackup daemon\n")
	files := map[string][]byte{"blackup-linux-amd64": next, "blackup.service.in": unit,
		"SHA256SUMS": fmt.Appendf(nil, "%x  blackup-linux-amd64\n%x  blackup.service.in\n", sha256.Sum256(next), sha256.Sum256(unit))}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			w.Write([]byte(`{"tag_name":"v2.0.0"}`))
		} else if b, ok := files[strings.TrimPrefix(r.URL.Path, "/download/v2.0.0/")]; ok {
			w.Write(b)
		} else {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	n.extraEnv = []string{"BLACKUP_UPDATE_PREFIX=" + prefix, "BLACKUP_UPDATE_URL=" + srv.URL}
	// the update starts a daemon that is no child of this test
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("daemon.log: %s", n.logTail())
			if b, err := os.ReadFile(filepath.Join(n.Home, "state", daemonLogName)); err == nil {
				t.Logf("log of the updated daemon: %s", b)
			}
		}
		for _, pid := range daemonsOf(n) {
			syscall.Kill(pid, syscall.SIGTERM)
		}
		for end := time.Now().Add(stopTimeout); len(daemonsOf(n)) > 0; time.Sleep(pollInterval) {
			if time.Now().After(end) {
				t.Error("the updated daemon does not end")
				return
			}
		}
	})
	n.Start()
	dir, _ = c.CreatePool(n, "docs")
	WriteFile(t, filepath.Join(dir, "a.txt"), "hello")
	return n, dir
}

// daemonsOf are the live daemons that run the node's installed program.
func daemonsOf(n *Node) (pids []int) {
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		b, err := os.ReadFile(p) // empty for a zombie
		if err == nil && strings.Contains(string(b), n.bin+"\x00daemon") {
			pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(p)))
			pids = append(pids, pid)
		}
	}
	return pids
}

type updateLine struct{ Step, Text, From, To, Daemon string }

func runUpdate(t *testing.T, n *Node) (lines []updateLine, code int) {
	t.Helper()
	cmd := exec.Command(n.bin, "update", "--yes", "--json")
	cmd.Env = n.env()
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	for l := range strings.Lines(string(out)) {
		var u updateLine
		if err := json.Unmarshal([]byte(l), &u); err != nil {
			t.Fatalf("%q: %v", l, err)
		}
		t.Logf("%+v", u)
		lines = append(lines, u)
	}
	if len(lines) == 0 {
		t.Fatal("no output")
	}
	return lines, cmd.ProcessState.ExitCode()
}

func assertVersion(t *testing.T, n *Node, want string) {
	t.Helper()
	var st model.StatusView
	n.JSON(&st, "status")
	if st.Version != "blackup "+want || len(st.Pools) != 1 || st.Pools[0].Name != "docs" {
		t.Fatalf("version %s with pools %+v, want %s with docs", st.Version, st.Pools, want)
	}
	if out := n.MustCLI("version"); strings.TrimSpace(out) != "blackup "+want {
		t.Fatalf("installed: %s", out)
	}
	if d := daemonsOf(n); len(d) != 1 {
		t.Fatalf("daemons %v", d)
	}
}

func TestUpdateInstallsAndRestarts(t *testing.T) {
	n, dir := updatable(t, buildVersion(t, "v2.0.0"))
	before := ReadFile(t, filepath.Join(n.Home, configFileName))
	lines, code := runUpdate(t, n)
	if last := lines[len(lines)-1]; code != 0 || last.Step != "done" || last.From != "v1.0.0" || last.To != "v2.0.0" || last.Daemon != "restarted" {
		t.Fatalf("exit %d, %+v", code, last)
	}
	assertVersion(t, n, "v2.0.0")
	if ReadFile(t, filepath.Join(n.Home, configFileName)) != before || ReadFile(t, filepath.Join(dir, "a.txt")) != "hello" {
		t.Fatal("config or files changed")
	}
	lines, code = runUpdate(t, n)
	if last := lines[len(lines)-1]; code != 0 || last.Step != "done" || last.Daemon != "" {
		t.Fatalf("second update: exit %d, %+v", code, last)
	}
	assertVersion(t, n, "v2.0.0")
}

// Once files are replaced the update goes on, whatever happens to the
// terminal it was started from.
func TestUpdateSurvivesItsTerminal(t *testing.T) {
	n, _ := updatable(t, buildVersion(t, "v2.0.0"))
	cmd := exec.Command(n.bin, "update", "--yes", "--json")
	cmd.Env = n.env()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for r := bufio.NewScanner(out); r.Scan(); {
		if strings.Contains(r.Text(), `"install"`) {
			break
		}
	}
	out.Close() // nobody reads any more
	for _, s := range []syscall.Signal{syscall.SIGINT, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTERM} {
		if err := syscall.Kill(-cmd.Process.Pid, s); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	assertVersion(t, n, "v2.0.0")
}

// broken updates to a program whose daemon does what the shell code says,
// and expects the old version and its config back.
func broken(t *testing.T, daemon, reason string) {
	n, dir := updatable(t, []byte("#!/bin/sh\ncase $1 in\nversion) echo '{\"version\":\"v2.0.0\"}' ;;\ndaemon) "+daemon+" ;;\nesac\n"))
	before := ReadFile(t, filepath.Join(n.Home, configFileName))
	lines, code := runUpdate(t, n)
	if last := lines[len(lines)-1]; code != 1 || last.Step != "failed" || last.Daemon != "rolled_back" || !strings.Contains(last.Text, reason) {
		t.Fatalf("exit %d, %+v", code, last)
	}
	if !slices.ContainsFunc(lines, func(l updateLine) bool { return l.Step == "rollback" }) {
		t.Fatalf("%+v", lines)
	}
	assertVersion(t, n, "v1.0.0")
	if ReadFile(t, filepath.Join(n.Home, configFileName)) != before || ReadFile(t, filepath.Join(dir, "a.txt")) != "hello" {
		t.Fatal("config or files changed")
	}
}

func TestUpdateRollsBackIfTheDaemonExits(t *testing.T) {
	broken(t, "echo cannot start; exit 1", "ended right after the start")
}

func TestUpdateRollsBackIfTheDaemonIsSilent(t *testing.T) {
	broken(t, "exec sleep 300", "no answer from v2.0.0 within 1m0s")
}

// The new version writes a config the old one refuses, then fails.
func TestUpdateRollsBackTheConfig(t *testing.T) {
	broken(t, `echo '{"key_of_the_future":1}' >"$BLACKUP_HOME/config.json"; exit 1`, "ended right after the start")
}

// Every release must keep its data readable for the one before it, or going
// back after a failed update would not work. `make integration-prev`.
func TestPreviousReleaseReadsOurData(t *testing.T) {
	prev := os.Getenv("BLACKUP_PREV_BIN")
	if prev == "" {
		t.Skip("BLACKUP_PREV_BIN names no program of the previous release (make integration-prev)")
	}
	c := NewCluster(t, 2)
	a, b := c.Node(0), c.Node(1)
	for _, n := range c.Nodes {
		n.EditConfig(func(cfg *config.Config) { cfg.UpdateCheck = nil }) // the default
	}
	c.StartAll()
	dir, code := c.CreatePool(a, "docs")
	other := c.Join(b, code, "docs")
	WaitMember(t, b, "docs", time.Minute)
	WriteFile(t, filepath.Join(dir, "a.txt"), "hello")
	WaitConverged(t, time.Minute, nil, dir, other)
	WriteFile(t, filepath.Join(dir, "a.txt"), "changed")
	WaitConverged(t, time.Minute, nil, dir, other)
	a.MustCLI("device", "name", "desktop")
	a.MustCLI("notify", "set", "ntfy", "--url", "http://127.0.0.1:1/x")
	a.MustCLI("update", "--auto-check", "on")
	reads := [][]string{{"pool", "list"}, {"pool", "show", "docs"}, {"pool", "history", "docs"}, {"pool", "stats", "docs"}, {"pool", "events", "docs"}, {"pool", "versions", "docs", "a.txt"}, {"stats"}, {"notify", "status"}, {"device", "addresses"}}
	Eventually(t, time.Minute, "history", func() (bool, string) {
		out := a.MustCLI("pool", "history", "docs", "--json")
		return strings.Contains(out, "a.txt"), out
	})
	a.Stop()
	a.bin = prev
	a.Start()
	for _, args := range reads {
		if out, err := a.CLI(append(args, "--json")...); err != nil || len(out) < 3 {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	if out := a.MustCLI("pool", "history", "docs", "--json"); !strings.Contains(out, "a.txt") {
		t.Errorf("history: %s", out)
	}
	if out := a.MustCLI("device", "name"); strings.TrimSpace(out) != "desktop" {
		t.Errorf("name: %s", out)
	}
	WriteFile(t, filepath.Join(dir, "b.txt"), "from the old version")
	WaitConverged(t, time.Minute, nil, dir, other)
}
