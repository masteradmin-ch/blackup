package fsmove

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func newUnnamed(t *testing.T, root *os.Root, dir, content string) *os.File {
	t.Helper()
	f, err := Unnamed(root, dir, 0o640)
	if errors.Is(err, unix.EOPNOTSUPP) {
		t.Skip(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestUnnamed(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "sub/taken", "old")
	if err := os.Symlink("nowhere", filepath.Join(dir, "sub/dangling")); err != nil {
		t.Fatal(err)
	}
	f := newUnnamed(t, root, "sub", "new")
	at := time.Date(2020, 1, 2, 3, 4, 5, 6789, time.UTC)
	if err := SetTime(f, at); err != nil {
		t.Fatal(err)
	}
	if es, _ := os.ReadDir(filepath.Join(dir, "sub")); len(es) != 2 {
		t.Fatalf("it has a name: %v", es)
	}
	for _, dst := range []string{"sub/taken", "sub/dangling", "sub"} {
		if err := Name(f, root, dst); !errors.Is(err, fs.ErrExist) {
			t.Errorf("%s: %v", dst, err)
		}
	}
	if err := Name(f, root, "gone/x"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("no folder: %v", err)
	}
	for _, dst := range []string{"", ".", "../x", "/x"} {
		if err := Name(f, root, dst); err == nil {
			t.Errorf("%q was taken", dst)
		}
	}
	if err := Name(f, root, "new"); err != nil { // also in another folder
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "new"))
	if err != nil || !fi.ModTime().Equal(at) || fi.Mode() != 0o640 || fi.Size() != 3 {
		t.Fatalf("%v %v", fi, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "sub/taken")); string(b) != "old" {
		t.Fatalf("replaced: %q", b)
	}
}

func TestUnnamedStaysInside(t *testing.T) {
	root, dir := newRoot(t)
	out := t.TempDir()
	if err := os.Symlink(out, filepath.Join(dir, "out")); err != nil {
		t.Fatal(err)
	}
	if f, err := Unnamed(root, "out", 0o600); err == nil {
		f.Close()
		t.Error("made outside")
	}
	f := newUnnamed(t, root, ".", "x")
	if err := Name(f, root, "out/x"); err == nil {
		t.Error("named outside")
	}
}

// What the caller can write in another way after.
func TestNameNotSupported(t *testing.T) {
	t.Cleanup(func() { linkat = unix.Linkat })
	root, _ := newRoot(t)
	f := newUnnamed(t, root, ".", "x")
	for errno, unsupported := range map[unix.Errno]bool{unix.EPERM: true, unix.EXDEV: true, unix.EOPNOTSUPP: true, unix.ENOSYS: true, unix.ENOSPC: false, unix.ENOENT: false} {
		linkat = func(int, string, int, string, int) error { return errno }
		if err := Name(f, root, "x"); !errors.Is(err, errno) || errors.Is(err, ErrNoUnnamed) != unsupported {
			t.Errorf("%v: %v", errno, err)
		}
	}
}
