package pool

import (
	"context"
	"iter"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/history"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/store"
	"github.com/masteradmin-ch/blackup/internal/syncthing"
)

// RecordChanges stores the change events of member pools' data folders in
// their local history (Phase-2 spec §5a.2). A pool whose history could not
// be written gets a gap entry before its next successful write.
func (m *Manager) RecordChanges(evs []syncthing.Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	byPool := map[string][]history.Entry{}
	var order []string
	for _, ev := range evs {
		id, e, ok := history.FromEvent(ev, m.d.Self)
		if !ok {
			continue
		}
		if p, known := m.d.Store.Get(id); !known || p.Status != store.StatusMember {
			continue
		}
		if _, seen := byPool[id]; !seen {
			order = append(order, id)
		}
		byPool[id] = append(byPool[id], e)
	}
	for _, id := range order {
		m.lastChange[id] = m.d.Now()
		es := byPool[id]
		if st, err := m.ledger(id).State(); err == nil {
			for i := range es {
				if es[i].Origin == history.OriginRemote {
					es[i].Device = expandShortID(st, es[i].Device)
				}
			}
		}
		m.appendHistory(id, es...)
	}
}

// RecordGap marks every member pool's history as possibly incomplete.
func (m *Manager) RecordGap(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.d.Store.Pools() {
		if p.Status == store.StatusMember {
			m.lastChange[p.ID] = m.d.Now()
			m.appendHistory(p.ID, history.Entry{At: m.d.Now().UTC(), Action: history.ActionGap, Note: reason})
		}
	}
}

// appendHistory writes es, preceded by a gap entry if an earlier write for
// pool id failed. The caller holds m.mu.
func (m *Manager) appendHistory(id string, es ...history.Entry) {
	if m.historyFailed[id] {
		gap := history.Entry{At: m.d.Now().UTC(), Action: history.ActionGap, Note: "the history could not be written for a while"}
		es = append([]history.Entry{gap}, es...)
	}
	key := id + "\x00history"
	if err := m.d.History.Append(id, es...); err != nil {
		m.historyFailed[id] = true
		m.logOnce(slog.LevelWarn, key, "cannot write change history", "pool", id, "err", err)
		return
	}
	delete(m.historyFailed, id)
	m.forgetOnce(key)
}

// expandShortID maps Syncthing's 7-character device ID to the full ID of a
// current, removed or former member of the pool, or returns it unchanged.
func expandShortID(st ledger.PoolState, short string) string {
	if short == "" {
		return short
	}
	// Sorted, so a prefix collision resolves the same way on every call.
	for _, devs := range []iter.Seq[string]{
		slices.Values(slices.Sorted(maps.Keys(st.Members))),
		slices.Values(slices.Sorted(maps.Keys(st.Removed))),
		slices.Values(slices.Sorted(maps.Keys(st.Left))),
	} {
		for dev := range devs {
			if strings.HasPrefix(dev, short) {
				return dev
			}
		}
	}
	return short
}

// History returns the pool's local change history, newest first. q.Device
// is a current member (name or device ID prefix); gap entries are always
// included (see history.Store.Query).
func (m *Manager) History(_ context.Context, ref string, q model.HistoryQuery) ([]model.HistoryEntry, error) {
	m.mu.Lock()
	p, err := m.resolve(ref)
	var st ledger.PoolState
	var stErr error
	if err == nil {
		st, stErr = m.ledger(p.ID).State() // names are optional
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	hq := history.Query{Since: q.Since, PathPrefix: q.Path, Limit: q.Limit}
	if q.Device != "" {
		if stErr != nil {
			return nil, stErr // otherwise "no such member" would hide the real cause
		}
		if hq.Device, err = resolveMember(st, q.Device); err != nil {
			return nil, err
		}
	}
	es, err := m.d.History.Query(p.ID, hq)
	if err != nil {
		return nil, err
	}
	out := make([]model.HistoryEntry, 0, len(es))
	for _, e := range es {
		out = append(out, model.HistoryEntry{At: e.At, Action: e.Action, Kind: e.Kind, Path: e.Path,
			Device: e.Device, DeviceName: st.Members[e.Device].Name, Origin: e.Origin, Note: e.Note})
	}
	return out, nil
}
