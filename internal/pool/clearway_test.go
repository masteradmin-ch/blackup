package pool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

const ignoredText = "syncing: delete dir: directory has been deleted on a remote device but contains ignored files (see ignore documentation for (?d) prefix)"

// clearEnv is a pool with a real folder and a Syncthing that reports what the
// test says.
type clearEnv struct {
	*env
	id, dir string
	log     *bytes.Buffer
	mono    time.Duration
}

func newClearEnv(t *testing.T, ignores ...string) *clearEnv {
	t.Helper()
	e := newEnv(t, testDevice(1))
	dir := filepath.Join(e.home, "p")
	id := mustCreate(t, e, "p", dir).Pool.ID
	if len(ignores) > 0 {
		_, err := e.m.SetIgnores(context.Background(), "p", ignores)
		noErr(t, err)
	}
	noErr(t, os.Mkdir(filepath.Join(dir, ".stfolder"), 0o755))
	c := &clearEnv{env: e, id: id, dir: dir, log: captureLog(e)}
	c.useMono()
	e.fake.StatusM[c.folder()] = syncthing.FolderStatus{State: "idle"}
	tick(t, e)
	return c
}

func (c *clearEnv) useMono() { c.m.clear.mono = func() time.Duration { return c.mono } }

func (c *clearEnv) folder() string { return DataFolderID(c.id) }

func (c *clearEnv) write(t *testing.T, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		p := filepath.Join(c.dir, rel)
		noErr(t, os.MkdirAll(filepath.Dir(p), 0o755))
		noErr(t, os.WriteFile(p, []byte("content of "+rel), 0o644))
	}
}

// report makes Syncthing report the folders, and know them.
func (c *clearEnv) report(folders ...string) {
	c.fake.ErrorsM[c.folder()] = nil
	for _, f := range folders {
		c.fake.ErrorsM[c.folder()] = append(c.fake.ErrorsM[c.folder()], syncthing.FolderError{Path: f, Error: ignoredText})
		c.know(f)
	}
}

func (c *clearEnv) know(rels ...string) {
	for _, r := range rels {
		c.fake.LocalFileM[c.folder()+"/"+r] = syncthing.FileInfo{Size: 1}
	}
}

// pass is a tick after a while that is long enough for the next step, but not
// for a new set.
func (c *clearEnv) pass(t *testing.T) {
	t.Helper()
	c.clock.Advance(time.Minute)
	tick(t, c.env)
}

// files lists the files in the pool, those in a set as "<set>:path".
func (c *clearEnv) files(t *testing.T) []string {
	t.Helper()
	out := []string{}
	noErr(t, filepath.WalkDir(c.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(c.dir, p)
		if rel == ".stignore" {
			return nil
		}
		if in, ok := strings.CutPrefix(rel, aside.Dir+"/"); ok {
			set, rest, _ := strings.Cut(in, "/")
			rel = set + ":" + rest
			if b, _ := os.ReadFile(p); string(b) != "content of "+rest {
				t.Errorf("%s holds %q", rel, b)
			}
		}
		out = append(out, rel)
		return nil
	}))
	slices.Sort(out)
	return out
}

func (c *clearEnv) want(t *testing.T, want ...string) {
	t.Helper()
	slices.Sort(want)
	if got := c.files(t); !slices.Equal(got, want) {
		t.Fatalf("files:\n got %q\nwant %q\nlog: %s", got, want, c.log)
	}
}

func (c *clearEnv) error(t *testing.T) string {
	t.Helper()
	d, err := c.m.ShowPool(context.Background(), "p")
	noErr(t, err)
	return d.Error
}

func inSet(at time.Time, rel string) string { return aside.SetName(at) + ":" + rel }

func TestClearWay(t *testing.T) {
	t.Run("the second look moves", func(t *testing.T) {
		c := newClearEnv(t, "build", "*.log")
		c.write(t, "House/build/own.txt", "House/my notes.log", "House/sub/build/deep.txt", "House/plan.txt", "Other/build/x")
		c.know("House/plan.txt")
		c.report("House", "House/sub")
		before := c.files(t)
		tick(t, c.env)
		c.clock.Advance(4 * time.Second)
		tick(t, c.env)
		c.want(t, before...)
		c.clock.Advance(time.Second)
		tick(t, c.env)
		at := c.clock.Now()
		c.want(t, inSet(at, "House/build/own.txt"), inSet(at, "House/my notes.log"), inSet(at, "House/sub/build/deep.txt"),
			"House/plan.txt", "Other/build/x")
		if got := c.fake.SubScans; !slices.Equal(got, []string{c.folder() + "/House"}) {
			t.Errorf("scanned %q, want the topmost folder once", got)
		}
		until := at.Add(time.Duration(DefaultKeepVersionsS) * time.Second)
		want := []model.AsideSet{{PoolID: c.id, Pool: "p", Folder: filepath.Join(c.dir, aside.Dir, aside.SetName(at)), Paths: []string{"House"}, At: at, Until: until}}
		if got := c.m.AsideSets(context.Background()); !reflect.DeepEqual(got, want) {
			t.Errorf("sets = %+v\nwant   %+v", got, want)
		}
		if c.error(t) != "" {
			t.Errorf("issue %q", c.error(t))
		}
	})

	t.Run("asks again by itself", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		kicked := make(chan struct{}, 1)
		c.m.d.Kick = func() { kicked <- struct{}{} }
		tick(t, c.env)
		select {
		case <-kicked:
		case <-time.After(clearSettle + 10*time.Second):
			t.Fatal("no kick")
		}
	})

	t.Run("what the scan clears up stays", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		tick(t, c.env)
		c.fake.OnScanSub = func(string, string) { delete(c.fake.ErrorsM, c.folder()) }
		c.pass(t)
		c.want(t, "House/build/x")
	})

	t.Run("a report that comes back is new", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		tick(t, c.env)
		c.report()
		c.pass(t)
		c.report("House")
		c.pass(t)
		c.want(t, "House/build/x")
	})

	t.Run("while Syncthing tries again the report is not gone", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		tick(t, c.env)
		c.report()
		c.fake.StatusM[c.folder()] = syncthing.FolderStatus{State: "syncing"}
		c.pass(t)
		c.report("House")
		c.fake.StatusM[c.folder()] = syncthing.FolderStatus{State: "idle"}
		c.pass(t)
		c.want(t, inSet(c.clock.Now(), "House/build/x"))
	})

	t.Run("other errors", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x", "Shed/build/x")
		c.fake.ErrorsM[c.folder()] = []syncthing.FolderError{
			{Path: "House", Error: "syncing: delete dir: directory has been deleted on a remote device but contains changed files, scheduling scan"},
			{Path: "Shed", Error: "permission denied"}, {Path: "../out", Error: ignoredText}, {Path: "", Error: ignoredText},
		}
		c.pass(t)
		c.pass(t)
		c.want(t, "House/build/x", "Shed/build/x")
		if len(c.fake.SubScans) != 0 {
			t.Errorf("scanned %q", c.fake.SubScans)
		}
	})

	t.Run("entries", func(t *testing.T) {
		c := newClearEnv(t, "build", "gone", "(?d)node_modules", "(?d)*.swp")
		c.write(t, "House/build/x", "House/gone/x", "House/once/x", "House/node_modules/x", "House/a.swp", "House/unreadable/x", "House/.syncthing.x.tmp", "House/new")
		c.report("House")
		c.fake.ErrorsM[c.folder()] = append(c.fake.ErrorsM[c.folder()], syncthing.FolderError{Path: "House/unreadable", Error: "scan: permission denied"})
		c.fake.LocalFileM[c.folder()+"/House/gone"] = syncthing.FileInfo{Ignored: true}
		c.fake.LocalFileM[c.folder()+"/House/once"] = syncthing.FileInfo{Deleted: true}
		tick(t, c.env)
		c.pass(t)
		at := c.clock.Now()
		c.want(t, inSet(at, "House/build/x"), inSet(at, "House/gone/x"), inSet(at, "House/once/x"), inSet(at, "House/new"),
			"House/node_modules/x", "House/a.swp", "House/unreadable/x", "House/.syncthing.x.tmp")
	})

	t.Run("Syncthing does not answer", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		tick(t, c.env)
		for _, call := range []string{"FolderStatus", "FolderErrors", "Ignores", "ScanSub", "LocalFile"} {
			c.fake.Fail[call] = errors.New("no answer")
			c.clock.Advance(time.Minute)
			c.m.clearWay(context.Background(), c.store.Pools())
			c.want(t, "House/build/x")
			if _, left := c.fake.Fail[call]; left {
				t.Errorf("%s was not asked", call)
			}
		}
	})
}

func TestClearWaySets(t *testing.T) {
	c := newClearEnv(t, "build")
	round := func(after time.Duration, folder string) time.Time {
		c.write(t, folder+"/build/x")
		c.report(folder)
		tick(t, c.env)
		c.clock.Advance(after)
		tick(t, c.env)
		return c.clock.Now()
	}
	first := round(time.Minute, "House")
	round(8*time.Minute, "Shed/a") // the same set
	c.want(t, inSet(first, "House/build/x"), inSet(first, "Shed/a/build/x"))
	c.clock.Advance(-3 * time.Minute)
	second := round(30*time.Second, "House") // the name is taken
	c.want(t, inSet(first, "House/build/x"), inSet(first, "Shed/a/build/x"), inSet(second, "House/build/x"))
	third := round(time.Hour, "Shed")
	c.want(t, inSet(first, "House/build/x"), inSet(first, "Shed/a/build/x"), inSet(second, "House/build/x"), inSet(third, "Shed/build/x"))

	var paths [][]string
	for _, s := range c.m.AsideSets(context.Background()) {
		paths = append(paths, s.Paths)
	}
	if want := [][]string{{"Shed"}, {"House"}, {"House", "Shed/a"}}; !reflect.DeepEqual(paths, want) {
		t.Errorf("paths = %q, want %q", paths, want)
	}
}

func TestClearWayExceptions(t *testing.T) {
	c := newClearEnv(t, "!/Work/build/keep.txt", "build", "(?d)node_modules")
	c.write(t, "Work/build/keep.txt", "Work/build/own.txt", "Work/build/deep/er/x", "Work/build/node_modules/x", "Work/dist/build/x")
	c.report("Work")
	c.know("Work/build/keep.txt", "Work/dist")
	tick(t, c.env)
	c.pass(t)
	at := c.clock.Now()
	// node_modules in build goes along: the line "build" comes first.
	c.want(t, "Work/build/keep.txt", "Work/dist/build/x",
		inSet(at, "Work/build/own.txt"), inSet(at, "Work/build/deep/er/x"), inSet(at, "Work/build/node_modules/x"))
	if _, err := os.Stat(filepath.Join(c.dir, "Work/build/deep")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the emptied folder is still in the way: %v", err)
	}
	if c.error(t) != "" {
		t.Errorf("issue %q", c.error(t))
	}
}

// Much work is spread over several ticks, each asks for the next one, and it
// comes to an end.
func TestClearWayBounded(t *testing.T) {
	for name, ignores := range map[string][]string{"whole": {"build", "*.log"}, "file by file": {"!/keep", "build", "*.log"}} {
		t.Run(name, func(t *testing.T) {
			defer func(f, e int) { maxClearFolders, maxClearEntries = f, e }(maxClearFolders, maxClearEntries)
			maxClearFolders, maxClearEntries = 2, 3
			c := newClearEnv(t, ignores...)
			var folders []string
			for i := range 5 {
				f := fmt.Sprintf("House %d", i)
				folders = append(folders, f)
				c.write(t, f+"/a.txt", f+"/build/1", f+"/build/2", f+"/x.log", f+"/y.log")
				c.know(f + "/a.txt")
			}
			c.report(folders...)
			tick(t, c.env)
			c.clock.Advance(clearSettle)
			n := 0
			for more := true; more; n++ {
				if n > 40 {
					t.Fatal("no end")
				}
				kicks := c.kicks.Load()
				c.fake.Calls = nil
				tick(t, c.env)
				more = c.kicks.Load() > kicks
				asked := 0
				for _, call := range c.fake.Calls {
					if call == "LocalFile" {
						asked++
					}
				}
				if asked > 3 {
					t.Fatalf("asked for %d entries in a tick", asked)
				}
			}
			left := slices.DeleteFunc(c.files(t), func(f string) bool { return strings.Contains(f, ":") })
			if len(left) != 5 || n < 5 {
				t.Fatalf("after %d ticks there is %q", n, left)
			}
			if s := c.m.AsideSets(context.Background()); len(s) != 1 || len(s[0].Paths) != 3 || s[0].More != 2 {
				t.Errorf("sets = %+v", s)
			}
		})
	}
}

func TestClearWayStays(t *testing.T) {
	skipIfRoot(t)
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x", "Shed/build/x")
	house := filepath.Join(c.dir, "House")
	noErr(t, os.Chmod(house, 0o555))
	t.Cleanup(func() { os.Chmod(house, 0o755) })
	c.report("House", "Shed")
	tick(t, c.env)
	c.pass(t)
	at := c.clock.Now()
	for range 20 {
		c.pass(t)
		if got := c.error(t); !strings.HasPrefix(got, `cannot keep ignored files of "House": "House/build" cannot be moved aside: `) {
			t.Fatalf("issue = %q", got)
		}
	}
	c.want(t, "House/build/x", inSet(at, "Shed/build/x"))
	if n := strings.Count(c.log.String(), "cannot move ignored files aside"); n != 1 {
		t.Errorf("%d log lines:\n%s", n, c.log)
	}
	if s := c.m.AsideSets(context.Background()); len(s) != 1 || !slices.Equal(s[0].Paths, []string{"Shed"}) {
		t.Errorf("sets = %+v", s)
	}

	noErr(t, os.Chmod(house, 0o755))
	c.clock.Advance(clearRetry)
	tick(t, c.env)
	c.want(t, inSet(c.clock.Now(), "House/build/x"), inSet(at, "Shed/build/x"))
	if got := c.error(t); got != "" {
		t.Errorf("issue still %q", got)
	}
}

// A folder with the rests of an undo that failed is moved at the next try.
func TestClearWayAfterFailedUndo(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/a~20260101-120000.txt.kept")
	c.report("House")
	tick(t, c.env)
	c.pass(t)
	c.want(t, inSet(c.clock.Now(), "House/build/a~20260101-120000.txt.kept"))
}

func TestClearWayPaused(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x")
	c.report("House")
	tick(t, c.env)
	paused := true
	c.m.d.Paused = func() bool { return paused }
	c.pass(t)
	c.pass(t)
	c.want(t, "House/build/x")

	// The pause begins during the run.
	paused = false
	c.fake.OnScanSub = func(string, string) { paused = true }
	c.pass(t)
	c.want(t, "House/build/x")

	paused, c.fake.OnScanSub = false, nil
	c.pass(t)
	c.want(t, inSet(c.clock.Now(), "House/build/x"))
	paused = true
	if s := c.m.AsideSets(context.Background()); len(s) != 1 {
		t.Errorf("sets while paused = %+v", s)
	}
}

func TestClearWayNoMarker(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x")
	c.report("House")
	tick(t, c.env)
	noErr(t, os.Remove(filepath.Join(c.dir, ".stfolder")))
	c.pass(t)
	c.pass(t)
	c.want(t, "House/build/x")
}

func TestClearWayLeaving(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x")
	c.report("House")
	tick(t, c.env)
	c.fake.OnScanSub = func(string, string) {
		p, _ := c.store.Get(c.id)
		p.Status = store.StatusLeaving
		noErr(t, c.store.Put(p))
	}
	c.pass(t)
	c.pass(t)
	c.want(t, "House/build/x")
}

// putSet makes a set as clearWay would have at the time.
func (c *clearEnv) putSet(t *testing.T, at time.Time) string {
	t.Helper()
	name := aside.SetName(at)
	p := filepath.Join(c.dir, aside.Dir, name, "House", "x")
	noErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
	noErr(t, os.WriteFile(p, []byte("content of House/x"), 0o600))
	return name + ":House/x"
}

func (c *clearEnv) later(t *testing.T, d time.Duration) {
	t.Helper()
	c.clock.Advance(d)
	c.mono += d
	tick(t, c.env)
}

func TestSweepDays(t *testing.T) {
	for days, kept := range map[int]int{7: 7, 30: 30, 0: 7} {
		t.Run(fmt.Sprint(days), func(t *testing.T) {
			c := newClearEnv(t)
			s := days * 24 * 3600
			_, err := c.m.SetPoolSettings(context.Background(), "p", model.PoolSettingsPatch{KeepVersionsS: &s})
			noErr(t, err)
			keep := time.Duration(kept) * 24 * time.Hour
			start := c.clock.Now()
			old := c.putSet(t, start.Add(time.Hour-keep))
			young := c.putSet(t, start.Add(time.Hour-keep+time.Second))
			sets := c.m.AsideSets(context.Background())
			if len(sets) != 2 || !sets[1].Until.Equal(start.Add(time.Hour)) {
				t.Errorf("sets = %+v", sets)
			}
			c.later(t, time.Hour-time.Second)
			c.want(t, old, young)
			c.later(t, time.Second)
			c.want(t, young)
			c.later(t, time.Second) // once an hour
			c.want(t, young)
			c.later(t, time.Hour)
			c.want(t)
		})
	}
}

func TestSweepClock(t *testing.T) {
	c := newClearEnv(t)
	set := c.putSet(t, c.clock.Now())
	ancient := c.putSet(t, c.clock.Now().AddDate(-1, 0, 0))
	// The first look after a start deletes nothing, whatever the clock says.
	c.reopen(t)
	c.useMono()
	tick(t, c.env)
	c.want(t, set, ancient)
	// The clock jumps ahead, and back before the next look.
	c.clock.Advance(365 * 24 * time.Hour)
	c.mono += time.Hour
	tick(t, c.env)
	c.want(t, set)
	c.clock.Advance(-365 * 24 * time.Hour)
	c.later(t, time.Hour)
	c.want(t, set)
}

func TestAsideRecords(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "Work/House/build/x")
	c.report("Work/House")
	tick(t, c.env)
	c.pass(t)
	at := c.clock.Now()
	paths := func() []string {
		t.Helper()
		sets := c.m.AsideSets(context.Background())
		if len(sets) != 1 {
			t.Fatalf("sets = %+v", sets)
		}
		return sets[0].Paths
	}
	c.reopen(t)
	if got := paths(); !slices.Equal(got, []string{"Work/House"}) {
		t.Errorf("after a restart: %q", got)
	}
	noErr(t, os.WriteFile(c.paths.AsideFile(), []byte("{broken"), 0o600))
	c.reopen(t)
	if got := paths(); !slices.Equal(got, []string{"Work"}) {
		t.Errorf("without the record: %q", got)
	}

	// Records go with their set, but not when the disk is not there.
	c.m.clear.records.add(c.id, aside.SetName(at), "Work/House")
	c.m.clear.records.add(c.id, "20200101-000000", "old")
	c.m.clear.records.add("gone", "20200101-000000", "old")
	marker := filepath.Join(c.dir, ".stfolder")
	noErr(t, os.Remove(marker))
	c.reopen(t)
	c.useMono()
	tick(t, c.env)
	if got := c.m.clear.records.get(c.id, "20200101-000000"); len(got) != 1 {
		t.Error("record lost while the folder was not there")
	}
	if got := c.m.clear.records.get("gone", "20200101-000000"); len(got) != 0 {
		t.Error("record of an unknown pool kept")
	}
	noErr(t, os.Mkdir(marker, 0o755))
	c.later(t, time.Hour)
	b, err := os.ReadFile(c.paths.AsideFile())
	noErr(t, err)
	if strings.Contains(string(b), "20200101") || !strings.Contains(string(b), aside.SetName(at)) {
		t.Errorf("records: %s", b)
	}
}

func TestSyncthingDeletes(t *testing.T) {
	for _, tc := range []struct {
		lines, rel string
		want       bool
	}{
		{"(?d)node_modules", "node_modules", true},
		{"build,(?d)node_modules", "node_modules", true},
		{"(?d)*.swp", "a.swp", true},
		{"// a comment,,(?d).venv", ".venv", true},
		{"node_modules", "node_modules", false},
		{"/House/node_modules,(?d)node_modules", "node_modules", false}, // the first line counts
		{"*_modules,(?d)node_modules", "node_modules", false},
		{"(?i)NODE_modules,(?d)node_modules", "node_modules", false},
		{"/House/**,(?d)node_modules", "node_modules", false},
		{"{a,node_modules},(?d)node_modules", "node_modules", false},
		{"!node_modules,(?d)node_modules", "node_modules", false},
		{"#escape=|,(?d)node_modules", "node_modules", false},
		{"build,(?d)node_modules", "build/node_modules", false},
		{"(?d)node_modules,build", "build/node_modules", true},
		{"(?d)build", "build", false}, // never written by blackup
	} {
		if got := syncthingDeletes(strings.Split(tc.lines, ","), strings.Split(tc.rel, "/")); got != tc.want {
			t.Errorf("%q for %q = %v", tc.lines, tc.rel, got)
		}
	}
}

func TestHasExceptions(t *testing.T) {
	for line, want := range map[string]bool{"build": false, "!keep": true, "(?i)!keep": true, "#include x": true, "// !x": false, "a!": false} {
		if got := hasExceptions([]string{"x", line}); got != want {
			t.Errorf("%q = %v", line, got)
		}
	}
}
