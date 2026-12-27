//go:build integration

package integration

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// joinStatusFiles is the size of the pool in TestJoinStatusNotSyncedBeforeIndex:
// more than one Syncthing index batch (1000 files), so the pool's index
// takes a while to arrive at the joiner.
const joinStatusFiles = 1500

// joinStatusRate (bytes/s per direction) slows the link so that the
// pool's index arrives seconds after the (tiny) pool log that turns the
// joiner into a member.
const joinStatusRate = 40_000

// A device that joins a pool into an empty folder must not report the pool
// as idle and 100 % synced before it knows the pool's content (production
// finding 2026-12-05). Right after the join, the joiner is a member (the
// pool log arrived), but the member's index of the data folder has not
// arrived yet: Syncthing reports the folder idle with an empty global
// state, which read as 100 %. The creator A, which has everything, keeps
// showing the pool in sync meanwhile.
//
// Tolerated (a documented limit): B in sync with what it knows while later
// batches of A's index are still on their way, i.e. files missing but some
// of the index here. Not tolerated: B in sync with none of A's index here.
func TestJoinStatusNotSyncedBeforeIndex(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	dirA, code := c.CreatePool(A, "docs")
	for i := range joinStatusFiles {
		name := fmt.Sprintf("folder-%02d/a-rather-long-document-name-to-make-the-index-bigger-%05d.txt", i%40, i)
		WriteFile(t, filepath.Join(dirA, name), fmt.Sprintf("document %d", i))
	}
	scanNow(t, A, "docs")
	want := len(Tree(t, dirA))
	if want != joinStatusFiles {
		t.Fatalf("A has %d files, want %d", want, joinStatusFiles)
	}
	c.Link(0, 1).SetRate(joinStatusRate)

	dirB := c.Join(B, code, "docs")
	sawMissing, sawWaiting, early := false, false, 0
	var apiB *syncthing.Client
	var poolID string
	var memberAt time.Time
	firstIndex := time.Duration(-1) // from membership to the first index here
	Eventually(t, 300*time.Second, "B has all files and reports the pool in sync", func() (bool, string) {
		if poolID == "" {
			d, err := B.TryPool("docs")
			if err != nil || d.Status != "member" {
				return false, fmt.Sprintf("not a member yet: %s %v", d.Status, err)
			}
			poolID, apiB, memberAt = d.ID, syncthingAPI(t, B), time.Now()
		}
		// Read before the pool's state: the index only grows, so content
		// seen here was known when the pool's state was computed too; a
		// pool in sync without it is never taken for a partial index.
		st, err := apiB.FolderStatus(context.Background(), pool.DataFolderID(poolID))
		if err != nil {
			return false, err.Error()
		}
		if firstIndex < 0 && st.GlobalFiles > 0 {
			firstIndex = time.Since(memberAt)
		}
		d, err := B.TryPool("docs")
		if err != nil {
			return false, err.Error()
		}
		have := countRegular(t, dirB)
		if d.Completion >= 100 && have < want {
			if st.GlobalFiles == 0 {
				t.Fatalf("B reports the pool %s and %.1f%% synced with none of A's index here (%d of %d files)", d.State, d.Completion, have, want)
			}
			early++ // later index batches still on their way
		}
		if a := A.Pool("docs"); a.State == "sync-waiting" || a.Completion < 100 {
			t.Fatalf("A, which created the pool, shows %s %.1f%% while B joins", a.State, a.Completion)
		}
		sawMissing = sawMissing || have < want
		sawWaiting = sawWaiting || d.State == "sync-waiting"
		detail := fmt.Sprintf("state=%s completion=%.1f files=%d/%d", d.State, d.Completion, have, want)
		return have == want && d.State == "idle" && d.Completion >= 100, detail
	})
	if !sawMissing {
		t.Fatal("B was never seen as member while files were missing: the test did not cover the window it is about")
	}
	if early > 0 {
		t.Logf("B was in sync with a partial index %d times (tolerated limit)", early)
	}
	t.Logf("B seen sync-waiting: %v; first index %v after membership", sawWaiting, firstIndex.Round(time.Millisecond))
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
}

// Joining an empty pool: the member sends no index at all (Syncthing sends
// none for an empty folder), so the joiner waits only until it has seen
// the member connected and sharing the folder for a while (20 s), then
// shows the pool in sync like the creator.
func TestJoinStatusEmptyPool(t *testing.T) {
	c := NewCluster(t, 2)
	c.StartAll()
	A, B := c.Node(0), c.Node(1)
	_, code := c.CreatePool(A, "empty")
	c.Join(B, code, "empty")
	WaitMembers(t, c.Nodes, "empty", 2, 90*time.Second)
	for _, n := range c.Nodes {
		Eventually(t, 60*time.Second, n.Name+" shows the empty pool in sync", func() (bool, string) {
			d, err := n.TryPool("empty")
			if err != nil {
				return false, err.Error()
			}
			return d.State == "idle" && d.Completion >= 100 && d.MembersSynced == 1,
				fmt.Sprintf("state=%s completion=%.1f synced=%d/%d", d.State, d.Completion, d.MembersSynced, d.OtherMembers)
		})
	}
}

// countRegular counts the regular files below dir the way Tree does,
// without hashing them.
func countRegular(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // missing dir or a vanished temp file
		}
		if d.IsDir() && p != dir && (d.Name() == ".stfolder" || d.Name() == ".stversions") {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() && !strings.HasPrefix(d.Name(), ".syncthing.") && d.Name() != ".stignore" {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}
