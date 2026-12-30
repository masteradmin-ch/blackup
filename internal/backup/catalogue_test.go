package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/borg/borgfake"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/catalogue/cataloguetest"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// catEnv is a Catalogues over an index, with the lists it reads counted.
type catEnv struct {
	cs    *Catalogues
	index *Index
	log   *bytes.Buffer
	reads []string
}

func newCatEnv(t *testing.T) *catEnv {
	t.Helper()
	dir := t.TempDir()
	e := &catEnv{index: &Index{Dir: filepath.Join(dir, "index")}, log: &bytes.Buffer{}}
	e.cs = NewCatalogues(filepath.Join(dir, "catalogue"), e.index, slog.New(slog.NewTextHandler(e.log, nil)))
	e.countReads()
	return e
}

func (e *catEnv) countReads() {
	read := e.cs.items
	e.cs.items = func(poolID, archive string) ([]borg.Item, error) {
		e.reads = append(e.reads, archive)
		return read(poolID, archive)
	}
}

// restart is what a new start of the daemon finds: the files only.
func (e *catEnv) restart() {
	e.cs = NewCatalogues(e.cs.dir, e.index, e.cs.log)
	e.reads = nil
	e.countReads()
}

func (e *catEnv) write(t *testing.T, a borg.Archive, items []borg.Item) {
	t.Helper()
	if err := e.index.Write(pid, a, items); err != nil {
		t.Fatal(err)
	}
}

func (e *catEnv) remove(t *testing.T, names ...string) {
	t.Helper()
	if err := e.index.Remove(pid, names...); err != nil {
		t.Fatal(err)
	}
}

func (e *catEnv) get(t *testing.T) *catalogue.Catalogue {
	t.Helper()
	c, err := e.cs.Get(pid)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// check gets the catalogue and compares it with one built from the index and
// the archives in the repository that have no list there.
func (e *catEnv) check(t *testing.T, incomplete bool, repo ...borg.Archive) *catalogue.Catalogue {
	t.Helper()
	c := e.get(t)
	want := buildOver(t, e.index, repo)
	want.Incomplete = incomplete
	if c.Revision() != want.Revision() {
		t.Fatalf("differs from the index (incomplete %v, want %v):\n got %+v\nwant %+v", c.Incomplete, incomplete, c.States, want.States)
	}
	return c
}

func buildOver(t *testing.T, x *Index, repo []borg.Archive) *catalogue.Catalogue {
	t.Helper()
	as, err := x.Archives(pid)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range repo {
		if !slices.ContainsFunc(as, func(b borg.Archive) bool { return a.Name == b.Name }) {
			as = append(as, a)
		}
	}
	return catalogue.Build(as, func(n string) ([]borg.Item, error) { return x.Items(pid, n) })
}

// randomArchives are archives with their lists as borg names them: valid UTF-8.
func randomArchives(seed uint64, n int) *cataloguetest.Lists {
	l := cataloguetest.Random(seed, n)
	for _, items := range l.Items {
		for i := range items {
			items[i].Path = strings.ToValidUTF8(items[i].Path, "\ufffd")
			items[i].Target = strings.ToValidUTF8(items[i].Target, "\ufffd")
		}
	}
	return l
}

// filled has n archives in the index and a complete catalogue of them, also
// in its file; nothing is counted yet.
func filled(t *testing.T, n int) (*catEnv, *cataloguetest.Lists) {
	t.Helper()
	e, l := newCatEnv(t), randomArchives(1, n+3)
	for _, a := range l.Archives[:n] {
		e.write(t, a, l.Items[a.Name])
	}
	e.cs.Reconciled(pid, l.Archives[:n])
	e.check(t, false)
	e.restart()
	return e, l
}

func TestRunKeepsCatalogue(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ce := &catEnv{cs: e.m.cats, index: e.m.index}
	ce.countReads()
	ctx := context.Background()
	cfg, bg := e.m.snapshot()
	repo := repoOf(cfg, pid)
	pools, _ := e.pools.BackupPools(ctx)
	inRepo := func() []borg.Archive {
		as, err := bg.Archives(ctx, repo)
		if err != nil {
			t.Fatal(err)
		}
		return as
	}
	run := func(name string) RunEntry {
		t.Helper()
		e.clock.Advance(time.Hour)
		writeTree(t, e.dir, map[string]string{"a.txt": name, "sub/" + name: name})
		if _, err := e.m.runPool(ctx, pools[0], cfg, runOpts{}); err != nil {
			t.Fatal(err)
		}
		runs, err := e.m.runs.Read(pid, RunQuery{Limit: 1})
		if err != nil || len(runs) != 1 || runs[0].Result != ResultOK {
			t.Fatalf("%s: %+v %v", name, runs, err)
		}
		return runs[0]
	}
	run("first")
	ce.check(t, false, inRepo()...)

	for _, name := range []string{"second", "third"} {
		ce.reads = nil
		listed := count(e.fake, "items")
		run(name)
		if n := count(e.fake, "items") - listed; n != 1 || len(ce.reads) != 0 {
			t.Fatalf("%s: %d lists read from the repository and %q from the index, want 1 and none", name, n, ce.reads)
		}
		ce.check(t, false, inRepo()...)
	}

	e.fake.FailNext("items", &borg.Error{Op: "list", RC: 2, Msg: "boom"})
	failed := run("no-list").Archive
	c := ce.check(t, false, inRepo()...)
	if st, ok := c.State(failed); !ok || !st.Unknown {
		t.Fatalf("%+v %v, want an unknown state", st, ok)
	}
	run("after")
	ce.check(t, false, inRepo()...)
	if len(ce.reads) != 0 {
		t.Errorf("read %q again", ce.reads)
	}

	if _, err := e.m.BackupReindex(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	c = ce.check(t, false)
	if st, ok := c.State(failed); !ok || st.Unknown {
		t.Fatalf("%+v %v, want a known state after the reindex", st, ok)
	}

	cfg.Defaults = Settings{MaxIntervalS: 60, KeepDaily: 1}
	if n := run("pruned").Pruned; n != 5 {
		t.Fatalf("%d archives pruned, want 5", n)
	}
	if c = ce.check(t, false, inRepo()...); len(c.States) != 1 {
		t.Fatalf("%+v", c.States)
	}
	if fromManager, err := e.m.Catalogue(pid); err != nil || fromManager != c {
		t.Errorf("Manager.Catalogue: %p %v, want %p", fromManager, err, c)
	}
}

func TestCatalogueFailureKeepsBackupOK(t *testing.T) {
	e := newRunEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	log := &bytes.Buffer{}
	e.r.Catalogues = NewCatalogues(blocker, e.r.Index, slog.New(slog.NewTextHandler(log, nil)))
	ce := &catEnv{cs: e.r.Catalogues, index: e.r.Index}
	ce.countReads()
	st := Status{PoolID: pid}
	run := func(states int) {
		t.Helper()
		ce.reads = nil
		log.Reset()
		var entry RunEntry
		st, entry = e.run(st)
		if st.State != StateOK || entry.Result != ResultOK || st.LastWarning != "" || st.IndexStale {
			t.Fatalf("%+v %+v", st, entry)
		}
		if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "cannot store the catalogue") || strings.Contains(log.String(), "index:") {
			t.Errorf("log: %q", log)
		}
		if c := ce.check(t, false); len(c.States) != states {
			t.Errorf("%d states, want %d", len(c.States), states)
		}
	}
	run(1)
	e.clock.Advance(time.Hour)
	run(2)
	if len(ce.reads) != 0 {
		t.Errorf("the second run read %q", ce.reads)
	}
	e.job.Settings = Settings{MaxIntervalS: 60, KeepDaily: 1}
	e.clock.Advance(time.Hour)
	run(1)
	if len(ce.reads) != 0 {
		t.Errorf("the run with a prune read %q", ce.reads)
	}
}

// The daemon dies after borg made the archive and before its list is written.
func TestCatalogueIncompleteAfterCrash(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	e.m.Tick(ctx)
	if c, err := e.m.Catalogue(pid); err != nil || c.Incomplete {
		t.Fatalf("setup: %+v %v", c, err)
	}
	cfg, _ := e.m.snapshot()
	e.clock.Advance(time.Hour)
	st := e.status(t)
	st.InRun, st.RunStarted = true, e.clock.Now()
	if err := e.m.status.Save(st); err != nil {
		t.Fatal(err)
	}
	if _, err := e.fake.Create(ctx, repoOf(cfg, pid), "projects-crashed", e.dir); err != nil {
		t.Fatal(err)
	}
	e.m = e.newManager(t)
	if c, err := e.m.Catalogue(pid); err != nil || !c.Incomplete {
		t.Fatalf("%+v %v, want incomplete", c, err)
	}
	e.clock.Advance(time.Hour)
	pools, _ := e.pools.BackupPools(ctx)
	if _, err := e.m.runPool(ctx, pools[0], cfg, runOpts{}); err != nil {
		t.Fatal(err)
	}
	c, err := e.m.Catalogue(pid)
	if err != nil || c.Incomplete {
		t.Fatalf("%+v %v, want complete after a run", c, err)
	}
	if st, ok := c.State("projects-crashed"); !ok || !st.Unknown {
		t.Errorf("%+v %v, want an unknown state", st, ok)
	}
}

// A version without catalogues could not list an archive: index and catalogue
// agree, only the status tells.
func TestCatalogueIncompleteWithStaleIndex(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	st := e.status(t)
	st.IndexStale = true
	if err := e.m.status.Save(st); err != nil {
		t.Fatal(err)
	}
	if c, err := e.newManager(t).Catalogue(pid); err != nil || !c.Incomplete {
		t.Fatalf("%+v %v, want incomplete", c, err)
	}
}

// A status that cannot be read may have said the same.
func TestCatalogueIncompleteWithUnreadableStatus(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	if err := os.WriteFile(filepath.Join(e.deps.Files.StatusDir(), pid+".json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := e.newManager(t).Catalogue(pid); err != nil || !c.Incomplete {
		t.Fatalf("%+v %v, want incomplete", c, err)
	}
}

// unbuilt is a manager as after an update from a version without catalogues:
// two pools with archive lists. beforeRead is called before each list is read.
func unbuilt(t *testing.T, beforeRead func(poolID string)) *mgrEnv {
	t.Helper()
	e := newTwoPoolEnv(t, func(*mgrEnv, string) {})
	e.m.Tick(context.Background())
	e.m = e.newManager(t)
	for _, id := range []string{pid, pidB} {
		if as, err := e.m.index.Archives(id); err != nil || len(as) != 1 {
			t.Fatalf("%s: %+v %v, want one archive", id, as, err)
		}
		e.m.cats.Forget(id)
	}
	read := e.m.cats.items
	e.m.cats.items = func(poolID, archive string) ([]borg.Item, error) {
		beforeRead(poolID)
		return read(poolID, archive)
	}
	return e
}

func (e *mgrEnv) hasCatalogue(id string) bool {
	_, err := os.Stat(filepath.Join(e.deps.Files.CatalogueDir(), id+catalogueSuffix))
	return err == nil
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for ", what)
		}
	}
}

func TestLoopBuildsCatalogues(t *testing.T) {
	e := unbuilt(t, func(string) {})
	runs := count(e.fake, "create")
	e.startLoop(t)
	waitFor(t, "both catalogues", func() bool { return e.hasCatalogue(pid) && e.hasCatalogue(pidB) })
	if n := count(e.fake, "create"); n != runs {
		t.Fatalf("%d backups made them", n-runs)
	}
}

// After an update a pool without a new backup does not stay incomplete: the
// repository is asked once, and an archive without a list is named.
func TestLoopCompletesCatalogues(t *testing.T) {
	e := unbuilt(t, func(string) {})
	as, err := e.m.index.Archives(pidB)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.m.index.Remove(pidB, as[0].Name); err != nil {
		t.Fatal(err)
	}
	runs, lists := count(e.fake, "create"), count(e.fake, "archives")
	e.startLoop(t)
	complete := func(id string) bool { c, err := e.m.Catalogue(id); return err == nil && !c.Incomplete }
	waitFor(t, "both to be complete", func() bool { return complete(pid) && complete(pidB) })
	if c, _ := e.m.Catalogue(pid); len(c.States) != 1 || c.States[0].Unknown {
		t.Errorf("%+v", c.States)
	}
	if c, _ := e.m.Catalogue(pidB); len(c.States) != 1 || !c.States[0].Unknown {
		t.Errorf("%+v", c.States)
	}
	if n, l := count(e.fake, "create")-runs, count(e.fake, "archives")-lists; n != 0 || l != 2 {
		t.Errorf("%d backups, %d listings", n, l)
	}
	e.m.completeCatalogues(context.Background()) // nothing left to ask
	if l := count(e.fake, "archives") - lists; l != 2 {
		t.Errorf("%d listings", l)
	}
}

// A failure for one pool leaves it incomplete and the others are asked; a
// paused device asks nothing.
func TestCompleteCataloguesFails(t *testing.T) {
	e := unbuilt(t, func(string) {})
	paused := true
	e.m.d.Paused = func() bool { return paused }
	incomplete := func(id string) bool { c, err := e.m.Catalogue(id); return err != nil || c.Incomplete }
	lists := count(e.fake, "archives")
	e.m.completeCatalogues(context.Background())
	if count(e.fake, "archives") != lists || !incomplete(pid) {
		t.Fatal("asked while paused")
	}
	paused = false
	e.fake.FailNext("archives", errors.New("no connection"))
	e.m.completeCatalogues(context.Background())
	if !incomplete(pid) || incomplete(pidB) {
		t.Fatal(incomplete(pid), incomplete(pidB))
	}
	if _, busy := e.m.Busy(); busy {
		t.Fatal("still holds the slot")
	}
}

// A backup that starts meanwhile shares the machine with one build at most.
func TestWarmUpWaitsForBorg(t *testing.T) {
	release := make(chan func(), 1)
	var e *mgrEnv
	e = unbuilt(t, func(id string) {
		if id == pid {
			r, err := e.m.acquire(context.Background(), "backup", model.BackupPool{ID: pidB})
			if err != nil {
				t.Error(err)
			}
			release <- r
		}
	})
	e.startLoop(t)
	var free func()
	select {
	case free = <-release:
	case <-time.After(10 * time.Second):
		t.Fatal("no build")
	}
	waitFor(t, "the first catalogue", func() bool { return e.hasCatalogue(pid) })
	time.Sleep(50 * time.Millisecond)
	if e.hasCatalogue(pidB) {
		t.Error("built during a backup")
	}
	free()
	waitFor(t, "the second catalogue", func() bool { return e.hasCatalogue(pidB) })
}

// The daemon stops in the middle of a build: no other list is read, and half
// a catalogue is neither stored nor handed out.
func TestWarmUpStops(t *testing.T) {
	e, _ := filled(t, 5)
	e.cs.Forget(pid)
	ctx, cancel := context.WithCancel(context.Background())
	read := e.cs.items
	e.cs.items = func(poolID, archive string) ([]borg.Item, error) {
		if len(e.reads) == 1 {
			cancel()
		}
		return read(poolID, archive)
	}
	if err := e.cs.Warm(ctx, pid); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(e.reads) != 2 {
		t.Errorf("read %q, want 2 lists", e.reads)
	}
	if es, err := os.ReadDir(e.cs.dir); err != nil || len(es) != 0 {
		t.Errorf("stored: %v %v", es, err)
	}
	e.check(t, true)
}

// itemsHook is called before each list a reindex reads.
type itemsHook struct {
	*borgfake.Fake
	hook func()
}

func (b *itemsHook) Items(ctx context.Context, repo, archive string) ([]borg.Item, error) {
	b.hook()
	return b.Fake.Items(ctx, repo, archive)
}

// While a reindex writes the lists one by one, readers get what was there
// before, as incomplete, and do not build anew each time.
func TestReadersDuringReindex(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	cfg, _ := e.m.snapshot()
	pools, _ := e.pools.BackupPools(ctx)
	for range 4 {
		e.clock.Advance(time.Hour)
		if _, err := e.m.runPool(ctx, pools[0], cfg, runOpts{}); err != nil {
			t.Fatal(err)
		}
	}
	as, _ := e.m.index.Archives(pid)
	if err := e.m.index.Remove(pid, as[0].Name, as[1].Name, as[2].Name); err != nil {
		t.Fatal(err)
	}
	ce := &catEnv{cs: e.m.cats, index: e.m.index}
	ce.countReads()
	hooked, before := 0, 1 // archives listed before the reindex
	e.m.bg = &itemsHook{Fake: e.fake, hook: func() {
		hooked++
		if c, err := e.m.Catalogue(pid); err != nil || !c.Incomplete || len(c.States) != before {
			t.Errorf("during the reindex: %+v %v", c, err)
		}
	}}
	if _, err := e.m.BackupReindex(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	if hooked != 3 || len(ce.reads) != 4 {
		t.Errorf("%d lists fetched, read %q, want one build at the end", hooked, ce.reads)
	}
	if c := ce.check(t, false); len(c.States) != 4 {
		t.Errorf("%+v", c.States)
	}

	before = 3
	e.m.index.Remove(pid, as[0].Name)
	e.fake.FailNext("items", &borg.Error{Op: "list", RC: 2, Msg: "boom"})
	if _, err := e.m.BackupReindex(ctx, "projects"); err == nil {
		t.Fatal("setup: the reindex must fail")
	}
	if c := ce.check(t, true); len(c.States) != 3 {
		t.Errorf("after a failed reindex: %+v", c.States)
	}
}

func TestStaleTempsOfCatalogueAreRemoved(t *testing.T) {
	e, _ := filled(t, 1)
	tmp := filepath.Join(e.cs.dir, "."+pid+".cat.tmp-1")
	if err := os.WriteFile(tmp, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * staleTemp)
	os.Chtimes(tmp, old, old)
	e.cs.Reconciled(pid, nil)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	if !strings.Contains(e.log.String(), "catalogue: removed stale temp file") {
		t.Errorf("log: %q", e.log)
	}
}

func TestGetRebuilds(t *testing.T) {
	otherFormat := func(b []byte) []byte {
		raw := []byte("blackup-catalogue 999\nsomething new")
		sum := sha256.Sum256(raw)
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		zw.Write(append(raw, sum[:]...))
		zw.Close()
		return buf.Bytes()
	}
	for name, change := range map[string]func([]byte) []byte{
		"missing": nil,
		"damaged": func(b []byte) []byte { b[len(b)/2] ^= 0xff; return b },
		"cut off": func(b []byte) []byte { return b[:len(b)/2] },
		"empty":   func([]byte) []byte { return nil },
		"format":  otherFormat,
	} {
		t.Run(name, func(t *testing.T) {
			e, _ := filled(t, 5)
			p := filepath.Join(e.cs.dir, pid+".cat")
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if change == nil {
				os.Remove(p)
			} else if err := os.WriteFile(p, change(b), 0o600); err != nil {
				t.Fatal(err)
			}
			e.check(t, true) // incomplete until the repository was asked
			if len(e.reads) != 5 {
				t.Errorf("read %q, want every list once", e.reads)
			}
			if m, d := mode(t, p), mode(t, e.cs.dir); m != 0o600 || d != 0o700 {
				t.Errorf("mode %o in a folder %o", m, d)
			}
			e.restart()
			e.check(t, true)
			if len(e.reads) != 0 {
				t.Errorf("read %q although the file is there again", e.reads)
			}
			as, _ := e.index.Archives(pid)
			e.cs.Reconciled(pid, as)
			e.check(t, false)
		})
	}
}

// What can put the catalogue out of step with the index while blackup is not
// running, or runs in a version that knows no catalogue.
func TestGetCatchesUp(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, e *catEnv, l *cataloguetest.Lists)
		reads  int
		kept   bool // still complete
	}{
		{"nothing", func(*testing.T, *catEnv, *cataloguetest.Lists) {}, 0, true},
		{"crash after the list was written", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			a := l.Archives[5]
			e.write(t, a, l.Items[a.Name])
		}, 1, false},
		{"backups and prunes of an older version", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			for _, a := range l.Archives[5:] {
				e.write(t, a, l.Items[a.Name])
			}
			e.remove(t, l.Archives[0].Name, l.Archives[2].Name)
		}, 3, false},
		{"archives removed", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			e.remove(t, l.Archives[4].Name)
		}, 0, false},
		{"index gone", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			if err := e.index.Drop(pid); err != nil {
				t.Fatal(err)
			}
		}, 0, false},
		{"an older archive came back", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			a := borg.Archive{Name: "older", Time: l.Archives[1].Time.Add(time.Minute)}
			e.write(t, a, l.Items[l.Archives[1].Name])
		}, 1 + 6, false},
		{"same archive with another time", func(t *testing.T, e *catEnv, l *cataloguetest.Lists) {
			a := l.Archives[2]
			a.Time = a.Time.Add(time.Second)
			e.write(t, a, l.Items[a.Name])
		}, 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, l := filled(t, 5)
			tc.change(t, e, l)
			c := e.check(t, !tc.kept)
			if len(e.reads) != tc.reads {
				t.Errorf("read %q, want %d", e.reads, tc.reads)
			}
			e.reads = nil
			if e.get(t) != c || len(e.reads) != 0 {
				t.Errorf("not settled: read %q", e.reads)
			}
			e.restart()
			e.check(t, !tc.kept)
			if len(e.reads) != 0 {
				t.Errorf("not stored: read %q", e.reads)
			}
		})
	}
}

// An archive without a list stays unknown until its list is there.
func TestUnknownUntilListed(t *testing.T) {
	e, l := filled(t, 5)
	late := l.Archives[5]
	e.cs.Reconciled(pid, l.Archives[:6])
	c := e.check(t, false, late)
	if st, _ := c.State(late.Name); !st.Unknown {
		t.Fatalf("%+v", st)
	}
	next := l.Archives[6]
	e.write(t, next, l.Items[next.Name])
	e.cs.Added(pid, next, l.Items[next.Name])
	e.check(t, false, late)
	if len(e.reads) != 0 {
		t.Errorf("read %q", e.reads)
	}
	e.write(t, late, l.Items[late.Name]) // e.g. a reindex of an older version
	e.restart()
	e.check(t, true)
}

// A damaged list whose head is readable is still in the index. It must neither
// break the catalogue nor cause a new build on every call.
func TestDamagedListStaysUnknown(t *testing.T) {
	e, l := filled(t, 5)
	name := l.Archives[2].Name
	p := filepath.Join(e.index.Dir, pid, fileName(name))
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	good := slices.Clone(b)
	b[strings.LastIndex(string(b), "\n"+trailerPrefix)-8] ^= 0xff
	os.WriteFile(p, b, 0o600)
	e.cs.Forget(pid)
	c := e.check(t, true)
	if st, ok := c.State(name); !ok || !st.Unknown {
		t.Fatalf("%+v %v", st, ok)
	}
	e.reads = nil
	if e.get(t) != c || !slices.Equal(e.reads, []string{name}) {
		t.Errorf("read %q, want only the damaged one", e.reads)
	}
	os.WriteFile(p, good, 0o600)
	if st, _ := e.check(t, true).State(name); st.Unknown {
		t.Error("still unknown although the list is readable again")
	}
}

// A clock that was set back: the new archive is not the newest.
func TestAddedNotNewest(t *testing.T) {
	e, l := filled(t, 5)
	a := borg.Archive{Name: "set-back", Time: l.Archives[1].Time.Add(time.Minute)}
	items := l.Items[l.Archives[6].Name]
	e.write(t, a, items)
	e.cs.Added(pid, a, items)
	e.check(t, true)
	e.cs.Reconciled(pid, append([]borg.Archive{a}, l.Archives[:5]...))
	e.check(t, false)
}

// The index may still name an archive the repository no longer has (a prune
// that was interrupted). Its list stays listed until a reindex, as before, and
// must not make every call build anew.
func TestReconciledFollowsIndex(t *testing.T) {
	e, l := filled(t, 5)
	e.cs.Reconciled(pid, l.Archives[1:5])
	c := e.check(t, false)
	if len(c.States) != 5 || len(e.reads) != 0 {
		t.Fatalf("%d states, read %q", len(c.States), e.reads)
	}
	// An unknown archive that left the repository goes.
	e.cs.Reconciled(pid, l.Archives[:6])
	e.check(t, false, l.Archives[5])
	e.cs.Reconciled(pid, l.Archives[:5])
	e.check(t, false)
	// So it does when it is pruned.
	e.cs.Reconciled(pid, l.Archives[:6])
	e.cs.Dropped(pid, l.Archives[5].Name)
	e.check(t, false)
}

// Dropping what the index no longer has is no surprise: the catalogue stays
// complete between the prune and the next look at the repository.
func TestDroppedStaysComplete(t *testing.T) {
	e, l := filled(t, 5)
	e.remove(t, l.Archives[0].Name, l.Archives[3].Name)
	e.cs.Dropped(pid, l.Archives[0].Name, l.Archives[3].Name)
	e.check(t, false)
	if len(e.reads) != 0 {
		t.Errorf("read %q", e.reads)
	}
}

func TestForget(t *testing.T) {
	e, _ := filled(t, 2)
	c := e.get(t)
	e.cs.Forget(pid)
	if es, err := os.ReadDir(e.cs.dir); err != nil || len(es) != 0 {
		t.Fatalf("left over: %v %v", es, err)
	}
	if e.check(t, true) == c {
		t.Error("still the old one from memory")
	}
	e.cs.Forget("../x") // must not reach outside
	if !strings.Contains(e.log.String(), "invalid pool id") {
		t.Errorf("log: %q", e.log)
	}
}

// A catalogue belongs to its reader for as long as it wants; -race checks it.
func TestHandedOutCatalogueNeverChanges(t *testing.T) {
	e, l := filled(t, 5)
	c := e.get(t)
	rev := c.Revision()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				if c.Revision() != rev {
					t.Error("changed while it was read")
					return
				}
			}
		}
	}()
	a := l.Archives[5]
	e.write(t, a, l.Items[a.Name])
	e.cs.Added(pid, a, l.Items[a.Name])
	e.remove(t, l.Archives[0].Name)
	e.cs.Dropped(pid, l.Archives[0].Name)
	e.cs.Reconciled(pid, l.Archives[1:7])
	next := e.check(t, false, l.Archives[6])
	close(stop)
	<-done
	if next == c || c.Revision() != rev {
		t.Error("the catalogue handed out before was changed")
	}
}

func TestLastTwoPoolsStayInMemory(t *testing.T) {
	e, _ := filled(t, 2)
	const second, third = "bbcd2345abcd2345", "cbcd2345abcd2345"
	get := func(id string) *catalogue.Catalogue {
		t.Helper()
		c, err := e.cs.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	a, b := get(pid), get(second)
	if get(pid) != a || get(second) != b || get(pid) != a {
		t.Error("decoded again")
	}
	get(third) // pushes out the second
	if len(e.cs.recent) != 2 {
		t.Errorf("%d in memory", len(e.cs.recent))
	}
	if get(pid) != a {
		t.Error("the one used before is gone")
	}
	if get(second) == b {
		t.Error("the third one in memory")
	}
}

// Nobody who reads waits for borg.
func TestCatalogueDuringRun(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	release := e.fake.Hold()
	defer release()
	ctx := e.startLoop(t)
	e.clock.Advance(time.Hour)
	if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	for !e.m.running(pid) {
		time.Sleep(time.Millisecond)
	}
	got := make(chan error, 1)
	go func() { _, err := e.m.Catalogue(pid); got <- err }()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("waits for the backup")
	}
}

// What a device would refuse is not in the catalogue, but in the log.
func TestCatalogueLeavesOutTooLong(t *testing.T) {
	e := newCatEnv(t)
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	long := borg.Archive{Name: strings.Repeat("n", catalogue.MaxArchive+1), Time: at}
	e.write(t, long, []borg.Item{{Path: "x", Type: "-"}})
	e.write(t, borg.Archive{Name: "a", Time: at.Add(time.Hour)}, []borg.Item{{Path: "x", Type: "-"}, {Path: strings.Repeat("d/", 600) + "f", Type: "-"}})
	e.cs.Reconciled(pid, []borg.Archive{long, {Name: "a", Time: at.Add(time.Hour)}})
	for range 2 {
		c := e.get(t)
		if len(c.States) != 1 || len(c.Of("x")) != 1 || c.Incomplete {
			t.Fatalf("%+v", c.States)
		}
		b, err := catalogue.Encode(c)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := catalogue.Decode(b); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"its name is too long", "path or link target is too long"} {
		if n := strings.Count(e.log.String(), want); n != 1 {
			t.Errorf("%d times %q in\n%s", n, want, e.log)
		}
	}
	if len(e.reads) != 1 {
		t.Errorf("read %q", e.reads)
	}
}

// That entries were left out is stored with the catalogue: after a new start the
// list still is not taken for complete.
func TestCatalogueRemembersLeftOut(t *testing.T) {
	long := strings.Repeat("x", syncname.MaxPath+1)
	a := cataloguetest.Random(1, 2).Archives
	items := []borg.Item{cataloguetest.File("a", 1, 0), cataloguetest.File(long, 1, 0)}
	e := newCatEnv(t)
	e.write(t, a[0], items)
	e.cs.Reconciled(pid, a[:1])
	if c := e.get(t); c.LeftOut != 1 || c.Incomplete {
		t.Fatalf("%d %v", c.LeftOut, c.Incomplete)
	}
	e.restart()
	if c := e.get(t); c.LeftOut != 1 || len(e.reads) != 0 {
		t.Fatalf("after a new start: %d, %q read", c.LeftOut, e.reads)
	}
	e.write(t, a[1], items[:1])
	e.cs.Added(pid, a[1], items[:1])
	e.restart()
	if c := e.get(t); c.LeftOut != 1 {
		t.Fatalf("after another backup: %d", c.LeftOut)
	}
	// built anew without the long name, the list is complete
	e.write(t, a[0], items[:1])
	e.cs.Forget(pid)
	e.cs.Reconciled(pid, a[:2])
	e.restart()
	if c := e.get(t); c.LeftOut != 0 {
		t.Fatalf("built anew: %d", c.LeftOut)
	}
}
