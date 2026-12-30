package versions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// allPools is what this device has of pools; it can change at any time.
type allPools []model.BackupPool

func (p *allPools) BackupPools(context.Context) ([]model.BackupPool, error) { return *p, nil }

// What is saved in the folder of any pool goes to the devices of that pool, so
// no copy may land there, however the way to it is spelled.
func TestTargetInsideAnotherPoolIsRefused(t *testing.T) {
	e := newEnv(t)
	base := t.TempDir()
	other, pending, away := filepath.Join(base, "pool"), filepath.Join(base, "pending"), filepath.Join(base, "disk", "away")
	link, dangling, chain := filepath.Join(base, "link"), filepath.Join(base, "dangling"), filepath.Join(base, "chain")
	for _, dir := range []string{other, pending} {
		os.MkdirAll(dir, 0o755)
	}
	os.Symlink(other, link)
	os.Symlink(filepath.Join("disk", "away"), dangling) // relative, and nothing is there
	os.Symlink("dangling", chain)
	all := &allPools{
		{ID: pid, Name: "projects", Path: e.pool, Member: true}, {ID: "bbbb2345bbbb2345", Name: "photos", Path: other, Member: true},
		{ID: "cccc2345cccc2345", Name: "music", Path: pending}, {ID: "dddd2345dddd2345", Name: "films", Path: chain, Member: true}, {ID: "eeee2345eeee2345", Name: "new"},
	}
	e.s.d.Pools = all
	ctx := context.Background()
	refused := func(name string, req model.RestoreRequest, pool string) {
		t.Helper()
		_, err := e.s.Restore(ctx, req)
		_, pre := e.s.RestorePreview(ctx, req)
		_, start := e.s.RestoreStart(ctx, req)
		for _, err := range []error{err, pre, start} {
			if model.KindOf(err) != model.KindUsage || model.CodeOf(err) != model.CodeInsidePool || !strings.Contains(err.Error(), `"`+pool+`"`) {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	to := func(p string) model.RestoreRequest {
		return model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: p}
	}
	for p, pool := range map[string]string{
		filepath.Join(other, "new", "sub"): "photos", other: "photos", filepath.Join(link, "new"): "photos", filepath.Join(pending, "x"): "music",
		filepath.Join(away, "x"): "films", filepath.Join(dangling, "x"): "films", away: "films",
	} {
		refused(p, to(p), pool)
	}
	for _, p := range []string{filepath.Join(other, "new"), filepath.Join(base, "disk")} {
		if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s was made: %v", p, err)
		}
	}
	// the restore folder of blackup is no exception
	e.s.d.RestoreDir = filepath.Join(link, "restores")
	refused("restore folder", to(""), "photos")

	// the name only begins like that of a pool
	if _, err := e.s.Restore(ctx, to(other+"2")); err != nil {
		t.Error(err)
	}
	// in place and beside there is no target to look at
	(*all)[0].Path, (*all)[1].Path = e.pool, filepath.Dir(e.pool)
	if _, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", Beside: true}); err != nil {
		t.Error(err)
	}
}

// A pool that comes after the preview counts when the restore starts.
func TestTargetPoolAddedAfterThePreview(t *testing.T) {
	e := newEnv(t)
	dir := t.TempDir()
	all := &allPools{{ID: pid, Name: "projects", Path: e.pool, Member: true}}
	e.s.d.Pools = all
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: filepath.Join(dir, "x")}
	if _, err := e.s.RestorePreview(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	*all = append(*all, model.BackupPool{ID: "bbbb2345bbbb2345", Name: "photos", Path: dir, Member: true})
	if _, err := e.s.RestoreStart(context.Background(), req); model.CodeOf(err) != model.CodeInsidePool {
		t.Fatal(err)
	}
}

// With NewFolder the restore makes the folder itself: what somebody else puts
// there meanwhile is never written into, not even an empty folder.
func TestNewFolder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "copy")
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: dir, NewFolder: true}
	if sum, err := e.s.Restore(ctx, req); err != nil || sum.Files != 1 || sum.Target != dir {
		t.Fatalf("%+v %v", sum, err)
	}
	os.RemoveAll(dir)
	for name, make := range map[string]func(){
		"folder": func() { os.Mkdir(dir, 0o755) }, "link": func() { os.Symlink(t.TempDir(), dir) }, "link to nothing": func() { os.Symlink("/nowhere/x", dir) },
	} {
		make()
		_, err := e.s.Restore(ctx, req)
		_, pre := e.s.RestorePreview(ctx, req)
		_, start := e.s.RestoreStart(ctx, req)
		_, _, made := e.s.target(ctx, model.BackupPool{Path: e.pool}, req, e.clock) // as if it came after the check
		for _, err := range []error{err, pre, start, made} {
			if model.KindOf(err) != model.KindConflict || model.CodeOf(err) != model.CodeTargetExists {
				t.Errorf("%s: %v", name, err)
			}
		}
		os.Remove(dir)
	}
	req.To = ""
	if _, err := e.s.Restore(ctx, req); model.KindOf(err) != model.KindUsage {
		t.Error(err)
	}
}

// The folder comes after the look at what is missing.
func TestMakeFolderThatIsThereByNow(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "parent")
	dir := filepath.Join(parent, "copy")
	missing := missingFolders(dir)
	os.MkdirAll(dir, 0o755)
	made, err := makeFolder(dir, missing, true)
	if model.CodeOf(err) != model.CodeTargetExists || !slices.Equal(made, []string{parent}) {
		t.Errorf("%q %v", made, err)
	}
	removeEmpty(made) // as after every failure
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		t.Error(err)
	}
	if made, err := makeFolder(dir, nil, false); err != nil || len(made) != 0 {
		t.Errorf("%q %v", made, err)
	}
}

// A copy beside the original that blackup may not write says so with a code.
func TestBesideWithoutPermission(t *testing.T) {
	for name, folder := range map[string]string{"pool": ".", "kept versions": ".stversions", "folder of the original": "sub"} {
		e := newEnv(t)
		if folder == "." {
			os.RemoveAll(filepath.Join(e.pool, ".stversions"))
		}
		readOnly(t, filepath.Join(e.pool, folder))
		_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub/x"}, Version: "backup:a1", Beside: true})
		if model.CodeOf(err) != model.CodeNoPermission || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: %q %v", name, model.CodeOf(err), err)
		}
	}
}
