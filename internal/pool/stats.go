package pool

import (
	"context"

	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/stats"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// trafficNote says why bytes are only shown per device.
const trafficNote = "Syncthing counts bytes per connection to a device, not per pool."

// statsSaveKey is the warnOnce key of a failed statistics save.
const statsSaveKey = "stats-save"

// sampleStats records traffic counters and which connected members are
// completely in sync, at most once per stats interval (spec §5a.3). Only
// connected members are asked: a disconnected member's completion cannot
// change. The caller holds m.mu.
func (m *Manager) sampleStats(ctx context.Context, views []PoolView) {
	now := m.d.Now()
	if !m.lastSample.IsZero() && now.Sub(m.lastSample) < m.cfg.StatsInterval() {
		return
	}
	m.lastSample = now
	conns := m.connections(ctx)
	counters := map[string]stats.Counter{}
	for dev, c := range conns {
		if dev != m.d.Self {
			counters[dev] = stats.Counter{In: c.InBytesTotal, Out: c.OutBytesTotal}
		}
	}
	m.d.Stats.Observe(counters)
	known := map[string]bool{}
	dctx, cancel := displayContext(ctx) // one deadline for all members
	defer cancel()
	for _, v := range views {
		for dev := range v.State.Members {
			known[dev] = true
		}
		if v.Local.Status != store.StatusMember {
			continue
		}
		for _, dev := range memberPeers(v.State, m.d.Self) {
			if !conns[dev].Connected {
				continue
			}
			c, err := m.d.API.Completion(dctx, DataFolderID(v.Local.ID), dev)
			if err != nil {
				m.d.Log.Debug("cannot query member completion", "pool", v.Local.ID, "device", dev, "err", err)
				continue
			}
			if c.Completion >= 100 {
				m.d.Stats.MarkSynced(v.Local.ID, dev, now)
			}
		}
	}
	m.d.Stats.Prune(func(dev string) bool { return known[dev] })
	if err := m.d.Stats.Save(); err != nil {
		m.warnOnce(statsSaveKey, "cannot save statistics", "err", err)
	} else {
		m.forgetOnce(statsSaveKey) // warn again if it fails again later
	}
}

// Stats reports this device's traffic per peer.
func (m *Manager) Stats(context.Context) (model.StatsView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := m.deviceNames()
	v := model.StatsView{Devices: []model.DeviceTraffic{}, Note: trafficNote}
	for _, dev := range m.d.Stats.Devices() {
		t := m.d.Stats.Traffic(dev)
		v.Devices = append(v.Devices, model.DeviceTraffic{Device: dev, Name: names[dev],
			Today: model.Traffic(t.Today), Week: model.Traffic(t.Week), Total: model.Traffic(t.Total)})
	}
	return v, nil
}

// PoolStats reports changes per day (from the history) and each member's
// sync state including when it was last completely in sync.
func (m *Manager) PoolStats(ctx context.Context, ref string) (model.PoolStatsView, error) {
	d, err := m.showLocked(ctx, ref)
	if err != nil {
		return model.PoolStatsView{}, err
	}
	days, err := m.d.History.CountByDay(d.ID, 7)
	if err != nil {
		return model.PoolStatsView{}, err
	}
	out := model.PoolStatsView{Pool: d.Name, Days: make([]model.DayCount, 0, len(days)), Members: d.MemberList}
	for _, c := range days {
		out.Days = append(out.Days, model.DayCount(c))
	}
	return out, nil
}

// deviceNames maps device IDs to their names in any local pool's ledger. A
// name the device set itself wins over one the member that admitted it
// recorded; otherwise the first pool (by local name) naming it wins.
// The caller holds m.mu.
func (m *Manager) deviceNames() map[string]string {
	names := map[string]string{}
	self := map[string]bool{}
	for _, p := range m.d.Store.Pools() {
		st, err := m.ledger(p.ID).State()
		if err != nil {
			continue
		}
		for dev, mem := range st.Members {
			if mem.Name != "" && (names[dev] == "" || (mem.SelfNamed && !self[dev])) {
				names[dev], self[dev] = mem.Name, mem.SelfNamed
			}
		}
	}
	return names
}

// FlushStats saves pending statistics now; the daemon calls it when it stops
// so that the save throttle loses nothing on a clean shutdown.
func (m *Manager) FlushStats() {
	if err := m.d.Stats.Flush(); err != nil {
		m.d.Log.Warn("cannot save statistics", "err", err)
	}
}
