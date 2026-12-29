package pool

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/peeraddr"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// announceAddresses writes this device's configured announce_addresses into
// every member pool whose ledger does not carry them yet (also an empty list
// after they were cleared). A pool that cannot take the event right now (own
// log gate, limits) is retried on the next Tick; the problem is logged once.
// The caller holds m.mu.
func (m *Manager) announceAddresses(ctx context.Context, views []PoolView) {
	want := m.cfg.AnnounceAddresses
	for _, v := range views {
		if v.Local.Status != store.StatusMember || !v.State.Exists || !v.State.IsMember(m.d.Self) {
			continue
		}
		key := v.Local.ID + "\x00addresses"
		if sameAddresses(v.State.Addresses[m.d.Self], want) {
			m.forgetOnce(key) // nothing left to announce: a later failure is news again
			continue
		}
		_, err := m.appendOwn(ctx, v.Local.ID, ledger.TypeAddressesSet, ledger.AddressesData{Addresses: orEmpty(want)})
		switch {
		case errors.Is(err, errNotSynced):
			m.logOnce(slog.LevelInfo, key, "announcing addresses waits until the control folder is in sync", "pool", v.Local.Name)
		case err != nil:
			m.logOnce(slog.LevelWarn, key, "cannot announce addresses", "pool", v.Local.Name, "err", err)
		default:
			m.forgetOnce(key)
			m.d.Log.Info("announced addresses", "pool", v.Local.Name, "addresses", want)
		}
	}
}

// warnDroppedAddresses logs, once per pool, member and content, the invalid
// addresses a member announced (they are not used).
func (m *Manager) warnDroppedAddresses(views []PoolView) {
	for _, v := range views {
		for _, dev := range slices.Sorted(maps.Keys(v.State.DroppedAddresses)) {
			bad := v.State.DroppedAddresses[dev]
			m.warnOnce(v.Local.ID+"\x00dropped-addr\x00"+dev+"\x00"+strings.Join(bad, "\x00"),
				"ignoring invalid addresses announced by a member", "pool", v.Local.Name, "device", dev, "addresses", bad)
		}
	}
}

// DeviceAddresses reports the configured addresses and, per member pool,
// whether its ledger carries them already.
func (m *Manager) DeviceAddresses(context.Context) (model.AddressesView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.addressesView(), nil
}

// SetDeviceAddresses stores the addresses (nil or empty clears them); the
// next Tick announces them in every member pool.
func (m *Manager) SetDeviceAddresses(_ context.Context, addrs []string) (model.AddressesView, error) {
	if err := m.ready(); err != nil {
		return model.AddressesView{}, err
	}
	norm, err := peeraddr.Normalize(addrs)
	if err != nil {
		return model.AddressesView{}, model.WithKind(model.KindUsage, err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg := m.cfg
	cfg.AnnounceAddresses = norm
	if len(norm) == 0 {
		cfg.AnnounceAddresses = nil
	}
	if err := cfg.Save(m.d.ConfigPath); err != nil {
		return model.AddressesView{}, err
	}
	m.cfg = cfg
	m.d.Kick()
	return m.addressesView(), nil
}

func (m *Manager) addressesView() model.AddressesView {
	v := model.AddressesView{Addresses: slices.Clone(orEmpty(m.cfg.AnnounceAddresses)), Pools: []model.AddressPool{}}
	for _, p := range m.d.Store.Pools() {
		if p.Status != store.StatusMember {
			continue
		}
		ap := model.AddressPool{Pool: p.Name}
		if st, err := m.ledger(p.ID).State(); err == nil {
			m.forgetOnce(p.ID + "\x00addresses-view")
			ap.Announced = sameAddresses(st.Addresses[m.d.Self], m.cfg.AnnounceAddresses)
		} else {
			// Announced stays false; say why instead of just showing "pending".
			m.logOnce(slog.LevelWarn, p.ID+"\x00addresses-view", "cannot read the pool ledger to report announced addresses", "pool", p.Name, "err", err)
		}
		v.Pools = append(v.Pools, ap)
	}
	return v
}

func sameAddresses(a, b []string) bool { return len(a) == 0 && len(b) == 0 || slices.Equal(a, b) }

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
