package versions

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func touch(t *testing.T, p, content string, mt time.Time) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(p, mt, mt)
}

func TestLocalVersions(t *testing.T) {
	pool := t.TempDir()
	t1 := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	touch(t, filepath.Join(pool, "sub/a.txt"), "now", t1.Add(48*time.Hour))
	touch(t, filepath.Join(pool, ".stversions/sub/a~20261002-100000.txt"), "v2", t1.Add(24*time.Hour))
	touch(t, filepath.Join(pool, ".stversions/sub/a~20261001-100000.txt"), "v1", t1)
	touch(t, filepath.Join(pool, ".stversions/sub/b~20261001-100000.txt"), "other", t1)
	cur, kept, isDir, err := Local(pool, "sub/a.txt", model.SourceLocal)
	if err != nil || isDir || cur == nil || cur.Size != 3 || len(kept) != 2 {
		t.Fatalf("%+v %+v %v %v", cur, kept, isDir, err)
	}
	Sort(kept)
	if kept[0].ID != "local:sub/a~20261002-100000.txt" || kept[0].Size != 2 || kept[0].Replaced.Local().Hour() != 10 {
		t.Fatalf("%+v", kept[0])
	}
	cur, kept, isDir, _ = Local(pool, "sub", model.SourceLocal)
	if !isDir || cur != nil || len(kept) != 0 {
		t.Fatal("folder")
	}
	cur, kept, _, err = Local(pool, "gone.txt", model.SourceLocal)
	if err != nil || cur != nil || len(kept) != 0 {
		t.Fatal("missing file is no error")
	}
}

type itemsFunc func(archive string) ([]borg.Item, error)

// fromLists asks a catalogue of the archives.
func fromLists(as []borg.Archive, items itemsFunc, rel string) ([]model.FileVersion, []model.FolderPoint, bool, error) {
	return FromCatalogue(catalogue.Build(as, items), rel)
}

func archivesAndItems() ([]borg.Archive, itemsFunc) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	m1, m2 := base.Add(-time.Hour), base.Add(70*time.Hour)
	var as []borg.Archive
	items := map[string][]borg.Item{}
	for i := 0; i < 6; i++ {
		name := "p-" + string(rune('a'+i))
		as = append([]borg.Archive{{Name: name, Time: base.Add(time.Duration(i) * 24 * time.Hour)}}, as...) // newest first
		var it []borg.Item
		switch {
		case i < 3:
			it = append(it, borg.Item{Path: "a.txt", Type: "-", Size: 5, Mtime: m1})
		case i < 5:
			it = append(it, borg.Item{Path: "a.txt", Type: "-", Size: 6, Mtime: m2})
		}
		it = append(it, borg.Item{Path: "sub", Type: "d"}, borg.Item{Path: "sub/x", Type: "-", Size: int64(10 * (i + 1))})
		items[name] = it
	}
	return as, func(n string) ([]borg.Item, error) {
		if n == "p-c" {
			return nil, errors.New("not indexed")
		}
		return items[n], nil
	}
}

func TestMergeArchiveVersions(t *testing.T) {
	as, items := archivesAndItems()
	files, points, isDir, err := fromLists(as, items, "a.txt")
	if isDir || len(points) != 0 || err == nil {
		t.Fatalf("%v %v %v (p-c missing must be reported, not fatal)", isDir, points, err)
	}
	if len(files) != 2 {
		t.Fatalf("%+v", files)
	}
	newer, older := files[0], files[1]
	if newer.ID != "backup:p-e" || newer.Size != 6 || newer.Archives != 2 || !newer.First.Equal(as[2].Time) || !newer.Last.Equal(as[1].Time) {
		t.Fatalf("newer %+v", newer)
	}
	if older.ID != "backup:p-b" || older.Archives != 2 || !older.First.Equal(as[5].Time) {
		t.Fatalf("older %+v (p-c is not indexed, so the group is p-a, p-b)", older)
	}
}

func TestFolderPoints(t *testing.T) {
	as, items := archivesAndItems()
	_, points, isDir, _ := fromLists(as, items, "sub")
	if !isDir || len(points) != 5 || points[0].ID != "backup:p-f" || points[0].Files != 1 || points[0].Bytes != 60 {
		t.Fatalf("%v %+v", isDir, points)
	}
	_, root, isDir, _ := fromLists(as, items, "")
	if !isDir || root[0].Files != 1 || root[len(root)-1].Files != 2 {
		t.Fatalf("%+v", root)
	}
}

func TestPickAt(t *testing.T) {
	t0 := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	files := []model.FileVersion{
		{ID: "current", Source: model.SourceCurrent, Mtime: t0.Add(72 * time.Hour)},
		{ID: "backup:x", Source: model.SourceBackup, Mtime: t0.Add(24 * time.Hour)},
		{ID: "local:y", Source: model.SourceLocal, Mtime: t0.Add(48 * time.Hour)},
	}
	Sort(files)
	if v, ok := PickAt(files, t0.Add(50*time.Hour)); !ok || v.ID != "local:y" {
		t.Fatal(v)
	}
	if _, ok := PickAt(files, t0); ok {
		t.Fatal("nothing before t0")
	}
	pts := []model.FolderPoint{{ID: "b", Time: t0.Add(2 * time.Hour)}, {ID: "a", Time: t0}}
	if p, ok := PickPoint(pts, t0.Add(time.Hour)); !ok || p.ID != "a" {
		t.Fatal(p)
	}
}

func TestLocalSpecialNamesAndEntries(t *testing.T) {
	pool := t.TempDir()
	t1 := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	for _, rel := range []string{"d/ä b~c 'q'.txt", "d/plain.txt"} { // NFD umlaut, ~, space, quotes
		orig := path.Base(rel)
		name := VersionName(orig, time.Date(2026, 10, 1, 10, 0, 0, 0, time.Local))
		touch(t, filepath.Join(pool, ".stversions/d", name), "v", t1)
		// The NFC spelling is a different file name and must not match.
		if rel != "d/plain.txt" {
			nfc := strings.ReplaceAll(orig, "ä", "ä")
			touch(t, filepath.Join(pool, ".stversions/d", VersionName(nfc, time.Date(2026, 10, 1, 11, 0, 0, 0, time.Local))), "nfc", t1)
		}
		_, kept, _, err := Local(pool, rel, model.SourceHub)
		if err != nil || len(kept) != 1 || kept[0].Source != model.SourceHub || !strings.HasPrefix(kept[0].ID, "hub:d/") || kept[0].Size != 1 {
			t.Fatalf("%q: %+v %v", rel, kept, err)
		}
	}
	// Non-regular entries named like versions are ignored.
	if err := os.MkdirAll(filepath.Join(pool, ".stversions/d", VersionName("plain.txt", time.Date(2026, 10, 3, 0, 0, 0, 0, time.Local))), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(pool, ".stversions/d", VersionName("plain.txt", time.Date(2026, 10, 4, 0, 0, 0, 0, time.Local)))); err != nil {
		t.Fatal(err)
	}
	if _, kept, _, _ := Local(pool, "d/plain.txt", model.SourceLocal); len(kept) != 1 {
		t.Fatalf("directory/symlink entries must be ignored: %+v", kept)
	}
	// A symlink in the pool counts as the current state.
	touch(t, filepath.Join(pool, "d/plain.txt"), "now", t1)
	if err := os.Symlink("plain.txt", filepath.Join(pool, "d/link")); err != nil {
		t.Fatal(err)
	}
	if cur, _, isDir, err := Local(pool, "d/link", model.SourceLocal); err != nil || isDir || cur == nil || cur.Source != model.SourceCurrent {
		t.Fatalf("symlink: %+v %v %v", cur, isDir, err)
	}
	// A parent that is a regular file means "missing", not an error (ENOTDIR).
	if cur, kept, isDir, err := Local(pool, "d/plain.txt/inner", model.SourceLocal); err != nil || cur != nil || isDir || len(kept) != 0 {
		t.Fatalf("ENOTDIR: %+v %+v %v %v", cur, kept, isDir, err)
	}
}

func TestFromCatalogueGroups(t *testing.T) {
	base := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	mx, my := base.Add(-time.Hour), base.Add(-2*time.Hour)
	x := borg.Item{Path: "a.txt", Type: "-", Size: 5, Mtime: mx}
	other := borg.Item{Path: "b.txt", Type: "-", Size: 1, Mtime: mx}
	build := func(cols ...[]borg.Item) ([]borg.Archive, itemsFunc) {
		var as []borg.Archive
		items := map[string][]borg.Item{}
		for i, c := range cols {
			name := fmt.Sprintf("p-%d", i)
			as = append([]borg.Archive{{Name: name, Time: base.Add(time.Duration(i) * time.Hour)}}, as...)
			items[name] = c
		}
		return as, func(n string) ([]borg.Item, error) {
			if v, ok := items[n]; ok && v != nil {
				return v, nil
			}
			if _, ok := items[n]; ok {
				return nil, errors.New("not indexed")
			}
			return nil, nil
		}
	}

	t.Run("unindexed archive keeps the group open", func(t *testing.T) {
		as, items := build([]borg.Item{x}, []borg.Item{x}, nil, []borg.Item{x})
		files, _, _, err := fromLists(as, items, "a.txt")
		if err == nil || !strings.Contains(err.Error(), "p-2") {
			t.Fatalf("unindexed archive must be reported: %v", err)
		}
		if len(files) != 1 || files[0].Archives != 3 || files[0].ID != "backup:p-3" || !files[0].First.Equal(as[3].Time) || !files[0].Last.Equal(as[0].Time) {
			t.Fatalf("X, X, [unindexed], X is one version: %+v", files)
		}
	})
	t.Run("disappearing and reappearing gives two groups", func(t *testing.T) {
		as, items := build([]borg.Item{x}, []borg.Item{other}, []borg.Item{x})
		files, _, _, err := fromLists(as, items, "a.txt")
		if err != nil || len(files) != 2 || files[0].Archives != 1 || files[1].Archives != 1 || files[0].ID != "backup:p-2" || files[1].ID != "backup:p-0" {
			t.Fatalf("%+v %v", files, err)
		}
	})
	t.Run("changed content starts a new group", func(t *testing.T) {
		y := x
		y.Mtime = my
		as, items := build([]borg.Item{x}, []borg.Item{y}, []borg.Item{x})
		if files, _, _, _ := fromLists(as, items, "a.txt"); len(files) != 3 {
			t.Fatalf("%+v", files)
		}
	})
	t.Run("only files and symlinks are file hits", func(t *testing.T) {
		fifo := borg.Item{Path: "a.txt", Type: "p"}
		link := borg.Item{Path: "a.txt", Type: "l", Size: 3, Mtime: mx}
		as, items := build([]borg.Item{fifo}, []borg.Item{link})
		files, _, isDir, _ := fromLists(as, items, "a.txt")
		if isDir || len(files) != 1 || files[0].ID != "backup:p-1" {
			t.Fatalf("%+v %v", files, isDir)
		}
	})
	t.Run("special names pass through unchanged", func(t *testing.T) {
		for _, name := range []string{"d/ä b~c 'q'.txt", "d/ä.txt"} {
			it := borg.Item{Path: name, Type: "-", Size: 1, Mtime: mx}
			as, items := build([]borg.Item{{Path: "d", Type: "d"}, it})
			files, points, _, err := fromLists(as, items, name)
			if err != nil || len(files) != 1 || len(points) != 0 {
				t.Fatalf("%q: %+v %v", name, files, err)
			}
			if _, points, isDir, _ := fromLists(as, items, "d"); !isDir || len(points) != 1 || points[0].Files != 1 {
				t.Fatalf("folder with %q: %+v", name, points)
			}
		}
		// NFC and NFD spellings are different names.
		as, items := build([]borg.Item{{Path: "ä.txt", Type: "-", Size: 1, Mtime: mx}})
		if files, _, _, _ := fromLists(as, items, "ä.txt"); len(files) != 0 {
			t.Fatalf("NFD must not match NFC: %+v", files)
		}
	})
}

func TestSortTieBreakAndPickAtOnEqualMtime(t *testing.T) {
	m := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	files := []model.FileVersion{
		{ID: "backup:b", Source: model.SourceBackup, Mtime: m},
		{ID: "hub:h", Source: model.SourceHub, Mtime: m},
		{ID: "local:l", Source: model.SourceLocal, Mtime: m},
		{ID: "current", Source: model.SourceCurrent, Mtime: m},
		{ID: "backup:newer", Source: model.SourceBackup, Mtime: m.Add(time.Hour)},
	}
	Sort(files)
	var got []string
	for _, f := range files {
		got = append(got, f.ID)
	}
	if want := []string{"backup:newer", "current", "local:l", "hub:h", "backup:b"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if v, ok := PickAt(files, m); !ok || v.ID != "current" {
		t.Fatalf("equal mtime follows the sort order: %+v", v)
	}
	if v, ok := PickAt(files, m.Add(time.Hour)); !ok || v.ID != "backup:newer" {
		t.Fatalf("%+v", v)
	}
}

// C1: a resolve keeps each discarded conflict copy under its own name; the
// current file's list shows those versions too, with their real name.
func TestLocalVersionsIncludeKeptConflictCopies(t *testing.T) {
	pool := t.TempDir()
	t1 := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	const c1, c2 = "a.sync-conflict-20261001-080000-ABCDEFG", "a.sync-conflict-20261001-090000-HIJKLMN"
	touch(t, filepath.Join(pool, "sub/a.txt"), "now", t1)
	touch(t, filepath.Join(pool, ".stversions/sub/a~20261002-100000.txt"), "v1", t1)
	touch(t, filepath.Join(pool, ".stversions/sub/"+c1+"~20261003-100000.txt"), "c1", t1)
	touch(t, filepath.Join(pool, ".stversions/sub/"+c2+"~20261003-100000.txt"), "c2", t1)
	// not of a.txt: another file's copy, a copy of a copy (its current is c1)
	touch(t, filepath.Join(pool, ".stversions/sub/b.sync-conflict-20261001-080000-ABCDEFG~20261003-100000.txt"), "b", t1)
	touch(t, filepath.Join(pool, ".stversions/sub/"+c1+".sync-conflict-20261001-100000-ABCDEFG~20261003-100000.txt"), "cc", t1)
	_, kept, _, err := Local(pool, "sub/a.txt", model.SourceLocal)
	if err != nil || len(kept) != 3 {
		t.Fatalf("%+v %v", kept, err)
	}
	names := map[string]string{}
	for _, k := range kept {
		names[k.ID] = k.Name
	}
	want := map[string]string{
		"local:sub/a~20261002-100000.txt":          "",
		"local:sub/" + c1 + "~20261003-100000.txt": "sub/" + c1 + ".txt",
		"local:sub/" + c2 + "~20261003-100000.txt": "sub/" + c2 + ".txt",
	}
	if fmt.Sprint(names) != fmt.Sprint(want) {
		t.Fatalf("names %v, want %v", names, want)
	}
	// of the copy itself: its own version without a name, and its copy's
	_, kept, _, err = Local(pool, "sub/"+c1+".txt", model.SourceLocal)
	if err != nil || len(kept) != 2 || kept[0].Name+kept[1].Name != "sub/"+c1+".sync-conflict-20261001-100000-ABCDEFG.txt" {
		t.Fatalf("%+v %v", kept, err)
	}
	// at the pool root the name has no folder
	touch(t, filepath.Join(pool, ".stversions/r.sync-conflict-20261001-080000-ABCDEFG~20261003-100000"), "r", t1)
	if _, kept, _, _ = Local(pool, "r", model.SourceLocal); len(kept) != 1 || kept[0].Name != "r.sync-conflict-20261001-080000-ABCDEFG" {
		t.Fatalf("root: %+v", kept)
	}
}

// The listing from the catalogue is the one from the archive lists.
func TestSameAsFromArchives(t *testing.T) {
	for seed := range uint64(8) {
		l := cataloguetest.Random(seed, 40)
		delete(l.Items, l.Archives[7].Name)
		delete(l.Items, l.Archives[20].Name)
		as := slices.Clone(l.Archives)
		slices.Reverse(as) // the index lists the newest first
		c := catalogue.Build(as, l.Read)
		rels := map[string]bool{"": true, "never": true, "a/never": true}
		for _, items := range l.Items {
			for _, it := range items {
				rels[it.Path] = it.Type != "p" // the catalogue has no pipes
			}
		}
		files, points := 0, 0
		for rel, ok := range rels {
			if !ok {
				continue
			}
			wantFiles, wantPoints, wantDir, wantErr := fromArchives(as, l.Read, rel)
			gotFiles, gotPoints, gotDir, gotErr := FromCatalogue(c, rel)
			if !reflect.DeepEqual(gotFiles, wantFiles) || !reflect.DeepEqual(gotPoints, wantPoints) || gotDir != wantDir || gotErr.Error() != wantErr.Error() {
				t.Fatalf("seed %d, %q:\n got %+v %+v %v %v\nwant %+v %+v %v %v", seed, rel,
					gotFiles, gotPoints, gotDir, gotErr, wantFiles, wantPoints, wantDir, wantErr)
			}
			files, points = files+len(gotFiles), points+len(gotPoints)
		}
		if files < 100 || points < 100 {
			t.Errorf("seed %d compared only %d files and %d points", seed, files, points)
		}
	}
}

// fromArchives is what FromCatalogue must match: it lists rel's versions in the
// archives (newest first). Archives whose items cannot be read are skipped and
// named in the returned error.
func fromArchives(archives []borg.Archive, items itemsFunc, rel string) ([]model.FileVersion, []model.FolderPoint, bool, error) {
	var missing []string
	files := []model.FileVersion{}
	points := []model.FolderPoint{}
	isDir := rel == ""
	var cur *model.FileVersion
	for i := len(archives) - 1; i >= 0; i-- { // oldest to newest
		a := archives[i]
		its, err := items(a.Name)
		if err != nil {
			// Presence in this archive is unknown, not absent: the merge
			// group stays open (a version is unique by size, mtime, source).
			missing = append(missing, a.Name)
			continue
		}
		var hit *borg.Item
		pt := model.FolderPoint{ID: model.SourceBackup + ":" + a.Name, Source: model.SourceBackup, Time: a.Time}
		inDir := false
		for k := range its {
			it := &its[k]
			switch {
			case it.Path == rel && it.Type == "d":
				isDir, inDir = true, true
			case it.Path == rel:
				if it.Type == "-" || it.Type == "l" {
					hit = it
				}
			case rel == "" || strings.HasPrefix(it.Path, rel+"/"):
				inDir = true
				if it.Type == "-" {
					pt.Files++
					pt.Bytes += it.Size
				}
			}
		}
		if inDir {
			points = append(points, pt)
		}
		if hit == nil {
			cur = nil
			continue
		}
		if cur != nil && cur.Size == hit.Size && SameTime(cur.Mtime, hit.Mtime) {
			cur.ID, cur.Last = model.SourceBackup+":"+a.Name, a.Time
			cur.Archives++
			continue
		}
		files = append(files, model.FileVersion{ID: model.SourceBackup + ":" + a.Name, Source: model.SourceBackup,
			Mtime: hit.Mtime, Size: hit.Size, First: a.Time, Last: a.Time, Archives: 1})
		cur = &files[len(files)-1]
	}
	slices.Reverse(files)
	slices.Reverse(points)
	var err error
	if len(missing) > 0 {
		err = fmt.Errorf("not in the local index (run blackup backup reindex): %s", strings.Join(missing, ", "))
	}
	return files, points, isDir, err
}

// A file that was restored has whole seconds and is still the same version; one
// that changed is not.
func TestFromCatalogueMergesSameTimes(t *testing.T) {
	l := &cataloguetest.Lists{}
	f := cataloguetest.File("a", 5, 0)
	for _, d := range []time.Duration{123457 * time.Microsecond, 123456 * time.Microsecond, 0, 2 * time.Second} {
		g := f
		g.Mtime = f.Mtime.Truncate(time.Second).Add(d)
		l.Add(g)
	}
	files, _, _, err := FromCatalogue(catalogue.Build(l.Archives, l.Read), "a")
	if err != nil || len(files) != 2 || files[1].Archives != 3 || files[1].ID != "backup:"+l.Archives[2].Name {
		t.Fatalf("%+v %v", files, err)
	}
}
