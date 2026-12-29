package pool

import (
	"context"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// pendingPageSize is the page size used against Syncthing's need lists.
const pendingPageSize = 500

// maxPendingPages stops a runaway loop should Syncthing ever keep sending
// full pages of new paths; the result is then marked truncated.
var maxPendingPages = 10000

// Pending lists what this device (device == "") or a member (name or device
// ID prefix) still needs of the pool, at most limit files (limit <= 0: all),
// live from Syncthing (spec §5a.1). A pool that is not member, whose data
// folder blackup holds (no pool log) or pauses (folder overlaps another
// pool), or that Syncthing cannot report on or has paused, is refused. The
// REST calls run without holding m.mu: the lists can be long.
func (m *Manager) Pending(ctx context.Context, ref, device string, limit int) (model.PendingView, error) {
	if err := m.ready(); err != nil {
		return model.PendingView{}, err
	}
	m.mu.Lock()
	p, _, st, err := m.memberPool(ref)
	if err == nil {
		err = m.pendingBlocked(p, st)
	}
	dev := ""
	if err == nil && device != "" {
		dev, err = resolveMember(st, device)
		if model.KindOf(err) == model.KindNotFound {
			err = model.WithKind(model.KindUsage, err)
		}
	}
	m.mu.Unlock()
	if err != nil {
		return model.PendingView{}, err
	}
	if dev == m.d.Self {
		dev = ""
	}
	unavailable := func(err error) error {
		if syncthing.IsNotReady(err) {
			return err
		}
		return model.Errorf(model.KindConflict, "pool %q is not syncing right now, so what is missing cannot be listed: %v", p.Name, err)
	}
	folder := DataFolderID(p.ID)
	fs, err := m.d.API.FolderStatus(ctx, folder)
	if err != nil {
		return model.PendingView{}, unavailable(err)
	}
	if fs.State == "paused" {
		return model.PendingView{}, model.Errorf(model.KindConflict, "pool %q is paused, so what is missing cannot be listed", p.Name)
	}
	v := model.PendingView{Pool: p.Name, Files: []model.PendingFile{}, TotalItems: fs.NeedTotalItems, TotalBytes: fs.NeedBytes}
	if dev != "" {
		c, err := m.d.API.Completion(ctx, folder, dev)
		if err != nil {
			return model.PendingView{}, unavailable(err)
		}
		v.Device, v.DeviceName, v.TotalItems, v.TotalBytes = dev, st.Members[dev].Name, c.NeedItems, c.NeedBytes
	}
	// seen drops a path a later page repeats: the lists are live, so they
	// can shift between two page requests.
	seen := map[string]bool{}
	for page := 1; ; page++ {
		if page > maxPendingPages {
			v.Truncated = true // gave up paging: there may be more
			return v, nil
		}
		batch, err := m.needPage(ctx, folder, dev, page)
		if err != nil {
			return model.PendingView{}, unavailable(err)
		}
		added := false
		for _, f := range batch {
			if seen[f.Path] {
				continue
			}
			if limit > 0 && len(v.Files) == limit {
				v.Truncated = true
				return v, nil
			}
			seen[f.Path] = true
			added = true
			v.Files = append(v.Files, f)
		}
		// A short page is the last one; a full page with nothing new means
		// Syncthing ignores the page number.
		if len(batch) < pendingPageSize || !added {
			return v, nil
		}
	}
}

// pendingBlocked refuses a pool whose data folder blackup holds (the pool
// log does not exist, see views) or pauses (pathConflict). Other pool
// problems, e.g. an own log that is behind, leave syncing running and do
// not refuse. m.mu must be held.
func (m *Manager) pendingBlocked(p store.Pool, st ledger.PoolState) error {
	if !st.Exists {
		return model.Errorf(model.KindConflict, "pool %q is held (%v), so what is missing cannot be listed", p.Name, errNoPoolLog)
	}
	if err := m.pathConflict(p); err != nil {
		return model.Errorf(model.KindConflict, "pool %q is paused (%v), so what is missing cannot be listed", p.Name, err)
	}
	return nil
}

// needPage fetches one page of what this device (dev == "") or dev still
// needs of folder.
func (m *Manager) needPage(ctx context.Context, folder, dev string, page int) ([]model.PendingFile, error) {
	if dev != "" {
		fs, err := m.d.API.RemoteNeed(ctx, folder, dev, page, pendingPageSize)
		return pendingFiles(fs, ""), err
	}
	np, err := m.d.API.Need(ctx, folder, page, pendingPageSize)
	batch := pendingFiles(np.Progress, "in progress")
	batch = append(batch, pendingFiles(np.Queued, "queued")...)
	return append(batch, pendingFiles(np.Rest, "rest")...), err
}

func pendingFiles(fs []syncthing.NeedFile, group string) []model.PendingFile {
	out := make([]model.PendingFile, 0, len(fs))
	for _, f := range fs {
		action := "change"
		if f.Deleted {
			action = "delete"
		}
		out = append(out, model.PendingFile{Path: f.Name, Size: f.Size, Modified: f.Modified, Action: action, Group: group})
	}
	return out
}
