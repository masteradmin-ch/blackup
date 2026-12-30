package pool

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// BackupPools lists every pool with what the backup scheduler needs (spec
// §4.1), sorted by name. Syncthing is asked after m.mu is released. A pool
// that still waits for its first content (awaitingContent) is not complete;
// only for such a pool are the other members' completions queried too.
func (m *Manager) BackupPools(ctx context.Context) ([]model.BackupPool, error) {
	m.mu.Lock()
	var out []model.BackupPool
	waiting := map[string]ledger.PoolState{} // member pools in m.contentWait
	for _, p := range m.d.Store.Pools() {
		last, ok := m.lastChange[p.ID]
		if !ok || last.Before(m.started) {
			last = m.started
		}
		member := p.Status == store.StatusMember
		out = append(out, model.BackupPool{ID: p.ID, Name: p.Name, Path: p.Path, Member: member, LastChange: last, KeepVersionsS: KeepVersions(p), MarkerPending: p.MarkerPending})
		if _, wait := m.contentWait[p.ID]; wait && member {
			waiting[p.ID], _ = m.ledger(p.ID).State() // unreadable: no members seen, the pool keeps waiting
		}
	}
	m.mu.Unlock()
	slices.SortFunc(out, func(a, b model.BackupPool) int { return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID) })
	var conns map[string]syncthing.Connection // asked once, only for a waiting pool
	for i := range out {
		if !out[i].Member || m.ready() != nil { // nobody sees whether it is complete
			continue
		}
		fs, err := m.d.API.FolderStatus(ctx, DataFolderID(out[i].ID))
		out[i].Complete = err == nil && fs.State == "idle" && fs.NeedTotalItems == 0
		if st, wait := waiting[out[i].ID]; wait && err == nil {
			if conns == nil {
				conns = m.connections(ctx)
			}
			sync := m.peerSync(ctx, store.Pool{ID: out[i].ID, Status: store.StatusMember}, st)
			m.mu.Lock()
			// the pool may have changed while m.mu was released
			if p, ok := m.d.Store.Get(out[i].ID); !ok || p.Status != store.StatusMember {
				out[i].Complete = false
			} else if m.awaitingContent(out[i].ID, fs, st, sync, conns) {
				out[i].Complete = false
			}
			m.mu.Unlock()
		}
	}
	return out, nil
}

// PoolTree is what belongs to a pool according to Syncthing, for the explorer
// (versions.Deps.Tree). While paused there is none.
func (m *Manager) PoolTree(ctx context.Context, poolID string) (versions.Tree, error) {
	if err := m.ready(); err != nil {
		return versions.Tree{}, err
	}
	var t versions.Tree
	m.mu.Lock()
	if st, err := m.ledger(poolID).State(); err == nil {
		t.Ignores = st.Ignores
	}
	m.mu.Unlock()
	from := time.Now().Truncate(time.Second) // as StateChanged is cut
	var err error
	if t.Entries, err = m.d.API.Browse(ctx, DataFolderID(poolID)); err != nil {
		return t, err
	}
	// If this device has as much as there is and needs nothing, the tree has
	// nothing that is ignored here.
	fs, err := m.d.API.FolderStatus(ctx, DataFolderID(poolID))
	all := err == nil && fs.NeedTotalItems == 0 && fs.LocalFiles == fs.GlobalFiles &&
		fs.LocalDirectories == fs.GlobalDirectories && fs.LocalSymlinks == fs.GlobalSymlinks
	t.MayHaveIgnored = !all
	t.Idle = err == nil && fs.State == "idle" && !fs.StateChanged.IsZero() && fs.StateChanged.Before(from)
	return t, nil
}

// PoolFile is what Syncthing knows of one path of a pool, for the explorer
// (versions.Deps.File); ok is false if it never heard of it.
func (m *Manager) PoolFile(ctx context.Context, poolID, path string) (info syncthing.FileInfo, ok bool, err error) {
	if err := m.ready(); err != nil {
		return syncthing.FileInfo{}, false, err
	}
	return m.d.API.LocalFile(ctx, DataFolderID(poolID), path)
}

// MemberPools are the IDs of the pools this device is in. It reads only the
// local store, so it may be called often.
func (m *Manager) MemberPools() []string {
	out := []string{}
	for _, p := range m.d.Store.Pools() {
		if p.Status == store.StatusMember {
			out = append(out, p.ID)
		}
	}
	return out
}

// IsMember reports whether device is a current member of the local member
// pool poolID (the hub's check for client restores, spec §7a.6).
func (m *Manager) IsMember(poolID, device string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.d.Store.Get(poolID)
	if !ok || p.Status != store.StatusMember {
		return false
	}
	st, err := m.ledger(poolID).State()
	return err == nil && st.IsMember(device)
}

// PoolsOf lists the local member pools that device is a member of.
func (m *Manager) PoolsOf(device string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []string{}
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		if st, err := m.ledger(p.ID).State(); err == nil && st.IsMember(device) {
			out = append(out, p.ID)
		}
	}
	return out
}

// DeviceName is device's name in any local pool's ledger ("" if unknown);
// the hub names a member with it (Phase-4 spec §4.3 rule 4).
func (m *Manager) DeviceName(device string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deviceNames()[device]
}

// DevicesSeen lists the other members of all member pools with when
// Syncthing last saw them (spec §6.1 hint).
//
// While paused it is refused: this device then sees nobody.
func (m *Manager) DevicesSeen(ctx context.Context) ([]model.SeenDevice, error) {
	m.mu.Lock()
	byID := map[string]*model.SeenDevice{}
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		st, err := m.ledger(p.ID).State()
		if err != nil {
			m.logOnce(slog.LevelWarn, p.ID+"\x00devices-seen", "cannot read the pool ledger to list devices seen", "pool", p.Name, "err", err)
			continue
		}
		m.forgetOnce(p.ID + "\x00devices-seen")
		for _, mem := range st.SortedMembers() {
			if mem.Device == m.d.Self {
				continue
			}
			d := byID[mem.Device]
			if d == nil {
				d = &model.SeenDevice{Device: mem.Device, Name: mem.Name, Pools: []string{}}
				byID[mem.Device] = d
			}
			d.Pools = append(d.Pools, p.ID)
		}
	}
	m.mu.Unlock()
	if err := m.ready(); err != nil {
		return nil, err
	}
	stats, err := m.d.API.DeviceStats(ctx)
	if err != nil {
		return nil, err
	}
	conns := m.connections(ctx)
	out := make([]model.SeenDevice, 0, len(byID))
	for id, d := range byID {
		d.LastSeen = seenAt(stats[id].LastSeen)
		d.Online = conns[id].Connected
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b model.SeenDevice) int { return strings.Compare(a.Name+a.Device, b.Name+b.Device) })
	return out, nil
}
