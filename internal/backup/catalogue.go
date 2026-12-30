package backup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strconv"
	"sync"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/fsutil"
)

const catalogueSuffix = ".cat"

// leftOutSuffix is added to a catalogue's file name for the file that holds its
// LeftOut, which the encoded catalogue has no place for. It is there only if
// entries were left out.
const leftOutSuffix = ".leftout"

// keepDecoded is how many catalogues stay in memory: the pools used last.
const keepDecoded = 2

// Catalogues keeps one catalogue per pool, <dir>/<pool-id>.cat (0600). A
// catalogue is derived from the archive lists of the index: it holds their
// contents, and as Unknown the archives of the repository that have no list.
//
// Every access compares it with the index (names and times, from the heads
// only) and makes up for what is missing, so it does not matter whether the
// index was changed by a run that crashed or by a version without catalogues.
// If the file is missing, damaged or of another format, or if a new archive is
// not the newest, it is built anew from all lists. What the index alone cannot
// tell is which archives the repository has beyond it: after any such surprise
// the catalogue is Incomplete until the next Reconciled.
//
// Nothing here can make a backup fail: problems are logged.
type Catalogues struct {
	dir   string
	index *Index
	log   *slog.Logger
	items func(poolID, archive string) ([]borg.Item, error) // index.Items; tests count the calls

	mu     sync.Mutex             // protects the rest; never held while working
	locks  map[string]*sync.Mutex // one per pool, for its file; never held while waiting for borg
	recent []decoded              // the pool used last comes first
	frozen map[string]*catalogue.Catalogue
	named  map[string]bool // archives with too long a name that were logged
}

// decoded is a catalogue that may have been handed out: it is never changed,
// only replaced.
type decoded struct {
	poolID string
	cat    *catalogue.Catalogue
}

func NewCatalogues(dir string, index *Index, log *slog.Logger) *Catalogues {
	return &Catalogues{dir: dir, index: index, log: log, items: index.Items, locks: map[string]*sync.Mutex{},
		frozen: map[string]*catalogue.Catalogue{}, named: map[string]bool{}}
}

// archives lists the archives of the index for the catalogue.
func (cs *Catalogues) archives(poolID string) ([]borg.Archive, error) {
	as, err := cs.index.Archives(poolID)
	return cs.withoutLong(poolID, as), err
}

// withoutLong leaves out archives whose name is longer than a catalogue may
// have. Backups never make one, but somebody can by hand; a device would refuse
// the whole catalogue because of it.
func (cs *Catalogues) withoutLong(poolID string, as []borg.Archive) []borg.Archive {
	return slices.DeleteFunc(slices.Clone(as), func(a borg.Archive) bool {
		if len(a.Name) <= catalogue.MaxArchive {
			return false
		}
		cs.mu.Lock()
		known := cs.named[a.Name]
		cs.named[a.Name] = true
		cs.mu.Unlock()
		if !known {
			cs.log.Warn("an archive is left out of the catalogue: its name is too long", "pool_id", poolID, "archive", a.Name)
		}
		return true
	})
}

// Get returns the pool's catalogue as the index is now. It is shared: do not
// change it. If it cannot be stored, it is returned all the same. While the
// pool is frozen it is the catalogue from before.
func (cs *Catalogues) Get(poolID string) (*catalogue.Catalogue, error) {
	return cs.get(context.Background(), poolID)
}

// Warm does the work of the next Get ahead of time. When ctx ends it stops
// after the list it is reading and keeps nothing.
func (cs *Catalogues) Warm(ctx context.Context, poolID string) error {
	_, err := cs.get(ctx, poolID)
	return err
}

func (cs *Catalogues) get(ctx context.Context, poolID string) (*catalogue.Catalogue, error) {
	cs.mu.Lock()
	c := cs.frozen[poolID]
	cs.mu.Unlock()
	if c != nil {
		return c, nil
	}
	path, unlock, err := cs.lock(poolID)
	if err != nil {
		return nil, err
	}
	defer unlock()
	index, err := cs.archives(poolID)
	if err != nil {
		return nil, err
	}
	if c = cs.decoded(poolID); c == nil {
		c, _ = readCatalogue(path) // catchUp reports the error
	}
	if c != nil && cs.compare(ctx, poolID, c, index).none() {
		cs.keep(poolID, c)
		return c, nil
	}
	c = cs.catchUp(ctx, poolID, path, index, change{})
	if err := ctx.Err(); err != nil { // lists are missing in it
		return nil, err
	}
	cs.store(poolID, path, c)
	return c, nil
}

// Added takes in the archive a run has just made and written to the index.
func (cs *Catalogues) Added(poolID string, a borg.Archive, items []borg.Item) {
	cs.update(poolID, change{added: a.Name, items: items}, nil)
}

// Dropped takes out archives that were pruned and removed from the index.
func (cs *Catalogues) Dropped(poolID string, names ...string) {
	if len(names) > 0 {
		cs.update(poolID, change{dropped: names}, nil)
	}
}

// Reconciled compares the catalogue with the archives in the repository: those
// without a list become Unknown, and nothing is missing any more. Archives the
// repository no longer has stay as long as the index lists them.
func (cs *Catalogues) Reconciled(poolID string, repo []borg.Archive) {
	cs.update(poolID, change{}, func(c *catalogue.Catalogue, index []borg.Archive) {
		// Every archive of the index has a state by now.
		c.Reconcile(slices.Concat(index, cs.withoutLong(poolID, repo)))
	})
}

// MarkIncomplete notes that the repository may have an archive the index does
// not list, until the next Reconciled. If there is no catalogue to mark, the
// next one is built anew and incomplete anyway.
func (cs *Catalogues) MarkIncomplete(poolID string) {
	path, unlock, err := cs.lock(poolID)
	if err != nil {
		cs.log.Warn("cannot update the catalogue", "pool_id", poolID, "err", err)
		return
	}
	defer unlock()
	c, err := cs.private(poolID, path)
	switch {
	case err != nil:
		cs.forget(poolID, path)
	case !c.Incomplete:
		c.Incomplete = true
		cs.store(poolID, path, c)
	}
}

// Freeze makes Get return the catalogue as it is now, as incomplete, until
// release is called: a reindex changes the index list by list, and following
// each step could mean a new build every time.
func (cs *Catalogues) Freeze(poolID string) (release func()) {
	c, err := cs.Get(poolID)
	if err != nil { // then Get goes on reporting it
		return func() {}
	}
	c = c.Clone()
	c.Incomplete = true
	cs.mu.Lock()
	cs.frozen[poolID] = c
	cs.mu.Unlock()
	return func() {
		cs.mu.Lock()
		delete(cs.frozen, poolID)
		cs.mu.Unlock()
	}
}

// Forget deletes the pool's catalogue. The next access builds it anew.
func (cs *Catalogues) Forget(poolID string) {
	path, unlock, err := cs.lock(poolID)
	if err != nil {
		cs.log.Warn("cannot delete the catalogue", "pool_id", poolID, "err", err)
		return
	}
	defer unlock()
	cs.forget(poolID, path)
}

// change is what a caller knows about the difference between catalogue and
// index: no surprise, and no list to read.
type change struct {
	added   string // an archive with its items
	items   []borg.Item
	dropped []string
}

// update brings the catalogue up to date, applies then and stores the result.
func (cs *Catalogues) update(poolID string, ch change, then func(c *catalogue.Catalogue, index []borg.Archive)) {
	path, unlock, err := cs.lock(poolID)
	if err != nil {
		cs.log.Warn("cannot update the catalogue", "pool_id", poolID, "err", err)
		return
	}
	defer unlock()
	index, err := cs.archives(poolID)
	if err != nil {
		cs.log.Warn("cannot update the catalogue: the index cannot be read", "pool_id", poolID, "err", err)
		cs.forget(poolID, path)
		return
	}
	c := cs.catchUp(context.Background(), poolID, path, index, ch)
	if then != nil {
		then(c, index)
	}
	cs.store(poolID, path, c)
}

// catchUp returns a catalogue that agrees with the index and that nobody else
// has: the last one with the differences made up for, or a new one. It is of no
// use if ctx ended.
func (cs *Catalogues) catchUp(ctx context.Context, poolID, path string, index []borg.Archive, ch change) *catalogue.Catalogue {
	c, err := cs.private(poolID, path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			cs.log.Warn("cannot use the stored catalogue", "pool_id", poolID, "err", err)
		}
		return cs.build(ctx, poolID, index)
	}
	c.Drop(ch.dropped...)
	d := cs.compare(ctx, poolID, c, index)
	if d.rebuild {
		return cs.build(ctx, poolID, index)
	}
	c.Drop(d.gone...)
	surprise := len(d.gone) > 0
	for _, a := range d.fresh {
		items := ch.items
		if a.Name != ch.added {
			surprise = true
			if items, err = cs.list(ctx, poolID, a.Name); err != nil {
				return cs.build(ctx, poolID, index)
			}
		}
		before := c.LeftOut
		if err := c.Add(a, items); err != nil { // the clock was set back, or an older archive appeared
			return cs.build(ctx, poolID, index)
		}
		cs.logLeftOut(poolID, c.LeftOut-before)
	}
	c.Incomplete = c.Incomplete || surprise
	return c
}

// list reads the list of an archive, unless ctx ended.
func (cs *Catalogues) list(ctx context.Context, poolID, archive string) ([]borg.Item, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return cs.items(poolID, archive)
}

// build makes the catalogue from all lists of the index.
func (cs *Catalogues) build(ctx context.Context, poolID string, index []borg.Archive) *catalogue.Catalogue {
	cs.log.Info("building the catalogue from the archive lists", "pool_id", poolID, "archives", len(index))
	c := catalogue.Build(index, func(name string) ([]borg.Item, error) { return cs.list(ctx, poolID, name) })
	c.Incomplete = true
	cs.logLeftOut(poolID, c.LeftOut)
	return c
}

func (cs *Catalogues) logLeftOut(poolID string, n int) {
	if n > 0 {
		cs.log.Warn("files are missing in the catalogue: their path or link target is too long", "pool_id", poolID, "entries", n)
	}
}

// difference is what separates a catalogue from the index.
type difference struct {
	rebuild bool           // cannot be made up for step by step
	gone    []string       // known states the index no longer lists
	fresh   []borg.Archive // archives without a state, the oldest first
}

func (d difference) none() bool { return !d.rebuild && len(d.gone) == 0 && len(d.fresh) == 0 }

// compare reads no lists, except those of archives that are in the index
// although their state is Unknown: damaged ones, or listed since.
func (cs *Catalogues) compare(ctx context.Context, poolID string, c *catalogue.Catalogue, index []borg.Archive) difference {
	states := make(map[string]catalogue.State, len(c.States))
	for _, st := range c.States {
		states[st.Archive] = st
	}
	var d difference
	listed := make(map[string]bool, len(index))
	for _, a := range slices.Backward(index) { // the index lists the newest first
		listed[a.Name] = true
		st, ok := states[a.Name]
		switch {
		case !ok:
			d.fresh = append(d.fresh, a)
		case !st.Time.Equal(a.Time):
			return difference{rebuild: true} // its list was written anew
		case st.Unknown:
			if _, err := cs.list(ctx, poolID, a.Name); err == nil {
				return difference{rebuild: true}
			}
		}
	}
	for _, st := range c.States {
		if !st.Unknown && !listed[st.Archive] {
			d.gone = append(d.gone, st.Archive)
		}
	}
	return d
}

// store writes the catalogue and keeps it in memory. If it cannot be written,
// the one in memory serves until it is pushed out or the daemon ends.
func (cs *Catalogues) store(poolID, path string, c *catalogue.Catalogue) {
	b, err := catalogue.Encode(c)
	if err == nil && c.LeftOut > 0 { // first: rather said once too often than not
		err = fsutil.WriteFileAtomic(path+leftOutSuffix, []byte(strconv.Itoa(c.LeftOut)), 0o600)
	}
	if err == nil {
		err = fsutil.WriteFileAtomic(path, b, 0o600)
	}
	if err == nil && c.LeftOut == 0 {
		if err = os.Remove(path + leftOutSuffix); errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
	}
	if err != nil {
		cs.log.Warn("cannot store the catalogue", "pool_id", poolID, "err", err)
		cs.forget(poolID, path)
	} else {
		removeStaleTemps(cs.dir, "catalogue", func(format string, args ...any) { cs.log.Warn(fmt.Sprintf(format, args...)) })
	}
	cs.keep(poolID, c)
}

func (cs *Catalogues) forget(poolID, path string) {
	cs.mu.Lock()
	cs.recent = without(cs.recent, poolID)
	cs.mu.Unlock()
	for _, p := range []string{path, path + leftOutSuffix} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			cs.log.Warn("cannot delete the catalogue", "pool_id", poolID, "err", err)
		}
	}
}

// private returns a copy of the pool's last catalogue that may be changed: of
// the one in memory, else from the file.
func (cs *Catalogues) private(poolID, path string) (*catalogue.Catalogue, error) {
	if c := cs.decoded(poolID); c != nil {
		return c.Clone(), nil
	}
	return readCatalogue(path)
}

func readCatalogue(path string) (*catalogue.Catalogue, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := catalogue.Decode(b)
	if err != nil {
		return nil, err
	}
	n, err := os.ReadFile(path + leftOutSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	// A file that says nothing sensible still says that something is missing.
	if c.LeftOut, err = strconv.Atoi(string(n)); err != nil || c.LeftOut < 1 {
		c.LeftOut = 1
	}
	return c, nil
}

// lock waits for the pool's lock and returns the path of its file.
func (cs *Catalogues) lock(poolID string) (path string, unlock func(), err error) {
	path, err = poolFile(cs.dir, poolID, catalogueSuffix)
	if err != nil {
		return "", nil, err
	}
	cs.mu.Lock()
	l := cs.locks[poolID]
	if l == nil {
		l = &sync.Mutex{}
		cs.locks[poolID] = l
	}
	cs.mu.Unlock()
	l.Lock()
	return path, l.Unlock, nil
}

// decoded returns the pool's catalogue if it is in memory, else nil.
func (cs *Catalogues) decoded(poolID string) *catalogue.Catalogue {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, d := range cs.recent {
		if d.poolID == poolID {
			return d.cat
		}
	}
	return nil
}

func (cs *Catalogues) keep(poolID string, c *catalogue.Catalogue) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.recent = slices.Insert(without(cs.recent, poolID), 0, decoded{poolID, c})
	if len(cs.recent) > keepDecoded {
		cs.recent = slices.Delete(cs.recent, keepDecoded, len(cs.recent))
	}
}

func without(ds []decoded, poolID string) []decoded {
	return slices.DeleteFunc(ds, func(d decoded) bool { return d.poolID == poolID })
}
