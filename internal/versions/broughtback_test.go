package versions

import (
	"context"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// lostEnv is a device whose first backup has items that were deleted since.
// Its Syncthing has never heard of them; its tree is cached.
func lostEnv(t *testing.T, items ...borg.Item) (e *exEnv, version string) {
	t.Helper()
	e = newExEnv(t)
	e.synced(t, ct.File("stays", 1, 0))
	l := &ct.Lists{}
	version = "backup:" + l.Add(append(items, ct.File("stays", 1, 0))...).Name
	l.Add(ct.File("stays", 1, 0))
	e.s.d.Backup = listBackup{l}
	e.browse(t, model.BrowseRequest{})
	return e, version
}

func (e *exEnv) bringBack(t *testing.T, version string, paths ...string) {
	t.Helper()
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: paths, Version: version, InPlace: true})
	if err != nil || len(sum.Skipped) > 0 {
		t.Fatalf("%+v %v", sum, err)
	}
}

var lostFolder = []borg.Item{ct.Folder("old", 0), ct.File("old/b", 2, 0), ct.Folder("old/in", 0), ct.File("old/in/a", 4, 0), ct.Link("old/l", "b"),
	ct.File("one", 8, 0), ct.Link("way", "stays")}

// What was brought back is in the list at once, also if this device's Syncthing
// never heard of it: it was deleted before the device joined.
func TestBrowseBroughtBack(t *testing.T) {
	e, version := lostEnv(t, lostFolder...)
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "dir old deleted 2 before 120", "file one deleted 8 before 120", "file stays here 1", "link way deleted 5 before 120")
	e.bringBack(t, version, "old")
	e.bringBack(t, version, "one")
	e.bringBack(t, version, "way")
	e.wantWaits(t, "old", "one", "way") // the folder once
	check := func(when string) {
		t.Helper()
		t.Log(when)
		for _, deleted := range []bool{false, true} {
			v := e.browse(t, model.BrowseRequest{Deleted: deleted})
			wantRows(t, v, "dir old here 2", "file one here 8", "file stays here 1", "link way here 5")
			wantSums(t, v, 4, 15)
			v = e.browse(t, model.BrowseRequest{Dir: "old", Deleted: deleted})
			wantRows(t, v, "dir old/in here 1", "file old/b here 2", "link old/l here 1")
			wantSums(t, v, 2, 6)
			wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old/in", Deleted: deleted}), "file old/in/a here 4")
			wantRows(t, e.browse(t, model.BrowseRequest{Search: "old/", Deleted: deleted}), "dir old/in here 1", "file old/in/a here 4", "file old/b here 2", "link old/l here 1")
		}
	}
	check("not scanned")
	e.scanning = true
	e.treeOf = append(e.treeOf, lostFolder[:2]...)
	e.later()
	check("half")
	// Files came one by one, so that there can have been a scan before the last.
	e.scanning = false
	e.later()
	check("idle after a scan that ended too early")
	e.treeOf = append(e.treeOf, lostFolder[2:]...)
	e.later()
	check("complete")
	e.wantWaits(t)
}

// Bringing back something in a folder that is there: only that is new.
func TestBrowseBroughtBackInto(t *testing.T) {
	e, version := lostEnv(t, ct.Folder("docs", 0), ct.File("docs/a", 2, 0), ct.File("docs/known", 4, 0), ct.Folder("docs/new", 0), ct.File("docs/new/x", 8, 0), ct.File("docs/there", 16, 0))
	e.synced(t, ct.Folder("docs", 0), ct.File("docs/there", 16, 0))
	e.put(t, ct.File("docs/unknown", 32, 0)) // could be ignored
	e.files["docs/known"] = syncthing.FileInfo{Deleted: true, Version: []string{"AAAAAAA:2"}}
	e.later()
	e.browse(t, model.BrowseRequest{})
	e.bringBack(t, version, "docs")
	e.wantWaits(t, "docs/a", "docs/new")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "docs", Deleted: true}), "dir docs/new here 1", "file docs/a here 2", "file docs/known here 4", "file docs/there here 16")
}

// A list that was asked for in the middle must not keep what came after it.
func TestBrowseWhileBringingBack(t *testing.T) {
	for _, paused := range []bool{false, true} {
		e, version := lostEnv(t, lostFolder...)
		if paused {
			e.treeErr = io.ErrUnexpectedEOF
			e.later()
		}
		ctx, cancel := context.WithCancel(context.Background())
		half := &halfBackup{listBackup: e.s.d.Backup.(listBackup), after: 3*512 + 1}
		half.then = func() {
			e.later() // the tree is read in the middle, too
			e.treeOf = append(e.treeOf, lostFolder[0])
			if v := e.browse(t, model.BrowseRequest{Deleted: true}); !slices.ContainsFunc(rows(v), func(r string) bool { return r == "dir old here 1" }) {
				t.Errorf("in the middle: %q", rows(v))
			}
			cancel()
		}
		e.s.d.Backup = half
		_, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"old"}, Version: version, InPlace: true})
		if err == nil {
			t.Fatal("no error")
		}
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old"}), "file old/b here 2")
		e.s.d.Backup = half.listBackup
		e.now = e.now.Add(time.Second)
		e.bringBack(t, version, "old") // the rest
		v := e.browse(t, model.BrowseRequest{})
		if !slices.Contains(rows(v), "dir old here 2") || v.Files != 3 {
			t.Errorf("paused %v, after it: %d files, %q", paused, v.Files, rows(v))
		}
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old"}), "dir old/in here 1", "file old/b here 2", "link old/l here 1")
	}
}

// halfBackup breaks off after so many bytes of an export: here with the header
// that follows old/b, so that this one is complete.
type halfBackup struct {
	listBackup
	after int
	then  func()
}

func (h *halfBackup) Export(ctx context.Context, pool, name string, paths []string, w io.Writer) error {
	pr, pw := io.Pipe()
	go func() { pw.CloseWithError(h.listBackup.Export(ctx, pool, name, paths, pw)) }()
	defer pr.Close()
	if _, err := io.CopyN(w, pr, int64(h.after)); err != nil {
		return err
	}
	h.then()
	<-ctx.Done()
	return ctx.Err()
}

// A reset can bring back any number of single files. What is remembered of them
// is bounded, by their folders, and none is missing from the lists.
func TestBrowseBroughtBackMany(t *testing.T) {
	var items, dirs []borg.Item
	for d := range 3 {
		dir := ct.Folder(fmt.Sprintf("d%d", d), 0)
		dirs = append(dirs, dir)
		items = append(items, dir)
		for f := range 450 {
			items = append(items, ct.File(fmt.Sprintf("d%d/f%03d", d, f), 1, 0))
		}
	}
	e, version := lostEnv(t, items...)
	e.synced(t, dirs...)
	e.later()
	e.browse(t, model.BrowseRequest{})
	e.bringBack(t, version, ".")
	if n := len(e.waits()); n > maxCopied {
		t.Fatalf("%d are remembered", n)
	}
	for range 2 { // the folders are in the tree, but that says nothing
		v := e.browse(t, model.BrowseRequest{})
		wantRows(t, v, "dir d0 here 450", "dir d1 here 450", "dir d2 here 450", "file stays here 1")
		wantSums(t, v, 1351, 1351)
		for d := range 3 {
			if v := e.browse(t, model.BrowseRequest{Dir: fmt.Sprintf("d%d", d)}); v.Total != 450 || v.Files != 450 {
				t.Fatalf("d%d: %d rows, %d files", d, v.Total, v.Files)
			}
		}
		e.later()
	}
	e.treeOf = append(e.treeOf, slices.DeleteFunc(items, func(it borg.Item) bool { return it.Type == "d" })...)
	e.now = e.now.Add(time.Hour)
	e.browse(t, model.BrowseRequest{Dir: "d0"})
	e.wantWaits(t)
}

// A scan during the restore can have seen the file made last, but not one made
// earlier: that one waits for the watcher, however long this is set to wait.
func TestBrowseBroughtBackSlowWatcher(t *testing.T) {
	for _, delay := range []time.Duration{0, 2 * time.Minute, 3 * time.Hour} {
		e, version := lostEnv(t, ct.Folder("old", 0), ct.File("old/a", 2, 0), ct.File("old/b", 4, 0))
		e.s.d.WatcherDelay = delay
		e.bringBack(t, version, "old")
		done := e.now
		e.treeOf = append(e.treeOf, ct.Folder("old", 0), ct.File("old/b", 4, 0)) // b was made last
		for _, after := range []time.Duration{0, 30 * time.Second, delay + 59*time.Second} {
			e.now = done.Add(after)
			wantRows(t, e.browse(t, model.BrowseRequest{Dir: "old"}), "file old/a here 2", "file old/b here 4")
			e.wantWaits(t, "old")
		}
		e.now = done.Add(delay + time.Minute + treeFor)
		e.browse(t, model.BrowseRequest{Dir: "old"})
		e.wantWaits(t)
	}
}

// Syncthing is asked about single files one after the other, so not about all.
func TestBrowseBroughtBackQuestions(t *testing.T) {
	dir := ct.Folder("d", 0)
	items := []borg.Item{dir}
	for f := range 2500 {
		items = append(items, ct.File(fmt.Sprintf("d/f%04d", f), 1, 0))
	}
	e, version := lostEnv(t, items...)
	e.synced(t, dir)
	for i, it := range items { // the last ones are not known
		if i < 2000 {
			e.files[it.Path] = syncthing.FileInfo{Deleted: true, Version: []string{"AAAAAAA:2"}}
		}
	}
	e.later()
	e.browse(t, model.BrowseRequest{})
	e.asked = nil
	e.bringBack(t, version, ".")
	if n := len(e.asked); n > 1000 {
		t.Errorf("%d questions", n)
	}
	if n := len(e.waits()); n == 0 || n > maxCopied {
		t.Errorf("%d are remembered", n)
	}
	v := e.browse(t, model.BrowseRequest{Dir: "d"})
	if v.Total != 2500 || v.Files != 2500 {
		t.Errorf("%d rows, %d files", v.Total, v.Files)
	}
	if v := e.browse(t, model.BrowseRequest{Dir: "d", Offset: 2000}); len(v.Entries) != 500 || v.Entries[499].Path != "d/f2499" || v.Entries[499].Status != model.StatusHere {
		t.Errorf("%d rows", len(v.Entries))
	}
}
