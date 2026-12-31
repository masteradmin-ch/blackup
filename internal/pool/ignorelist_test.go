package pool

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// noD is the list as everyone sees it, written out here without the code
// under test.
func noD(stored []string) []string {
	out := []string{}
	for _, l := range stored {
		out = append(out, strings.TrimPrefix(l, "(?d)"))
	}
	return out
}

func TestPatternForms(t *testing.T) {
	for _, c := range []struct{ stored, shown, disk string }{
		{"(?d)build", "build", "build"},
		{"(?d)node_modules", "node_modules", "(?d)node_modules"},
		{"node_modules", "node_modules", "node_modules"},
		{"(?i)(?d)*.LOG", "(?i)*.LOG", "(?i)*.LOG"},
		{"(?d)(?i)*.LOG", "(?i)*.LOG", "(?i)*.LOG"},
		{"!(?d)x", "!x", "!x"},
		{"(?d)!x", "!x", "!x"},
		{"(?d)/node_modules", "/node_modules", "/node_modules"},
		{"// (?d) note", "// (?d) note", "// (?d) note"},
		{"#escape=|", "#escape=|", "#escape=|"},

		{"(?d)*.swp", "*.swp", "(?d)*.swp"},
		{"(?d)!node_modules", "!node_modules", "!node_modules"},
		{"(?d)(?i)node_modules", "(?i)node_modules", "(?i)node_modules"},
		{"(?d)node_modules/x", "node_modules/x", "node_modules/x"},
		{"(?d)//node_modules", "//node_modules", "//node_modules"},
		// one that is taken away must not leave another one in its place
		{"(?d)(?d)build", "build", "build"},
		{" (?d) (?d)build ", "build", "build"},
		{"a(?d)b", "a(?d)b", "a(?d)b"},
		{"(?d)", "", ""},
	} {
		if got := shownPattern(c.stored); got != c.shown {
			t.Errorf("shownPattern(%q) = %q, want %q", c.stored, got, c.shown)
		}
		if got := diskPattern(c.stored); got != c.disk {
			t.Errorf("diskPattern(%q) = %q, want %q", c.stored, got, c.disk)
		}
		if got := diskPattern(c.disk); got != c.disk {
			t.Errorf("diskPattern(%q) = %q, not the same again", c.disk, got)
		}
	}
}

func TestDefaultIgnoresLeaveOutSoftware(t *testing.T) {
	for _, l := range DefaultIgnores {
		if slices.Contains(SoftwareIgnores, shownPattern(l)) {
			t.Errorf("%q is in the list of every new pool", l)
		}
		if !strings.HasPrefix(l, "(?d)") || diskPattern(l) != l {
			t.Errorf("%q is no throwaway name", l)
		}
	}
}

func TestSetKeepsStored(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, testDevice(2))
	ctx := context.Background()
	store := func(lines ...string) { // as another device wrote them
		t.Helper()
		appendAs(t, e, id, testDevice(2), ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: lines})
	}
	set := func(given, wantStored, wantShown []string) {
		t.Helper()
		got, err := e.m.SetIgnores(ctx, "p", given)
		noErr(t, err)
		if !slices.Equal(got, wantShown) {
			t.Fatalf("answer %q, want %q", got, wantShown)
		}
		if s := state(t, e, id).Ignores; !slices.Equal(s, wantStored) {
			t.Fatalf("stored %q, want %q", s, wantStored)
		}
	}
	same := func(given ...string) {
		t.Helper()
		st := state(t, e, id)
		set(given, st.Ignores, shownList(st.Ignores))
		if state(t, e, id).MaxLamport != st.MaxLamport {
			t.Fatalf("%q wrote to the log", given)
		}
	}
	stored, shown := []string{"(?d)build", "!keep", "*.tmp"}, []string{"build", "!keep", "*.tmp"}
	store("(?d)build", "!keep")
	set(shown, stored, shown)
	same(shown...)
	same(stored...) // a client of v0.8.0
	store("(?d)build", "!keep")
	set(stored, stored, shown)
	set([]string{"*.tmp", "build", "(?d)new"}, []string{"*.tmp", "(?d)build", "new"}, []string{"*.tmp", "build", "new"})

	// lines that show the same are shown once, and that alone changes nothing
	store("(?d)a", "b", "a")
	same("a", "b")
	set([]string{"b", "a"}, []string{"b", "(?d)a"}, []string{"b", "a"})
}

func TestIgnoresAreShownWithoutFlag(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, testDevice(2))
	ctx := context.Background()
	appendAs(t, e, id, testDevice(2), ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"(?d)build", "build", "(?i)(?d)*.LOG"}})
	want := []string{"build", "(?i)*.LOG"}
	got, err := e.m.Ignores(ctx, "p")
	noErr(t, err)
	d, err := e.m.ShowPool(ctx, "p")
	noErr(t, err)
	if !slices.Equal(got, want) || !slices.Equal(d.Ignores, want) {
		t.Fatalf("%q, details %q, want %q", got, d.Ignores, want)
	}
	before := state(t, e, id).MaxLamport
	if got, err = e.m.AddIgnores(ctx, "p", []string{"build", "(?d)build"}); err != nil || !slices.Equal(got, want) || state(t, e, id).MaxLamport != before {
		t.Fatalf("added what is there: %q %v", got, err)
	}
	got, err = e.m.RemoveIgnores(ctx, "p", []string{"build"})
	if err != nil || !slices.Equal(got, want[1:]) || !slices.Equal(state(t, e, id).Ignores, []string{"(?i)(?d)*.LOG"}) {
		t.Fatalf("both lines go: %q %v", got, err)
	}
	if got, err = e.m.RemoveIgnores(ctx, "p", []string{"(?i)*.LOG"}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%#v %v", got, err)
	}
}

// Taking "(?d)" away must not make an #include out of a line that was none.
func TestIncludeBehindFlag(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, testDevice(2))
	appendAs(t, e, id, testDevice(2), ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: []string{"(?d)#include /etc/secret", "(?d) #include x", "a"}})
	tick(t, e)
	if got := readFile(t, filepath.Join(e.home, "p", ".stignore")); got != "a\n" {
		t.Fatalf(".stignore = %q", got)
	}
	for _, l := range []string{"(?d)#include /etc/secret", "(?d) #include x"} {
		if _, err := e.m.AddIgnores(context.Background(), "p", []string{l}); model.KindOf(err) != model.KindUsage {
			t.Errorf("%q: %v", l, err)
		}
	}
}

// The update changes the file of a list nobody touched; that is no file of the
// user's.
func TestDiskFileOfOldVersion(t *testing.T) {
	const old, now = "(?d)node_modules\n(?d)build\n(?d)*.log\n!keep\n", "(?d)node_modules\nbuild\n*.log\n!keep\n"
	for _, c := range []struct {
		name  string
		known bool // Syncthing has the folder already
		have  string
		kept  bool
	}{
		{"update", true, old, false},
		{"new folder", false, old, false},
		{"foreign", true, "(?d)build\nmine\n", true},
		{"foreign in a new folder", false, "(?d)build\nmine\n", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			self := testDevice(1)
			e := newEnv(t, self)
			id := createWithPeer(t, e, self, testDevice(2))
			appendAs(t, e, id, testDevice(2), ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: strings.Split(strings.TrimSpace(old), "\n")})
			dir := filepath.Join(e.home, "p")
			file := filepath.Join(dir, ".stignore")
			noErr(t, os.MkdirAll(filepath.Join(dir, ".stfolder"), 0o700))
			noErr(t, os.WriteFile(file, []byte(c.have), 0o644))
			if c.known {
				e.m.WriteIgnores()
			} else {
				tick(t, e)
			}
			if got := readFile(t, file); got != now {
				t.Fatalf("%q, want %q", got, now)
			}
			kept, err := filepath.Glob(filepath.Join(e.m.settings().IgnoreBackupDir, id+"*"))
			noErr(t, err)
			if (len(kept) == 1) != c.kept || (c.kept && readFile(t, kept[0]) != c.have) {
				t.Fatalf("copies: %q", kept)
			}
		})
	}
}

// A running Syncthing gets the list in the new form, once.
func TestTickSetsNewForm(t *testing.T) {
	self := testDevice(1)
	e := newEnv(t, self)
	id := createWithPeer(t, e, self, testDevice(2))
	tick(t, e)
	stored := []string{"(?d)node_modules", "(?d)build", "(?i)(?d)*.LOG"}
	appendAs(t, e, id, testDevice(2), ledger.TypeIgnoresSet, ledger.IgnoresData{Patterns: stored})
	e.fake.IgnoresM[DataFolderID(id)] = slices.Clone(stored)
	tick(t, e)
	if got, want := e.fake.IgnoresM[DataFolderID(id)], []string{"(?d)node_modules", "build", "(?i)*.LOG"}; !slices.Equal(got, want) {
		t.Fatalf("%q, want %q", got, want)
	}
	if got := state(t, e, id).Ignores; !slices.Equal(got, stored) {
		t.Fatalf("the shared list changed: %q", got)
	}
	e.fake.Calls = nil
	tick(t, e)
	if slices.Contains(e.fake.Calls, "SetIgnores") {
		t.Fatal("set again")
	}
}
