package versions

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/capped"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/update"
)

// A device without its own backup keeps a copy of what its hub said about a
// pool: the catalogue, and the versions Syncthing kept there. So it can list
// versions without the hub, and at once.

// refreshEvery is how often the hub is asked about a pool at most.
const refreshEvery = time.Minute

// catalogueSince is the first version whose hub knows the operation catalogue.
var catalogueSince = update.Version{Major: 0, Minor: 8, Patch: 0}

// hubVersionTimeout bounds asking an old hub for its version; a var for tests.
var hubVersionTimeout = 10 * time.Second

// errBadAnswer is an answer of the hub that breaks the rules.
var errBadAnswer = errors.New("the hub's list of versions is not valid")

// listing is all that is known of a pool's versions.
type listing struct {
	cat  *catalogue.Catalogue // nil: none. Shared: do not change it.
	hub  []model.KeptVersion  // kept there, as Kept orders them
	info model.ListInfo
}

// hubList is a checked answer of the hub. It is never changed.
type hubList struct {
	cat        *catalogue.Catalogue // nil: the hub has no backup of the pool
	revision   string               // of cat
	kept       []model.KeptVersion
	incomplete bool // kept has gaps
	leftOut    bool // the catalogue lacks paths that are too long
}

// hubCopy is what this device has of one pool from one hub.
type hubCopy struct {
	target string // the hub; never changes
	// The rest is protected by hubCopies.mu.
	list      hubList
	stored    bool          // list is what the file has
	asked     time.Time     // start of the last attempt; zero: none yet
	reachable bool          // its result, as in model.ListInfo
	problem   string        // likewise
	running   chan struct{} // closed when the attempt that runs now ends; nil: none
}

// hubCopies are the copies of all pools. A copy is replaced, never moved to
// another hub: a fetch whose hubCopy is no longer in pools drops its result.
type hubCopies struct {
	// disk is held to read, write or delete files, and to change the hub.
	// It is taken before mu.
	disk    sync.Mutex
	mu      sync.Mutex // never held while working
	pools   map[string]*hubCopy
	ctx     context.Context // ends with Close; fetches run in it
	stop    context.CancelFunc
	fetches sync.WaitGroup
	// sweepProblem is why the last sweep could not delete all (under disk).
	sweepProblem string
}

func newHubCopies() *hubCopies {
	ctx, stop := context.WithCancel(context.Background())
	return &hubCopies{pools: map[string]*hubCopy{}, ctx: ctx, stop: stop}
}

// inBackground runs f, which has to end when its context does, so that Close can
// wait for it; false after Close.
func (s *Service) inBackground(f func(ctx context.Context)) bool {
	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	if s.copies.ctx.Err() != nil {
		return false
	}
	s.copies.fetches.Go(func() { f(s.copies.ctx) })
	return true
}

// Close ends requests for a hub's list and waits for them; afterwards the hub
// is not asked for lists any more.
func (s *Service) Close() {
	s.copies.mu.Lock()
	s.copies.stop()
	s.copies.mu.Unlock()
	s.copies.fetches.Wait()
}

// listing returns what is known of the pool's versions: lists, and what is
// kept here.
func (s *Service) listing(ctx context.Context, p model.BackupPool, refresh bool) (listing, error) {
	l, err := s.lists(ctx, p, refresh)
	if err != nil {
		return listing{}, err
	}
	_, incomplete, err := Kept(ctx, p.Path, model.SourceLocal)
	if err != nil {
		return listing{}, err
	}
	if incomplete || folderThere(p) != nil {
		l.info.Incomplete, l.info.OtherGaps = true, l.info.LeftOut
	}
	return l, nil
}

// lists is a listing whose info does not say whether what is kept here can be
// read, for which the disk has to be read: from this device's own backup or else from
// the copy of the hub's list. Only with refresh, and at most every
// refreshEvery, the hub is asked first; that it failed is no error but in
// info. An error is about this device, or ctx.
func (s *Service) lists(ctx context.Context, p model.BackupPool, refresh bool) (listing, error) {
	var l listing
	if s.hasBackup(p.ID) {
		c, err := s.d.Backup.Catalogue(p.ID)
		if err != nil {
			return listing{}, err
		}
		l = listing{cat: c, hub: []model.KeptVersion{}, info: model.ListInfo{Origin: model.OriginOwn, Reachable: true}}
	} else {
		if refresh {
			if err := s.refresh(ctx, p.ID); err != nil {
				return listing{}, err
			}
		}
		l = s.fromHub(p.ID)
	}
	if l.cat != nil {
		l.info.AsOf = newestState(l.cat)
		l.info.Incomplete = l.info.Incomplete || l.cat.Incomplete ||
			slices.ContainsFunc(l.cat.States, func(st catalogue.State) bool { return st.Unknown })
		l.info.LeftOut = l.info.LeftOut || l.cat.LeftOut > 0
	}
	if l.info.LeftOut { // so far Incomplete stands for everything else
		l.info.Incomplete, l.info.OtherGaps = true, l.info.Incomplete
	}
	return l, nil
}

func newestState(c *catalogue.Catalogue) time.Time {
	for _, st := range slices.Backward(c.States) {
		if !st.Unknown {
			return st.Time
		}
	}
	return time.Time{}
}

// fromHub is the hub's part of a listing, without asking the hub.
func (s *Service) fromHub(poolID string) listing {
	l := listing{hub: []model.KeptVersion{}, info: model.ListInfo{Origin: model.OriginNone}}
	c := s.copyOf(poolID)
	if c == nil {
		l.info.Problem = model.ListNoHub
		return l
	}
	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	if c.list.cat != nil {
		l.cat, l.info.Origin = c.list.cat, model.OriginHub
	}
	if c.list.kept != nil {
		l.hub = c.list.kept
	}
	l.info.Incomplete, l.info.Reachable, l.info.Problem = c.list.incomplete, c.reachable, c.problem
	l.info.LeftOut = c.list.leftOut
	return l
}

// copyOf returns the pool's copy from the hub that is set up now, at first from
// the file; nil without a hub.
func (s *Service) copyOf(poolID string) *hubCopy {
	inMemory := func(target string) *hubCopy {
		s.copies.mu.Lock()
		defer s.copies.mu.Unlock()
		if c := s.copies.pools[poolID]; c != nil && c.target == target {
			return c
		}
		return nil
	}
	target := s.remoteTarget()
	if target == "" {
		return nil
	}
	if c := inMemory(target); c != nil {
		return c
	}
	s.copies.disk.Lock()
	defer s.copies.disk.Unlock()
	if target = s.remoteTarget(); target == "" {
		return nil
	}
	if c := inMemory(target); c != nil {
		return c
	}
	c := &hubCopy{target: target}
	list, err := s.readCopy(poolID, target)
	switch {
	case err == nil:
		c.list, c.stored = list, true
	case !errors.Is(err, fs.ErrNotExist):
		s.d.Log.Warn("cannot use the stored list of the hub's versions", "pool_id", poolID, "err", err)
	}
	s.copies.mu.Lock()
	s.copies.pools[poolID] = c
	s.copies.mu.Unlock()
	return c
}

// refresh asks the hub, unless it was asked within refreshEvery, or waits for
// the attempt that runs already. The attempt goes on if ctx ends: others may
// wait for it, and the next listing has its result.
func (s *Service) refresh(ctx context.Context, poolID string) error {
	c := s.copyOf(poolID)
	if c == nil {
		return nil
	}
	s.copies.mu.Lock()
	running := c.running
	if running == nil {
		now := s.d.Now()
		age := now.Sub(c.asked) // negative: the clock was set back
		if s.copies.ctx.Err() != nil || !c.asked.IsZero() && age >= 0 && age < refreshEvery {
			s.copies.mu.Unlock()
			return nil
		}
		running = make(chan struct{})
		c.running, c.asked = running, now
		old := c.list
		s.copies.fetches.Go(func() { s.fetch(poolID, c, old) })
	}
	s.copies.mu.Unlock()
	select {
	case <-running:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// fetch is one attempt to replace old, the list of c.
func (s *Service) fetch(poolID string, c *hubCopy, old hubList) {
	list, err := s.askCatalogue(poolID, old)
	problem := s.listProblem(err)

	s.copies.disk.Lock()
	defer s.copies.disk.Unlock()
	target := s.remoteTarget()
	s.copies.mu.Lock()
	valid := s.copies.pools[poolID] == c && target == c.target && s.copies.ctx.Err() == nil
	known := c.problem
	store := valid && err == nil && !(c.stored && list.same(old))
	s.copies.mu.Unlock()
	if valid && err != nil && problem != known { // not again every minute
		s.d.Log.Warn("cannot get the hub's list of versions", "pool_id", poolID, "problem", problem, "err", err)
	}
	stored := false
	if store {
		if werr := s.writeCopy(poolID, c.target, list); werr != nil {
			s.d.Log.Warn("cannot store the hub's list of versions", "pool_id", poolID, "err", werr)
		} else {
			stored = true
		}
	}

	s.copies.mu.Lock()
	defer s.copies.mu.Unlock()
	if valid {
		c.problem = problem
		c.reachable = problem != model.ListNoHub && problem != model.ListUnreachable && problem != model.ListSlow
		if err == nil {
			c.list = list
		}
		if store {
			c.stored = stored
		}
	}
	close(c.running)
	c.running = nil
}

func (l hubList) same(o hubList) bool {
	return l.revision == o.revision && l.incomplete == o.incomplete && l.leftOut == o.leftOut && slices.Equal(l.kept, o.kept)
}

// askCatalogue asks the hub for what has changed since old.
func (s *Service) askCatalogue(poolID string, old hubList) (hubList, error) {
	b, err := s.askList(s.copies.ctx, model.RemoteRequest{Op: "catalogue", Pool: poolID, Revision: old.revision})
	if err != nil {
		return hubList{}, err
	}
	return readAnswer(b, old)
}

// listProblem says in a word why there is no new list (see model.ListInfo).
func (s *Service) listProblem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoHub):
		return model.ListNoHub
	case errors.Is(err, errHubSlow):
		return model.ListSlow
	case errors.Is(err, model.ErrHubUnreachable):
		return model.ListUnreachable
	case errors.Is(err, errBadAnswer):
		return model.ListBadAnswer
	case errors.Is(err, capped.ErrTooLarge), model.CodeOf(err) == model.CodeTooLarge:
		return model.ListTooLarge
	case model.CodeOf(olderHub("catalogue", err)) != model.CodeHubUnsupported:
		return model.ListRefused
	}
	// It does not know the question. Only a release that should know it is not
	// too old; a hub that cannot name one is.
	ctx, cancel := context.WithTimeout(s.copies.ctx, hubVersionTimeout)
	defer cancel()
	info, err := s.HubInfo(ctx)
	if errors.Is(err, model.ErrHubUnreachable) {
		return model.ListUnreachable
	}
	if err == nil {
		if v, ok := update.Parse(info.Version); ok && v.Compare(catalogueSince) >= 0 {
			return model.ListRefused
		}
	}
	return model.ListHubOld
}

// changeHub runs change, which writes or removes remote.json, and forgets the
// copies unless the hub is the same as before.
func (s *Service) changeHub(change func() error) error {
	s.copies.disk.Lock()
	defer s.copies.disk.Unlock()
	old := s.remoteTarget()
	if err := change(); err != nil {
		return err
	}
	if now := s.remoteTarget(); now == "" || now != old {
		if err := s.removeCopies(nil, now); err != nil {
			s.d.Log.Warn("cannot delete lists of the hub's versions", "err", err)
		}
	}
	return nil
}

// SweepCopies removes the copies of all pools but members, those this device is
// in, and the copies from a hub that is not set up now.
func (s *Service) SweepCopies(members []string) {
	s.copies.disk.Lock()
	defer s.copies.disk.Unlock()
	target, err := s.readTarget()
	if err != nil {
		return // whose copies may stay is not known
	}
	member := map[string]bool{}
	for _, id := range members {
		member[id] = target != ""
	}
	problem := ""
	if err := s.removeCopies(member, target); err != nil {
		problem = err.Error()
	}
	if problem != "" && problem != s.copies.sweepProblem { // not again after every tick
		s.d.Log.Warn("cannot delete lists of the hub's versions", "err", problem)
	}
	s.copies.sweepProblem = problem
}
