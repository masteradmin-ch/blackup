package versions

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// execArchives serves the Archives interface from a real borg repo (no
// index: items come from borg list).
type execArchives struct {
	x    *borg.Exec
	repo string
}

func (a execArchives) HasBackup(string) bool { return true }
func (a execArchives) IndexedArchives(string) ([]borg.Archive, error) {
	return a.x.Archives(context.Background(), a.repo)
}
func (a execArchives) IndexedItems(_ string, name string) ([]borg.Item, error) {
	return a.x.Items(context.Background(), a.repo, name)
}
func (a execArchives) Catalogue(id string) (*catalogue.Catalogue, error) {
	return catalogueOf(a, id)
}
func (a execArchives) Export(ctx context.Context, _ string, name string, paths []string, w io.Writer) error {
	return a.x.ExportTar(ctx, a.repo, name, paths, w)
}

// realBorg is the borg of this machine, or the end of the test without one.
func realBorg(t *testing.T) *borg.Exec {
	t.Helper()
	bin, err := exec.LookPath("borg")
	if err != nil {
		t.Skip("borg not installed")
	}
	if v, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(v), "borg 1.4.") {
		t.Skipf("needs borg 1.4.x, found %q", strings.TrimSpace(string(v)))
	}
	base := t.TempDir()
	pass := filepath.Join(base, "pass")
	os.WriteFile(pass, []byte("pw\n"), 0o600)
	return &borg.Exec{Bin: bin, PassFile: pass, BaseDir: filepath.Join(base, "borgbase"), KillDelay: 10 * time.Second}
}

// Real borg pads export-tar after the end marker; restoring single files,
// a folder and the whole archive must all succeed (no broken pipe).
func TestRealBorgRestore(t *testing.T) {
	x := realBorg(t)
	base := t.TempDir()
	pool := filepath.Join(base, "pool")
	if err := os.MkdirAll(filepath.Join(pool, ".stfolder"), 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	write(t, pool, "a.txt", "hello", now)
	write(t, pool, "sub/b.txt", strings.Repeat("x", 100_000), now)
	write(t, pool, "Müller 'q'.txt", "m", now)
	write(t, pool, ".stversions/a~20261009-120000.txt", "old", now)
	ctx := context.Background()
	repo := filepath.Join(base, "repo")
	if err := x.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	name := borg.ArchiveName("projects", now)
	if _, err := x.Create(ctx, repo, name, pool); err != nil {
		t.Fatal(err)
	}
	s := NewService(Deps{Pools: pools{pool}, Backup: execArchives{x, repo}, RestoreDir: filepath.Join(base, "r")})
	for _, paths := range [][]string{{"a.txt"}, {"sub", "Müller 'q'.txt"}, {"."}} {
		to := filepath.Join(t.TempDir(), "out")
		sum, err := s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: paths, Version: "backup:" + name, To: to})
		if err != nil || sum.Files == 0 || len(sum.Skipped) != 0 {
			t.Fatalf("%q: %+v %v", paths, sum, err)
		}
	}
	to := filepath.Join(t.TempDir(), "out")
	sum, err := s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + name, To: to})
	if err != nil || sum.Files != 3 || read(t, filepath.Join(to, "sub/b.txt")) != strings.Repeat("x", 100_000) {
		t.Fatalf("%+v %v", sum, err)
	}
	if _, err := os.Lstat(filepath.Join(to, ".stversions")); err == nil {
		t.Fatal(".stversions restored")
	}
	// The whole seconds that borg gives are the same version, in place and in a
	// copy beside.
	sum, err = s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + name, InPlace: true})
	if err != nil || sum.Files != 0 || sum.Unchanged != 3 {
		t.Fatalf("%+v %v", sum, err)
	}
	sum, err = s.Restore(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"sub"}, Version: "backup:" + name, Beside: true})
	if err != nil || sum.Files != 1 || read(t, filepath.Join(sum.Target, "b.txt")) != strings.Repeat("x", 100_000) {
		t.Fatalf("%+v %v", sum, err)
	}
}

// What borg makes of hard links, and that the preview knows it: one whose
// content is not exported gets it, the others are links to that one.
func TestRealBorgPreview(t *testing.T) {
	x := realBorg(t)
	base := t.TempDir()
	pool := filepath.Join(base, "pool")
	if err := os.MkdirAll(filepath.Join(pool, ".stfolder"), 0o755); err != nil {
		t.Fatal(err)
	}
	changed := time.Date(2026, 10, 1, 10, 0, 0, 123456789, time.UTC)
	write(t, pool, "a/f", "hello", changed)
	write(t, pool, "b/x", "x", changed)
	for _, p := range []string{"b/g", "b/h"} {
		if err := os.Link(filepath.Join(pool, "a/f"), filepath.Join(pool, p)); err != nil {
			t.Fatal(err)
		}
	}
	ctx := context.Background()
	repo := filepath.Join(base, "repo")
	if err := x.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	name := borg.ArchiveName("projects", time.Now())
	if _, err := x.Create(ctx, repo, name, pool); err != nil {
		t.Fatal(err)
	}
	s := NewService(Deps{Pools: pools{pool}, Backup: execArchives{x, repo}, RestoreDir: filepath.Join(base, "r")})
	t.Cleanup(s.Close)
	for _, c := range []struct {
		path    string
		inPlace bool
	}{{".", false}, {"b", false}, {"a", false}, {"b/h", false}, {".", true}, {"b", true}} {
		req := model.RestoreRequest{Pool: "projects", Paths: []string{c.path}, Version: "backup:" + name, InPlace: c.inPlace}
		if !c.inPlace {
			req.To = filepath.Join(t.TempDir(), "out")
		}
		v := preview(t, s, req)
		sum, err := s.Restore(ctx, req)
		if err != nil || v.Back != sum.Files || v.Refused != len(sum.Skipped) || v.Unchanged != sum.Unchanged || v.Bytes != sum.Bytes {
			t.Errorf("%s:\n%+v\n%+v %v", c.path, v, sum, err)
		}
		// Which of the names borg takes for the first is up to it.
		if c.path == "." && (v.Back+v.Unchanged != 2 || v.Refused != 2) {
			t.Errorf("%+v", v)
		}
	}
}

// Borg lists times that went through a float, off by less than a microsecond to
// either side, and packs whole seconds. A file is the same version all the same.
func TestRealBorgTimes(t *testing.T) {
	x := realBorg(t)
	base := t.TempDir()
	pool := filepath.Join(base, "pool")
	if err := os.MkdirAll(filepath.Join(pool, ".stfolder"), 0o755); err != nil {
		t.Fatal(err)
	}
	sec := time.Date(2026, 10, 1, 10, 0, 5, 0, time.UTC)
	times := []int{400, 600, 123456789, 999999400, 999999600}
	for _, ns := range times {
		write(t, pool, fmt.Sprintf("d/%d", ns), "x", sec.Add(time.Duration(ns)))
	}
	ctx := context.Background()
	repo := filepath.Join(base, "repo")
	if err := x.Init(ctx, repo); err != nil {
		t.Fatal(err)
	}
	name := borg.ArchiveName("projects", time.Now())
	if _, err := x.Create(ctx, repo, name, pool); err != nil {
		t.Fatal(err)
	}
	s := NewService(Deps{Pools: pools{pool}, Backup: execArchives{x, repo}, RestoreDir: filepath.Join(base, "r")})
	t.Cleanup(s.Close)
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + name, InPlace: true}
	if v := preview(t, s, req); v.Unchanged != len(times) || v.Changed != 0 || v.Back != 0 {
		t.Errorf("%+v", v)
	}
	if sum, err := s.Restore(ctx, req); err != nil || sum.Unchanged != len(times) || sum.Files != 0 {
		t.Errorf("%+v %v", sum, err)
	}
	for _, ns := range times {
		h, err := s.PathHistory(ctx, model.PathHistoryRequest{Pool: "projects", Path: fmt.Sprintf("d/%d", ns)})
		if err != nil || len(h.Entries) != 1 || !h.Entries[0].Current {
			t.Errorf("%d ns: %+v %v", ns, h.Entries, err)
		}
	}
}
