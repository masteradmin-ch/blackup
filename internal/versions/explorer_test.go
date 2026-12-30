package versions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// exEnv is a device with a pool folder, a Syncthing and what its hub said.
type exEnv struct {
	dir      string
	s        *Service
	now      time.Time
	complete bool // the pool is in sync
	keep     int  // KeepVersionsS of the pool
	treeOf   []borg.Item
	ignored  bool     // Tree.MayHaveIgnored
	ignores  []string // Tree.Ignores
	scanning bool     // not Tree.Idle
	treeErr  error
	fileErr  error // of every question about a single file
	loads    int   // of the tree
	mu       sync.Mutex
	files    map[string]syncthing.FileInfo // what Syncthing knows of a path
	asked    []string
}

func (e *exEnv) BackupPools(context.Context) ([]model.BackupPool, error) {
	return []model.BackupPool{{ID: pid, Name: "projects", Path: e.dir, Member: true, Complete: e.complete, KeepVersionsS: e.keep}}, nil
}

func newExEnv(t testing.TB) *exEnv {
	t.Helper()
	e := &exEnv{dir: newPool(t), now: ct.T0.Add(1000 * time.Hour), complete: true, files: map[string]syncthing.FileInfo{}}
	remote := t.TempDir()
	if err := os.WriteFile(filepath.Join(remote, "remote.json"), []byte(`{"target":"hub"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	e.s = NewService(Deps{Pools: e, RemoteDir: remote, Now: func() time.Time { return e.now },
		Tree: func(context.Context, string) (Tree, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.loads++
			return Tree{Entries: treeEntries(e.treeOf), MayHaveIgnored: e.ignored, Ignores: e.ignores, Idle: !e.scanning}, e.treeErr
		},
		File: func(_ context.Context, _, p string) (syncthing.FileInfo, bool, error) {
			e.mu.Lock()
			defer e.mu.Unlock()
			e.asked = append(e.asked, p)
			if e.fileErr != nil {
				return syncthing.FileInfo{}, false, e.fileErr
			}
			fi, ok := e.files[p]
			return fi, ok, nil
		}})
	t.Cleanup(e.s.Close)
	return e
}

// treeEntries is what Syncthing makes of items, which name every folder.
func treeEntries(items []borg.Item) []syncthing.TreeEntry {
	below := map[string][]borg.Item{}
	for _, it := range items {
		d := path.Dir(it.Path)
		below[d] = append(below[d], it)
	}
	var in func(dir string) []syncthing.TreeEntry
	in = func(dir string) []syncthing.TreeEntry {
		var out []syncthing.TreeEntry
		for _, it := range below[dir] {
			te := syncthing.TreeEntry{Name: path.Base(it.Path), Modified: it.Mtime, Size: it.Size, Type: "file"}
			switch it.Type {
			case "d":
				te.Type, te.Children = "dir", in(it.Path)
			case "l":
				te.Type, te.Modified, te.Size = "symlink", time.Unix(0, 0), 0
			}
			out = append(out, te)
		}
		return out
	}
	return in(".")
}

// put writes items into the pool folder.
func (e *exEnv) put(t testing.TB, items ...borg.Item) {
	t.Helper()
	for _, it := range items {
		p := filepath.Join(e.dir, it.Path)
		var err error
		switch it.Type {
		case "d":
			err = os.MkdirAll(p, 0o755)
		case "l":
			err = os.Symlink(it.Target, p)
		default:
			if err = os.MkdirAll(filepath.Dir(p), 0o755); err == nil {
				err = os.WriteFile(p, make([]byte, it.Size), 0o644)
			}
			if err == nil {
				err = os.Chtimes(p, it.Mtime, it.Mtime)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// synced puts items on the disk and into Syncthing's tree.
func (e *exEnv) synced(t testing.TB, items ...borg.Item) {
	t.Helper()
	e.put(t, items...)
	e.treeOf = append(e.treeOf, items...)
}

// hubSays sets the copy of the hub's list; l nil: the hub has no backup.
func (e *exEnv) hubSays(l *ct.Lists, kept ...model.KeptVersion) *hubCopy {
	list := hubList{kept: kept}
	if l != nil {
		list.cat = catalogue.Build(l.Archives, l.Read)
	}
	sortKept(list.kept)
	c := &hubCopy{target: "hub", list: list, reachable: true, asked: e.now}
	e.s.copies.pools[pid] = c
	return c
}

// later lets the cached tree expire.
func (e *exEnv) later() { e.now = e.now.Add(time.Minute) }

// keptOn is a version kept on the hub, stored so many minutes after T0.
func keptOn(p string, size int64, changed, stored int, exists bool) model.KeptVersion {
	at := ct.T0.Add(time.Duration(stored) * time.Minute)
	return model.KeptVersion{ID: "hub:" + VersionName(p, at), Path: p, Stored: at, Mtime: ct.File(p, size, changed).Mtime, Size: size, Exists: exists}
}

func (e *exEnv) browse(t testing.TB, req model.BrowseRequest) model.BrowseView {
	t.Helper()
	req.Pool = "projects"
	v, err := e.s.Browse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if v.Entries == nil || v.Dir != req.Dir || v.At != req.At {
		t.Fatalf("%+v", v)
	}
	return v
}

// rows writes each row in a line: kind, path, status, size or files, and when
// it was deleted, in minutes after T0.
func rows(v model.BrowseView) []string {
	out := []string{}
	for _, x := range v.Entries {
		n := x.Size
		if x.Kind == model.KindDir {
			n = int64(x.Files)
		}
		s := fmt.Sprintf("%s %s %s %d", x.Kind, x.Path, x.Status, n)
		if x.DeletedAt != nil {
			s += fmt.Sprintf(" at %.0f", x.DeletedAt.Sub(ct.T0).Minutes())
		}
		if x.DeletedBefore != nil {
			s += fmt.Sprintf(" before %.0f", x.DeletedBefore.Sub(ct.T0).Minutes())
		}
		out = append(out, s)
	}
	return out
}

func wantRows(t *testing.T, v model.BrowseView, want ...string) {
	t.Helper()
	if got := rows(v); !slices.Equal(got, want) || !v.More && v.Total != len(want) {
		t.Fatalf("total %d\n%s\nwant\n%s", v.Total, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestStates(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("a", 1, 0))
	delete(l.Items, l.Add().Name) // its list cannot be read
	l.Add(ct.File("a", 2, 0))
	e.hubSays(l)
	v, err := e.s.States(context.Background(), model.StatesRequest{Pool: "projects"})
	want := []model.PoolState{{ID: "backup:docs-003", Time: ct.Archive(3).Time}, {ID: "backup:docs-001", Time: ct.Archive(1).Time}}
	if err != nil || v.Pool != "projects" || v.PoolID != pid || !slices.Equal(v.States, want) {
		t.Fatalf("%+v %v", v, err)
	}
	list := fromHub(ct.Archive(3).Time, "")
	list.Incomplete = true // a state is missing
	if v.List != list {
		t.Fatalf("%+v", v.List)
	}
	e.hubSays(nil)
	if v, err = e.s.States(context.Background(), model.StatesRequest{Pool: "projects"}); err != nil || v.States == nil || len(v.States) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestStatesRefresh(t *testing.T) {
	e := newCopyEnv(t)
	for _, refresh := range []bool{false, true} {
		v, err := e.s.States(context.Background(), model.StatesRequest{Pool: "projects", Refresh: refresh})
		if want := map[bool]int{true: 2}[refresh]; err != nil || len(v.States) != want || v.List.Reachable != refresh || e.count() != want/2 {
			t.Fatalf("refresh %v: %+v, asked %d, %v", refresh, v, e.count(), err)
		}
	}
}

func TestBrowseNow(t *testing.T) {
	e := newExEnv(t)
	docs, a, sub, b := ct.Folder("docs", 0), ct.File("docs/a.txt", 10, 1), ct.Folder("docs/sub", 0), ct.File("docs/sub/b.txt", 20, 2)
	link := ct.Link("Link", "docs")
	zeta, alpha := ct.File("Zeta.txt", 3, 3), ct.File("alpha.txt", 4, 4)
	e.synced(t, docs, a, sub, b, zeta, link, alpha)
	e.treeOf = append(e.treeOf, ct.File("late.txt", 5, 5)) // this device has not received it
	os.Chtimes(filepath.Join(e.dir, "alpha.txt"), ct.T0, ct.T0)
	os.WriteFile(filepath.Join(e.dir, "Zeta.txt"), make([]byte, 33), 0o644) // changed since Syncthing looked

	gone, old, over, plain, olddir, inOld := ct.File("gone.txt", 6, 6), ct.File("old.txt", 7, 7), ct.File("over.txt", 8, 8), ct.File("plain.txt", 9, 9), ct.Folder("Olddir", 0), ct.File("Olddir/x", 1, 0)
	l := &ct.Lists{}
	l.Add(docs, a, sub, b, zeta, alpha, link, gone, old, over, plain, olddir, inOld)
	l.Add(docs, a, sub, b, zeta, alpha, link, gone, old, over, plain)
	delete(l.Items, l.Add().Name)                                                        // says nothing about old.txt
	l.Add(docs, a, sub, b, zeta, alpha, link, gone, plain, ct.File("over.txt", 88, 100)) // minute 240
	l.Add(docs, a, sub, b, zeta, alpha, link, gone, plain)                               // minute 300
	copied := keptOn("plain.txt", 99, 9, 310, false)
	copied.Name = "plain.sync-conflict-20261201-100000-AAAAAAA.txt"
	e.hubSays(l,
		keptOn("gone.txt", 66, 6, 305, false), keptOn("gone.txt", 6, 6, 200, false),
		keptOn("over.txt", 8, 8, 110, false), // overwritten, not deleted then
		copied,                               // says nothing about when plain.txt was deleted
	)
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	wantRows(t, v,
		"dir docs here 2",
		"dir Olddir deleted 1 before 120",
		"file alpha.txt here 4",
		"file gone.txt deleted 66 at 305",
		"file late.txt missing 5",
		"link Link here 4",
		"file old.txt deleted 7 before 240",
		"file over.txt deleted 88 before 300",
		"file plain.txt deleted 9",
		"file Zeta.txt here 33",
	)
	if v.Files != 5 || v.Bytes != 10+20+3+4+5 {
		t.Fatalf("%d files, %d bytes", v.Files, v.Bytes)
	}
	if !v.Entries[2].Mtime.Equal(ct.T0) || !v.Entries[4].Mtime.Equal(ct.File("", 0, 5).Mtime) || v.Entries[0].Name != "docs" {
		t.Fatalf("%+v", v.Entries)
	}
	if v := e.browse(t, model.BrowseRequest{}); len(v.Entries) != 5 || v.Total != 5 {
		t.Fatalf("without deleted: %q", rows(v))
	}
	v = e.browse(t, model.BrowseRequest{Dir: "docs"})
	wantRows(t, v, "dir docs/sub here 1", "file docs/a.txt here 10")
	if v.Files != 2 || v.Bytes != 30 {
		t.Fatalf("%+v", v)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "Olddir", Deleted: true}), "file Olddir/x deleted 1 before 120")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "never", Deleted: true}))
	// The link is not followed, whatever the tree says of what is behind it.
	e.treeOf = append(e.treeOf, ct.File("Link/a.txt", 1, 0))
	e.treeOf[slices.IndexFunc(e.treeOf, func(it borg.Item) bool { return it.Path == "Link" })].Type = "d"
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "Link"}), "file Link/a.txt missing 1")
	// Syncthing says 1970 for every link; that is not when it was changed.
	e.treeOf = []borg.Item{ct.Link("far", "x")}
	e.later()
	if v := e.browse(t, model.BrowseRequest{}); len(v.Entries) != 1 || v.Entries[0].Status != model.StatusMissing || !v.Entries[0].Mtime.IsZero() {
		t.Fatalf("%+v", v)
	}
}

// The device that keeps the backup is itself what the hub is for others.
func TestBrowseNowOwnBackup(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("gone.txt", 6, 6))
	e.s.d.Backup = ownBackup{l: l}
	e.put(t, borg.Item{Path: ".stversions/" + VersionName("gone.txt", ct.T0.Add(90*time.Minute)), Type: "-", Size: 6, Mtime: ct.T0})
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "file gone.txt deleted 6 at 90")
}

// ownBackup is this device's backup with the lists l.
type ownBackup struct {
	Archives
	l *ct.Lists
}

func (o ownBackup) HasBackup(string) bool { return true }
func (o ownBackup) Catalogue(string) (*catalogue.Catalogue, error) {
	return catalogue.Build(o.l.Archives, o.l.Read), nil
}

// What the newest backup has and neither the disk nor Syncthing's tree.
func TestBrowseNotReceivedOrDeleted(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("older.txt", 1, 0))
	l.Add(ct.File("known.txt", 1, 0), ct.File("new.txt", 1, 0), ct.File("ignored.txt", 1, 0))
	e.hubSays(l)
	e.files["known.txt"] = syncthing.FileInfo{Deleted: true}
	e.files["ignored.txt"] = syncthing.FileInfo{Ignored: true, Invalid: true}
	e.complete = false
	want := []string{"file known.txt deleted 1", "file new.txt missing 1", "file older.txt deleted 1 before 120"}
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), want...)
	wantRows(t, e.browse(t, model.BrowseRequest{}), want[1])
	if slices.Contains(e.asked, "older.txt") {
		t.Fatal("asked though it does not matter")
	}
	e.complete = true
	want[1] = "file new.txt deleted 1"
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), want...)
}

func TestBrowseState(t *testing.T) {
	e := newExEnv(t)
	docs, a, b, c := ct.Folder("docs", 0), ct.File("docs/a", 10, 1), ct.File("b", 20, 2), ct.File("c", 30, 3)
	l := &ct.Lists{}
	l.Add(docs, a, b, c)                                                             // 60
	l.Add(docs, a, b)                                                                // 120
	l.Add(docs, a, ct.File("docs/z", 5, 5), ct.Link("l", "b"), ct.File("new", 1, 1)) // 180
	l.Add(ct.File("c", 31, 200))                                                     // 240
	e.hubSays(l, keptOn("b", 21, 100, 150, false), keptOn("docs/a", 10, 1, 230, false), keptOn("c", 30, 3, 90, false),
		keptOn("new", 1, 1, 30, true)) // before any state has it
	id := func(n int) string { return "backup:" + ct.Archive(n).Name }

	v := e.browse(t, model.BrowseRequest{At: id(3), Deleted: true})
	wantRows(t, v, "dir docs here 2", "file b deleted 21 at 150", "file c deleted 30 before 120", "link l here 1", "file new here 1")
	if v.Files != 3 || v.Bytes != 16 || !v.Entries[4].Mtime.Equal(ct.File("", 0, 1).Mtime) || !v.Entries[0].Mtime.IsZero() {
		t.Fatalf("%+v", v)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{At: id(3)}), "dir docs here 2", "link l here 1", "file new here 1")
	wantRows(t, e.browse(t, model.BrowseRequest{At: id(1), Deleted: true}), "dir docs here 1", "file b here 20", "file c here 30")
	wantRows(t, e.browse(t, model.BrowseRequest{At: id(1), Dir: "docs"}), "file docs/a here 10")
	wantRows(t, e.browse(t, model.BrowseRequest{At: id(4), Deleted: true}),
		"dir docs deleted 2 before 240", "file b deleted 21 at 150", "file c here 31", "link l deleted 1 before 240", "file new deleted 1 before 240")
	wantRows(t, e.browse(t, model.BrowseRequest{At: id(4), Dir: "docs", Deleted: true}),
		"file docs/a deleted 10 at 230", "file docs/z deleted 5 before 240")
	if e.loads != 0 || len(e.asked) != 0 {
		t.Fatal("asked Syncthing about the past")
	}
}

// Every folder in every state, checked against the lists one by one.
func TestBrowseStateRandom(t *testing.T) {
	for seed := range uint64(10) {
		e := newExEnv(t)
		l := ct.Random(seed, 15)
		e.hubSays(l)
		older := map[string]bool{}
		for _, a := range l.Archives {
			there := map[string]string{}
			for _, it := range l.Items[a.Name] {
				if kind := map[string]string{"-": "file", "d": "dir", "l": "link"}[it.Type]; kind != "" {
					there[it.Path] = kind
				}
			}
			for _, dir := range []string{"", "a", "b", "a/b"} {
				var want []string
				for p, kind := range there {
					if parentOf(p) == dir {
						want = append(want, kind+" "+p+" here")
					}
				}
				for p := range older {
					if parentOf(p) == dir && there[p] == "" {
						want = append(want, p+" deleted")
					}
				}
				var got []string
				for _, x := range e.browse(t, model.BrowseRequest{Dir: dir, At: "backup:" + a.Name, Deleted: true}).Entries {
					if x.Status == model.StatusHere {
						got = append(got, x.Kind+" "+x.Path+" here")
					} else {
						got = append(got, x.Path+" "+x.Status)
						if x.DeletedBefore == nil || x.DeletedBefore.After(a.Time) {
							t.Fatalf("%+v", x)
						}
					}
				}
				slices.Sort(want)
				slices.Sort(got)
				if !slices.Equal(got, want) {
					t.Fatalf("seed %d, %s, %q:\n%q\nwant\n%q", seed, a.Name, dir, got, want)
				}
			}
			for p := range there {
				older[p] = true
			}
		}
	}
}

// A kept version that is newer than the state does not say when something was
// deleted before the state.
func TestBrowseDeletedInState(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("a", 1, 0))
	l.Add()
	e.hubSays(l, keptOn("a", 7, 0, 500, false))
	wantRows(t, e.browse(t, model.BrowseRequest{At: "backup:docs-002", Deleted: true}), "file a deleted 1 before 120")
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "file a deleted 7 at 500")
	e.hubSays(l, keptOn("a", 1, 0, 90, true)) // the hub has it, or could not look
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "file a deleted 1 before 120")
}

func TestBrowseIgnored(t *testing.T) {
	e := newExEnv(t)
	target, o := ct.Folder("target", 0), ct.File("target/o.bin", 1, 0)
	e.synced(t, ct.File("a", 1, 0))
	e.put(t, target, o, ct.File("own.tmp", 1, 0), ct.File("restored", 7, 0), ct.Folder("back", 0), ct.File("back/x", 8, 0), ct.File("back/.syncthing.y.tmp", 8, 0))
	l := &ct.Lists{}
	l.Add(target, ct.File("target/older.bin", 1, 0)) // gone, but in an ignored folder
	l.Add(ct.File("a", 1, 0), target, o, ct.File("own.tmp", 1, 0), ct.File("restored", 7, 0), ct.Folder("back", 0), ct.File("back/x", 8, 0))
	e.hubSays(l)
	// Syncthing has a record of what was in the index before it was ignored,
	// and none of what never was. It has not looked at what was just restored.
	e.files["target"] = syncthing.FileInfo{Ignored: true, Invalid: true}
	e.files["target/o.bin"] = syncthing.FileInfo{Ignored: true, Invalid: true}
	e.files["restored"] = syncthing.FileInfo{Deleted: true}
	e.files["back"] = syncthing.FileInfo{Deleted: true}
	e.files["back/x"] = syncthing.FileInfo{Deleted: true}
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	wantRows(t, v, "dir back here 1", "file a here 1", "file restored here 7")
	if v.Files != 3 || v.Bytes != 16 {
		t.Fatalf("%+v", v)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "back", Deleted: true}), "file back/x here 8")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "target", Deleted: true}))
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "o", Deleted: true}), "file restored here 7")

	// Another member still shares what is ignored here: it is in the tree.
	e.treeOf = append(e.treeOf, target, o, ct.File("far.tmp", 1, 0), ct.File("late", 1, 0))
	e.files["far.tmp"] = syncthing.FileInfo{Ignored: true, Invalid: true}
	e.files["late"] = syncthing.FileInfo{}
	e.ignored = true
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{}), "dir back here 1", "file a here 1", "file late missing 1", "file restored here 7")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "target"}))
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "o.bin"}))
}

// What Syncthing knows of a path that this device has or had, and of one that
// only others have.
var (
	recHad     = syncthing.FileInfo{Version: []string{"AAAAAAA:1"}}
	recDeleted = syncthing.FileInfo{Version: []string{"AAAAAAA:1"}, Deleted: true}
	recOthers  = syncthing.FileInfo{}
)

// Something deleted here is still in Syncthing's tree until it has looked.
func TestBrowseJustDeleted(t *testing.T) {
	for _, complete := range []bool{true, false} {
		e := newExEnv(t)
		e.complete = complete
		a, d, x, y := ct.File("a", 1, 0), ct.Folder("dir", 0), ct.File("dir/x", 2, 0), ct.File("dir/y", 4, 0)
		gone, fresh, again, late, latedir := ct.File("gone", 8, 5), ct.File("fresh", 16, 0), ct.File("again", 32, 0), ct.File("late", 64, 0), ct.Folder("latedir", 0)
		e.synced(t, a)
		e.treeOf = append(e.treeOf, d, x, y, gone, fresh, again, late, latedir, ct.File("latedir/z", 128, 0))
		l := &ct.Lists{}
		l.Add(a, again)
		l.Add(a, d, x, y, gone) // again was deleted before, and made anew since
		e.hubSays(l, keptOn("again", 1, 0, 90, false), keptOn("gone", 8, 5, 130, false))
		for _, p := range []string{"a", "dir", "dir/x", "dir/y", "gone", "fresh", "again"} {
			e.files[p] = recHad
		}
		for _, p := range []string{"late", "latedir", "latedir/z"} {
			e.files[p] = recOthers
		}
		v := e.browse(t, model.BrowseRequest{Deleted: true})
		wantRows(t, v, "dir dir deleted 2", "dir latedir missing 1", "file a here 1", "file again deleted 32", "file fresh deleted 16",
			"file gone deleted 8 at 130", "file late missing 64")
		if v.Files != 3 || v.Bytes != 1+64+128 || !v.Entries[5].Mtime.Equal(ct.File("", 0, 5).Mtime) {
			t.Fatalf("%+v", v)
		}
		wantRows(t, e.browse(t, model.BrowseRequest{}), "dir latedir missing 1", "file a here 1", "file late missing 64")
		if slices.Contains(e.asked, "a") {
			t.Fatal("asked about a file that is here")
		}
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir", Deleted: true}), "file dir/x deleted 2", "file dir/y deleted 4")
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir"}))
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "latedir"}), "file latedir/z missing 128")
		wantRows(t, e.browse(t, model.BrowseRequest{Search: "a", Deleted: true}), "dir latedir missing 1",
			"file a here 1", "file again deleted 32", "file late missing 64", "file latedir/z missing 128")
		wantRows(t, e.browse(t, model.BrowseRequest{Search: "a"}), "dir latedir missing 1", "file a here 1", "file late missing 64", "file latedir/z missing 128")
		wantRows(t, e.browse(t, model.BrowseRequest{Search: "dir/"}), "file latedir/z missing 128")

		// Syncthing has seen that late was deleted here, but the tree still has
		// it: it is old, or another device made the file anew.
		e.files["late"] = recDeleted
		e.later()
		want := map[bool]string{true: "file late deleted 64", false: "file late missing 64"}[complete]
		if got := rows(e.browse(t, model.BrowseRequest{Deleted: true})); !slices.Contains(got, want) {
			t.Fatalf("%q, want %q", got, want)
		}
	}
}

// A copy that was just made beside the original is listed at once, though
// Syncthing has not looked at the folder yet. Anything else that it does not
// know could be ignored and stays out.
func TestBrowseJustCopied(t *testing.T) {
	e := newExEnv(t)
	a, d := ct.File("a", 1, 0), ct.Folder("dir", 0)
	e.synced(t, a, d, ct.File("dir/x", 2, 0))
	e.browse(t, model.BrowseRequest{}) // the tree is cached now
	e.put(t, ct.File("a_1", 4, 0), ct.Folder("dir_1", 0), ct.Folder("dir_1/sub", 0), ct.File("dir_1/sub/x", 8, 0),
		ct.File("other", 16, 0))
	for _, c := range []string{"a_1", "dir_1"} {
		e.s.copied.add(pid, c, e.now)
	}
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	wantRows(t, v, "dir dir here 1", "dir dir_1 here 1", "file a here 1", "file a_1 here 4")
	if v.Files != 4 || v.Bytes != 1+2+4+8 {
		t.Fatalf("%+v", v)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir_1"}), "dir dir_1/sub here 1")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir_1/sub"}), "file dir_1/sub/x here 8")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "_1"}), "dir dir_1 here 1", "dir dir_1/sub here 1", "file a_1 here 4", "file dir_1/sub/x here 8")

	e.files["a_1"] = syncthing.FileInfo{Ignored: true} // the ignore list has such names
	if err := os.RemoveAll(filepath.Join(e.dir, "dir_1")); err != nil {
		t.Fatal(err)
	}
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "dir dir here 1", "file a here 1")
}

// Deleted rows are left out before the pages are cut.
func TestBrowseJustDeletedPages(t *testing.T) {
	e := newExEnv(t)
	for i := range 1100 {
		it := ct.File(fmt.Sprintf("f%04d", i), 1, 0)
		if i%2 == 0 {
			e.synced(t, it)
		} else {
			e.treeOf = append(e.treeOf, it)
			e.files[it.Path] = recHad
		}
	}
	v := e.browse(t, model.BrowseRequest{})
	w := e.browse(t, model.BrowseRequest{Offset: 500})
	if len(v.Entries) != 500 || v.Total != 550 || !v.More || len(w.Entries) != 50 || w.More || w.Entries[0].Path != "f1000" {
		t.Fatalf("%d of %d, then %d", len(v.Entries), v.Total, len(w.Entries))
	}
}

// Syncthing gets a bounded number of questions about what is gone.
func TestBrowseManyGone(t *testing.T) {
	e := newExEnv(t)
	top := ct.Folder("big", 0)
	e.synced(t, top)
	n := maxGone + 1
	for i := range n {
		it := ct.File(fmt.Sprintf("big/f%04d", i), 1, 0)
		e.treeOf = append(e.treeOf, it)
		e.files[it.Path] = recOthers
	}
	e.files["big"] = recHad
	count := func(req model.BrowseRequest, status string, total int) {
		t.Helper()
		e.later()
		e.asked = nil
		req.Dir = "big"
		v := e.browse(t, req)
		if v.Total != total || total > 0 && v.Entries[0].Status != status || len(e.asked) > maxGone+1 { // and the folder itself
			t.Fatalf("%d rows (want %d %s), asked %d", v.Total, total, status, len(e.asked))
		}
	}
	count(model.BrowseRequest{Deleted: true}, model.StatusDeleted, n) // in sync: it cannot be waiting for them
	count(model.BrowseRequest{}, "", 0)
	e.complete = false
	count(model.BrowseRequest{}, model.StatusMissing, n)
	if len(e.asked) != 0 {
		t.Fatalf("asked %d", len(e.asked))
	}
	e.treeOf = e.treeOf[:n] // one row less: each is asked about
	e.complete = true
	count(model.BrowseRequest{Deleted: true}, model.StatusMissing, n-1)
	// With the folder gone, its record decides for all below.
	os.Remove(filepath.Join(e.dir, "big"))
	e.ignored = false
	count(model.BrowseRequest{Deleted: true}, model.StatusDeleted, n-1)
	if len(e.asked) != 1 {
		t.Fatalf("asked %q", e.asked)
	}
	// A search has the same limit for all its hits.
	e.put(t, top)
	e.ignored, e.complete = false, true
	for i := range 2 * n {
		e.treeOf = append(e.treeOf, ct.File(fmt.Sprintf("big/g%04d", i), 1, 0))
		e.files[fmt.Sprintf("big/g%04d", i)] = recHad
	}
	count(model.BrowseRequest{Search: "g"}, "", 0)
	// Ignored files that another member still shares never show, however many.
	e.treeOf, e.ignored = []borg.Item{top}, true
	for i := range n {
		it := ct.File(fmt.Sprintf("big/i%04d", i), 1, 0)
		e.treeOf = append(e.treeOf, it)
		e.files[it.Path] = syncthing.FileInfo{Ignored: true}
	}
	for _, e.complete = range []bool{true, false} {
		e.later()
		wantRows(t, e.browse(t, model.BrowseRequest{Dir: "big", Deleted: true}))
	}
}

// The disk decides what something is, also for the order of the rows.
func TestBrowseKindChanged(t *testing.T) {
	e := newExEnv(t)
	e.put(t, ct.Folder("z", 0), ct.File("z/in", 5, 0), ct.File("a", 3, 0), ct.File("m", 1, 0))
	e.treeOf = []borg.Item{ct.Folder("a", 0), ct.File("a/old", 1, 0), ct.File("m", 1, 0), ct.File("z", 1, 0)}
	want := []string{"dir z here 1", "file a here 3", "file m here 1"}
	wantRows(t, e.browse(t, model.BrowseRequest{}), want...)
	e.treeOf = []borg.Item{ct.Folder("ha", 0), ct.File("hm", 1, 0), ct.File("hz", 1, 0)}
	e.put(t, ct.Folder("hz", 0), ct.File("ha", 3, 0), ct.File("hm", 1, 0))
	e.later()
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "h"}), "dir hz here 0", "file ha here 3", "file hm here 1")
}

// One question that fails does not hide the answers to the others.
func TestAskGoesOn(t *testing.T) {
	e := newExEnv(t)
	real := e.s.d.File
	e.s.d.File = func(ctx context.Context, id, p string) (syncthing.FileInfo, bool, error) {
		if p == "f00" {
			return syncthing.FileInfo{}, false, errors.New("x")
		}
		return real(ctx, id, p)
	}
	var logs bytes.Buffer
	e.s.d.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for i := range 50 {
		it := ct.File(fmt.Sprintf("f%02d", i), 1, 0)
		e.treeOf = append(e.treeOf, it)
		e.files[it.Path] = recOthers
	}
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	if v.Entries[0].Status != model.StatusDeleted || slices.ContainsFunc(v.Entries[1:], func(x model.BrowseEntry) bool { return x.Status != model.StatusMissing }) {
		t.Fatalf("%q", rows(v))
	}
	if strings.Count(logs.String(), "level=DEBUG") != 1 || !strings.Contains(logs.String(), "err=x") {
		t.Fatal(logs.String())
	}
}

// Syncthing gives no tree while syncing is paused: the disk decides.
func TestBrowsePaused(t *testing.T) {
	e := newExEnv(t)
	e.treeErr, e.fileErr, e.complete = model.ErrPaused, model.ErrPaused, false
	e.put(t, ct.Folder("docs", 0), ct.File("docs/a", 5, 0), ct.File("b", 1, 0), ct.Link("l", "docs"),
		ct.File(".stfolder/x", 1, 0), ct.File(".stignore", 1, 0), ct.File("docs/.syncthing.a.tmp", 1, 0))
	l := &ct.Lists{}
	l.Add(ct.File("old", 1, 0))
	l.Add(ct.Folder("docs", 0), ct.File("docs/a", 5, 0), ct.File("absent", 3, 0))
	e.hubSays(l)
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	wantRows(t, v, "dir docs here 1", "file absent missing 3", "file b here 1", "link l here 4", "file old deleted 1 before 120")
	if v.Files != 2 || v.Bytes != 6 {
		t.Fatalf("%+v", v)
	}
	// restored a moment later, while the walk of the disk is still cached
	e.put(t, ct.File("absent", 3, 0))
	if got := rows(e.browse(t, model.BrowseRequest{})); !slices.Contains(got, "file absent here 3") {
		t.Fatalf("%q", got)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "a"}), "file docs/a here 5", "file absent here 3")
}

// Syncthing never has a tree if a file is shared below an ignored folder, but
// still answers about single files.
func TestBrowseNoTree(t *testing.T) {
	e := newExEnv(t)
	e.treeErr = errors.New("could not find child")
	a, late, gone, ignored := ct.File("a", 1, 0), ct.File("late", 2, 0), ct.File("gone", 3, 0), ct.File("ignored", 4, 0)
	e.put(t, a, ignored)
	l := &ct.Lists{}
	l.Add(a, late, gone, ignored)
	e.hubSays(l)
	e.files["a"], e.files["late"], e.files["gone"] = recHad, recOthers, recDeleted
	e.files["ignored"] = syncthing.FileInfo{Ignored: true}
	for complete, status := range map[bool]string{false: "missing", true: "deleted"} { // in sync, others have deleted it
		e.complete = complete
		want := []string{"file a here 1", "file gone deleted 3", "file late " + status + " 2"}
		wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), want...)
		wantRows(t, e.browse(t, model.BrowseRequest{Search: "a", Deleted: true}), want[0], want[2])
	}
}

// Another device made a folder anew that was deleted here once.
func TestBrowseNoTreeFolderMadeAnew(t *testing.T) {
	e := newExEnv(t)
	e.treeErr, e.complete = errors.New("could not find child"), false
	l := &ct.Lists{}
	l.Add(ct.Folder("d", 0), ct.File("d/late", 2, 0))
	e.hubSays(l)
	e.files["d"], e.files["d/late"] = recDeleted, recOthers
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d"}), "file d/late missing 2")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "late"}), "file d/late missing 2")
}

// What is known of a folder in the tree says nothing about a file that is not.
func TestBrowseGoneFolderInTree(t *testing.T) {
	for complete, status := range map[bool]string{false: "missing", true: "deleted"} {
		for _, folder := range []syncthing.FileInfo{recHad, recOthers} {
			e := newExEnv(t)
			e.complete = complete
			e.treeOf = []borg.Item{ct.Folder("d", 0)}
			l := &ct.Lists{}
			l.Add(ct.Folder("d", 0), ct.File("d/x", 2, 0))
			e.hubSays(l)
			e.files["d"] = folder
			real := e.s.d.File
			e.s.d.File = func(ctx context.Context, id, p string) (syncthing.FileInfo, bool, error) {
				if p == "d/x" {
					return syncthing.FileInfo{}, false, errors.New("x")
				}
				return real(ctx, id, p)
			}
			wantRows(t, e.browse(t, model.BrowseRequest{Dir: "d", Deleted: true}), "file d/x "+status+" 2")
		}
	}
}

// All there is to decide about something that is not on the disk. Ignored
// things are left out before.
func TestGoneStatus(t *testing.T) {
	const del, mis = model.StatusDeleted, model.StatusMissing
	records := []record{hasHere, deletedHere, onlyOthers, neverHeard, noAnswer}
	type want struct{ inSync, not string }
	all := func(w want) [5]want { return [5]want{w, w, w, w, w} }
	table := map[place]map[record][5]want{ // by the record of the folder, in the order of records
		inTree: { // it exists somewhere
			hasHere:     all(want{del, del}), // deleted here, not scanned yet
			deletedHere: all(want{del, mis}), // the tree is old, or it was made anew elsewhere
			onlyOthers:  all(want{mis, mis}), // not received
			neverHeard:  all(want{mis, mis}), // heard of since the question
			noAnswer:    {{del, del}, {del, mis}, {mis, mis}, {mis, mis}, {del, mis}},
		},
		notInTree: { // it exists nowhere that Syncthing knows of, but the newest backup has it
			hasHere:     all(want{del, del}),
			deletedHere: all(want{del, del}),
			onlyOthers:  all(want{del, del}), // the others have deleted it
			neverHeard:  all(want{del, mis}), // the backup may know more than this device
			noAnswer:    all(want{del, mis}), // the folder may have been made anew, elsewhere
		},
		noTree: { // the newest backup has it
			hasHere:     all(want{del, del}),
			deletedHere: all(want{del, del}), // or made anew: that does not show here
			onlyOthers:  all(want{del, mis}), // deleted by others, or not received
			neverHeard:  all(want{del, mis}),
			noAnswer:    all(want{del, mis}), // the folder may have been made anew
		},
	}
	for at, owns := range table {
		for _, own := range records {
			for i, folder := range records {
				w := owns[own][i]
				if got := goneStatus(at, own, folder, true); got != w.inSync {
					t.Errorf("place %d, own %d, folder %d, in sync: %s, want %s", at, own, folder, got, w.inSync)
				}
				if got := goneStatus(at, own, folder, false); got != w.not {
					t.Errorf("place %d, own %d, folder %d, not in sync: %s, want %s", at, own, folder, got, w.not)
				}
			}
		}
	}
}

func TestBrowseNoCatalogue(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.File("a", 1, 0))
	e.hubSays(nil, keptOn("dir/sub/x", 4, 1, 50, false), keptOn("dir/sub/x", 5, 2, 60, false), keptOn("dir/y", 6, 0, 70, false))
	local := func(p string) borg.Item {
		return borg.Item{Path: ".stversions/" + VersionName(p, ct.T0.Add(time.Hour)), Type: "-", Size: 9, Mtime: ct.T0}
	}
	e.put(t, local("own"), local("dir/sub/x"), local("a"))
	wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), "dir dir deleted 2", "file a here 1", "file own deleted 9")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir", Deleted: true}), "dir dir/sub deleted 1", "file dir/y deleted 6")
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "dir/sub", Deleted: true}), "file dir/sub/x deleted 9")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "SUB", Deleted: true}), "dir dir/sub deleted 1", "file dir/sub/x deleted 9")
}

func TestBrowsePages(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	var items []borg.Item
	for i := range 1200 {
		items = append(items, ct.File(fmt.Sprintf("f%04d", i), 1, 0))
	}
	l.Add(items...)
	e.hubSays(l)
	e.synced(t, items[:700]...)
	for _, at := range []string{"", "backup:docs-001"} {
		var got []string
		for i, n := range []int{500, 500, 200} {
			v := e.browse(t, model.BrowseRequest{At: at, Deleted: true, Offset: i * 500})
			if len(v.Entries) != n || v.Total != 1200 || v.More != (i < 2) {
				t.Fatalf("%q page %d: %d of %d, more %v", at, i, len(v.Entries), v.Total, v.More)
			}
			for _, x := range v.Entries {
				got = append(got, x.Path)
			}
		}
		if !slices.IsSorted(got) || len(slices.Compact(got)) != 1200 {
			t.Fatal("pages overlap")
		}
		if v := e.browse(t, model.BrowseRequest{At: at, Offset: 5000}); len(v.Entries) != 0 || v.More {
			t.Fatalf("%+v", v)
		}
	}
	if _, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects", Offset: -1}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

func TestSearch(t *testing.T) {
	e := newExEnv(t)
	nfd := "Mu\u0308ller"
	docs, muller, other := ct.Folder("Docs", 0), ct.File("Docs/Müller.txt", 1, 0), ct.File("Docs/"+nfd+".txt", 2, 0)
	budget := ct.File("Docs/BUDGET 2026.ods", 3, 0)
	e.synced(t, docs, muller, other, budget)
	l := &ct.Lists{}
	l.Add(docs, muller, ct.File("Docs/budget-old.ods", 4, 0))
	l.Add(docs, muller)
	e.hubSays(l)
	for _, q := range []string{"müller", "MÜLLER", "mu\u0308LLER"} {
		wantRows(t, e.browse(t, model.BrowseRequest{Search: q}), "file Docs/"+nfd+".txt here 2", "file Docs/Müller.txt here 1")
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "budget"}), "file Docs/BUDGET 2026.ods here 3")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "budget", Deleted: true}), "file Docs/BUDGET 2026.ods here 3", "file Docs/budget-old.ods deleted 4 before 120")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "ocs/bud"}), "file Docs/BUDGET 2026.ods here 3")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "docs", Dir: "Docs"})) // below the folder only
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "nothing", Deleted: true}))
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "BUD", At: "backup:docs-001"}), "file Docs/budget-old.ods here 4")
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "BUD", At: "backup:docs-002"}))
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "BUD", At: "backup:docs-002", Deleted: true}), "file Docs/budget-old.ods deleted 4 before 120")
}

func TestSearchLimit(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	var items []borg.Item
	for i := range 450 {
		items = append(items, ct.File(fmt.Sprintf("hit%03d", i), 1, 0))
	}
	l.Add(items[:201]...)
	l.Add(items[:200]...)
	l.Add(items...)
	e.hubSays(l)
	for n, more := range map[int]bool{1: true, 2: false, 3: true} {
		v := e.browse(t, model.BrowseRequest{Search: "HIT", At: fmt.Sprintf("backup:docs-%03d", n)})
		if len(v.Entries) != 200 || v.More != more {
			t.Fatalf("state %d: %d hits, more %v", n, len(v.Entries), v.More)
		}
	}
	// Now some are ignored here, which only shows when asking: first one, then
	// more than are asked about at a time.
	e.synced(t, items...)
	e.ignored = true
	e.files["hit000"] = syncthing.FileInfo{Ignored: true}
	if v := e.browse(t, model.BrowseRequest{Search: "hit"}); len(v.Entries) != 200 || !v.More || v.Entries[199].Path != "hit200" {
		t.Fatalf("%d hits, more %v", len(v.Entries), v.More)
	}
	e.later()
	for _, it := range items[:250] {
		e.files[it.Path] = syncthing.FileInfo{Ignored: true}
	}
	v := e.browse(t, model.BrowseRequest{Search: "hit"})
	if len(v.Entries) != 200 || v.More || v.Total != 200 || v.Entries[0].Path != "hit250" {
		t.Fatalf("%d hits, more %v, first %s", len(v.Entries), v.More, v.Entries[0].Path)
	}
}

func (e *exEnv) history(t testing.TB, p string, offset int) model.PathHistoryView {
	t.Helper()
	v, err := e.s.PathHistory(context.Background(), model.PathHistoryRequest{Pool: "projects", Path: p, Offset: offset})
	if err != nil || v.Path != p || v.Entries == nil {
		t.Fatalf("%+v %v", v, err)
	}
	return v
}

// lines writes each entry in a line: ID, minute, size or files.
func lines(v model.PathHistoryView) []string {
	out := []string{v.Kind}
	for _, x := range v.Entries {
		s := fmt.Sprintf("%s %.0f %d/%d", x.ID, x.Time.Sub(ct.T0).Minutes(), x.Size, x.Files)
		if x.Current {
			s += " current"
		}
		if x.Name != "" {
			s += " of " + x.Name
		}
		if !x.Reachable {
			s += " unreachable"
		}
		out = append(out, s)
	}
	return out
}

func wantLines(t *testing.T, v model.PathHistoryView, want ...string) {
	t.Helper()
	if got := lines(v); !slices.Equal(got, want) {
		t.Fatalf("\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestHistoryOfAFile(t *testing.T) {
	e := newExEnv(t)
	at := func(p string, size int64, m int) borg.Item { return ct.File(p, size, m) }
	l := &ct.Lists{}
	l.Add(at("a.txt", 1, 10), at("b", 1, 0))
	l.Add(at("a.txt", 2, 70))
	l.Add(at("a.txt", 1, 10)) // the old content again: still one version
	l.Add(at("a.txt", 4, 200))
	hubVersion := keptOn("a.txt", 2, 70, 170, true)
	hubVersion.Mtime = hubVersion.Mtime.Add(789)                                       // the disk has nanoseconds
	copied := keptOn("a.sync-conflict-20261201-100000-AAAAAAA.txt", 3, 120, 210, true) // the content of a version of a.txt
	copied.Name, copied.Path = copied.Path, "a.txt"
	c := e.hubSays(l, hubVersion, keptOn("a.txt", 3, 120, 190, true), copied)
	cur := at("a.txt", 4, 200)
	cur.Mtime = cur.Mtime.Truncate(time.Second) // restored with whole seconds
	own := at(".stversions/"+VersionName("a.txt", ct.T0.Add(195*time.Minute)), 3, 120)
	e.put(t, cur, own)
	want := []string{"file",
		"current 200 4/0 current",
		"local:" + strings.TrimPrefix(own.Path, ".stversions/") + " 120 3/0",
		copied.ID + " 120 3/0 of a.sync-conflict-20261201-100000-AAAAAAA.txt",
		hubVersion.ID + " 70 2/0",
		"backup:docs-003 10 1/0",
	}
	wantLines(t, e.history(t, "a.txt", 0), want...)
	wantLines(t, e.history(t, "a.sync-conflict-20261201-100000-AAAAAAA.txt", 0), "file", copied.ID+" 120 3/0")
	wantLines(t, e.history(t, "never", 0), "missing")
	if v := e.history(t, "a.txt", 3); v.More {
		t.Fatalf("%+v", v)
	} else {
		wantLines(t, v, append([]string{"file"}, want[4:]...)...)
	}
	c.reachable = false
	for _, i := range []int{3, 4, 5} {
		want[i] += " unreachable"
	}
	wantLines(t, e.history(t, "a.txt", 0), want...)
	os.Remove(filepath.Join(e.dir, "a.txt"))
	want[1] = "backup:docs-004 200 4/0 unreachable"
	wantLines(t, e.history(t, "a.txt", 0), want...)
}

// The history of a file comes in pages like that of a folder. What says that
// there is a file now can be on a later page, so it is told beside the entries.
func TestHistoryPages(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	for i := range 45 {
		l.Add(ct.File("a", int64(i), 100+i))
	}
	e.hubSays(l)
	e.put(t, ct.File("a", 1000, 0)) // older than all versions
	var ids []string
	for _, p := range []struct {
		offset, n int
		more      bool
	}{{0, 20, true}, {20, 20, true}, {40, 6, false}, {46, 0, false}} {
		v := e.history(t, "a", p.offset)
		if len(v.Entries) != p.n || v.More != p.more || !v.There {
			t.Fatalf("from %d: %d, more %v, there %v", p.offset, len(v.Entries), v.More, v.There)
		}
		for _, x := range v.Entries {
			ids = append(ids, x.ID)
		}
	}
	if slices.Sort(ids); len(slices.Compact(ids)) != 46 || e.history(t, "a", 45).Entries[0].ID != "current" {
		t.Fatal(ids)
	}
	os.Remove(filepath.Join(e.dir, "a"))
	if v := e.history(t, "a", 0); v.There || len(v.Entries) != 20 {
		t.Fatalf("%+v", v)
	}
	for path, there := range map[string]bool{"": true, "never": false} {
		if v := e.history(t, path, 0); v.There != there {
			t.Errorf("%q: %v", path, v.There)
		}
	}
}

func TestHistoryOfALink(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	x, y := ct.Link("l", "a"), ct.Link("l", "b")
	x.Mtime = x.Mtime.Add(time.Hour)
	l.Add(ct.Link("l", "a"))
	l.Add(x) // links are the same if their targets are
	l.Add(y)
	e.hubSays(l)
	wantLines(t, e.history(t, "l", 0), "link", "backup:docs-002 60 1/0", "backup:docs-003 0 1/0")
	e.put(t, ct.Link("l", "b"))
	v := e.history(t, "l", 0)
	if v.Kind != model.KindLink || len(v.Entries) != 2 || v.Entries[0].ID != "current" {
		t.Fatalf("%q", lines(v))
	}
}

// Each version says what it was, whatever is at the path now.
func TestHistoryKinds(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("p", 1, 10), ct.Folder("d", 0))
	l.Add(ct.Link("p", "a"), ct.Folder("d", 0))
	e.hubSays(l)
	kinds := func(path string) string {
		v := e.history(t, path, 0)
		got := v.Kind + ":"
		for _, h := range v.Entries {
			got += " " + h.ID + " " + h.Kind
		}
		return got
	}
	for path, want := range map[string]string{"p": "link: backup:docs-001 file backup:docs-002 link", "d": "dir: backup:docs-001 dir"} {
		if got := kinds(path); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	write(t, e.dir, ".stversions/p~20261230-100000", "x", ct.T0.Add(-time.Hour))
	e.put(t, ct.Link("p", "b"))
	if got, want := kinds("p"), "link: current link backup:docs-001 file backup:docs-002 link local:p~20261230-100000 file"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestHistoryFileFolderFile(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("p", 1, 10))
	l.Add(ct.Folder("p", 0), ct.File("p/x", 5, 0))
	l.Add(ct.Folder("p", 0))
	l.Add(ct.File("p", 1, 10))
	l.Add(ct.Folder("p", 0))
	l.Add(ct.File("p", 2, 300))
	e.hubSays(l)
	want := []string{"file", "backup:docs-006 300 2/0", "backup:docs-004 10 1/0"}
	wantLines(t, e.history(t, "p", 0), want...)
	e.put(t, ct.Folder("p", 0))
	wantLines(t, e.history(t, "p", 0), "dir", "backup:docs-005 300 0/0", "backup:docs-003 180 0/0", "backup:docs-002 120 5/1")
}

func TestHistoryOfAFolder(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	d := ct.Folder("d", 0)
	for i := range 25 {
		l.Add(d, ct.File("d/x", int64(i), i), ct.File("d/y", 100, 0))
		l.Add(d, ct.File("d/x", int64(i), i), ct.File("d/y", 100, 0), ct.File("e", int64(i), i)) // nothing changed below d
	}
	delete(l.Items, ct.Archive(47).Name) // unknown: the change shows in the next one
	e.hubSays(l)
	v := e.history(t, "d", 0)
	if got := lines(v); len(v.Entries) != 20 || !v.More || got[0] != "dir" || got[1] != "backup:docs-049 2940 124/2" || got[2] != "backup:docs-048 2880 123/2" || got[3] != "backup:docs-045 2700 122/2" {
		t.Fatalf("more %v\n%s", v.More, strings.Join(got, "\n"))
	}
	v = e.history(t, "d", 20)
	if got := lines(v); len(v.Entries) != 5 || v.More || got[5] != "backup:docs-001 60 100/2" {
		t.Fatalf("more %v\n%s", v.More, strings.Join(got, "\n"))
	}
	if v := e.history(t, "", 0); v.Kind != model.KindDir || len(v.Entries) != 20 || v.Entries[0].ID != "backup:docs-050" {
		t.Fatalf("%q", lines(v))
	}
	e.hubSays(nil)
	wantLines(t, e.history(t, "", 0), "dir")
	l = &ct.Lists{}
	l.Add() // the pool was empty at first
	l.Add()
	l.Add(ct.File("a", 1, 0))
	e.hubSays(l)
	wantLines(t, e.history(t, "", 0), "dir", "backup:docs-003 180 1/1", "backup:docs-001 60 0/0")
}

// The history of a folder, checked against the archives one by one.
func TestHistoryOfFoldersRandom(t *testing.T) {
	for seed := range uint64(20) {
		e := newExEnv(t)
		l := ct.Random(seed, 30)
		e.hubSays(l)
		for _, dir := range []string{"", "a", "b", "a/b"} {
			var want []string
			before := "none"
			for _, a := range l.Archives {
				is, files, bytes := dir == "", 0, int64(0)
				var all []string
				for _, it := range l.Items[a.Name] {
					if it.Path == dir && it.Type == "d" {
						is = true
					}
					if dir != "" && !strings.HasPrefix(it.Path, dir+"/") || !strings.Contains("-dl", it.Type) {
						continue
					}
					if it.Type == "d" {
						it.Mtime = time.Time{}
					}
					if it.Type == "-" {
						files, bytes = files+1, bytes+it.Size
					}
					all = append(all, fmt.Sprint(it))
				}
				if !is {
					before = "none"
					continue
				}
				slices.Sort(all)
				now := strings.Join(all, "\n")
				if now != before {
					want = append(want, fmt.Sprintf("backup:%s %.0f %d/%d", a.Name, a.Time.Sub(ct.T0).Minutes(), bytes, files))
				}
				before = now
			}
			slices.Reverse(want)
			got := []string{}
			for off := 0; ; off += 20 {
				v := e.history(t, dir, off)
				if v.Kind == model.KindDir {
					got = append(got, lines(v)[1:]...)
				} else { // it became a file last, or never was anything
					want = nil
				}
				if !v.More {
					break
				}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("seed %d, %q:\n%s\nwant\n%s", seed, dir, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		}
	}
}

func TestStateGone(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("a", 1, 0))
	delete(l.Items, l.Add().Name)
	for _, list := range []*ct.Lists{l, nil} {
		e.hubSays(list)
		for _, at := range []string{"backup:docs-002", "backup:docs-009", "docs-009", "current"} {
			_, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects", At: at})
			if model.KindOf(err) != model.KindNotFound || model.CodeOf(err) != model.CodeStateGone {
				t.Fatalf("%s: %v", at, err)
			}
		}
	}
}

func TestExplorerRefuses(t *testing.T) {
	e := newExEnv(t)
	ctx := context.Background()
	for _, p := range []string{"../x", "a/../../x", ".stversions/a"} {
		if _, err := e.s.Browse(ctx, model.BrowseRequest{Pool: "projects", Dir: p}); model.KindOf(err) != model.KindUsage {
			t.Fatalf("%s: %v", p, err)
		}
		if _, err := e.s.PathHistory(ctx, model.PathHistoryRequest{Pool: "projects", Path: p}); model.KindOf(err) != model.KindUsage {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := e.s.PathHistory(ctx, model.PathHistoryRequest{Pool: "projects", Offset: -1}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	_, e1 := e.s.States(ctx, model.StatesRequest{Pool: "x"})
	_, e2 := e.s.Browse(ctx, model.BrowseRequest{Pool: "x"})
	_, e3 := e.s.PathHistory(ctx, model.PathHistoryRequest{Pool: "x"})
	for _, err := range []error{e1, e2, e3} {
		if model.KindOf(err) != model.KindNotFound || model.CodeOf(err) != "" {
			t.Fatal(err)
		}
	}
}

// One time outside the years JSON can hold must not cost the whole answer.
func TestExplorerTimeOutOfRange(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.File("a", 1, 0))
	far := time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)
	ts := []syscall.Timespec{{Sec: far.Unix()}, {Sec: far.Unix()}}
	if err := syscall.UtimesNano(filepath.Join(e.dir, "a"), ts); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(e.dir, "a")); err != nil || !fi.ModTime().Equal(far) {
		t.Skip("this file system does not store such times")
	}
	for _, v := range []any{e.browse(t, model.BrowseRequest{}), e.history(t, "a", 0)} {
		if _, err := json.Marshal(v); err != nil {
			t.Fatal(err)
		}
	}
}

// The tree is loaded once for all who ask within 10 s, and what one caller
// gives up on is still there for the others.
func TestTreeCache(t *testing.T) {
	e := newExEnv(t)
	started, release := make(chan struct{}, 10), make(chan struct{})
	real := e.s.d.Tree
	e.s.d.Tree = func(ctx context.Context, id string) (Tree, error) {
		started <- struct{}{}
		<-release
		return real(ctx, id)
	}
	e.synced(t, ct.File("a", 1, 0))
	ctx, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := e.s.Browse(ctx, model.BrowseRequest{Pool: "projects"})
		first <- err
	}()
	<-started
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if v, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects"}); err != nil || len(v.Entries) != 1 {
				t.Errorf("%+v %v", v, err)
			}
		})
	}
	close(release)
	wg.Wait()
	e.now = e.now.Add(treeFor - time.Millisecond)
	e.browse(t, model.BrowseRequest{})
	if e.loads != 1 {
		t.Fatalf("loaded %d times", e.loads)
	}
	e.now = e.now.Add(time.Millisecond)
	e.browse(t, model.BrowseRequest{})
	e.now = e.now.Add(-time.Hour) // the clock was set back
	e.browse(t, model.BrowseRequest{})
	if e.loads != 3 {
		t.Fatalf("loaded %d times", e.loads)
	}
}

// An error is not kept for the next one who asks.
func TestContentError(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.File("a", 1, 0))
	lock(t, e.dir)
	if _, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects"}); err == nil {
		t.Fatal("no error for a pool folder that cannot be read")
	}
	os.Chmod(e.dir, 0o755)
	wantRows(t, e.browse(t, model.BrowseRequest{}), "file a here 1")
}

// calls is a context that ends after so many looks at it.
type calls struct {
	context.Context
	left int
}

func (c *calls) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

// The walks end with their context, not only at their end.
func TestWalksEnd(t *testing.T) {
	e := newExEnv(t)
	for i := range 20 {
		e.put(t, ct.File(fmt.Sprintf("d%d/x", i), 1, 0), ct.File(fmt.Sprintf(".stversions/d%d/%s", i, VersionName("x", ct.T0)), 1, 0))
	}
	walks := map[string]func(context.Context) error{
		"kept": func(ctx context.Context) error { _, _, err := Kept(ctx, e.dir, model.SourceLocal); return err },
		"disk": func(ctx context.Context) error { _, err := diskNodes(ctx, e.dir, ""); return err },
	}
	for name, walk := range walks {
		ctx := &calls{context.Background(), 10}
		if err := walk(ctx); !errors.Is(err, context.Canceled) || ctx.left < -3 {
			t.Errorf("%s: %v, looked %d times more", name, err, -ctx.left)
		}
	}
}

// A folder that is here and not in the tree is read once, with all below it.
func TestRestoredFolderReadOnce(t *testing.T) {
	e := newExEnv(t)
	items := []borg.Item{ct.Folder("r", 0), ct.Folder("r/r", 0), ct.Folder("r/r/r", 0), ct.File("r/r/r/x", 5, 0)}
	e.put(t, items...)
	l := &ct.Lists{}
	l.Add(items...)
	e.hubSays(l)
	for _, it := range items {
		e.files[it.Path] = recDeleted
	}
	e.browse(t, model.BrowseRequest{Dir: "r"})
	if c, _ := e.s.content(context.Background(), model.BackupPool{ID: pid, Path: e.dir}); c.extra["r"] == nil {
		t.Fatal("not read from the top")
	}
	want := []string{"dir r here 1", "dir r/r here 1", "dir r/r/r here 1", "file r/r/r/x here 5"}
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "r"}), want...)
	c, _ := e.s.content(context.Background(), model.BackupPool{ID: pid, Path: e.dir})
	first := c.extra["r"]
	if first == nil || c.extra["r/r/r"] == nil {
		t.Fatalf("%v", c.extra)
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Search: "r"}), want...)
	v := e.browse(t, model.BrowseRequest{Dir: "r"})
	wantRows(t, v, want[1])
	if v.Files != 1 || v.Bytes != 5 || c.extra["r"] != first {
		t.Fatalf("%+v, read again: %v", v, c.extra["r"] != first)
	}
}

func TestSameTime(t *testing.T) {
	at := time.Date(2026, 12, 1, 8, 0, 5, 123456789, time.UTC)
	for _, x := range []struct {
		b    time.Time
		want bool
	}{
		{at, true},
		{at.In(time.FixedZone("CET", 3600)), true},
		{at.Truncate(time.Microsecond), true},
		{at.Truncate(time.Second), true},
		{at.Add(time.Microsecond), true},
		{at.Add(-time.Microsecond), true},
		{at.Add(time.Microsecond + 1), false},
		{at.Truncate(time.Millisecond), false},
		{at.Truncate(time.Second).Add(time.Second), false},
		{at.Truncate(time.Second).Add(-time.Second), false},
	} {
		if SameTime(at, x.b) != x.want || SameTime(x.b, at) != x.want {
			t.Errorf("%v: want %v", x.b, x.want)
		}
	}
	// What borg 1.4.5 lists for a time (first), and what its archives have.
	sec := time.Date(2026, 12, 1, 8, 0, 5, 0, time.UTC)
	for ns, listed := range map[int]time.Duration{400: 0, 600: 0, 123456789: 123457000, 999999400: time.Second, 999999600: time.Second} {
		disk := sec.Add(time.Duration(ns))
		if l := sec.Add(listed); !SameTime(disk, l) || !SameTime(l, disk) {
			t.Errorf("%d ns, listed as %v", ns, l)
		}
		if !SameTime(disk, sec) || !SameTime(sec, disk) {
			t.Errorf("%d ns, whole seconds", ns)
		}
	}
	if SameTime(sec, sec.Add(time.Second)) || SameTime(sec.Add(-2*time.Microsecond), sec) {
		t.Error("another second")
	}
	old := time.Date(1965, 1, 1, 0, 0, 0, 500, time.UTC)
	if !SameTime(old, old.Truncate(time.Second)) {
		t.Error("before 1970")
	}
}

func BenchmarkExplorer(b *testing.B) {
	l := ct.Reference()
	e := newExEnv(b)
	last := l.Items[l.Archives[len(l.Archives)-1].Name]
	e.treeOf = last
	// 1 000 files are deleted since the last backup, the rest is on the disk.
	deleted := map[string]bool{}
	for i, it := range last {
		if it.Type == "-" && i%28 == 0 {
			deleted[it.Path] = true
		}
		if it.Type == "d" {
			e.put(b, it)
		}
	}
	e.treeOf = slices.DeleteFunc(slices.Clone(last), func(it borg.Item) bool { return deleted[it.Path] })
	for _, it := range e.treeOf {
		if it.Type == "-" {
			if err := os.WriteFile(filepath.Join(e.dir, it.Path), nil, 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	for i := range 12_000 { // versions kept here, 3 each
		it := last[(i/3*7)%len(last)]
		if it.Type == "-" {
			e.put(b, borg.Item{Path: ".stversions/" + VersionName(it.Path, ct.T0.Add(time.Duration(i%3)*time.Hour)), Type: "-", Mtime: ct.T0})
		}
	}
	for i := range 5000 {
		it := ct.File(fmt.Sprintf("flat/f%04d", i), 1, 0)
		e.treeOf = append(e.treeOf, it)
		e.files[it.Path] = recHad
	}
	e.synced(b, ct.Folder("flat", 0))
	e.hubSays(l)
	mid := "backup:" + l.Archives[130].Name
	file := l.Items[l.Archives[0].Name][5000].Path
	for name, run := range map[string]func(){
		"first":        func() { e.later(); e.browse(b, model.BrowseRequest{Deleted: true}) },
		"browse":       func() { e.browse(b, model.BrowseRequest{Deleted: true}) },
		"browse-state": func() { e.browse(b, model.BrowseRequest{Deleted: true, At: mid}) },
		"gone":         func() { e.browse(b, model.BrowseRequest{Deleted: true, Dir: "flat"}) },
		"search-gone":  func() { e.browse(b, model.BrowseRequest{Search: "flat/"}) },
		"search":       func() { e.browse(b, model.BrowseRequest{Deleted: true, Search: "report"}) },
		"search-none":  func() { e.browse(b, model.BrowseRequest{Deleted: true, Search: "xyzzy"}) },
		"search-state": func() { e.browse(b, model.BrowseRequest{Deleted: true, Search: "report", At: mid}) },
		"history-file": func() { e.history(b, file, 0) },
		"history-pool": func() { e.history(b, "", 0) },
	} {
		run()
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				run()
			}
		})
	}
}
