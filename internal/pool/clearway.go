package pool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/realdir"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncname"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// When a folder is deleted on another device, Syncthing keeps it here as long as
// files are in it that the pool ignores, and reports that. clearWay moves these
// files to a set in .stversions (package aside); Syncthing deletes the folder at
// its next try, by itself. That comes a minute after the first one, later ones
// take longer. A scan does not bring it forward (lib/model/folder.go).
//
// What Syncthing may delete ("(?d)") it deletes in the same walk, before it
// reports. So whatever is still there is in its way, also a folder with a
// throwaway name: something in it matches an earlier line without "(?d)".
//
// Syncthing does not say what it ignores. It has no record of such a file, but
// neither has it one of a file that was written after its scan walked by, for
// example by a restore. So only what was there before a scan, and has no record
// after it, counts as ignored. Anything newer waits for the next scan.

// hasIgnoredText is in Syncthing's error for such a folder (2.1.3 and 2.2.0).
const hasIgnoredText = "contains ignored files"

// notSynced is before each error that is not from a scan (2.1.3 and 2.2.0).
const notSynced = "syncing: "

const (
	clearSettle = 5 * time.Second  // from the first report to the first move
	clearAgain  = 30 * time.Second // to the next look for files written since; doubles after each move
	clearSilent = 2 * time.Hour    // several tries of Syncthing without a move
	clearRetry  = 10 * time.Minute // after something could not be moved
	setJoins    = 10 * time.Minute // for how long a set takes more files
	shownPaths  = 3                // folders or problems that are named
)

// What one Tick does at most; the rest follows in the next ones.
var (
	maxClearFolders = 50   // reported folders
	maxClearEntries = 1000 // files and folders asked for and moved
	scanTimeout     = 20 * time.Second
	clearTimeout    = 30 * time.Second // with the scans: what was scanned can be cleared
)

// clearing is the state of clearWay. mu is held during a run and never taken
// with m.mu held.
type clearing struct {
	mu      sync.Mutex
	reports map[string]map[string]*report // pool ID -> reported folder
	records asideRecords
	// For the sets, see tendAside.
	unfinished map[string]map[string]*unfinished // pool ID -> set
	looked     map[string]time.Duration          // pool ID -> last look for old sets
	clock      strictClock
	boot       func() time.Duration // since the start of the device; a test seam
}

// report is a folder that Syncthing could not delete because of ignored files.
type report struct {
	seen    time.Time
	next    time.Time       // no try before
	wait    time.Duration   // after the last pass that moved something
	active  time.Time       // the last move or failure, or seen
	moved   bool            // something in this pass
	told    bool            // the first move is in the log
	stays   map[string]bool // entries done with, while a pass takes several Ticks
	failed  error           // the first one of this pass
	failing bool            // the last pass had one
	issue   string
	logged  bool
}

func newClearing(d Deps) clearing {
	return clearing{
		reports:    map[string]map[string]*report{},
		records:    asideRecords{file: d.Paths.AsideFile(), log: d.Log},
		unfinished: map[string]map[string]*unfinished{},
		looked:     map[string]time.Duration{},
		boot:       sinceBoot,
	}
}

// clearWay moves ignored files out of the way of Syncthing and deletes old sets.
// pools is nil if it is not known which ones may be touched. The caller must not
// hold m.mu.
func (m *Manager) clearWay(ctx context.Context, pools []store.Pool) {
	if pools == nil || !m.clear.mu.TryLock() {
		return
	}
	defer m.clear.mu.Unlock()
	cctx, cancel := context.WithTimeout(ctx, clearTimeout)
	defer cancel()
	scans, cancelScans := context.WithTimeout(cctx, scanTimeout)
	defer cancelScans()
	run := &clearRun{m: m, scans: scans, folders: maxClearFolders, entries: maxClearEntries}
	for _, p := range pools {
		if err := run.pool(cctx, p); err != nil && !syncthing.IsNotReady(err) {
			m.d.Log.Debug("cannot look for ignored files in the way of Syncthing", "pool", p.Name, "err", err)
		}
	}
	for id := range m.clear.reports {
		if !slices.ContainsFunc(pools, func(p store.Pool) bool { return p.ID == id }) {
			delete(m.clear.reports, id)
			m.showAsideIssues(id)
		}
	}
	if run.more {
		m.d.Kick()
	}
	// It has its own time: a slow scan does not keep old sets.
	tctx, cancelTend := context.WithTimeout(ctx, clearTimeout)
	defer cancelTend()
	m.tendAside(tctx, pools)
}

// mayClear reports whether files in the pool may be touched now. A pause or a
// leave can begin at any time.
func (m *Manager) mayClear(p store.Pool) bool {
	now, ok := m.d.Store.Get(p.ID)
	if m.ready() != nil || !ok || now.Status != store.StatusMember || now.Path != p.Path {
		return false
	}
	_, err := os.Stat(filepath.Join(p.Path, ".stfolder"))
	return err == nil
}

var errMayNotClear = errors.New("the pool is paused, left or not there")

// clearRun is what clearWay does in one Tick.
type clearRun struct {
	m                *Manager
	scans            context.Context // ends when there is no time left for scans
	folders, entries int             // left
	more             bool            // something is left for the next Tick
}

func (r *clearRun) pool(ctx context.Context, p store.Pool) error {
	m := r.m
	if !m.mayClear(p) {
		return nil
	}
	folder := DataFolderID(p.ID)
	errs, err := folderErrors(ctx, m.d.API, folder)
	if err != nil {
		return err
	}
	if len(reportedFolders(errs)) == 0 && len(m.clear.reports[p.ID]) == 0 {
		return nil // nearly always; the status is expensive in Syncthing
	}
	st, err := m.d.API.FolderStatus(ctx, folder)
	if err != nil {
		return err
	}
	if st.State != "idle" || (st.PullErrors > 0) != (len(errs) > 0) {
		return nil // the list is empty while Syncthing tries again
	}
	due := m.dueReports(p, reportedFolders(errs))
	if len(due) == 0 {
		return nil
	}
	if len(due) > r.folders {
		due, r.more = due[:r.folders], true
	}
	r.folders -= len(due)
	if len(due) == 0 {
		return nil
	}

	defer m.showAsideIssues(p.ID)
	lines, err := m.d.API.Ignores(ctx, folder)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	c := &poolClearing{run: r, p: p, root: root, folder: folder, exceptions: hasExceptions(lines)}
	// Each topmost folder is scanned and cleared before the next one, so that the
	// time spent on it is never lost.
	tops := topmost(due)
	for i, top := range tops {
		in := slices.DeleteFunc(slices.Clone(due), func(f string) bool { return topOf(f, due) != top })
		start := time.Now()
		if err := c.scan(r.scans, top, in); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				// It must not hold up the others in every Tick. If there was hardly
				// any time left for it, that was not its fault.
				blamed := time.Since(start) >= scanTimeout/4
				if blamed {
					for _, f := range in {
						rep := m.clear.reports[p.ID][f]
						rep.fail(errors.New("it takes Syncthing too long to look through the folder"))
						m.passDone(p, f, rep)
					}
				}
				r.more = r.more || !blamed || i < len(tops)-1
			}
			return err
		}
		// The scan takes a while. After a change, for example a new exception, the
		// next Tick begins again.
		if now, err := m.d.API.Ignores(ctx, folder); err != nil || !slices.Equal(now, lines) {
			r.more = r.more || err == nil
			return err
		}
		if done, err := c.clear(ctx, in); err != nil || !done {
			r.more = r.more || err == nil
			return err
		}
	}
	return nil
}

// probe is something to scan that costs nothing: Syncthing leaves it out.
const probe = ".stfolder"

// scan makes Syncthing look through the folder top, so that it has a record of all
// it does not ignore, and notes in c.before what was there when that began.
func (c *poolClearing) scan(ctx context.Context, top string, folders []string) error {
	c.before = map[string]fs.FileInfo{}
	if c.exceptions {
		folders = []string{top} // with all that is below
	}
	for _, f := range folders {
		dir, _, err := realdir.Open(c.root, f, realdir.Fail, 0)
		if err != nil {
			continue // reported says so
		}
		err = c.note(ctx, dir, f)
		dir.Close()
		if err != nil {
			return err
		}
	}
	api := c.run.m.d.API
	if err := api.ScanSub(ctx, c.folder, top); err != nil {
		return err
	}
	// If its settings change, Syncthing starts the folder anew, and the scan then
	// ends early without an error. But then it takes no other one either, until
	// a new and complete one is done, after which it reports nothing at first.
	return api.ScanSub(ctx, c.folder, probe)
}

// note adds what is in the folder at, which is dir in the pool, to c.before, with
// exceptions also what is below. What cannot be read is left out and so stays.
func (c *poolClearing) note(ctx context.Context, at *os.Root, dir string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	list, _ := fs.ReadDir(at.FS(), ".")
	for _, e := range list {
		fi, err := at.Lstat(e.Name())
		if err != nil {
			continue
		}
		rel := path.Join(dir, e.Name())
		c.before[rel] = fi
		if !c.exceptions || !fi.IsDir() {
			continue
		}
		if same, err := realdir.SameMount(at, e.Name(), c.root); err != nil || !same {
			continue
		}
		sub, err := realdir.Enter(at, e.Name())
		if err != nil {
			continue
		}
		err = c.note(ctx, sub, rel)
		sub.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// wasThere reports whether the entry name of at, which is rel in the pool, is the
// same one as before the scan.
func (c *poolClearing) wasThere(at *os.Root, name, rel string) bool {
	before, noted := c.before[rel]
	if !noted {
		return false
	}
	now, err := at.Lstat(name)
	return err == nil && os.SameFile(before, now) && before.Mode().Type() == now.Mode().Type()
}

// clear clears those of the folders that Syncthing still reports after the scan.
// done is false if the rest has to wait for the next Tick.
func (c *poolClearing) clear(ctx context.Context, folders []string) (done bool, err error) {
	m := c.run.m
	if c.errs, err = folderErrors(ctx, m.d.API, c.folder); err != nil {
		return false, err
	}
	reported := reportedFolders(c.errs)
	for _, f := range folders {
		if !slices.Contains(reported, f) {
			continue
		}
		rep := m.clear.reports[c.p.ID][f]
		if err := c.scanError(f); err != nil {
			rep.fail(err)
			m.passDone(c.p, f, rep)
			continue
		}
		c.top = topOf(f, reported)
		if done, err := c.reported(ctx, f, rep); err != nil || !done {
			return false, err
		}
		m.passDone(c.p, f, rep)
	}
	return true, nil
}

// scanError is an error of Syncthing from a scan of the folder f, or of one that it
// is in. It may not have looked into f then, and that it has no record of something
// in it says nothing.
func (c *poolClearing) scanError(f string) error {
	for d := f; d != "."; d = path.Dir(d) {
		for _, text := range c.errs[d] {
			if !strings.HasPrefix(text, notSynced) {
				return fmt.Errorf("error from Syncthing for %q: %s", d, text)
			}
		}
	}
	return nil
}

// dueReports brings the reports of a pool up to date and returns the folders to
// be cleared now: first the one that has been due for longest. A folder is due
// again soon after it was cleared, and must not take the turn of the others.
func (m *Manager) dueReports(p store.Pool, reported []string) []string {
	now, old := m.d.Now(), m.clear.reports[p.ID]
	reps, due, wait := map[string]*report{}, []string{}, false
	for _, f := range reported {
		rep := old[f]
		if rep == nil {
			rep = &report{seen: now, active: now, stays: map[string]bool{}}
		}
		reps[f] = rep
		switch {
		case now.Sub(rep.seen) < clearSettle:
			wait = true
		case !now.Before(rep.next):
			due = append(due, f)
		}
	}
	if wait {
		time.AfterFunc(clearSettle, m.d.Kick)
	}
	m.clear.reports[p.ID] = reps
	for f, rep := range old {
		if reps[f] == nil && rep.issue != "" {
			m.d.Log.Info("pool problem resolved", "pool", p.Name, "id", p.ID, "was", rep.issue)
		}
	}
	m.showAsideIssues(p.ID)
	slices.SortStableFunc(due, func(a, b string) int { return reps[a].next.Compare(reps[b].next) })
	return due
}

// passDone notes the result for the reported folder f after all in it was looked
// at. Syncthing goes on reporting it until its next try.
func (m *Manager) passDone(p store.Pool, f string, rep *report) {
	now, err, moved := m.d.Now(), rep.failed, rep.moved
	if moved || err != nil || rep.failing {
		rep.active, rep.issue = now, ""
	}
	rep.failed, rep.stays, rep.moved, rep.failing = nil, map[string]bool{}, false, err != nil
	if moved { // perhaps by a program that writes its files again and again
		rep.wait = min(2*rep.wait, clearRetry)
	}
	rep.wait = max(rep.wait, clearAgain)
	if err == nil {
		rep.next = now.Add(rep.wait)
		if rep.issue == "" && now.Sub(rep.active) > clearSilent {
			rep.issue = fmt.Sprintf("%q was deleted on another device but stays here: Syncthing reports ignored files in it, and blackup finds none to move", f)
			m.logStays(p, f, rep, errors.New("ignored files are reported in it, but none was found"))
		}
		return
	}
	rep.next = now.Add(clearRetry)
	rep.issue = fmt.Sprintf("cannot keep ignored files of %q: %v", f, err)
	m.logStays(p, f, rep, err)
}

// logStays logs once per report why the folder f stays.
func (m *Manager) logStays(p store.Pool, f string, rep *report, err error) {
	if !rep.logged {
		rep.logged = true
		m.d.Log.Error("cannot move ignored files aside, the folder deleted on another device stays", "pool", p.Name, "id", p.ID, "folder", f, "err", err)
	}
}

// showAsideIssues shows the problems with moving files aside at the pool.
func (m *Manager) showAsideIssues(id string) {
	reps, sets := m.clear.reports[id], m.clear.unfinished[id]
	var issues []string
	for _, set := range slices.Sorted(maps.Keys(sets)) {
		if err := sets[set].err; err != nil && len(issues) < shownPaths {
			issues = append(issues, unfinishedIssue(err))
		}
	}
	for _, f := range slices.Sorted(maps.Keys(reps)) {
		if reps[f].issue != "" && len(issues) < shownPaths {
			issues = append(issues, reps[f].issue)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(issues) == 0 {
		delete(m.asideIssues, id)
	} else {
		m.asideIssues[id] = issues
	}
}

// poolClearing moves the ignored files of one pool in one Tick.
type poolClearing struct {
	run        *clearRun
	p          store.Pool
	root       *os.Root
	folder     string                 // Syncthing's ID
	errs       map[string][]string    // path -> Syncthing's errors
	exceptions bool                   // in .stignore
	before     map[string]fs.FileInfo // path -> what was there before the scan
	set        string                 // "" until the first move
	top        string                 // the topmost reported folder that the present one is in
}

// reported clears the reported folder f. done is false if the rest has to wait
// for the next Tick. What could not be moved is in rep.failed, the error is for
// what ends the whole run.
func (c *poolClearing) reported(ctx context.Context, f string, rep *report) (done bool, err error) {
	dir, _, err := realdir.Open(c.root, f, realdir.Fail, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		rep.failed = err
		return true, nil
	}
	defer dir.Close()
	// Without a record of the folder itself, Syncthing knows nothing here, and
	// that it does not know an entry says nothing.
	if _, known, ok, err := c.record(ctx, f); !known || !ok || err != nil {
		return ok, err
	}
	return c.entries(ctx, dir, f, rep)
}

// record asks for this device's record of rel. ok is false if this Tick has
// asked often enough.
func (c *poolClearing) record(ctx context.Context, rel string) (info syncthing.FileInfo, known, ok bool, err error) {
	if c.run.entries == 0 {
		return info, false, false, nil
	}
	c.run.entries--
	if !c.run.m.mayClear(c.p) {
		return info, false, false, errMayNotClear
	}
	info, known, err = c.run.m.d.API.LocalFile(ctx, c.folder, rel)
	return info, known && !info.None(), err == nil, err
}

// entries clears the folder at, which is dir in the pool: the reported folder f,
// or one below it that is entered because of an exception.
func (c *poolClearing) entries(ctx context.Context, at *os.Root, dir string, rep *report) (done bool, err error) {
	list, err := fs.ReadDir(at.FS(), ".")
	if err != nil {
		rep.fail(err)
	}
	for _, e := range list {
		rel := path.Join(dir, e.Name())
		if rep.stays[rel] || syncname.IsTemp(e.Name()) || c.hasError(rel) || !c.wasThere(at, e.Name(), rel) {
			continue
		}
		info, known, ok, err := c.record(ctx, rel)
		if !ok || err != nil {
			return false, err
		}
		switch {
		case known && !info.Deleted && !info.Ignored:
			rep.stays[rel] = true
		case e.IsDir() && c.exceptions:
			// Something in it may be shared.
			if done, err := c.enter(ctx, at, e.Name(), rel, rep); err != nil || !done {
				return false, err
			}
		default:
			c.move(rel, rep)
		}
	}
	return true, nil
}

// hasError reports whether an entry has an error of its own. Then it is not for
// this pass: it is a reported folder, which has its own turn, or not ignored, as
// Syncthing does not look at what it ignores.
func (c *poolClearing) hasError(rel string) bool {
	_, has := c.errs[strings.ToValidUTF8(rel, "\ufffd")] // as in Syncthing's answer
	return has
}

// enter clears the ignored folder name in at file by file and removes it once it
// is empty.
func (c *poolClearing) enter(ctx context.Context, at *os.Root, name, rel string, rep *report) (done bool, err error) {
	same, err := realdir.SameMount(at, name, c.root)
	if err == nil && !same {
		err = fmt.Errorf("%q is on another file system or mounted there", rel)
	}
	var sub *os.Root
	if err == nil {
		sub, err = realdir.Enter(at, name)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			rep.fail(err)
			rep.stays[rel] = true
		}
		return true, nil
	}
	defer sub.Close()
	if done, err = c.entries(ctx, sub, rel, rep); err != nil || !done {
		return done, err
	}
	// Only an empty folder goes, never a file that took its name.
	parent, err := at.Open(".")
	if err != nil {
		rep.fail(err)
		return true, nil
	}
	defer parent.Close()
	switch err := unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR); {
	case err == nil, errors.Is(err, unix.ENOENT), errors.Is(err, unix.ENOTDIR):
	case errors.Is(err, unix.ENOTEMPTY), errors.Is(err, unix.EEXIST):
		rep.stays[rel] = true
	default:
		rep.fail(&fs.PathError{Op: "remove", Path: rel, Err: err})
		rep.stays[rel] = true
	}
	return true, nil
}

func (rep *report) fail(err error) {
	if rep.failed == nil {
		rep.failed = err
	}
}

// move moves rel into the set of this run, or into a new one if its name is
// taken there.
func (c *poolClearing) move(rel string, rep *report) {
	if c.set == "" {
		c.set = currentSet(c.root, c.run.m.d.Now())
	}
	set := c.set
	err := moveAside(c.root, set, rel)
	if errors.Is(err, aside.ErrStays) && (errors.Is(err, fs.ErrExist) || errors.Is(err, realdir.ErrNoFolder)) {
		set = freeSet(c.root, c.run.m.d.Now())
		err = moveAside(c.root, set, rel)
	}
	switch {
	case errors.Is(err, aside.ErrStays):
		if errors.Is(err, fs.ErrNotExist) { // is it gone, or was something else missing?
			if _, lerr := c.root.Lstat(rel); errors.Is(lerr, fs.ErrNotExist) {
				return
			}
		}
		rep.fail(err)
		rep.stays[rel] = true
		return
	case err != nil:
		c.run.m.d.Log.Error("moving ignored files aside was not finished", "pool", c.p.Name, "path", rel, "set", set, "err", err)
		if _, lerr := c.root.Lstat(path.Join(aside.Dir, set, rel)); lerr != nil {
			// All is still here, some files with a longer name. The next try
			// moves them like that.
			rep.fail(err)
			rep.stays[rel] = true
			return
		}
		c.run.m.toFinish(c.p.ID, set) // later in this Tick
	}
	c.set, rep.moved, rep.active = set, true, c.run.m.d.Now()
	c.run.m.clear.records.add(c.p.ID, set, c.top)
	if !rep.told {
		rep.told = true
		c.run.m.d.Log.Info("moving ignored files out of a folder that was deleted on another device", "pool", c.p.Name, "folder", c.top, "set", set)
	}
}

// currentSet is the newest set if it is young enough, else a new one.
func currentSet(root *os.Root, now time.Time) string {
	if sets, _ := aside.Sets(root); len(sets) > 0 {
		// freeSet may have named it some seconds ahead.
		if age := now.Sub(sets[0].At); age > -time.Minute && age < setJoins {
			return sets[0].Name
		}
	}
	return freeSet(root, now)
}

// freeSet is the name of a set that is not there yet.
func freeSet(root *os.Root, now time.Time) string {
	for range 60 {
		if _, err := root.Lstat(path.Join(aside.Dir, aside.SetName(now))); err != nil {
			break
		}
		now = now.Add(time.Second)
	}
	return aside.SetName(now)
}

func folderErrors(ctx context.Context, api syncthing.API, folder string) (map[string][]string, error) {
	list, err := api.FolderErrors(ctx, folder)
	errs := make(map[string][]string, len(list))
	for _, e := range list {
		// A path can have an error from a scan and one from syncing.
		errs[e.Path] = append(errs[e.Path], e.Error)
	}
	return errs, err
}

// reportedFolders are the folders, sorted, that ignored files keep.
func reportedFolders(errs map[string][]string) []string {
	ignored := func(text string) bool { return strings.Contains(text, hasIgnoredText) }
	var out []string
	for p, texts := range errs {
		if slices.ContainsFunc(texts, ignored) && syncname.ValidRel(p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// topmost leaves out the folders that are in another one of them, and keeps the
// order.
func topmost(folders []string) []string {
	in := map[string]bool{}
	for _, f := range folders {
		in[f] = true
	}
	return slices.DeleteFunc(slices.Clone(folders), func(f string) bool {
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			if in[d] {
				return true
			}
		}
		return false
	})
}

// topOf is the topmost one of folders that f is in, or f.
func topOf(f string, folders []string) string {
	top := f
	for d := path.Dir(f); d != "."; d = path.Dir(d) {
		if slices.Contains(folders, d) {
			top = d
		}
	}
	return top
}

// cutFlags splits a line of .stignore into its flags and the pattern.
func cutFlags(line string) (flags, pattern string) {
	pattern = strings.TrimSpace(line)
	for {
		n := 0
		switch {
		case strings.HasPrefix(pattern, "!"):
			n = 1
		case strings.HasPrefix(pattern, "(?i)"), strings.HasPrefix(pattern, deletable):
			n = 4
		default:
			return flags, pattern
		}
		flags, pattern = flags+pattern[:n], pattern[n:]
	}
}

// hasExceptions reports whether something in an ignored folder may be shared. An
// included file is not looked at.
func hasExceptions(lines []string) bool {
	return slices.ContainsFunc(lines, func(l string) bool {
		flags, pattern := cutFlags(l)
		return strings.Contains(flags, "!") || strings.HasPrefix(pattern, includeLine)
	})
}
