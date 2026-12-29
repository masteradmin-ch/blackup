package pool

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/conflict"
	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncname"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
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
	items := conflict.List(root, files, members)
	m.nameInUse(ctx, p.ID, items, members)
	return model.ConflictsView{Files: files, Items: items, FileCount: conflictedFiles(files), KeepVersionsS: KeepVersions(p)}, nil
}

// inUseTimeout bounds all Syncthing lookups of one listing; what is not
// answered by then stays without a name. A var only for tests.
var inUseTimeout = 2 * time.Second

// nameInUse sets InUseBy of the items. Syncthing puts the short ID of the
// device whose version won into the copy's name. That device made the version
// in use only as long as nobody changed the file since the conflict, which
// madeByWinner checks with Syncthing's own records. In any doubt there is no
// name.
func (m *Manager) nameInUse(ctx context.Context, poolID string, items []model.ConflictItem, members map[string]string) {
	if m.ready() != nil {
		return // the records are Syncthing's
	}
	ctx, cancel := context.WithTimeout(ctx, inUseTimeout)
	defer cancel()
	records := map[string]syncthing.FileInfo{} // by path; zero: not known
	record := func(path string) (syncthing.FileInfo, error) {
		if info, ok := records[path]; ok {
			return info, nil
		}
		info, _, err := m.d.API.LocalFile(ctx, DataFolderID(poolID), path)
		if err == nil {
			records[path] = info
		}
		return info, err
	}
	for i := range items {
		it := &items[i]
		_, winner, ok := conflict.Parse(it.Path)
		name, member := conflict.MemberName(winner, members)
		if !ok || !member || !it.Current.Exists {
			continue
		}
		current, err := record(it.CurrentPath)
		var copied syncthing.FileInfo
		if err == nil {
			copied, err = record(it.Path)
		}
		if err != nil {
			m.d.Log.Debug("cannot tell who made the version in use", "pool", poolID, "err", err)
			return // Syncthing is not answering: do not ask for every file
		}
		if madeByWinner(winner, it.Path, it.Current, current, copied) {
			it.InUseBy = name
		}
	}
}

// copyRecordSlack is how far Syncthing's record of a new copy may lie from
// the time in its name.
const copyRecordSlack = 60 // seconds

// madeByWinner reports whether the version in use is still the one with which
// winner won the conflict: winner changed the file last, before the copy was
// made (later it may have put another version in place, e.g. by taking a copy
// or restoring), and the record describes the file on disk (else there is an
// edit Syncthing has not scanned yet). When the copy was made is known only
// if its name and its record agree: an edit of the copy moves the record, and
// a device in another time zone writes another time. The two devices' clocks
// are compared, so a winner whose clock is behind by more than the time
// between the conflict and its own later change goes unnoticed.
func madeByWinner(winner, copyPath string, onDisk model.ConflictSide, current, copied syncthing.FileInfo) bool {
	if current.ModifiedBy != winner || current.Deleted || current.Invalid ||
		current.Size != onDisk.Size || !current.Modified.Equal(onDisk.MTime) {
		return false
	}
	won, okWon := current.ChangedAt(winner)
	recorded, okRecord := copied.FirstChangedAt()
	named, okName := syncname.ConflictTime(copyPath)
	if !okWon || !okRecord || !okName {
		return false
	}
	made := named.Unix()
	if d := recorded - made; d < -copyRecordSlack || d > copyRecordSlack {
		return false
	}
	return won < min(made, recorded)
}

// ConflictDiff shows one conflict copy against its current file.
func (m *Manager) ConflictDiff(ctx context.Context, ref, path string) (model.ConflictDiffView, error) {
	p, members, err := m.conflictPool(ref)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	root, err := openPoolRoot(p)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	defer root.Close()
	view, err := conflict.Show(ctx, root, path, members)
	if err != nil {
		return model.ConflictDiffView{}, err
	}
	items := []model.ConflictItem{view.Item}
	m.nameInUse(ctx, p.ID, items, members)
	view.Item = items[0]
	return view, nil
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
// "resolved", Device this device, Note "keep current" or "take copy"). The
// history stays local and unsynced. If at least one copy was resolved,
// OnConflictsChanged is called once. Resolves of one pool run one after the
// other.
func (m *Manager) ResolveConflicts(_ context.Context, ref string, req model.ResolveRequest) (model.ResolveResult, error) {
	if err := m.ready(); err != nil {
		return model.ResolveResult{}, err
	}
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
			Device: m.d.Self, Origin: history.OriginLocal, Note: note})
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
