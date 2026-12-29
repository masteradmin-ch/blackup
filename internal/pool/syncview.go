package pool

import (
	"context"
	"slices"
	"time"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// displayTimeout bounds all Syncthing calls of one command (or one stats
// sample) that only feed a display: member completion, device statistics,
// connections, folder state. They share one deadline, so a stuck Syncthing
// holds the manager lock for at most this long; the affected fields then
// stay unknown (null / "?") and the command still succeeds.
var displayTimeout = 5 * time.Second

func displayContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, displayTimeout)
}

// peerSync asks Syncthing how complete each other member's copy of pool p's
// data folder is, with exactly one REST call per other member (spec §4.4).
// Syncthing computes it from the member's index as this device knows it, so
// for a disconnected member it is the state when it was last seen. A failed
// call leaves that member's entry nil (unknown) and is logged at debug. For a
// pool that is not member (no data folder) the map is empty.
func (m *Manager) peerSync(ctx context.Context, p store.Pool, st ledger.PoolState) map[string]*syncthing.Completion {
	out := map[string]*syncthing.Completion{}
	if p.Status != store.StatusMember {
		return out
	}
	for _, dev := range memberPeers(st, m.d.Self) {
		if m.ready() != nil {
			out[dev] = nil
			continue
		}
		c, err := m.d.API.Completion(ctx, DataFolderID(p.ID), dev)
		if err != nil {
			m.d.Log.Debug("cannot query member completion", "pool", p.ID, "device", dev, "err", err)
			out[dev] = nil
			continue
		}
		out[dev] = &c
	}
	return out
}

// memberViews lists the pool's members with what this device knows about
// their sync state; stats is lastStats' answer, sync peerSync's
// result. This device's own entry keeps the sync fields empty (spec §4.2).
// LastSynced comes from the statistics sampled in the Tick (spec §5a.3) of
// pool id.
func (m *Manager) memberViews(id string, st ledger.PoolState, conns map[string]syncthing.Connection, stats map[string]syncthing.DeviceStat, sync map[string]*syncthing.Completion) []model.MemberView {
	out := []model.MemberView{}
	for _, mem := range st.SortedMembers() {
		mv := model.MemberView{Device: mem.Device, Name: mem.Name, Self: mem.Device == m.d.Self, Addresses: []string{}}
		if !mv.Self {
			mv.Online = conns[mem.Device].Connected
			stat, asked := stats[mem.Device]
			mv.LastSeen = seenAt(stat.LastSeen)
			mv.Addresses = slices.Clone(orEmpty(st.Addresses[mem.Device]))
			if c := sync[mem.Device]; c != nil {
				pct := c.Completion
				mv.Completion, mv.NeedFiles, mv.NeedBytes = &pct, c.NeedItems, c.NeedBytes
			}
			if at, ok := m.d.Stats.LastSynced(id, mem.Device); ok {
				mv.LastSynced = &at
				if mv.LastSeen == nil && m.ready() != nil { // started paused: seen then at the latest
					mv.LastSeen = &at
				}
			}
			mv.NeverSeen = asked && mv.LastSeen == nil && mv.LastSynced == nil && !mv.Online
		}
		out = append(out, mv)
	}
	return out
}

// queryDeviceStats asks when Syncthing last saw the other devices and keeps
// the answer for a pause. The caller holds m.mu.
func (m *Manager) queryDeviceStats(ctx context.Context) (map[string]syncthing.DeviceStat, error) {
	if m.ready() != nil {
		return nil, syncthing.ErrSuspended
	}
	stats, err := m.d.API.DeviceStats(ctx)
	if err == nil {
		m.deviceStats = stats
	}
	return stats, err
}

// lastStats is queryDeviceStats for a display: when Syncthing does not
// answer, it is the last answer. The caller holds m.mu.
func (m *Manager) lastStats(ctx context.Context) map[string]syncthing.DeviceStat {
	stats, err := m.queryDeviceStats(ctx)
	if err != nil {
		m.d.Log.Debug("cannot query device statistics", "err", err)
		return m.deviceStats
	}
	return stats
}

// seenAt turns Syncthing's lastSeen into a pointer, nil for "never".
// Syncthing reports "never" as the Unix epoch rendered in its local time
// zone (spike, spec §9), so the check must not depend on the zone.
func seenAt(t time.Time) *time.Time {
	if t.Unix() <= 0 || t.UTC().Year() <= 1970 { // Unix<=0 also covers the zero time
		return nil
	}
	return &t
}
