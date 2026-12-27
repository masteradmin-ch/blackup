//go:build integration

package integration

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// B1: the first backup runs right after enable.
func TestB1FirstBackup(t *testing.T) {
	needBorg(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(fastBackup)
	c.StartAll()
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "v1")
	setupBackup(t, A, "p")
	v := waitArchives(t, A, "p", 1, 60*time.Second)
	if v.State != model.BackupOK || v.LastFiles != 1 || v.LastSuccess == nil {
		t.Fatalf("%+v", v)
	}
}

// B2: a change leads to a new archive; restoring the old one gives the old bytes.
func TestB2ChangeAndRestore(t *testing.T) {
	needBorg(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(fastBackup)
	c.StartAll()
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "version one")
	WriteFile(t, filepath.Join(dir, "sub/b.txt"), "bee")
	setupBackup(t, A, "p")
	waitArchives(t, A, "p", 1, 60*time.Second)
	time.Sleep(1100 * time.Millisecond) // archive names have second resolution
	WriteFile(t, filepath.Join(dir, "a.txt"), "version two")
	waitArchives(t, A, "p", 2, 60*time.Second)
	var vv model.VersionsView
	A.JSON(&vv, "pool", "versions", "p", "a.txt")
	var old string
	var oldMtime time.Time
	for _, f := range vv.Files {
		// "version one" and "version two" have the same size: the old one is
		// the earliest backup version.
		if f.Source == model.SourceBackup && f.Size == int64(len("version one")) && (old == "" || f.Mtime.Before(oldMtime)) {
			old, oldMtime = f.ID, f.Mtime
		}
	}
	if old == "" {
		t.Fatalf("no backup version of the old content: %+v", vv.Files)
	}
	to := filepath.Join(mkTemp(t, "bkd"), "r")
	A.MustCLI("pool", "restore", "p", "a.txt", "sub", "--version", old, "--to", to)
	if got, _ := os.ReadFile(filepath.Join(to, "a.txt")); string(got) != "version one" {
		t.Fatalf("restored %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(to, "sub/b.txt")); string(got) != "bee" {
		t.Fatalf("restored %q", got)
	}
	// The newest backup version holds the new content.
	var newest string
	var newestMtime time.Time
	for _, f := range vv.Files {
		if f.Source == model.SourceBackup && (newest == "" || f.Mtime.After(newestMtime)) {
			newest, newestMtime = f.ID, f.Mtime
		}
	}
	if newest == "" || newest == old {
		t.Fatalf("no newer backup version: %+v", vv.Files)
	}
	toNew := filepath.Join(mkTemp(t, "bkd"), "r")
	A.MustCLI("pool", "restore", "p", "a.txt", "--version", newest, "--to", toNew)
	if got, _ := os.ReadFile(filepath.Join(toNew, "a.txt")); string(got) != "version two" {
		t.Fatalf("restored newest %q", got)
	}
}

// B3: while the hub cannot complete a sync, the backup waits; after
// max-interval it runs anyway and is marked partial. The sync is held up by
// a throttled link: a big file from A needs minutes to reach H. While H
// pulls it, its folder is not scanned, so H's own change has to be seen
// (PENDING) before the big file is announced.
//
// Timing: max-interval is large against everything the test does before the
// overdue run, and the "still waiting" check polls until the quiet time has
// certainly passed instead of looking once after a fixed sleep.
func TestB3PartialAfterMaxInterval(t *testing.T) {
	const (
		maxInterval = 60 * time.Second
		quiet       = 15 * time.Second
	)
	needBorg(t)
	c := NewCluster(t, 2)
	A, H := c.Node(0), c.Node(1)
	H.EditConfig(fastBackup)
	c.StartAll()
	dirA, code := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dirA, "keep.txt"), "k")
	dirH := c.Join(H, code, "p")
	WaitMembers(t, []*Node{A, H}, "p", 2, 90*time.Second)
	WaitConverged(t, 60*time.Second, nil, dirA, dirH)
	setupBackup(t, H, "p", "--max-interval", maxInterval.String())
	first := waitArchives(t, H, "p", 1, 60*time.Second)
	if first.LastSuccess == nil {
		t.Fatalf("%+v", first)
	}
	overdue := first.LastSuccess.Add(maxInterval) // from here on the backup runs anyway

	H.MustCLI("backup", "set", "--quiet", quiet.String())
	WriteFile(t, filepath.Join(dirH, "h.txt"), "local change on H")
	Eventually(t, 20*time.Second, "H sees its change", func() (bool, string) {
		v := backupStatus(t, H, "p")
		return v.State == model.BackupPending, v.State
	})
	seen := time.Now()
	c.Link(0, 1).SetRate(30 << 10) // 4 MiB at 30 KiB/s: minutes, far beyond the test
	big := make([]byte, 4<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "big.bin"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	// The cause of the wait must be the incomplete sync, not the quiet time.
	Eventually(t, 30*time.Second, "H pulling the big file", func() (bool, string) {
		d := H.Pool("p")
		return d.State == "syncing" && d.Completion < 100, fmt.Sprintf("completion %v state %s", d.Completion, d.State)
	})
	// The quiet time of h.txt has certainly passed by then; the overdue run
	// must still be ahead, or the machine is too slow for this test.
	until := seen.Add(quiet + 3*time.Second)
	if time.Until(overdue) < time.Until(until)+10*time.Second {
		t.Skipf("environment too slow: %v left until the overdue run", time.Until(overdue))
	}
	for time.Now().Before(until) {
		if v := backupStatus(t, H, "p"); v.Archives != 1 || v.State == model.BackupRunning {
			t.Fatalf("must wait while incomplete: %+v", v)
		}
		time.Sleep(250 * time.Millisecond)
	}
	if v := backupStatus(t, H, "p"); v.Archives != 1 || v.State != model.BackupPending {
		t.Fatalf("must wait while incomplete: %+v", v)
	}
	if d := H.Pool("p"); d.Completion >= 100 {
		t.Fatalf("H completed the sync after all: %+v", d)
	}

	v := waitArchives(t, H, "p", 2, 120*time.Second)
	if !v.PartialSync || v.State != model.BackupOK {
		t.Fatalf("%+v", v)
	}
}

// B4: an emptied pool folder is not backed up; SUSPICIOUS and an alarm
// (ntfy carries the title only, F24).
func TestB4EmptiedFolderIsSuspicious(t *testing.T) {
	needBorg(t)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(fastBackup)
	c.StartAll()
	nt := newNtfy(t)
	nt.attach(t, A)
	dir, _ := c.CreatePool(A, "p")
	WriteFile(t, filepath.Join(dir, "a.txt"), "a")
	WriteFile(t, filepath.Join(dir, "sub/b.txt"), "b")
	setupBackup(t, A, "p")
	waitArchives(t, A, "p", 1, 60*time.Second)
	os.RemoveAll(filepath.Join(dir, "sub"))
	os.Remove(filepath.Join(dir, "a.txt"))
	Eventually(t, 60*time.Second, "suspicious", func() (bool, string) {
		v := backupStatus(t, A, "p")
		return v.State == model.BackupSuspicious, v.State
	})
	if v := backupStatus(t, A, "p"); v.Archives != 1 || !strings.Contains(v.Suspicious, "pool folder is empty") || !strings.Contains(v.Suspicious, "--accept-shrink") {
		t.Fatalf("%+v", v)
	}
	nt.wait(t, "Backup of p needs a look", 30*time.Second)
	// Exactly once: several notify ticks (1 s each) must not repeat it.
	time.Sleep(5 * time.Second)
	if n := nt.count("Backup of p needs a look"); n != 1 {
		t.Fatalf("alarm sent %d times: %v", n, nt.titles())
	}
	if v := backupStatus(t, A, "p"); v.Archives != 1 || v.State != model.BackupSuspicious {
		t.Fatalf("%+v", v)
	}
}
