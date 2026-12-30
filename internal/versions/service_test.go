package versions

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/borg/borgfake"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

const pid = "abcd2345abcd2345"

type pools struct{ dir string }

func (p pools) BackupPools(context.Context) ([]model.BackupPool, error) {
	return []model.BackupPool{{ID: pid, Name: "projects", Path: p.dir, Member: true}}, nil
}

// archives adapts borgfake to the Archives interface.
type archives struct{ f *borgfake.Fake }

const repo = "/r/" + pid

func (a archives) HasBackup(string) bool { return true }
func (a archives) IndexedArchives(string) ([]borg.Archive, error) {
	as, err := a.f.Archives(context.Background(), repo)
	for i, j := 0, len(as)-1; i < j; i, j = i+1, j-1 {
		as[i], as[j] = as[j], as[i]
	}
	return as, err
}
func (a archives) IndexedItems(_ string, name string) ([]borg.Item, error) {
	return a.f.Items(context.Background(), repo, name)
}
func (a archives) Catalogue(id string) (*catalogue.Catalogue, error) { return catalogueOf(a, id) }

// catalogueOf builds what the backup manager keeps up to date.
func catalogueOf(a Archives, id string) (*catalogue.Catalogue, error) {
	as, err := a.IndexedArchives(id)
	if err != nil {
		return nil, err
	}
	return catalogue.Build(as, func(n string) ([]borg.Item, error) { return a.IndexedItems(id, n) }), nil
}
func (a archives) Export(ctx context.Context, _ string, name string, paths []string, w io.Writer) error {
	return a.f.ExportTar(ctx, repo, name, paths, w)
}

type env struct {
	pool, restore string
	clock         time.Time
	fake          *borgfake.Fake
	s             *Service
}

func write(t *testing.T, root, rel, content string, mt time.Time) {
	t.Helper()
	p := filepath.Join(root, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(content), 0o644)
	os.Chtimes(p, mt, mt)
}

// newEnv makes two archives: a1 (a.txt "v1", sub/x "x1") and a2 (a.txt
// "v2", sub/x "x2", sub/y "y2"); the pool now has a.txt "v3" and a local
// version "v2b" of a.txt.
func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{pool: newPool(t), restore: t.TempDir(), clock: time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)}
	e.fake = borgfake.New(func() time.Time { return e.clock })
	ctx := context.Background()
	e.fake.Init(ctx, repo)
	t1 := e.clock.Add(-72 * time.Hour)
	write(t, e.pool, "a.txt", "v1", t1)
	write(t, e.pool, "sub/x", "x1", t1)
	e.clock = e.clock.Add(-48 * time.Hour)
	e.fake.Create(ctx, repo, "a1", e.pool)
	t2 := e.clock.Add(time.Hour)
	write(t, e.pool, "a.txt", "v2", t2)
	write(t, e.pool, "sub/x", "x2", t2)
	write(t, e.pool, "sub/y", "y2", t2)
	e.clock = e.clock.Add(24 * time.Hour)
	e.fake.Create(ctx, repo, "a2", e.pool)
	e.clock = e.clock.Add(24 * time.Hour)
	write(t, e.pool, "a.txt", "v3", e.clock.Add(-time.Hour))
	write(t, e.pool, ".stversions/a~20261009-100000.txt", "v2b", e.clock.Add(-2*time.Hour))
	e.s = NewService(Deps{Pools: pools{e.pool}, Backup: archives{e.fake}, RestoreDir: e.restore, Now: func() time.Time { return e.clock }})
	return e
}

func TestVersionsOfAFile(t *testing.T) {
	e := newEnv(t)
	v, err := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || v.Kind != model.KindFile || len(v.Points) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	var ids []string
	for _, f := range v.Files {
		ids = append(ids, f.ID)
	}
	if strings.Join(ids, ",") != "current,local:a~20261009-100000.txt,backup:a2,backup:a1" {
		t.Fatalf("%q", ids)
	}
}

// A folder lists the current state first (F15), then the archives.
func TestVersionsOfAFolderAndMissing(t *testing.T) {
	e := newEnv(t)
	write(t, e.pool, "sub/.syncthing.y.tmp", "tmp", e.clock)
	v, _ := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "abcd", Path: "sub"})
	if v.Kind != model.KindDir || len(v.Files) != 0 || len(v.Points) != 3 {
		t.Fatalf("%+v", v)
	}
	if p := v.Points[0]; p.ID != model.SourceCurrent || p.Source != model.SourceCurrent || p.Files != 2 || p.Bytes != 4 || !p.Time.Equal(e.clock) {
		t.Fatalf("current point %+v", p)
	}
	if v.Points[1].ID != "backup:a2" || v.Points[1].Files != 2 || v.Points[2].ID != "backup:a1" || v.Points[2].Files != 1 {
		t.Fatalf("%+v", v.Points)
	}
	v, _ = e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "never.txt"})
	if v.Kind != model.KindMissing || v.Files == nil || v.Points == nil || v.Notes == nil {
		t.Fatalf("%+v", v)
	}
}

// The pool root's current point leaves Syncthing's own files out.
func TestVersionsOfThePoolRoot(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{".", "", "./"} {
		v, err := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: p})
		if err != nil || v.Kind != model.KindDir || v.Path != "" || len(v.Points) != 3 {
			t.Fatalf("%q: %+v %v", p, v, err)
		}
		// a.txt, sub/x, sub/y; not .stversions/a~….txt
		if v.Points[0].Files != 3 || v.Points[0].Bytes != 6 {
			t.Fatalf("%q: %+v", p, v.Points[0])
		}
	}
}

// The current point counts through the pool folder also when the pool
// path itself is a symlink.
func TestVersionsCurrentPointOfSymlinkedPool(t *testing.T) {
	e := newEnv(t)
	link := filepath.Join(t.TempDir(), "plink")
	os.Symlink(e.pool, link)
	s := NewService(Deps{Pools: pools{link}, Backup: archives{e.fake}, RestoreDir: e.restore, Now: func() time.Time { return e.clock }})
	for _, rel := range []string{".", "sub"} {
		v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: rel})
		want := map[string]int{".": 3, "sub": 2}[rel]
		if err != nil || v.Kind != model.KindDir || v.Points[0].ID != model.SourceCurrent || v.Points[0].Files != want {
			t.Fatalf("%s: %+v %v", rel, v, err)
		}
	}
}

func TestVersionsWithoutBackupHasNote(t *testing.T) {
	e := newEnv(t)
	s := NewService(Deps{Pools: pools{e.pool}, RestoreDir: e.restore})
	v, err := s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || len(v.Files) != 2 || len(v.Notes) != 1 || !strings.Contains(v.Notes[0], "blackup backup remote set") {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestVersionsPoolErrors(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "nope", Path: "a.txt"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "abc", Path: "a.txt"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal("a 3-character prefix is no reference", err)
	}
	s := NewService(Deps{Pools: notMember{e.pool}})
	if _, err := s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: "a.txt"}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
	if _, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: ".stversions/a~20261009-100000.txt"}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

type notMember struct{ dir string }

func (p notMember) BackupPools(context.Context) ([]model.BackupPool, error) {
	return []model.BackupPool{{ID: pid, Name: "projects", Path: p.dir}}, nil
}

// F14: an absolute path inside the pool folder works; one outside does not.
func TestVersionsAbsolutePath(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	v, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: filepath.Join(e.pool, "sub", "..", "a.txt")})
	if err != nil || v.Kind != model.KindFile || v.Path != "a.txt" {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: e.pool}); err != nil || v.Kind != model.KindDir || v.Path != "" {
		t.Fatalf("%+v %v", v, err)
	}
	for _, p := range []string{filepath.Dir(e.pool), e.pool + "x/a.txt", filepath.Join(e.pool, ".stversions")} {
		if _, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: p}); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", p, err)
		}
	}
	// The pool folder reached through a symlink (e.g. /home -> /var/home).
	link := filepath.Join(t.TempDir(), "link")
	os.Symlink(e.pool, link)
	s := NewService(Deps{Pools: pools{link}, Backup: archives{e.fake}, RestoreDir: e.restore})
	if v, err = s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: filepath.Join(e.pool, "a.txt")}); err != nil || v.Path != "a.txt" {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err = e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: filepath.Join(link, "a.txt")}); err != nil || v.Path != "a.txt" {
		t.Fatalf("%+v %v", v, err)
	}
}

// Unicode: a name typed in NFC finds the file stored in NFD and the other
// way round.
func TestVersionsOtherNormalizationForm(t *testing.T) {
	e := newEnv(t)
	nfd, nfc := "Müller.txt", "Müller.txt"
	write(t, e.pool, "dir/"+nfd, "x", e.clock)
	v, err := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "dir/" + nfc})
	if err != nil || v.Kind != model.KindFile || v.Path != "dir/"+nfd {
		t.Fatalf("%+v %v", v, err)
	}
	write(t, e.pool, "Größe/a", "x", e.clock)
	v, err = e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "Größe"})
	if err != nil || v.Kind != model.KindDir || v.Path != "Größe" {
		t.Fatalf("%+v %v", v, err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRestoreFileAtTimeToDefaultTarget(t *testing.T) {
	e := newEnv(t)
	at := e.clock.Add(-60 * time.Hour) // after a1's content, before a2's
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at})
	if err != nil || sum.Files != 1 || !strings.HasPrefix(sum.Target, filepath.Join(e.restore, "projects-")) {
		t.Fatalf("%+v %v", sum, err)
	}
	if got := read(t, filepath.Join(sum.Target, "a.txt")); got != "v1" {
		t.Fatalf("content %q", got)
	}
	if sum.Target != filepath.Join(e.restore, "projects-"+at.Local().Format("2006-01-02T15-04-05")) || sum.Source != "backup:a1" {
		t.Fatalf("%+v", sum)
	}
	if fi, _ := os.Stat(sum.Target); fi.Mode().Perm() != 0o700 {
		t.Fatalf("target mode %v", fi.Mode())
	}
	// The same restore again gets a fresh default target.
	sum2, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at})
	if err != nil || sum2.Target != sum.Target+"-2" {
		t.Fatalf("%+v %v", sum2, err)
	}
}

func TestRestoreFolderStructureFromArchive(t *testing.T) {
	e := newEnv(t)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub", "a.txt"}, Version: "backup:a2", To: to})
	if err != nil || sum.Files != 3 || sum.Dirs != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if read(t, filepath.Join(to, "sub/y")) != "y2" || read(t, filepath.Join(to, "a.txt")) != "v2" {
		t.Fatal("content")
	}
}

// --at on a folder takes one consistent archive, never the current state.
func TestRestoreFolderAtTime(t *testing.T) {
	e := newEnv(t)
	at := e.clock.Add(-30 * time.Hour) // after a1, before a2
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, At: &at, To: to})
	if err != nil || sum.Files != 1 || sum.Source != "backup:a1" || read(t, filepath.Join(to, "sub/x")) != "x1" {
		t.Fatalf("%+v %v", sum, err)
	}
	now := e.clock
	to = filepath.Join(t.TempDir(), "out")
	if sum, err = e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, At: &now, To: to}); err != nil || sum.Source != "backup:a2" {
		t.Fatalf("%+v %v", sum, err)
	}
}

// F12: the pool root (".") restores the whole archive.
func TestRestorePoolRootFromArchive(t *testing.T) {
	e := newEnv(t)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:a1", To: to})
	if err != nil || sum.Files != 2 || sum.Dirs != 1 || sum.Source != "backup:a1" {
		t.Fatalf("%+v %v", sum, err)
	}
	if read(t, filepath.Join(to, "a.txt")) != "v1" || read(t, filepath.Join(to, "sub/x")) != "x1" {
		t.Fatal("content")
	}
	if _, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{".", "a.txt"}, Version: "backup:a1"}); model.KindOf(err) != model.KindUsage {
		t.Fatal("the root must be the only path", err)
	}
}

// The current state of a folder (and of the root) is packed recursively,
// without Syncthing's own files.
func TestRestoreCurrentFolder(t *testing.T) {
	e := newEnv(t)
	os.Symlink("x", filepath.Join(e.pool, "sub", "lx"))
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "current", To: to})
	if err != nil || sum.Files != 2 || sum.Dirs != 1 || sum.Links != 1 || sum.Source != "current" {
		t.Fatalf("%+v %v", sum, err)
	}
	to = filepath.Join(t.TempDir(), "out")
	sum, err = e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{""}, Version: "current", To: to})
	if err != nil || sum.Files != 3 || len(sum.Skipped) != 0 {
		t.Fatalf("%+v %v", sum, err)
	}
	if _, err := os.Lstat(filepath.Join(to, ".stversions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(".stversions must not be restored", err)
	}
}

// A target that is not the pool must lie outside it, however it is spelled.
func TestRestoreTargetInsideThePoolIsRefused(t *testing.T) {
	e := newEnv(t)
	link := filepath.Join(t.TempDir(), "plink")
	os.Symlink(e.pool, link)
	ctx := context.Background()
	for _, to := range []string{filepath.Join(e.pool, "restored"), filepath.Join(e.pool, "restored") + "/", e.pool, e.pool + "/",
		filepath.Join(link, "restored"), link + "/sub/../r2/", filepath.Join(e.pool, "sub")} {
		sum, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "current", To: to})
		if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "outside the pool") {
			t.Errorf("%s: %v", to, err)
		}
		if sum.Skipped == nil || sum.SkippedEntries == nil { // null in the answer
			t.Errorf("%s: no list", to)
		}
		req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "current", To: to}
		if _, preErr := e.s.RestorePreview(ctx, req); model.CodeOf(err) != model.CodeInsidePool || model.CodeOf(preErr) != model.CodeInsidePool {
			t.Errorf("%s: code %q, in the preview %q", to, model.CodeOf(err), model.CodeOf(preErr))
		}
	}
	if _, err := os.Lstat(filepath.Join(e.pool, "restored")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nothing may be created", err)
	}
	// The default restore folder inside the pool (pool = home) is refused too.
	s := NewService(Deps{Pools: pools{e.pool}, Backup: archives{e.fake}, RestoreDir: filepath.Join(link, "blackup-restore")})
	if _, err := s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2"}); model.KindOf(err) != model.KindUsage || model.CodeOf(err) != model.CodeInsidePool {
		t.Fatal(err)
	}
	// A dangling symlink as target gets a clear error.
	dangling := filepath.Join(t.TempDir(), "dangling")
	os.Symlink(filepath.Join(t.TempDir(), "gone"), dangling)
	for _, to := range []string{dangling, filepath.Join(dangling, "sub")} {
		if _, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: to}); model.KindOf(err) != model.KindUsage || model.CodeOf(err) != "" || !strings.Contains(err.Error(), "symlink to a missing folder") {
			t.Errorf("%s: %v", to, err)
		}
	}
	// A trailing slash elsewhere is cleaned, also in the summary.
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: to + "/"})
	if err != nil || sum.Target != to || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// Nothing is read through a symlinked folder: it may point out of the pool.
func TestCurrentNeverFollowsSymlinkedFolders(t *testing.T) {
	e := newEnv(t)
	outside := t.TempDir()
	write(t, outside, "secret", "SECRET", e.clock)
	write(t, outside, "d/f", "SECRET", e.clock)
	os.Symlink(outside, filepath.Join(e.pool, "link"))
	os.Symlink(outside, filepath.Join(e.pool, ".stversions", "vlink"))
	ctx := context.Background()
	for _, rel := range []string{"link/secret", "link/d", "link/d/f", filepath.Join(e.pool, "link", "secret")} {
		v, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: rel})
		if err != nil || v.Kind != model.KindMissing || len(v.Files) != 0 || len(v.Points) != 0 {
			t.Errorf("versions %s: %+v %v", rel, v, err)
		}
		to := filepath.Join(t.TempDir(), "out")
		if sum, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{rel}, Version: "current", To: to}); err == nil || sum.Files != 0 {
			t.Errorf("current %s: %+v %v", rel, sum, err)
		}
		at := e.clock
		if sum, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{rel}, At: &at, To: to}); err == nil || sum.Files != 0 {
			t.Errorf("--at %s: %+v %v", rel, sum, err)
		}
	}
	if _, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"x"}, Version: "local:vlink/x~20261009-100000"}); model.KindOf(err) != model.KindUsage && model.KindOf(err) != model.KindNotFound {
		t.Error("local version through a symlinked folder", err)
	}
	// The link itself is packed as a link; the walk never enters it.
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "current", To: to})
	if err != nil || sum.Files != 3 {
		t.Fatalf("%+v %v", sum, err)
	}
	filepath.WalkDir(to, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && read(t, p) == "SECRET" {
			t.Errorf("read from outside the pool: %s", p)
		}
		return nil
	})
	to = filepath.Join(t.TempDir(), "out")
	if sum, err = e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"sub", "link"}, Version: "current", To: to}); err != nil || sum.Files != 2 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// An unreadable folder below a restored folder is named and left out.
func TestRestoreCurrentSkipsUnreadableEntries(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	e := newEnv(t)
	write(t, e.pool, "sub/locked/f", "x", e.clock)
	os.Chmod(filepath.Join(e.pool, "sub/locked"), 0)
	defer os.Chmod(filepath.Join(e.pool, "sub/locked"), 0o755)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "current", To: to})
	if err != nil || sum.Files != 2 || len(sum.Skipped) != 1 || !strings.HasPrefix(sum.Skipped[0], "sub/locked: ") {
		t.Fatalf("%+v %v", sum, err)
	}
	if es := sum.SkippedEntries; len(es) != 1 || es[0].Path != "sub/locked" || es[0].Code != model.SkipNoPermission || es[0].Text == "" {
		t.Errorf("%+v", es)
	}
	os.Chmod(filepath.Join(e.pool, "a.txt"), 0) // a file, not a folder
	sum, err = e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "current", To: to + "2"})
	if es := sum.SkippedEntries; err != nil || len(es) != 1 || es[0].Path != "a.txt" || es[0].Code != model.SkipNoPermission {
		t.Errorf("%+v %v", es, err)
	}
}

// --at that lands on the current state of a file changes nothing in place.
func TestRestoreAtCurrentInPlaceIsSkipped(t *testing.T) {
	e := newEnv(t)
	at := e.clock
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, InPlace: true})
	if err != nil || sum.Files != 0 || sum.Replaced != 0 || len(sum.Skipped) != 1 || !strings.Contains(sum.Skipped[0], "already the current state") {
		t.Fatalf("%+v %v", sum, err)
	}
	if es, _ := os.ReadDir(filepath.Join(e.pool, ".stversions")); len(es) != 1 {
		t.Fatalf("no new version expected: %v", es)
	}
}

// Review focus 3: an unchanged file over several archives is one row.
func TestVersionsMergesUnchangedFileOverArchives(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	t3 := e.clock
	e.fake.Create(ctx, repo, "a3", e.pool)
	e.clock = e.clock.Add(time.Hour)
	e.fake.Create(ctx, repo, "a4", e.pool)
	v, err := e.s.Versions(ctx, model.VersionsRequest{Pool: "projects", Path: "a.txt"})
	if err != nil || len(v.Files) != 5 {
		t.Fatalf("%+v %v", v, err)
	}
	b := v.Files[1]
	if b.ID != "backup:a4" || b.Archives != 2 || !b.First.Equal(t3) || !b.Last.Equal(e.clock) {
		t.Fatalf("%+v", v.Files)
	}
}

func TestRestoreLocalVersionInPlace(t *testing.T) {
	e := newEnv(t)
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "local:a~20261009-100000.txt", InPlace: true})
	if err != nil || sum.Files != 1 || sum.Replaced != 1 || sum.Target != e.pool {
		t.Fatalf("%+v %v", sum, err)
	}
	if read(t, filepath.Join(e.pool, "a.txt")) != "v2b" {
		t.Fatal("not restored")
	}
	es, _ := os.ReadDir(filepath.Join(e.pool, ".stversions"))
	found := false
	for _, x := range es {
		if strings.HasPrefix(x.Name(), "a~") && read(t, filepath.Join(e.pool, ".stversions", x.Name())) == "v3" {
			found = true
		}
	}
	if !found {
		t.Fatal("the replaced v3 must be kept in .stversions")
	}
}

// In place never deletes what the restored state does not have.
func TestRestoreInPlaceKeepsExtraFiles(t *testing.T) {
	e := newEnv(t)
	write(t, e.pool, "sub/new", "n", e.clock)
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "backup:a1", InPlace: true})
	if err != nil || sum.Files != 1 || sum.Replaced != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	if read(t, filepath.Join(e.pool, "sub/x")) != "x1" || read(t, filepath.Join(e.pool, "sub/y")) != "y2" || read(t, filepath.Join(e.pool, "sub/new")) != "n" {
		t.Fatal("in place must not delete files")
	}
}

// A file chosen by --at from several sources: the local version and an
// archive in one restore.
func TestRestoreFilesAtTimeFromMixedSources(t *testing.T) {
	e := newEnv(t)
	os.Remove(filepath.Join(e.pool, "sub/y"))
	at := e.clock.Add(-90 * time.Minute) // a.txt: local v2b; sub/y (deleted since): a2
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt", "sub/y"}, At: &at, To: to})
	if err != nil || sum.Files != 2 || read(t, filepath.Join(to, "a.txt")) != "v2b" || read(t, filepath.Join(to, "sub/y")) != "y2" {
		t.Fatalf("%+v %v", sum, err)
	}
	if !strings.Contains(sum.Source, "this device") || !strings.Contains(sum.Source, "backup:a2") {
		t.Fatalf("source %q", sum.Source)
	}
}

func TestRestoreOtherNormalizationForm(t *testing.T) {
	e := newEnv(t)
	nfd, nfc := "Müller.txt", "Müller.txt"
	write(t, e.pool, nfd, "m", e.clock)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{nfc}, Version: "current", To: to})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(to, nfd)) != "m" {
		t.Fatalf("%+v %v", sum, err)
	}
}

func TestRestoreAbsolutePathsAndTarget(t *testing.T) {
	e := newEnv(t)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{filepath.Join(e.pool, "a.txt")}, Version: "backup:a2", To: to})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(to, "a.txt")) != "v2" {
		t.Fatalf("%+v %v", sum, err)
	}
	// F13: a relative --to is refused (the CLI makes it absolute).
	if _, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: "out"}); model.KindOf(err) != model.KindUsage {
		t.Fatal(err)
	}
}

func TestRestoreRejects(t *testing.T) {
	e := newEnv(t)
	at := e.clock
	notEmpty := t.TempDir()
	os.WriteFile(filepath.Join(notEmpty, "x"), nil, 0o644)
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o644)
	ctx := context.Background()
	for name, req := range map[string]model.RestoreRequest{
		"no paths":         {Pool: "projects", Version: "current"},
		"neither":          {Pool: "projects", Paths: []string{"a.txt"}},
		"both":             {Pool: "projects", Paths: []string{"a.txt"}, Version: "current", At: &at},
		"overlap":          {Pool: "projects", Paths: []string{"sub", "sub/x"}, Version: "backup:a2"},
		"same twice":       {Pool: "projects", Paths: []string{"sub", "sub/"}, Version: "backup:a2"},
		"to and in place":  {Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: "/tmp/x", InPlace: true},
		"not empty":        {Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: notEmpty},
		"target is a file": {Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: file},
		"current in place": {Pool: "projects", Paths: []string{"a.txt"}, Version: "current", InPlace: true},
		"wrong local":      {Pool: "projects", Paths: []string{"sub/x"}, Version: "local:a~20261009-100000.txt"},
		"local two paths":  {Pool: "projects", Paths: []string{"a.txt", "sub/x"}, Version: "local:a~20261009-100000.txt"},
		"hub without hub":  {Pool: "projects", Paths: []string{"a.txt"}, Version: "hub:a~20261009-100000.txt"},
		"unknown source":   {Pool: "projects", Paths: []string{"a.txt"}, Version: "tape:1"},
		"escape":           {Pool: "projects", Paths: []string{"../x"}, Version: "backup:a2"},
		"outside the pool": {Pool: "projects", Paths: []string{"/etc/passwd"}, Version: "backup:a2"},
	} {
		if _, err := e.s.Restore(ctx, req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%s: %v", name, err)
		}
	}
	early := e.clock.Add(-1000 * time.Hour)
	if _, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &early}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	if _, err := e.s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, At: &early}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	for name, req := range map[string]model.RestoreRequest{
		"no such archive": {Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a9"},
		"current missing": {Pool: "projects", Paths: []string{"gone.txt"}, Version: "current"},
		"local missing":   {Pool: "projects", Paths: []string{"a.txt"}, Version: "local:a~20261009-110000.txt"},
	} {
		if _, err := e.s.Restore(ctx, req); model.KindOf(err) != model.KindNotFound {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := NewService(Deps{Pools: pools{e.pool}, RestoreDir: e.restore})
	if _, err := s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2"}); model.KindOf(err) != model.KindUsage {
		t.Fatal("no backup on this device", err)
	}
	// Nothing was created for refused requests.
	if es, _ := os.ReadDir(e.restore); len(es) != 0 {
		t.Fatalf("%v", es)
	}
}

// A path the chosen archive does not have is named, not silently empty.
func TestRestoreNamesPathsNotInTheArchive(t *testing.T) {
	e := newEnv(t)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"sub/y", "a.txt"}, Version: "backup:a1", To: to})
	if err != nil || sum.Files != 1 || len(sum.Skipped) != 1 || !strings.Contains(sum.Skipped[0], "sub/y") {
		t.Fatalf("%+v %v", sum, err)
	}
}

// errArchives fails or cuts the export to test the stream handling.
type errArchives struct {
	archives
	export func(w io.Writer) error
}

func (a errArchives) Export(_ context.Context, _ string, _ string, _ []string, w io.Writer) error {
	return a.export(w)
}

func TestRestoreSurfacesExportErrors(t *testing.T) {
	e := newEnv(t)
	boom := model.Errorf(model.KindConflict, "borg is busy")
	for name, export := range map[string]func(io.Writer) error{
		"fails at once": func(io.Writer) error { return boom },
		"fails after a complete tar": func(w io.Writer) error {
			e.fake.ExportTar(context.Background(), repo, "a2", []string{"a.txt"}, w)
			return boom
		},
	} {
		s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, export}, RestoreDir: e.restore})
		to := filepath.Join(t.TempDir(), "out")
		_, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: to})
		if !errors.Is(err, boom) || model.KindOf(err) != model.KindConflict {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Lstat(to); name == "fails at once" && !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the empty target must go: %v", name, err)
		}
		deep := filepath.Join(t.TempDir(), "a")
		_, err = s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: filepath.Join(deep, "b", "c")})
		if _, lerr := os.Lstat(deep); err == nil || (name == "fails at once" && !errors.Is(lerr, os.ErrNotExist)) {
			t.Errorf("%s: folders made for --to must go: %v %v", name, err, lerr)
		}
	}
}

// borg pads its tar after the end marker: the restore reads the padding so
// the export ends cleanly, and the export's success counts.
func TestRestoreDrainsPaddingAfterEndMarker(t *testing.T) {
	e := newEnv(t)
	export := func(w io.Writer) error {
		if err := e.fake.ExportTar(context.Background(), repo, "a2", []string{"a.txt"}, w); err != nil {
			return err
		}
		_, err := w.Write(make([]byte, 10240)) // fails if nobody reads it
		return err
	}
	s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, export}, RestoreDir: e.restore})
	to := filepath.Join(t.TempDir(), "out")
	if sum, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: to}); err != nil || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
}

// A stream that breaks off is an error, and the producer is not left
// blocked.
func TestRestoreTruncatedExportFails(t *testing.T) {
	e := newEnv(t)
	export := func(w io.Writer) error {
		w.Write(make([]byte, 100)) // a broken header
		return nil
	}
	s := NewService(Deps{Pools: pools{e.pool}, Backup: errArchives{archives{e.fake}, export}, RestoreDir: e.restore})
	to := filepath.Join(t.TempDir(), "out")
	if _, err := s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: "backup:a2", To: to}); err == nil {
		t.Fatal("a truncated stream must fail")
	}
}

func TestNFDAndNFC(t *testing.T) {
	for _, c := range []struct{ nfc, nfd string }{
		{"Müller", "Müller"},
		{"Ångström ščé", "Ångström ščé"},
		{"plain ascii", "plain ascii"},
		{"straße", "straße"}, // ß has no decomposition
	} {
		if got := toNFD(c.nfc); got != c.nfd {
			t.Errorf("toNFD(%q) = %q", c.nfc, got)
		}
		if got := toNFC(c.nfd); got != c.nfc {
			t.Errorf("toNFC(%q) = %q", c.nfd, got)
		}
		if toNFD(c.nfd) != c.nfd || toNFC(c.nfc) != c.nfc {
			t.Errorf("%q: not idempotent", c.nfc)
		}
	}
}

// hungPools never answers before its context ends (a hung Syncthing).
type hungPools struct{}

func (hungPools) BackupPools(ctx context.Context) ([]model.BackupPool, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// Pool lookups have their own bound like the backup's (spec §12p), so a
// hung Syncthing does not stall remote-serve until the client gives up
// (final review minor 9).
func TestPoolLookupsAreBounded(t *testing.T) {
	s := NewService(Deps{Pools: hungPools{}, RestoreDir: t.TempDir()})
	s.poolsTimeout = 20 * time.Millisecond
	for name, call := range map[string]func() error{
		"by name": func() error { _, err := s.pool(context.Background(), "projects"); return err },
		"by id":   func() error { _, err := s.poolByID(context.Background(), "abcd2345abcd2345"); return err },
	} {
		done := make(chan error, 1)
		go func() { done <- call() }()
		select {
		case err := <-done:
			if err == nil {
				t.Fatalf("%s: no error", name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: not bounded", name)
		}
	}
}

// C1: a kept conflict copy listed under its current file comes back as the
// conflict copy (never over the current file), in place and to a target.
func TestRestoreKeptConflictCopy(t *testing.T) {
	const cpy = "a.sync-conflict-20261008-100000-ABCDEFG.txt"
	const id = "local:a.sync-conflict-20261008-100000-ABCDEFG~20261009-110000.txt"
	for _, inPlace := range []bool{true, false} {
		e := newEnv(t)
		write(t, e.pool, ".stversions/a.sync-conflict-20261008-100000-ABCDEFG~20261009-110000.txt", "copy", e.clock.Add(-3*time.Hour))
		v, err := e.s.Versions(context.Background(), model.VersionsRequest{Pool: "projects", Path: "a.txt"})
		if err != nil || !slices.ContainsFunc(v.Files, func(f model.FileVersion) bool { return f.ID == id && f.Name == cpy }) {
			t.Fatalf("versions %+v %v", v.Files, err)
		}
		req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, Version: id, InPlace: inPlace}
		dir := e.pool
		if !inPlace {
			dir = filepath.Join(t.TempDir(), "out")
			req.To = dir
		}
		sum, err := e.s.Restore(context.Background(), req)
		if err != nil || sum.Files != 1 || sum.Replaced != 0 {
			t.Fatalf("in place %v: %+v %v", inPlace, sum, err)
		}
		if read(t, filepath.Join(dir, cpy)) != "copy" {
			t.Fatalf("in place %v: copy not restored under its name", inPlace)
		}
		if inPlace && read(t, filepath.Join(e.pool, "a.txt")) != "v3" {
			t.Fatal("the current file was touched")
		}
		if !inPlace {
			if _, err := os.Stat(filepath.Join(dir, "a.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("restored under the current name")
			}
		}
	}
}

// A kept conflict copy was never the file's state: --at does not pick it.
func TestRestoreAtSkipsKeptConflictCopies(t *testing.T) {
	e := newEnv(t)
	write(t, e.pool, ".stversions/a.sync-conflict-20261008-100000-ABCDEFG~20261009-113000.txt", "copy", e.clock.Add(-80*time.Minute))
	at := e.clock.Add(-75 * time.Minute) // newest by mtime: the copy (-80m); the file's own: v2b (-2h)
	to := filepath.Join(t.TempDir(), "out")
	sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: &at, To: to})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(to, "a.txt")) != "v2b" {
		t.Fatalf("%+v %v", sum, err)
	}
}

// A time typed to the minute is sent as the end of that minute, and shown as it
// was typed.
func TestRestoreShowsTheTimeAsTyped(t *testing.T) {
	e := newEnv(t)
	day := func(d, h, m, s, ns int) *time.Time {
		at := time.Date(2026, 10, d, h, m, s, ns, time.Local)
		return &at
	}
	for _, c := range []struct {
		at   *time.Time
		want string
	}{
		{day(9, 18, 30, 59, 999_999_999), "projects-2026-10-09T18-30-00"},
		{day(9, 18, 30, 59, 0), "projects-2026-10-09T18-30-59"},
	} {
		sum, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: c.at})
		if err != nil || filepath.Base(sum.Target) != c.want {
			t.Errorf("%s: %v", sum.Target, err)
		}
	}
	for at, want := range map[*time.Time]string{day(1, 12, 0, 59, 999_999_999): "before 2026-10-01 12:00", day(1, 12, 0, 59, 0): "before 2026-10-01 12:00:59"} {
		_, err := e.s.Restore(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt"}, At: at})
		if err == nil || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
}

// The code for a state that is gone, also from a hub that asks its own index.
func TestExportOfAStateThatIsGone(t *testing.T) {
	e := newEnv(t)
	err := e.s.ServeExport(context.Background(), pid, "backup:nope", []string{"a.txt"}, io.Discard)
	if model.KindOf(err) != model.KindNotFound || model.CodeOf(err) != model.CodeStateGone {
		t.Fatal(err)
	}
}

// A restore in place that breaks off says what is done already.
func TestRestoreInPlaceBrokenOff(t *testing.T) {
	e := newEnv(t)
	b := &brokenExport{archives: archives{e.fake}, after: 1}
	e.s.d.Backup = b
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"a.txt", "sub"}, Version: "backup:a1", InPlace: true}
	_, err := e.s.Restore(context.Background(), req)
	if err == nil || !strings.HasSuffix(err.Error(), "; 1 file was already restored; run it again to finish") || !errors.Is(err, errCut) {
		t.Fatal(err)
	}
	b.after = 100
	if sum, err := e.s.Restore(context.Background(), req); err != nil || sum.Unchanged != 1 || sum.Files != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	// nothing is done, or it goes elsewhere: nothing to add
	b.after = 0
	e.s.d.Now = func() time.Time { return e.clock.Add(time.Hour) }
	req.Version = "backup:a2"
	if _, err := e.s.Restore(context.Background(), req); err == nil || strings.Contains(err.Error(), "already") {
		t.Fatal(err)
	}
	b.after, req.InPlace = 1, false
	if _, err := e.s.Restore(context.Background(), req); err == nil || strings.Contains(err.Error(), "already") {
		t.Fatal(err)
	}
}

var errCut = model.Errorf(model.KindConflict, "cut")

// brokenExport is a backup whose stream fails after so many files.
type brokenExport struct {
	archives
	after int
}

func (b *brokenExport) Export(ctx context.Context, id, name string, paths []string, w io.Writer) error {
	var buf bytes.Buffer
	if err := b.archives.Export(ctx, id, name, paths, &buf); err != nil {
		return err
	}
	tr, tw := tar.NewReader(&buf), tar.NewWriter(w)
	for files := 0; ; {
		h, err := tr.Next()
		if err == io.EOF {
			return tw.Close()
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if files++; files > b.after {
				return errCut
			}
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if _, err := io.Copy(tw, tr); err != nil {
			return err
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
}
