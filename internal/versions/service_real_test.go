package versions

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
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
func (a execArchives) Export(ctx context.Context, _ string, name string, paths []string, w io.Writer) error {
	return a.x.ExportTar(ctx, a.repo, name, paths, w)
}

// Real borg pads export-tar after the end marker; restoring single files,
// a folder and the whole archive must all succeed (no broken pipe).
func TestRealBorgRestore(t *testing.T) {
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
	x := &borg.Exec{Bin: bin, PassFile: pass, BaseDir: filepath.Join(base, "borgbase"), KillDelay: 10 * time.Second}
	pool := filepath.Join(base, "pool")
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
}
