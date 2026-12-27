package versions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
)

func stashRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root, dir
}

func stashWrite(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

var stashNow = time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)

func TestStashAsUsesTargetName(t *testing.T) {
	root, dir := stashRoot(t)
	src := "d/a.sync-conflict-20261103-120000-ABCDEFG.txt"
	stashWrite(t, dir, src, "copy")
	kept, err := StashAs(root, src, "d/a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := path.Join(".stversions", VersionName("d/a.txt", stashNow)); kept != want {
		t.Fatalf("kept = %q, want %q", kept, want)
	}
	if b, err := os.ReadFile(filepath.Join(dir, kept)); err != nil || string(b) != "copy" {
		t.Fatalf("content = %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, src)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src still there: %v", err)
	}
}

func TestStashAsFindsFreeSecond(t *testing.T) {
	root, dir := stashRoot(t)
	first := path.Join(".stversions", VersionName("a.txt", stashNow))
	stashWrite(t, dir, first, "old")
	stashWrite(t, dir, "c", "new")
	kept, err := StashAs(root, "c", "a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := path.Join(".stversions", VersionName("a.txt", stashNow.Add(time.Second))); kept != want {
		t.Fatalf("kept = %q, want %q", kept, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, first)); string(b) != "old" {
		t.Fatalf("existing version overwritten: %q", b)
	}
}

func setLink(t *testing.T, f func(*os.Root, string, string) error) {
	t.Helper()
	orig := hardLink
	t.Cleanup(func() { hardLink = orig })
	hardLink = f
}

// setNoReplace replaces the atomic move for one test.
func setNoReplace(t *testing.T, f func(*os.Root, string, string) error) {
	t.Helper()
	orig := noReplace
	t.Cleanup(func() { noReplace = orig })
	noReplace = f
}

// noRenameat2 makes the atomic move unsupported, as on some FUSE or network
// file systems, so the fallback runs.
func noRenameat2(t *testing.T) {
	t.Helper()
	setNoReplace(t, func(_ *os.Root, src, dst string) error {
		return fmt.Errorf("move %s to %s: %w", src, dst, fsmove.ErrUnsupported)
	})
}

func noLinks(t *testing.T) {
	t.Helper()
	setLink(t, func(_ *os.Root, oldname, newname string) error {
		return &os.LinkError{Op: "link", Old: oldname, New: newname, Err: syscall.EPERM}
	})
}

func inodeOf(t *testing.T, dir, rel string) (ino, nlink uint64) {
	t.Helper()
	fi, err := os.Lstat(filepath.Join(dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return st.Ino, uint64(st.Nlink)
}

// Both ways of stashing (atomic move, and the fallback with a hard link)
// make the folders first and clean them up on an error.
func TestStashAsCreatesAndCleansDirs(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		root, dir := stashRoot(t)
		src := "x/y/a.sync-conflict-20261103-120000-ABCDEFG.txt"
		stashWrite(t, dir, src, "copy")
		var seen bool
		fail := func(r *os.Root, _, kept string) error {
			_, err := r.Lstat(path.Dir(kept))
			seen = err == nil // the folders exist while moving
			return errors.New("boom")
		}
		if fallback {
			noRenameat2(t)
			setLink(t, fail)
		} else {
			setNoReplace(t, fail)
		}
		if _, err := StashAs(root, src, "x/y/a.txt", stashNow); err == nil {
			t.Fatalf("fallback=%v: want an error", fallback)
		}
		if !seen {
			t.Fatalf("fallback=%v: folders were not created before moving", fallback)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".stversions")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fallback=%v: .stversions left behind: %v", fallback, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, src)); err != nil {
			t.Fatalf("fallback=%v: src moved: %v", fallback, err)
		}
	}
}

func TestStashAsKeepsExistingDirs(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		root, dir := stashRoot(t)
		stashWrite(t, dir, ".stversions/x/keep.txt", "v")
		stashWrite(t, dir, "x/c", "copy")
		boom := func(*os.Root, string, string) error { return errors.New("boom") }
		if fallback {
			noRenameat2(t)
			setLink(t, boom)
		} else {
			setNoReplace(t, boom)
		}
		if _, err := StashAs(root, "x/c", "x/a.txt", stashNow); err == nil {
			t.Fatal("want an error")
		}
		if _, err := os.Lstat(filepath.Join(dir, ".stversions/x/keep.txt")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStashAsWithoutHardLinks(t *testing.T) {
	root, dir := stashRoot(t)
	stashWrite(t, dir, "c", "copy")
	noRenameat2(t)
	noLinks(t)
	kept, err := StashAs(root, "c", "a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, kept)); err != nil || string(b) != "copy" {
		t.Fatalf("content = %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src still there: %v", err)
	}
}

// With renameat2 the file itself moves: no hard link, so no moment with two
// names and no Remove that could hit a newer file.
func TestStashAsMovesAtomically(t *testing.T) {
	root, dir := stashRoot(t)
	stashWrite(t, dir, "d/c", "copy")
	ino, _ := inodeOf(t, dir, "d/c")
	setLink(t, func(*os.Root, string, string) error {
		t.Error("hard link used although renameat2 works")
		return errors.New("no")
	})
	kept, err := StashAs(root, "d/c", "d/a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := path.Join(".stversions", VersionName("d/a.txt", stashNow)); kept != want {
		t.Fatalf("kept = %q, want %q", kept, want)
	}
	if got, n := inodeOf(t, dir, kept); got != ino || n != 1 {
		t.Fatalf("version inode %d nlink %d, want %d with one link", got, n, ino)
	}
	if _, err := os.Lstat(filepath.Join(dir, "d/c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src still there: %v", err)
	}
}

// A taken name (EEXIST from renameat2) moves on to the next second and
// leaves the existing version alone.
func TestStashAsTakenSecondMovesOn(t *testing.T) {
	root, dir := stashRoot(t)
	first := path.Join(".stversions", VersionName("a.txt", stashNow))
	stashWrite(t, dir, first, "old")
	stashWrite(t, dir, "c", "new")
	var tries []string
	setNoReplace(t, func(r *os.Root, src, dst string) error {
		tries = append(tries, dst)
		return fsmove.NoReplace(r, src, dst)
	})
	setLink(t, func(*os.Root, string, string) error {
		t.Error("hard link used although renameat2 works")
		return errors.New("no")
	})
	kept, err := StashAs(root, "c", "a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	second := path.Join(".stversions", VersionName("a.txt", stashNow.Add(time.Second)))
	if kept != second || len(tries) != 2 || tries[0] != first {
		t.Fatalf("kept %q after %v", kept, tries)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, first)); string(b) != "old" {
		t.Fatalf("existing version overwritten: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, second)); string(b) != "new" {
		t.Fatalf("version = %q", b)
	}
}

// Without renameat2 support StashAs behaves as before: hard link, then
// Remove of src, still skipping taken names.
func TestStashAsUnsupportedFallsBack(t *testing.T) {
	root, dir := stashRoot(t)
	first := path.Join(".stversions", VersionName("a.txt", stashNow))
	stashWrite(t, dir, first, "old")
	stashWrite(t, dir, "c", "new")
	noRenameat2(t)
	links := 0
	setLink(t, func(r *os.Root, o, n string) error {
		links++
		return r.Link(o, n)
	})
	kept, err := StashAs(root, "c", "a.txt", stashNow)
	if err != nil {
		t.Fatal(err)
	}
	if want := path.Join(".stversions", VersionName("a.txt", stashNow.Add(time.Second))); kept != want || links != 2 {
		t.Fatalf("kept %q after %d links", kept, links)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, kept)); string(b) != "new" {
		t.Fatalf("version = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, first)); string(b) != "old" {
		t.Fatalf("existing version overwritten: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(dir, "c")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("src still there: %v", err)
	}
}

// Fallback path: when src cannot be removed after the hard link, the extra
// version goes again, src stays and no folder made here remains.
func TestStashAsRemoveFailsAfterLink(t *testing.T) {
	root, dir := stashRoot(t)
	stashWrite(t, dir, "ro/c", "copy")
	noRenameat2(t)
	if err := os.Chmod(filepath.Join(dir, "ro"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(dir, "ro"), 0o755) })
	if err := os.WriteFile(filepath.Join(dir, "ro/probe"), nil, 0o644); err == nil {
		t.Skip("running with privileges that ignore permissions")
	}
	if _, err := StashAs(root, "ro/c", "a.txt", stashNow); err == nil {
		t.Fatal("want an error")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "ro/c")); err != nil || string(b) != "copy" {
		t.Fatalf("src = %q %v", b, err)
	}
	if _, n := inodeOf(t, dir, "ro/c"); n != 1 {
		t.Fatalf("src still has %d links", n)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".stversions")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf(".stversions left behind: %v", err)
	}
}

func TestStashAsMissingSrc(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		root, dir := stashRoot(t)
		if fallback {
			noRenameat2(t)
		}
		if _, err := StashAs(root, "d/none", "d/none", stashNow); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("fallback=%v: err = %v", fallback, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, ".stversions")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fallback=%v: .stversions left behind: %v", fallback, err)
		}
	}
}

// renameIfFree moves only onto a free name, atomically where renameat2
// works and with Lstat + Rename where it does not.
func TestRenameIfFreeNoReplace(t *testing.T) {
	testRenameIfFree(t, false)
}

func TestRenameIfFreeUnsupportedFallsBack(t *testing.T) {
	testRenameIfFree(t, true)
}

func testRenameIfFree(t *testing.T, fallback bool) {
	t.Helper()
	root, dir := stashRoot(t)
	stashWrite(t, dir, "a.txt", "cur")
	stashWrite(t, dir, "taken", "v")
	calls := 0
	setNoReplace(t, func(r *os.Root, src, dst string) error {
		calls++
		if fallback {
			return fmt.Errorf("move: %w", fsmove.ErrUnsupported)
		}
		return fsmove.NoReplace(r, src, dst)
	})
	moved, err := renameIfFree(root, "a.txt", "taken")
	if err != nil || moved {
		t.Fatalf("taken: moved=%v err=%v", moved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "taken")); string(b) != "v" {
		t.Fatalf("taken replaced: %q", b)
	}
	moved, err = renameIfFree(root, "a.txt", "free")
	if err != nil || !moved {
		t.Fatalf("free: moved=%v err=%v", moved, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "free")); string(b) != "cur" {
		t.Fatalf("free = %q", b)
	}
	if _, err := os.Lstat(filepath.Join(dir, "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a.txt still there: %v", err)
	}
	if calls != 2 {
		t.Fatalf("renameat2 tried %d times", calls)
	}
	// Other errors are passed on, not taken for "taken".
	setNoReplace(t, func(*os.Root, string, string) error { return syscall.EIO })
	if moved, err := renameIfFree(root, "free", "x"); !errors.Is(err, syscall.EIO) || moved {
		t.Fatalf("EIO: moved=%v err=%v", moved, err)
	}
}
