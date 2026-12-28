//go:build integration

package integration

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pool"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// The two contents differ in length so a version is recognised by its size.
const (
	conflictOlder = "A-older-edit" // written on A, loses and becomes the copy
	conflictNewer = "B-newer"      // written on B, stays the current file
)

// conflictedPool makes a two-member pool with one conflict: same.txt was
// edited on both sides while disconnected, B's edit is newer. It returns
// once both members hold the copy (the older edit) next to the current file.
func conflictedPool(t *testing.T) (c *Cluster, A, B *Node, dirA, dirB, copyRel string) {
	t.Helper()
	c, dirA, dirB = twoMemberPool(t)
	A, B = c.Node(0), c.Node(1)
	WriteFile(t, filepath.Join(dirA, "same.txt"), "base")
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)

	c.Link(0, 1).Cut()
	waitOnline(t, c.Nodes, "proj", 0, 60*time.Second)
	now := time.Now()
	WriteFileAt(t, filepath.Join(dirA, "same.txt"), conflictOlder, now.Add(-time.Minute))
	WriteFileAt(t, filepath.Join(dirB, "same.txt"), conflictNewer, now)
	scanNow(t, A, "proj")
	scanNow(t, B, "proj")
	c.Link(0, 1).Restore()
	waitOnline(t, c.Nodes, "proj", 1, 90*time.Second)
	WaitConverged(t, 120*time.Second, nil, dirA, dirB)

	copies := conflictCopies(t, dirA, "same.sync-conflict-")
	if len(copies) != 1 {
		t.Fatalf("want exactly one conflict copy, got %v", copies)
	}
	copyRel = onlyKey(t, copies)
	// Which side's content becomes the copy is Syncthing's call: read it.
	for _, dir := range []string{dirA, dirB} {
		if got := ReadFile(t, filepath.Join(dir, copyRel)); got != conflictOlder {
			t.Fatalf("%s: copy holds %q, want %q", dir, got, conflictOlder)
		}
		if got := ReadFile(t, filepath.Join(dir, "same.txt")); got != conflictNewer {
			t.Fatalf("%s: current holds %q, want %q", dir, got, conflictNewer)
		}
	}
	return
}

// onlyKey returns the single key of m.
func onlyKey(t *testing.T, m map[string]string) string {
	t.Helper()
	if len(m) != 1 {
		t.Fatalf("want exactly one entry, got %v", m)
	}
	for k := range m {
		return k
	}
	return ""
}

// stashed maps the files below dir/.stversions named same* to their content.
func stashed(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join(dir, ".stversions")
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasPrefix(d.Name(), "same") {
			out[p] = ReadFile(t, p)
		}
		return nil
	})
	return out
}

// assertDiscarded checks the bookkeeping of one resolve on n: a .stversions
// file named same* (the current's or the copy's name) holds the discarded
// content, and the history
// has exactly one "resolved" entry for same.txt with the expected note.
func assertDiscarded(t *testing.T, n *Node, dir, discarded, note string) {
	t.Helper()
	found := false
	for _, c := range stashed(t, dir) {
		found = found || c == discarded
	}
	if !found {
		t.Errorf("no .stversions/same* file holds %q: %v", discarded, stashed(t, dir))
	}
	var es []model.HistoryEntry
	n.JSON(&es, "pool", "history", "proj", "--limit", "0")
	var got []model.HistoryEntry
	for _, e := range es {
		if e.Action == "resolved" && e.Path == "same.txt" {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0].Note != note {
		t.Errorf("want one resolved entry with note %q, got %+v", note, got)
	}
}

// conflictItem returns the listing entry of copyRel on n.
func conflictItem(t *testing.T, n *Node, copyRel string) model.ConflictItem {
	t.Helper()
	var v model.ConflictsView
	n.JSON(&v, "pool", "conflicts", "proj")
	for _, it := range v.Items {
		if it.Path == copyRel {
			return it
		}
	}
	t.Fatalf("%s: %s not listed: %+v", n.Name, copyRel, v)
	return model.ConflictItem{}
}

// assertResolvedEverywhere waits until neither member has the copy and both
// hold wantCurrent as same.txt, then checks nobody lists a conflict.
func assertResolvedEverywhere(t *testing.T, c *Cluster, dirA, dirB, copyRel, wantCurrent string) {
	t.Helper()
	Eventually(t, 120*time.Second, "copy gone and current settled on both members", func() (bool, string) {
		for _, dir := range []string{dirA, dirB} {
			if _, err := os.Stat(filepath.Join(dir, copyRel)); err == nil {
				return false, dir + ": copy still there"
			}
			b, err := os.ReadFile(filepath.Join(dir, "same.txt"))
			if err != nil || string(b) != wantCurrent {
				return false, dir + ": same.txt not yet " + wantCurrent
			}
		}
		return true, ""
	})
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	assertConflicts(t, c.Nodes, "proj", 0)
}

// discardedVersion is the local version of same.txt on n with the given
// size, i.e. what resolving stashed (a kept copy is listed with same.txt).
func discardedVersion(t *testing.T, n *Node, content string) model.FileVersion {
	t.Helper()
	for _, f := range versionsOf(t, n, "proj", "same.txt").Files {
		if f.Source == model.SourceLocal && f.Size == int64(len(content)) {
			return f
		}
	}
	t.Fatalf("%s: no local version of %d bytes in %+v", n.Name, len(content), versionsOf(t, n, "proj", "same.txt").Files)
	return model.FileVersion{}
}

// Syncthing writes the device of the winning version into the copy's name,
// so both members must name B (whose edit is in use), never as the origin of
// the copy; after another edit nobody is named.
func TestConflictNamesTheWinner(t *testing.T) {
	_, A, B, dirA, dirB, copyRel := conflictedPool(t)
	for _, n := range []*Node{A, B} {
		Eventually(t, 30*time.Second, n.Name+" names B", func() (bool, string) {
			got := conflictItem(t, n, copyRel).InUseBy
			return got == "node-"+B.Name, "in use by " + got
		})
	}
	// B is the winner: that B changed the file last is then still true, but
	// the content in use is no longer the one it won with.
	for _, edit := range []struct {
		n   *Node
		dir string
	}{{B, dirB}, {A, dirA}} {
		WriteFile(t, filepath.Join(edit.dir, "same.txt"), edit.n.Name+" edits again")
		scanNow(t, edit.n, "proj")
		WaitConverged(t, 60*time.Second, nil, dirA, dirB)
		for _, n := range []*Node{A, B} {
			if got := conflictItem(t, n, copyRel).InUseBy; got != "" {
				t.Errorf("%s: in use by %q after a later edit on %s, want no name", n.Name, got, edit.n.Name)
			}
		}
	}
}

func TestConflictResolveKeepCurrent(t *testing.T) {
	c, A, _, dirA, dirB, copyRel := conflictedPool(t)

	out := A.MustCLI("pool", "conflicts", "proj", "resolve", copyRel, "--keep", "current")
	if !strings.Contains(out, "1 resolved, 0 skipped") {
		t.Fatalf("resolve output: %s", out)
	}
	assertResolvedEverywhere(t, c, dirA, dirB, copyRel, conflictNewer)

	// the discarded copy is kept under its own name and listed with the
	// current file's versions; restoring it brings the copy back
	assertDiscarded(t, A, dirA, conflictOlder, "keep current")
	v := discardedVersion(t, A, conflictOlder)
	if v.Name != copyRel {
		t.Fatalf("version %+v: want name %s", v, copyRel)
	}
	A.MustCLI("pool", "restore", "proj", "same.txt", "--version", v.ID, "--in-place")
	if got := ReadFile(t, filepath.Join(dirA, copyRel)); got != conflictOlder {
		t.Fatalf("restored copy = %q, want %q", got, conflictOlder)
	}
	if got := ReadFile(t, filepath.Join(dirA, "same.txt")); got != conflictNewer {
		t.Fatalf("same.txt = %q, want it untouched (%q)", got, conflictNewer)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
}

func TestConflictResolveTakeCopy(t *testing.T) {
	c, A, _, dirA, dirB, copyRel := conflictedPool(t)

	out := A.MustCLI("pool", "conflicts", "proj", "resolve", copyRel, "--keep", "copy")
	if !strings.Contains(out, "1 resolved, 0 skipped") {
		t.Fatalf("resolve output: %s", out)
	}
	assertResolvedEverywhere(t, c, dirA, dirB, copyRel, conflictOlder)

	assertDiscarded(t, A, dirA, conflictNewer, "take copy")
	v := discardedVersion(t, A, conflictNewer)
	A.MustCLI("pool", "restore", "proj", "same.txt", "--version", v.ID, "--in-place")
	if got := ReadFile(t, filepath.Join(dirA, "same.txt")); got != conflictNewer {
		t.Fatalf("restored same.txt = %q, want %q", got, conflictNewer)
	}
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
}

// A file that changes between the listing and the resolve is skipped as
// "changed" and nothing is moved.
func TestConflictResolveChangedRace(t *testing.T) {
	_, A, _, dirA, _, copyRel := conflictedPool(t)
	item := conflictItem(t, A, copyRel)
	before := stashed(t, dirA)

	WriteFileAt(t, filepath.Join(dirA, "same.txt"), "edited after listing", time.Now())

	cl := api.NewClient(filepath.Join(A.Home, "blackup.sock"))
	res, err := cl.ResolveConflicts(context.Background(), "proj", model.ResolveRequest{
		Keep: "copy",
		Items: []model.ResolveItem{{Path: item.Path, Expect: model.ResolveExpect{
			Copy: item.Copy, Current: item.Current}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Resolved != 0 || res.Skipped != 1 || len(res.Items) != 1 || res.Items[0].Reason != "changed" {
		t.Fatalf("want one item skipped as changed, got %+v", res)
	}
	if got := ReadFile(t, filepath.Join(dirA, "same.txt")); got != "edited after listing" {
		t.Errorf("current was touched: %q", got)
	}
	if got := ReadFile(t, filepath.Join(dirA, copyRel)); got != conflictOlder {
		t.Errorf("copy was touched: %q", got)
	}
	if after := stashed(t, dirA); len(after) != len(before) {
		t.Errorf(".stversions changed by a skipped resolve: before %v, after %v", before, after)
	}
}

// setCleanupInterval makes Syncthing on n clean the pool's .stversions every
// few seconds instead of hourly (blackup does not manage this field, so the
// change stays).
func setCleanupInterval(t *testing.T, n *Node, poolName string, seconds int) {
	t.Helper()
	st := syncthingREST(t, n)
	folder := pool.DataFolderID(n.Pool(poolName).ID)
	var f map[string]any
	st.call(http.MethodGet, "/rest/config/folders/"+folder, nil, &f)
	v, ok := f["versioning"].(map[string]any)
	if !ok || v["type"] != "staggered" {
		t.Fatalf("folder versioning %v", f["versioning"])
	}
	v["cleanupIntervalS"] = seconds
	st.call(http.MethodPut, "/rest/config/folders/"+folder, f, nil)
}

// Final review C1: Syncthing's staggered cleanup keeps one version per
// interval of each name. Two copies of one current resolved with keep
// current are kept under their own names, so both survive a cleanup and
// stay listed and restorable (before, both were versions of same.txt one
// second apart and the cleanup deleted one of them).
func TestConflictResolveKeptCopiesSurviveCleanup(t *testing.T) {
	_, A, _, dirA, dirB, copy1 := conflictedPool(t)
	const second = "second copy content"
	copy2 := "same.sync-conflict-20261104-120000-ZZZZZZZ.txt"
	WriteFile(t, filepath.Join(dirA, copy2), second)
	WaitConverged(t, 60*time.Second, nil, dirA, dirB)
	setCleanupInterval(t, A, "proj", 2)

	out := A.MustCLI("pool", "conflicts", "proj", "resolve", "--all", "--keep", "current", "--yes")
	if !strings.Contains(out, "2 resolved, 0 skipped") {
		t.Fatalf("resolve output: %s", out)
	}
	// A canary proves that a cleanup ran: two versions of one name a second
	// apart, of which the cleanup keeps one.
	at := time.Now().Add(-5 * time.Minute)
	for i := range 2 {
		WriteFile(t, filepath.Join(dirA, ".stversions", versions.VersionName("canary.txt", at.Add(time.Duration(i)*time.Second))), "c")
	}
	Eventually(t, 90*time.Second, "a cleanup of .stversions", func() (bool, string) {
		m, _ := filepath.Glob(filepath.Join(dirA, ".stversions", "canary~*"))
		return len(m) == 1, fmt.Sprintf("canary versions %v", m)
	})

	byName := map[string]model.FileVersion{}
	for _, f := range versionsOf(t, A, "proj", "same.txt").Files {
		if f.Name != "" {
			byName[f.Name] = f
		}
	}
	v1, ok1 := byName[copy1]
	v2, ok2 := byName[copy2]
	if !ok1 || !ok2 || v1.Size != int64(len(conflictOlder)) || v2.Size != int64(len(second)) {
		t.Fatalf("kept copies after the cleanup: %+v", byName)
	}
	A.MustCLI("pool", "restore", "proj", "same.txt", "--version", v1.ID, "--in-place")
	if got := ReadFile(t, filepath.Join(dirA, copy1)); got != conflictOlder {
		t.Fatalf("restored %s = %q", copy1, got)
	}
	to := filepath.Join(t.TempDir(), "out")
	A.MustCLI("pool", "restore", "proj", "same.txt", "--version", v2.ID, "--to", to)
	if got := ReadFile(t, filepath.Join(to, copy2)); got != second {
		t.Fatalf("restored %s = %q", copy2, got)
	}
}
