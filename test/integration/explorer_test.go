//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pool"
)

// What was deleted on one device is found on another one and brought back for
// all: a file from what Syncthing kept, a folder from the hub's backup.
func TestExplorerFindsDeleted(t *testing.T) {
	needBorg(t)
	c, dirA, dirB, dirH := hubPool(t, keepAB, fastBackup)
	B, H := c.Node(1), c.Node(hubIndex)
	dirs := []string{dirA, dirB, dirH}
	files := map[string]string{"docs/budget.txt": "budget", "docs/keep.txt": "keep", "gone/x.txt": "x", "gone/deep/y.txt": "yy"}
	for p, text := range files {
		WriteFile(t, filepath.Join(dirA, p), text)
	}
	WaitConverged(t, time.Minute, nil, dirs...)
	assertFiles(t, files, dirs...)
	setupManualBackup(t, H, "proj")
	state := backupNow(t, H, "proj")

	before := time.Now().Truncate(time.Second)
	remove(t, filepath.Join(dirA, "docs/budget.txt"))
	remove(t, filepath.Join(dirA, "gone"))
	WaitConverged(t, time.Minute, nil, dirs...)
	attachHub(t, B, H)
	if v := states(t, B, "proj", true); v.List.Problem != "" || v.List.Origin != model.OriginHub || !v.List.Reachable ||
		len(v.States) != 1 || v.States[0].ID != state.ID {
		t.Fatalf("%+v", v)
	}
	isDeleted := func(e model.BrowseEntry) bool { return e.Status == model.StatusDeleted }
	e := waitEntry(t, B, "proj", "docs/budget.txt", isDeleted)
	if e.Kind != model.KindFile || e.Size != 6 || e.DeletedAt == nil || e.DeletedAt.Before(before) || e.DeletedAt.After(time.Now()) {
		t.Errorf("the hub kept the file when it was deleted: %+v", e)
	}
	e = waitEntry(t, B, "proj", "gone", isDeleted)
	if e.Kind != model.KindDir || e.Files != 2 {
		t.Errorf("%+v", e)
	}
	if v := browse(t, B, model.BrowseRequest{Pool: "proj", Dir: "docs"}); len(v.Entries) != 1 || v.Entries[0].Path != "docs/keep.txt" {
		t.Errorf("without what was deleted: %+v", v)
	}
	if v := browse(t, B, model.BrowseRequest{Pool: "proj", Search: "BUDG", Deleted: true}); len(v.Entries) != 1 || v.Entries[0].Path != "docs/budget.txt" {
		t.Errorf("search: %+v", v)
	}
	if out := B.MustCLI("pool", "browse", "proj", "docs"); !strings.Contains(out, "budget.txt") || !strings.Contains(out, "Deleted 2") {
		t.Errorf("command line: %s", out)
	}

	file := historyFrom(t, B, "proj", "docs/budget.txt", model.SourceLocal)
	if sum := runJob(t, B, model.RestoreRequest{Pool: "proj", Paths: []string{"docs/budget.txt"}, Version: file.ID, InPlace: true}); sum.Files != 1 || sum.Replaced != 0 {
		t.Errorf("%+v", sum)
	}
	folder := historyFrom(t, B, "proj", "gone", model.SourceBackup)
	if folder.ID != state.ID || !folder.Reachable {
		t.Errorf("%+v", folder)
	}
	if sum := runJob(t, B, model.RestoreRequest{Pool: "proj", Paths: []string{"gone"}, Version: folder.ID, InPlace: true}); sum.Files != 2 || len(sum.Skipped) != 0 {
		t.Errorf("%+v", sum)
	}
	WaitConverged(t, time.Minute, nil, dirs...)
	assertFiles(t, files, dirs...)
	assertConflicts(t, c.Nodes, "proj", 0)
	isHere := func(e model.BrowseEntry) bool { return e.Status == model.StatusHere }
	waitEntry(t, B, "proj", "docs/budget.txt", isHere)
	if e := waitEntry(t, B, "proj", "gone", isHere); e.Files != 2 {
		t.Errorf("%+v", e)
	}
}

// What is gone from the disk was deleted, even before Syncthing has looked;
// what is on its way here has not arrived yet.
func TestExplorerDeletedOrNotReceived(t *testing.T) {
	c := NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	B.EditConfig(func(cfg *config.Config) { cfg.FSWatcherDelayS = 3600 }) // B looks when it is told to
	c.StartAll()
	dirA, code := c.CreatePool(A, "proj")
	dirB := c.Join(B, code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	for _, p := range []string{"f.txt", "d/g.txt", "keep.txt"} {
		WriteFile(t, filepath.Join(dirA, p), "text")
	}
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	Eventually(t, time.Minute, "B is in sync", func() (bool, string) {
		d := B.Pool("proj")
		return d.State == "idle" && d.Completion == 100, fmt.Sprint(d.State, d.Completion)
	})
	folder := pool.DataFolderID(B.Pool("proj").ID)
	st := syncthingAPI(t, B)

	remove(t, filepath.Join(dirB, "f.txt"))
	remove(t, filepath.Join(dirB, "d"))
	v := browse(t, B, model.BrowseRequest{Pool: "proj", Deleted: true})
	for _, p := range []string{"f.txt", "d"} {
		if e := rows(v)[p]; e.Status != model.StatusDeleted {
			t.Errorf("just deleted: %+v", e)
		}
	}
	if e := rows(v)["keep.txt"]; e.Status != model.StatusHere || v.Files != 1 {
		t.Errorf("%+v", v)
	}
	if fi, ok, err := st.LocalFile(context.Background(), folder, "f.txt"); err != nil || !ok || fi.Deleted {
		t.Fatalf("Syncthing has looked already, so this test shows nothing: %+v %v %v", fi, ok, err)
	}
	scanNow(t, B, "proj")
	WaitConverged(t, time.Minute, nil, dirA, dirB)

	link := c.Link(0, 1)
	link.SetRate(256 << 10)
	randomFile(t, filepath.Join(dirA, "new", "big.bin"), 32<<20)
	e := waitEntry(t, B, "proj", "new/big.bin", func(model.BrowseEntry) bool { return true })
	if _, err := os.Lstat(filepath.Join(dirB, "new/big.bin")); err == nil {
		t.Fatal("the file has arrived already, so this test shows nothing")
	}
	if e.Status != model.StatusMissing || e.Size != 32<<20 {
		t.Errorf("not received yet: %+v", e)
	}
	if out := B.MustCLI("pool", "browse", "proj", "new"); !strings.Contains(out, "Not on this device yet") {
		t.Errorf("command line: %s", out)
	}
	if v := browse(t, B, model.BrowseRequest{Pool: "proj", Search: "big"}); len(v.Entries) != 1 || v.Entries[0].Status != model.StatusMissing {
		t.Errorf("search: %+v", v)
	}
	link.SetRate(0)
	waitEntry(t, B, "proj", "new/big.bin", func(e model.BrowseEntry) bool { return e.Status == model.StatusHere })
}

// Every state shows the pool as it was then, on the hub and on a client; a
// state that was pruned is gone, and both say so.
func TestExplorerState(t *testing.T) {
	needBorg(t)
	_, A, H, dirA, dirH := clientAndHub(t)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "one")
	WriteFile(t, filepath.Join(dirA, "d/x.txt"), "x")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	setupManualBackup(t, H, "p")
	s1 := backupNow(t, H, "p")
	WriteFile(t, filepath.Join(dirA, "a.txt"), "three")
	remove(t, filepath.Join(dirA, "d/x.txt"))
	WriteFile(t, filepath.Join(dirA, "d/y.txt"), "yy")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	s2 := backupNow(t, H, "p")
	remove(t, filepath.Join(dirA, "a.txt"))
	WriteFile(t, filepath.Join(dirA, "e/z.txt"), "zzz")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	s3 := backupNow(t, H, "p")

	attachHub(t, A, H)
	all := []model.PoolState{s3, s2, s1}
	for _, n := range []*Node{A, H} {
		if got := states(t, n, "p", true); !reflect.DeepEqual(got.States, all) || got.List.Incomplete || !got.List.AsOf.Equal(s3.Time) {
			t.Fatalf("%s: %+v, want %+v", n.Name, got, all)
		}
	}
	// "kind status size files" of each row
	const here, gone = model.StatusHere, model.StatusDeleted
	want := map[[2]string]map[string]string{
		{s1.ID, ""}:  {"a.txt": "file here 3 0", "d": "dir here 0 1"},
		{s1.ID, "d"}: {"d/x.txt": "file here 1 0"},
		{s1.ID, "e"}: {},
		{s2.ID, ""}:  {"a.txt": "file here 5 0", "d": "dir here 0 1"},
		{s2.ID, "d"}: {"d/x.txt": "file deleted 1 0", "d/y.txt": "file here 2 0"},
		{s3.ID, ""}:  {"a.txt": "file deleted 5 0", "d": "dir here 0 1", "e": "dir here 0 1"},
		{s3.ID, "d"}: {"d/x.txt": "file deleted 1 0", "d/y.txt": "file here 2 0"},
		{"", ""}:     {"a.txt": "file deleted 5 0", "d": "dir here 0 1", "e": "dir here 0 1"},
	}
	for at, rowsWanted := range want {
		var views [2]model.BrowseView
		for i, n := range []*Node{A, H} {
			v := browse(t, n, model.BrowseRequest{Pool: "p", Dir: at[1], At: at[0], Deleted: true})
			got := map[string]string{}
			for _, e := range v.Entries {
				got[e.Path] = fmt.Sprint(e.Kind, " ", e.Status, " ", e.Size, " ", e.Files)
				if at[0] != "" && e.Status == gone && (e.DeletedAt == nil) == (e.DeletedBefore == nil) {
					t.Errorf("%s: no date, or two: %+v", n.Name, e)
				}
			}
			if !reflect.DeepEqual(got, rowsWanted) {
				t.Errorf("%s: %v: %v, want %v", n.Name, at, got, rowsWanted)
			}
			v2 := browse(t, n, model.BrowseRequest{Pool: "p", Dir: at[1], At: at[0]})
			if slices.ContainsFunc(v2.Entries, func(e model.BrowseEntry) bool { return e.Status != here }) {
				t.Errorf("%s: deleted rows although not wanted: %+v", n.Name, v2)
			}
			views[i] = v
		}
		if at[0] != "" && !reflect.DeepEqual(views[0], views[1]) {
			t.Errorf("%v: the client shows %+v, the hub %+v", at, views[0], views[1])
		}
	}
	for _, n := range []*Node{A, H} {
		var ids []string
		for _, e := range pathHistory(t, n, "p", "d") {
			ids = append(ids, e.ID)
		}
		if !slices.Equal(ids, []string{s2.ID, s1.ID}) {
			t.Errorf("%s: d changed in %v", n.Name, ids)
		}
	}
	// the state the command line shows for a time is the one it restores
	at := s2.Time.Add(time.Millisecond).UTC().Format(time.RFC3339Nano)
	if out := A.MustCLI("pool", "browse", "p", "--at", at); !strings.Contains(out, s2.ID) {
		t.Errorf("--at %s: %s", at, out)
	}

	H.MustCLI("backup", "set", "--keep-within", "0", "--keep-daily", "1", "--keep-weekly", "0", "--keep-monthly", "0")
	s4 := backupNow(t, H, "p")
	if got := states(t, H, "p", false).States; slices.Contains(got, s1) || got[0] != s4 {
		t.Fatalf("not pruned: %+v", got)
	}
	_, err := apiOf(H).Browse(apiCtx(t), model.BrowseRequest{Pool: "p", At: s1.ID})
	if model.CodeOf(err) != model.CodeStateGone {
		t.Errorf("a pruned state on the hub: %v", err)
	}
	// A has not heard of it: its list still shows the state, restoring fails
	if v := browse(t, A, model.BrowseRequest{Pool: "p", At: s1.ID}); len(v.Entries) != 2 {
		t.Errorf("%+v", v)
	}
	startJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: s1.ID, InPlace: true})
	if job := waitJob(t, A, "p"); job.State != model.RestoreFailed || !strings.Contains(job.Error, "not found") {
		t.Errorf("%+v", job)
	} else {
		t.Logf("restoring a pruned state: %s", job.Error)
	}
	assertAbsent(t, dirA, "a.txt")
	restart(A) // so that it asks again
	if got := states(t, A, "p", true).States; slices.Contains(got, s1) || got[0] != s4 {
		t.Errorf("%+v", got)
	}
	_, err = apiOf(A).Browse(apiCtx(t), model.BrowseRequest{Pool: "p", At: s1.ID})
	if model.CodeOf(err) != model.CodeStateGone {
		t.Errorf("a pruned state on the client: %v", err)
	}
	_, err = apiOf(A).RestoreStart(apiCtx(t), model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: s1.ID, InPlace: true})
	if model.CodeOf(err) != model.CodeStateGone {
		t.Errorf("restoring a pruned state: %v", err)
	}
}

// Without the hub the last list still serves; what this device has can be
// restored, what only the hub has is refused with the reason.
func TestExplorerWithoutHub(t *testing.T) {
	needBorg(t)
	_, A, H, dirA, dirH := clientAndHub(t)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v1")
	WriteFile(t, filepath.Join(dirA, "d/x.txt"), "x")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	setupManualBackup(t, H, "p")
	s1 := backupNow(t, H, "p")
	WriteFile(t, filepath.Join(dirH, "a.txt"), "v2 longer") // A keeps v1
	remove(t, filepath.Join(dirA, "d/x.txt"))               // the hub keeps x
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	s2 := backupNow(t, H, "p")

	down := attachHub(t, A, H)
	touch(t, down)
	// never reached: no list, but what is kept here is listed
	if v := states(t, A, "p", true); v.List.Problem != model.ListUnreachable || v.List.Reachable || v.List.Origin != model.OriginNone || len(v.States) != 0 {
		t.Fatalf("%+v", v)
	}
	if e := historyFrom(t, A, "p", "a.txt", model.SourceLocal); e.Size != 2 {
		t.Errorf("%+v", e)
	}
	remove(t, down)
	restart(A)
	online := states(t, A, "p", true)
	if online.List.Problem != "" || !reflect.DeepEqual(online.States, []model.PoolState{s2, s1}) {
		t.Fatalf("%+v", online)
	}

	touch(t, down)
	restart(A)
	v := states(t, A, "p", true)
	if v.List.Problem != model.ListUnreachable || v.List.Reachable || v.List.Origin != model.OriginHub || !v.List.AsOf.Equal(s2.Time) ||
		!reflect.DeepEqual(v.States, online.States) {
		t.Fatalf("%+v", v)
	}
	if e := rows(browse(t, A, model.BrowseRequest{Pool: "p", Dir: "d", Deleted: true}))["d/x.txt"]; e.Status != model.StatusDeleted || e.DeletedAt == nil {
		t.Errorf("%+v", e)
	}
	if e := rows(browse(t, A, model.BrowseRequest{Pool: "p", At: s1.ID}))["a.txt"]; e.Size != 2 {
		t.Errorf("%+v", e)
	}
	out, err := A.CLI("pool", "browse", "p", "--at", "1s")
	if err != nil || !strings.Contains(out, s2.ID) {
		t.Errorf("command line: %s %v", out, err)
	}

	local := historyFrom(t, A, "p", "a.txt", model.SourceLocal)
	if !local.Reachable {
		t.Errorf("%+v", local)
	}
	sum := runJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"a.txt"}, Version: local.ID, Beside: true})
	if got := readStr(sum.Target); got != "v1" || filepath.Dir(sum.Target) != dirA {
		t.Errorf("%+v holds %q", sum, got)
	}
	for _, e := range pathHistory(t, A, "p", "d/x.txt") {
		if e.Reachable {
			t.Errorf("only the hub has it: %+v", e)
		}
	}
	for _, id := range []string{s1.ID, historyFrom(t, A, "p", "d/x.txt", model.SourceHub).ID} {
		req := model.RestoreRequest{Pool: "p", Paths: []string{"d/x.txt"}, Version: id, InPlace: true}
		if pre, err := apiOf(A).RestorePreview(apiCtx(t), req); err != nil || pre.Reachable || pre.Back != 1 {
			t.Errorf("preview of %s: %+v %v", id, pre, err)
		}
		_, err := apiOf(A).Restore(apiCtx(t), req)
		if model.CodeOf(err) != model.CodeHubUnreachable {
			t.Errorf("restore of %s: %v (code %q)", id, err, model.CodeOf(err))
		}
		startJob(t, A, req)
		if job := waitJob(t, A, "p"); job.State != model.RestoreFailed || !strings.Contains(job.Error, "not reachable") {
			t.Errorf("job of %s: %+v", id, job)
		}
	}
	assertAbsent(t, dirA, "d/x.txt")
}

// Ignored files never show, neither those that were ignored from the start nor
// those that the backup has from the time before.
func TestIgnoredNotListed(t *testing.T) {
	needBorg(t)
	c, A, H, dirA, dirH := clientAndHub(t)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "a")
	WriteFile(t, filepath.Join(dirA, "output/out.txt"), "out") // synced and backed up at first
	WriteFile(t, filepath.Join(dirA, "sub/old.tmp"), "old")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	setupManualBackup(t, H, "p")
	backupNow(t, H, "p")
	A.MustCLI("pool", "ignores", "p", "add", "output", "*.tmp", "private")
	for i, dir := range []string{dirA, dirH} {
		Eventually(t, time.Minute, "ignores on "+c.Node(i).Name, func() (bool, string) {
			got := readStr(filepath.Join(dir, ".stignore"))
			return strings.Contains(got, "private"), got
		})
	}
	WriteFile(t, filepath.Join(dirA, "private/x.txt"), "x")
	WriteFile(t, filepath.Join(dirA, "sub/new.tmp"), "new")
	WriteFile(t, filepath.Join(dirA, "sub/seen.txt"), "seen")
	scanNow(t, A, "p")
	Eventually(t, time.Minute, "seen.txt on H", func() (bool, string) { return readStr(filepath.Join(dirH, "sub/seen.txt")) == "seen", "" })
	remove(t, filepath.Join(dirA, "sub/old.tmp")) // ignored and gone is still ignored
	attachHub(t, A, H)
	if v := states(t, A, "p", true); len(v.States) != 1 {
		t.Fatalf("%+v", v)
	}
	waitEntry(t, A, "p", "sub/seen.txt", func(e model.BrowseEntry) bool { return e.Status == model.StatusHere })
	for dir, want := range map[string][]string{"": {"sub", "a.txt"}, "sub": {"sub/seen.txt"}, "output": nil, "private": nil} {
		var got []string
		v := browse(t, A, model.BrowseRequest{Pool: "p", Dir: dir, Deleted: true})
		for _, e := range v.Entries {
			got = append(got, e.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v, want %v", dir, got, want)
		}
	}
	for _, text := range []string{"tmp", "out", "private", "output", "x.txt"} {
		if v := browse(t, A, model.BrowseRequest{Pool: "p", Search: text, Deleted: true}); len(v.Entries) != 0 {
			t.Errorf("search for %q: %+v", text, v.Entries)
		}
	}
	// the state from before has them
	past := browse(t, A, model.BrowseRequest{Pool: "p", At: states(t, A, "p", false).States[0].ID, Dir: "output"})
	if len(past.Entries) != 1 {
		t.Errorf("%+v", past)
	}
}

// A pool with a file shared below an ignored folder can be browsed on both
// devices, and restored. Syncthing marks the folder as ignored on one of the two,
// here on A; both list it with what is shared in it, and only that.
func TestExplorerSharedBelowIgnored(t *testing.T) {
	c, dirA, dirB := twoMemberPool(t)
	A := c.Node(0)
	WriteFile(t, filepath.Join(dirA, "f.txt"), "f")
	WriteFile(t, filepath.Join(dirA, "g.txt"), "g1")
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	A.MustCLI("pool", "ignores", "proj", "add", "!/a/b", "/a")
	for _, dir := range []string{dirA, dirB} {
		Eventually(t, time.Minute, "ignores in "+dir, func() (bool, string) {
			got := readStr(filepath.Join(dir, ".stignore"))
			return strings.Contains(got, "!/a/b"), got
		})
	}
	WriteFile(t, filepath.Join(dirA, "a/b"), "shared")
	WriteFile(t, filepath.Join(dirA, "a/c"), "ignored")
	scanNow(t, A, "proj")                   // a new folder that is ignored is not watched
	remove(t, filepath.Join(dirB, "g.txt")) // A keeps it
	Eventually(t, time.Minute, "a/b on B, and g.txt gone from A", func() (bool, string) {
		_, err := os.Lstat(filepath.Join(dirA, "g.txt"))
		return err != nil && readStr(filepath.Join(dirB, "a/b")) == "shared", fmt.Sprint(Tree(t, dirA), Tree(t, dirB))
	})
	assertAbsent(t, dirB, "a/c")
	here := func(e model.BrowseEntry) bool { return e.Status == model.StatusHere }
	for _, n := range c.Nodes {
		waitEntry(t, n, "proj", "a", here)
		waitEntry(t, n, "proj", "a/b", here)
		if v := browse(t, n, model.BrowseRequest{Pool: "proj", Dir: "a", Deleted: true}); len(v.Entries) != 1 {
			t.Errorf("%s lists what is ignored: %s", n.Name, describeRows(v))
		}
	}

	WriteFile(t, filepath.Join(dirA, "h.txt"), "h")
	waitEntry(t, A, "proj", "h.txt", here)
	waitEntry(t, A, "proj", "f.txt", here)
	waitEntry(t, A, "proj", "g.txt", func(e model.BrowseEntry) bool { return e.Status == model.StatusDeleted })
	kept := historyFrom(t, A, "proj", "g.txt", model.SourceLocal)
	runJob(t, A, model.RestoreRequest{Pool: "proj", Paths: []string{"g.txt"}, Version: kept.ID, InPlace: true})
	waitEntry(t, A, "proj", "g.txt", here)
	for _, n := range c.Nodes {
		Eventually(t, time.Minute, "three files on "+n.Name, func() (bool, string) {
			v := browse(t, n, model.BrowseRequest{Pool: "proj", Search: ".TXT"})
			return len(v.Entries) == 3, describeRows(v)
		})
	}
}

// A paused device can be browsed, and restored; the others get it afterwards.
func TestExplorerPaused(t *testing.T) {
	needBorg(t)
	_, A, H, dirA, dirH := clientAndHub(t)
	WriteFile(t, filepath.Join(dirA, "a.txt"), "v1")
	WriteFile(t, filepath.Join(dirA, "d/x.txt"), "x")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	setupManualBackup(t, H, "p")
	s1 := backupNow(t, H, "p")
	WriteFile(t, filepath.Join(dirH, "a.txt"), "v2 longer")
	remove(t, filepath.Join(dirH, "d"))
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	backupNow(t, H, "p")
	attachHub(t, A, H)
	pauseNode(t, A)

	if v := states(t, A, "p", true); len(v.States) != 2 || v.List.Problem != "" {
		t.Fatalf("%+v", v)
	}
	WriteFile(t, filepath.Join(dirA, "made-while-paused.txt"), "new")
	v := rows(browse(t, A, model.BrowseRequest{Pool: "p", Deleted: true}))
	if v["a.txt"].Status != model.StatusHere || v["made-while-paused.txt"].Status != model.StatusHere || v["d"].Status != model.StatusDeleted || len(v) != 3 {
		t.Errorf("%+v", v)
	}
	local := historyFrom(t, A, "p", "a.txt", model.SourceLocal)
	for _, req := range []model.RestoreRequest{
		{Pool: "p", Paths: []string{"a.txt"}, Version: local.ID, InPlace: true},
		{Pool: "p", Paths: []string{"d"}, Version: s1.ID, InPlace: true},
	} {
		if pre, err := apiOf(A).RestorePreview(apiCtx(t), req); err != nil || !pre.Paused || !pre.Reachable || pre.Back+pre.Changed != 1 {
			t.Errorf("%+v %v", pre, err)
		}
		runJob(t, A, req)
	}
	want := map[string]string{"a.txt": "v1", "d/x.txt": "x", "made-while-paused.txt": "new"}
	assertFiles(t, want, dirA)
	assertPaused(t, A)
	if got := readStr(filepath.Join(dirH, "a.txt")); got != "v2 longer" {
		t.Errorf("synced while paused: %q", got)
	}
	resumeNode(t, A)
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	assertFiles(t, want, dirA, dirH)
}

// What only the hub kept comes back through a job, in place and beside, also if
// the hub has no backup.
func TestRestoreJobFromHubVersions(t *testing.T) {
	_, A, H, dirA, dirH := clientAndHub(t)
	WriteFile(t, filepath.Join(dirA, "docs/a.txt"), "v1")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	WriteFile(t, filepath.Join(dirA, "docs/a.txt"), "v2 longer")
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	attachHub(t, A, H)
	if v := states(t, A, "p", true); v.List.Problem != "" || v.List.Origin != model.OriginNone || len(v.States) != 0 {
		t.Fatalf("%+v", v)
	}
	es := pathHistory(t, A, "p", "docs/a.txt")
	if len(es) != 2 || !es[0].Current || es[1].Source != model.SourceHub || es[1].Size != 2 || !es[1].Reachable {
		t.Fatalf("%+v", es)
	}
	req := model.RestoreRequest{Pool: "p", Paths: []string{"docs/a.txt"}, Version: es[1].ID, Beside: true}
	pre, err := apiOf(A).RestorePreview(apiCtx(t), req)
	if err != nil || pre.Name == "" || pre.Bytes != 2 || !pre.Fits {
		t.Fatalf("%+v %v", pre, err)
	}
	sum := runJob(t, A, req)
	if sum.Target != filepath.Join(dirA, "docs", pre.Name) || sum.Files != 1 || readStr(sum.Target) != "v1" {
		t.Errorf("beside: %+v holds %q, the preview said %s", sum, readStr(sum.Target), pre.Name)
	}
	req.Beside, req.InPlace = false, true
	if sum = runJob(t, A, req); sum.Files != 1 || sum.Replaced != 1 {
		t.Errorf("in place: %+v", sum)
	}
	WaitConverged(t, time.Minute, nil, dirA, dirH)
	assertFiles(t, map[string]string{"docs/a.txt": "v1", "docs/" + pre.Name: "v1"}, dirA, dirH)
	if es := historyFrom(t, A, "p", "docs/a.txt", model.SourceLocal); es.Size != 9 {
		t.Errorf("the replaced file must be kept: %+v", es)
	}
}

const workPrefix = ".blackup-restore-" // versions.WorkPrefix

// watchNames looks for names of a working folder in dir until stop is called,
// which returns those it saw. Syncthing's own folders count too.
func watchNames(t *testing.T, dir string) (stop func() []string) {
	end := make(chan struct{})
	var wg sync.WaitGroup
	seen := map[string]bool{}
	wg.Go(func() {
		for {
			_ = filepath.WalkDir(dir, func(p string, _ fs.DirEntry, err error) error {
				if err == nil && isWorkName(p) {
					rel, _ := filepath.Rel(dir, p)
					seen[rel] = true
				}
				return nil
			})
			select {
			case <-end:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	halt := sync.OnceFunc(func() { close(end); wg.Wait() })
	t.Cleanup(halt)
	return func() []string {
		halt()
		out := []string{}
		for p := range seen {
			out = append(out, p)
		}
		return out
	}
}

func isWorkName(p string) bool {
	return strings.Contains(p, workPrefix) || strings.Contains(p, "blackup-restore.tmp")
}

// watchItems collects the paths that n's Syncthing takes from other devices or
// finds here, from now on. stop returns them.
func watchItems(t *testing.T, n *Node) (stop func() map[string]bool) {
	t.Helper()
	st := syncthingAPI(t, n)
	types := []string{"ItemStarted", "ItemFinished", "LocalIndexUpdated"}
	first, err := st.Events(context.Background(), 0, types, time.Second) // begins the subscription
	if err != nil {
		t.Fatal(err)
	}
	last := 0
	if len(first) > 0 {
		last = first[len(first)-1].ID
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	paths := map[string]bool{}
	var failure string
	take := func(timeout time.Duration) int {
		es, err := st.Events(context.Background(), last, types, timeout)
		if err != nil {
			failure = err.Error()
			return 0
		}
		for _, e := range es {
			if e.ID != last+1 {
				failure = fmt.Sprintf("events %d to %d are lost", last+1, e.ID-1)
			}
			last = e.ID
			var d struct {
				Item      string
				Filenames []string
			}
			if err := json.Unmarshal(e.Data, &d); err != nil {
				failure = err.Error()
			}
			for _, p := range append(d.Filenames, d.Item) {
				if p != "" {
					paths[p] = true
				}
			}
		}
		return len(es)
	}
	wg.Go(func() {
		for ctx.Err() == nil && failure == "" {
			take(time.Second)
		}
	})
	halt := func() { cancel(); wg.Wait() }
	t.Cleanup(halt)
	return func() map[string]bool {
		t.Helper()
		halt()
		for failure == "" && take(time.Second) > 0 {
		}
		if failure != "" {
			t.Errorf("watching Syncthing of %s: %s", n.Name, failure)
		}
		return paths
	}
}

// A copy beside a folder reaches the other device complete and only under its
// final name, also while Syncthing cleans up earlier versions all the time.
func TestBesideSyncsWhole(t *testing.T) {
	needBorg(t)
	const files = 2000
	c := NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	bin, hold := stallingBorg(t, 0)
	A.EditConfig(func(cfg *config.Config) { fastBackup(cfg); cfg.BorgPath = bin })
	c.StartAll()
	dirA, code := c.CreatePool(A, "p")
	for i := range files {
		WriteFile(t, filepath.Join(dirA, "photos", fmt.Sprintf("%02d", i%40), fmt.Sprintf("%04d.txt", i)), strings.Repeat(fmt.Sprintf("%04d ", i), 200))
	}
	// names that Syncthing's cleanup would take for old versions
	WriteFile(t, filepath.Join(dirA, "photos/note~20200101-000000.txt"), "note")
	WriteFile(t, filepath.Join(dirA, "photos/old~20200101-000000/in.txt"), "in")
	dirB := c.Join(B, code, "p")
	WaitMembers(t, c.Nodes, "p", 2, 90*time.Second)
	WaitConverged(t, 2*time.Minute, nil, dirA, dirB)
	setupManualBackup(t, A, "p")
	state := backupNow(t, A, "p")
	setCleanupInterval(t, A, "p", 1)

	diskA, diskB := watchNames(t, filepath.Join(dirA, ".stversions")), watchNames(t, dirB)
	itemsA, itemsB := watchItems(t, A), watchItems(t, B)
	touch(t, hold)
	startJob(t, A, model.RestoreRequest{Pool: "p", Paths: []string{"photos"}, Version: state.ID, Beside: true})
	Eventually(t, 2*time.Minute, "everything to be unpacked", func() (bool, string) {
		job, err := apiOf(A).RestoreJob(apiCtx(t), "p")
		if err != nil || job.State != model.RestoreRunning {
			t.Fatalf("%+v %v", job, err)
		}
		return job.Files == files+2, fmt.Sprint(job.Files)
	})
	// Now Syncthing cleans up twice, the second time from begin to end with all of
	// it there.
	for _, bait := range []string{"bait1~20200101-000000.txt", "bait2~20200101-000000.txt"} {
		p := filepath.Join(dirA, ".stversions", bait)
		WriteFile(t, p, "an old version")
		Eventually(t, time.Minute, "Syncthing to delete an old version", func() (bool, string) {
			_, err := os.Lstat(p)
			return errors.Is(err, fs.ErrNotExist), bait
		})
	}
	remove(t, hold)
	job := waitJob(t, A, "p")
	if job.State != model.RestoreDone {
		t.Fatalf("%+v", job)
	}
	sum := *job.Summary
	name := filepath.Base(sum.Target)
	if sum.Files != files+2 || len(sum.Skipped) != 0 || filepath.Dir(sum.Target) != dirA || !strings.HasPrefix(name, "photos_") {
		t.Fatalf("%+v", sum)
	}
	want := Tree(t, filepath.Join(dirA, "photos"))
	if len(want) != files+2 {
		t.Fatalf("%d files in the original", len(want))
	}
	if ok, why := equalTrees(want, Tree(t, sum.Target)); !ok {
		t.Errorf("the copy: %s", why)
	}
	Eventually(t, 2*time.Minute, "the copy on B", func() (bool, string) { return equalTrees(want, Tree(t, filepath.Join(dirB, name))) })
	WaitConverged(t, time.Minute, nil, dirA, dirB)

	if seen := diskA(); len(seen) == 0 {
		t.Error("the watch did not even see the working folder on A, so it shows nothing about B")
	}
	if seen := diskB(); len(seen) != 0 {
		t.Errorf("on the disk of B: %v", seen)
	}
	// All that the copy consists of, and nothing else of it.
	parts := map[string]bool{name: true}
	for p := range want {
		for p = name + "/" + p; p != name; p = path.Dir(p) {
			parts[p] = true
		}
	}
	for n, stop := range map[string]func() map[string]bool{"A": itemsA, "B": itemsB} {
		got := stop()
		for p := range got {
			if isWorkName(p) || strings.HasPrefix(p, ".stversions") || strings.HasPrefix(p, name) && !parts[p] {
				t.Errorf("Syncthing of %s had %s", n, p)
			}
		}
		for p := range parts {
			if !got[p] {
				t.Errorf("Syncthing of %s did not tell of %s", n, p)
			}
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dirA, ".stversions", workPrefix+"*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	assertConflicts(t, c.Nodes, "p", 0)
}

// stallingBorg is borg whose export-tar gives the first part of an archive and,
// while the file hold exists, no more. With first 0 it gives everything but the
// end marker.
func stallingBorg(t *testing.T, first int) (bin, hold string) {
	t.Helper()
	real := borgProgram(t)
	hold = filepath.Join(mkTemp(t, "bkd"), "hold")
	t.Cleanup(func() { os.Remove(hold) }) // ends the script if it still waits
	if first == 0 {
		return writeScript(t, fmt.Sprintf(`if [ "$1" = export-tar ] && [ -e '%[2]s' ]; then
  '%[1]s' "$@" >'%[2]s.tar' || exit
  head -c -1024 '%[2]s.tar'
  while [ -e '%[2]s' ]; do sleep 0.1; done
  tail -c 1024 '%[2]s.tar'
  exit 0
fi
exec '%[1]s' "$@"
`, real, hold)), hold
	}
	return writeScript(t, fmt.Sprintf(`if [ "$1" = export-tar ] && [ -e '%[2]s' ]; then
  '%[1]s' "$@" | { head -c %[3]d; while [ -e '%[2]s' ]; do sleep 0.1; done; cat; }
  exit "${PIPESTATUS[0]}"
fi
exec '%[1]s' "$@"
`, real, hold, first)), hold
}

// A daemon that ends in the middle of a restore leaves only whole files, and a
// copy beside not at all.
func TestRestoreJobDaemonStops(t *testing.T) {
	needBorg(t)
	const files, size = 300, 20 << 10
	bin, hold := stallingBorg(t, files*size/2)
	c := NewCluster(t, 1)
	A := c.Node(0)
	A.EditConfig(func(cfg *config.Config) { fastBackup(cfg); cfg.BorgPath = bin })
	A.Start()
	dir, _ := c.CreatePool(A, "p")
	file := func(i int) string { return fmt.Sprintf("d/%03d.txt", i) }
	oldText := func(i int) string { return strings.Repeat(fmt.Sprintf("old%05d", i), size/8) }
	newText := func(i int) string { return fmt.Sprintf("new %d", i) }
	for i := range files {
		WriteFile(t, filepath.Join(dir, file(i)), oldText(i))
	}
	setupManualBackup(t, A, "p")
	state := backupNow(t, A, "p")
	for i := range files {
		WriteFile(t, filepath.Join(dir, file(i)), newText(i))
	}
	beside := model.RestoreRequest{Pool: "p", Paths: []string{"d"}, Version: state.ID, Beside: true}
	inPlace := model.RestoreRequest{Pool: "p", Paths: []string{"d"}, Version: state.ID, InPlace: true}
	halfWay := func(req model.RestoreRequest) {
		t.Helper()
		touch(t, hold)
		startJob(t, A, req)
		Eventually(t, time.Minute, "half of the restore", func() (bool, string) {
			job, err := apiOf(A).RestoreJob(apiCtx(t), "p")
			if err != nil || job.State != model.RestoreRunning {
				t.Fatalf("%+v %v", job, err)
			}
			return job.Files >= files/3, fmt.Sprint(job.Files)
		})
	}
	// whole reads d: how many files have the old text, all others the new one
	whole := func() (restored int) {
		t.Helper()
		for i := range files {
			switch got := readStr(filepath.Join(dir, file(i))); got {
			case oldText(i):
				restored++
			case newText(i):
			default:
				t.Fatalf("%s is neither old nor new: %.40q (%d bytes)", file(i), got, len(got))
			}
		}
		return restored
	}
	top := func() (names []string) {
		es, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if !slices.Contains(alwaysExcluded, e.Name()) {
				names = append(names, e.Name())
			}
		}
		return names
	}
	work := func() []string {
		w, _ := filepath.Glob(filepath.Join(dir, ".stversions", workPrefix+"*"))
		return w
	}

	for name, stop := range map[string]func(){"stop": A.Stop, "SIGKILL": A.Kill} {
		halfWay(beside)
		if len(work()) != 1 {
			t.Fatalf("%s: working folders %v", name, work())
		}
		stop()
		remove(t, hold)
		if got := top(); !slices.Equal(got, []string{"d"}) {
			t.Errorf("%s: part of a copy is in the pool: %v", name, got)
		}
		left := work()
		if want := map[string]int{"stop": 0, "SIGKILL": 1}[name]; len(left) != want {
			t.Errorf("%s: working folders %v, want %d", name, left, want)
		}
		// Beside it one that is newer than the daemon, so that it could belong to a
		// restore that runs, and a folder of the user.
		newer, users := filepath.Join(dir, ".stversions", workPrefix+"1newer"), filepath.Join(dir, ".stversions", workPrefix+"users")
		others := []string{newer, users}
		if name == "SIGKILL" {
			WriteFile(t, filepath.Join(newer, ".syncthing.blackup-restore.tmp"), "")
			WriteFile(t, filepath.Join(users, "f.txt"), "f")
			later := time.Now().Add(time.Hour)
			if err := os.Chtimes(newer, later, later); err != nil {
				t.Fatal(err)
			}
		}
		A.Start()
		if job, err := apiOf(A).RestoreJob(apiCtx(t), "p"); err != nil || job.State != "" {
			t.Errorf("%s: a new daemon knows no job: %+v %v", name, job, err)
		}
		if name != "SIGKILL" {
			continue
		}
		Eventually(t, time.Minute, "the working folder removed", func() (bool, string) {
			return !slices.Contains(work(), left[0]), fmt.Sprint(work())
		})
		holdsFor(t, time.Second, "the others", func() (bool, string) {
			w := work()
			slices.Sort(w)
			return slices.Equal(w, others), fmt.Sprint(w)
		})
		for _, p := range others {
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	if n := whole(); n != 0 {
		t.Errorf("a copy beside changed %d files", n)
	}

	halfWay(inPlace)
	A.Stop()
	remove(t, hold)
	n := whole()
	if n < files/3 || n >= files {
		t.Errorf("stopped in the middle, but %d of %d files are restored", n, files)
	}
	es, err := os.ReadDir(filepath.Join(dir, "d"))
	if err != nil || len(es) != files {
		t.Errorf("%d names in the folder, want %d (%v)", len(es), files, err)
	}
	A.Start()
	sum := runJob(t, A, inPlace) // goes on where it was
	if sum.Files != files-n || sum.Unchanged != n || len(sum.Skipped) != 0 {
		t.Errorf("%d were restored before: %+v", n, sum)
	}
	if n := whole(); n != files {
		t.Errorf("%d of %d", n, files)
	}
	copied := runJob(t, A, beside)
	if copied.Files != files || !slices.Equal(top(), []string{"d", filepath.Base(copied.Target)}) {
		t.Errorf("%+v, in the pool %v", copied, top())
	}
}
