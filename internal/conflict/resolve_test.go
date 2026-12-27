package conflict

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsmove"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

var resolveNow = time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)

// expectOf builds a resolve item from what List reports right now, the way a
// caller passes on the listing.
func expectOf(t *testing.T, root *os.Root, copy string) model.ResolveItem {
	t.Helper()
	items := List(root, []string{copy}, nil)
	if len(items) != 1 {
		t.Fatalf("list %s: %+v", copy, items)
	}
	it := items[0]
	return model.ResolveItem{Path: copy, Expect: model.ResolveExpect{Copy: it.Copy, Current: it.Current}}
}

func resolve(t *testing.T, root *os.Root, keep string, items ...model.ResolveItem) model.ResolveResult {
	t.Helper()
	res, err := Resolve(root, model.ResolveRequest{Keep: keep, Items: items}, resolveNow)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != len(items) {
		t.Fatalf("results %+v for %d items", res, len(items))
	}
	resolved := 0
	for i, r := range res.Items {
		if r.Path != items[i].Path {
			t.Fatalf("result %d is %q, want %q (request order)", i, r.Path, items[i].Path)
		}
		if r.Result == ResultResolved {
			resolved++
		}
	}
	if res.Resolved != resolved || res.Skipped != len(items)-resolved {
		t.Fatalf("counts %+v", res)
	}
	return res
}

func content(t *testing.T, root *os.Root, rel string) string {
	t.Helper()
	b, err := root.ReadFile(rel)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

func gone(t *testing.T, root *os.Root, rel string) {
	t.Helper()
	if _, err := root.Lstat(rel); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s should be gone, Lstat err %v", rel, err)
	}
}

// stashed returns the files below .stversions (relative to root).
func stashed(t *testing.T, root *os.Root) []string {
	t.Helper()
	var out []string
	err := fs.WalkDir(root.FS(), ".stversions", func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return fs.SkipAll
		}
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func versionOfCurrent() string {
	return path.Join(".stversions", versions.VersionName("d/a.txt", resolveNow))
}

// versionOfCopy is where keep current puts the copy: under its own name, so
// several copies of one current never share a version series (Syncthing's
// staggered cleanup thins a series to one version per interval).
func versionOfCopy() string {
	return path.Join(".stversions", versions.VersionName(cp, resolveNow))
}

func one(t *testing.T, res model.ResolveResult) model.ResolveItemResult {
	t.Helper()
	return res.Items[0]
}

func TestResolveKeepCurrent(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	r := one(t, resolve(t, root, KeepCurrent, expectOf(t, root, cp)))
	if r.Result != ResultResolved || r.Reason != "" || r.CurrentPath != "d/a.txt" || r.Origin != "ABCDEFG" {
		t.Fatalf("result %+v", r)
	}
	gone(t, root, cp)
	if got := content(t, root, "d/a.txt"); got != "cur" {
		t.Fatalf("current = %q", got)
	}
	if got := content(t, root, versionOfCopy()); got != "copy" {
		t.Fatalf("stashed copy = %q", got)
	}
}

func TestResolveTakeCopy(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	if r.Result != ResultResolved || r.CurrentPath != "d/a.txt" {
		t.Fatalf("result %+v", r)
	}
	gone(t, root, cp)
	if got := content(t, root, "d/a.txt"); got != "copy" {
		t.Fatalf("current = %q", got)
	}
	if got := content(t, root, versionOfCurrent()); got != "cur" {
		t.Fatalf("stashed current = %q", got)
	}
}

func TestResolveTakeCopyCurrentMissing(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "copy"})
	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	if r.Result != ResultResolved {
		t.Fatalf("result %+v", r)
	}
	gone(t, root, cp)
	if got := content(t, root, "d/a.txt"); got != "copy" {
		t.Fatalf("current = %q", got)
	}
	if s := stashed(t, root); len(s) != 0 {
		t.Fatalf("stashed %v", s)
	}
}

func TestResolveKeepCurrentCurrentMissing(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "copy"})
	r := one(t, resolve(t, root, KeepCurrent, expectOf(t, root, cp)))
	if r.Result != ResultResolved {
		t.Fatalf("result %+v", r)
	}
	gone(t, root, cp)
	gone(t, root, "d/a.txt")
	if got := content(t, root, versionOfCopy()); got != "copy" {
		t.Fatalf("stashed copy = %q", got)
	}
}

func TestResolveChanged(t *testing.T) {
	cases := map[string]func(*model.ResolveItem){
		"copy mtime +1s":    func(it *model.ResolveItem) { it.Expect.Copy.MTime = it.Expect.Copy.MTime.Add(time.Second) },
		"current mtime -1s": func(it *model.ResolveItem) { it.Expect.Current.MTime = it.Expect.Current.MTime.Add(-time.Second) },
		"copy size":         func(it *model.ResolveItem) { it.Expect.Copy.Size++ },
		"current size":      func(it *model.ResolveItem) { it.Expect.Current.Size-- },
		"current vanished":  func(it *model.ResolveItem) { it.Expect.Current = model.ConflictSide{} },
		"copy nanoseconds":  func(it *model.ResolveItem) { it.Expect.Copy.MTime = it.Expect.Copy.MTime.Add(time.Nanosecond) },
	}
	for name, mutate := range cases {
		for _, keep := range []string{KeepCurrent, KeepCopy} {
			t.Run(name+"/"+keep, func(t *testing.T) {
				root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
				it := expectOf(t, root, cp)
				mutate(&it)
				r := one(t, resolve(t, root, keep, it))
				if r.Result != ResultSkipped || r.Reason != ReasonChanged {
					t.Fatalf("result %+v", r)
				}
				if content(t, root, cp) != "copy" || content(t, root, "d/a.txt") != "cur" || len(stashed(t, root)) != 0 {
					t.Fatal("files were touched")
				}
			})
		}
	}
}

func TestResolveChangedCurrentAppeared(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "copy"})
	it := expectOf(t, root, cp)
	if err := root.WriteFile("d/a.txt", []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := one(t, resolve(t, root, KeepCopy, it))
	if r.Result != ResultSkipped || r.Reason != ReasonChanged {
		t.Fatalf("result %+v", r)
	}
	if content(t, root, "d/a.txt") != "new" || content(t, root, cp) != "copy" {
		t.Fatal("files were touched")
	}
}

// The expectation travels as JSON (CLI/GUI -> API); nanosecond mtimes must
// survive the round trip and still compare equal.
func TestResolveExpectationSurvivesJSON(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	mt := time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)
	if err := os.Chtimes(root.Name()+"/"+cp, mt, mt); err != nil {
		t.Fatal(err)
	}
	req := model.ResolveRequest{Keep: KeepCopy, Items: []model.ResolveItem{expectOf(t, root, cp)}}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var back model.ResolveRequest
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	r := one(t, resolve(t, root, back.Keep, back.Items...))
	if r.Result != ResultResolved {
		t.Fatalf("result %+v", r)
	}
}

func TestResolveNotFound(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	it := expectOf(t, root, cp)
	if err := root.Remove(cp); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{KeepCurrent, KeepCopy} {
		r := one(t, resolve(t, root, keep, it))
		if r.Result != ResultSkipped || r.Reason != ReasonNotFound || r.CurrentPath != "d/a.txt" {
			t.Fatalf("%s: result %+v", keep, r)
		}
	}
	if content(t, root, "d/a.txt") != "cur" {
		t.Fatal("current touched")
	}
}

func TestResolveNotRegular(t *testing.T) {
	sym := "d/b.sync-conflict-20260101-120000-ABCDEFG.txt"
	root := newRoot(t, map[string]string{"d/a.txt": "cur", "d/b.txt": "b"})
	if err := root.Symlink("a.txt", sym); err != nil {
		t.Fatal(err)
	}
	for _, keep := range []string{KeepCurrent, KeepCopy} {
		r := one(t, resolve(t, root, keep, expectOf(t, root, sym)))
		if r.Result != ResultSkipped || r.Reason != ReasonNotRegular {
			t.Fatalf("%s: result %+v", keep, r)
		}
	}
	if _, err := root.Lstat(sym); err != nil || content(t, root, "d/b.txt") != "b" || len(stashed(t, root)) != 0 {
		t.Fatal("files were touched")
	}
}

// Take copy over a current that is not a regular file (a folder or a
// symlink) is refused; keep current only moves the copy and works.
func TestResolveTakeCopyCurrentNotRegular(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "copy", "d/x": "x"})
	if err := root.Symlink("x", "d/a.txt"); err != nil {
		t.Fatal(err)
	}
	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	if r.Result != ResultSkipped || r.Reason != ReasonNotRegular {
		t.Fatalf("result %+v", r)
	}
	if content(t, root, cp) != "copy" {
		t.Fatal("copy touched")
	}
	if r := one(t, resolve(t, root, KeepCurrent, expectOf(t, root, cp))); r.Result != ResultResolved {
		t.Fatalf("keep current: %+v", r)
	}
}

func TestResolveAmbiguous(t *testing.T) {
	a1 := "d/a.sync-conflict-20260101-120000-ABCDEFG.txt"
	a2 := "d/a.sync-conflict-20260102-120000-HIJKLMN.txt"
	b1 := "d/b.sync-conflict-20260101-120000-ABCDEFG.txt"
	files := map[string]string{"d/a.txt": "a", a1: "a1", a2: "a2", "d/b.txt": "b", b1: "b1"}

	root := newRoot(t, files)
	res := resolve(t, root, KeepCopy, expectOf(t, root, a1), expectOf(t, root, b1), expectOf(t, root, a2))
	for _, i := range []int{0, 2} {
		if r := res.Items[i]; r.Result != ResultSkipped || r.Reason != ReasonAmbiguous {
			t.Fatalf("item %d: %+v", i, r)
		}
	}
	if r := res.Items[1]; r.Result != ResultResolved {
		t.Fatalf("b: %+v", r)
	}
	if content(t, root, a1) != "a1" || content(t, root, a2) != "a2" || content(t, root, "d/a.txt") != "a" {
		t.Fatal("ambiguous group was touched")
	}
	if content(t, root, "d/b.txt") != "b1" {
		t.Fatal("b not taken")
	}

	root = newRoot(t, files)
	res = resolve(t, root, KeepCurrent, expectOf(t, root, a1), expectOf(t, root, b1), expectOf(t, root, a2))
	if res.Resolved != 3 {
		t.Fatalf("keep current: %+v", res)
	}
	if content(t, root, "d/a.txt") != "a" || content(t, root, "d/b.txt") != "b" || len(stashed(t, root)) != 3 {
		t.Fatalf("keep current: stashed %v", stashed(t, root))
	}
}

func TestResolveRollback(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	orig := moveIntoPlace
	t.Cleanup(func() { moveIntoPlace = orig })
	moveIntoPlace = func(*os.Root, string, string) error { return errors.New("injected") }

	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	if r.Result != ResultSkipped || !strings.HasPrefix(r.Reason, "error: ") || !strings.Contains(r.Reason, "injected") {
		t.Fatalf("result %+v", r)
	}
	if content(t, root, "d/a.txt") != "cur" || content(t, root, cp) != "copy" {
		t.Fatal("not rolled back")
	}
	if s := stashed(t, root); len(s) != 0 {
		t.Fatalf("stashed %v", s)
	}
}

// A current that cannot be stat'ed (other than "does not exist") must not be
// taken for missing: take copy would then rename the copy over it.
func TestResolveCurrentStatError(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	it := expectOf(t, root, cp)
	orig := lstat
	t.Cleanup(func() { lstat = orig })
	lstat = func(r *os.Root, name string) (fs.FileInfo, error) {
		if name == "d/a.txt" {
			return nil, &fs.PathError{Op: "lstat", Path: name, Err: syscall.EACCES}
		}
		return r.Lstat(name)
	}
	for _, keep := range []string{KeepCurrent, KeepCopy} {
		r := one(t, resolve(t, root, keep, it))
		if r.Result != ResultSkipped || !strings.HasPrefix(r.Reason, "error: ") {
			t.Fatalf("%s: result %+v", keep, r)
		}
	}
	if content(t, root, "d/a.txt") != "cur" || content(t, root, cp) != "copy" || len(stashed(t, root)) != 0 {
		t.Fatal("files were touched")
	}
}

// setNoReplace replaces place's atomic move for one test.
func setNoReplace(t *testing.T, f func(*os.Root, string, string) error) {
	t.Helper()
	orig := noReplace
	t.Cleanup(func() { noReplace = orig })
	noReplace = f
}

func setLink(t *testing.T, f func(*os.Root, string, string) error) {
	t.Helper()
	orig := link
	t.Cleanup(func() { link = orig })
	link = f
}

func unsupported(_ *os.Root, src, dst string) error {
	return fmt.Errorf("move %s to %s: %w", src, dst, fsmove.ErrUnsupported)
}

func noLink(t *testing.T) func(*os.Root, string, string) error {
	return func(*os.Root, string, string) error {
		t.Error("hard link used although renameat2 works")
		return errors.New("no link")
	}
}

func inodeOf(t *testing.T, root *os.Root, rel string) (ino, nlink uint64) {
	t.Helper()
	fi, err := root.Lstat(rel)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return st.Ino, uint64(st.Nlink)
}

// place never replaces, with renameat2, with the hard-link fallback and with
// the Lstat + Rename fallback.
func TestPlaceNeverOverwrites(t *testing.T) {
	for _, mode := range []string{"renameat2", "link", "rename"} {
		t.Run(mode, func(t *testing.T) {
			root := newRoot(t, map[string]string{"d/src": "src", "d/dst": "dst"})
			switch mode {
			case "renameat2":
				setLink(t, noLink(t))
			case "link":
				setNoReplace(t, unsupported)
			case "rename":
				setNoReplace(t, unsupported)
				setLink(t, func(*os.Root, string, string) error {
					return &os.LinkError{Op: "link", Err: syscall.EPERM}
				})
			}
			if err := place(root, "d/src", "d/dst"); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("place over an existing file: %v", err)
			}
			if content(t, root, "d/src") != "src" || content(t, root, "d/dst") != "dst" {
				t.Fatal("files changed")
			}
			if err := place(root, "d/src", "d/new"); err != nil {
				t.Fatal(err)
			}
			gone(t, root, "d/src")
			if content(t, root, "d/new") != "src" {
				t.Fatal("moved content wrong")
			}
			if _, n := inodeOf(t, root, "d/new"); n != 1 {
				t.Fatalf("%d links left", n)
			}
		})
	}
}

// A file that appears at dst after the expectation was checked is never
// replaced: renameat2 refuses it, the copy stays.
func TestPlaceUsesNoReplace(t *testing.T) {
	root := newRoot(t, map[string]string{cp: "copy"})
	it := expectOf(t, root, cp) // current missing
	setLink(t, noLink(t))
	setNoReplace(t, func(r *os.Root, src, dst string) error {
		if err := r.WriteFile(dst, []byte("arrived"), 0o644); err != nil {
			t.Fatal(err)
		}
		return fsmove.NoReplace(r, src, dst)
	})
	if err := place(root, cp, "d/x"); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("place: %v", err)
	}
	r := one(t, resolve(t, root, KeepCopy, it))
	if r.Result != ResultSkipped || !strings.HasPrefix(r.Reason, "error: ") {
		t.Fatalf("result %+v", r)
	}
	if content(t, root, cp) != "copy" || content(t, root, "d/a.txt") != "arrived" || content(t, root, "d/x") != "arrived" {
		t.Fatal("files changed")
	}
}

// Without renameat2 (some FUSE or network file systems) place behaves as in
// v0.5.0: hard link + Remove, or Lstat + Rename without hard links.
func TestPlaceFallsBackWhenUnsupported(t *testing.T) {
	setNoReplace(t, unsupported)
	links := 0
	setLink(t, func(r *os.Root, o, n string) error {
		links++
		return r.Link(o, n)
	})
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	if r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp))); r.Result != ResultResolved {
		t.Fatalf("result %+v", r)
	}
	if links != 1 {
		t.Fatalf("%d links for the copy -> current move", links)
	}
	gone(t, root, cp)
	if content(t, root, "d/a.txt") != "copy" || content(t, root, versionOfCurrent()) != "cur" {
		t.Fatal("take copy went wrong")
	}
	root = newRoot(t, map[string]string{cp: "copy"})
	if r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp))); r.Result != ResultResolved {
		t.Fatalf("result %+v", r)
	}
	if links != 2 || content(t, root, "d/a.txt") != "copy" {
		t.Fatalf("links %d", links)
	}
	gone(t, root, cp)
}

// Review focus 5: the copy -> current move fails after the current was
// stashed with renameat2; the current comes back, the same file, with no
// extra link and no version left.
func TestTakeCopyRollbackWithNoReplace(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	ino, _ := inodeOf(t, root, "d/a.txt")
	setLink(t, noLink(t))
	orig := moveIntoPlace
	t.Cleanup(func() { moveIntoPlace = orig })
	moveIntoPlace = func(r *os.Root, _, current string) error {
		if _, err := r.Lstat(current); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("current not stashed before the move: %v", err)
		}
		return errors.New("injected")
	}
	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	if r.Result != ResultSkipped || !strings.Contains(r.Reason, "injected") || strings.Contains(r.Reason, "back") {
		t.Fatalf("result %+v", r)
	}
	if got, n := inodeOf(t, root, "d/a.txt"); got != ino || n != 1 {
		t.Fatalf("current inode %d nlink %d, want %d with one link", got, n, ino)
	}
	if content(t, root, "d/a.txt") != "cur" || content(t, root, cp) != "copy" {
		t.Fatal("not rolled back")
	}
	if s := stashed(t, root); len(s) != 0 {
		t.Fatalf("stashed %v", s)
	}
}

// When putting the current back fails too, the reason says where it is.
func TestTakeCopyRollbackAlsoFails(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	orig := moveIntoPlace
	t.Cleanup(func() { moveIntoPlace = orig })
	moveIntoPlace = func(*os.Root, string, string) error { return errors.New("injected") }
	setNoReplace(t, func(*os.Root, string, string) error { return syscall.EIO })
	r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, cp)))
	kept := versionOfCurrent()
	if r.Result != ResultSkipped || !strings.Contains(r.Reason, "injected") ||
		!strings.Contains(r.Reason, "putting the current file back failed") ||
		!strings.Contains(r.Reason, "it is kept as "+kept) {
		t.Fatalf("result %+v", r)
	}
	if content(t, root, kept) != "cur" || content(t, root, cp) != "copy" {
		t.Fatal("a file was lost")
	}
	gone(t, root, "d/a.txt")
}

func TestResolveBadRequest(t *testing.T) {
	root := newRoot(t, map[string]string{"d/a.txt": "cur", cp: "copy"})
	good := expectOf(t, root, cp)
	cases := map[string]model.ResolveRequest{
		"keep":         {Keep: "both", Items: []model.ResolveItem{good}},
		"empty keep":   {Items: []model.ResolveItem{good}},
		"no items":     {Keep: KeepCurrent},
		"not a copy":   {Keep: KeepCurrent, Items: []model.ResolveItem{good, {Path: "d/a.txt"}}},
		"duplicate":    {Keep: KeepCurrent, Items: []model.ResolveItem{good, good}},
		"dup unclean":  {Keep: KeepCurrent, Items: []model.ResolveItem{good, {Path: "./" + cp}}},
		"parent ref":   {Keep: KeepCurrent, Items: []model.ResolveItem{{Path: "../x.sync-conflict-20260101-120000-ABCDEFG"}}},
		"absolute":     {Keep: KeepCurrent, Items: []model.ResolveItem{{Path: "/x.sync-conflict-20260101-120000-ABCDEFG"}}},
		"in stversion": {Keep: KeepCurrent, Items: []model.ResolveItem{{Path: ".stversions/x.sync-conflict-20260101-120000-ABCDEFG"}}},
		"stignore":     {Keep: KeepCopy, Items: []model.ResolveItem{{Path: ".stignore.sync-conflict-20260101-120000-ABCDEFG"}}},
		"temp current": {Keep: KeepCopy, Items: []model.ResolveItem{{Path: ".syncthing.a.tmp.sync-conflict-20260101-120000-ABCDEFG"}}},
		"temp copy":    {Keep: KeepCurrent, Items: []model.ResolveItem{{Path: ".syncthing.x.sync-conflict-20260101-120000-ABCDEFG.txt.tmp"}}},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Resolve(root, req, resolveNow)
			if model.KindOf(err) != model.KindUsage {
				t.Fatalf("err %v (kind %q)", err, model.KindOf(err))
			}
			if content(t, root, cp) != "copy" || content(t, root, "d/a.txt") != "cur" {
				t.Fatal("files were touched")
			}
		})
	}
}

// Review focus 1: the current of a copy of a copy is exactly one level up,
// and a name without extension works the same.
func TestResolveTakeCopyNestedAndNoExtension(t *testing.T) {
	cases := map[string]string{
		"d/a.sync-conflict-20260101-120000-ABCDEFG.sync-conflict-20260102-120000-HIJKLMN.txt": "d/a.sync-conflict-20260101-120000-ABCDEFG.txt",
		"d/Makefile.sync-conflict-20260101-120000-ABCDEFG":                                    "d/Makefile",
	}
	for copy, current := range cases {
		root := newRoot(t, map[string]string{copy: "new", current: "old"})
		r := one(t, resolve(t, root, KeepCopy, expectOf(t, root, copy)))
		if r.Result != ResultResolved || r.CurrentPath != current {
			t.Fatalf("%s: %+v", copy, r)
		}
		gone(t, root, copy)
		if content(t, root, current) != "new" || content(t, root, path.Join(".stversions", versions.VersionName(current, resolveNow))) != "old" {
			t.Fatalf("%s: wrong result on disk", copy)
		}
	}
}

// C1: every copy of one current keeps its own name in .stversions, so none
// starts a version series of the current that Syncthing would thin out, and
// more than 60 copies in one request all find a free name.
func TestResolveKeepCurrentStashesUnderCopyNames(t *testing.T) {
	files := map[string]string{"d/a.txt": "cur"}
	var items []string
	for i := range 70 {
		c := fmt.Sprintf("d/a.sync-conflict-20260101-%06d-ABCDEFG.txt", i)
		files[c] = c
		items = append(items, c)
	}
	root := newRoot(t, files)
	var req []model.ResolveItem
	for _, c := range items {
		req = append(req, expectOf(t, root, c))
	}
	res := resolve(t, root, KeepCurrent, req...)
	if res.Resolved != len(items) {
		t.Fatalf("resolved %d of %d: %+v", res.Resolved, len(items), res.Items[len(items)-1])
	}
	for _, c := range items {
		if got := content(t, root, path.Join(".stversions", versions.VersionName(c, resolveNow))); got != c {
			t.Fatalf("stash of %s holds %q", c, got)
		}
	}
	if content(t, root, "d/a.txt") != "cur" {
		t.Fatal("current changed")
	}
}

// Security I1: a peer's ".stignore.sync-conflict-…" must never become the
// pool's ignore file, even when it is named in a request.
func TestResolveRefusesStignoreCopy(t *testing.T) {
	c := ".stignore.sync-conflict-20261101-120000-ABCDEFG"
	root := newRoot(t, map[string]string{".stignore": "keep\n", c: "*\n"})
	_, err := Resolve(root, model.ResolveRequest{Keep: KeepCopy, Items: []model.ResolveItem{{Path: c}}}, resolveNow)
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "Syncthing's own files") {
		t.Fatalf("err %v", err)
	}
	if content(t, root, ".stignore") != "keep\n" {
		t.Fatal(".stignore was replaced")
	}
}
