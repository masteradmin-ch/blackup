package pool

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/aside"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/realdir"
	"github.com/masteradmin-ch/blackup/internal/store"
)

const (
	sweepEvery  = time.Hour
	defaultKeep = 7 * 24 * time.Hour // where a pool keeps no versions
	finishNew   = 2                  // sets looked through after a start of the daemon
)

// keepAside is how long the sets of a pool are kept. Nobody chose to delete these
// files, so that "no versions" does not count.
func keepAside(p store.Pool) time.Duration {
	if s := KeepVersions(p); s > 0 {
		return time.Duration(s) * time.Second
	}
	return defaultKeep
}

// strictClock is a clock that wrong times of the device do not push ahead: it goes
// on from its own last result, by the time since the device was started, which
// also counts sleep. So that it does not stay behind for good after a start with a
// wrong time, or where the time since the start misses some (a machine paused by
// its host), it goes forward after a day of being behind the clock of the device,
// by what that was ahead at every look of this day.
type strictClock struct {
	started bool
	last    time.Time     // the last result
	at      time.Duration // when that was
	ahead   bool          // the clock of the device has been ahead
	since   time.Duration // at every look since then
	by      time.Duration // by at least this much
}

const (
	believeAfter = 24 * time.Hour
	clockSlack   = time.Minute // two clocks are never read at the same moment
)

func (c *strictClock) now(wall time.Time, boot time.Duration) time.Time {
	wall = wall.Round(0) // only the date counts
	if !c.started {
		c.started, c.last, c.at = true, wall, boot
		return wall
	}
	limit := c.last.Add(boot - c.at)
	by := wall.Sub(limit)
	switch {
	case by <= 0:
		c.ahead, limit = false, wall
	case by < clockSlack:
		c.ahead = false
	case !c.ahead:
		c.ahead, c.since, c.by = true, boot, by
	default:
		c.by = min(c.by, by)
		if boot-c.since >= believeAfter { // what is left counts from the next look
			c.ahead, limit = false, limit.Add(c.by)
		}
	}
	c.last, c.at = limit, boot
	return limit
}

// unfinished is a set in which files may lack the suffix that saves them from
// Syncthing (see aside.FinishSet).
type unfinished struct {
	next   time.Time // no try before
	err    error     // of the last try
	logged bool
}

// Test seams.
var (
	moveAside = aside.Move
	finishSet = aside.FinishSet
)

// tendAside finishes the sets where that is needed, deletes those that are old
// enough, and forgets what is recorded about sets that are gone. A pool is looked
// at for old sets once an hour, but nothing is deleted at the first look after a
// start of the daemon: the clock may not be right yet.
func (m *Manager) tendAside(ctx context.Context, pools []store.Pool) {
	c := &m.clear
	boot := c.boot()
	now := c.clock.now(m.d.Now(), boot)
	for _, p := range pools {
		if ctx.Err() != nil || !m.mayClear(p) {
			continue
		}
		looked, before := c.looked[p.ID]
		look := !before || boot-looked >= sweepEvery
		if !look && len(c.unfinished[p.ID]) == 0 {
			continue
		}
		root, err := os.OpenRoot(p.Path)
		if err != nil {
			continue
		}
		if !before { // the daemon may have ended in the middle of a move
			sets, _ := aside.Sets(root)
			for _, s := range sets[:min(len(sets), finishNew)] {
				m.toFinish(p.ID, s.Name)
			}
		}
		m.finishSets(p, root)
		if look && (!before || m.sweep(ctx, p, root, now)) {
			c.looked[p.ID] = boot
			if sets, err := aside.Sets(root); err == nil && m.mayClear(p) { // still the folder of the pool
				c.records.keep(p.ID, sets)
			}
		}
		root.Close()
	}
	there := func(id string) bool { _, ok := m.d.Store.Get(id); return ok }
	c.records.keepPools(there)
	maps.DeleteFunc(c.looked, func(id string, _ time.Duration) bool { return !there(id) })
	maps.DeleteFunc(c.unfinished, func(id string, _ map[string]*unfinished) bool { return !there(id) })
}

// sweep deletes the old sets of a pool. It reports whether it came to the end.
func (m *Manager) sweep(ctx context.Context, p store.Pool, root *os.Root, now time.Time) bool {
	stopped := false
	removed, err := aside.Sweep(root, now, keepAside(p), func() bool {
		stopped = ctx.Err() != nil || !m.mayClear(p)
		return !stopped
	})
	if len(removed) > 0 {
		m.d.Log.Info("deleted old files that were moved aside", "pool", p.Name, "sets", removed)
	}
	if err != nil {
		m.mu.Lock()
		m.logOnce(slog.LevelWarn, p.ID+"\x00aside-sweep", "cannot delete old files that were moved aside", "pool", p.Name, "err", err)
		m.mu.Unlock()
	}
	return !stopped
}

func (m *Manager) toFinish(poolID, set string) {
	if m.clear.unfinished[poolID] == nil {
		m.clear.unfinished[poolID] = map[string]*unfinished{}
	}
	if m.clear.unfinished[poolID][set] == nil {
		m.clear.unfinished[poolID][set] = &unfinished{}
	}
}

// finishSets tries again what is due.
func (m *Manager) finishSets(p store.Pool, root *os.Root) {
	sets := m.clear.unfinished[p.ID]
	for _, set := range slices.Sorted(maps.Keys(sets)) {
		u := sets[set]
		if m.d.Now().Before(u.next) || !m.mayClear(p) {
			continue
		}
		if u.err = finishSet(root, set); u.err == nil {
			delete(sets, set)
			continue
		}
		u.next = m.d.Now().Add(clearRetry)
		if !u.logged {
			u.logged = true
			m.d.Log.Error("files that were moved aside are not safe yet, will retry", "pool", p.Name, "id", p.ID, "err", u.err)
		}
	}
	m.showAsideIssues(p.ID)
}

func unfinishedIssue(err error) string {
	return fmt.Sprintf("files that were moved aside are not safe yet: %v", err)
}

// AsideSets lists the sets of files moved aside in all pools, also while paused:
// by name of the pool, the newest first. unknown are the IDs of pools that cannot be
// judged now, so that sets may be missing: the folder is not there or cannot be read.
func (m *Manager) AsideSets(ctx context.Context) (out []model.AsideSet, unknown []string) {
	out = []model.AsideSet{}
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		known := ctx.Err() == nil
		if known {
			var sets []model.AsideSet
			sets, known = m.asideSetsOf(p)
			out = append(out, sets...)
		}
		if !known {
			unknown = append(unknown, p.ID)
		}
	}
	return out, unknown
}

// asideSetsOf is AsideSets for one pool; known is false if sets may be missing.
func (m *Manager) asideSetsOf(p store.Pool) (out []model.AsideSet, known bool) {
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	// without the marker this may be the empty mount point of a disk
	if _, err := root.Stat(".stfolder"); err != nil {
		return nil, false
	}
	sets, err := aside.Sets(root)
	known = err == nil
	for _, s := range sets {
		dir, _, err := realdir.Open(root, path.Join(aside.Dir, s.Name), realdir.Fail, 0)
		if err != nil {
			known = false
			continue
		}
		files, top := hasFile(dir), namesIn(dir)
		dir.Close()
		if !files {
			continue // Syncthing removes empty folders
		}
		paths := m.clear.records.get(p.ID, s.Name)
		if len(paths) == 0 {
			paths = top
		}
		n := min(len(paths), shownPaths)
		out = append(out, model.AsideSet{
			PoolID: p.ID, Pool: p.Name, Folder: filepath.Join(p.Path, aside.Dir, s.Name),
			Paths: paths[:n], More: len(paths) - n, At: s.At, Until: s.At.Add(keepAside(p)),
		})
	}
	return out, known
}

// hasFile reports whether there is anything but folders in dir. What cannot be
// read may be a file.
func hasFile(dir *os.Root) bool {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !e.IsDir() }) {
		return true
	}
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		sub, err := realdir.Enter(dir, e.Name())
		if err != nil {
			return !errors.Is(err, fs.ErrNotExist)
		}
		defer sub.Close()
		return hasFile(sub)
	})
}

// namesIn lists what is in dir, sorted.
func namesIn(dir *os.Root) []string {
	entries, _ := fs.ReadDir(dir.FS(), ".")
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
