package versions

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// asKept asks Local for each of the files and gives its answers the form Kept
// has.
func asKept(t *testing.T, pool, source string, rels ...string) []model.KeptVersion {
	t.Helper()
	out := []model.KeptVersion{}
	for _, rel := range rels {
		cur, kept, _, err := Local(pool, rel, source)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range kept {
			out = append(out, model.KeptVersion{ID: f.ID, Path: rel, Stored: f.Replaced, Mtime: f.Mtime, Size: f.Size, Name: f.Name, Exists: cur != nil})
		}
	}
	return byID(out)
}

func byID(ks []model.KeptVersion) []model.KeptVersion {
	return slices.SortedFunc(slices.Values(ks), func(a, b model.KeptVersion) int { return cmp.Compare(a.ID, b.ID) })
}

func mustKept(t *testing.T, pool, source string) []model.KeptVersion {
	t.Helper()
	ks, incomplete, err := Kept(context.Background(), pool, source)
	if err != nil || incomplete || ks == nil {
		t.Fatalf("%#v %v %v", ks, incomplete, err)
	}
	return ks
}

func symlink(t *testing.T, target, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
}

func TestKept(t *testing.T) {
	const copy1 = "a.sync-conflict-20261001-080000-ABCDEFG"
	t1 := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	pool := t.TempDir()
	in := func(rel string) string { return filepath.Join(pool, rel) }
	touch(t, in("a.txt"), "now", t1)
	touch(t, in("sub/deep/ä b~c 'q'.txt"), "now", t1)
	symlink(t, "nowhere", in("sub/link"))
	if err := os.MkdirAll(in("sub/folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{
		"a~20261002-100000.txt", "a~20261003-100000.txt", // two of one file
		"noext~20261002-100000",
		"gone~20261002-100000.txt",
		"sub/deep/ä b~c 'q'~20261002-100000.txt",
		"sub/link~20261002-100000", "sub/folder~20261002-100000", // now a link, now a folder
		"gone/for/good~20261002-100000.txt",
		copy1 + "~20261004-100000.txt",
		copy1 + ".sync-conflict-20261002-080000-HIJKLMN~20261004-100000.txt", // a copy of the copy
		"sub/b.sync-conflict-20261001-080000-ABCDEFG~20261004-100000.txt",
	} {
		touch(t, in(".stversions/"+name), "version"[:i%7], t1.Add(time.Duration(i)*time.Hour))
	}
	rels := []string{"a.txt", "noext", "gone.txt", "sub/deep/ä b~c 'q'.txt", "sub/link", "sub/b.txt", "gone/for/good.txt", copy1 + ".txt"}

	for _, source := range []string{model.SourceLocal, model.SourceHub} {
		got := mustKept(t, pool, source)
		// Local lists the version of a conflict copy twice: for the file and
		// for the copy itself. Kept lists it once, for the file.
		want := slices.DeleteFunc(asKept(t, pool, source, rels...), func(k model.KeptVersion) bool {
			return k.Path == copy1+".txt" && k.Name == ""
		})
		// Local says of a folder only that it is one.
		want = byID(append(want, model.KeptVersion{ID: source + ":sub/folder~20261002-100000", Path: "sub/folder",
			Stored: time.Date(2026, 10, 2, 10, 0, 0, 0, time.Local).UTC(), Mtime: t1.Add(6 * time.Hour), Size: 6}))
		if len(want) != 11 || !reflect.DeepEqual(byID(got), want) {
			t.Fatalf("got  %+v\nwant %+v", byID(got), want)
		}
	}

	names, exists := map[string]string{}, map[string]bool{}
	ks := mustKept(t, pool, model.SourceLocal)
	for _, k := range ks {
		if k.Name != "" {
			names[k.Name] = k.Path
		}
		exists[k.Path] = k.Exists
	}
	if want := map[string]string{
		copy1 + ".txt": "a.txt",
		copy1 + ".sync-conflict-20261002-080000-HIJKLMN.txt": copy1 + ".txt",
		"sub/b.sync-conflict-20261001-080000-ABCDEFG.txt":    "sub/b.txt",
	}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names %v", names)
	}
	if want := map[string]bool{"a.txt": true, "noext": false, "gone.txt": false, "sub/deep/ä b~c 'q'.txt": true, "sub/link": true,
		"sub/folder": false, "sub/b.txt": false, "gone/for/good.txt": false, copy1 + ".txt": false}; !reflect.DeepEqual(exists, want) {
		t.Fatalf("exists %v", exists)
	}
	if !slices.IsSortedFunc(ks, func(a, b model.KeptVersion) int {
		return cmp.Or(cmp.Compare(a.Path, b.Path), b.Stored.Compare(a.Stored))
	}) {
		t.Fatalf("not by path, newest first: %+v", ks)
	}
}

func TestKeptWithoutVersions(t *testing.T) {
	missing, empty, file := filepath.Join(t.TempDir(), "x"), t.TempDir(), t.TempDir()
	touch(t, filepath.Join(file, ".stversions"), "a file", time.Now())
	for _, pool := range []string{empty, file} {
		if ks := mustKept(t, pool, model.SourceLocal); len(ks) != 0 {
			t.Fatalf("%+v", ks)
		}
	}
	// Of a pool folder that is not there nobody can say it.
	if ks, incomplete, err := Kept(context.Background(), missing, model.SourceLocal); err != nil || !incomplete || ks == nil || len(ks) != 0 {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
}

func TestKeptFollowsNoLink(t *testing.T) {
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	outside := t.TempDir()
	touch(t, filepath.Join(outside, "secret~20261001-100000.txt"), "s", at)
	touch(t, filepath.Join(outside, "a.txt"), "s", at)

	t.Run("the folder itself", func(t *testing.T) {
		pool := t.TempDir()
		symlink(t, outside, filepath.Join(pool, ".stversions"))
		if ks := mustKept(t, pool, model.SourceLocal); len(ks) != 0 {
			t.Fatalf("%+v", ks)
		}
		// also not one that stays inside the pool
		pool = t.TempDir()
		touch(t, filepath.Join(pool, "real/x~20261001-100000.txt"), "x", at)
		symlink(t, "real", filepath.Join(pool, ".stversions"))
		if ks := mustKept(t, pool, model.SourceLocal); len(ks) != 0 {
			t.Fatalf("%+v", ks)
		}
	})
	t.Run("entries and special files", func(t *testing.T) {
		pool := t.TempDir()
		kept := filepath.Join(pool, ".stversions")
		symlink(t, outside, filepath.Join(kept, "dir"))
		symlink(t, filepath.Join(outside, "a.txt"), filepath.Join(kept, "l~20261001-100000.txt"))
		if err := syscall.Mkfifo(filepath.Join(kept, "p~20261001-100000.txt"), 0o644); err != nil {
			t.Fatal(err)
		}
		if ks := mustKept(t, pool, model.SourceLocal); len(ks) != 0 {
			t.Fatalf("%+v", ks)
		}
	})
	t.Run("the original's folder", func(t *testing.T) {
		pool := t.TempDir()
		touch(t, filepath.Join(pool, ".stversions/d/a~20261001-100000.txt"), "v", at)
		touch(t, filepath.Join(pool, ".stversions/d/sub/a~20261001-100000.txt"), "v", at)
		touch(t, filepath.Join(outside, "sub/a.txt"), "s", at)
		symlink(t, outside, filepath.Join(pool, "d"))
		ks := mustKept(t, pool, model.SourceLocal)
		if len(ks) != 2 || ks[0].Exists || ks[1].Exists {
			t.Fatalf("a file behind a link is not the pool's: %+v", ks)
		}
	})
}

func TestKeptLeavesOut(t *testing.T) {
	pool := t.TempDir()
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	kept := filepath.Join(pool, ".stversions")
	for _, name := range []string{
		"untagged.txt", "a~20261001-1000001.txt", "a~20261399-100000.txt",
		WorkPrefix + "x1/a~20261001-100000.txt", WorkPrefix + "x1/sub/a~20261001-100000.txt",
		// names that belong to no file of the pool
		"~20261001-100000", "sub/~20261001-100000", "~20261001-100000.", ".~20261001-100000.", "sub/.~20261001-100000.",
		".stversions/a~20261001-100000.txt", ".stfolder/a~20261001-100000.txt", ".stfolder~20261001-100000",
		// a time JSON cannot express in every time zone
		"old~00000101-000000.txt", "new~99991231-235959.txt",
	} {
		touch(t, filepath.Join(kept, name), "x", at)
	}
	touch(t, filepath.Join(kept, WorkPrefix+"x1", holdName), "", at)
	local := time.Local
	t.Cleanup(func() { time.Local = local })
	for _, hours := range []int{-12, 12} {
		time.Local = time.FixedZone("test", hours*3600)
		for _, k := range mustKept(t, pool, model.SourceLocal) {
			if k.Path != "old.txt" && k.Path != "new.txt" {
				t.Errorf("%+v", k)
			}
			if _, err := k.Stored.MarshalJSON(); err != nil {
				t.Errorf("%s: %v", k.ID, err)
			}
		}
	}
	// only the working folder itself, not a pool folder that is named so
	touch(t, filepath.Join(kept, "sub", WorkPrefix+"x/a~20261001-100000.txt"), "x", at)
	// and only one that a restore made
	touch(t, filepath.Join(kept, WorkPrefix+"x/a~20261001-100000.txt"), "x", at)
	touch(t, filepath.Join(kept, WorkPrefix+"my notes/a~20261001-100000.txt"), "x", at)
	touch(t, filepath.Join(kept, WorkPrefix+"my notes", holdName), "", at)
	ks := mustKept(t, pool, model.SourceLocal)
	for _, dir := range []string{"sub/" + WorkPrefix + "x", WorkPrefix + "x", WorkPrefix + "my notes"} {
		if !slices.ContainsFunc(ks, func(k model.KeptVersion) bool { return k.Path == dir+"/a.txt" }) {
			t.Fatalf("%s: %+v", dir, ks)
		}
	}
}

// lock makes a folder that not even its names can be looked at in.
func lock(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}

// What cannot be read does not take the rest with it, but the list must not
// look complete.
func TestKeptUnreadableFolder(t *testing.T) {
	pool := t.TempDir()
	touch(t, filepath.Join(pool, ".stversions/a~20261001-100000"), "x", time.Now())
	touch(t, filepath.Join(pool, ".stversions/locked/b~20261001-100000"), "x", time.Now())
	lock(t, filepath.Join(pool, ".stversions/locked"))
	if ks, incomplete, err := Kept(context.Background(), pool, model.SourceLocal); err != nil || !incomplete || len(ks) != 1 || ks[0].Path != "a" {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
	lock(t, filepath.Join(pool, ".stversions"))
	if ks, incomplete, err := Kept(context.Background(), pool, model.SourceLocal); err != nil || !incomplete || ks == nil || len(ks) != 0 {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
}

// A folder whose names can be read but not its entries (mode 0444).
func TestKeptEntryWithoutInfo(t *testing.T) {
	pool := t.TempDir()
	touch(t, filepath.Join(pool, ".stversions/sub/b~20261001-100000"), "x", time.Now())
	sub := filepath.Join(pool, ".stversions/sub")
	lock(t, sub)
	os.Chmod(sub, 0o444)
	if ks, incomplete, err := Kept(context.Background(), pool, model.SourceLocal); err != nil || !incomplete || len(ks) != 0 {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
}

// A file that cannot be looked at must not appear deleted.
func TestKeptUnreadableOriginal(t *testing.T) {
	pool := t.TempDir()
	touch(t, filepath.Join(pool, ".stversions/d/a~20261001-100000"), "x", time.Now())
	touch(t, filepath.Join(pool, ".stversions/d/sub/deep/b~20261001-100000"), "x", time.Now())
	touch(t, filepath.Join(pool, ".stversions/gone~20261001-100000"), "x", time.Now())
	touch(t, filepath.Join(pool, "d/sub/deep/b"), "x", time.Now())
	lock(t, filepath.Join(pool, "d"))
	ks, incomplete, err := Kept(context.Background(), pool, model.SourceLocal)
	if err != nil || !incomplete || len(ks) != 3 || !ks[0].Exists || !ks[1].Exists || ks[2].Exists {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
}

// A version whose time cannot be sent is listed without it.
func TestKeptMtimeOutOfRange(t *testing.T) {
	pool := t.TempDir()
	p := filepath.Join(pool, ".stversions/a~20261001-100000")
	far := time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)
	touch(t, p, "x", time.Now())
	// not os.Chtimes: it counts nanoseconds, which end in 2262
	ts := []syscall.Timespec{{Sec: far.Unix()}, {Sec: far.Unix()}}
	if err := syscall.UtimesNano(p, ts); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || !fi.ModTime().Equal(far) {
		t.Skip("this file system does not store such times")
	}
	if ks, incomplete, err := Kept(context.Background(), pool, model.SourceLocal); err != nil || incomplete || len(ks) != 1 || !ks[0].Mtime.IsZero() {
		t.Fatalf("%+v %v %v", ks, incomplete, err)
	}
}

// An entry replaced after it was listed: os.Root alone would follow a link
// that stays in the pool.
func TestKeptReadsOnlyRealFolders(t *testing.T) {
	pool := t.TempDir()
	touch(t, filepath.Join(pool, "real/x~20261001-100000"), "x", time.Now())
	symlink(t, "../real", filepath.Join(pool, ".stversions/link"))
	if err := syscall.Mkfifo(filepath.Join(pool, ".stversions/pipe"), 0o644); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(pool)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"link", "pipe"} { // must not block either
		if entries, err := readFolder(root, ".stversions/"+name); err == nil || len(entries) != 0 {
			t.Errorf("%s: %v %v", name, entries, err)
		}
	}
}

func TestKeptLimit(t *testing.T) {
	pool := t.TempDir()
	for i := range 4 {
		touch(t, filepath.Join(pool, ".stversions", fmt.Sprintf("d%d/a~20261001-100000", i)), "x", time.Now())
	}
	old := maxServedKept
	t.Cleanup(func() { maxServedKept = old })
	s := NewService(Deps{Pools: pools{pool}})
	maxServedKept = 4
	if a, err := s.ServeCatalogue(context.Background(), pid, ""); err != nil || len(a.Kept) != 4 {
		t.Fatalf("%+v %v", a, err)
	}
	maxServedKept = 3
	if a, err := s.ServeCatalogue(context.Background(), pid, ""); model.CodeOf(err) != model.CodeTooLarge || a.Kept != nil {
		t.Fatalf("%+v %v", a, err)
	}
	// the device's own list has no limit
	if ks := mustKept(t, pool, model.SourceLocal); len(ks) != 4 {
		t.Fatalf("%+v", ks)
	}
}

func BenchmarkKept(b *testing.B) {
	pool := b.TempDir()
	at := time.Date(2026, 10, 1, 0, 0, 0, 0, time.Local)
	for i := range 28000 {
		rel := fmt.Sprintf("d%d/sub/dir%d/file%d.txt", i%20, i%400, i)
		names := []string{rel}
		for v := range 3 {
			if i%7 == 0 {
				names = append(names, path.Join(".stversions", VersionName(rel, at.Add(time.Duration(v)*time.Hour))))
			}
		}
		for _, n := range names {
			os.MkdirAll(filepath.Join(pool, path.Dir(n)), 0o755)
			if err := os.WriteFile(filepath.Join(pool, n), nil, 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	for b.Loop() {
		if ks, _, err := Kept(context.Background(), pool, model.SourceHub); err != nil || len(ks) != 12000 {
			b.Fatal(len(ks), err)
		}
	}
}

// What was moved aside (internal/aside) is no version of a file. A folder of the
// pool with a similar name has versions like any other.
func TestKeptSkipsAside(t *testing.T) {
	pool := t.TempDir()
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	for _, name := range []string{
		aside.Dir + "/20261231-115229/d/a~20261001-100000.txt",
		aside.Dir + "/a~20261001-100000.txt",
		".stversions/ignored/b~20261001-100000.txt",
		".stversions/sub/.blackup-ignored/c~20261001-100000.txt",
	} {
		touch(t, filepath.Join(pool, name), "x", at)
	}
	paths := []string{}
	for _, k := range mustKept(t, pool, model.SourceLocal) {
		paths = append(paths, k.Path)
	}
	if want := []string{"ignored/b.txt", "sub/.blackup-ignored/c.txt"}; !slices.Equal(paths, want) {
		t.Fatalf("%q", paths)
	}
}
