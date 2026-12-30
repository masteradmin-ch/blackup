package versions

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// listBackup is this device's backup with made-up archives. Export writes what
// borg would: whole seconds, and hard links as TestRealBorgPreview has them.
type listBackup struct{ l *ct.Lists }

func (b listBackup) HasBackup(string) bool                            { return true }
func (b listBackup) IndexedArchives(string) ([]borg.Archive, error)   { return b.l.Archives, nil }
func (b listBackup) IndexedItems(_, name string) ([]borg.Item, error) { return b.l.Read(name) }
func (b listBackup) Catalogue(string) (*catalogue.Catalogue, error) {
	return catalogue.Build(b.l.Archives, b.l.Read), nil
}

func (b listBackup) Export(_ context.Context, _, name string, paths []string, w io.Writer) error {
	exported := func(p string) bool {
		return len(paths) == 0 || slices.ContainsFunc(paths, func(q string) bool { return p == q || strings.HasPrefix(p, q+"/") })
	}
	items := slices.Clone(b.l.Items[name])
	slices.SortFunc(items, func(a, b borg.Item) int { return strings.Compare(a.Path, b.Path) })
	sizes := map[string]int64{}
	for _, it := range items {
		sizes[it.Path] = it.Size
	}
	first := map[string]string{} // the link that got the content of a path that is not exported
	tw := tar.NewWriter(w)
	for _, it := range items {
		if !exported(it.Path) {
			continue
		}
		h := &tar.Header{Name: it.Path, ModTime: it.Mtime.Truncate(time.Second), Mode: 0o644, Typeflag: tar.TypeReg, Size: it.Size}
		switch {
		case it.Type == "d":
			h.Typeflag, h.Name, h.Mode = tar.TypeDir, it.Path+"/", 0o755
		case it.Type == "l":
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, it.Target, 0
		case it.Type != "-":
			continue
		case it.Target != "" && exported(it.Target):
			h.Typeflag, h.Linkname = tar.TypeLink, it.Target
		case it.Target != "" && first[it.Target] != "":
			h.Typeflag, h.Linkname = tar.TypeLink, first[it.Target]
		case it.Target != "":
			first[it.Target], h.Size = it.Path, sizes[it.Target]
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write(make([]byte, h.Size)); err != nil {
				return err
			}
		}
	}
	return tw.Close()
}

func preview(t testing.TB, s *Service, req model.RestoreRequest) model.RestorePreview {
	t.Helper()
	req.Pool = "projects"
	v, err := s.RestorePreview(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// withLinks makes some files of the lists further hard links of others.
func withLinks(rng *rand.Rand, l *ct.Lists) {
	for _, a := range l.Archives {
		items := l.Items[a.Name]
		var files []int
		for i, it := range items {
			if it.Type == "-" {
				files = append(files, i)
			}
		}
		for n, i := range files {
			if n > 0 && rng.IntN(5) == 0 {
				items[i].Target, items[i].Size, items[i].Mtime = items[files[0]].Path, 0, items[files[0]].Mtime
			}
		}
	}
}

// The pool is as in one state, with something ignored, and another state is
// restored: all of it or a folder or file, to each kind of target.
func TestPreviewEqualsResult(t *testing.T) {
	ctx := context.Background()
	seen := model.RestorePreview{}
	copies := 0
	for seed := range uint64(120) {
		rng := rand.New(rand.NewPCG(seed, 175))
		l := ct.Random(seed, 6)
		withLinks(rng, l)
		e := newExEnv(t)
		e.s.d.Backup, e.s.d.RestoreDir = listBackup{l}, t.TempDir()
		disk, state := l.Items[l.Archives[rng.IntN(6)].Name], l.Archives[rng.IntN(6)]
		disk = slices.DeleteFunc(slices.Clone(disk), func(it borg.Item) bool { return it.Type == "p" || !utf8.ValidString(it.Path) }) // Syncthing takes no such names
		slices.SortFunc(disk, func(a, b borg.Item) int { return strings.Compare(a.Path, b.Path) })
		e.synced(t, disk...)
		e.ignored = seed%2 == 0
		e.put(t, ct.Folder("ignored", 0), ct.File("ignored/f", 1, 0), ct.Folder("ignored/d", 0), ct.File("ignored/d/f", 1, 0), ct.File("ignored.txt", 1, 0),
			ct.File(".stversions/x~20260101-000000.txt", 1, 0), ct.File(".syncthing.x.tmp", 1, 0), ct.File("new.txt", 1, 0))
		for _, p := range []string{"ignored", "ignored.txt"} {
			e.files[p] = syncthing.FileInfo{Ignored: true}
		}
		e.files["new.txt"] = syncthing.FileInfo{Version: []string{"1"}} // the tree is older

		paths := []string{"."}
		inState := map[string]bool{}
		for _, it := range l.Items[state.Name] {
			if it.Type != "p" {
				paths = append(paths, it.Path)
			}
			inState[it.Path] = it.Type == "-" || it.Type == "l"
		}
		rel := paths[0]
		if rng.IntN(3) > 0 {
			rel = paths[rng.IntN(len(paths))]
		}
		stay := 0
		for p, what := range snapshot(t, e.dir) {
			at := rel == "." || p == rel || strings.HasPrefix(p, rel+"/")
			if at && !strings.HasPrefix(what, "d") && !inState[p] && !strings.HasPrefix(p, "ignored") && !strings.HasPrefix(p, ".s") {
				stay++
			}
		}
		req := model.RestoreRequest{Pool: "projects", Paths: []string{rel}, Version: "backup:" + state.Name}
		for _, target := range []string{"new folder", "beside", "in place"} { // the last one changes the pool
			name := fmt.Sprintf("seed %d, %q of %s, %s", seed, rel, state.Name, target)
			req.Beside, req.InPlace = target == "beside", target == "in place"
			if req.Beside && rel == "." {
				continue
			}
			before := snapshot(t, e.dir)
			v, perr := e.s.RestorePreview(ctx, req)
			wantAdded(t, before, e.dir)
			sum, err := e.s.Restore(ctx, req)
			if perr != nil || err != nil {
				if perr == nil || err == nil || perr.Error() != err.Error() {
					t.Fatalf("%s:\npreview %v\nrestore %v", name, perr, err)
				}
				continue
			}
			var dirs int
			switch {
			case req.InPlace:
				dirs = newFolders(before, snapshot(t, e.dir))
			case !req.Beside:
				dirs = newFolders(nil, snapshot(t, sum.Target))
			case sum.Target != "": // the copy itself, if it is a folder, and what is in it
				if fi, err := os.Lstat(sum.Target); err != nil {
					t.Fatal(err)
				} else if fi.IsDir() {
					dirs = 1 + newFolders(nil, snapshot(t, sum.Target))
				}
			}
			if v.Dirs != dirs {
				t.Fatalf("%s: %d folders, but %d were created", name, v.Dirs, dirs)
			}
			all := v.Back + v.Changed
			if req.Beside && v.Name == "" {
				all, v.Bytes = 0, 0
			}
			if len(v.RefusedEntries) != len(v.Reasons) || len(sum.SkippedEntries) != len(sum.Skipped) {
				t.Fatalf("%s: %d of %d, %d of %d", name, len(v.RefusedEntries), len(v.Reasons), len(sum.SkippedEntries), len(sum.Skipped))
			}
			for i, e := range v.RefusedEntries {
				if e.Line() != v.Reasons[i] || !slices.Contains(sum.SkippedEntries, e) {
					t.Fatalf("%s: %+v is not in %+v", name, e, sum.SkippedEntries)
				}
			}
			reasons := slices.Clone(v.Reasons)
			slices.Sort(reasons)
			slices.Sort(sum.Skipped)
			if all != sum.Files+sum.Links || v.Changed != sum.Replaced || v.Unchanged != sum.Unchanged || v.Bytes != sum.Bytes || v.Refused != len(sum.Skipped) || !slices.Equal(reasons, sum.Skipped[:min(maxReasons, len(sum.Skipped))]) {
				t.Fatalf("%s:\n%+v\n%+v", name, v, sum)
			}
			switch {
			case req.InPlace && v.Stay != stay:
				t.Fatalf("%s: %d stay, want %d", name, v.Stay, stay)
			case !req.InPlace && (v.Stay != 0 || v.Changed != 0 || v.Unchanged != 0):
				t.Fatalf("%s: %+v", name, v)
			case req.Beside && v.Name != "" && v.Name != filepath.Base(sum.Target) || req.Beside && v.Name == "" && sum.Target != "":
				t.Fatalf("%s: %q, but %q", name, v.Name, sum.Target)
			case req.Beside && v.Name != "":
				copies++
				if err := os.RemoveAll(sum.Target); err != nil {
					t.Fatal(err)
				}
			}
			if req.InPlace {
				seen.Back, seen.Changed, seen.Unchanged = seen.Back+v.Back, seen.Changed+v.Changed, seen.Unchanged+v.Unchanged
				seen.Stay, seen.Refused, seen.Dirs = seen.Stay+v.Stay, seen.Refused+v.Refused, seen.Dirs+v.Dirs
			}
		}
	}
	if min(seen.Back, seen.Changed, seen.Unchanged, seen.Stay, seen.Refused, seen.Dirs, copies) < 20 {
		t.Fatalf("the test shows too little: %+v, %d copies", seen, copies)
	}
}

// newFolders counts the folders of a snapshot that were not there before,
// without what restores keep for themselves.
func newFolders(before, after map[string]string) int {
	n := 0
	for p, what := range after {
		if strings.HasPrefix(what, "d") && !strings.HasPrefix(before[p], "d") && !strings.HasPrefix(p, ".st") {
			n++
		}
	}
	return n
}

// Empty folders that are gone come back, though no file does.
func TestPreviewOnlyFolders(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.Folder("d", 0), ct.Folder("d/e", 0), ct.Folder("d/e/f", 0))
	e.s.d.Backup, e.s.d.RestoreDir = listBackup{l}, t.TempDir()
	e.put(t, ct.Folder("d", 0))
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"d"}, Version: "backup:" + l.Archives[0].Name, InPlace: true}
	if v := preview(t, e.s, req); v.Dirs != 2 || v.Back+v.Changed+v.Unchanged+v.Refused != 0 {
		t.Fatalf("%+v", v)
	}
}

// A link that leads out of the pool is refused, unless it is there already.
func TestPreviewSameLink(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.Link("other", "/etc/passwd"), ct.Link("same", "/etc/hosts"))
	e.s.d.Backup, e.s.d.RestoreDir = listBackup{l}, t.TempDir()
	e.put(t, ct.Link("other", "/etc/hosts"), ct.Link("same", "/etc/hosts"))
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + l.Archives[0].Name, InPlace: true}
	v := preview(t, e.s, req)
	if v.Unchanged != 1 || v.Refused != 1 || len(v.RefusedEntries) != 1 || v.Back+v.Changed != 0 {
		t.Fatalf("%+v", v)
	}
	if got, want := v.RefusedEntries[0], (model.SkippedEntry{Path: "other", Code: model.SkipLinkOutside, Text: "symlink points outside the restore"}); got != want {
		t.Errorf("%+v", got)
	}
	sum, err := e.s.Restore(context.Background(), req)
	if err != nil || sum.Unchanged != 1 || !slices.Equal(sum.SkippedEntries, v.RefusedEntries) || sum.Links+sum.Replaced != 0 {
		t.Errorf("%+v %v", sum, err)
	}
	req.InPlace = false
	if v := preview(t, e.s, req); v.Unchanged != 0 || v.Refused != 2 {
		t.Errorf("%+v", v)
	}
}

// Links that lead through links of the same version, new or here already.
func TestPreviewLinkChains(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.Link("a", "d"), ct.Link("b", "a/f"), ct.Link("c", "old/f"), ct.Folder("d", 0), ct.File("d/f", 1, 0), ct.Link("e", "b"), ct.Link("x", "y"), ct.Link("y", "x"), ct.Link("z", "x/f"))
	e.s.d.Backup, e.s.d.RestoreDir = listBackup{l}, t.TempDir()
	e.put(t, ct.Folder("d", 0), ct.Link("a", "d"), ct.Link("old", "d"))
	req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + l.Archives[0].Name}
	for _, inPlace := range []bool{false, true} {
		req.InPlace = inPlace
		v := preview(t, e.s, req)
		sum, err := e.s.Restore(context.Background(), req)
		if err != nil || v.Back+v.Changed != sum.Files+sum.Links || v.Unchanged != sum.Unchanged || !slices.Equal(v.Reasons, sum.Skipped) || v.Refused == 0 || inPlace && v.Unchanged != 1 {
			t.Errorf("in place %v:\n%+v\n%+v %v", inPlace, v, sum, err)
		}
	}
}

func TestPreviewFacts(t *testing.T) {
	all := []string{"."}
	newEnv := func(t *testing.T) (*exEnv, *ct.Lists) {
		e := newExEnv(t)
		l := &ct.Lists{}
		l.Add(ct.Folder("d", 0), ct.File("d/a.txt", 5, 0), ct.File("d/b.txt", 6, 0), ct.Folder("d/sub", 0), ct.File("d/sub/c.txt", 7, 0))
		e.hubSays(l)
		return e, l
	}
	at := func(l *ct.Lists) string { return "backup:" + l.Archives[0].Name }
	counts := func(v model.RestorePreview) string {
		return fmt.Sprintf("back %d changed %d unchanged %d stay %d refused %d newer %d", v.Back, v.Changed, v.Unchanged, v.Stay, v.Refused, v.NewerKept)
	}
	want := func(t *testing.T, v model.RestorePreview, w string) {
		t.Helper()
		if counts(v) != w {
			t.Errorf("%s, want %s\n%q", counts(v), w, v.Reasons)
		}
	}

	t.Run("refused", func(t *testing.T) {
		e, l := newEnv(t)
		l.Items[l.Archives[0].Name] = append(l.Items[l.Archives[0].Name], ct.Link("d/out", "../../x"),
			borg.Item{Path: "d/hard", Type: "-", Target: "d/a.txt", Mtime: ct.T0})
		e.hubSays(l)
		e.synced(t, ct.Folder("d", 0), ct.Folder("d/a.txt", 0), ct.File("d/a.txt/in", 1, 0), ct.File("d/sub", 1, 0))
		v := preview(t, e.s, model.RestoreRequest{Paths: all, Version: at(l), InPlace: true})
		// d/a.txt/in and the file d/sub are not in the state
		want(t, v, "back 1 changed 0 unchanged 0 stay 2 refused 5 newer 0")
		if w := []string{"d/a.txt: a folder with this name exists", "d/hard: unsupported entry type", "d/out: symlink points outside the restore",
			"d/sub/: something other than a folder has this name", "d/sub/c.txt: below a file (d/sub)"}; !slices.Equal(v.Reasons, w) {
			t.Errorf("%q", v.Reasons)
		}
	})
	t.Run("many refused", func(t *testing.T) {
		e, l := newEnv(t)
		for i := range 60 {
			l.Items[l.Archives[0].Name] = append(l.Items[l.Archives[0].Name], ct.Link(fmt.Sprintf("l%d\n", i), "/x"))
		}
		e.hubSays(l)
		v := preview(t, e.s, model.RestoreRequest{Paths: all, Version: at(l), InPlace: true})
		if v.Refused != 60 || len(v.Reasons) != 50 || strings.Contains(v.Reasons[0], "\n") {
			t.Errorf("%d %q", v.Refused, v.Reasons)
		}
	})
	t.Run("newer versions of a deleted folder", func(t *testing.T) {
		e, l := newEnv(t)
		conflict := keptOn("d/a.txt", 1, 500, 510, false)
		conflict.Name, conflict.Path = "d/b.sync-conflict-20261220-104100-ABCDEFG.txt", "d/b.txt"
		e.hubSays(l, keptOn("d/a.txt", 5, 0, 200, false), // the same version
			keptOn("d/sub/c.txt", 9, 90, 200, false), keptOn("d/sub/c.txt", 8, 80, 90, true), // newer, twice
			keptOn("d/early.txt", 1, 1, 30, false), // the state is of minute 60
			keptOn("e.txt", 1, 100, 300, false), conflict)
		e.put(t, borg.Item{Path: ".stversions/" + VersionName("d/late.txt", ct.T0.Add(5*time.Hour)), Type: "-", Size: 1, Mtime: ct.T0})
		want(t, preview(t, e.s, model.RestoreRequest{Paths: []string{"d"}, Version: at(l), InPlace: true}), "back 3 changed 0 unchanged 0 stay 0 refused 0 newer 2")
	})
	t.Run("the pool", func(t *testing.T) {
		e, l := newEnv(t)
		req := model.RestoreRequest{Paths: all, Version: at(l), InPlace: true}
		v := preview(t, e.s, req)
		if v.KeepVersionsS != 0 || !v.InSync || v.Paused || v.Conflicts != 0 || !v.Reachable || v.FreeBytes != -1 || v.Bytes != 18 || v.Name != "" {
			t.Errorf("%+v", v)
		}
		e.complete, e.keep = false, 7*24*3600
		e.s.d.Paused, e.s.d.Conflicts = func() bool { return true }, func(id string) int { return len(id) }
		e.s.d.FreeSpace = func(dir string) (int64, error) { return 1000, nil }
		v = preview(t, e.s, req)
		if v.KeepVersionsS != 7*24*3600 || v.InSync || !v.Paused || v.Conflicts != len(pid) || v.FreeBytes != 1000 {
			t.Errorf("%+v", v)
		}
	})
	t.Run("no tree", func(t *testing.T) {
		e, l := newEnv(t)
		e.treeErr, e.fileErr = model.ErrPaused, model.ErrPaused
		e.put(t, ct.File("d/a.txt", 5, 0), ct.File("d/new.txt", 5, 0), ct.File("other.txt", 5, 0))
		want(t, preview(t, e.s, model.RestoreRequest{Paths: []string{"d"}, Version: at(l), InPlace: true}), "back 2 changed 0 unchanged 1 stay 1 refused 0 newer 0")
	})
	t.Run("a kept version", func(t *testing.T) {
		e, _ := newEnv(t)
		e.s.copies.pools = map[string]*hubCopy{} // no list at all, and the hub is not asked
		e.s.hub = func(context.Context, model.RemoteRequest, io.Writer) error {
			t.Error("asked the hub")
			return errors.New("no")
		}
		e.synced(t, ct.File("ä.txt", 1, 100))
		id := VersionName("ä.txt", ct.T0)
		e.put(t, ct.File(".stversions/"+id, 9, 0))
		v := preview(t, e.s, model.RestoreRequest{Paths: []string{"ä.txt"}, Version: "local:" + id, InPlace: true})
		want(t, v, "back 0 changed 1 unchanged 0 stay 0 refused 0 newer 0")
		if !v.Reachable || v.Bytes != 9 {
			t.Errorf("%+v", v)
		}
		v = preview(t, e.s, model.RestoreRequest{Paths: []string{"ä.txt"}, Version: "local:" + id, Beside: true})
		if v.Name != "ä"+stamp(ct.T0)+".txt" || v.Back != 1 {
			t.Errorf("%+v", v)
		}
	})
	t.Run("free space of a folder that is not there yet", func(t *testing.T) {
		e, l := newEnv(t)
		there, asked := t.TempDir(), ""
		e.s.d.FreeSpace = func(dir string) (int64, error) { asked = dir; return 5, nil }
		v := preview(t, e.s, model.RestoreRequest{Paths: all, Version: at(l), To: filepath.Join(there, "x", "y")})
		if asked != there || v.FreeBytes != 5 || v.Back != 3 {
			t.Errorf("%s %+v", asked, v)
		}
		if es, _ := os.ReadDir(there); len(es) != 0 {
			t.Error("made a folder")
		}
	})
	t.Run("lists are never null", func(t *testing.T) {
		e, l := newEnv(t)
		b, _ := json.Marshal(preview(t, e.s, model.RestoreRequest{Paths: all, Version: at(l), InPlace: true}))
		if strings.Contains(string(b), "null") {
			t.Errorf("%s", b)
		}
	})
}

// What the preview cannot judge is an error, and never a guess.
func TestPreviewFromHub(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	ask := func(paths []string, version string) (model.RestorePreview, error) {
		e.now = e.now.Add(time.Minute)
		return e.s.RestorePreview(ctx, model.RestoreRequest{Pool: "projects", Paths: paths, Version: version, InPlace: true})
	}
	fails := func(what string, err error, kind model.ErrorKind, code, text string) {
		t.Helper()
		if err == nil || model.KindOf(err) != kind || model.CodeOf(err) != code || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: %v (%s %q)", what, err, model.KindOf(err), model.CodeOf(err))
		}
	}
	e.fails(fmt.Errorf("%w: no route", model.ErrHubUnreachable))
	_, err := ask([]string{"a.txt"}, "backup:a2")
	fails("no list, no hub", err, model.KindConflict, model.CodeHubUnreachable, "there is no list")
	e.fails(model.Errorf(model.KindUsage, `operation "catalogue" is not allowed`))
	_, err = ask([]string{"a.txt"}, "hub:a~20261009-100000.txt")
	fails("old hub", err, model.KindConflict, model.CodeHubUnsupported, "older blackup")

	e.answer = nil
	v, err := ask([]string{"."}, "backup:a2")
	if err != nil || v.Back != 3 || !v.Reachable || v.Bytes != 6 {
		t.Fatalf("%+v %v", v, err)
	}
	n := e.count()
	if _, err := e.s.RestorePreview(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:a2", InPlace: true}); err != nil || e.count() != n {
		t.Fatal("asked twice within a minute", err)
	}
	when := atA2.Add(time.Hour)
	if v, err := e.s.RestorePreview(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"sub", "a.txt"}, At: &when, InPlace: true}); err != nil || v.Back != 3 || e.count() != n {
		t.Fatalf("at a time: %+v %v", v, err)
	}
	if v, err := ask([]string{"a.txt"}, "hub:a~20261009-100000.txt"); err != nil || v.Back != 1 || v.Bytes != 3 {
		t.Fatalf("%+v %v", v, err)
	}
	_, err = ask([]string{"never.txt"}, "backup:a2")
	fails("not in the state", err, model.KindNotFound, "", "never.txt is not in backup:a2")
	_, err = ask([]string{"a.txt"}, "backup:a9")
	fails("state gone", err, model.KindNotFound, model.CodeStateGone, "")
	_, err = ask([]string{"a.txt"}, "hub:a~20200101-000000.txt")
	fails("kept version gone", err, model.KindNotFound, "", "not found")

	e.fails(fmt.Errorf("%w: no route", model.ErrHubUnreachable))
	if v, err := ask([]string{"."}, "backup:a2"); err != nil || v.Back != 3 || v.Reachable {
		t.Fatalf("%+v %v", v, err)
	}
	for _, req := range []model.RestoreRequest{{Paths: []string{"../x"}, Version: "backup:a2"}, {Paths: []string{"a.txt"}}, {Paths: []string{"."}, Version: "backup:a2", Beside: true}, {Paths: []string{"a.txt"}, Version: "backup:a2", To: e.pool.Path}} {
		req.Pool = "projects"
		n := e.count()
		_, err := e.s.RestorePreview(ctx, req)
		fails(fmt.Sprint(req), err, model.KindUsage, map[bool]string{true: model.CodeInsidePool}[req.To != ""], "")
		if req.To == "" && e.count() != n {
			t.Error("asked the hub for a bad request")
		}
	}
}

// What an archive of unknown contents holds is not guessed.
func TestPreviewUnknownState(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("a", 1, 0))
	l.Archives = append(l.Archives, ct.Archive(2)) // without a list
	e.s.d.Backup = listBackup{l}
	_, err := e.s.RestorePreview(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a"}, Version: "backup:" + l.Archives[1].Name, InPlace: true})
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "is not known") {
		t.Fatal(err)
	}
}

func TestPreviewCancelled(t *testing.T) {
	e := newExEnv(t)
	l := &ct.Lists{}
	l.Add(ct.File("a", 1, 0))
	e.s.d.Backup = listBackup{l}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.s.RestorePreview(ctx, model.RestoreRequest{Pool: "projects", Paths: []string{"a"}, Version: "backup:" + l.Archives[0].Name, InPlace: true}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func BenchmarkPreview(b *testing.B) {
	e := newExEnv(b)
	l := ct.Reference()
	e.hubSays(l)
	items := l.Items[l.Archives[100].Name]
	small := slices.Clone(items)
	for i := range small { // the content does not matter
		small[i].Size = min(small[i].Size, 1)
	}
	e.synced(b, small...)
	b.ResetTimer()
	for range b.N {
		if v := preview(b, e.s, model.RestoreRequest{Paths: []string{"."}, Version: "backup:" + l.Archives[200].Name, InPlace: true}); v.Refused != 0 || v.Changed == 0 {
			b.Fatalf("%+v", v)
		}
	}
}

// The preview says that there is no room exactly if the restore would.
func TestPreviewFits(t *testing.T) {
	l := &ct.Lists{}
	l.Add(ct.File("a", 1000, 0), ct.File("b", 200, 0), ct.File("d/in", 30, 0), ct.File("same", 4, 0))
	for _, target := range []string{"to", "in place", "beside"} {
		needs := map[string]int64{"to": 1234, "in place": 1230, "beside": 1000}[target] // also what is refused
		for _, free := range []int64{0, spaceReserve + needs - 1, spaceReserve + needs, -1} {
			e := newExEnv(t)
			e.s.d.Backup = listBackup{l}
			e.put(t, ct.Folder("b", 0), ct.File("d", 1, 0), ct.File("same", 4, 0))
			e.s.d.FreeSpace = func(string) (int64, error) {
				if free < 0 {
					return 0, errors.New("not known")
				}
				return free, nil
			}
			req := model.RestoreRequest{Pool: "projects", Paths: []string{"."}, Version: "backup:" + l.Archives[0].Name}
			switch target {
			case "to":
				req.To = filepath.Join(t.TempDir(), "x")
			case "in place":
				req.InPlace = true
			case "beside":
				req.Beside, req.Paths = true, []string{"a"}
			}
			v := preview(t, e.s, req)
			_, err := e.s.Restore(context.Background(), req)
			refused := err != nil && strings.Contains(err.Error(), "not enough free space")
			if v.Fits == refused || err != nil && !refused || v.Fits != (free < 0 || free >= spaceReserve+needs) || v.FreeBytes != free {
				t.Errorf("%s, %d free: fits %v, %d free; %v", target, free, v.Fits, v.FreeBytes, err)
			}
		}
	}
	// Nothing to write needs no space.
	e := newExEnv(t)
	e.s.d.Backup, e.s.d.FreeSpace = listBackup{l}, func(string) (int64, error) { return 0, nil }
	e.put(t, ct.File("same", 4, 0))
	if v := preview(t, e.s, model.RestoreRequest{Paths: []string{"same"}, Version: "backup:" + l.Archives[0].Name, InPlace: true}); !v.Fits || v.Unchanged != 1 {
		t.Errorf("%+v", v)
	}
}

// Whatever the order, the open folders find what is there, but go through no link.
func TestOpenFolders(t *testing.T) {
	dir := t.TempDir()
	at := time.Now()
	paths := []string{"a", "b/c", "b/c.txt", "b/d/e", "b/d/f/g", "b-x", "bb/c", "b", "b/d", "b/d/f", "bb", "none", "b/none/x", "a/x", "link", "link/c"}
	for _, p := range []string{"a", "b/c", "b/c.txt", "b/d/e", "b/d/f/g", "b-x", "bb/c"} {
		write(t, dir, p, p, at)
	}
	if err := os.Symlink("bb", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	o := openFolders{root: root}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 2000 {
		p := paths[rng.IntN(len(paths))]
		fi, readlink, err := o.lstat(p)
		want, werr := os.Lstat(filepath.Join(dir, p))
		if p == "link/c" {
			if !errors.Is(err, syscall.ENOTDIR) {
				t.Fatal("through a link:", err)
			}
			continue
		}
		if (err == nil) != (werr == nil) || errors.Is(err, os.ErrNotExist) != errors.Is(werr, os.ErrNotExist) || err == nil && !os.SameFile(fi, want) {
			t.Fatalf("%s: %v, want %v", p, err, werr)
		}
		if p == "link" {
			if l, err := readlink(); err != nil || l != "bb" {
				t.Fatal(l, err)
			}
		}
	}
	o.close()
	if len(o.open) != 0 {
		t.Error("left open")
	}
}
