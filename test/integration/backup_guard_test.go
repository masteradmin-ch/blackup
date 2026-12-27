//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// B5: losing most files keeps the archive but holds pruning until confirmed.
// The shrunk state is archived (SUSPICIOUS) and prune is skipped; the old
// archive survives. --accept-shrink lifts the hold and prunes again.
func TestB5ShrinkHoldsPrune(t *testing.T) {
	needBorg(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(fastBackup)
	c.StartAll()
	nt := newNtfy(t)
	nt.attach(t, A)
	dir, _ := c.CreatePool(A, "p")
	for i := range 10 {
		WriteFile(t, filepath.Join(dir, fmt.Sprintf("f%d.txt", i)), "x")
	}
	// keep-daily 1 only: a prune that runs would leave one archive.
	setupBackup(t, A, "p", "--keep-within", "0", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0")
	if v := waitArchives(t, A, "p", 1, 60*time.Second); v.State != model.BackupOK || v.LastFiles != 10 {
		t.Fatalf("%+v", v)
	}
	// A quiet time bundles the six removals into one run (with quiet 0 a
	// run could start between two removals and see 8 files, which is fine).
	A.MustCLI("backup", "set", "--quiet", "4s")
	for i := range 6 {
		if err := os.Remove(filepath.Join(dir, fmt.Sprintf("f%d.txt", i))); err != nil {
			t.Fatal(err)
		}
	}
	v := waitArchives(t, A, "p", 2, 90*time.Second)
	if v.State != model.BackupSuspicious || !v.ShrinkHold || v.LastFiles != 4 || !strings.Contains(v.Suspicious, "from 10 to 4 files") {
		t.Fatalf("%+v", v)
	}
	nt.wait(t, "Backup of p needs a look", 30*time.Second)

	// Held: another change makes another archive, but nothing is pruned
	// and the hold stays.
	WriteFile(t, filepath.Join(dir, "f6.txt"), "changed")
	v = waitArchives(t, A, "p", 3, 90*time.Second)
	if v.State != model.BackupSuspicious || !v.ShrinkHold {
		t.Fatalf("hold must last until confirmed: %+v", v)
	}

	// Archive names have second resolution: the accept run must not start in
	// the second of the previous run (the manager also spaces runs by a
	// second; this keeps the test independent of that).
	time.Sleep(1100 * time.Millisecond)
	var r model.BackupStatusView
	A.JSON(&r, "backup", "run", "p", "--accept-shrink")
	if r.ShrinkHold || r.State != model.BackupOK || r.Suspicious != "" {
		t.Fatalf("%+v", r)
	}
	if v := backupStatus(t, A, "p"); v.Archives != 1 || v.ShrinkHold || v.State != model.BackupOK {
		t.Fatalf("prune must run again after --accept-shrink: %+v", v)
	}
	nt.wait(t, "Resolved: Backup of p needs a look", 30*time.Second)
}

// B6: stopping the daemon during a backup is no failure, and neither is a
// crash that leaves a real borg lock behind. Phase 1 stops it gracefully
// (SIGTERM, borg gets SIGINT); phase 2 kills the daemon while a lock is
// held and kills the lock holder too (like a power cut), so the lock is
// stale (spike P11). Both times the next run succeeds, without FAILING and
// without an alarm.
func TestB6InterruptedRunRecovers(t *testing.T) {
	needBorg(t)
	bin, _, slow, hang := borgWrapper(t)
	// Registered before the cluster, so it runs after the daemon has been
	// stopped (cleanups run last-in first-out): a daemon still running
	// cannot start another hung borg.
	t.Cleanup(func() { killLockHolder(hang) })
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(func(cfg *config.Config) { fastBackup(cfg); cfg.BorgPath = bin })
	c.StartAll()
	nt := newNtfy(t)
	nt.attach(t, A)
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	target := setupBackup(t, A, "p")
	waitArchives(t, A, "p", 1, 60*time.Second)

	// Phase 1: graceful stop during create.
	os.WriteFile(slow, nil, 0o600)
	WriteFile(t, filepath.Join(dir, "a.txt"), "b")
	waitRunning(t, A)
	Eventually(t, 30*time.Second, "borg wrapper running", func() (bool, string) {
		out, _ := exec.Command("pgrep", "-f", target).Output()
		return len(out) > 0, "no process with the target"
	})
	A.Stop()
	if out, _ := exec.Command("pgrep", "-f", target).Output(); len(out) > 0 {
		t.Fatalf("borg survived the daemon: %s", out)
	}
	os.Remove(slow)
	A.Start()
	v := waitArchives(t, A, "p", 2, 90*time.Second)
	if v.State != model.BackupOK || v.FailingSince != nil {
		t.Fatalf("%+v", v)
	}
	var runs []model.BackupRunView
	A.JSON(&runs, "backup", "log", "p")
	if !hasResult(runs, "interrupted") {
		t.Fatalf("no interrupted run in the log: %+v", runs)
	}

	// Phase 2: crash with a real lock.
	time.Sleep(1100 * time.Millisecond) // archive names have second resolution
	os.WriteFile(hang, nil, 0o600)
	WriteFile(t, filepath.Join(dir, "a.txt"), "ccc")
	waitRunning(t, A)
	Eventually(t, 30*time.Second, "borg lock held", func() (bool, string) {
		return len(repoLocks(target)) > 0, "no lock"
	})
	A.Kill()
	// The wrapper left with the daemon (Pdeathsig); the lock holder is an
	// orphan. Killing it hard leaves the lock behind.
	killLockHolder(hang)
	Eventually(t, 15*time.Second, "lock holder gone", func() (bool, string) {
		out, _ := exec.Command("pgrep", "-f", "with-lock "+target).Output()
		return len(out) == 0, string(out)
	})
	if len(repoLocks(target)) == 0 {
		t.Fatal("expected a stale lock after the kill")
	}
	os.Remove(hang)
	time.Sleep(1100 * time.Millisecond)
	A.Start()
	v = waitArchives(t, A, "p", 3, 90*time.Second)
	if v.State != model.BackupOK || v.FailingSince != nil || v.LastError != "" {
		t.Fatalf("%+v", v)
	}
	if len(repoLocks(target)) != 0 {
		t.Fatalf("lock left behind: %v", repoLocks(target))
	}
	A.JSON(&runs, "backup", "log", "p")
	if len(runs) == 0 || runs[0].Result != "ok" {
		t.Fatalf("the newest run must be ok: %+v", runs)
	}
	for _, r := range runs {
		if r.Result == "failed" {
			t.Fatalf("a failed run in the log: %+v", runs)
		}
	}
	if !strings.Contains(A.logTail(), "breaking its lock") {
		t.Fatalf("break-lock not logged:\n%s", A.logTail())
	}
	// Give the notify ticks time to raise an alarm that must not come.
	time.Sleep(4 * time.Second)
	if titles := nt.titles(); len(titles) != 0 {
		t.Fatalf("no alarm expected: %v", titles)
	}
}

func hasResult(runs []model.BackupRunView, result string) bool {
	for _, r := range runs {
		if r.Result == result {
			return true
		}
	}
	return false
}

func waitRunning(t *testing.T, n *Node) {
	t.Helper()
	Eventually(t, 60*time.Second, "backup running", func() (bool, string) {
		v := backupStatus(t, n, "p")
		return v.State == model.BackupRunning, v.State
	})
}

// repoLocks lists the borg lock entries of the repositories under target.
func repoLocks(target string) []string {
	var locks []string
	for _, pat := range []string{"lock.exclusive", "lock.roster"} {
		m, _ := filepath.Glob(filepath.Join(target, "*", pat))
		locks = append(locks, m...)
	}
	return locks
}

// B7: prune keeps what the retention says.
func TestB7PruneByRetention(t *testing.T) {
	needBorg(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(fastBackup)
	c.StartAll()
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "0")
	setupBackup(t, A, "p", "--keep-within", "0", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0")
	waitArchives(t, A, "p", 1, 60*time.Second)
	for i := 1; i <= 2; i++ {
		time.Sleep(1100 * time.Millisecond) // archive names have second resolution
		WriteFile(t, filepath.Join(dir, "a.txt"), strings.Repeat("x", i+1))
		Eventually(t, 60*time.Second, fmt.Sprintf("run %d", i), func() (bool, string) {
			var runs []model.BackupRunView
			A.JSON(&runs, "backup", "log", "p")
			return len(runs) == i+1 && runs[0].Result == "ok", fmt.Sprint(len(runs))
		})
		var runs []model.BackupRunView
		A.JSON(&runs, "backup", "log", "p")
		if runs[0].Pruned != 1 {
			t.Fatalf("run %d must prune the older archive: %+v", i, runs[0])
		}
	}
	if v := backupStatus(t, A, "p"); v.Archives != 1 || v.State != model.BackupOK {
		t.Fatalf("keep-daily 1 must leave one archive: %+v", v)
	}
	// The one that stays is the newest: a.txt with three bytes.
	var vv model.VersionsView
	A.JSON(&vv, "pool", "versions", "p", "a.txt")
	n := 0
	for _, f := range vv.Files {
		if f.Source == model.SourceBackup {
			n++
			if f.Size != 3 {
				t.Fatalf("the surviving backup version is not the newest: %+v", f)
			}
		}
	}
	if n != 1 {
		t.Fatalf("want one backup version, got %d: %+v", n, vv.Files)
	}
}

// B8: an unreachable target -> FAILING with the backoff 5 min / 15 min / 1 h,
// an alarm only after alarm-after (ntfy and Kuma down), all clear after
// recovery (ntfy recovery, Kuma up).
func TestB8FailingAlarmAndRecovery(t *testing.T) {
	const alarmAfter = 25 * time.Second
	needBorg(t)
	bin, fail, _, _ := borgWrapper(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(func(cfg *config.Config) { fastBackup(cfg); cfg.BorgPath = bin })
	c.StartAll()
	nt := newNtfy(t)
	nt.attach(t, A)
	A.MustCLI("notify", "set", "--alarm-after", alarmAfter.String())
	var kmu sync.Mutex
	var kuma, kumaMsg []string
	ks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kmu.Lock()
		kuma = append(kuma, r.URL.Query().Get("status"))
		kumaMsg = append(kumaMsg, r.URL.Query().Get("msg"))
		kmu.Unlock()
		w.Write([]byte(`{"ok":true}`))
	}))
	defer ks.Close()
	push := filepath.Join(A.Home, "kuma-push")
	os.WriteFile(push, []byte(ks.URL+"/api/push/T"), 0o600)
	A.MustCLI("notify", "set", "kuma", "--push-url-file", push, "--interval", "30s")
	A.MustCLI("notify", "enable", "kuma")
	lastKuma := func() (status, msg string) {
		kmu.Lock()
		defer kmu.Unlock()
		if len(kuma) == 0 {
			return "", ""
		}
		return kuma[len(kuma)-1], kumaMsg[len(kumaMsg)-1]
	}
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	os.WriteFile(fail, nil, 0o600)
	setupBackup(t, A, "p")
	Eventually(t, 60*time.Second, "failing", func() (bool, string) {
		v := backupStatus(t, A, "p")
		return v.State == model.BackupFailing, v.State
	})
	failedAt := time.Now()

	// Backoff after the 1st, 2nd and 3rd failure in a row: 5 min, 15 min, 1 h.
	for n, want := range []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour} {
		if n > 0 {
			A.ExitCode("backup", "run", "p") // retry now instead of waiting; fails again
		}
		var v model.BackupStatusView
		Eventually(t, 30*time.Second, fmt.Sprintf("failure %d", n+1), func() (bool, string) {
			v = backupStatus(t, A, "p")
			return v.State == model.BackupFailing && v.Next != nil && time.Until(*v.Next) > want-time.Minute, fmt.Sprintf("%s next %v", v.State, v.Next)
		})
		if d := time.Until(*v.Next); d > want+time.Minute {
			t.Fatalf("failure %d: next attempt in %v, want about %v", n+1, d, want)
		}
		if v.FailingSince == nil || v.LastError == "" || v.Archives != 0 {
			t.Fatalf("%+v", v)
		}
	}
	// No alarm yet: it comes only alarm-after the first failure.
	if time.Since(failedAt) < alarmAfter-5*time.Second {
		if n := nt.count("is failing"); n != 0 {
			t.Fatalf("alarm before alarm-after: %v", nt.titles())
		}
	} else {
		t.Logf("SKIPPED CHECK: the machine is too slow to check that no alarm came before alarm-after (%v passed since the first failure)", time.Since(failedAt))
	}
	nt.wait(t, "Backup of p is failing", 90*time.Second)
	if since := time.Since(failedAt); since < alarmAfter-5*time.Second {
		t.Fatalf("alarm after %v, before alarm-after %v", since, alarmAfter)
	}
	Eventually(t, 30*time.Second, "kuma down", func() (bool, string) {
		s, m := lastKuma()
		return s == "down" && strings.Contains(m, "Backup of p is failing"), s + " " + m
	})
	if _, m := lastKuma(); strings.Contains(m, "Connection timed out") {
		t.Fatalf("kuma must get the title, not the error text: %q", m)
	}

	os.Remove(fail)
	A.MustCLI("backup", "run", "p")
	nt.wait(t, "Resolved: Backup of p is failing", 30*time.Second)
	Eventually(t, 30*time.Second, "kuma up", func() (bool, string) { s, _ := lastKuma(); return s == "up", s })
	v := backupStatus(t, A, "p")
	if v.State != model.BackupOK || v.FailingSince != nil || v.LastError != "" || v.Archives != 1 {
		t.Fatalf("%+v", v)
	}
	var hist []model.AlarmView
	A.JSON(&hist, "notify", "history")
	if len(hist) != 1 || hist[0].Resolved == nil || !strings.Contains(hist[0].Title, "is failing") {
		t.Fatalf("%+v", hist)
	}
	if n := nt.count("Backup of p is failing"); n != 2 { // alarm + "Resolved: ..."
		t.Fatalf("alarm and recovery once each: %v", nt.titles())
	}
}
