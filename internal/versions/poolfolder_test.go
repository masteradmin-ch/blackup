package versions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// newPool is a folder as a pool has it: Syncthing has put its marker there.
func newPool(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".stfolder"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// gone are the ways in which the folder of a pool is not there. Each returns
// what must stay as it is.
var folderGone = map[string]func(t *testing.T, dir string){
	"folder missing": func(t *testing.T, dir string) {
		if err := os.Rename(dir, dir+"-moved"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Rename(dir+"-moved", dir) })
	},
	"empty mount point": func(t *testing.T, dir string) {
		if err := os.Rename(dir, dir+"-moved"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	},
	"marker missing": func(t *testing.T, dir string) {
		if err := os.Remove(filepath.Join(dir, ".stfolder")); err != nil {
			t.Fatal(err)
		}
	},
}

func wantFolderMissing(t *testing.T, what string, err error) {
	t.Helper()
	if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodePoolFolderMissing {
		t.Errorf("%s: %v", what, err)
	}
}

// Without its folder a pool must not look as if all of it had been deleted.
func TestPoolFolderMissingExplorer(t *testing.T) {
	ctx := context.Background()
	for name, take := range folderGone {
		t.Run(name, func(t *testing.T) {
			e := newExEnv(t)
			l := &ct.Lists{}
			l.Add(ct.Folder("d", 0), ct.File("d/a", 1, 0))
			e.hubSays(l)
			e.synced(t, ct.Folder("d", 0), ct.File("d/a", 1, 0))
			e.browse(t, model.BrowseRequest{}) // what was read before does not count
			take(t, e.dir)
			_, err := e.s.Browse(ctx, model.BrowseRequest{Pool: "projects", Deleted: true})
			wantFolderMissing(t, "browse", err)
			_, err = e.s.Browse(ctx, model.BrowseRequest{Pool: "projects", Search: "a"})
			wantFolderMissing(t, "search", err)
			_, err = e.s.PathHistory(ctx, model.PathHistoryRequest{Pool: "projects", Path: "d/a"})
			wantFolderMissing(t, "history", err)
			// The past does not need the disk.
			at := "backup:" + l.Archives[0].Name
			wantRows(t, e.browse(t, model.BrowseRequest{At: at, Deleted: true}), "dir d here 1")
			if v, err := e.s.States(ctx, model.StatesRequest{Pool: "projects"}); err != nil || len(v.States) != 1 || !v.List.Incomplete {
				t.Errorf("states: %+v %v", v, err)
			}
		})
	}
}

func TestPoolFolderMissingRestore(t *testing.T) {
	ctx := context.Background()
	for name, take := range folderGone {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			t.Cleanup(e.s.Close)
			take(t, e.pool)
			before := map[string]string{}
			_, statErr := os.Stat(e.pool)
			if statErr == nil {
				before = snapshot(t, e.pool)
			}
			at := e.clock
			for what, req := range map[string]model.RestoreRequest{
				"in place":          {Paths: []string{"."}, Version: "backup:a2", InPlace: true},
				"in place at":       {Paths: []string{"sub"}, At: &at, InPlace: true},
				"beside":            {Paths: []string{"a.txt"}, Version: "backup:a1", Beside: true},
				"what is there now": {Paths: []string{"a.txt"}, Version: model.SourceCurrent},
				"kept here":         {Paths: []string{"a.txt"}, Version: "local:a~20261009-100000.txt"},
			} {
				req.Pool = "projects"
				_, err := e.s.RestorePreview(ctx, req)
				wantFolderMissing(t, what+", preview", err)
				_, err = e.s.RestoreStart(ctx, req)
				wantFolderMissing(t, what+", start", err)
				_, err = e.s.Restore(ctx, req)
				wantFolderMissing(t, what+", restore", err)
			}
			if statErr == nil {
				wantAdded(t, before, e.pool)
			} else if _, err := os.Stat(e.pool); err == nil {
				t.Error("the pool folder was made")
			}
			// With a time, this device's versions count, too: it must be said
			// that they were not looked at. Without the marker only, the files
			// are there and are taken.
			later := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, To: filepath.Join(t.TempDir(), "at")}
			if sum, err := e.s.Restore(ctx, later); err != nil || sum.Files != 1 || sum.PoolFolderMissing != (name != "marker missing") {
				t.Errorf("with a time: %+v %v", sum, err)
			}
			// Out of the backup, to another place, it still works.
			req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:a2", To: filepath.Join(t.TempDir(), "new")}
			if v, err := e.s.RestorePreview(ctx, req); err != nil || v.Back != 3 {
				t.Errorf("preview: %+v %v", v, err)
			}
			if sum, err := e.s.Restore(ctx, req); err != nil || sum.Files != 3 || sum.PoolFolderMissing || read(t, filepath.Join(req.To, "sub/y")) != "y2" {
				t.Errorf("%+v %v", sum, err)
			}
		})
	}
}

// The disk can go away while the restore still finds out what to write.
func TestPoolFolderGoesMeanwhile(t *testing.T) {
	for _, req := range []model.RestoreRequest{
		{Paths: []string{"."}, Version: "backup:a2", InPlace: true},
		{Paths: []string{"a.txt"}, Version: "backup:a1", Beside: true},
	} {
		e := newEnv(t)
		req.Pool = "projects"
		e.s.d.FreeSpace = func(string) (int64, error) { // asked right before the writing
			folderGone["empty mount point"](t, e.pool)
			return 1 << 40, nil
		}
		_, err := e.s.Restore(context.Background(), req)
		wantFolderMissing(t, "restore", err)
		if es, err := os.ReadDir(e.pool); err != nil || len(es) != 0 {
			t.Errorf("written below the mount point: %v %v", es, err)
		}
	}
}

// Syncthing makes the marker when it gets the folder. Until then a new pool is
// not taken for one whose disk is missing.
func TestPoolFolderStillSetUp(t *testing.T) {
	e := newEnv(t)
	os.Remove(filepath.Join(e.pool, ".stfolder"))
	e.s.d.Pools = settingUp{pools{e.pool}}
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a1", InPlace: true}
	if _, err := e.s.Browse(context.Background(), model.BrowseRequest{Pool: "projects"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.RestorePreview(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if sum, err := e.s.Restore(context.Background(), req); err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	folderGone["folder missing"](t, e.pool)
	_, err := e.s.Restore(context.Background(), req)
	wantFolderMissing(t, "restore", err)
}

type settingUp struct{ pools }

func (p settingUp) BackupPools(ctx context.Context) ([]model.BackupPool, error) {
	ps, err := p.pools.BackupPools(ctx)
	ps[0].MarkerPending = true
	return ps, err
}

// A hub without the folder has not lost what was kept there.
func TestPoolFolderMissingOnHub(t *testing.T) {
	for name, take := range folderGone {
		dir := newPool(t)
		write(t, dir, ".stversions/a~20261009-100000.txt", "x", ct.T0)
		s := NewService(Deps{Pools: pools{dir}})
		if a, err := s.ServeCatalogue(context.Background(), pid, ""); err != nil || a.KeptIncomplete || len(a.Kept) != 1 {
			t.Fatalf("%+v %v", a, err)
		}
		take(t, dir)
		if a, err := s.ServeCatalogue(context.Background(), pid, ""); err != nil || !a.KeptIncomplete || a.Kept == nil {
			t.Errorf("%s: %+v %v", name, a, err)
		}
	}
}

// With the pool folder there, or a version that was named, there is nothing to
// say.
func TestRestoreWithPoolFolderSaysNothing(t *testing.T) {
	e := newEnv(t)
	at := e.clock
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, To: filepath.Join(t.TempDir(), "at")}
	if sum, err := e.s.Restore(context.Background(), req); err != nil || sum.PoolFolderMissing {
		t.Fatalf("%+v %v", sum, err)
	}
}

// Only what was not looked at is said to be: without the marker alone the files
// are there, and a folder is never taken from the versions on this device.
func TestRestoreSaysWhatWasNotConsidered(t *testing.T) {
	for name, take := range folderGone {
		// The last is a folder typed in the other Unicode form, which is found only
		// after the typed one.
		for _, path := range []string{"a.txt", "sub", ".", "u\u0308"} {
			t.Run(name+" "+path, func(t *testing.T) {
				e := newEnv(t)
				t.Cleanup(e.s.Close)
				at := e.clock.Add(-20 * time.Hour)
				if path == "u\u0308" {
					write(t, e.pool, "\u00fc/z", "z", at)
					e.fake.Create(context.Background(), repo, "a3", e.pool)
					at = e.clock
				}
				take(t, e.pool)
				req := model.RestoreRequest{Pool: "projects", Paths: []string{path}, At: &at, To: filepath.Join(t.TempDir(), "at")}
				sum, err := e.s.Restore(context.Background(), req)
				want := path == "a.txt" && name != "marker missing"
				if err != nil || sum.Files == 0 || sum.PoolFolderMissing != want {
					t.Errorf("%+v %v, want %v", sum, err, want)
				}
			})
		}
	}
}
