package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// remoteSettings is remote-settings.json: whether the members of a pool may
// change its backup settings from their devices, and within which limits
// (Phase-4 spec §4.3). A missing file means deny with the default limits.
type remoteSettings struct {
	Allowed bool                       `json:"allowed"`
	Limits  model.RemoteSettingsLimits `json:"limits"`
}

// defaultLimits are model.DefaultRemoteSettingsLimits with the shrink-guard
// minimum taken from the global default (at least 1: never off).
func defaultLimits(global Settings) model.RemoteSettingsLimits {
	l := model.DefaultRemoteSettingsLimits()
	l.MinShrinkGuardPct = max(1, global.ShrinkGuardPct)
	return l
}

func validateLimits(l model.RemoteSettingsLimits) error {
	switch {
	case l.MinKeepWithinS < 0 || l.MinKeepDaily < 0 || l.MinKeepWeekly < 0 || l.MinKeepMonthly < 0:
		return errors.New("minimum keep values must not be negative")
	case l.MinShrinkGuardPct < 1 || l.MinShrinkGuardPct > 100:
		return errors.New("the minimum shrink guard must be between 1 and 100 percent (members can never switch it off)")
	case l.MaxQuietS < 0:
		return errors.New("the maximum quiet time must not be negative")
	case l.MaxMaxIntervalS < 1:
		return errors.New("the maximum max interval must be at least 1s")
	case l.MinKeepWithinS > MaxSettingSeconds || l.MaxQuietS > MaxSettingSeconds || l.MaxMaxIntervalS > MaxSettingSeconds:
		return fmt.Errorf("time limits must be at most %ds (10 years)", MaxSettingSeconds)
	case l.MinKeepDaily > MaxKeepCount || l.MinKeepWeekly > MaxKeepCount || l.MinKeepMonthly > MaxKeepCount:
		return fmt.Errorf("minimum keep counts must be at most %d", MaxKeepCount)
	}
	return nil
}

// loadRemoteSettings reads path; a missing file is deny with the defaults.
// Unknown fields are an error, so a typo never allows anything.
func loadRemoteSettings(path string, global Settings) (remoteSettings, error) {
	r := remoteSettings{Limits: defaultLimits(global)}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return remoteSettings{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil {
		return remoteSettings{}, err
	}
	if err := dec.Decode(&json.RawMessage{}); !errors.Is(err, io.EOF) {
		return remoteSettings{}, errors.New("unexpected data after the JSON object")
	}
	if err := validateLimits(r.Limits); err != nil {
		return remoteSettings{}, err
	}
	return r, nil
}

func (r remoteSettings) save(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

func fromModel(s model.BackupSettings) Settings {
	return Settings{QuietS: s.QuietS, MaxIntervalS: s.MaxIntervalS, KeepWithinS: s.KeepWithinS, KeepDaily: s.KeepDaily,
		KeepWeekly: s.KeepWeekly, KeepMonthly: s.KeepMonthly, ShrinkGuardPct: s.ShrinkGuardPct}
}

// Fixed floors for members, on top of the hub's limits (Task 103, security
// review M2): a member can never make the hub run borg more often than
// once a minute after a change, or once an hour without one.
const (
	MinRemoteQuietS       = 60
	MinRemoteMaxIntervalS = 3600
)

// CheckRemotePatch decides whether a member may apply p to a pool whose
// settings are effective now (Phase-4 spec §4.3 rule 3). Only the fields p
// sets are held against the limits: a value the hub's admin set outside
// them stays until a member changes that field. The patched settings must
// still be valid. Every violation is named in one usage error, so nothing
// is ever applied partially.
func CheckRemotePatch(lim model.RemoteSettingsLimits, effective model.BackupSettings, p model.BackupSettingsPatch) error {
	if p == (model.BackupSettingsPatch{}) {
		return model.Errorf(model.KindUsage, "nothing to change")
	}
	var bad []string
	below := func(name string, v *int, lo int) {
		if v != nil && *v < lo {
			bad = append(bad, fmt.Sprintf("%s %d is below the hub's minimum %d", name, *v, lo))
		}
	}
	above := func(name string, v *int, hi int) {
		if v != nil && *v > hi {
			bad = append(bad, fmt.Sprintf("%s %d is above the hub's maximum %d", name, *v, hi))
		}
	}
	below("keep_within_s", p.KeepWithinS, lim.MinKeepWithinS)
	below("keep_daily", p.KeepDaily, lim.MinKeepDaily)
	below("keep_weekly", p.KeepWeekly, lim.MinKeepWeekly)
	below("keep_monthly", p.KeepMonthly, lim.MinKeepMonthly)
	below("shrink_guard_pct", p.ShrinkGuardPct, max(1, lim.MinShrinkGuardPct))
	below("quiet_s", p.QuietS, MinRemoteQuietS)
	below("max_interval_s", p.MaxIntervalS, MinRemoteMaxIntervalS)
	above("quiet_s", p.QuietS, lim.MaxQuietS)
	above("max_interval_s", p.MaxIntervalS, lim.MaxMaxIntervalS)
	if len(bad) > 0 {
		return model.Errorf(model.KindUsage, "%s", strings.Join(bad, "; "))
	}
	if err := fromModel(effective).With(toOverrides(p)).Validate(); err != nil {
		return model.WithKind(model.KindUsage, err)
	}
	return nil
}

// RemoteSettingsStatus is `blackup backup remote-settings status`. A
// broken file is a conflict (members are refused meanwhile).
func (m *Manager) RemoteSettingsStatus(context.Context) (model.RemoteSettingsView, error) {
	cfg, _ := m.snapshot()
	r, err := loadRemoteSettings(m.d.Files.RemoteSettings(), cfg.Defaults)
	if err != nil {
		return model.RemoteSettingsView{}, model.Errorf(model.KindConflict,
			"remote-settings.json is invalid: %v; fix it or run blackup backup remote-settings allow|deny (members are refused meanwhile)", err)
	}
	return model.RemoteSettingsView{Allowed: r.Allowed, Limits: r.Limits}, nil
}

// validateNewLimits is validateLimits plus the members' fixed floors
// (P4-RR1): a maximum below them would leave no value a member could set.
// It holds only for new limits; a file saved before keeps loading.
func validateNewLimits(l model.RemoteSettingsLimits) error {
	if err := validateLimits(l); err != nil {
		return err
	}
	switch {
	case l.MaxQuietS < MinRemoteQuietS:
		return fmt.Errorf("the maximum quiet time must be at least %ds, the fixed minimum for members", MinRemoteQuietS)
	case l.MaxMaxIntervalS < MinRemoteMaxIntervalS:
		return fmt.Errorf("the maximum max interval must be at least %ds (1h), the fixed minimum for members", MinRemoteMaxIntervalS)
	}
	return nil
}

// SetRemoteSettings allows (with new limits; nil = defaults) or denies the
// members' changes. Deny keeps the stored limits; a broken file is
// replaced, but only by a request that is valid (P4-81c).
func (m *Manager) SetRemoteSettings(_ context.Context, req model.RemoteSettingsRequest) (model.RemoteSettingsView, error) {
	m.remoteMu.Lock()
	defer m.remoteMu.Unlock()
	cfg, _ := m.snapshot()
	var next remoteSettings
	switch {
	case !req.Allow && req.Limits != nil:
		return model.RemoteSettingsView{}, model.Errorf(model.KindUsage, "limits go with allow")
	case req.Allow:
		lim := model.DefaultRemoteSettingsLimits()
		if req.Limits != nil {
			lim = *req.Limits
		}
		if lim.MinShrinkGuardPct == 0 {
			lim.MinShrinkGuardPct = max(1, cfg.Defaults.ShrinkGuardPct)
		}
		if err := validateNewLimits(lim); err != nil {
			return model.RemoteSettingsView{}, model.WithKind(model.KindUsage, err)
		}
		next = remoteSettings{Allowed: true, Limits: lim}
	}
	path := m.d.Files.RemoteSettings()
	cur, err := loadRemoteSettings(path, cfg.Defaults)
	if err != nil {
		m.d.Log.Warn("replacing the unreadable remote-settings.json", "err", err)
		cur = remoteSettings{Limits: defaultLimits(cfg.Defaults)}
	}
	if !req.Allow {
		next = cur
		next.Allowed = false
	}
	if err := next.save(path); err != nil {
		return model.RemoteSettingsView{}, err
	}
	m.d.Log.Info("members' backup settings changes", "allowed", next.Allowed)
	return model.RemoteSettingsView{Allowed: next.Allowed, Limits: next.Limits}, nil
}
