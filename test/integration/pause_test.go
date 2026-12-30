//go:build integration

package integration

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// pauseNode pauses n and checks that the answer came when Syncthing had
// really stopped, or said that it had not: it may need its whole grace time.
func pauseNode(t *testing.T, n *Node, args ...string) {
	t.Helper()
	if out := n.MustCLI(append([]string{"pause"}, args...)...); strings.Contains(out, "still stopping") {
		Eventually(t, 5*time.Second, "syncthing of "+n.Name+" stopped", func() (bool, string) {
			var st model.StatusView
			n.JSON(&st, "status")
			return st.Change == "", st.Change
		})
	}
	assertPaused(t, n)
}

func assertPaused(t *testing.T, n *Node) {
	t.Helper()
	if p := syncthingProcs(stHome(n)); len(p) != 0 {
		t.Fatalf("%s is paused but runs syncthing %v", n.Name, p)
	}
	var st model.StatusView
	n.JSON(&st, "status")
	if !st.Paused || st.Syncthing.Running || st.Syncthing.PID != 0 || st.Syncthing.LastError != "" {
		t.Fatalf("%s: %+v", n.Name, st)
	}
	for _, p := range st.Pools {
		if p.Status == "member" && (p.State != "paused" || p.Completion != 0 || p.Online != 0 || p.Error != "") {
			t.Fatalf("%s: %+v", n.Name, p)
		}
	}
}

// resumeNode resumes n and checks that the answer came when Syncthing was
// ready again.
func resumeNode(t *testing.T, n *Node) {
	t.Helper()
	n.MustCLI("resume")
	v, err := syncthingView(n)
	if err != nil || !v.Running || v.LastError != "" {
		t.Fatalf("%s: %+v %v", n.Name, v, err)
	}
}

// quietWhilePaused fails if n's log since the byte offset from says anything
// at warn level or above. It returns the offset of the end.
func quietWhilePaused(t *testing.T, n *Node, from int) int {
	t.Helper()
	b := ReadFile(t, filepath.Join(n.Home, daemonLogName))
	for l := range strings.Lines(b[from:]) {
		if strings.Contains(l, "level=WARN") || strings.Contains(l, "level=ERROR") {
			t.Errorf("%s logged while paused: %s", n.Name, l)
		}
	}
	return len(b)
}

func ctlTree(t *testing.T, n *Node, pool string) map[string]string {
	t.Helper()
	return Tree(t, filepath.Join(n.Home, "pools", n.Pool(pool).ID))
}

// historyOf lists "action path" of n's history of pool, sorted; gaps too.
func historyOf(t *testing.T, n *Node, pool string) []string {
	t.Helper()
	var es []model.HistoryEntry
	n.JSON(&es, "pool", "history", pool, "--limit", "0")
	out := []string{}
	for _, e := range es {
		out = append(out, e.Action+" "+e.Path)
	}
	slices.Sort(out)
	return out
}

func TestPauseBothDirections(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	WriteFile(t, filepath.Join(dirA, "old.txt"), "old")
	WriteFile(t, filepath.Join(dirA, "gone.txt"), "gone")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	Eventually(t, 30*time.Second, "history", func() (bool, string) { h := historyOf(t, A, "proj"); return len(h) >= 2, fmt.Sprint(h) })
	before := historyOf(t, A, "proj")

	from := len(ReadFile(t, filepath.Join(A.Home, daemonLogName)))
	pauseNode(t, A)
	ctl := ctlTree(t, A, "proj")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "from A")
	WriteFile(t, filepath.Join(dirA, "old.txt"), "changed on A")
	if err := os.Remove(filepath.Join(dirA, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	WriteFile(t, filepath.Join(dirB, "b.txt"), "from B")
	B.MustCLI("pool", "ignores", "proj", "add", "never") // the control folder waits, too
	holdsFor(t, 15*time.Second, "the pause", func() (bool, string) {
		if _, err := os.Stat(filepath.Join(dirA, "b.txt")); err == nil {
			return false, "B's file arrived on A"
		}
		if _, err := os.Stat(filepath.Join(dirB, "a.txt")); err == nil {
			return false, "A's file arrived on B"
		}
		return readStr(filepath.Join(dirB, "old.txt")) == "old", "A's change arrived on B"
	})
	assertPaused(t, A)
	if now := ctlTree(t, A, "proj"); !maps.Equal(now, ctl) {
		t.Fatalf("pool log changed while paused: %v, was %v", now, ctl)
	}
	quietWhilePaused(t, A, from)
	for _, m := range A.Pool("proj").MemberList {
		if !m.Self && (m.Online || m.Completion != nil || m.LastSeen == nil) {
			t.Errorf("%+v", m)
		}
	}
	if code, msg := cliCode(A, "pool", "invite", "proj"); code == 0 || !strings.Contains(msg, "syncing is paused on this device; resume it first") {
		t.Fatalf("%d %s", code, msg)
	}

	resumeNode(t, A)
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertFiles(t, map[string]string{"a.txt": "from A", "b.txt": "from B", "old.txt": "changed on A"}, dirA, dirB)
	assertAbsent(t, dirA, "gone.txt")
	assertAbsent(t, dirB, "gone.txt")
	waitIgnores(t, c, []string{dirA, dirB}, "(?d)never", true)
	assertConflicts(t, c.Nodes, "proj", 0)
	// the history has each of the changes once, and no gap (Syncthing calls
	// a new file modified, too)
	want := append(slices.Clone(before), "modified a.txt", "modified old.txt", "deleted gone.txt", "modified b.txt")
	slices.Sort(want)
	Eventually(t, 30*time.Second, "history after the pause", func() (bool, string) {
		h := historyOf(t, A, "proj")
		return slices.Equal(h, want), fmt.Sprintf("%q, want %q", h, want)
	})
}

// What a pause leaves in the history is what a restart of the daemon leaves.
func TestPauseHistoryLikeRestart(t *testing.T) {
	c := NewCluster(t, 1)
	n := c.Node(0)
	n.Start()
	dir, _ := c.CreatePool(n, "proj")
	Eventually(t, 30*time.Second, "folder ready", func() (bool, string) { s := n.Pool("proj").State; return s == "idle", s })
	round := func(name string, stop, start func()) []string {
		WriteFile(t, filepath.Join(dir, name, "kept.txt"), "1")
		WriteFile(t, filepath.Join(dir, name, "changed.txt"), "1")
		WriteFile(t, filepath.Join(dir, name, "deleted.txt"), "1")
		of := func() (out []string) {
			for _, h := range historyOf(t, n, "proj") {
				if strings.Contains(h, " "+name+"/") || strings.HasPrefix(h, "gap") {
					out = append(out, strings.Replace(h, name, "x", 1))
				}
			}
			return out
		}
		Eventually(t, 30*time.Second, "history before", func() (bool, string) { h := of(); return len(h) == 3, fmt.Sprint(h) })
		stop()
		WriteFile(t, filepath.Join(dir, name, "changed.txt"), "22")
		WriteFile(t, filepath.Join(dir, name, "new.txt"), "1")
		if err := os.Remove(filepath.Join(dir, name, "deleted.txt")); err != nil {
			t.Fatal(err)
		}
		start()
		Eventually(t, 30*time.Second, "history after", func() (bool, string) { h := of(); return len(h) >= 6, fmt.Sprint(h) })
		time.Sleep(3 * time.Second) // nothing more comes
		return of()
	}
	restart := round("restart", n.Stop, n.Start)
	paused := round("pause", func() { pauseNode(t, n) }, func() { resumeNode(t, n) })
	if !slices.Equal(restart, paused) || len(paused) != 6 {
		t.Fatalf("after a restart %q, after a pause %q", restart, paused)
	}
}

// Every Syncthing process counts its events from 1, and a pause is no counted
// restart: a reader that kept its place would skip what comes right after
// the pause until the new process has counted that far.
func TestPauseHistoryRightAfterResume(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	for i := range 60 { // many events, so that the old place is far ahead
		WriteFile(t, filepath.Join(dirB, fmt.Sprintf("many/%02d.txt", i)), "x")
	}
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	Eventually(t, 30*time.Second, "history before", func() (bool, string) { h := historyOf(t, A, "proj"); return len(h) == 61, fmt.Sprint(len(h)) }) // with the folder
	pauseNode(t, A)
	resumeNode(t, A)
	WriteFile(t, filepath.Join(dirB, "right-after.txt"), "from B")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	Eventually(t, 20*time.Second, "the change of B in the history of A", func() (bool, string) {
		h := historyOf(t, A, "proj")
		return len(h) == 62 && slices.Contains(h, "modified right-after.txt"), fmt.Sprintf("%q", h)
	})
}

func TestPauseConflict(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	WriteFile(t, filepath.Join(dirA, "same.txt"), "base")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	pauseNode(t, A)
	now := time.Now()
	WriteFileAt(t, filepath.Join(dirA, "same.txt"), conflictOlder, now.Add(-time.Minute))
	WriteFileAt(t, filepath.Join(dirB, "same.txt"), conflictNewer, now)
	scanNow(t, c.Node(1), "proj")
	resumeNode(t, A)
	Eventually(t, time.Minute, "the conflict copy on both", func() (bool, string) {
		a, b := conflictCopies(t, dirA, "same.sync-conflict-"), conflictCopies(t, dirB, "same.sync-conflict-")
		return len(a) == 1 && len(b) == 1, fmt.Sprint(a, b)
	})
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertConflicts(t, c.Nodes, "proj", 1)
	if got := ReadFile(t, filepath.Join(dirB, onlyKey(t, conflictCopies(t, dirB, "same.sync-conflict-")))); got != conflictOlder {
		t.Fatalf("copy %q", got)
	}
}

func TestPauseSurvivesRestart(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	pauseNode(t, A)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "from A")
	for name, stop := range map[string]func(){"stop": A.Stop, "SIGKILL": A.Kill} {
		stop()
		Eventually(t, 10*time.Second, "no syncthing after "+name, func() (bool, string) {
			p := syncthingProcs(stHome(A))
			return len(p) == 0, fmt.Sprint(p)
		})
		start := time.Now()
		A.Start()
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("after %s: the paused daemon took %v to answer", name, d)
		}
		assertPaused(t, A)
	}
	holdsFor(t, 5*time.Second, "the pause", func() (bool, string) {
		_, err := os.Stat(filepath.Join(dirB, "a.txt"))
		return err != nil, "A's file arrived"
	})
	resumeNode(t, A) // Syncthing's first start under this daemon
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	// a hard kill of a running daemon in a pause that has just begun
	A.MustCLI("pause")
	A.MustCLI("resume")
	A.Kill()
	A.Start()
	WriteFile(t, filepath.Join(dirB, "b.txt"), "from B")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertFiles(t, map[string]string{"a.txt": "from A", "b.txt": "from B"}, dirA, dirB)
}

func TestPauseExpires(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	ended := func(name string) {
		t.Helper()
		Eventually(t, time.Minute, "the end of the pause "+name, func() (bool, string) {
			var st model.StatusView
			A.JSON(&st, "status")
			return !st.Paused && st.Syncthing.Running, fmt.Sprintf("%+v", st)
		})
		WriteFile(t, filepath.Join(dirA, name+".txt"), name)
		WaitConverged(t, time.Minute, nil, dirA, dirB)
		if got := readStr(filepath.Join(dirB, name+".txt")); got != name {
			t.Fatalf("%s: %q", name, got)
		}
	}
	// longer than Syncthing may take to stop
	pauseNode(t, A, "--for", "15s")
	ended("running")
	pauseNode(t, A, "--for", "15s")
	A.Stop()
	time.Sleep(16 * time.Second)
	A.Start()
	ended("stopped")
}

func TestPauseDuringTransfer(t *testing.T) {
	const size = 200 << 20
	c, dirA, dirB := twoMemberPool(t)
	link := c.Link(0, 1)
	sum, sent := bigTransfer(t, link, dirA, size)
	link.SetRate(20 << 20)
	for i, n := range []*Node{c.Node(1), c.Node(0)} { // the receiver, then the sender
		waitTraffic(t, sent, int64(i+1)*(50<<20))
		pauseNode(t, n)
		assertPartial(t, dirB, "paused "+n.Name)
		resumeNode(t, n)
	}
	link.SetRate(0)
	WaitConverged(t, 3*time.Minute, nil, dirA, dirB)
	if got, err := hashFile(filepath.Join(dirB, "big.bin")); err != nil || got != sum {
		t.Fatalf("big.bin on B: %s %v, want %s", got, err, sum)
	}
	t.Logf("%d MiB through the link", sent()>>20)
	assertConflicts(t, c.Nodes, "proj", 0)
}

func TestPauseWhileJoining(t *testing.T) {
	c := NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	c.StartAll()
	dirA, code := c.CreatePool(A, "proj")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "from A")
	dirB := c.Join(B, code, "proj")
	pauseNode(t, B) // long before A has accepted
	if st := B.Pool("proj").Status; st != "joining" {
		t.Fatalf("status %s", st)
	}
	time.Sleep(25 * time.Second) // longer than A's probe and B's reject time
	if d := B.Pool("proj"); d.Status != "joining" || d.Error != "" {
		t.Fatalf("%+v", d)
	}
	resumeNode(t, B)
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertFiles(t, map[string]string{"a.txt": "from A"}, dirB)
	if logHasLine(t, B, "join not accepted yet") {
		t.Error("the pause was taken for a refusal")
	}
}

// A device that is leaving still tells the others after a pause longer than
// its notify timeout.
func TestPauseWhileLeaving(t *testing.T) {
	c, _, _ := twoMemberPool(t)
	A, B := c.Node(0), c.Node(1)
	B.Stop()
	B.EditConfig(func(cfg *config.Config) { cfg.LeaveNotifyTimeoutS = 20 })
	B.Start()
	waitOnline(t, c.Nodes, "proj", 1, time.Minute)
	c.Link(0, 1).Cut()
	waitOnline(t, c.Nodes, "proj", 0, time.Minute)
	B.MustCLI("pool", "leave", "proj")
	pauseNode(t, B)
	time.Sleep(22 * time.Second)
	c.Link(0, 1).Restore()
	resumeNode(t, B)
	Eventually(t, time.Minute, "A knows that B left", func() (bool, string) { m := A.MemberIDs("proj"); return len(m) == 1, fmt.Sprint(m) })
	Eventually(t, time.Minute, "B forgot the pool", func() (bool, string) { p := poolNames(t, B); return len(p) == 0, fmt.Sprint(p) })
}

// While paused, on this device and on its hub, everything that needs no
// Syncthing works: lists, versions, differences, restoring elsewhere.
func TestPausedReadsAndRestores(t *testing.T) {
	c, A, H, dirA, dirH, copyRel := conflictedPool(t)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v1") // replaced on the hub, which keeps v1
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v2 longer")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	WriteFile(t, filepath.Join(dirH, "h.txt"), "w1") // replaced here, kept here
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	WriteFile(t, filepath.Join(dirH, "h.txt"), "w2 longer")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	remote := false
	if _, err := exec.LookPath("ssh-keygen"); err == nil {
		remote = true
		setSSH(A, fakeSSH(t, H, A.ID))
		A.MustCLI("backup", "remote", "set", "hub")
	} else {
		t.Log("ssh-keygen not installed: without the hub's versions")
	}
	for _, n := range c.Nodes {
		pauseNode(t, n)
	}
	tree := Tree(t, dirA)

	for _, args := range [][]string{{"pool", "list"}, {"pool", "show", "proj"}, {"pool", "history", "proj"}, {"pool", "stats", "proj"},
		{"pool", "events", "proj"}, {"stats"}, {"notify", "status"}, {"device", "addresses"}, {"pool", "ignores", "proj"}} {
		if out, err := A.CLI(append(args, "--json")...); err != nil || len(out) < 3 {
			t.Errorf("%v: %q %v", args, out, err)
		}
	}
	if it := conflictItem(t, A, copyRel); !it.Current.Exists {
		t.Errorf("%+v", it)
	}
	if out := A.MustCLI("pool", "conflicts", "proj", "show", copyRel); !strings.Contains(out, conflictOlder) || !strings.Contains(out, conflictNewer) {
		t.Errorf("difference: %s", out)
	}
	if code, msg := cliCode(A, "pool", "conflicts", "proj", "resolve", copyRel, "--keep", "current"); code == 0 || !strings.Contains(msg, "syncing is paused") {
		t.Errorf("resolve: %d %s", code, msg)
	}
	restore := func(file, source, want string) {
		t.Helper()
		for _, f := range versionsOf(t, A, "proj", file).Files {
			if f.Source != source {
				continue
			}
			to := filepath.Join(mkTemp(t, "bkd"), "r")
			A.MustCLI("pool", "restore", "proj", file, "--version", f.ID, "--to", to)
			if got := readStr(filepath.Join(to, file)); got != want {
				t.Errorf("%s from %s: %q, want %q", file, source, got, want)
			}
			return
		}
		t.Errorf("no version of %s from %s", file, source)
	}
	restore("h.txt", model.SourceLocal, "w1")
	if remote {
		restore("a.txt", model.SourceHub, "v1")
	}
	if ok, why := equalTrees(tree, Tree(t, dirA)); !ok {
		t.Errorf("the pool folder changed: %s", why)
	}
	assertPaused(t, A)
}

// The hub's backup can be read while the hub and the client are paused.
func TestPausedRestoreFromBackup(t *testing.T) {
	needBorg(t)
	_, A, H, _, _ := hubWithHistory(t, nil)
	setSSH(A, fakeSSH(t, H, A.ID))
	A.MustCLI("backup", "remote", "set", "hub")
	pauseNode(t, A)
	pauseNode(t, H)
	for _, n := range []*Node{A, H} {
		v1, ok := backupVersion(versionsOf(t, n, "p", "a.txt"), 2)
		if !ok {
			t.Fatalf("%s: no v1 in the backup", n.Name)
		}
		to := filepath.Join(mkTemp(t, "bkd"), "r")
		n.MustCLI("pool", "restore", "p", "a.txt", "--version", v1.ID, "--to", to)
		if got := readStr(filepath.Join(to, "a.txt")); got != "v1" {
			t.Fatalf("%s: %q", n.Name, got)
		}
		assertPaused(t, n)
	}
}

// Ignores set while paused hold from the first scan after it.
func TestPausedIgnoresHoldAtResume(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "a")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	pauseNode(t, A)
	A.MustCLI("pool", "ignores", "proj", "add", "private")
	WriteFile(t, filepath.Join(dirA, "private", "x.txt"), "x")
	WriteFile(t, filepath.Join(dirA, "b.txt"), "b")
	resumeNode(t, A)
	WaitConverged(t, time.Minute, []string{"private"}, dirA, dirB)
	waitIgnores(t, c, []string{dirA, dirB}, "(?d)private", true)
	assertAbsent(t, dirB, "private")
	if h := historyOf(t, A, "proj"); slices.ContainsFunc(h, func(s string) bool { return strings.Contains(s, "private") }) {
		t.Fatalf("scanned although ignored: %q", h)
	}
}

// Going back to the release before keeps a running pause, and ends it in time.
// `make integration-prev`.
func TestPauseRollback(t *testing.T) {
	prev := prevProgram(t)
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	const pause = 90 * time.Second // the daemon needs a part of it to stop and start
	start := time.Now()
	pauseNode(t, A, "--for", pause.String())
	WriteFile(t, filepath.Join(dirA, "paused.txt"), "made while paused")
	A.Stop()
	A.bin = prev
	A.Start()
	WriteFile(t, filepath.Join(dirB, "b.txt"), "from B")
	assertPaused(t, A)
	if took := time.Since(start); took > pause-5*time.Second {
		t.Fatalf("the pause is nearly over after %v, so this test shows nothing", took)
	}
	holdsFor(t, time.Until(start.Add(pause-3*time.Second)), "the pause", func() (bool, string) {
		_, errA := os.Lstat(filepath.Join(dirA, "b.txt"))
		_, errB := os.Lstat(filepath.Join(dirB, "paused.txt"))
		return errA != nil && errB != nil, "something was synced"
	})
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertFiles(t, map[string]string{"paused.txt": "made while paused", "b.txt": "from B"}, dirA, dirB)
	var st model.StatusView
	A.JSON(&st, "status")
	if st.Paused {
		t.Errorf("%+v", st)
	}
	A.MustCLI("pause") // and the pause of the older one holds in this one
	A.Stop()
	A.bin = ""
	A.Start()
	assertPaused(t, A)
	resumeNode(t, A)
}
