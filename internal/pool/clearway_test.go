package pool

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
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
	"github.com/masteradmin-ch/blackup/internal/versions"
)

const ignoredText = "syncing: delete dir: directory has been deleted on a remote device but contains ignored files (see ignore documentation for (?d) prefix)"

// clearEnv is a pool with a real folder and a Syncthing that reports what the
// test says.
type clearEnv struct {
	*env
	id, dir string
	log     *bytes.Buffer
	boot    time.Duration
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
	c.useBoot()
	e.fake.StatusM[c.folder()] = syncthing.FolderStatus{State: "idle"}
	tick(t, e)
	return c
}

func (c *clearEnv) useBoot() { c.m.clear.boot = func() time.Duration { return c.boot } }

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
		c.fake.LocalFileM[c.folder()+"/"+r] = syncthing.FileInfo{Name: r, Size: 1}
	}
}

// scans are the folders that were scanned, without the look at whether Syncthing
// came to the end of it.
func (c *clearEnv) scans() []string {
	return slices.DeleteFunc(slices.Clone(c.fake.SubScans), func(s string) bool { return strings.HasSuffix(s, "/.stfolder") })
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

// sets are the sets of the pool, which must be known.
func (c *clearEnv) sets() []model.AsideSet {
	sets, unknown := c.m.AsideSets(context.Background())
	if len(unknown) != 0 {
		panic("the pool could not be judged")
	}
	return sets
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
		if got := c.scans(); !slices.Equal(got, []string{c.folder() + "/House"}) {
			t.Errorf("scanned %q, want the topmost folder once", got)
		}
		until := at.Add(time.Duration(DefaultKeepVersionsS) * time.Second)
		want := []model.AsideSet{{PoolID: c.id, Pool: "p", Folder: filepath.Join(c.dir, aside.Dir, aside.SetName(at)), Paths: []string{"House"}, At: at, Until: until}}
		if got := c.sets(); !reflect.DeepEqual(got, want) {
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
		c := newClearEnv(t, "build", "gone")
		c.write(t, "House/build/x", "House/gone/x", "House/once/x", "House/elsewhere/x", "House/unreadable/x", "House/.syncthing.x.tmp", "House/new")
		c.report("House")
		c.fake.ErrorsM[c.folder()] = append(c.fake.ErrorsM[c.folder()], syncthing.FolderError{Path: "House/unreadable", Error: "scan: permission denied"})
		c.fake.LocalFileM[c.folder()+"/House/gone"] = syncthing.FileInfo{Name: "House/gone", Ignored: true}
		c.fake.LocalFileM[c.folder()+"/House/once"] = syncthing.FileInfo{Name: "House/once", Deleted: true}
		c.fake.LocalFileM[c.folder()+"/House/elsewhere"] = syncthing.FileInfo{} // only others have it
		tick(t, c.env)
		c.pass(t)
		at := c.clock.Now()
		c.want(t, inSet(at, "House/build/x"), inSet(at, "House/gone/x"), inSet(at, "House/once/x"), inSet(at, "House/elsewhere/x"), inSet(at, "House/new"),
			"House/unreadable/x", "House/.syncthing.x.tmp")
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

// What is written after Syncthing walked through the folder is unknown to it, but
// not because it is ignored. It stays until a scan has seen it.
func TestClearWayWrittenDuringTheScan(t *testing.T) {
	for name, ignores := range map[string][]string{"whole": {"build", "*.log"}, "file by file": {"!/keep", "build", "*.log"}} {
		t.Run(name, func(t *testing.T) {
			c := newClearEnv(t, ignores...)
			c.write(t, "House/build/own.txt", "House/a.log", "House/sub/build/x")
			c.report("House", "House/sub")
			tick(t, c.env)
			late := []string{"House/plan.txt", "House/garden/tree.txt", "House/garden/deep/er.txt", "House/sub/new.txt"}
			c.fake.OnScanSub = func(_, sub string) {
				if sub != "House" {
					return
				}
				c.write(t, late...)
				// the same name, but another file
				noErr(t, os.WriteFile(filepath.Join(c.dir, "tmp"), []byte("content of House/a.log"), 0o644))
				noErr(t, os.Rename(filepath.Join(c.dir, "tmp"), filepath.Join(c.dir, "House/a.log")))
			}
			c.pass(t)
			first := c.clock.Now()
			c.want(t, append(slices.Clone(late), "House/a.log", inSet(first, "House/build/own.txt"), inSet(first, "House/sub/build/x"))...)
			// The next scan knows them.
			c.fake.OnScanSub = func(string, string) { c.know(append(late, "House/garden", "House/garden/deep")...) }
			c.pass(t)
			c.want(t, append(slices.Clone(late), inSet(first, "House/a.log"), inSet(first, "House/build/own.txt"), inSet(first, "House/sub/build/x"))...)
			if c.error(t) != "" {
				t.Errorf("issue %q", c.error(t))
			}
		})
	}
	// below an ignored folder that is entered
	t.Run("exception", func(t *testing.T) {
		c := newClearEnv(t, "!/House/build/keep*", "build")
		c.write(t, "House/build/own.txt", "House/build/deep/x")
		c.report("House")
		tick(t, c.env)
		late := []string{"House/build/keep.txt", "House/build/deep/late", "House/build/keepers/y"}
		c.fake.OnScanSub = func(_, sub string) {
			if sub == "House" {
				c.write(t, late...)
			}
		}
		c.pass(t)
		at := c.clock.Now()
		c.want(t, append(late, inSet(at, "House/build/own.txt"), inSet(at, "House/build/deep/x"))...)
	})
}

// A restore into the folder while it is cleared: nothing of it may land in the set.
func TestClearWayRestoreDuringTheScan(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/own.txt")
	c.report("House")
	tick(t, c.env)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	var restored []string
	for i := range 20 {
		rel := fmt.Sprintf("House/%d/%d.txt", i%4, i)
		restored = append(restored, rel)
		body := "content of " + rel
		noErr(t, tw.WriteHeader(&tar.Header{Name: rel, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body)), ModTime: time.Unix(1e9, 0)}))
		_, err := tw.Write([]byte(body))
		noErr(t, err)
	}
	noErr(t, tw.Close())
	c.fake.OnScanSub = func(_, sub string) {
		if sub != "House" {
			return
		}
		sum, err := versions.Extract(&buf, c.dir, versions.ExtractOptions{InPlace: true})
		if err != nil || len(sum.Skipped) != 0 {
			t.Errorf("%+v %v", sum, err)
		}
	}
	c.pass(t)
	c.want(t, append(restored, inSet(c.clock.Now(), "House/build/own.txt"))...)
}

// Syncthing may cut a scan short without an error when it starts the folder anew.
// Then it takes no other scan either. A folder it could not read says nothing.
func TestClearWayScanNotComplete(t *testing.T) {
	t.Run("cut short", func(t *testing.T) {
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x", "House/not known yet")
		c.report("House")
		tick(t, c.env)
		c.fake.OnScanSub = func(_, sub string) {
			if sub == "House" {
				c.fake.Fail["ScanSub"] = errors.New("context canceled")
			}
		}
		c.pass(t)
		c.want(t, "House/build/x", "House/not known yet")
	})
	for _, at := range []string{"Work", "Work/House"} {
		t.Run("error for "+at, func(t *testing.T) {
			c := newClearEnv(t, "build")
			c.write(t, "Work/House/build/x")
			c.report("Work/House")
			c.fake.ErrorsM[c.folder()] = append(c.fake.ErrorsM[c.folder()], syncthing.FolderError{Path: at, Error: "scan: permission denied"})
			tick(t, c.env)
			c.pass(t)
			c.want(t, "Work/House/build/x")
			if got := c.error(t); !strings.Contains(got, "permission denied") {
				t.Errorf("issue = %q", got)
			}
		})
		// What Syncthing could not sync there does not concern the scan.
		t.Run("not synced: "+at, func(t *testing.T) {
			c := newClearEnv(t, "build")
			c.write(t, "Work/House/build/x")
			c.report("Work/House")
			c.fake.ErrorsM[c.folder()] = append(c.fake.ErrorsM[c.folder()],
				syncthing.FolderError{Path: at, Error: "syncing: delete dir: directory has been deleted on a remote device but contains changed files, scheduling scan"})
			tick(t, c.env)
			c.pass(t)
			c.want(t, inSet(c.clock.Now(), "Work/House/build/x"))
			if got := c.error(t); got != "" {
				t.Errorf("issue = %q", got)
			}
		})
	}
}

// An exception that comes during the scan counts: nothing is moved whole by the old
// list, and the next tick goes by the new one.
func TestClearWayListChangesDuringTheScan(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/own.txt", "House/build/keep.txt")
	c.report("House")
	tick(t, c.env)
	c.fake.OnScanSub = func(_, sub string) {
		if sub == "House" {
			c.fake.IgnoresM[c.folder()] = []string{"!/House/build/keep.txt", "build"}
		}
	}
	kicks := c.kicks.Load()
	c.clock.Advance(time.Minute)
	c.m.clearWay(context.Background(), c.store.Pools())
	c.want(t, "House/build/own.txt", "House/build/keep.txt")
	if c.kicks.Load() == kicks {
		t.Error("no next tick asked for")
	}
	c.know("House/build/keep.txt")
	c.m.clearWay(context.Background(), c.store.Pools())
	c.want(t, "House/build/keep.txt", inSet(c.clock.Now(), "House/build/own.txt"))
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
	for _, s := range c.sets() {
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
			if s := c.sets(); len(s) != 1 || len(s[0].Paths) != 3 || s[0].More != 2 {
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
	if s := c.sets(); len(s) != 1 || !slices.Equal(s[0].Paths, []string{"Shed"}) {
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
	if s := c.sets(); len(s) != 1 {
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
	c.boot += d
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
			sets := c.sets()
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

func TestStrictClock(t *testing.T) {
	const day, year = 24 * time.Hour, 365 * 24 * time.Hour
	start := time.Date(2026, 9, 27, 12, 0, 0, 0, time.UTC)
	type step struct {
		pass  time.Duration // since the last look, for real
		looks int
		wrong time.Duration // of the device's clock
		want  time.Duration // error of the result, at every one of these looks
	}
	for name, steps := range map[string][]step{
		"right":             {{time.Minute, 5000, 0, 0}},
		"ahead for a while": {{time.Hour, 2, 0, 0}, {time.Hour, 23, year, 0}, {time.Hour, 50, 0, 0}},
		"ahead twice":       {{time.Hour, 2, 0, 0}, {time.Hour, 20, year, 0}, {time.Hour, 1, 0, 0}, {time.Hour, 20, year, 0}},
		// after a day it goes forward by what it was ahead all the time
		"ahead more and more": {{time.Hour, 20, day, 0}, {time.Hour, 4, 2 * day, 0}, {time.Hour, 16, 2 * day, day}, {time.Hour, 9, 3 * day, day}, {time.Hour, 5, 3 * day, 2 * day}},
		"ahead less and less": {{time.Hour, 20, 2 * day, 0}, {time.Hour, 4, day, 0}, {time.Hour, 5, day, day}},
		"a jump while behind": {{time.Hour, 1, -day, -day}, {time.Hour, 20, 0, -day}, {time.Hour, 4, year, -day}, {time.Hour, 24, year, 0}, {time.Hour, 5, 0, 0}},
		"ahead for good":      {{time.Hour, 24, year, 0}, {time.Hour, 5, year, year}, {time.Hour, 5, 0, 0}},
		"behind":              {{time.Hour, 5, -year, -year}, {time.Hour, 24, 0, -year}, {time.Hour, 5, 0, 0}},
		"sleep":               {{time.Hour, 2, 0, 0}, {10 * day, 1, 0, 0}, {time.Hour, 2, 0, 0}},
		"reading them takes":  {{time.Hour, 50, 40 * time.Millisecond, 0}, {time.Hour, 20, year, 0}},
	} {
		t.Run(name, func(t *testing.T) {
			var c strictClock
			real, boot := start, 5*time.Hour
			c.now(real, boot)
			for i, s := range steps {
				for n := range s.looks {
					real, boot = real.Add(s.pass), boot+s.pass
					if got := c.now(real.Add(s.wrong), boot).Sub(real); got != s.want {
						t.Fatalf("step %d, look %d: wrong by %v, want %v", i, n, got, s.want)
					}
				}
			}
		})
	}
	// The usual case: the first look is at a wrong time, before it is set.
	var c strictClock
	c.now(start.Add(-year), 0)
	for h := range 24 {
		if got := c.now(start.Add(time.Duration(h)*time.Hour), time.Duration(h)*time.Hour); got.After(start.Add(-year + day)) {
			t.Fatalf("believed after %d hours", h)
		}
	}
	if got := c.now(start.Add(day), day); !got.Equal(start.Add(day)) {
		t.Fatalf("behind for good: %v", got)
	}
}

// The time since boot does not count the hours in which the host pauses the
// machine every night. The clock stays behind by a few days at most, and is never
// ahead.
func TestStrictClockPausedNightly(t *testing.T) {
	var c strictClock
	real, boot := time.Date(2026, 9, 27, 8, 0, 0, 0, time.UTC), time.Duration(0)
	c.now(real, boot)
	for d := range 60 {
		real = real.Add(8 * time.Hour)
		for range 16 {
			real, boot = real.Add(time.Hour), boot+time.Hour
			if got := real.Sub(c.now(real, boot)); got < 0 || got > 48*time.Hour {
				t.Fatalf("day %d: behind by %v", d, got)
			}
		}
	}
}

func TestSinceBoot(t *testing.T) {
	a := sinceBoot()
	time.Sleep(2 * time.Millisecond)
	if b := sinceBoot(); a <= 0 || b-a < time.Millisecond || b-a > time.Minute {
		t.Fatalf("%v, then %v", a, b)
	}
}

func TestSweepClock(t *testing.T) {
	c := newClearEnv(t)
	set := c.putSet(t, c.clock.Now())
	ancient := c.putSet(t, c.clock.Now().AddDate(-1, 0, 0))
	// The first look after a start deletes nothing, whatever the clock says.
	c.reopen(t)
	c.useBoot()
	tick(t, c.env)
	c.want(t, set, ancient)
	// The clock is ahead for some looks.
	c.clock.Advance(365 * 24 * time.Hour)
	for range 5 {
		c.later(t, time.Hour)
		c.want(t, set)
	}
	c.clock.Advance(-365 * 24 * time.Hour)
	c.later(t, time.Hour)
	c.want(t, set)
	c.later(t, 7*24*time.Hour) // asleep
	c.want(t)
}

// The hour counts for each pool, from its own last look.
func TestSweepSkippedPool(t *testing.T) {
	c := newClearEnv(t)
	marker := filepath.Join(c.dir, ".stfolder")
	c.later(t, 30*time.Minute)
	old := c.putSet(t, c.clock.Now().AddDate(0, 0, -8))
	noErr(t, os.Remove(marker))
	c.later(t, 45*time.Minute)
	c.want(t, old)
	noErr(t, os.Mkdir(marker, 0o755))
	c.later(t, time.Minute)
	c.want(t)
}

// A pause that begins between two sets ends the sweep; it goes on afterwards.
func TestSweepPaused(t *testing.T) {
	c := newClearEnv(t)
	c.putSet(t, c.clock.Now().AddDate(0, 0, -9))
	second := c.putSet(t, c.clock.Now().AddDate(0, 0, -8)) // the hint names the newest
	paused := false
	c.m.d.Paused = func() bool {
		entries, _ := os.ReadDir(filepath.Join(c.dir, aside.Dir))
		return paused && len(entries) < 2
	}
	paused = true
	c.later(t, time.Hour)
	c.want(t, second)
	paused = false
	c.later(t, time.Second)
	c.want(t)
}

// A pause in the middle of a set: the rest goes at the next tick, and what is said
// about the set stays the same meanwhile.
func TestSweepPausedInASet(t *testing.T) {
	c := newClearEnv(t)
	at := c.clock.Now().AddDate(0, 0, -8)
	in := path.Join(aside.Dir, aside.SetName(at))
	c.write(t, in+"/House/a/x", in+"/House/b/x", in+"/House/c/x")
	c.m.clear.records.add(c.id, aside.SetName(at), "House")
	before := c.sets()
	left := func() (n int) {
		for _, d := range []string{"a", "b", "c"} {
			if _, err := os.Stat(filepath.Join(c.dir, in, "House", d, "x")); err == nil {
				n++
			}
		}
		return n
	}
	paused := true
	c.m.d.Paused = func() bool { return paused && left() < 3 }
	c.later(t, time.Hour)
	if n := left(); n != 2 {
		t.Fatalf("%d files left, want 2", n)
	}
	if got := c.sets(); !reflect.DeepEqual(got, before) {
		t.Errorf("sets = %+v, before %+v", got, before)
	}
	if strings.Contains(c.log.String(), "cannot delete") {
		t.Errorf("log: %s", c.log)
	}
	paused = false
	c.later(t, time.Second)
	c.want(t)
}

func TestFinishAsideSets(t *testing.T) {
	const bare = "House/build/a~20260101-120000.txt"
	t.Run("after a crash", func(t *testing.T) {
		c := newClearEnv(t)
		at := c.clock.Now()
		p := filepath.Join(c.dir, aside.Dir, aside.SetName(at), bare)
		noErr(t, os.MkdirAll(filepath.Dir(p), 0o700))
		noErr(t, os.WriteFile(p, []byte("x"), 0o600))
		c.reopen(t)
		tick(t, c.env)
		if b, err := os.ReadFile(p + ".kept"); err != nil || string(b) != "x" {
			t.Fatal(err)
		}
	})
	t.Run("after a move that was not finished", func(t *testing.T) {
		defer func() { moveAside, finishSet = aside.Move, aside.FinishSet }()
		boom := errors.New("no suffix")
		moveAside = func(root *os.Root, set, rel string) error {
			if err := aside.Move(root, set, rel); err != nil {
				return err
			}
			return boom
		}
		tries, fails := 0, true
		finishSet = func(root *os.Root, set string) error {
			tries++
			if fails {
				return boom
			}
			return aside.FinishSet(root, set)
		}
		c := newClearEnv(t, "build")
		c.write(t, "House/build/x")
		c.report("House")
		tick(t, c.env)
		c.pass(t)
		c.want(t, inSet(c.clock.Now(), "House/build/x"))
		if s := c.sets(); len(s) != 1 || !slices.Equal(s[0].Paths, []string{"House"}) {
			t.Errorf("sets = %+v", s)
		}
		c.report()
		for range 19 {
			c.pass(t)
		}
		if got := c.error(t); !strings.Contains(got, "not safe yet: no suffix") || tries != 2 {
			t.Errorf("issue = %q after %d tries", got, tries)
		}
		if n := strings.Count(c.log.String(), "not safe yet"); n != 1 {
			t.Errorf("%d log lines", n)
		}
		fails = false
		c.pass(t)
		c.pass(t)
		if got := c.error(t); got != "" || tries != 3 {
			t.Errorf("issue = %q after %d tries", got, tries)
		}
	})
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
		sets := c.sets()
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
	c.useBoot()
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

// The list of a pool made by v0.8.0: "build" stands before ".next", so that
// Syncthing may delete .next, but not build in it, and so neither of them.
func TestClearWayThrowaway(t *testing.T) {
	old := []string{"(?d)node_modules", "(?d)target", "(?d)dist", "(?d)build", "(?d).next", "(?d).cache", "(?d)*.swp"}
	for name, list := range map[string][]string{"whole": old, "file by file": append([]string{"!/Other/keep"}, old...)} {
		t.Run(name, func(t *testing.T) {
			c := newClearEnv(t, list...)
			c.write(t, "House/.next/build/x", "House/.cache/y", "House/a.swp")
			c.report("House")
			tick(t, c.env)
			c.pass(t)
			at := c.clock.Now()
			c.want(t, inSet(at, "House/.next/build/x"), inSet(at, "House/.cache/y"), inSet(at, "House/a.swp"))
			if left, _ := os.ReadDir(filepath.Join(c.dir, "House")); len(left) != 0 {
				t.Errorf("left in House: %v", left)
			}
		})
	}
}

// A program writes its file again as soon as it is gone.
func TestClearWayWrittenAgain(t *testing.T) {
	c := newClearEnv(t, "build")
	c.report("House")
	tick(t, c.env)
	for range 120 {
		c.write(t, "House/build/x")
		c.clock.Advance(30 * time.Second)
		tick(t, c.env)
	}
	// 0.5, 1, 2, 4, 8 and then 10 minutes apart
	if sets := c.sets(); len(sets) < 6 || len(sets) > 10 {
		t.Errorf("%d sets in an hour", len(sets))
	} else {
		for _, s := range sets {
			if !slices.Equal(s.Paths, []string{"House"}) {
				t.Errorf("set %s names %q", s.Folder, s.Paths)
			}
		}
	}
	if n := strings.Count(c.log.String(), "moving ignored files out"); n != 1 {
		t.Errorf("%d log lines", n)
	}
}

// Files go into two sets in one pass; both name the folder.
func TestClearWayTwoSets(t *testing.T) {
	c := newClearEnv(t, "a", "b")
	c.write(t, "House/a", "House/b")
	c.report("House")
	tick(t, c.env)
	c.clock.Advance(time.Minute)
	taken := aside.SetName(c.clock.Now().Add(-10 * time.Second))
	c.write(t, filepath.Join(aside.Dir, taken, "House/b"))
	noErr(t, os.WriteFile(filepath.Join(c.dir, aside.Dir, taken, "House/b"), []byte("content of House/b"), 0o600))
	tick(t, c.env)
	sets := c.sets()
	if len(sets) != 2 || !slices.Equal(sets[0].Paths, []string{"House"}) || !slices.Equal(sets[1].Paths, []string{"House"}) {
		t.Fatalf("sets = %+v", sets)
	}
	if got := c.m.clear.records.get(c.id, taken); !slices.Equal(got, []string{"House"}) {
		t.Errorf("record of the first set: %q", got)
	}
}

// Without a record of the reported folder, "unknown" says nothing about what is
// in it.
func TestClearWayUnknownFolder(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x")
	c.report("House")
	delete(c.fake.LocalFileM, c.folder()+"/House")
	tick(t, c.env)
	c.pass(t)
	c.pass(t)
	c.want(t, "House/build/x")
}

// The report stays although there is nothing to move and nothing failed.
func TestClearWayNothingFound(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/known.txt", "House/build/x")
	c.know("House/known.txt")
	c.report("House")
	tick(t, c.env)
	c.pass(t)
	for range 119 {
		c.pass(t)
	}
	if got := c.error(t); got != "" {
		t.Fatalf("issue within 2 h of the last move: %q", got)
	}
	for range 30 {
		c.pass(t)
	}
	if got := c.error(t); !strings.Contains(got, `"House"`) {
		t.Fatalf("issue = %q", got)
	}
	if n := strings.Count(c.log.String(), "level=ERROR"); n != 1 {
		t.Errorf("%d log lines:\n%s", n, c.log)
	}
	c.report()
	c.pass(t)
	if got := c.error(t); got != "" {
		t.Errorf("issue still %q", got)
	}
}

// slowScan is a Syncthing that needs a while for the scan of some folders.
type slowScan struct {
	syncthing.API
	takes map[string]time.Duration
}

func (s slowScan) ScanSub(ctx context.Context, folder, sub string) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.takes[sub]):
		return s.API.ScanSub(ctx, folder, sub)
	}
}

func shortScans(t *testing.T, d time.Duration) {
	before := scanTimeout
	t.Cleanup(func() { scanTimeout = before })
	scanTimeout = d
}

// A folder whose scan takes most of the time is cleared, although there is not
// enough left for the next one. That one is not blamed and has its turn at once,
// and old sets are deleted all the same.
func TestClearWaySlowScans(t *testing.T) {
	shortScans(t, 3*time.Second)
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x", "Shed/build/x", "Yard/build/x")
	c.report("House", "Shed", "Yard")
	c.later(t, time.Hour-time.Minute)
	old := c.putSet(t, c.clock.Now().AddDate(0, 0, -8))
	c.m.d.API = slowScan{c.fake, map[string]time.Duration{"House": 2500 * time.Millisecond, "Shed": time.Hour}}
	c.want(t, "House/build/x", "Shed/build/x", "Yard/build/x", old)

	kicks := c.kicks.Load()
	c.later(t, time.Minute)
	first := inSet(c.clock.Now(), "House/build/x")
	c.want(t, first, "Shed/build/x", "Yard/build/x")
	if got := c.error(t); got != "" {
		t.Errorf("blamed: %q", got)
	}
	if c.kicks.Load() == kicks {
		t.Error("no next tick asked for")
	}

	kicks = c.kicks.Load()
	c.later(t, time.Second)
	if got := c.error(t); !strings.HasPrefix(got, `cannot keep ignored files of "Shed": `) || strings.Contains(got, "Yard") {
		t.Errorf("issue = %q", got)
	}
	if c.kicks.Load() == kicks {
		t.Error("no next tick asked for")
	}
	c.later(t, time.Second)
	c.want(t, first, "Shed/build/x", strings.Replace(first, "House", "Yard", 1))
}

// Four folders, with time for the scan of one in each tick: the first is due again
// before the last had its turn.
func TestClearWaySlowScansTakeTurns(t *testing.T) {
	shortScans(t, time.Second)
	c := newClearEnv(t, "build")
	folders, takes := []string{"A", "B", "C", "D"}, map[string]time.Duration{}
	for _, f := range folders {
		c.write(t, f+"/build/x")
		takes[f] = 800 * time.Millisecond
	}
	c.report(folders...)
	tick(t, c.env)
	c.m.d.API = slowScan{c.fake, takes}
	for range folders {
		c.clock.Advance(40 * time.Second)
		tick(t, c.env)
	}
	var want []string
	for _, f := range folders {
		want = append(want, c.folder()+"/"+f)
	}
	if got := c.scans(); !slices.Equal(got, want) {
		t.Errorf("scanned %q, want %q", got, want)
	}
}

// The same for the number of folders in a tick.
func TestClearWayFoldersTakeTurns(t *testing.T) {
	defer func(f int) { maxClearFolders = f }(maxClearFolders)
	maxClearFolders = 1
	c := newClearEnv(t, "build")
	c.write(t, "A/build/x", "B/build/x", "C/build/x")
	c.report("A", "B", "C")
	tick(t, c.env)
	for range 3 {
		c.clock.Advance(40 * time.Second)
		tick(t, c.env)
	}
	if left := slices.DeleteFunc(c.files(t), func(f string) bool { return strings.Contains(f, ":") }); len(left) != 0 {
		t.Errorf("left: %q", left)
	}
}

// After a long pause the pass that is due comes before any complaint.
func TestClearWayAfterLongPause(t *testing.T) {
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x")
	c.report("House")
	tick(t, c.env)
	c.clock.Advance(3 * time.Hour)
	tick(t, c.env)
	c.want(t, inSet(c.clock.Now(), "House/build/x"))
	if strings.Contains(c.log.String(), "none was found") || c.error(t) != "" {
		t.Errorf("issue %q, log:\n%s", c.error(t), c.log)
	}
}

func TestClearWayScanTimeout(t *testing.T) {
	shortScans(t, 300*time.Millisecond)
	c := newClearEnv(t, "build")
	c.write(t, "House/build/x", "Shed/build/x")
	c.report("House", "Shed")
	tick(t, c.env)
	c.m.d.API = slowScan{c.fake, map[string]time.Duration{"House": time.Hour}}
	c.pass(t)
	if got := c.error(t); !strings.HasPrefix(got, `cannot keep ignored files of "House": `) || strings.Contains(got, "Shed") {
		t.Errorf("issue = %q", got)
	}
	c.pass(t) // the other folder does not have to wait for it
	c.want(t, "House/build/x", inSet(c.clock.Now(), "Shed/build/x"))
}

func TestAsideSetsWithoutFiles(t *testing.T) {
	c := newClearEnv(t, "build")
	noErr(t, os.MkdirAll(filepath.Join(c.dir, "House/build/a/b"), 0o755))
	c.report("House")
	tick(t, c.env)
	c.pass(t)
	if _, err := os.Stat(filepath.Join(c.dir, "House/build")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("not moved")
	}
	if s := c.sets(); len(s) != 0 {
		t.Errorf("sets = %+v", s)
	}
}

func TestHasExceptions(t *testing.T) {
	for line, want := range map[string]bool{"build": false, "!keep": true, "(?i)!keep": true, "#include x": true, "// !x": false, "a!": false} {
		if got := hasExceptions([]string{"x", line}); got != want {
			t.Errorf("%q = %v", line, got)
		}
	}
}

// A pool whose folder is not there now is no pool without sets.
func TestAsideSetsUnknown(t *testing.T) {
	setup := func(t *testing.T) (c *clearEnv, set string) {
		c = newClearEnv(t, "build")
		rel := path.Join(aside.Dir, aside.SetName(c.clock.Now()))
		c.write(t, rel+"/House/build/a")
		if s := c.sets(); len(s) != 1 {
			t.Fatalf("sets = %+v", s)
		}
		return c, filepath.Join(c.dir, rel)
	}
	for name, away := range map[string]func(t *testing.T, c *clearEnv, set string){
		"no folder": func(t *testing.T, c *clearEnv, _ string) { noErr(t, os.Rename(c.dir, c.dir+".away")) },
		"empty mount point": func(t *testing.T, c *clearEnv, _ string) {
			noErr(t, os.Rename(c.dir, c.dir+".away"))
			noErr(t, os.Mkdir(c.dir, 0o755))
		},
		"list not readable": func(t *testing.T, c *clearEnv, set string) { lock(t, filepath.Dir(set)) },
		"set not readable":  func(t *testing.T, c *clearEnv, set string) { lock(t, set) },
	} {
		t.Run(name, func(t *testing.T) {
			c, set := setup(t)
			away(t, c, set)
			if sets, unknown := c.m.AsideSets(context.Background()); len(sets) != 0 || !slices.Equal(unknown, []string{c.id}) {
				t.Errorf("sets %+v, unknown %q", sets, unknown)
			}
		})
	}
	t.Run("no time left", func(t *testing.T) {
		c, _ := setup(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, unknown := c.m.AsideSets(ctx); !slices.Equal(unknown, []string{c.id}) {
			t.Errorf("unknown %q", unknown)
		}
	})
	t.Run("gone for good", func(t *testing.T) {
		c, set := setup(t)
		noErr(t, os.RemoveAll(filepath.Dir(set)))
		if s := c.sets(); len(s) != 0 {
			t.Errorf("sets = %+v", s)
		}
	})
}

func lock(t *testing.T, dir string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root reads everything")
	}
	noErr(t, os.Chmod(dir, 0))
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
}
