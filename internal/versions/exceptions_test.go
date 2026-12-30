package versions

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/borg"
	ct "github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

func TestExceptions(t *testing.T) {
	if xs := parseExceptions([]string{"/a", "(?d)b", "// !c", ""}); len(xs) != 0 {
		t.Fatalf("%+v", xs)
	}
	for _, c := range []struct {
		pattern, rel string
		at, below    bool
	}{
		{"!/a/b", "a", false, true},
		{"!/a/b", "a/b", true, true},
		{"!/a/b", "a/b/c/d", true, true},
		{"!/a/b", "a/c", false, false},
		{"!/a/b", "big", false, false},
		{"!/a/b", "x/a/b", false, false},
		{"(?d)!(?i)/A/B/", "a/b", true, true},
		{"!(?d)/ü", "u\u0308", true, true},
		{"!/a/*.txt", "a/x.txt", true, true},
		{"!/a/*.txt", "a/x.bin", false, false},
		{"!/a/**/z", "a/x", true, true}, // cannot tell
		{"!/a/{b,c}", "a/x", true, true},
		{"!/a/[", "a/x", true, true},
		{"!/a/[^x]", "a/x", true, true},
		{"!/a/*.[ch]", "a/x.c", true, true},
		{"!/a/*.[ch]", "a/x.o", false, false},
		{"!/a/[!x]", "a/y", true, true}, // Syncthing negates with "!", path.Match with "^"
		{"!keep", "x/y", false, true},
		{"!keep", "x/keep", true, true},
		{"!keep/z", "x/keep", false, true},
		{"!keep/z", "x/keep/z/1", true, true},
	} {
		if at, below := parseExceptions([]string{c.pattern}).match(c.rel); at != c.at || below != c.below {
			t.Errorf("%s with %s: %v %v", c.pattern, c.rel, at, below)
		}
	}
}

// Something can be shared below a folder that is ignored.
func TestBrowseSharedBelowIgnored(t *testing.T) {
	ignored, shared := syncthing.FileInfo{Ignored: true}, syncthing.FileInfo{Version: []string{"X:1"}}
	deleted := syncthing.FileInfo{Version: []string{"X:1"}, Deleted: true}
	for _, treeFails := range []bool{false, true} {
		e := newExEnv(t)
		items := []borg.Item{ct.Folder("a", 0), ct.File("a/b", 1, 0), ct.File("a/c", 2, 0), ct.Folder("a/d", 0), ct.Folder("a/d/e", 0), ct.File("a/d/e/f", 3, 0), ct.File("a/d/g", 4, 0),
			ct.Folder("o", 0), ct.File("o/x", 5, 0), ct.File("top", 6, 0)}
		e.synced(t, items...)
		e.ignored, e.ignores = true, []string{"!/a/b", "!/a/d/e", "!/a/old", "/a", "/o"}
		for _, it := range items {
			e.files[it.Path] = ignored
		}
		for _, p := range []string{"a/b", "a/d/e", "a/d/e/f", "top"} {
			e.files[p] = shared
		}
		e.files["a/old"], e.files["a/was"] = deleted, ignored
		if treeFails {
			e.treeErr = &syncthing.HTTPError{Status: 500}
		}
		l := &ct.Lists{}
		l.Add(ct.Folder("a", 0), ct.File("a/old", 1, 0), ct.File("a/was", 1, 0), ct.File("a/never", 1, 0))
		e.hubSays(l)
		for dir, want := range map[string][]string{
			"":      {"dir a", "file top"},
			"a":     {"dir a/d", "file a/b"},
			"a/d":   {"dir a/d/e"},
			"a/d/e": {"file a/d/e/f"},
			"o":     nil,
		} {
			check := func(req model.BrowseRequest, want []string) {
				t.Helper()
				var got []string
				for _, x := range e.browse(t, req).Entries {
					got = append(got, x.Kind+" "+x.Path)
				}
				if strings.Join(got, ",") != strings.Join(want, ",") {
					t.Errorf("%+v, tree fails %v: %q, want %q", req, treeFails, got, want)
				}
			}
			check(model.BrowseRequest{Dir: dir}, want)
			if dir == "a" {
				want = append(want, "file a/old")
			}
			check(model.BrowseRequest{Dir: dir, Deleted: true}, want)
			check(model.BrowseRequest{Search: "c"}, nil)
			check(model.BrowseRequest{Search: "f"}, []string{"file a/d/e/f"})
		}
		// The preview names what stays, but not what is ignored.
		p, err := e.s.RestorePreview(context.Background(), model.RestoreRequest{Pool: "projects", Paths: []string{"a"}, Version: "backup:" + l.Archives[0].Name, InPlace: true})
		if err != nil || p.Stay != 2 {
			t.Errorf("tree fails %v: %+v %v", treeFails, p, err)
		}
	}
}

// If only something deleted is shared below it, the folder shows with that only.
func TestBrowseOnlyDeletedBelowIgnored(t *testing.T) {
	e := newExEnv(t)
	e.synced(t, ct.Folder("a", 0), ct.File("a/c", 1, 0))
	e.ignored, e.ignores = true, []string{"!/a/b", "/a"}
	e.files["a"], e.files["a/c"] = syncthing.FileInfo{Ignored: true}, syncthing.FileInfo{Ignored: true}
	e.files["a/b"] = syncthing.FileInfo{Version: []string{"X:1"}, Deleted: true}
	e.hubSays(nil, keptOn("a/b", 1, 0, 1, false))
	wantRows(t, e.browse(t, model.BrowseRequest{}))
	if v := e.browse(t, model.BrowseRequest{Deleted: true}); len(v.Entries) != 1 || v.Entries[0].Path != "a" {
		t.Fatalf("%q", rows(v))
	}
	wantRows(t, e.browse(t, model.BrowseRequest{Dir: "a", Deleted: true}), "file a/b deleted 1")
}

// A big ignored folder that others share does not cost a question per file.
func TestBrowseBigIgnoredFolder(t *testing.T) {
	for exception, most := range map[string]int{"!/a/b": 5, "!keep.txt": 5, "!*.txt": maxBelow + 5} {
		want := []string{"file top here 1"}
		if exception == "!*.txt" { // not found out: it is shown
			want = []string{"dir big deleted 20000", "file top here 1"}
		}
		e := newExEnv(t)
		e.ignored, e.ignores = true, []string{exception, "/big"}
		e.synced(t, ct.File("top", 1, 0))
		e.files["top"], e.files["big"] = syncthing.FileInfo{Version: []string{"X:1"}}, syncthing.FileInfo{Ignored: true}
		e.treeOf = append(e.treeOf, ct.Folder("big", 0))
		for i := range 20_000 {
			p := fmt.Sprintf("big/f%05d.txt", i)
			e.treeOf = append(e.treeOf, ct.File(p, 1, 0))
			e.files[p] = syncthing.FileInfo{Ignored: true}
		}
		wantRows(t, e.browse(t, model.BrowseRequest{Deleted: true}), want...)
		if len(e.asked) > most {
			t.Errorf("%s: %d questions", exception, len(e.asked))
		}
		before := len(e.asked)
		if exception != "!*.txt" { // there each of them could be shared
			wantRows(t, e.browse(t, model.BrowseRequest{Dir: "big", Deleted: true}))
			wantRows(t, e.browse(t, model.BrowseRequest{Search: "f0"}))
		}
		if len(e.asked) != before {
			t.Errorf("%s: %d more questions", exception, len(e.asked)-before)
		}
	}
}

// With more to ask than maxBelow, a folder is shown rather than left out: what
// is shared may be among what was not asked about.
func TestBrowseShownWhenTooMuchToAsk(t *testing.T) {
	e := newExEnv(t)
	e.ignored, e.ignores = true, []string{"!/big/**/keep", "/big"}
	e.synced(t, ct.File("top", 1, 0))
	e.files["top"], e.files["big"] = syncthing.FileInfo{Version: []string{"X:1"}}, syncthing.FileInfo{Ignored: true}
	e.treeOf = append(e.treeOf, ct.Folder("big", 0))
	for i := range maxBelow + 500 {
		p := fmt.Sprintf("big/f%05d", i)
		e.treeOf = append(e.treeOf, ct.File(p, 1, 0))
		e.files[p] = syncthing.FileInfo{Ignored: true}
	}
	e.treeOf = append(e.treeOf, ct.Folder("big/z", 0), ct.File("big/z/keep", 1, 0))
	e.files["big/z/keep"] = syncthing.FileInfo{Version: []string{"X:1"}}
	v := e.browse(t, model.BrowseRequest{Deleted: true})
	if !slices.ContainsFunc(v.Entries, func(x model.BrowseEntry) bool { return x.Path == "big" }) {
		t.Fatalf("%q", rows(v))
	}
}
