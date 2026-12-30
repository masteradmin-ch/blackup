package catalogue

import (
	"cmp"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
)

// want is what At should give for a list: sorted, folders without size and
// time, nothing but files, folders and links.
func want(items []borg.Item) []Version {
	out := []Version{}
	for _, it := range items {
		switch it.Type {
		case "d":
			out = append(out, Version{Path: it.Path, Type: "d"})
		case "-", "l":
			out = append(out, Version{Path: it.Path, Type: it.Type, Size: it.Size, Mtime: it.Mtime, Target: it.Target})
		}
	}
	slices.SortFunc(out, func(a, b Version) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

func at(c *Catalogue, seq int, dir string) []Version {
	out := []Version{}
	for v := range c.At(seq, dir) {
		v.In = nil
		out = append(out, v)
	}
	return out
}

func paths(vs []Version) []string {
	out := []string{}
	for _, v := range vs {
		out = append(out, v.Path)
	}
	return out
}

type lists = cataloguetest.Lists

var (
	t0      = cataloguetest.T0
	archive = cataloguetest.Archive
	file    = cataloguetest.File
	folder  = cataloguetest.Folder
	link    = cataloguetest.Link
)

func build(l *lists) *Catalogue { return Build(l.Archives, l.Read) }

func eachSeed(t *testing.T, f func(t *testing.T, l *lists)) {
	t.Helper()
	for seed := range uint64(8) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			f(t, cataloguetest.Random(seed, 40))
		})
	}
}

func TestBuildMatchesLists(t *testing.T) {
	eachSeed(t, func(t *testing.T, l *lists) {
		slices.Reverse(l.Archives) // the index lists the newest first
		c := build(l)
		if len(c.States) != 40 || c.Incomplete {
			t.Fatalf("%d states, incomplete %v", len(c.States), c.Incomplete)
		}
		turned := false
		for i, st := range c.States {
			if i > 0 && (st.Seq <= c.States[i-1].Seq || !st.Time.After(c.States[i-1].Time)) {
				t.Fatalf("states out of order: %+v", c.States)
			}
			list := want(l.Items[st.Archive])
			if got := at(c, st.Seq, ""); !reflect.DeepEqual(got, list) {
				t.Fatalf("%s:\n got %+v\nwant %+v", st.Archive, got, list)
			}
			for _, dir := range []string{"a", "a/a", "b"} {
				below := slices.DeleteFunc(slices.Clone(list), func(v Version) bool { return !strings.HasPrefix(v.Path, dir+"/") })
				if got := at(c, st.Seq, dir); !reflect.DeepEqual(got, below) {
					t.Fatalf("%s below %s:\n got %+v\nwant %+v", st.Archive, dir, got, below)
				}
			}
		}
		prev := ""
		types := map[string]map[string]bool{}
		for v := range c.All() {
			if v.Path < prev {
				t.Fatalf("All: %q after %q", v.Path, prev)
			}
			prev = v.Path
			if types[v.Path] == nil {
				types[v.Path] = map[string]bool{}
			}
			types[v.Path][v.Type] = true
			turned = turned || types[v.Path]["-"] && types[v.Path]["d"]
		}
		if !turned {
			t.Error("no file became a folder: the random lists test too little")
		}
	})
}

// The folder "a" must be found whole although "a-b" and "a.txt" sort between
// "a" and "a/x", and nothing beside it may slip in.
func TestAtBelowFolder(t *testing.T) {
	l := &lists{}
	l.Add(folder("a", 0), file("a-b", 1, 0), file("a.txt", 1, 0), file("a/x", 1, 0), folder("a/y", 0), file("a/y/z", 1, 0), file("a0", 1, 0))
	c := build(l)
	for dir, list := range map[string][]string{
		"": {"a", "a-b", "a.txt", "a/x", "a/y", "a/y/z", "a0"}, "a": {"a/x", "a/y", "a/y/z"}, "a/y": {"a/y/z"}, "a.txt": {}, "none": {},
	} {
		if got := paths(at(c, 1, dir)); !slices.Equal(got, list) {
			t.Errorf("below %q: %q, want %q", dir, got, list)
		}
	}
	for range c.At(1, "") { // stopping early must work
		break
	}
	for _, seq := range []int{0, 2, -1} {
		if got := at(c, seq, ""); len(got) != 0 {
			t.Errorf("state %d does not exist but has %v", seq, got)
		}
	}
}

func TestAddEqualsBuild(t *testing.T) {
	eachSeed(t, func(t *testing.T, l *lists) {
		delete(l.Items, l.Archives[4].Name) // one unreadable list
		all := build(l)
		for _, k := range []int{5, 10, 39} {
			c := Build(l.Archives[:k], l.Read)
			for _, a := range l.Archives[k:] {
				if err := c.Add(a, l.Items[a.Name]); err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(c, all) {
				t.Fatalf("from %d: Add and Build differ", k)
			}
			if c.Revision() != all.Revision() {
				t.Fatalf("from %d: other revision", k)
			}
		}
	})
}

// Whatever happens to a clone, the original stays, and the other way round.
func TestClone(t *testing.T) {
	eachSeed(t, func(t *testing.T, l *lists) {
		c := Build(l.Archives[:30], l.Read)
		c.Incomplete = true
		clone := c.Clone()
		if !reflect.DeepEqual(clone, c) {
			t.Fatal("not the same")
		}
		rev := c.Revision()
		change := func(c *Catalogue) {
			for _, a := range l.Archives[30:] {
				if err := c.Add(a, l.Items[a.Name]); err != nil {
					t.Fatal(err)
				}
			}
			c.Drop(l.Archives[3].Name, l.Archives[29].Name)
			c.Reconcile(l.Archives[5:])
		}
		change(clone)
		if c.Revision() != rev {
			t.Fatal("changing the clone changed the original")
		}
		after := clone.Revision()
		change(c)
		if clone.Revision() != after || c.Revision() != after {
			t.Fatal("the original does not behave like its clone")
		}
	})
	if c := (&Catalogue{}).Clone(); len(c.States) != 0 {
		t.Error("empty")
	}
}

func TestAddToEmpty(t *testing.T) {
	c := &Catalogue{}
	if err := c.Add(archive(1), []borg.Item{file("f", 1, 0)}); err != nil {
		t.Fatal(err)
	}
	if got := paths(at(c, 1, "")); !slices.Equal(got, []string{"f"}) {
		t.Fatal(got)
	}
}

func TestAddNotNewest(t *testing.T) {
	l := &lists{}
	l.Add(file("f", 1, 0))
	l.Add(file("f", 2, 0))
	c := build(l)
	c.Reconcile([]borg.Archive{archive(1), archive(2), archive(4)}) // 4 is there without a list
	before := c.Revision()
	for _, a := range []borg.Archive{archive(1), archive(3), archive(4), {Name: archive(1).Name, Time: archive(9).Time}} {
		if err := c.Add(a, nil); !errors.Is(err, ErrNotNewest) {
			t.Errorf("Add(%s): %v, want ErrNotNewest", a.Name, err)
		}
	}
	if c.Revision() != before {
		t.Error("a refused Add changed the catalogue")
	}
	if err := c.Add(archive(5), nil); err != nil {
		t.Error(err)
	}
}

// An entry that Decode would refuse must not get in, and a name that occurs
// twice (borg shows bytes that are not UTF-8 alike) counts once: the last.
func TestAddOddItems(t *testing.T) {
	l := &lists{}
	l.Add(file("ok", 1, 0), file("/abs", 1, 0), file("a/../b", 1, 0), file("a//b", 1, 0), file("", 1, 0), file(".stversions/x", 1, 0),
		file("twice\ufffd", 1, 0), file("twice\ufffd", 2, 0),
		borg.Item{Path: "hard", Type: "h"}, borg.Item{Path: "none"})
	got := at(build(l), 1, "")
	if len(got) != 2 || got[0].Path != "ok" || got[1].Path != "twice\ufffd" || got[1].Size != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestDropEqualsBuild(t *testing.T) {
	all := make([]int, 40)
	for i := range all {
		all[i] = i
	}
	eachSeed(t, func(t *testing.T, l *lists) {
		delete(l.Items, l.Archives[7].Name)
		for name, drop := range map[string][]int{
			"first": {0}, "middle": {20}, "last": {39}, "beside unknown": {6, 8}, "unknown": {7}, "several": {0, 1, 5, 13, 14, 15, 30, 39}, "all": all, "none": {},
		} {
			c := build(l)
			names := []string{"not-there"}
			for _, i := range drop {
				names = append(names, l.Archives[i].Name)
			}
			c.Drop(names...)
			fresh := build(l.Without(drop...))
			if c.Revision() != fresh.Revision() {
				t.Fatalf("%s: other revision than built anew", name)
			}
			if name == "all" && (len(c.States) != 0 || len(slices.Collect(c.All())) != 0) {
				t.Fatal("something is left after dropping all")
			}
			// The order of versions and the lists must be right too.
			a, b := slices.Collect(c.All()), slices.Collect(fresh.All())
			for i := range a {
				a[i].In, b[i].In = nil, nil
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("%s: All differs", name)
			}
			// Adding afterwards still works like building.
			next := borg.Archive{Name: "next", Time: archive(99).Time}
			items := l.Items[l.Archives[20].Name]
			if err := errors.Join(c.Add(next, items), fresh.Add(next, items)); err != nil {
				t.Fatal(err)
			}
			if c.Revision() != fresh.Revision() {
				t.Fatalf("%s: other revision after the next Add", name)
			}
		}
	})
}

func TestSeqIsNeverReused(t *testing.T) {
	l := &lists{}
	l.Add()
	last := l.Add()
	c := build(l)
	c.Drop(last.Name)
	b, err := Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []*Catalogue{c, stored} {
		if err := c.Add(archive(3), nil); err != nil {
			t.Fatal(err)
		}
		if st, ok := c.State(archive(3).Name); !ok || st.Seq != 3 {
			t.Errorf("%+v %v, want number 3", st, ok)
		}
	}
	if _, ok := c.State(last.Name); ok {
		t.Error("dropped state still there")
	}
}

func TestUnknownState(t *testing.T) {
	l := &lists{}
	l.Add(file("stays", 1, 0), file("goes", 1, 0))
	unknown := l.Add()
	l.Add(file("stays", 1, 0))
	delete(l.Items, unknown.Name)
	c := build(l)
	st, ok := c.State(unknown.Name)
	if !ok || !st.Unknown || !st.Time.Equal(unknown.Time) {
		t.Fatalf("%+v %v", st, ok)
	}
	if got := at(c, st.Seq, ""); len(got) != 0 {
		t.Errorf("an unknown state lists %v", got)
	}
	if got := c.Of("stays"); len(got) != 1 || !reflect.DeepEqual(got[0].In, [][2]int{{1, 3}}) {
		t.Errorf("the gap split the range: %+v", got)
	}
	if st, ok := c.Gone("goes", 1); !ok || st.Archive != archive(3).Name {
		t.Errorf("Gone = %+v %v, want the third state", st, ok)
	}
	if st, ok := c.Gone("stays", 1); ok {
		t.Errorf("stays is gone in %+v", st)
	}
	c.Drop(archive(3).Name)
	if st, ok := c.Gone("goes", 1); ok {
		t.Errorf("Gone = %+v, but no known state follows", st)
	}
}

func TestReconcile(t *testing.T) {
	l := &lists{}
	for range 4 {
		l.Add(file("f", 1, 0))
	}
	full := l.Archives
	l.Archives = []borg.Archive{full[0], full[1], full[3]} // the index lacks the third
	c := build(l)
	c.Incomplete = true
	if !c.Reconcile([]borg.Archive{full[3], full[2], full[1]}) {
		t.Error("missing = false, want true")
	}
	if c.Incomplete {
		t.Error("still incomplete")
	}
	delete(l.Items, full[2].Name)
	l.Archives = full[1:]
	if c.Revision() != build(l).Revision() {
		t.Errorf("other revision than built from the repository: %+v", c.States)
	}
	if !c.Reconcile(full[1:]) {
		t.Error("the list is still missing the second time")
	}
	if c.Reconcile([]borg.Archive{full[1], full[3]}) {
		t.Error("missing = true, but every list is there")
	}
	if got := c.Of("f"); len(got) != 1 || len(got[0].In) != 1 {
		t.Errorf("%+v", got)
	}
	// Archives were inserted in the middle: later ones still get in.
	if err := c.Add(archive(5), nil); err != nil {
		t.Fatal(err)
	}
	if st, ok := c.Gone("f", c.Of("f")[0].In[0][1]); !ok || st.Archive != archive(5).Name {
		t.Errorf("Gone = %+v %v", st, ok)
	}
}

// Reconcile gives an unknown state a higher Seq than the known states that
// follow it in time; Gone must go by time.
func TestGoneAfterInsertedState(t *testing.T) {
	l := &lists{}
	l.Add(file("f", 1, 0))
	l.Add()
	l.Add()
	l.Add(file("f", 1, 0))
	l.Add()
	full := l.Archives
	l.Archives = slices.Delete(slices.Clone(full), 1, 2) // the index lacks the second
	c := build(l)
	c.Reconcile(full)
	st, ok := c.State(full[1].Name)
	if !ok || !st.Unknown || st.Seq != 5 {
		t.Fatalf("%+v %v, want an unknown state with number 5", st, ok)
	}
	seq := func(n int) int { st, _ := c.State(full[n-1].Name); return st.Seq }
	for after, want := range map[int]string{seq(1): full[2].Name, st.Seq: full[2].Name, seq(3): full[4].Name, 0: full[2].Name} {
		if got, ok := c.Gone("f", after); !ok || got.Archive != want {
			t.Errorf("after %d: %+v %v, want %s", after, got, ok, want)
		}
	}
	if got, ok := c.Gone("f", seq(5)); ok {
		t.Errorf("after the newest: %+v", got)
	}
	// A state that was dropped meanwhile: the known ones after it count.
	dropped := seq(3)
	c.Drop(full[2].Name)
	if got, ok := c.Gone("f", dropped); !ok || got.Archive != full[4].Name {
		t.Errorf("after a dropped state: %+v %v", got, ok)
	}
	if got, ok := c.Gone("f", 99); ok {
		t.Errorf("after a state that never was: %+v", got)
	}
}

func TestOfFileFolderFile(t *testing.T) {
	l := &lists{}
	l.Add(file("p", 1, 0))
	l.Add(folder("p", 0), file("p/x", 5, 0))
	l.Add(folder("p", 9), file("p/x", 5, 0))
	l.Add(file("p", 2, 0))
	l.Add()
	l.Add(file("p", 1, 0)) // the first content returns
	c := build(l)
	got := c.Of("p")
	for i := range got {
		got[i].Mtime = time.Time{}
	}
	if list := []Version{
		{Path: "p", Type: "-", Size: 1, In: [][2]int{{1, 1}, {6, 6}}},
		{Path: "p", Type: "-", Size: 2, In: [][2]int{{4, 4}}},
		{Path: "p", Type: "d", In: [][2]int{{2, 3}}},
	}; !reflect.DeepEqual(got, list) {
		t.Fatalf("%+v", got)
	}
	if st, ok := c.Gone("p", 1); !ok || st.Seq != 5 {
		t.Errorf("Gone = %+v %v, want the fifth: a folder in between is not gone", st, ok)
	}
	if st, ok := c.Gone("p/x", 2); !ok || st.Seq != 4 {
		t.Errorf("Gone = %+v %v, want the fourth", st, ok)
	}
	if len(c.Of("")) != 0 || len(c.Of("q")) != 0 {
		t.Error("versions of paths that never were")
	}
	if st, ok := c.Gone("", 1); ok {
		t.Errorf("the pool itself is gone in %+v", st)
	}
}

func TestTwoUnicodeForms(t *testing.T) {
	nfc, nfd := "caf\u00e9", "cafe\u0301"
	l := &lists{}
	l.Add(file(nfc, 1, 0), file(nfd, 2, 0))
	l.Add(file(nfc, 1, 0), file(nfd, 3, 0))
	l.Add(file(nfd, 3, 0))
	c := build(l)
	if a, b := c.Of(nfc), c.Of(nfd); len(a) != 1 || a[0].Size != 1 || len(b) != 2 || b[0].Size != 3 || b[1].Size != 2 {
		t.Fatalf("%+v %+v", a, b)
	}
	if st, ok := c.Gone(nfc, 1); !ok || st.Seq != 3 {
		t.Errorf("%+v %v", st, ok)
	}
	if _, ok := c.Gone(nfd, 1); ok {
		t.Error("the other form is not gone")
	}
}

func TestRevision(t *testing.T) {
	variant := func(change func(l *lists)) *Catalogue {
		l := &lists{}
		l.Add(file("f", 1, 0), folder("d", 0), link("l", "f"))
		l.Add(file("f", 1, 0))
		change(l)
		return build(l)
	}
	base := variant(func(*lists) {})
	if r := base.Revision(); len(r) != 16 || strings.Trim(r, "0123456789abcdef") != "" {
		t.Fatalf("revision %q", r)
	}
	if variant(func(l *lists) { l.Items[archive(1).Name][1].Mtime = t0.Add(time.Hour) }).Revision() != base.Revision() {
		t.Error("the time of a folder counts")
	}
	seen := map[string]string{base.Revision(): "base"}
	note := func(name string, c *Catalogue) {
		r := c.Revision()
		if other, ok := seen[r]; ok {
			t.Errorf("%s has the revision of %s", name, other)
		}
		seen[r] = name
	}
	note("size", variant(func(l *lists) { l.Items[archive(1).Name][0].Size = 9 }))
	note("mtime", variant(func(l *lists) { l.Items[archive(1).Name][0].Mtime = t0 }))
	note("target", variant(func(l *lists) { l.Items[archive(1).Name][2].Target = "d" }))
	note("type", variant(func(l *lists) { l.Items[archive(1).Name][2].Type = "-" }))
	note("membership", variant(func(l *lists) { l.Items[archive(2).Name] = nil }))
	note("unknown", variant(func(l *lists) { delete(l.Items, archive(2).Name) }))
	note("state time", variant(func(l *lists) { l.Archives[1].Time = t0.Add(99 * time.Hour) }))
	note("state name", variant(func(l *lists) {
		l.Archives[1].Name = "other"
		l.Items["other"] = l.Items[archive(2).Name]
	}))
	inc := variant(func(*lists) {})
	inc.Incomplete = true
	note("incomplete", inc)
}

// Readers share a catalogue without a lock; -race checks it.
func TestConcurrentReaders(t *testing.T) {
	c := build(cataloguetest.Random(1, 10))
	for range 4 {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			at(c, 3, "a")
			c.Of("a")
			c.Gone("a", 1)
			c.State("docs-003")
			c.Revision()
			if _, err := Encode(c); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestBelow(t *testing.T) {
	l := &cataloguetest.Lists{}
	l.Add(cataloguetest.Folder("a", 0), cataloguetest.File("a/x", 1, 0), cataloguetest.File("a-b", 1, 0), cataloguetest.File("a0", 1, 0))
	l.Add(cataloguetest.Folder("a", 0), cataloguetest.File("a/x", 2, 0), cataloguetest.File("a/y", 1, 0))
	c := Build(l.Archives, l.Read)
	for dir, want := range map[string]string{"": "a a-b a/x a/x a/y a0", "a": "a/x a/x a/y", "a/x": "", "b": ""} {
		var got []string
		for v := range c.Below(dir) {
			got = append(got, v.Path)
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %q, want %q", dir, got, want)
		}
	}
}
