package backup

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// The hub's side of a member's backup-info and backup-set (Phase-4 spec
// §4.3); internal/remote checks the device and its membership first.

// settingNames are the JSON names of settingFields, in the same order.
var settingNames = []string{"quiet_s", "max_interval_s", "keep_within_s", "keep_daily", "keep_weekly", "keep_monthly", "shrink_guard_pct"}

// settingsDiff names the changed fields: "quiet_s 60 → 300, keep_daily 7 → 14"
// (in settingFields order); "" when nothing changed.
func settingsDiff(a, b Settings) string {
	af, bf := settingFields(&a), settingFields(&b)
	var out []string
	for i := range af {
		if *af[i] != *bf[i] {
			out = append(out, fmt.Sprintf("%s %d → %d", settingNames[i], *af[i], *bf[i]))
		}
	}
	return strings.Join(out, ", ")
}

// redactTarget hides where the backups go (the target URL, its host and
// user) in a text a member will see.
func redactTarget(s, target string) string {
	if target == "" {
		return s
	}
	cut := []string{target}
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		cut = append(cut, u.Host, u.Hostname())
		if u.User != nil && u.User.Username() != "" {
			cut = append(cut, u.User.Username()+"@"+u.Hostname(), u.User.Username())
		}
	}
	slices.SortFunc(cut, func(a, b string) int { return len(b) - len(a) }) // longest first
	for _, c := range cut {
		s = strings.ReplaceAll(s, c, "<backup target>")
	}
	return s
}

// ipv4 matches an IPv4 address, e.g. the Storage Box's in an ssh error.
var ipv4 = regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}\b`)

// redactHub is redactTarget plus the hub's own folders (its backup state,
// the pool's folder, its home) and any IPv4 address (Task 103, security
// review M7): a member sees the state, never where things are on the hub.
func redactHub(s, target string, paths ...string) string {
	s = redactTarget(s, target)
	cut := []string{}
	for _, p := range paths {
		if p != "" && p != "/" {
			cut = append(cut, p)
		}
	}
	slices.SortFunc(cut, func(a, b string) int { return len(b) - len(a) }) // longest first
	for _, c := range cut {
		s = strings.ReplaceAll(s, c, "<hub path>")
	}
	return ipv4.ReplaceAllString(s, "<backup target>")
}

// remoteErr is what a member learns when the hub's own state fails: a
// generic text, since the detail may name the hub's files; the detail goes
// to the hub's log. Usage errors (the member's own mistake) pass through.
func (m *Manager) remoteErr(op string, err error) error {
	if model.KindOf(err) == model.KindUsage {
		return err
	}
	m.d.Log.Warn("remote "+op+" failed on the hub", "err", err)
	return model.Errorf(model.KindConflict, "the hub cannot answer %s (see the hub's log)", op)
}

// ServeBackupInfo answers a member's backup-info: for each of poolIDs (the
// pools the member is in) whether this device backs it up, its state and
// settings, plus the remote-settings switch. Pools this device does not
// list are left out; texts never name the backup target or the hub's
// files. A broken remote-settings.json shows as deny with the default
// limits (backup-set is refused meanwhile), so it never hides the backup
// state.
func (m *Manager) ServeBackupInfo(ctx context.Context, poolIDs []string) (model.HubBackupView, error) {
	if m.cfgErr != nil {
		return model.HubBackupView{}, m.remoteErr("backup-info", m.cfgErr)
	}
	cfg, _ := m.snapshot()
	rs, err := m.RemoteSettingsStatus(ctx)
	if err != nil {
		m.d.Log.Warn("answering backup-info as deny", "err", err)
		rs = model.RemoteSettingsView{Allowed: false, Limits: defaultLimits(cfg.Defaults)}
	}
	pools, err := m.listPools(ctx)
	if err != nil {
		return model.HubBackupView{}, m.remoteErr("backup-info", err)
	}
	out := model.HubBackupView{RemoteSettings: rs, Pools: []model.HubBackupPool{}}
	for _, p := range pools {
		if !slices.Contains(poolIDs, p.ID) {
			continue
		}
		pc, set := cfg.Pools[p.ID]
		hp := model.HubBackupPool{PoolID: p.ID, Pool: p.Name, Enabled: pc.Enabled,
			Settings: model.BackupSettingsView{Pool: p.Name, Effective: toModel(cfg.Effective(p.ID)), Overrides: toPatch(pc.Overrides)}}
		if set {
			var v model.BackupStatusView
			if st, err := m.status.Load(p.ID); err == nil {
				v = m.view(p, cfg, st)
			} else {
				m.d.Log.Warn("backup-info: cannot read the status file", "pool", p.Name, "err", err)
				v = model.BackupStatusView{Pool: p.Name, PoolID: p.ID, Enabled: pc.Enabled, State: model.BackupConfigError,
					LastError: "cannot read the status file on the hub"}
			}
			home, _ := os.UserHomeDir()
			for _, f := range []*string{&v.LastError, &v.LastWarning, &v.Suspicious, &v.Reason} {
				*f = redactHub(*f, cfg.Target, m.d.Files.Dir, p.Path, home)
			}
			hp.Status = &v
		}
		out.Pools = append(out.Pools, hp)
	}
	return out, nil
}

// remoteSetsPerHour bounds a member device's effective backup-set changes
// per pool (Task 103, security review I3), so a member cannot flood the
// notices or push the real runs out of the backup log.
const remoteSetsPerHour = 6

type remoteSetKey struct{ device, poolID string }

// withoutNoOps drops the fields of p that already have their effective
// value, so such a field never pins the pool (security review M1).
func withoutNoOps(p model.BackupSettingsPatch, eff Settings) model.BackupSettingsPatch {
	o := toOverrides(p)
	sf := settingFields(&eff)
	for i, f := range overrideFields(&o) {
		if *f != nil && **f == *sf[i] {
			*f = nil
		}
	}
	return toPatch(o)
}

// ServeBackupSet applies a member's backup-set (spec §4.3 rules 2–4): only
// with `remote-settings allow`, only for a pool this device backs up, only
// within the limits, at most remoteSetsPerHour effective changes per device
// and pool. Fields equal to their effective value are left alone and not
// held against the limits; a request of only such fields succeeds. device
// is the member's ID; by names it in the log, the pool's backup log and
// the notice. The pools are listed first (that may take long); remoteMu
// is held from reading the switch until the change is saved, so a
// `remote-settings deny` that has returned is never followed by a change it
// did not see, and is never kept waiting by the pool list.
func (m *Manager) ServeBackupSet(ctx context.Context, device, by string, req model.HubBackupSetRequest) error {
	if m.cfgErr != nil {
		return m.remoteErr("backup-set", m.cfgErr)
	}
	pools, err := m.listPools(ctx)
	if err != nil {
		return m.remoteErr("backup-set", err)
	}
	p, before, next, err := m.applyRemote(ctx, pools, device, req)
	if err != nil {
		return err
	}
	diff := settingsDiff(before, next.Effective(p.ID))
	if diff == "" {
		return nil
	}
	m.d.Log.Info("backup settings changed by a member", "by", by, "pool", p.Name, "pool_id", p.ID, "changes", diff)
	now := m.d.Now().UTC()
	if err := m.runs.Append(p.ID, RunEntry{Start: now, End: now, Result: ResultSettings, Message: by + " changed the settings: " + diff}); err != nil {
		m.d.Log.Warn("cannot record the settings change in the backup log", "pool", p.Name, "err", err)
	}
	if m.d.Notice != nil {
		m.d.Notice("Backup settings of "+p.Name+" changed", by+" changed the backup settings of "+p.Name+": "+diff)
	}
	return nil
}

// applyRemote is ServeBackupSet's part under remoteMu: the switch, the
// pool, the limits, the rate limit and the save. It returns the pool, its
// effective settings before and the config after.
func (m *Manager) applyRemote(ctx context.Context, pools []model.BackupPool, device string, req model.HubBackupSetRequest) (model.BackupPool, Settings, Config, error) {
	m.remoteMu.Lock()
	defer m.remoteMu.Unlock()
	rs, err := m.RemoteSettingsStatus(ctx)
	if err != nil {
		return model.BackupPool{}, Settings{}, Config{}, m.remoteErr("backup-set", err)
	}
	if !rs.Allowed {
		return model.BackupPool{}, Settings{}, Config{}, model.ErrorWithCode(model.KindUsage, model.CodeRemoteSettingsDenied,
			"the backup settings can only be changed on the hub (there: blackup backup remote-settings allow)")
	}
	i := slices.IndexFunc(pools, func(p model.BackupPool) bool { return p.ID == req.PoolID && p.Member })
	if i < 0 {
		return model.BackupPool{}, Settings{}, Config{}, model.Errorf(model.KindNotFound, "pool %s is not on the hub", req.PoolID)
	}
	p := pools[i]
	cfg, _ := m.snapshot()
	if _, ok := cfg.Pools[p.ID]; !ok {
		return model.BackupPool{}, Settings{}, Config{}, model.Errorf(model.KindUsage, "the hub does not back up %s", p.Name)
	}
	before := cfg.Effective(p.ID)
	if req.Patch == (model.BackupSettingsPatch{}) {
		return model.BackupPool{}, Settings{}, Config{}, model.Errorf(model.KindUsage, "nothing to change")
	}
	// No-ops go first (P4-RR2): a value the hub's admin set outside the
	// limits must not fail a request that merely repeats it.
	patch := withoutNoOps(req.Patch, before)
	if patch == (model.BackupSettingsPatch{}) {
		return p, before, cfg, nil
	}
	if err := CheckRemotePatch(rs.Limits, toModel(before), patch); err != nil {
		return model.BackupPool{}, Settings{}, Config{}, err
	}
	key, now := remoteSetKey{device, p.ID}, m.d.Now()
	recent := slices.DeleteFunc(slices.Clone(m.remoteSets[key]), func(t time.Time) bool { return now.Sub(t) >= time.Hour })
	if len(recent) >= remoteSetsPerHour {
		return model.BackupPool{}, Settings{}, Config{}, model.Errorf(model.KindConflict,
			"too many backup settings changes of %s from this device (at most %d per hour); try again later", p.Name, remoteSetsPerHour)
	}
	next, err := m.setPool(p, model.BackupSetRequest{Pool: p.Name, Patch: patch})
	if err != nil {
		return model.BackupPool{}, Settings{}, Config{}, m.remoteErr("backup-set", err)
	}
	if m.remoteSets == nil {
		m.remoteSets = map[remoteSetKey][]time.Time{}
	}
	m.remoteSets[key] = append(recent, now)
	return p, before, next, nil
}
