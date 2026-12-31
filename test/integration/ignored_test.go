//go:build integration

package integration

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/pool"
)

// Ignored files in a folder that is deleted, renamed or moved on another device
// (spec v0.8.1 §4). B has its own ones, A does something to the folder. Most of
// the time is waiting for Syncthing's next try after a minute, so these tests run
// at the same time.

// clearedWithin is how long it may take until all are up to date again.
const clearedWithin = 3 * time.Minute

// ownFilesPool is the pool "proj" of A and B with lines put on its ignore list.
func ownFilesPool(t *testing.T, lines ...string) (c *Cluster, dirA, dirB string) {
	t.Helper()
	t.Parallel()
	c = NewCluster(t, 2)
	c.Node(1).EditConfig(func(cfg *config.Config) { cfg.NotifyTickS = 1 })
	c.StartAll()
	dirA, code := c.CreatePool(c.Node(0), "proj")
	dirB = c.Join(c.Node(1), code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	c.Node(0).MustCLI(append([]string{"pool", "ignores", "proj", "add"}, lines...)...)
	for _, l := range lines {
		waitIgnores(t, c, []string{dirA, dirB}, l, true)
	}
	return c, dirA, dirB
}

// shareFiles writes the files on A and waits until B has them.
func shareFiles(t *testing.T, dirA, dirB string, rels ...string) {
	t.Helper()
	for _, rel := range rels {
		WriteFile(t, filepath.Join(dirA, rel), "shared "+rel)
	}
	WaitConverged(t, time.Minute, nil, dirA, dirB)
	assertFiles(t, map[string]string{rels[0]: "shared " + rels[0]}, dirB)
}

// ownFiles writes files with random content and returns their hashes, as Tree does.
func ownFiles(t *testing.T, dir string, rels ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for i, rel := range rels {
		p := filepath.Join(dir, rel)
		randomFile(t, p, 5000+i)
		sum, err := hashFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[rel] = sum
	}
	return out
}

func setsIn(t *testing.T, dir string) []string {
	t.Helper()
	sets, err := filepath.Glob(filepath.Join(dir, ".stversions", ".blackup-ignored", "*"))
	if err != nil {
		t.Fatal(err)
	}
	return sets
}

// upToDate reports whether n and all others have everything, without a problem.
func upToDate(n *Node, problems func() []string) (bool, string) {
	d, err := n.TryPool("proj")
	if err != nil {
		return false, err.Error()
	}
	if d.State != "idle" || d.Completion != 100 || d.Error != "" || d.MembersSynced != d.OtherMembers || d.OtherMembers == 0 {
		return false, fmt.Sprintf("%s: state=%s completion=%v synced=%d/%d error=%q", n.Name, d.State, d.Completion, d.MembersSynced, d.OtherMembers, d.Error)
	}
	if errs := problems(); len(errs) > 0 {
		return false, fmt.Sprintf("%s: Syncthing reports %q", n.Name, errs)
	}
	return true, ""
}

// folderProblems asks n's Syncthing what it could not sync, as "path: error".
func folderProblems(t *testing.T, n *Node) func() []string {
	t.Helper()
	st, id := syncthingAPI(t, n), pool.DataFolderID(n.Pool("proj").ID)
	return func() []string {
		errs, err := st.FolderErrors(context.Background(), id)
		if err != nil {
			return []string{err.Error()}
		}
		var out []string
		for _, e := range errs {
			out = append(out, e.Path+": "+e.Error)
		}
		return out
	}
}

// waitCleared waits until all are up to date and done says so, three looks in a
// row.
func waitCleared(t *testing.T, c *Cluster, done func() (bool, string)) {
	t.Helper()
	start := time.Now()
	var problems []func() []string
	for _, n := range c.Nodes {
		problems = append(problems, folderProblems(t, n))
	}
	stable := 0
	Eventually(t, clearedWithin, "both up to date", func() (bool, string) {
		ok, why := done()
		for i, n := range c.Nodes {
			if ok {
				ok, why = upToDate(n, problems[i])
			}
		}
		if !ok {
			stable = 0
			return false, why
		}
		stable++
		return stable >= 3, "stabilizing"
	})
	t.Logf("up to date after %v", time.Since(start).Round(time.Second))
}

// noFolder is a condition of waitCleared: dir has no rel any more.
func noFolder(dir, rel string) func() (bool, string) {
	return func() (bool, string) {
		_, err := os.Lstat(filepath.Join(dir, rel))
		return os.IsNotExist(err), fmt.Sprintf("%s is still in %s (%v)", rel, dir, err)
	}
}

// assertKept checks that B has all of kept, and nothing else, in one set, that A
// has no set, and that the pool is made of the shared files.
func assertKept(t *testing.T, dirA, dirB string, kept map[string]string, shared ...string) {
	t.Helper()
	sets := setsIn(t, dirB)
	if len(sets) != 1 {
		t.Fatalf("sets of B: %q, want one", sets)
	}
	if ok, why := equalTrees(kept, Tree(t, sets[0])); !ok {
		t.Errorf("the set %s: %s", sets[0], why)
	}
	if s := setsIn(t, dirA); len(s) != 0 {
		t.Errorf("sets of A, which had no ignored files: %q", s)
	}
	for _, dir := range []string{dirA, dirB} {
		got := slices.Sorted(maps.Keys(Tree(t, dir)))
		if want := slices.Sorted(slices.Values(shared)); !slices.Equal(got, want) {
			t.Errorf("%s holds %q, want %q", dir, got, want)
		}
	}
}

func rename(t *testing.T, dir, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, to)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, from), filepath.Join(dir, to)); err != nil {
		t.Fatal(err)
	}
}

// A deletes the folder. B keeps its files and says so.
func TestIgnoredDelete(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	A, B := c.Node(0), c.Node(1)
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/2026/may/a b ü.jpg", "House/build/.hidden")

	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")

	id := B.Pool("proj").ID
	hint := func(n *Node) *model.AlarmView {
		var v model.NotifyStatusView
		n.JSON(&v, "notify", "status")
		for _, a := range v.Alarms {
			if a.Key == "ignored:"+id {
				return &a
			}
		}
		return nil
	}
	Eventually(t, 30*time.Second, "the hint on B", func() (bool, string) { return hint(B) != nil, "" })
	set := setsIn(t, dirB)[0]
	if h := hint(B); h.Severity != model.SeverityHint || h.Code != model.AlarmIgnoredKept || h.PoolID != id ||
		h.Args["path"] != "House" || h.Args["folder"] != set || !strings.Contains(h.Text, set) {
		t.Errorf("%+v", h)
	}
	if h := hint(A); h != nil {
		t.Errorf("A has a hint, too: %+v", h)
	}
}

func TestIgnoredRename(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")
	rename(t, dirA, "House", "Home")
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "Home/plan.txt")
}

func TestIgnoredMove(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "Archive/old.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")
	rename(t, dirA, "House", "Archive/House")
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "Archive/House/plan.txt", "Archive/old.txt")
}

// Syncthing reports only the folder that the ignored one is in.
func TestIgnoredNested(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "House/sub/deep/x.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/sub/build/photo.jpg", "House/sub/deep/build/b.jpg", "House/build/c.jpg")
	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
}

// What is in node_modules nobody misses: it is deleted, as before.
func TestIgnoredNextToThrowaway(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg")
	ownFiles(t, dirB, "House/node_modules/m/index.js")
	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
}

// waitReport waits until Syncthing on n reports the folder House. The daemon moves
// files at least 5 s after it has seen that.
func waitReport(t *testing.T, n *Node) {
	t.Helper()
	problems := folderProblems(t, n)
	Eventually(t, time.Minute, "the report on "+n.Name, func() (bool, string) {
		p := problems()
		return len(p) == 1 && strings.HasPrefix(p[0], "House: ") && strings.Contains(p[0], "contains ignored files"), fmt.Sprint(p)
	})
}

// B is paused before it learns of the deletion.
func TestIgnoredWhilePaused(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg")
	pauseNode(t, c.Node(1))
	remove(t, filepath.Join(dirA, "House"))
	scanNow(t, c.Node(0), "proj")
	quietThenCleared(t, c, dirA, dirB, kept)
}

// B is paused when Syncthing has reported the folder and nothing was moved yet.
func TestIgnoredPausedAfterReport(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg")
	remove(t, filepath.Join(dirA, "House"))
	waitReport(t, c.Node(1))
	pauseNode(t, c.Node(1))
	assertAbsent(t, dirB, "House/plan.txt")
	quietThenCleared(t, c, dirA, dirB, kept)
}

// quietThenCleared checks that nothing happens on B while it is paused, and that it
// catches up after that.
func quietThenCleared(t *testing.T, c *Cluster, dirA, dirB string, kept map[string]string) {
	t.Helper()
	before := Tree(t, dirB)
	holdsFor(t, 20*time.Second, "the pause", func() (bool, string) {
		if s := setsIn(t, dirB); len(s) != 0 {
			return false, fmt.Sprintf("sets %q", s)
		}
		return equalTrees(before, Tree(t, dirB))
	})
	resumeNode(t, c.Node(1))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
}

// writeOften writes a new file now and every 50 ms, each to the next of the folders
// in dir, which it makes again if they are gone. It returns when the first one is
// written. stop returns the hashes of those that were completely written.
func writeOften(t *testing.T, dir string, folders ...string) (stop func() map[string]string) {
	t.Helper()
	first, end, done, written := make(chan struct{}), make(chan struct{}), make(chan struct{}), map[string]string{}
	go func() {
		defer close(done)
		tick := time.NewTicker(50 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			rel := filepath.Join(folders[i%len(folders)], fmt.Sprintf("n%05d.dat", i))
			p, content := filepath.Join(dir, rel), strings.Repeat(rel+"\n", 50)
			// It fails if the folder goes in between. Then there is no such file.
			if os.MkdirAll(filepath.Dir(p), 0o755) == nil && os.WriteFile(p, []byte(content), 0o644) == nil {
				if written[rel] = sha256Hex(content); len(written) == 1 {
					close(first)
				}
			}
			select {
			case <-end:
				return
			case <-tick.C:
			}
		}
	}()
	stopped := false
	stop = func() map[string]string {
		if !stopped {
			stopped = true
			close(end)
			<-done
		}
		return written
	}
	t.Cleanup(func() { stop() })
	select {
	case <-first:
	case <-time.After(10 * time.Second):
		t.Fatalf("cannot write into %q in %s", folders, dir)
	}
	return stop
}

// assertNothingLost checks that every file is in the pool folder or in a set. It
// returns how many are where.
func assertNothingLost(t *testing.T, dir string, files map[string]string) (inPool, inSets int) {
	t.Helper()
	there, sets := Tree(t, dir), []map[string]string{}
	for _, s := range setsIn(t, dir) {
		sets = append(sets, Tree(t, s))
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		switch {
		case there[rel] == files[rel]:
			inPool++
		case slices.ContainsFunc(sets, func(s map[string]string) bool { return s[rel] == files[rel] }):
			inSets++
		default:
			t.Errorf("%s was written and is lost", rel)
		}
	}
	return inPool, inSets
}

// waitSet waits, without a pause worth mentioning, until B moves files aside.
func waitSet(t *testing.T, dirB string) {
	t.Helper()
	for end := time.Now().Add(90 * time.Second); len(setsIn(t, dirB)) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no files were moved aside")
		}
	}
}

// A program makes the ignored folder again and again, also after it was moved.
func TestIgnoredWrittenMeanwhile(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	files := ownFiles(t, dirB, "House/build/photo.jpg")
	stop := writeOften(t, dirB, "House/build")
	remove(t, filepath.Join(dirA, "House"))
	waitSet(t, dirB)
	time.Sleep(5 * time.Second)
	maps.Copy(files, stop())
	waitCleared(t, c, func() (bool, string) { return equalTrees(Tree(t, dirA), Tree(t, dirB, "House/build")) })
	inPool, inSets := assertNothingLost(t, dirB, files)
	sets := len(setsIn(t, dirB))
	t.Logf("%d files in the pool, %d in %d sets", inPool, inSets, sets)
	if len(files) < 100 || sets < 2 { // the second one is for what came after the first move
		t.Errorf("%d files, %d sets: this shows nothing", len(files), sets)
	}
}

// The program begins to write while the folder is being cleared, which takes a
// moment with so many files, and it also writes files that are not ignored. These
// bring the folder back; none of them is deleted.
func TestIgnoredSharedWrittenMeanwhile(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build", "*.own")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	var many []string
	for i := range 900 {
		many = append(many, fmt.Sprintf("House/f%03d.own", i))
	}
	files := ownFiles(t, dirB, many...)
	remove(t, filepath.Join(dirA, "House"))
	waitSet(t, dirB)
	stop := writeOften(t, dirB, "House", "House/build", "House/new")
	left, _ := filepath.Glob(filepath.Join(dirB, "House", "*.own"))
	time.Sleep(5 * time.Second)
	written := stop()
	if len(left) == 0 {
		t.Error("the folder was cleared before the program wrote a file, so this shows nothing")
	}
	waitCleared(t, c, func() (bool, string) {
		shared := Tree(t, dirB, "House/build")
		maps.DeleteFunc(shared, func(rel, _ string) bool { return strings.HasSuffix(rel, ".own") })
		return equalTrees(Tree(t, dirA), shared)
	})
	there, sets := []map[string]string{Tree(t, dirA), Tree(t, dirB)}, setsIn(t, dirB)
	shared := 0
	for rel, sum := range written {
		if filepath.Dir(rel) == "House/build" {
			continue
		}
		shared++
		if there[0][rel] != sum || there[1][rel] != sum {
			t.Errorf("%s is not on both devices as it was written", rel)
		}
		for _, s := range sets {
			assertAbsent(t, s, rel)
		}
	}
	if shared < 50 {
		t.Errorf("only %d shared files: this shows nothing", shared)
	}
	maps.Copy(files, written)
	inPool, inSets := assertNothingLost(t, dirB, files)
	t.Logf("%d files were left when it began; now %d files in the pool, %d in %d sets", len(left), inPool, inSets, len(sets))
}

// watchKept looks all the time whether rel is in the pool folder dir or, after
// Syncthing deleted it, a version of it is there. stop returns what it saw else.
func watchKept(dir, rel string) (stop func() []string) {
	end, done, missing := make(chan struct{}), make(chan struct{}), []string{}
	pattern := filepath.Join(dir, ".stversions", rel+"~*")
	go func() {
		defer close(done)
		for {
			select {
			case <-end:
				return
			case <-time.After(5 * time.Millisecond):
			}
			if _, err := os.Lstat(filepath.Join(dir, rel)); err == nil {
				continue
			}
			// It is renamed, so it is there by now.
			if v, _ := filepath.Glob(pattern); len(v) == 0 {
				missing = append(missing, time.Now().Format("15:04:05.000"))
			}
		}
	}()
	return func() []string { close(end); <-done; return missing }
}

// The list has an exception for a file in an ignored folder: it is shared.
// Syncthing deletes it, as A asked, and keeps a version; it is never moved aside.
func TestIgnoredWithException(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "!important", "build")
	shareFiles(t, dirA, dirB, "House/build/important", "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")
	stop := watchKept(dirB, "House/build/important")
	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	if m := stop(); len(m) > 0 {
		t.Errorf("neither the shared file nor a version of it was there at %q", m)
	}
	assertKept(t, dirA, dirB, kept, "other.txt")
	v, _ := filepath.Glob(filepath.Join(dirB, ".stversions/House/build/important~*"))
	if len(v) != 1 || ReadFile(t, v[0]) != "shared House/build/important" {
		t.Errorf("versions of the shared file: %q", v)
	}
}

// A file that the exception covers is new in the ignored folder that is in the way.
// A is away, so that Syncthing goes on reporting the folder. As this file is shared,
// the folder does not go: what is in it stays, too. A gets it back later.
func TestIgnoredNewFileOfException(t *testing.T) {
	const file, content = "House/build/sub/important", "new on B"
	c, dirA, dirB := ownFilesPool(t, "!important", "build")
	B := c.Node(1)
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")
	remove(t, filepath.Join(dirA, "House"))
	waitReport(t, B)
	c.Link(0, 1).Cut()
	WriteFile(t, filepath.Join(dirB, file), content)
	before := Tree(t, dirB)
	stays := func() (bool, string) {
		if s := setsIn(t, dirB); len(s) > 0 {
			return false, fmt.Sprintf("files were moved aside: %q", s)
		}
		return equalTrees(before, Tree(t, dirB))
	}
	holdsFor(t, 45*time.Second, "the folder with the shared file", stays) // the first two looks of the daemon
	waitReport(t, B)

	c.Link(0, 1).Restore()
	waitCleared(t, c, func() (bool, string) {
		if ok, why := stays(); !ok {
			t.Fatal(why)
		}
		got := readStr(filepath.Join(dirA, file))
		return got == content, "A: " + got
	})
	assertConflicts(t, c.Nodes, "proj", 0)
}

// The list has the exception, and B changes the shared file after A deleted the
// folder, while the two are not connected. The later one of the two wins, so the
// file comes back.
func TestIgnoredWithChangedException(t *testing.T) {
	const file, changed = "House/build/important", "changed by B"
	c, dirA, dirB := ownFilesPool(t, "!important", "build")
	A, B := c.Node(0), c.Node(1)
	shareFiles(t, dirA, dirB, file, "House/plan.txt", "other.txt")
	own := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")
	c.Link(0, 1).Cut()
	waitOnline(t, c.Nodes, "proj", 0, 90*time.Second)
	remove(t, filepath.Join(dirA, "House"))
	scanNow(t, A, "proj") // Syncthing takes the time of the scan for that of the deletion
	waitNextSecond()
	WriteFile(t, filepath.Join(dirB, file), changed)
	scanNow(t, B, "proj")
	c.Link(0, 1).Restore()
	waitOnline(t, c.Nodes, "proj", 1, 90*time.Second)
	waitCleared(t, c, func() (bool, string) {
		a, b := readStr(filepath.Join(dirA, file)), readStr(filepath.Join(dirB, file))
		return a == changed && b == changed, a + ", " + b
	})
	assertNothingLost(t, dirB, own)
	if s := setsIn(t, dirB); len(s) != 0 {
		t.Errorf("files were moved aside though the folder is back: %q", s)
	}
	assertConflicts(t, c.Nodes, "proj", 0)
}

// B changed the shared file before A deleted the folder, but A had not got the
// change. The deletion wins, and Syncthing makes a conflict copy of the change. The
// exception does not cover its name: it is ignored, and there is no other copy.
func TestIgnoredConflictCopyOfException(t *testing.T) {
	const file, changed = "House/build/important", "changed by B"
	c, dirA, dirB := ownFilesPool(t, "!important", "build")
	A, B := c.Node(0), c.Node(1)
	shareFiles(t, dirA, dirB, file, "House/plan.txt", "other.txt")
	own := ownFiles(t, dirB, "House/build/photo.jpg")
	pauseNode(t, B)
	WriteFile(t, filepath.Join(dirB, file), changed)
	waitNextSecond()
	remove(t, filepath.Join(dirA, "House"))
	scanNow(t, A, "proj")
	resumeNode(t, B)
	waitCleared(t, c, noFolder(dirB, "House"))
	copies, _ := filepath.Glob(filepath.Join(dirB, ".stversions/.blackup-ignored/*", file+".sync-conflict-*"))
	if len(copies) != 1 || ReadFile(t, copies[0]) != changed {
		t.Errorf("copies of the change in sets: %q", copies)
	}
	assertNothingLost(t, dirB, own)
}

// B gets the folder back from earlier versions at about the time when the ignored
// files in it are moved aside, 5 to 8 s after the report. What was restored is
// shared again, and none of it goes into a set.
func TestIgnoredRestoreWhileCleared(t *testing.T) {
	for _, delay := range []time.Duration{4, 5, 6, 7} {
		delay *= time.Second
		t.Run(delay.String(), func(t *testing.T) { restoreWhileCleared(t, delay) })
	}
}

func restoreWhileCleared(t *testing.T, delay time.Duration) {
	c, dirA, dirB := ownFilesPool(t, "build")
	var rels []string
	for i := range 150 {
		rel := fmt.Sprintf("House/f%03d.dat", i)
		randomFile(t, filepath.Join(dirA, rel), 2<<20)
		rels = append(rels, rel)
	}
	WriteFile(t, filepath.Join(dirA, "other.txt"), "other")
	want := Tree(t, dirA)
	WaitConverged(t, 2*time.Minute, nil, dirA, dirB)
	own := ownFiles(t, dirB, "House/build/photo.jpg", "House/build/sub/b.jpg")

	remove(t, filepath.Join(dirA, "House"))
	waitReport(t, c.Node(1))
	time.Sleep(delay)
	now, began := time.Now(), len(setsIn(t, dirB))
	sum := runJob(t, c.Node(1), model.RestoreRequest{Pool: "proj", Paths: rels, At: &now, InPlace: true})
	t.Logf("restored in %v; sets before %d, after %d", time.Since(now).Round(time.Millisecond), began, len(setsIn(t, dirB)))
	if sum.Files != len(rels) || len(sum.Skipped) != 0 {
		t.Fatalf("restored %d files, skipped %q", sum.Files, sum.Skipped)
	}

	inSets := func() (out []string) {
		for _, s := range setsIn(t, dirB) {
			m, _ := filepath.Glob(filepath.Join(s, "House", "f*"))
			out = append(out, m...)
		}
		return out
	}
	waitCleared(t, c, func() (bool, string) {
		if in := inSets(); len(in) > 0 {
			t.Fatalf("%d of the restored files were moved aside, such as %s", len(in), in[0])
		}
		if ok, why := equalTrees(want, Tree(t, dirA)); !ok {
			return false, "A: " + why
		}
		ok, why := equalTrees(want, Tree(t, dirB, "House/build"))
		return ok, "B: " + why
	})
	inPool, inSet := assertNothingLost(t, dirB, own)
	t.Logf("%d of B's own files in the pool, %d in sets", inPool, inSet)
}

// Syncthing's cleanup of .stversions deletes what looks like an old version and
// leaves the sets alone.
func TestIgnoredSetSurvivesCleanup(t *testing.T) {
	c, dirA, dirB := ownFilesPool(t, "build")
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	setCleanupInterval(t, c.Node(1), "proj", 1)
	const old = "~20200101-000000"
	lookalikes := []string{"old" + old + ".txt", "bare" + old, "folder" + old + ".d/file"}
	own := ownFiles(t, dirB, "House/build/a~1.txt", "House/build/photo.jpg", "House/build/"+lookalikes[0],
		"House/build/"+lookalikes[1], "House/build/"+lookalikes[2])
	kept := map[string]string{}
	for rel, sum := range own {
		switch strings.TrimPrefix(rel, "House/build/") {
		case lookalikes[0], lookalikes[2]:
			rel += ".kept"
		case lookalikes[1]:
			rel += ".kept.kept"
		}
		kept[rel] = sum
	}
	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")

	// Files with the same names outside of a set go, so a cleanup ran.
	for range 3 {
		canary := filepath.Join(dirB, ".stversions", "canary")
		for _, l := range lookalikes {
			WriteFile(t, filepath.Join(canary, l), "c")
		}
		Eventually(t, time.Minute, "a cleanup of .stversions", func() (bool, string) {
			left := Tree(t, canary)
			return len(left) == 0, fmt.Sprintf("%v", left)
		})
	}
	assertKept(t, dirA, dirB, kept, "other.txt")
}

// storedIgnores is the ignore list as n has it in the pool's log.
func storedIgnores(t *testing.T, n *Node) []string {
	t.Helper()
	logs, err := ledger.LoadDir(pool.CtlDir(filepath.Join(n.Home, "pools"), n.Pool("proj").ID))
	if err != nil {
		t.Fatal(err)
	}
	return ledger.Merge(logs).Ignores
}

func waitStored(t *testing.T, c *Cluster, want []string) {
	t.Helper()
	for _, n := range c.Nodes {
		Eventually(t, time.Minute, "the stored list of "+n.Name, func() (bool, string) {
			got := storedIgnores(t, n)
			return slices.Equal(got, want), fmt.Sprintf("%q, want %q", got, want)
		})
	}
}

// mixedPool starts A and B with the programs binA and binB ("" is this version).
func mixedPool(t *testing.T, binA, binB string, create ...string) (c *Cluster, dirA, dirB string) {
	t.Helper()
	t.Parallel()
	c = NewCluster(t, 2)
	A, B := c.Node(0), c.Node(1)
	A.bin, B.bin = binA, binB
	c.StartAll()
	dirA = A.Dir("proj")
	var res model.CreateResult
	A.JSON(&res, append([]string{"pool", "create", "proj", "--path", dirA}, create...)...)
	dirB = c.Join(B, res.Code, "proj")
	WaitMembers(t, c.Nodes, "proj", 2, 90*time.Second)
	return c, dirA, dirB
}

// setIgnores saves a whole list, as the window does.
func setIgnores(t *testing.T, n *Node, lines []string) {
	t.Helper()
	Eventually(t, time.Minute, "saving the list on "+n.Name, func() (bool, string) {
		_, err := apiOf(n).SetIgnores(apiCtx(t), "proj", lines)
		if err != nil && !strings.Contains(err.Error(), notSyncedText) {
			t.Fatal(err)
		}
		return err == nil, fmt.Sprint(err)
	})
}

// The pool is from v0.8.0, which still runs on A. B keeps its files by the update
// alone, and nobody's change to the list touches another line of it.
func TestIgnoredFromOlderDevice(t *testing.T) {
	prev := prevProgram(t)
	c, dirA, dirB := mixedPool(t, prev, "")
	A, B := c.Node(0), c.Node(1)
	list := storedIgnores(t, A)
	if !slices.Contains(list, "(?d)build") || !slices.Contains(list, "(?d)node_modules") {
		t.Fatalf("not a list of v0.8.0: %q", list)
	}
	waitStored(t, c, list)

	setIgnores(t, B, append(B.Pool("proj").Ignores, "mine")) // B sees no "(?d)"
	list = append(list, "mine")
	waitStored(t, c, list)
	A.MustCLIRetry(time.Minute, "pool", "ignores", "proj", "add", "theirs")
	list = append(list, "(?d)theirs")
	waitStored(t, c, list)
	Eventually(t, 30*time.Second, "both files", func() (bool, string) {
		a, b := readStr(filepath.Join(dirA, ".stignore")), readStr(filepath.Join(dirB, ".stignore"))
		return a == strings.Join(list, "\n")+"\n" &&
			strings.Contains(b, "\nbuild\n") && strings.Contains(b, "(?d)node_modules\n") && strings.HasSuffix(b, "\nmine\ntheirs\n"), a + b
	})

	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg", "House/theirs/b.jpg", "House/mine/c.jpg")
	remove(t, filepath.Join(dirA, "House"))
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
	waitStored(t, c, list)

	// v0.8.0 can go on with the data of B, hint and set included, and back.
	hasHint := func() (bool, string) {
		out := B.MustCLI("notify", "status", "--json")
		return strings.Contains(out, "ignored:"), out
	}
	Eventually(t, 90*time.Second, "the hint", hasHint)
	for _, bin := range []string{prev, ""} {
		B.Stop()
		B.bin = bin
		B.Start()
		if ok, out := hasHint(); !ok {
			t.Errorf("the hint is gone: %s", out)
		}
		B.MustCLI("notify", "history", "--json")
		WriteFile(t, filepath.Join(dirA, "more.txt"), "more "+bin)
		WaitConverged(t, time.Minute, nil, dirA, dirB)
		assertKept(t, dirA, dirB, kept, "other.txt", "more.txt")
		waitStored(t, c, list)
	}
}

// The pool is from v0.8.0, and House is deleted while B is being updated. B's new
// program meets the deletion at its first start: by then the "(?d)" that v0.8.0
// wrote in front of "build" must be gone.
func TestIgnoredDeletedDuringUpdate(t *testing.T) {
	prev := prevProgram(t)
	c, dirA, dirB := mixedPool(t, prev, prev)
	A, B := c.Node(0), c.Node(1)
	waitIgnores(t, c, []string{dirA, dirB}, "(?d)build", true)
	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg")

	B.Stop()
	remove(t, filepath.Join(dirA, "House"))
	if err := syncthingAPI(t, A).Scan(apiCtx(t), pool.DataFolderID(A.Pool("proj").ID)); err != nil {
		t.Fatal(err)
	}
	B.bin = ""
	B.Start()
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
	if got := readStr(filepath.Join(dirB, ".stignore")); !strings.Contains(got, "\nbuild\n") {
		t.Errorf(".stignore of B after the update: %q", got)
	}
}

// The pool is from this version, B still runs v0.8.0. The new list alone saves
// B's files; its update then clears the folder.
func TestIgnoredOnOlderDevice(t *testing.T) {
	prev := prevProgram(t)
	c, dirA, dirB := mixedPool(t, "", prev, "--software")
	B := c.Node(1)
	list := storedIgnores(t, c.Node(0))
	if !slices.Contains(list, "build") || !slices.Contains(list, "(?d)node_modules") {
		t.Fatalf("not a list of this version: %q", list)
	}
	waitStored(t, c, list)
	B.MustCLIRetry(time.Minute, "pool", "ignores", "proj", "add", "theirs")
	list = append(list, "(?d)theirs")
	waitStored(t, c, list)

	shareFiles(t, dirA, dirB, "House/plan.txt", "other.txt")
	kept := ownFiles(t, dirB, "House/build/photo.jpg")
	remove(t, filepath.Join(dirA, "House"))
	waitReport(t, B)
	holdsFor(t, 10*time.Second, "B's file in its place", func() (bool, string) {
		return equalTrees(kept, Tree(t, dirB, "other.txt"))
	})

	B.Stop()
	B.bin = ""
	B.Start()
	waitCleared(t, c, noFolder(dirB, "House"))
	assertKept(t, dirA, dirB, kept, "other.txt")
	waitStored(t, c, list)
}
