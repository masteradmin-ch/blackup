//go:build linux

package fsmove

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

func newRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir
}

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func missing(t *testing.T, dir, rel string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(dir, rel)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s should not exist: %v", rel, err)
	}
}

func inode(t *testing.T, dir, rel string) (ino, nlink uint64) {
	t.Helper()
	fi, err := os.Lstat(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return st.Ino, uint64(st.Nlink)
}

func setRenameat2(t *testing.T, f func(int, string, int, string, uint) error) {
	t.Helper()
	orig := renameat2
	t.Cleanup(func() { renameat2 = orig })
	renameat2 = f
}

func TestNoReplaceMoves(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "a/src", "data")
	if err := os.MkdirAll(filepath.Join(dir, "b/c"), 0o755); err != nil {
		t.Fatal(err)
	}
	ino, _ := inode(t, dir, "a/src")
	for _, mv := range [][2]string{{"a/src", "b/c/dst"}, {"b/c/dst", "top"}, {"top", "a/back"}} {
		if err := NoReplace(root, mv[0], mv[1]); err != nil {
			t.Fatalf("%s -> %s: %v", mv[0], mv[1], err)
		}
		missing(t, dir, mv[0])
		if got := read(t, dir, mv[1]); got != "data" {
			t.Fatalf("%s = %q", mv[1], got)
		}
		if got, n := inode(t, dir, mv[1]); got != ino || n != 1 {
			t.Fatalf("%s: inode %d nlink %d, want the moved file %d with one link", mv[1], got, n, ino)
		}
	}
}

func TestNoReplaceTo(t *testing.T) {
	from, src := newRoot(t)
	to, dst := newRoot(t)
	write(t, src, "a/f", "data")
	write(t, dst, "a/taken", "other")
	if err := NoReplaceTo(from, "a/f", to, "a/taken"); !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	if err := NoReplaceTo(from, "a/f", to, "a/g"); err != nil {
		t.Fatal(err)
	}
	missing(t, src, "a/f")
	if read(t, dst, "a/g") != "data" || read(t, dst, "a/taken") != "other" {
		t.Fatal("content")
	}
}

func TestNoReplaceTargetExists(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "d/src", "src")
	write(t, dir, "d/dst", "dst")
	if err := os.Symlink("nowhere", filepath.Join(dir, "d/link")); err != nil {
		t.Fatal(err)
	}
	for _, dst := range []string{"d/dst", "d/link"} {
		err := NoReplace(root, "d/src", dst)
		if !errors.Is(err, fs.ErrExist) {
			t.Fatalf("%s: err = %v, want fs.ErrExist", dst, err)
		}
		if errors.Is(err, ErrUnsupported) {
			t.Fatalf("%s: taken target reported as unsupported: %v", dst, err)
		}
	}
	if read(t, dir, "d/src") != "src" || read(t, dir, "d/dst") != "dst" {
		t.Fatal("files changed")
	}
	if l, err := os.Readlink(filepath.Join(dir, "d/link")); err != nil || l != "nowhere" {
		t.Fatalf("dangling link changed: %q %v", l, err)
	}
	missing(t, dir, "d/nowhere")
}

func TestNoReplaceUnsupported(t *testing.T) {
	for _, errno := range []syscall.Errno{unix.EINVAL, unix.ENOSYS, unix.EOPNOTSUPP} {
		root, dir := newRoot(t)
		write(t, dir, "src", "src")
		setRenameat2(t, func(int, string, int, string, uint) error { return errno })
		err := NoReplace(root, "src", "dst")
		if !errors.Is(err, ErrUnsupported) {
			t.Fatalf("%v: err = %v, want ErrUnsupported", errno, err)
		}
		if errors.Is(err, fs.ErrExist) {
			t.Fatalf("%v: reported as taken", errno)
		}
		if read(t, dir, "src") != "src" {
			t.Fatal("src changed")
		}
		missing(t, dir, "dst")
	}
}

// Other errors keep their errno and name the move.
func TestNoReplaceOtherError(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "src", "src")
	setRenameat2(t, func(int, string, int, string, uint) error { return unix.EIO })
	err := NoReplace(root, "src", "dst")
	var pe *fs.PathError
	if !errors.As(err, &pe) || !errors.Is(err, unix.EIO) || errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %#v", err)
	}
	// A missing src is ENOENT from the kernel.
	setRenameat2(t, unix.Renameat2)
	if err := NoReplace(root, "nothing", "dst"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing src: %v", err)
	}
	missing(t, dir, "dst")
}

// The flag and the final names reach renameat2 unchanged; the folders are
// passed as fds.
func TestNoReplacePassesNamesAndFlag(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "a/b/src", "src")
	var gotOld, gotNew string
	var gotFlags uint
	setRenameat2(t, func(oldfd int, oldpath string, newfd int, newpath string, flags uint) error {
		gotOld, gotNew, gotFlags = oldpath, newpath, flags
		if oldfd < 0 || newfd < 0 {
			t.Errorf("fds %d %d", oldfd, newfd)
		}
		return unix.Renameat2(oldfd, oldpath, newfd, newpath, flags)
	})
	if err := NoReplace(root, "a/b/src", "dst"); err != nil {
		t.Fatal(err)
	}
	if gotOld != "src" || gotNew != "dst" || gotFlags != unix.RENAME_NOREPLACE {
		t.Fatalf("renameat2(%q, %q, %#x)", gotOld, gotNew, gotFlags)
	}
	if read(t, dir, "dst") != "src" {
		t.Fatal("not moved")
	}
}

func TestNoReplaceFollowsInPoolSymlinkParent(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "a/src", "data")
	if err := os.Symlink("a", filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if err := NoReplace(root, "b/src", "b/dst"); err != nil {
		t.Fatal(err)
	}
	missing(t, dir, "a/src")
	if read(t, dir, "a/dst") != "data" {
		t.Fatal("not moved through the link")
	}
	// The same goes for os.Root itself.
	if err := root.Rename("b/dst", "b/again"); err != nil {
		t.Fatalf("os.Root differs: %v", err)
	}
}

func TestNoReplaceRefusesEscape(t *testing.T) {
	outside := t.TempDir()
	write(t, outside, "f", "outside")
	root, dir := newRoot(t)
	write(t, dir, "in", "inside")
	for _, l := range []struct{ name, target string }{
		{"out", outside},
		{"rel", "../" + filepath.Base(outside)},
	} {
		if err := os.Symlink(l.target, filepath.Join(dir, l.name)); err != nil {
			t.Fatal(err)
		}
		for _, mv := range [][2]string{{l.name + "/f", "moved"}, {"in", l.name + "/g"}} {
			if err := NoReplace(root, mv[0], mv[1]); err == nil {
				t.Fatalf("%s -> %s escaped the root", mv[0], mv[1])
			}
			if _, err := root.Lstat(mv[0]); mv[0] == "in" && err != nil {
				t.Fatalf("in moved: %v", err)
			}
		}
		for _, mv := range [][2]string{{"../x", "y"}, {"in", "../y"}} {
			if err := NoReplace(root, mv[0], mv[1]); err == nil {
				t.Fatalf("%s -> %s escaped the root", mv[0], mv[1])
			}
		}
	}
	if read(t, outside, "f") != "outside" || read(t, dir, "in") != "inside" {
		t.Fatal("files changed")
	}
	missing(t, dir, "moved")
	missing(t, outside, "g")
	missing(t, filepath.Dir(dir), "y")
}

func TestNoReplaceFinalSymlinkNotFollowed(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "target", "data")
	if err := os.Symlink("target", filepath.Join(dir, "l")); err != nil {
		t.Fatal(err)
	}
	if err := NoReplace(root, "l", "m"); err != nil {
		t.Fatal(err)
	}
	missing(t, dir, "l")
	if l, err := os.Readlink(filepath.Join(dir, "m")); err != nil || l != "target" {
		t.Fatalf("m = %q %v, want the link itself", l, err)
	}
	if read(t, dir, "target") != "data" {
		t.Fatal("target changed")
	}
}

func TestNoReplaceBadNames(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "d/src", "src")
	called := false
	setRenameat2(t, func(int, string, int, string, uint) error { called = true; return nil })
	for _, mv := range [][2]string{
		{"", "x"}, {".", "x"}, {"..", "x"}, {"d/..", "x"}, {"d/src/", "x"}, {"/d/src", "x"},
		{"d/src", ""}, {"d/src", "."}, {"d/src", ".."}, {"d/src", "d/."}, {"d/src", "x/"}, {"d/src", "/x"},
		{"d//src", "x"}, {"./d/src", "x"},
	} {
		if err := NoReplace(root, mv[0], mv[1]); err == nil {
			t.Errorf("%q -> %q accepted", mv[0], mv[1])
		}
	}
	if called {
		t.Fatal("renameat2 called for a bad name")
	}
}

func TestNoReplaceParentNotADirectory(t *testing.T) {
	root, dir := newRoot(t)
	write(t, dir, "file", "f")
	write(t, dir, "src", "s")
	for _, mv := range [][2]string{{"file/x", "y"}, {"src", "file/y"}, {"src", "none/y"}} {
		if err := NoReplace(root, mv[0], mv[1]); err == nil {
			t.Fatalf("%s -> %s accepted", mv[0], mv[1])
		}
	}
	if read(t, dir, "src") != "s" || read(t, dir, "file") != "f" {
		t.Fatal("files changed")
	}
}
