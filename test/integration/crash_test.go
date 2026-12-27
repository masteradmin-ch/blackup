//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/testnet"
)

// processGone reports whether pid no longer exists (a zombie still counts
// as existing until its parent reaps it).
func processGone(pid int) bool {
	return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// stHome is the Syncthing home the daemon of n uses.
func stHome(n *Node) string { return filepath.Join(n.Home, "syncthing") }

// syncthingProcs lists the PIDs of all "syncthing serve" processes running
// with home as their --home, whoever started them.
func syncthingProcs(home string) []int {
	var pids []int
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(b), "\x00"), "\x00")
		if slices.Contains(args, "serve") && slices.Contains(args, "--home="+home) {
			if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(p))); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

// syncthingView polls n's status without failing the test.
func syncthingView(n *Node) (model.SyncthingView, error) {
	var st model.StatusView
	out, err := n.CLI("status", "--json")
	if err != nil {
		return st.Syncthing, err
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		return st.Syncthing, err
	}
	return st.Syncthing, nil
}

// waitSyncthingReplaced waits until n's daemon runs a Syncthing other than
// old and returns the new PID.
func waitSyncthingReplaced(t *testing.T, n *Node, old int, timeout time.Duration) model.SyncthingView {
	t.Helper()
	var sv model.SyncthingView
	Eventually(t, timeout, "syncthing of "+n.Name+" restarted", func() (bool, string) {
		var err error
		sv, err = syncthingView(n)
		if err != nil {
			return false, err.Error()
		}
		return sv.Running && sv.PID > 0 && sv.PID != old, fmt.Sprintf("%+v", sv)
	})
	return sv
}

// holdsFor fails the test as soon as cond is false, and otherwise keeps
// checking it for d.
func holdsFor(t *testing.T, d time.Duration, what string, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if ok, detail := cond(); !ok {
			t.Fatalf("%s no longer holds: %s", what, detail)
		}
		time.Sleep(pollInterval)
	}
}

// bigTransfer throttles the link, writes a random file of size to dirA and
// returns its hash plus a counter of bytes through the link since then.
func bigTransfer(t *testing.T, link testnet.Link, dirA string, size int) (string, func() int64) {
	t.Helper()
	traffic := func() int64 { return link.AB.Bytes() + link.BA.Bytes() }
	link.SetRate(4 << 20) // 4 MiB/s: several seconds for the transfer
	base := traffic()
	src := filepath.Join(dirA, "big.bin")
	randomFile(t, src, size)
	sum, err := hashFile(src)
	if err != nil {
		t.Fatal(err)
	}
	return sum, func() int64 { return traffic() - base }
}

func waitTraffic(t *testing.T, sent func() int64, atLeast int64) {
	t.Helper()
	Eventually(t, 120*time.Second, fmt.Sprintf("%d MiB through the link", atLeast>>20), func() (bool, string) {
		return sent() >= atLeast, fmt.Sprintf("%d MiB", sent()>>20)
	})
}

// assertPartial checks that dir holds big.bin only as Syncthing's temp file.
func assertPartial(t *testing.T, dir, when string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(dir, "big.bin")); !os.IsNotExist(err) {
		t.Fatalf("%s: big.bin visible under its final name mid-transfer (stat err: %v)", when, err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".syncthing.big.bin.tmp")); err != nil {
		t.Fatalf("%s: no partial temp file: %v", when, err)
	}
}

// resumeSlack is what may cross the link on top of the file itself (index
// exchange, re-requested blocks in flight at a crash). Every crash in these
// tests happens after at least 16 MiB, so a transfer that restarted from
// scratch even once would exceed it.
const resumeSlack = 8 << 20

// assertDelivered waits for convergence and checks big.bin's content and
// that the transfer resumed instead of starting over.
func assertDelivered(t *testing.T, dirA, dirB, wantHash string, sent func() int64, size int) {
	t.Helper()
	WaitConverged(t, 180*time.Second, nil, dirA, dirB)
	if got, err := hashFile(filepath.Join(dirB, "big.bin")); err != nil || got != wantHash {
		t.Fatalf("big.bin on B: hash %s (err %v), want %s", got, err, wantHash)
	}
	total := sent()
	t.Logf("%d MiB through the link for a %d MiB file", total>>20, size>>20)
	if total > int64(size)+resumeSlack {
		t.Errorf("%d MiB went through the link for a %d MiB file: transfer did not resume", total>>20, size>>20)
	}
}

// Scenario 9a: the daemon is killed hard mid-sync; its Syncthing must die
// with it, and after a restart the transfer resumes and completes.
func TestDaemonKilledMidSync(t *testing.T) {
	const size = 48 << 20
	c, dirA, dirB := twoMemberPool(t)
	B := c.Node(1)
	link := c.Link(0, 1)
	wantHash, sent := bigTransfer(t, link, dirA, size)
	waitTraffic(t, sent, 32<<20) // restarting from scratch would then cost 32+48 MiB

	stPID := B.SyncthingPID()
	B.Kill()
	Eventually(t, 10*time.Second, "syncthing dies with the daemon", func() (bool, string) {
		return processGone(stPID), fmt.Sprintf("syncthing %d still alive", stPID)
	})
	if left := syncthingProcs(stHome(B)); len(left) > 0 {
		t.Fatalf("syncthing processes of B survived the daemon: %v", left)
	}
	assertPartial(t, dirB, "after daemon crash")

	link.SetRate(0)
	B.Start()
	assertDelivered(t, dirA, dirB, wantHash, sent, size)
	if got := syncthingProcs(stHome(B)); len(got) != 1 {
		t.Fatalf("want exactly one syncthing for B after restart, got %v", got)
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// Scenario 9b: Syncthing itself crashes twice mid-sync; the supervisor
// restarts it with growing backoff (1 s, then 2 s) and the transfer resumes.
func TestSyncthingKilledMidSync(t *testing.T) {
	const size = 48 << 20
	c, dirA, dirB := twoMemberPool(t)
	B := c.Node(1)
	link := c.Link(0, 1)
	wantHash, sent := bigTransfer(t, link, dirA, size)

	restarts := 0
	// The second crash leaves 24 MiB (about 6 s at 4 MiB/s) so the transfer
	// is still unfinished when assertPartial looks after the restart.
	for i, at := range []int64{16 << 20, 24 << 20} {
		waitTraffic(t, sent, at)
		old := B.SyncthingPID()
		killed := time.Now()
		B.KillSyncthing()
		sv := waitSyncthingReplaced(t, B, old, 60*time.Second)
		took := time.Since(killed)
		backoff := time.Second << i // Supervisor: MinBackoff 1 s, doubling
		if took < backoff {
			t.Errorf("crash %d: syncthing back after %v, want at least the %v backoff", i+1, took, backoff)
		}
		if sv.Restarts <= restarts {
			t.Errorf("crash %d: restarts = %d, want > %d", i+1, sv.Restarts, restarts)
		}
		restarts = sv.Restarts
		if !processGone(old) {
			t.Errorf("crash %d: killed syncthing %d still exists", i+1, old)
		}
		if !B.running() {
			t.Fatalf("crash %d: daemon of B exited", i+1)
		}
		assertPartial(t, dirB, fmt.Sprintf("after syncthing crash %d", i+1))
	}

	link.SetRate(0)
	assertDelivered(t, dirA, dirB, wantHash, sent, size)
	if got := syncthingProcs(stHome(B)); len(got) != 1 {
		t.Fatalf("want exactly one syncthing for B, got %v", got)
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// startStrayServe starts "syncthing serve" on home outside of any daemon,
// as a crashed daemon's orphan would be, and waits until its API answers.
func startStrayServe(t *testing.T, home string) *exec.Cmd {
	t.Helper()
	ln := reservePort(t)
	addr := ln.Addr().String()
	ln.Close()
	cmd := exec.Command("syncthing", "serve", "--home="+home, "--gui-address="+addr,
		"--no-browser", "--no-restart", "--no-upgrade", "--log-level=WARN")
	cmd.Env = append(os.Environ(), "STNOUPGRADE=1", "STMONITORED=yes")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }() // reaps it, so processGone sees it vanish
	t.Cleanup(func() { cmd.Process.Kill(); <-done })
	Eventually(t, 60*time.Second, "stray syncthing up", func() (bool, string) {
		select {
		case <-done:
			t.Fatalf("stray syncthing exited: %v", cmd.ProcessState)
		default:
		}
		resp, err := http.Get("http://" + addr + "/rest/noauth/health")
		if err != nil {
			return false, err.Error()
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK, resp.Status
	})
	return cmd
}

func writePIDFile(t *testing.T, n *Node, pid int) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(stHome(n), stPIDFileName), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Scenario 9c: a restarted daemon kills a Syncthing left behind on its own
// home (found via the PID file), but never one of another home, even if the
// PID file points to it.
func TestDaemonRestartKillsStaleSyncthing(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)

	// The PID file points to A's Syncthing (e.g. after PID reuse): B's
	// restart must leave it alone.
	B.Stop()
	aPID := A.SyncthingPID()
	writePIDFile(t, B, aPID)
	B.Start()
	if sv, err := syncthingView(A); err != nil || !sv.Running || sv.PID != aPID || sv.Restarts != 0 {
		t.Fatalf("A's syncthing was disturbed by B's restart: %+v (err %v), want PID %d, 0 restarts", sv, err, aPID)
	}
	if got := syncthingProcs(stHome(B)); len(got) != 1 {
		t.Fatalf("want one syncthing for B, got %v", got)
	}

	// An orphaned Syncthing on B's own home holds its lock and ports:
	// B's restart must kill it and start its own.
	// The stray runs on B's home, i.e. with B's config and device key, as a
	// real orphan would. The link is cut meanwhile so A only ever talks to
	// one instance with B's identity.
	B.Stop()
	c.Link(0, 1).Cut()
	stray := startStrayServe(t, stHome(B))
	writePIDFile(t, B, stray.Process.Pid)
	B.Start()
	c.Link(0, 1).Restore()
	Eventually(t, 10*time.Second, "stray syncthing killed", func() (bool, string) {
		return processGone(stray.Process.Pid), fmt.Sprintf("%d still alive", stray.Process.Pid)
	})
	sv := waitSyncthingReplaced(t, B, stray.Process.Pid, 60*time.Second)
	if got := syncthingProcs(stHome(B)); !slices.Equal(got, []int{sv.PID}) {
		t.Fatalf("syncthings on B's home: %v, want only the daemon's %d", got, sv.PID)
	}
	if !processGone(stray.Process.Pid) || processGone(aPID) {
		t.Fatal("wrong syncthing killed")
	}

	WriteFile(t, filepath.Join(dirA, "after.txt"), "a")
	WriteFile(t, filepath.Join(dirB, "after-b.txt"), "b")
	WaitConverged(t, 90*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "after.txt")) != "a" || ReadFile(t, filepath.Join(dirA, "after-b.txt")) != "b" {
		t.Fatal("sync did not resume after the restarts")
	}
}

// Scenario 9d: the daemon of a joining device crashes; the join status
// survives the restart and the join completes afterwards.
func TestJoinSurvivesDaemonCrash(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "hallo")

	c.Link(0, 1).Cut() // keep B in "joining"
	dirB := c.Join(B, code, "proj")
	if d := B.Pool("proj"); d.Status != "joining" {
		t.Fatalf("status after join = %s, want joining", d.Status)
	}
	B.Kill()
	B.Start()
	if d := B.Pool("proj"); d.Status != "joining" {
		t.Fatalf("status after crash and restart = %s, want joining", d.Status)
	}

	c.Link(0, 1).Restore()
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "a.txt")) != "hallo" {
		t.Fatal("a.txt did not reach B")
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// Scenario 9e: B crashes right after A admitted it, i.e. around the moment
// B turns member and sets up its data folder; after the restart the join
// completes without losing or duplicating anything.
func TestDaemonKilledRightAfterAdmission(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "hallo")

	dirB := c.Join(B, code, "proj")
	Eventually(t, 90*time.Second, "A lists B as member", func() (bool, string) {
		ids := A.MemberIDs("proj")
		return slices.Contains(ids, B.ID), fmt.Sprint(ids)
	})
	B.Kill()
	B.Start()

	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	WriteFile(t, filepath.Join(dirB, "b.txt"), "b")
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "a.txt")) != "hallo" || ReadFile(t, filepath.Join(dirA, "b.txt")) != "b" {
		t.Fatal("content did not sync in both directions")
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// Scenario 13: B's pool folder vanishes (unplugged disk). blackup must not
// recreate it, nothing may be deleted at A, and status shows the error.
// Once the folder is back, sync resumes in both directions.
func TestVanishedFolder(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	for i := range 20 {
		WriteFile(t, filepath.Join(dirA, "f", fmt.Sprintf("%02d.txt", i)), fmt.Sprint(i))
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	before := Tree(t, dirA)
	if len(before) != 20 {
		t.Fatalf("A has %d files, want 20", len(before))
	}

	unplugged := dirB + ".unplugged"
	if err := os.Rename(dirB, unplugged); err != nil {
		t.Fatal(err)
	}
	Eventually(t, 60*time.Second, "B reports the missing folder", func() (bool, string) {
		d, err := B.TryPool("proj")
		if err != nil {
			return false, err.Error()
		}
		return d.Error != "", fmt.Sprintf("state=%s error=%q", d.State, d.Error)
	})

	// Changes on both sides while B's folder is gone: A adds a file (B must
	// not recreate its folder to receive it), B's disk gets a local edit.
	WriteFile(t, filepath.Join(dirA, "during.txt"), "during")
	WriteFile(t, filepath.Join(unplugged, "offline.txt"), "offline")
	intact := func() (bool, string) {
		if _, err := os.Stat(dirB); !os.IsNotExist(err) {
			return false, fmt.Sprintf("B's folder exists again (stat err: %v)", err)
		}
		tree := Tree(t, dirA)
		for f, sum := range before {
			if tree[f] != sum {
				return false, "A lost or changed " + f
			}
		}
		return true, ""
	}
	// Several reconcile rounds (every 2 s) and a daemon restart, which
	// re-applies the whole desired state.
	holdsFor(t, 10*time.Second, "vanished folder left alone", intact)
	B.Stop()
	B.Start()
	holdsFor(t, 10*time.Second, "vanished folder left alone after restart", intact)
	if d := A.Pool("proj"); d.Error != "" || d.Members != 2 {
		t.Fatalf("A: error=%q members=%d, want no error and 2 members", d.Error, d.Members)
	}

	if err := os.Rename(unplugged, dirB); err != nil {
		t.Fatal(err)
	}
	// No new change anywhere: the folder must resume on its own (the daemon
	// rescans it once its marker is back), not only when A sends an update.
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	if ReadFile(t, filepath.Join(dirB, "during.txt")) != "during" {
		t.Fatal("during.txt did not reach B after the folder came back")
	}
	WriteFile(t, filepath.Join(dirA, "after.txt"), "after")
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	tree := Tree(t, dirB)
	if len(tree) != len(before)+3 {
		t.Errorf("B has %d files, want %d", len(tree), len(before)+3)
	}
	for f, want := range map[string]string{"during.txt": "during", "after.txt": "after", "offline.txt": "offline"} {
		if got := ReadFile(t, filepath.Join(dirA, f)); got != want {
			t.Errorf("A: %s = %q, want %q", f, got, want)
		}
	}
	for f, sum := range before {
		if tree[f] != sum {
			t.Errorf("B: %s lost or changed", f)
		}
	}
	Eventually(t, 60*time.Second, "B's error cleared", func() (bool, string) {
		d := B.Pool("proj")
		return d.Error == "", fmt.Sprintf("state=%s error=%q", d.State, d.Error)
	})
	assertConflicts(t, c.Nodes, "proj", 0)
}

// Scenario 13b: B's disk is unplugged but its mount point stays behind as an
// empty directory, so the pool path still exists. Syncthing's missing
// .stfolder marker must stop the folder: B must not treat the empty
// directory as "everything deleted", nothing may be deleted at A, and the
// marker must not be recreated in the mount point.
func TestFolderEmptyMountPoint(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	for i := range 20 {
		WriteFile(t, filepath.Join(dirA, "f", fmt.Sprintf("%02d.txt", i)), fmt.Sprint(i))
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	before := Tree(t, dirA)
	if len(before) != 20 {
		t.Fatalf("A has %d files, want 20", len(before))
	}

	unplugged := dirB + ".unplugged"
	if err := os.Rename(dirB, unplugged); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dirB, 0o755); err != nil {
		t.Fatal(err)
	}
	Eventually(t, 60*time.Second, "B reports the folder error", func() (bool, string) {
		d, err := B.TryPool("proj")
		if err != nil {
			return false, err.Error()
		}
		return d.Error != "", fmt.Sprintf("state=%s error=%q", d.State, d.Error)
	})

	WriteFile(t, filepath.Join(dirA, "during.txt"), "during")
	intact := func() (bool, string) {
		if _, err := os.Stat(filepath.Join(dirB, ".stfolder")); !os.IsNotExist(err) {
			return false, fmt.Sprintf(".stfolder recreated in the empty mount point (stat err: %v)", err)
		}
		if got := Tree(t, dirB); len(got) != 0 {
			return false, fmt.Sprintf("files appeared in the empty mount point: %v", got)
		}
		tree := Tree(t, dirA)
		for f, sum := range before {
			if tree[f] != sum {
				return false, "A lost or changed " + f
			}
		}
		if d, err := B.TryPool("proj"); err == nil && d.Error == "" {
			return false, "B no longer reports the folder error, state=" + d.State
		}
		return true, ""
	}
	holdsFor(t, 10*time.Second, "empty mount point left alone", intact)
	B.Stop()
	B.Start()
	holdsFor(t, 10*time.Second, "empty mount point left alone after restart", intact)
	if d := A.Pool("proj"); d.Error != "" || d.Members != 2 {
		t.Fatalf("A: error=%q members=%d, want no error and 2 members", d.Error, d.Members)
	}
	entries, _ := os.ReadDir(dirB)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	t.Logf("empty mount point holds %v", names)

	// Remount: the empty directory goes away, the disk comes back.
	if err := os.RemoveAll(dirB); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(unplugged, dirB); err != nil {
		t.Fatal(err)
	}
	WaitConverged(t, 120*time.Second, nil, dirA, dirB)
	tree := Tree(t, dirB)
	if len(tree) != len(before)+1 || ReadFile(t, filepath.Join(dirB, "during.txt")) != "during" {
		t.Errorf("B after remount: %d files, want %d incl. during.txt", len(tree), len(before)+1)
	}
	for f, sum := range before {
		if tree[f] != sum {
			t.Errorf("B: %s lost or changed", f)
		}
	}
	Eventually(t, 60*time.Second, "B's error cleared", func() (bool, string) {
		d := B.Pool("proj")
		return d.Error == "", fmt.Sprintf("state=%s error=%q", d.State, d.Error)
	})
	assertConflicts(t, c.Nodes, "proj", 0)
}
