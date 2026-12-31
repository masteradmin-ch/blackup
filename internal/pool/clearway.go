package pool

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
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
	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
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
// What Syncthing may delete ("(?d)") is gone by the time of the report: it does
// that in the same walk in which it finds the other files.

// hasIgnoredText is in Syncthing's error for such a folder (2.1.3 and 2.2.0).
const hasIgnoredText = "contains ignored files"

const (
	clearSettle  = 5 * time.Second  // from the first report to the first move
	clearAgain   = 30 * time.Second // for files written since, until Syncthing tries again
	clearRetry   = 10 * time.Minute // after something could not be moved
	setJoins     = 10 * time.Minute // for how long a set takes more files
	clearTimeout = 20 * time.Second // of one Tick, for all pools
	sweepEvery   = time.Hour
	defaultKeep  = 7 * 24 * time.Hour // where a pool keeps no versions
	shownPaths   = 3                  // folders or problems that are named
)

// What one Tick does at most; the rest follows in the next ones.
var (
	maxClearFolders = 50   // reported folders
	maxClearEntries = 1000 // files and folders asked for and moved
)

// clearing is the state of clearWay. mu is held during a run and never taken
// with m.mu held.
type clearing struct {
	mu      sync.Mutex
	reports map[string]map[string]*report // pool ID -> reported folder
	records asideRecords
	mono    func() time.Duration // a clock that nobody sets; a test seam
	looked  bool                 // the last look for old sets, see sweepTime
	wall    time.Time
	at      time.Duration
}

// report is a folder that Syncthing could not delete because of ignored files.
type report struct {
	seen   time.Time
	next   time.Time       // no try before
	stays  map[string]bool // entries done with, while a pass takes several Ticks
	failed error           // the first one of this pass
	issue  string
	logged bool
}

func newClearing(d Deps) clearing {
	start := time.Now()
	return clearing{
		reports: map[string]map[string]*report{},
		records: asideRecords{file: d.Paths.AsideFile(), log: d.Log},
		mono:    func() time.Duration { return time.Since(start) },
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
	ctx, cancel := context.WithTimeout(ctx, clearTimeout)
	defer cancel()
	run := &clearRun{m: m, folders: maxClearFolders, entries: maxClearEntries}
	for _, p := range pools {
		if err := run.pool(ctx, p); err != nil && !syncthing.IsNotReady(err) {
			m.d.Log.Debug("cannot look for ignored files in the way of Syncthing", "pool", p.Name, "err", err)
		}
	}
	for id := range m.clear.reports {
		if !slices.ContainsFunc(pools, func(p store.Pool) bool { return p.ID == id }) {
			delete(m.clear.reports, id)
			m.setAsideIssues(id, nil)
		}
	}
	if run.more {
		m.d.Kick()
	}
	m.sweepAside(ctx, pools)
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
	folders, entries int  // left
	more             bool // something is left for the next Tick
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

	lines, err := m.d.API.Ignores(ctx, folder)
	if err != nil {
		return err
	}
	// Files that are new since the last scan become known.
	for _, top := range topmost(due) {
		if err := m.d.API.ScanSub(ctx, folder, top); err != nil {
			if errors.Is(err, context.DeadlineExceeded) { // do not hold up every Tick
				for _, f := range due {
					m.clear.reports[p.ID][f].next = m.d.Now().Add(clearRetry)
				}
			}
			return err
		}
	}
	if errs, err = folderErrors(ctx, m.d.API, folder); err != nil {
		return err
	}
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return err
	}
	defer root.Close()
	c := &poolClearing{run: r, p: p, root: root, folder: folder, errs: errs, lines: lines, exceptions: hasExceptions(lines)}
	reported := reportedFolders(errs)
	defer func() { m.setAsideIssues(p.ID, m.clear.reports[p.ID]) }()
	for _, f := range due {
		if !slices.Contains(reported, f) {
			continue
		}
		rep := m.clear.reports[p.ID][f]
		c.moved = false
		done, err := c.reported(ctx, f, rep)
		if c.moved {
			m.d.Log.Info("moved ignored files out of a folder that was deleted on another device", "pool", p.Name, "folder", f, "set", c.set)
			m.clear.records.add(p.ID, c.set, topOf(f, reported))
		}
		if err != nil {
			return err
		}
		if !done {
			r.more = true
			return nil
		}
		m.passDone(p, f, rep)
	}
	return nil
}

// dueReports brings the reports of a pool up to date and returns the folders to
// be cleared now, sorted.
func (m *Manager) dueReports(p store.Pool, reported []string) []string {
	now, old := m.d.Now(), m.clear.reports[p.ID]
	reps, due, wait := map[string]*report{}, []string{}, false
	for _, f := range reported {
		rep := old[f]
		if rep == nil {
			rep = &report{seen: now, stays: map[string]bool{}}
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
	m.setAsideIssues(p.ID, reps)
	return due
}

// passDone notes the result for the reported folder f after all in it was looked
// at. Syncthing goes on reporting it until its next try.
func (m *Manager) passDone(p store.Pool, f string, rep *report) {
	err := rep.failed
	rep.failed, rep.stays, rep.issue = nil, map[string]bool{}, ""
	if err == nil {
		rep.next = m.d.Now().Add(clearAgain)
		return
	}
	rep.next = m.d.Now().Add(clearRetry)
	rep.issue = fmt.Sprintf("cannot keep ignored files of %q: %v", f, err)
	if !rep.logged {
		rep.logged = true
		m.d.Log.Error("cannot move ignored files aside, the folder deleted on another device stays", "pool", p.Name, "id", p.ID, "folder", f, "err", err)
	}
}

// setAsideIssues shows the problems of reps at the pool.
func (m *Manager) setAsideIssues(id string, reps map[string]*report) {
	var issues []string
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
	folder     string            // Syncthing's ID
	errs       map[string]string // path -> Syncthing's error
	lines      []string          // of .stignore
	exceptions bool
	set        string // "" until the first move
	moved      bool   // something of the present report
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
	return c.entries(ctx, dir, f, f, rep)
}

// entries clears the folder at, which is dir in the pool: the reported folder f,
// or one below it that is entered because of an exception.
func (c *poolClearing) entries(ctx context.Context, at *os.Root, dir, f string, rep *report) (done bool, err error) {
	list, err := fs.ReadDir(at.FS(), ".")
	if err != nil {
		rep.fail(err)
	}
	for _, e := range list {
		rel := path.Join(dir, e.Name())
		if rep.stays[rel] || syncname.IsTemp(e.Name()) || c.left(rel, f) {
			continue
		}
		if c.run.entries == 0 {
			return false, nil
		}
		c.run.entries--
		if !c.run.m.mayClear(c.p) {
			return false, errMayNotClear
		}
		info, known, err := c.run.m.d.API.LocalFile(ctx, c.folder, rel)
		if err != nil {
			return false, err
		}
		switch {
		case known && !info.Deleted && !info.Ignored:
			rep.stays[rel] = true
		case e.IsDir() && c.exceptions:
			// Something in it may be shared.
			if done, err := c.enter(ctx, at, e.Name(), rel, f, rep); err != nil || !done {
				return false, err
			}
		default:
			c.move(rel, rep)
		}
	}
	return true, nil
}

// left reports whether an entry is not for clearWay: one with an error of its
// own is either a reported folder, which has its own turn, or not ignored, as
// Syncthing does not look at what it ignores. And what Syncthing may delete it
// deletes at its next try.
func (c *poolClearing) left(rel, f string) bool {
	// Syncthing's answer has no invalid UTF-8.
	_, own := c.errs[strings.ToValidUTF8(rel, "\ufffd")]
	return own || syncthingDeletes(c.lines, strings.Split(strings.TrimPrefix(rel, f+"/"), "/"))
}

// enter clears the ignored folder name in at file by file and removes it once it
// is empty.
func (c *poolClearing) enter(ctx context.Context, at *os.Root, name, rel, f string, rep *report) (done bool, err error) {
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
	if done, err = c.entries(ctx, sub, rel, f, rep); err != nil || !done {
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
	err := aside.Move(c.root, set, rel)
	if errors.Is(err, aside.ErrStays) && (errors.Is(err, fs.ErrExist) || errors.Is(err, realdir.ErrNoFolder)) {
		set = freeSet(c.root, c.run.m.d.Now())
		err = aside.Move(c.root, set, rel)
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
		// Something is half done. Either all is still here, some files with a
		// longer name, and the next try moves them like that; or it is in the
		// set, where a file may lack its suffix.
		c.run.m.d.Log.Error("moving ignored files aside was not finished", "pool", c.p.Name, "path", rel, "set", set, "err", err)
		rep.fail(err)
		rep.stays[rel] = true
		if _, lerr := c.root.Lstat(path.Join(aside.Dir, set, rel)); lerr != nil {
			return
		}
	}
	c.set, c.moved = set, true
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

func folderErrors(ctx context.Context, api syncthing.API, folder string) (map[string]string, error) {
	list, err := api.FolderErrors(ctx, folder)
	errs := make(map[string]string, len(list))
	for _, e := range list {
		// A path can have an error from a scan and one from syncing.
		if !strings.Contains(errs[e.Path], hasIgnoredText) {
			errs[e.Path] = e.Error
		}
	}
	return errs, err
}

// reportedFolders are the folders, sorted, that ignored files keep.
func reportedFolders(errs map[string]string) []string {
	var out []string
	for p, text := range errs {
		if strings.Contains(text, hasIgnoredText) && syncname.ValidRel(p) {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// topmost leaves out the folders that are in another one of them.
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

// syncthingDeletes reports whether Syncthing itself deletes an entry with the
// folder it is in: a throwaway name. names is the path from the reported folder
// on. The first line that matches counts for Syncthing, so in doubt about an
// earlier one the answer is no.
func syncthingDeletes(lines, names []string) bool {
	last := names[len(names)-1]
	for _, l := range lines {
		flags, pattern := cutFlags(l)
		switch {
		case pattern == "", strings.HasPrefix(pattern, "//"):
			continue
		case strings.HasPrefix(pattern, "#"):
			return false // another escape character, or another file
		case flags == deletable && throwaway[pattern]:
			if ok, _ := path.Match(pattern, last); ok {
				return true
			}
			continue
		}
		if slices.ContainsFunc(names, func(n string) bool { return mayMatch(pattern, n) }) {
			return false
		}
	}
	return false
}

// mayMatch reports whether the last part of a pattern can be for name.
func mayMatch(pattern, name string) bool {
	last := path.Base(pattern)
	if strings.Contains(last, "**") || strings.ContainsAny(last, `{\[`) {
		return true
	}
	ok, err := path.Match(strings.ToLower(last), strings.ToLower(name))
	return ok || err != nil
}

// keepAside is how long the sets of a pool are kept. Nobody chose to delete these
// files, so that "no versions" does not count.
func keepAside(p store.Pool) time.Duration {
	if s := KeepVersions(p); s > 0 {
		return time.Duration(s) * time.Second
	}
	return defaultKeep
}

// sweepAside deletes the sets that are old enough, and forgets what is recorded
// about sets that are gone.
func (m *Manager) sweepAside(ctx context.Context, pools []store.Pool) {
	first := !m.clear.looked
	now, due := m.sweepTime()
	if !due && !first {
		return
	}
	for _, p := range pools {
		if ctx.Err() != nil || !m.mayClear(p) {
			continue
		}
		root, err := os.OpenRoot(p.Path)
		if err != nil {
			continue
		}
		if due {
			removed, err := aside.Sweep(root, now, keepAside(p))
			if len(removed) > 0 {
				m.d.Log.Info("deleted old files that were moved aside", "pool", p.Name, "sets", removed)
			}
			if err != nil {
				m.mu.Lock()
				m.logOnce(slog.LevelWarn, p.ID+"\x00aside-sweep", "cannot delete old files that were moved aside", "pool", p.Name, "err", err)
				m.mu.Unlock()
			}
		}
		if sets, err := aside.Sets(root); err == nil && m.mayClear(p) { // still the folder of the pool
			m.clear.records.keep(p.ID, sets)
		}
		root.Close()
	}
	m.clear.records.keepPools(func(id string) bool { _, ok := m.d.Store.Get(id); return ok })
}

// sweepTime says once an hour, but not at the first look, that sets may be
// deleted, and by which time: that of the clock, but no later than the previous
// look plus what has passed since. So a clock that jumps ahead deletes nothing
// at once.
func (m *Manager) sweepTime() (now time.Time, due bool) {
	c := &m.clear
	wall, at := m.d.Now().Round(0), c.mono() // Round: only the date counts
	since := at - c.at
	if c.looked && since < sweepEvery {
		return time.Time{}, false
	}
	now, due = wall, c.looked
	if limit := c.wall.Add(since); due && limit.Before(now) {
		now = limit
	}
	c.looked, c.wall, c.at = true, wall, at
	return now, due
}

// AsideSets lists the sets of files moved aside in all pools, also while paused:
// by name of the pool, the newest first.
func (m *Manager) AsideSets(ctx context.Context) []model.AsideSet {
	out := []model.AsideSet{}
	for _, p := range m.d.Store.Pools() {
		if ctx.Err() != nil || p.Status != store.StatusMember {
			continue
		}
		root, err := os.OpenRoot(p.Path)
		if err != nil {
			continue
		}
		sets, _ := aside.Sets(root)
		for _, s := range sets {
			paths := m.clear.records.get(p.ID, s.Name)
			top := namesIn(root, path.Join(aside.Dir, s.Name))
			if len(top) == 0 {
				continue // Syncthing removes it, being empty
			}
			if len(paths) == 0 {
				paths = top
			}
			n := min(len(paths), shownPaths)
			out = append(out, model.AsideSet{
				PoolID: p.ID, Pool: p.Name, Folder: filepath.Join(p.Path, aside.Dir, s.Name),
				Paths: paths[:n], More: len(paths) - n, At: s.At, Until: s.At.Add(keepAside(p)),
			})
		}
		root.Close()
	}
	return out
}

// namesIn lists what is in the folder dir, sorted.
func namesIn(root *os.Root, dir string) []string {
	at, _, err := realdir.Open(root, dir, realdir.Fail, 0)
	if err != nil {
		return nil
	}
	defer at.Close()
	entries, _ := fs.ReadDir(at.FS(), ".")
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// asideRecords remembers which folders, deleted on another device, the sets
// belong to. It is not in the pool, where anybody could change it.
type asideRecords struct {
	mu     sync.Mutex
	file   string
	log    *slog.Logger
	loaded bool
	pools  map[string]map[string][]string // pool ID -> set -> folders, sorted
}

// load reads the file once. The caller holds mu.
func (r *asideRecords) load() {
	if r.loaded {
		return
	}
	r.loaded = true
	b, err := os.ReadFile(r.file)
	if err == nil {
		err = json.Unmarshal(b, &r.pools)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.log.Warn("cannot read which folders the files moved aside belong to", "err", err)
	}
	if r.pools == nil {
		r.pools = map[string]map[string][]string{}
	}
}

func (r *asideRecords) save() {
	b, err := json.MarshalIndent(r.pools, "", "  ")
	if err == nil {
		err = fsutil.WriteFileAtomic(r.file, append(b, '\n'), 0o600)
	}
	if err != nil {
		r.log.Warn("cannot remember which folders the files moved aside belong to", "err", err)
	}
}

func (r *asideRecords) get(pool, set string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	return slices.Clone(r.pools[pool][set])
}

func (r *asideRecords) add(pool, set, folder string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	old := r.pools[pool][set]
	now := slices.Clone(old)
	if i, found := slices.BinarySearchFunc(now, folder, cmp.Compare[string]); !found {
		now = topmost(slices.Insert(now, i, folder))
	}
	if slices.Equal(old, now) {
		return
	}
	if r.pools[pool] == nil {
		r.pools[pool] = map[string][]string{}
	}
	r.pools[pool][set] = now
	r.save()
}

// keep forgets the sets of the pool that are not in sets.
func (r *asideRecords) keep(pool string, sets []aside.Set) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	n := len(r.pools[pool])
	maps.DeleteFunc(r.pools[pool], func(name string, _ []string) bool {
		return !slices.ContainsFunc(sets, func(s aside.Set) bool { return s.Name == name })
	})
	if len(r.pools[pool]) != n {
		r.save()
	}
}

func (r *asideRecords) keepPools(there func(id string) bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.load()
	n := len(r.pools)
	maps.DeleteFunc(r.pools, func(id string, _ map[string][]string) bool { return !there(id) })
	if len(r.pools) != n {
		r.save()
	}
}
