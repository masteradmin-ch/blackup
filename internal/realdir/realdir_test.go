package realdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func newRoot(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return dir, root
}

func TestOpen(t *testing.T) {
	dir, root := newRoot(t)
	if err := os.MkdirAll(filepath.Join(dir, "a/b"), 0o755); err != nil {
		t.Fatal(err)
	}
	isAt := func(at *os.Root, rel string) {
		t.Helper()
		defer at.Close()
		got, err := at.Stat(".")
		if err != nil {
			t.Fatal(err)
		}
		if want, err := os.Stat(filepath.Join(dir, rel)); err != nil || !os.SameFile(got, want) {
			t.Fatalf("not %s (%v)", rel, err)
		}
	}
	for _, m := range []Missing{Fail, Last, Make} {
		for _, rel := range []string{".", "a", "a/b"} {
			at, made, err := Open(root, rel, m, 0o755)
			if err != nil || len(made) != 0 {
				t.Fatal(made, err)
			}
			isAt(at, rel)
		}
	}
	if _, _, err := Open(root, "a/x/y", Fail, 0); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	at, _, err := Open(root, "a/x/y", Last, 0)
	if err != nil {
		t.Fatal(err)
	}
	isAt(at, "a")
	at, made, err := Open(root, "a/x/y", Make, 0o700)
	if err != nil || !slices.Equal(made, []string{"a/x/y", "a/x"}) {
		t.Fatal(made, err)
	}
	isAt(at, "a/x/y")
	if fi, err := os.Stat(filepath.Join(dir, "a/x")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatal(fi, err)
	}
	Remove(root, made)
	if _, err := os.Stat(filepath.Join(dir, "a/x")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestOpenThroughRealFoldersOnly(t *testing.T) {
	dir, root := newRoot(t)
	if err := os.MkdirAll(filepath.Join(dir, "a/b"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", filepath.Join(dir, "a/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a/file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"a/link", "a/file"} {
		for _, m := range []Missing{Fail, Last, Make} {
			_, _, err := Open(root, p+"/c", m, 0o755)
			var pe *fs.PathError
			if !errors.Is(err, ErrNoFolder) || !errors.As(err, &pe) || pe.Path != p {
				t.Errorf("%s: %v", p, err)
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "a/b")); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
