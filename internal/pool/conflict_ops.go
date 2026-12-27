package pool

import (
	"context"
	"os"
	"sync"

	"github.com/masteradmin-ch/blackup/internal/conflict"
	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// conflictPool resolves ref to a pool this device is a member of (anything
// else is KindNotFound) and returns its folder path and its members by device
// ID (name only; a ledger that cannot be read just means no names).
func (m *Manager) conflictPool(ref string) (store.Pool, map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.resolve(ref)
	if err != nil {
		return store.Pool{}, nil, err
	}
	if p.Status != store.StatusMember {
		return store.Pool{}, nil, model.Errorf(model.KindNotFound, "not a member of pool %q", ref)
	}
	var members map[string]string
	if st, err := m.ledger(p.ID).State(); err == nil {
		members = make(map[string]string, len(st.Members))
		for id, mem := range st.Members {
			members[id] = mem.Name
		}
	}
	return p, members, nil
}

// openPoolRoot opens the pool folder; the caller closes it.
func openPoolRoot(p store.Pool) (*os.Root, error) {
	root, err := os.OpenRoot(p.Path)
	if err != nil {
		return nil, model.Errorf(model.KindNotFound, "pool folder %s is not accessible: %v", p.Path, err)
	}
	return root, nil
}

// Conflicts lists the Syncthing conflict copies in the pool folder of ref:
// Files are the paths relative to it (sorted), Items the same copies with
// both sides' size and mtime. The walk keeps every non-directory entry whose
// name carries a conflict marker (so also symlinks, which Items flag as not
// regular) and runs without holding m.mu, as it may be slow on big pools.
func (m *Manager) Conflicts(ctx context.Context, ref string) (model.ConflictsView, error) {
	p, members, err := m.conflictPool(ref)
	if err != nil {
		return model.ConflictsView{}, err
	}
	root, err := openPoolRoot(p)
	if err != nil {
		return model.ConflictsView{}, err
	}
	defer root.Close()
	files, err := conflictFiles(ctx, p.Path)
	if err != nil {
		return model.ConflictsView{}, err
	}
	if files == nil {
		files = []string{}
	}
	return model.ConflictsView{Files: files, Items: conflict.List(root, files, members)}, nil
}

// ConflictDiff shows one conflict copy against its current file.
func (m *Manager) ConflictDiff(_ context.Context, ref, path string) (model.ConflictDiffView, error) {
	p, members, err := m.conflictPool(ref)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	root, err := openPoolRoot(p)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	defer root.Close()
	return conflict.Show(root, path, members)
}

// resolveLock returns the lock that serializes the conflict resolves of one
// pool: a second request for the same copies then sees the files as the
// first left them (not_found, changed) instead of failing mid-move.
func (m *Manager) resolveLock(poolID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.resolving == nil {
		m.resolving = map[string]*sync.Mutex{}
	}
	l, ok := m.resolving[poolID]
	if !ok {
		l = &sync.Mutex{}
		m.resolving[poolID] = l
	}
	return l
}

// ResolveConflicts resolves conflict copies of the pool (see conflict.Resolve)
// and records every resolved copy in the pool's local history (action
// "resolved", Device this device, Note "keep current; copy from <origin>" or
// "take copy; copy from <origin>" with the origin's name or short ID). The
// history stays local and unsynced. If at least one copy was resolved,
// OnConflictsChanged is called once. Resolves of one pool run one after the
// other.
func (m *Manager) ResolveConflicts(_ context.Context, ref string, req model.ResolveRequest) (model.ResolveResult, error) {
	p, members, err := m.conflictPool(ref)
	if err != nil {
		return model.ResolveResult{}, err
	}
	l := m.resolveLock(p.ID)
	l.Lock()
	defer l.Unlock()
	root, err := openPoolRoot(p)
	if err != nil {
		return model.ResolveResult{}, err
	}
	defer root.Close()
	res, err := conflict.Resolve(root, req, m.d.Now())
	if err != nil {
		return model.ResolveResult{}, err
	}
	note := "keep current"
	if req.Keep == "copy" {
		note = "take copy"
	}
	var entries []history.Entry
	for i := range res.Items {
		it := &res.Items[i]
		it.Origin = conflict.OriginName(it.Origin, members)
		if it.Result != conflict.ResultResolved {
			continue
		}
		entries = append(entries, history.Entry{At: m.d.Now().UTC(), Action: history.ActionResolved, Path: it.CurrentPath,
			Device: m.d.Self, Origin: history.OriginLocal, Note: note + "; copy from " + it.Origin})
	}
	if len(entries) > 0 {
		m.mu.Lock()
		m.lastChange[p.ID] = m.d.Now()
		m.appendHistory(p.ID, entries...)
		m.mu.Unlock()
		if m.d.OnConflictsChanged != nil {
			m.d.OnConflictsChanged()
		}
	}
	return res, nil
}
