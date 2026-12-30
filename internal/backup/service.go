package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/catalogue"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// resolveIn finds ref, a pool ID, the exact pool name or a unique ID prefix
// of at least 4 characters. An ID wins over a name, a name over an ID
// prefix; a name that several pools carry is ambiguous.
func resolveIn(pools []model.BackupPool, ref string) (model.BackupPool, error) {
	var named, hits []model.BackupPool
	for _, p := range pools {
		switch {
		case p.ID == ref:
			return p, nil
		case p.Name == ref:
			named = append(named, p)
		case len(ref) >= 4 && strings.HasPrefix(p.ID, ref):
			hits = append(hits, p)
		}
	}
	switch len(named) {
	case 0:
	case 1:
		return named[0], nil
	default:
		return model.BackupPool{}, model.Errorf(model.KindUsage, "pool name %q is ambiguous; use the pool ID", ref)
	}
	switch len(hits) {
	case 0:
		return model.BackupPool{}, model.Errorf(model.KindNotFound, "pool %q not found", ref)
	case 1:
		return hits[0], nil
	}
	return model.BackupPool{}, model.Errorf(model.KindUsage, "pool reference %q is ambiguous", ref)
}

func (m *Manager) resolve(ctx context.Context, ref string) (model.BackupPool, error) {
	pools, err := m.listPools(ctx)
	if err != nil {
		return model.BackupPool{}, err
	}
	return resolveIn(pools, ref)
}

// resolveAny is resolve that also knows the pools the pool list no longer
// has (left or forgotten) but the backup config still does: for them, ref
// may be an ID prefix (>= 4 characters) or the name remembered in the
// status; they are not members. Listed and vanished pools are resolved in
// one pass, so a ref that fits both is ambiguous.
func (m *Manager) resolveAny(ctx context.Context, ref string) (model.BackupPool, error) {
	pools, err := m.listPools(ctx)
	if err != nil {
		return model.BackupPool{}, err
	}
	cfg, _ := m.snapshot()
	listed := map[string]bool{}
	for _, p := range pools {
		listed[p.ID] = true
	}
	all := slices.Clone(pools)
	for _, id := range slices.Sorted(maps.Keys(cfg.Pools)) {
		if !listed[id] {
			all = append(all, model.BackupPool{ID: id, Name: m.poolName(id)})
		}
	}
	return resolveIn(all, ref)
}

// BackupInit sets up the backup of this device: target, SSH key and a new
// passphrase, which the result carries exactly once.
func (m *Manager) BackupInit(ctx context.Context, req model.BackupInitRequest) (model.BackupInitResult, error) {
	if m.cfgErr != nil {
		return model.BackupInitResult{}, m.cfgErr
	}
	cfg, _ := m.snapshot()
	if cfg.Initialized() {
		return model.BackupInitResult{}, m.alreadyInitialized(cfg)
	}
	t, err := borg.ParseTarget(req.Target)
	if err != nil {
		return model.BackupInitResult{}, model.WithKind(model.KindUsage, err)
	}
	if t.SSH() {
		if err := checkKey(req.SSHKey); err != nil {
			return model.BackupInitResult{}, err
		}
	}
	next := Config{Target: req.Target, SSHKey: req.SSHKey, RemotePath: cfg.RemotePath, Defaults: cfg.Defaults, Pools: map[string]PoolConfig{}}
	bg := m.newBorg(next)
	// Probe without holding mu: on ssh it may take a while.
	if err := bg.Probe(ctx, req.Target); err != nil {
		return model.BackupInitResult{}, model.Errorf(model.KindUsage, "cannot reach the target: %v", err)
	}
	pass, err := GeneratePassphrase()
	if err != nil {
		return model.BackupInitResult{}, err
	}
	// The passphrase file is created exclusively, so of two concurrent
	// inits only one gets past this point.
	if err := WritePassphrase(m.d.Files.Passphrase(), pass); errors.Is(err, ErrPassphraseExists) {
		return model.BackupInitResult{}, model.Errorf(model.KindConflict, "%s already exists; remove it only if no repository uses it", m.d.Files.Passphrase())
	} else if err != nil {
		return model.BackupInitResult{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.Initialized() {
		return model.BackupInitResult{}, m.alreadyInitialized(m.cfg)
	}
	if err := next.Save(m.d.Files.Config()); err != nil {
		// No repository uses the new passphrase yet; a retry must not
		// find it.
		if rerr := os.Remove(m.d.Files.Passphrase()); rerr != nil {
			m.d.Log.Error("cannot remove the unused passphrase file; remove it before the next init",
				"file", m.d.Files.Passphrase(), "err", rerr)
		}
		return model.BackupInitResult{}, err
	}
	m.cfg, m.bg = next, bg
	return model.BackupInitResult{Target: req.Target, Passphrase: pass, PassphraseFile: m.d.Files.Passphrase()}, nil
}

func (m *Manager) alreadyInitialized(cfg Config) error {
	return model.Errorf(model.KindConflict, "backup is already set up (target %s); edit %s to change it", cfg.Target, m.d.Files.Config())
}

// checkKey requires an existing private key that only its owner can read.
func checkKey(p string) error {
	if p == "" || !filepath.IsAbs(p) {
		return model.Errorf(model.KindUsage, "--ssh-key must be the absolute path of the private key for ssh:// targets")
	}
	fi, err := os.Stat(p)
	if err != nil {
		return model.WithKind(model.KindUsage, err)
	}
	if !fi.Mode().IsRegular() {
		return model.Errorf(model.KindUsage, "%s is not a regular file", p)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return model.Errorf(model.KindUsage, "%s is readable by others; run chmod 600 %s", p, p)
	}
	return nil
}

// BackupEnable creates (or reuses) the pool's repository and turns its
// backup on; the result carries the repository's paper key.
func (m *Manager) BackupEnable(ctx context.Context, ref string) (model.BackupEnableResult, error) {
	if m.cfgErr != nil {
		return model.BackupEnableResult{}, m.cfgErr
	}
	p, err := m.resolve(ctx, ref)
	if err != nil {
		return model.BackupEnableResult{}, err
	}
	cfg, bg := m.snapshot()
	if !cfg.Initialized() {
		return model.BackupEnableResult{}, model.Errorf(model.KindUsage, "run blackup backup init first")
	}
	if !p.Member {
		return model.BackupEnableResult{}, model.Errorf(model.KindUsage, "this device is not a member of pool %q", p.Name)
	}
	repo := repoOf(cfg, p.ID)
	existed, key, err := m.createRepo(ctx, p, bg, repo)
	if err != nil {
		return model.BackupEnableResult{}, err
	}
	m.mu.Lock()
	next := cloneConfig(m.cfg)
	pc := next.Pools[p.ID]
	pc.Enabled = true // existing overrides stay
	next.Pools[p.ID] = pc
	err = next.Save(m.d.Files.Config())
	if err == nil {
		m.cfg = next
	}
	m.mu.Unlock()
	if err != nil {
		return model.BackupEnableResult{}, err
	}
	if _, err := m.updateStatus(p.ID, func(st *Status) bool {
		st.PoolName = p.Name
		// Decide counts the upper bound from here until the first success.
		if st.EnabledAt.IsZero() {
			st.EnabledAt = m.d.Now().UTC()
		}
		if st.State == StateDisabled || st.State == StateConfigError {
			st.State = StateNew
		}
		return true
	}); err != nil {
		return model.BackupEnableResult{}, err
	}
	return model.BackupEnableResult{Pool: p.Name, PoolID: p.ID, Repo: repo, PaperKey: key, Existed: existed}, nil
}

// createRepo runs borg init (an existing repository is reused) and exports
// the paper key, in the borg slot.
func (m *Manager) createRepo(ctx context.Context, p model.BackupPool, bg borg.Borg, repo string) (existed bool, key string, err error) {
	release, err := m.acquire(ctx, "enable", p)
	if err != nil {
		return false, "", err
	}
	defer release()
	err = bg.Init(ctx, repo)
	if borg.IsAlreadyExists(err) {
		existed, err = true, nil
	}
	if err != nil {
		return false, "", err
	}
	// For an existing repository the export only proves that the
	// passphrase opens it: its paper key was shown when it was created
	// (security review Info I7).
	key, err = bg.KeyExportPaper(ctx, repo)
	if err != nil && existed {
		err = model.Errorf(model.KindUsage, "the repository exists but cannot be opened with this device's passphrase: %v", err)
	}
	if existed {
		key = ""
	}
	return existed, key, err
}

// BackupDisable stops the pool's backup; repository, index and status stay.
func (m *Manager) BackupDisable(ctx context.Context, ref string) error {
	if m.cfgErr != nil {
		return m.cfgErr
	}
	p, err := m.resolveAny(ctx, ref)
	if err != nil {
		return err
	}
	m.mu.Lock()
	pc, ok := m.cfg.Pools[p.ID]
	if !ok {
		m.mu.Unlock()
		return model.Errorf(model.KindNotFound, "backup was never enabled for pool %q", p.Name)
	}
	next := cloneConfig(m.cfg)
	pc.Enabled = false
	next.Pools[p.ID] = pc
	err = next.Save(m.d.Files.Config())
	if err == nil {
		m.cfg = next
	}
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if _, err := m.updateStatus(p.ID, func(st *Status) bool {
		st.State = StateDisabled
		return true
	}); err != nil {
		return err
	}
	m.syncAlarms()
	return nil
}

func toOverrides(p model.BackupSettingsPatch) Overrides {
	return Overrides{QuietS: p.QuietS, MaxIntervalS: p.MaxIntervalS, KeepWithinS: p.KeepWithinS, KeepDaily: p.KeepDaily,
		KeepWeekly: p.KeepWeekly, KeepMonthly: p.KeepMonthly, ShrinkGuardPct: p.ShrinkGuardPct}
}

func toPatch(o Overrides) model.BackupSettingsPatch {
	return model.BackupSettingsPatch{QuietS: o.QuietS, MaxIntervalS: o.MaxIntervalS, KeepWithinS: o.KeepWithinS, KeepDaily: o.KeepDaily,
		KeepWeekly: o.KeepWeekly, KeepMonthly: o.KeepMonthly, ShrinkGuardPct: o.ShrinkGuardPct}
}

func toModel(s Settings) model.BackupSettings {
	return model.BackupSettings{QuietS: s.QuietS, MaxIntervalS: s.MaxIntervalS, KeepWithinS: s.KeepWithinS, KeepDaily: s.KeepDaily,
		KeepWeekly: s.KeepWeekly, KeepMonthly: s.KeepMonthly, ShrinkGuardPct: s.ShrinkGuardPct}
}

// poolName is the name a status file remembers for id, else id itself.
func (m *Manager) poolName(id string) string {
	if st, err := m.status.Load(id); err == nil && st.PoolName != "" {
		return st.PoolName
	}
	return id
}

// BackupSet changes the defaults (Pool "") or one pool's overrides. Every
// affected pool's effective settings must stay valid; a pool in CONFIG
// ERROR gets another chance (spec §5 "until the config changes").
func (m *Manager) BackupSet(ctx context.Context, req model.BackupSetRequest) (model.BackupSettingsView, error) {
	if m.cfgErr != nil {
		return model.BackupSettingsView{}, m.cfgErr
	}
	var p model.BackupPool
	if req.Pool != "" {
		var err error
		if p, err = m.resolve(ctx, req.Pool); err != nil {
			return model.BackupSettingsView{}, err
		}
	}
	next, err := m.setPool(p, req)
	if err != nil {
		return model.BackupSettingsView{}, err
	}
	if req.Pool == "" {
		return model.BackupSettingsView{Effective: toModel(next.Defaults)}, nil
	}
	return model.BackupSettingsView{Pool: p.Name, Effective: toModel(next.Effective(p.ID)), Overrides: toPatch(next.Pools[p.ID].Overrides)}, nil
}

// setPool saves req for the resolved pool p (zero p with req.Pool "": the
// defaults) and gives every affected pool in CONFIG ERROR another chance.
func (m *Manager) setPool(p model.BackupPool, req model.BackupSetRequest) (Config, error) {
	next, affected, err := m.changeSettings(p, req)
	if err != nil {
		return Config{}, err
	}
	for _, id := range affected {
		if _, err := m.updateStatus(id, func(st *Status) bool {
			if st.State != StateConfigError {
				return false
			}
			st.State = StateNew
			return true
		}); err != nil {
			m.d.Log.Error("cannot update the backup status", "pool_id", id, "err", err)
		}
	}
	return next, nil
}

// changeSettings validates and saves the new config; it returns it and the
// IDs of the pools it affects.
func (m *Manager) changeSettings(p model.BackupPool, req model.BackupSetRequest) (Config, []string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := cloneConfig(m.cfg)
	o := toOverrides(req.Patch)
	affected := []string{}
	if req.Pool == "" {
		next.Defaults = next.Defaults.With(o)
		for id := range next.Pools {
			affected = append(affected, id)
		}
	} else {
		pc, ok := next.Pools[p.ID]
		if !ok {
			return Config{}, nil, model.Errorf(model.KindUsage, "enable the backup of %q first", p.Name)
		}
		if req.Reset {
			pc.Overrides = Overrides{}
		}
		pc.Overrides = pc.Overrides.Apply(o)
		next.Pools[p.ID] = pc
		affected = append(affected, p.ID)
	}
	if err := next.Defaults.Validate(); err != nil {
		return Config{}, nil, model.WithKind(model.KindUsage, err)
	}
	for _, id := range affected {
		if err := next.Effective(id).Validate(); err != nil {
			return Config{}, nil, model.Errorf(model.KindUsage, "pool %s: %v", m.poolName(id), err)
		}
	}
	if err := next.Save(m.d.Files.Config()); err != nil {
		return Config{}, nil, err
	}
	m.cfg = next
	return next, affected, nil
}

func (m *Manager) view(p model.BackupPool, cfg Config, st Status) model.BackupStatusView {
	pc := cfg.Pools[p.ID]
	v := model.BackupStatusView{Pool: p.Name, PoolID: p.ID, Enabled: pc.Enabled, Archives: st.Archives, LastFiles: st.LastFiles,
		DedupBytes: st.DedupBytes, LastError: st.LastError, LastWarning: st.LastWarning, Suspicious: st.Suspicious,
		PartialSync: st.PartialSync, ShrinkHold: st.ShrinkHold}
	if !st.LastSuccess.IsZero() {
		t := st.LastSuccess
		v.LastSuccess = &t
	}
	if !st.FailingSince.IsZero() {
		t := st.FailingSince
		v.FailingSince = &t
	}
	running := m.running(p.ID)
	paused := m.paused()
	resumed := m.resumedAt() // before now: an end noticed here is not later
	now := m.d.Now().UTC()
	dec := Decide(Input{Now: now, Enabled: pc.Enabled, Member: p.Member, Complete: p.Complete, LastChange: p.LastChange,
		Status: st, Settings: cfg.Effective(p.ID), ResumedAt: resumed})
	v.Reason = dec.Reason
	switch dec.Action {
	case ActRun:
		v.Next = &now
	case ActWait:
		if dec.Next.IsZero() {
			v.OnChange = true
		} else {
			n := dec.Next.UTC()
			v.Next = &n
		}
	}
	switch {
	case running:
		v.State = model.BackupRunning
	case dec.Action == ActPause:
		v.State = model.BackupDisabled
	case st.State == StateConfigError:
		v.State = model.BackupConfigError
	case st.State == StateFailing:
		v.State = model.BackupFailing
	case st.Suspicious != "":
		v.State = model.BackupSuspicious
	case st.LastSuccess.IsZero() || dec.State == StatePending || dec.Action == ActRun:
		v.State = model.BackupPending
	default:
		v.State = model.BackupOK
	}
	// what is due, or would be at a later time, waits for the end of the pause
	if paused && !running && (dec.Action == ActRun || !dec.Next.IsZero() || v.State == model.BackupFailing) {
		v.Reason, v.Next, v.OnChange = model.BackupReasonPaused, nil, false
	}
	return v
}

// BackupStatus lists the pools with a backup configuration, or the one
// pool ref (also without one: it shows DISABLED).
//
// Enabled pools that the pool list no longer has (left or forgotten) are
// listed too, as DISABLED, so that they can be found and disabled.
func (m *Manager) BackupStatus(ctx context.Context, ref string) ([]model.BackupStatusView, error) {
	if m.cfgErr != nil {
		return nil, m.cfgErr
	}
	cfg, _ := m.snapshot()
	var pools []model.BackupPool
	if ref != "" {
		p, err := m.resolveAny(ctx, ref)
		if err != nil {
			return nil, err
		}
		pools = []model.BackupPool{p}
	} else {
		listed, err := m.listPools(ctx)
		if err != nil {
			return nil, err
		}
		have := map[string]bool{}
		for _, p := range listed {
			have[p.ID] = true
			if _, ok := cfg.Pools[p.ID]; ok {
				pools = append(pools, p)
			}
		}
		for _, id := range slices.Sorted(maps.Keys(cfg.Pools)) {
			if !have[id] && cfg.Pools[id].Enabled {
				pools = append(pools, model.BackupPool{ID: id, Name: m.poolName(id)})
			}
		}
	}
	out := []model.BackupStatusView{}
	for _, p := range pools {
		st, err := m.status.Load(p.ID)
		if err != nil {
			// one broken status file must not hide the other pools
			out = append(out, model.BackupStatusView{Pool: p.Name, PoolID: p.ID, Enabled: cfg.Pools[p.ID].Enabled,
				State: model.BackupConfigError, LastError: "cannot read the status file: " + err.Error() + " (fix or remove it)"})
			continue
		}
		out = append(out, m.view(p, cfg, st))
	}
	return out, nil
}

// BackupRun queues a manual run and, unless NoWait, waits for its result.
// Loop must be running to serve it.
func (m *Manager) BackupRun(ctx context.Context, req model.BackupRunRequest) (model.BackupStatusView, error) {
	if m.cfgErr != nil {
		return model.BackupStatusView{}, m.cfgErr
	}
	p, err := m.resolve(ctx, req.Pool)
	if err != nil {
		return model.BackupStatusView{}, err
	}
	cfg, _ := m.snapshot()
	if pc, ok := cfg.Pools[p.ID]; !ok || !pc.Enabled {
		return model.BackupStatusView{}, notEnabled(p)
	}
	if !p.Member {
		return model.BackupStatusView{}, notMember(p)
	}
	if err := m.refused(); err != nil {
		return model.BackupStatusView{}, err
	}
	r := runReq{poolID: p.ID, accept: req.AcceptShrink}
	if !req.NoWait {
		r.done = make(chan runReply, 1)
	}
	select {
	case <-m.stopped:
		return model.BackupStatusView{}, errStopping
	default:
	}
	select {
	case m.reqs <- r:
	case <-m.stopped:
		return model.BackupStatusView{}, errStopping
	case <-ctx.Done():
		return model.BackupStatusView{}, ctx.Err()
	}
	if req.NoWait {
		st, err := m.status.Load(p.ID)
		if err != nil {
			return model.BackupStatusView{}, err
		}
		v := m.view(p, cfg, st)
		v.State = model.BackupPending
		return v, nil
	}
	var rep runReply
	select {
	case rep = <-r.done:
	case <-m.stopped:
		// The loop may have answered just before it ended.
		select {
		case rep = <-r.done:
		default:
			return model.BackupStatusView{}, errStopping
		}
	case <-ctx.Done():
		return model.BackupStatusView{}, ctx.Err()
	}
	if rep.err != nil {
		return model.BackupStatusView{}, rep.err
	}
	cfg, _ = m.snapshot()
	return m.view(p, cfg, rep.st), nil
}

// errStopping answers a manual run that the loop will not serve any more.
var errStopping = model.Errorf(model.KindInternal, "the backup did not run: the blackup daemon is stopping")

func (m *Manager) BackupLog(ctx context.Context, ref string, q model.BackupLogQuery) ([]model.BackupRunView, error) {
	if m.cfgErr != nil {
		return nil, m.cfgErr
	}
	p, err := m.resolveAny(ctx, ref)
	if err != nil {
		return nil, err
	}
	es, err := m.runs.Read(p.ID, RunQuery{Since: q.Since, FailedOnly: q.FailedOnly, Limit: q.Limit})
	if err != nil {
		return nil, err
	}
	out := make([]model.BackupRunView, 0, len(es))
	for _, e := range es {
		out = append(out, model.BackupRunView{Start: e.Start, End: e.End, Result: e.Result, Archive: e.Archive, Files: e.Files,
			NewBytes: e.NewBytes, Pruned: e.Pruned, Partial: e.Partial, Message: e.Message})
	}
	return out, nil
}

// BackupEnv returns shell lines to run borg by hand on the pool's
// repository. The passphrase itself is never part of them, only the
// command that reads its file.
func (m *Manager) BackupEnv(ctx context.Context, ref string) (model.BackupEnvView, error) {
	if m.cfgErr != nil {
		return model.BackupEnvView{}, m.cfgErr
	}
	p, err := m.resolve(ctx, ref)
	if err != nil {
		return model.BackupEnvView{}, err
	}
	cfg, _ := m.snapshot()
	if _, ok := cfg.Pools[p.ID]; !ok {
		return model.BackupEnvView{}, model.Errorf(model.KindUsage, "backup is not enabled for pool %q", p.Name)
	}
	x := m.execFor(cfg)
	if t, err := borg.ParseTarget(cfg.Target); err != nil || !t.SSH() {
		x.SSH, x.SSHKey = "", "" // a local repository needs no BORG_RSH
	}
	lines := []string{"export BORG_REPO=" + borg.ShellQuote(repoOf(cfg, p.ID))}
	for _, kv := range x.Env(true) {
		k, v, _ := strings.Cut(kv, "=")
		lines = append(lines, "export "+k+"="+borg.ShellQuote(v))
	}
	return model.BackupEnvView{Pool: p.Name, Lines: lines}, nil
}

// BackupReindex rebuilds the pool's archive index from the repository:
// damaged index files are removed first (so they count as missing),
// missing archives are listed, vanished ones dropped. The catalogue is then
// built anew from it.
func (m *Manager) BackupReindex(ctx context.Context, ref string) (model.BackupStatusView, error) {
	if m.cfgErr != nil {
		return model.BackupStatusView{}, m.cfgErr
	}
	p, err := m.resolve(ctx, ref)
	if err != nil {
		return model.BackupStatusView{}, err
	}
	cfg, bg := m.snapshot()
	if _, ok := cfg.Pools[p.ID]; !ok {
		return model.BackupStatusView{}, model.Errorf(model.KindUsage, "backup is not enabled for pool %q", p.Name)
	}
	repo := repoOf(cfg, p.ID)
	release, err := m.acquire(ctx, "reindex", p)
	if err != nil {
		return model.BackupStatusView{}, err
	}
	defer release()
	defer m.cats.Freeze(p.ID)()
	if _, err := m.index.Cleanup(p.ID); err != nil {
		return model.BackupStatusView{}, fmt.Errorf("cleaning up the index: %w", err)
	}
	as, err := bg.Archives(ctx, repo)
	if err != nil {
		return model.BackupStatusView{}, err
	}
	indexed, err := m.index.Archives(p.ID)
	if err != nil {
		return model.BackupStatusView{}, err
	}
	inRepo := map[string]bool{}
	for _, a := range as {
		inRepo[a.Name] = true
	}
	have := map[string]bool{}
	var gone []string
	for _, a := range indexed {
		have[a.Name] = true
		if !inRepo[a.Name] {
			gone = append(gone, a.Name)
		}
	}
	if err := m.index.Remove(p.ID, gone...); err != nil {
		return model.BackupStatusView{}, err
	}
	for _, a := range as {
		if have[a.Name] {
			continue
		}
		items, err := bg.Items(ctx, repo, a.Name)
		if err != nil {
			return model.BackupStatusView{}, fmt.Errorf("archive %s: %w", a.Name, err)
		}
		if err := m.index.Write(p.ID, a, items); err != nil {
			return model.BackupStatusView{}, err
		}
	}
	m.cats.Forget(p.ID)
	m.cats.Reconciled(p.ID, as)
	st, err := m.updateStatus(p.ID, func(st *Status) bool {
		st.PoolName, st.Archives, st.IndexStale = p.Name, len(as), false
		return true
	})
	if err != nil {
		return model.BackupStatusView{}, err
	}
	m.d.Log.Info("backup index rebuilt", "pool", p.Name, "archives", len(as))
	return m.view(p, cfg, st), nil
}

// HasBackup reports whether pool poolID has (or had) a backup here.
func (m *Manager) HasBackup(poolID string) bool {
	cfg, _ := m.snapshot()
	_, ok := cfg.Pools[poolID]
	return cfg.Initialized() && ok
}

func (m *Manager) IndexedArchives(poolID string) ([]borg.Archive, error) {
	return m.index.Archives(poolID)
}

func (m *Manager) IndexedItems(poolID, archive string) ([]borg.Item, error) {
	return m.index.Items(poolID, archive)
}

// Catalogue is what all indexed archives of the pool contain. It is shared:
// do not change it.
func (m *Manager) Catalogue(poolID string) (*catalogue.Catalogue, error) {
	return m.cats.Get(poolID)
}

// exportTail is how much output Export still accepts (and discards) after
// its reader stopped. borg's tar is padded after the end marker to a
// 10240-byte record; anything beyond this means the reader left mid-stream.
const exportTail = 1 << 20

// Export streams a tar of paths from an archive (spec §7a.6/§7a.7) into w.
// It waits for the borg slot (a running backup) as long as ctx allows; the
// error then names the job it waited for (see Busy).
//
// The consumer (versions.Extract, Task 67) may stop reading at the tar end
// marker and close its end: Export tolerates that. After the first failed
// write to w it discards borg's remaining output, so borg can finish
// (padding after the end marker) instead of failing or blocking on a full
// pipe, and returns nil if borg succeeds. If more than exportTail bytes
// follow (the reader left mid-stream), borg is stopped and Export returns
// the write error. The consumer therefore decides about completeness: a
// reader that stops early must report its own error.
func (m *Manager) Export(ctx context.Context, poolID, archive string, paths []string, w io.Writer) error {
	if !m.HasBackup(poolID) {
		return model.Errorf(model.KindNotFound, "no backup of this pool on this device")
	}
	cfg, bg := m.snapshot()
	// Waiting for the slot (maybe for hours behind a backup) must not hold
	// one of the hub's few remote-serve places; exports that run are one
	// at a time anyway (the slot). The wait ends with ctx.
	model.Release(ctx)
	release, err := m.acquire(ctx, "export", model.BackupPool{ID: poolID, Name: m.poolName(poolID)})
	if err != nil {
		return err
	}
	defer release()
	ectx, cancel := context.WithCancel(ctx)
	defer cancel()
	dw := &drainWriter{w: w, cancel: cancel}
	err = bg.ExportTar(ectx, repoOf(cfg, poolID), archive, paths, dw)
	overflow, werr := dw.result()
	switch {
	case overflow && ctx.Err() == nil:
		return fmt.Errorf("the reader stopped before the end of the export: %w", werr)
	case werr != nil && err == nil:
		m.d.Log.Debug("export reader stopped after the end of the data", "err", werr)
	}
	return err
}

// drainWriter passes writes to w until the first error; from then on it
// discards up to exportTail bytes and then cancels the export.
type drainWriter struct {
	mu       sync.Mutex
	w        io.Writer
	cancel   context.CancelFunc
	err      error
	drained  int64
	overflow bool
}

func (d *drainWriter) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rest := p
	if d.err == nil {
		n, err := d.w.Write(p)
		if err == nil {
			return n, nil
		}
		d.err = err
		rest = p[n:]
	}
	d.drained += int64(len(rest))
	if d.drained > exportTail {
		d.overflow = true
		d.cancel()
		return 0, d.err
	}
	return len(p), nil
}

// result returns whether the export was stopped for a gone reader, and the
// reader's (first) write error.
func (d *drainWriter) result() (overflow bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.overflow, d.err
}
