package aside

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/realdir"
)

const set = "20261231-115229"

func always() bool { return true }

func newPool(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		root.Close()
		// t.TempDir cannot delete what is in a folder without write permission
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	return dir, root
}

func write(t *testing.T, dir string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		p := filepath.Join(dir, rel)
		mkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, []byte("content of "+rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func mkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, p string) {
	t.Helper()
	mkdir(t, filepath.Dir(p))
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func chmod(t *testing.T, p string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func noRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root may write everywhere")
	}
}

// tree is everything below dir: path to mode and content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		content := ""
		switch {
		case fi.Mode().IsRegular():
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			content = string(b)
		case fi.Mode()&fs.ModeSymlink != 0:
			if content, err = os.Readlink(p); err != nil {
				return err
			}
		}
		rel, err := filepath.Rel(dir, p)
		out[rel] = fi.Mode().String() + " " + content
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustStay(t *testing.T, dir string, root *os.Root, rel string) {
	t.Helper()
	before := tree(t, dir)
	if err := Move(root, set, rel); !errors.Is(err, ErrStays) {
		t.Errorf("%q: %v", rel, err)
	}
	if after := tree(t, dir); !reflect.DeepEqual(before, after) {
		t.Errorf("%q changed something:\nbefore %q\nafter  %q", rel, before, after)
	}
}

func TestMove(t *testing.T) {
	t.Run("as a whole", func(t *testing.T) {
		for _, rel := range []string{"file.log", "folder", "link", "linked folder", "a/b/c/deep.log", "a/b/folder", "empty", "d/a\nb", "d/\xff\xfe.log", "d/ä 'q'"} {
			dir, root := newPool(t)
			outside := t.TempDir()
			write(t, outside, "x")
			src := filepath.Join(dir, rel)
			switch path.Base(rel) {
			case "folder":
				write(t, dir, rel+"/x.log", rel+"/sub/y.log")
				mkdir(t, filepath.Join(src, "empty"))
				symlink(t, outside, filepath.Join(src, "out"))
			case "link":
				symlink(t, "nowhere", src)
			case "linked folder":
				symlink(t, outside, src)
			case "empty":
				mkdir(t, src)
			default:
				write(t, dir, rel)
			}
			write(t, dir, "a/stays", "d/stays")
			before := tree(t, filepath.Dir(src))
			if err := Move(root, set, rel); err != nil {
				t.Errorf("%q: %v", rel, err)
				continue
			}
			if _, err := os.Lstat(src); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%q is still there: %v", rel, err)
			}
			after := tree(t, filepath.Join(dir, Dir, set, path.Dir(rel)))
			for p, want := range before {
				if (p == path.Base(rel) || strings.HasPrefix(p, path.Base(rel)+"/")) && after[p] != want {
					t.Errorf("%q: %q is %q, want %q", rel, p, after[p], want)
				}
			}
			if len(tree(t, outside)) != 2 {
				t.Errorf("%q: a link was followed", rel)
			}
		}
	})
	t.Run("several in one set", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "d/a", "d/sub/b", "d/sub/c")
		for _, rel := range []string{"d/a", "d/sub/b", "d/sub/c"} {
			if err := Move(root, set, rel); err != nil {
				t.Fatal(err)
			}
		}
		if n := len(tree(t, filepath.Join(dir, Dir, set))); n != 6 {
			t.Fatalf("%d entries", n)
		}
	})
	t.Run("others cannot look into it", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "private/a")
		if err := Move(root, set, "private/a"); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(filepath.Join(dir, Dir)); err != nil || fi.Mode().Perm() != 0o700 {
			t.Fatalf("%v %v", fi, err)
		}
	})
	t.Run("never over something", func(t *testing.T) {
		dir, root := newPool(t)
		aside := path.Join(Dir, set)
		write(t, dir, "file", aside+"/file", "folder/a", "folder/v~20261231-115229.txt", "over a file/a", aside+"/over a file", "over a link", "parent/a", aside+"/parent")
		mkdir(t, filepath.Join(dir, aside, "folder"))
		symlink(t, "nowhere", filepath.Join(dir, aside, "over a link"))
		for _, rel := range []string{"file", "folder", "over a file", "over a link", "parent/a"} {
			mustStay(t, dir, root, rel)
		}
	})
	t.Run("not a path or a set", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "a", ".stversions/v")
		for _, rel := range []string{"", ".", "..", "../a", "/a", "./a", "a/", "x/../a", ".stversions", ".stversions/v", "missing", "missing/a", "a/b"} {
			mustStay(t, dir, root, rel)
		}
		before := tree(t, dir)
		for _, s := range []string{"", ".", "..", "x", "../" + set, set + "/x", set + ",5", "20261399-115229"} {
			if err := Move(root, s, "a"); !errors.Is(err, ErrStays) {
				t.Errorf("set %q: %v", s, err)
			}
		}
		if !reflect.DeepEqual(before, tree(t, dir)) {
			t.Error("something changed")
		}
	})
	t.Run("the way there is a link or a file", func(t *testing.T) {
		for _, p := range []string{".stversions", Dir, Dir + "/" + set, Dir + "/" + set + "/d"} {
			dir, root := newPool(t)
			write(t, dir, "d/a")
			mkdir(t, filepath.Join(dir, "elsewhere"))
			symlink(t, filepath.Join(dir, "elsewhere"), filepath.Join(dir, p))
			mustStay(t, dir, root, "d/a")
			os.Remove(filepath.Join(dir, p))
			symlink(t, strings.Repeat("../", strings.Count(p, "/"))+"elsewhere", filepath.Join(dir, p))
			mustStay(t, dir, root, "d/a")
			os.Remove(filepath.Join(dir, p))
			write(t, dir, p)
			mustStay(t, dir, root, "d/a")
		}
	})
	t.Run("behind a link", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "real/a")
		symlink(t, "real", filepath.Join(dir, "link"))
		mustStay(t, dir, root, "link/a")
	})
}

func TestMoveWithoutPermission(t *testing.T) {
	noRoot(t)
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"the folder itself":   func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "p/d"), 0o555) },
		"the folder it is in": func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "p"), 0o555) },
		"a folder in it":      func(t *testing.T, dir string) { chmod(t, filepath.Join(dir, "p/d/sub"), 0o555) },
		"no set can be made": func(t *testing.T, dir string) {
			mkdir(t, filepath.Join(dir, ".stversions"))
			chmod(t, filepath.Join(dir, ".stversions"), 0o555)
		},
		"no .stversions possible": func(t *testing.T, dir string) { chmod(t, dir, 0o555) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, root := newPool(t)
			write(t, dir, "p/d/a~20261231-115229.txt", "p/d/sub/b~20261231-115229.txt", "p/d/z/c~20261231-115229.txt")
			prepare(t, dir)
			mustStay(t, dir, root, "p/d")
		})
	}
	// What cannot be read cannot be checked either.
	t.Run("unreadable", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "d/a~20261231-115229.txt", "d/sub/b")
		sub := filepath.Join(dir, "d/sub")
		chmod(t, sub, 0)
		if err := Move(root, set, "d"); !errors.Is(err, ErrStays) {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(sub); err != nil || fi.Mode().Perm() != 0 {
			t.Fatalf("%v %v", fi, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "d/a~20261231-115229.txt")); err != nil {
			t.Fatal(err)
		}
	})
}

// failingMove lets the renames fail for which fail says so.
func failingMove(t *testing.T, fail func(src, dst string) error) {
	t.Helper()
	t.Cleanup(func() { move = fsmove.NoReplaceTo })
	move = func(from *os.Root, src string, to *os.Root, dst string) error {
		if err := fail(src, dst); err != nil {
			return err
		}
		return fsmove.NoReplaceTo(from, src, to, dst)
	}
}

func TestMoveFailsInTheMiddle(t *testing.T) {
	files := []string{"d/a~20261231-115229.txt", "d/sub/b~20261231-115229.txt", "d/sub/c~20261231-115229"}
	for name, fail := range map[string]func(src, dst string) error{
		"another file system": func(src, _ string) error {
			if src == "d" {
				return syscall.EXDEV
			}
			return nil
		},
		"rename without replacing not supported": func(src, _ string) error {
			if src == "d" {
				return fsmove.ErrUnsupported
			}
			return nil
		},
		"one of the new names": func(src, _ string) error {
			if src == "c~20261231-115229" {
				return syscall.EIO
			}
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir, root := newPool(t)
			write(t, dir, files...)
			failingMove(t, fail)
			mustStay(t, dir, root, "d")
		})
	}
	t.Run("a new name is taken", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, append(files, "d/sub/b~20261231-115229.txt.kept")...)
		mustStay(t, dir, root, "d")
	})
	t.Run("undoing fails too", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, files...)
		failingMove(t, func(src, _ string) error {
			if src == "d" || src == "b~20261231-115229.txt.kept" {
				return syscall.EIO
			}
			return nil
		})
		err := Move(root, set, "d")
		if err == nil || errors.Is(err, ErrStays) || !strings.Contains(err.Error(), `"d/sub/b~20261231-115229.txt.kept"`) {
			t.Fatalf("the error must name what kept its new name: %v", err)
		}
		got := tree(t, dir)
		for _, p := range []string{files[0], files[1] + ".kept", files[2]} { // the others are undone all the same
			if _, ok := got[p]; !ok {
				t.Errorf("%s is missing: %q", p, got)
			}
		}
	})
}

// A file system mounted below would be moved with the folder, and later emptied.
func TestOtherFileSystemStays(t *testing.T) {
	t.Cleanup(func() { sameMount = realdir.SameMount })
	dir, root := newPool(t)
	write(t, dir, "d/a~20261231-115229.txt", "d/mounted/b", Dir+"/20260101-000000/mounted/c")
	sameMount = func(_ *os.Root, name string, _ *os.Root) (bool, error) { return name != "mounted", nil }
	mustStay(t, dir, root, "d")
	mustStay(t, dir, root, "d/mounted")
	at := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	if removed, err := Sweep(root, at, time.Hour, always); err == nil || len(removed) != 0 {
		t.Fatalf("%q %v", removed, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, Dir, "20260101-000000/mounted/c")); err != nil {
		t.Fatal(err)
	}
}

func TestMoveKeepsVersionLookalikes(t *testing.T) {
	for name, want := range map[string]string{
		"a~20261231-115229.txt":      "a~20261231-115229.txt.kept",
		"a~1.txt":                    "a~1.txt",
		"a.txt~":                     "a.txt~",
		"a~20261231-115229.tar.gz":   "a~20261231-115229.tar.gz",
		"a~20261231-115229,5.txt":    "a~20261231-115229,5.txt.kept", // Go reads this as a time, too
		"a~20261231-115229\n.t\nxt":  "a~20261231-115229\n.t\nxt",
		"a\n~20261231-115229.t\nxt":  "a\n~20261231-115229.t\nxt.kept",
		"\xff~20261231-115229.\xfe":  "\xff~20261231-115229.\xfe.kept",
		"noext~20261231-115229":      "noext~20261231-115229.kept.kept", // with one it would look like a version called noext.kept
		"a.txt~20261231-115229":      "a.txt~20261231-115229.kept.kept",
		"a~20261231-115229.txt.kept": "a~20261231-115229.txt.kept",
	} {
		dir, root := newPool(t)
		write(t, dir, name, "d/sub/"+name)
		symlink(t, "nowhere", filepath.Join(dir, "l", name))
		for _, rel := range []string{name, "d", "l"} {
			if err := Move(root, set, rel); err != nil {
				t.Errorf("%q: %v", name, err)
			}
		}
		got := tree(t, filepath.Join(dir, Dir, set))
		for _, p := range []string{want, "d/sub/" + want, "l/" + want} {
			if _, ok := got[p]; !ok || len(got) != 7 {
				t.Errorf("%q: %q is missing in %q", name, p, got)
			}
		}
	}

	// Syncthing looks for the time in the whole path.
	t.Run("in the name of a folder", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "x~20261231-115229.d/sub/Makefile", "x~20261231-115229.d/a.txt", "y~20261231-115229.d/Makefile")
		for _, rel := range []string{"x~20261231-115229.d", "y~20261231-115229.d/Makefile"} {
			if err := Move(root, set, rel); err != nil {
				t.Fatal(err)
			}
		}
		got := tree(t, filepath.Join(dir, Dir, set))
		for _, p := range []string{"x~20261231-115229.d/sub/Makefile.kept", "x~20261231-115229.d/a.txt", "y~20261231-115229.d/Makefile.kept"} {
			if _, ok := got[p]; !ok {
				t.Errorf("%s is missing: %q", p, got)
			}
		}
	})
}

// The rule of Syncthing itself (lib/versioner: extractTag and staggered.toRemove
// in v2.1.3), over names put together from everything that matters to it.
func TestSafeFromSyncthing(t *testing.T) {
	tagExp := regexp.MustCompile(`.*~([^~.]+)(?:\.[^.]+)?$`)
	deletes := func(rel string) bool {
		m := tagExp.FindStringSubmatch(rel)
		if len(m) != 2 {
			return false
		}
		_, err := time.ParseInLocation("20060102-150405", m[1], time.Local)
		return err == nil
	}
	parts := []string{"", "a", "~", ".", "/b", "\n", "\xff", ",5", "~20261231-115229", ".kept"}
	n := 0
	for _, a := range parts {
		for _, b := range parts {
			for _, c := range parts {
				for _, d := range parts {
					rel := "x" + a + b + c + d
					if deletes(rel) {
						n++
					}
					if safe := safePath(rel); deletes(safe) || path.Dir(safe) != path.Dir(rel) {
						t.Fatalf("%q becomes %q", rel, safe)
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no name was one of a version")
	}
}

func TestSets(t *testing.T) {
	dir, root := newPool(t)
	mustBeEmpty := func() {
		t.Helper()
		if sets, err := Sets(root); err != nil || sets == nil || len(sets) != 0 {
			t.Fatalf("%#v %v", sets, err)
		}
		if removed, err := Sweep(root, time.Now(), time.Hour, always); err != nil || removed == nil || len(removed) != 0 {
			t.Fatalf("%#v %v", removed, err)
		}
	}
	mustBeEmpty()
	for _, p := range []string{".stversions", Dir} { // a link to sets, and a file
		mkdir(t, filepath.Join(dir, "elsewhere", ".blackup-ignored", set))
		mkdir(t, filepath.Join(dir, "elsewhere", set))
		symlink(t, filepath.Join(dir, "elsewhere"), filepath.Join(dir, p))
		mustBeEmpty()
		os.Remove(filepath.Join(dir, p))
		write(t, dir, p)
		mustBeEmpty()
		os.Remove(filepath.Join(dir, p))
	}

	local := time.Local
	t.Cleanup(func() { time.Local = local })
	time.Local = time.FixedZone("test", 5*3600)
	for _, name := range []string{"20261230-000000", set, "20260101-235959", "notes", "20261399-000000", set + "x", set + ",5", "2026123-1152290"} {
		mkdir(t, filepath.Join(dir, Dir, name))
	}
	write(t, dir, Dir+"/20261231-000000")
	symlink(t, set, filepath.Join(dir, Dir, "20261231-000001"))
	want := []Set{
		{set, time.Date(2026, 12, 31, 11, 52, 29, 0, time.UTC)},
		{"20261230-000000", time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)},
		{"20260101-235959", time.Date(2026, 1, 1, 23, 59, 59, 0, time.UTC)},
	}
	if sets, err := Sets(root); err != nil || !reflect.DeepEqual(sets, want) {
		t.Fatalf("%v %v", sets, err)
	}
}

func TestSweep(t *testing.T) {
	const week = 7 * 24 * time.Hour
	at := time.Date(2026, 12, 31, 11, 52, 29, 0, time.UTC)
	outside := t.TempDir()
	write(t, outside, "x", "d/y")
	chmod(t, filepath.Join(outside, "d"), 0o555)
	t.Cleanup(func() { os.Chmod(filepath.Join(outside, "d"), 0o755) })
	untouched := tree(t, outside)

	dir, root := newPool(t)
	in := func(p string) string { return filepath.Join(dir, Dir, p) }
	write(t, dir, Dir+"/"+set+"/ro/sub/a", Dir+"/"+set+"/closed/b", Dir+"/20270101-000000/a", Dir+"/notes/a", Dir+"/20200101-000000x/a", Dir+"/20200101-000000")
	symlink(t, filepath.Join(outside, "x"), in(set+"/ro/file"))
	symlink(t, filepath.Join(outside, "d"), in(set+"/ro/folder"))
	symlink(t, outside, in("20200101-000001"))
	chmod(t, in(set+"/ro/sub"), 0o555)
	chmod(t, in(set+"/ro"), 0o555)
	chmod(t, in(set+"/closed"), 0)

	for _, now := range []time.Time{at.Add(-365 * 24 * time.Hour), at.Add(-time.Second), at, at.Add(week - time.Second)} {
		if removed, err := Sweep(root, now, week, always); err != nil || len(removed) != 0 {
			t.Fatalf("%v: %q %v", now, removed, err)
		}
	}
	// Without a time to keep them it is a mistake of the caller.
	for _, keep := range []time.Duration{0, -time.Second} {
		if removed, err := Sweep(root, at.Add(week), keep, always); err == nil || len(removed) != 0 {
			t.Fatalf("keep %v: %q %v", keep, removed, err)
		}
	}
	now := at.Add(week).In(time.FixedZone("test", -11*3600))
	if removed, err := Sweep(root, now, week, always); err != nil || !reflect.DeepEqual(removed, []string{set}) {
		t.Fatalf("%q %v", removed, err)
	}
	names := []string{}
	entries, err := os.ReadDir(in("."))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"20200101-000000", "20200101-000000x", "20200101-000001", "20270101-000000", "notes"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("left: %q", names)
	}
	if got := tree(t, outside); !reflect.DeepEqual(got, untouched) {
		t.Fatalf("outside: %q", got)
	}
}

// One set that cannot be deleted does not keep the others.
func TestSweepGoesOn(t *testing.T) {
	t.Cleanup(func() { sameMount = realdir.SameMount })
	dir, root := newPool(t)
	for i := range 3 {
		write(t, dir, fmt.Sprintf("%s/2026010%d-000000/d%d/a", Dir, i+1, i+1))
	}
	sameMount = func(_ *os.Root, name string, _ *os.Root) (bool, error) { return name != "d2", nil }
	removed, err := Sweep(root, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), time.Hour, always)
	if err == nil || !reflect.DeepEqual(removed, []string{"20260101-000000", "20260103-000000"}) {
		t.Fatalf("%q %v", removed, err)
	}
}

// Syncthing's cleanup removes empty folders in the same place at the same time.
func TestSweepWhatIsGone(t *testing.T) {
	t.Cleanup(func() { sameMount = realdir.SameMount })
	for _, gone := range []string{"f*", "sub", ".", "..", "../.."} { // seen from the folder d in the set
		dir, root := newPool(t)
		for i := range 20 { // some are listed before sub, some after it
			write(t, dir, fmt.Sprintf("%s/%s/d/f%d", Dir, set, i))
		}
		write(t, dir, Dir+"/"+set+"/d/sub/a")
		sameMount = func(at *os.Root, name string, b *os.Root) (bool, error) {
			if name == "sub" {
				found, err := filepath.Glob(filepath.Join(dir, Dir, set, "d", gone))
				if err != nil {
					t.Error(err)
				}
				for _, p := range found {
					if err := os.RemoveAll(p); err != nil {
						t.Error(err)
					}
				}
			}
			return realdir.SameMount(at, name, b)
		}
		removed, err := Sweep(root, time.Date(2027, 12, 31, 0, 0, 0, 0, time.UTC), time.Hour, always)
		if err != nil || !reflect.DeepEqual(removed, []string{set}) {
			t.Errorf("%s: %q %v", gone, removed, err)
		}
	}
}

// A program goes on writing while the folder is moved.
func TestMoveLateLookalikes(t *testing.T) {
	late := func(t *testing.T, dir string) {
		failingMove(t, func(src, _ string) error {
			if src == "d" {
				write(t, dir, "d/a~20261231-115229.txt", "d/sub/new~20261231-115229.txt")
			}
			return nil
		})
	}
	t.Run("get the suffix", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "d/a~20261231-115229.txt")
		late(t, dir)
		if err := Move(root, set, "d"); err != nil {
			t.Fatal(err)
		}
		got := tree(t, filepath.Join(dir, Dir, set, "d"))
		for _, p := range []string{"a~20261231-115229.txt.kept", "a~20261231-115229.txt.kept.kept", "sub/new~20261231-115229.txt.kept"} {
			if _, ok := got[p]; !ok || len(got) != 5 {
				t.Errorf("%s is missing: %q", p, got)
			}
		}
	})
	t.Run("cannot get it", func(t *testing.T) {
		dir, root := newPool(t)
		write(t, dir, "d/x")
		late(t, dir)
		inner := move
		move = func(from *os.Root, src string, to *os.Root, dst string) error {
			if strings.HasPrefix(src, "new") {
				return syscall.EIO
			}
			return inner(from, src, to, dst)
		}
		if err := Move(root, set, "d"); err == nil || errors.Is(err, ErrStays) || !errors.Is(err, syscall.EIO) {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(dir, Dir, set, "d/x")); err != nil {
			t.Fatal(err)
		}
	})
}

func TestSetName(t *testing.T) {
	at := time.Date(2026, 12, 31, 23, 52, 29, 999, time.FixedZone("test", 12*3600))
	if got := SetName(at); got != set {
		t.Fatal(got)
	}
	if back, ok := setTime(SetName(at)); !ok || !back.Equal(at.Truncate(time.Second)) {
		t.Fatal(back)
	}
}

func TestSweepStops(t *testing.T) {
	dir, root := newPool(t)
	write(t, dir, Dir+"/20260101-000000/a", Dir+"/20260102-000000/a", Dir+"/20260103-000000/a")
	last := filepath.Join(dir, Dir, "20260102-000000")
	goOn := func() bool { _, err := os.Lstat(last); return err == nil }
	removed, err := Sweep(root, time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), time.Hour, goOn)
	if err != nil || !reflect.DeepEqual(removed, []string{"20260101-000000", "20260102-000000"}) { // the oldest first
		t.Fatalf("%q %v", removed, err)
	}
}

// One set can be so large that deleting it takes minutes.
func TestSweepStopsInASet(t *testing.T) {
	dir, root := newPool(t)
	in := Dir + "/20260101-000000/"
	for i := range 2500 {
		write(t, dir, fmt.Sprintf("%sflat/%d", in, i))
	}
	for i := range 20 {
		write(t, dir, fmt.Sprintf("%sdeep/%d/x", in, i))
	}
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	files := func() (n int) {
		for p := range tree(t, dir) {
			if fi, err := os.Lstat(filepath.Join(dir, p)); err == nil && !fi.IsDir() {
				n++
			}
		}
		return n
	}
	for want, rounds := files(), 0; ; rounds++ {
		asked := 0
		removed, err := Sweep(root, now, time.Hour, func() bool { asked++; return asked <= 4 })
		if err != nil || rounds > 50 {
			t.Fatalf("round %d: %v", rounds, err)
		}
		if len(removed) == 1 {
			if rounds < 3 {
				t.Errorf("done after %d stops", rounds)
			}
			break
		}
		left := files()
		if left >= want || want-left > 3000 {
			t.Fatalf("round %d: %d files, then %d", rounds, want, left)
		}
		want = left
	}
	if n := files(); n != 0 {
		t.Errorf("%d files left", n)
	}
}

// What a crash between the move and the suffixes leaves.
func TestFinishSet(t *testing.T) {
	dir, root := newPool(t)
	in := Dir + "/" + set + "/"
	write(t, dir, in+"a~20261231-115229.txt", in+"d/b~20261231-115229", in+"d/b~20261231-115229.kept.kept", in+"d/x",
		in+"d/c~20261231-115229.txt.kept", in+"e~20261231-115229.d/x")
	symlink(t, "d", filepath.Join(dir, in+"l~20261231-115229"))
	for range 2 { // the second time there is nothing to do
		if err := FinishSet(root, set); err != nil {
			t.Fatal(err)
		}
		n := 0
		for p := range tree(t, filepath.Join(dir, in)) {
			if fi, err := os.Lstat(filepath.Join(dir, in, p)); err != nil || fi.IsDir() {
				continue
			}
			n++
			if safePath(p) != p {
				t.Errorf("%s can be deleted by Syncthing", p)
			}
		}
		if n != 7 {
			t.Errorf("%d files, want 7", n)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, in, "a~20261231-115229.txt.kept")); err != nil || !strings.HasSuffix(string(b), "a~20261231-115229.txt") {
		t.Errorf("%s %v", b, err)
	}

	if err := FinishSet(root, "20200101-000000"); err != nil {
		t.Errorf("a set that is gone: %v", err)
	}
	if err := FinishSet(root, "../x"); err == nil {
		t.Error("took a wrong name")
	}
	write(t, dir, in+"d/f~20261231-115229")
	failingMove(t, func(string, string) error { return syscall.EIO })
	if err := FinishSet(root, set); !errors.Is(err, syscall.EIO) {
		t.Errorf("err = %v", err)
	}
}

// A folder of the pool can have the name of Dir and of a set. Its versions are in
// the same place, and Syncthing deletes them when it is time.
func TestSweepLeavesVersions(t *testing.T) {
	dir, root := newPool(t)
	in := Dir + "/20260101-000000/"
	versions := []string{in + "a~20261231-115229.txt", in + "d/b~20261231-115229"}
	write(t, dir, append([]string{in + "own.txt", in + "d/a~20261231-115229.txt.kept", in + "e/x"}, versions...)...)
	write(t, dir, Dir+"/20260102-000000/x")
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	removed, err := Sweep(root, now, time.Hour, always)
	if err != nil || !reflect.DeepEqual(removed, []string{"20260102-000000"}) {
		t.Fatalf("%q %v", removed, err)
	}
	var left []string
	for p := range tree(t, dir) {
		if fi, err := os.Lstat(filepath.Join(dir, p)); err == nil && !fi.IsDir() {
			left = append(left, p)
		}
	}
	slices.Sort(left)
	if !slices.Equal(left, versions) {
		t.Fatalf("left %q, want %q", left, versions)
	}
	for _, p := range versions { // as Syncthing does
		if err := os.Remove(filepath.Join(dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := Sweep(root, now, time.Hour, always); err != nil || len(removed) != 1 {
		t.Fatalf("%q %v", removed, err)
	}
}
