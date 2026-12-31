package backup

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// PoolSource is pool.Manager.
type PoolSource interface {
	BackupPools(ctx context.Context) ([]model.BackupPool, error)
}

// AlarmSink is notify.Center: the conditions under prefix that are active
// now (everything else under prefix is resolved).
type AlarmSink interface {
	Sync(prefix string, active map[string]model.AlarmCondition)
}

type Deps struct {
	Files      Files
	Pools      PoolSource
	Alarms     AlarmSink            // nil: no alarms
	AlarmAfter func() time.Duration // nil: 6h
	// Notice announces a member's settings change through the
	// notification channels (nil: none).
	Notice  func(title, text string)
	NewBorg func(Config) borg.Borg
	BorgBin string
	SSHPath string
	Runner  Runner // timeouts; Borg, Index, Catalogues, Now and Log are filled in
	// Paused reports whether this device is paused: no new run starts then,
	// because changes are not seen (nil: never). ResumedAt is when the last
	// pause ended (nil: never paused).
	Paused    func() bool
	ResumedAt func() time.Time
	// Ready is nil when Syncthing may be asked, else why a manual run is
	// refused: it is not back after a pause (nil: always).
	Ready func() error
	// AlarmActive reports whether the alarm with key is raised now (nil:
	// none is), so a pause neither raises nor resolves a failing alarm.
	AlarmActive func(key string) bool
	Now         func() time.Time
	Log         *slog.Logger
}

// BorgJob is what currently holds this device's borg slot (spec §3.1: one
// borg run at a time). Op is "backup", "enable", "reindex",
// "list" or "export".
type BorgJob struct {
	Op     string
	PoolID string
	Pool   string
	Since  time.Time
}

// statusErr is why the scheduler could not use a pool's status file.
type statusErr struct {
	name string
	err  error
}

// alarmEvery is how often Loop re-evaluates the alarms on its own, so that
// time-based ones (failing >= alarm_after) do not wait for a long run.
const alarmEvery = time.Minute

type runReq struct {
	poolID string
	accept bool
	done   chan runReply // nil: nobody waits
}

// runReply is the answer to a manual run: the status after the run, or why
// it did not run.
type runReply struct {
	st  Status
	err error
}

// poolsTimeout bounds every pool listing: it asks Syncthing, and a hung
// Syncthing must not stall the backups (or the API) for longer.
const poolsTimeout = 30 * time.Second

// Manager runs the backups of this device (spec §3–§5).
//
// Locking:
//   - slot (capacity 1) is the device's borg slot. Every borg call that
//     touches a repository (runs, enable, reindex, Export) holds it, so the
//     runner never meets another borg of ours (spike P11). Waiting for it
//     honours the caller's context; Busy tells who holds it.
//   - mu protects cfg, bg and job. cfg is copy-on-write (its Pools map is
//     never changed in place), so a snapshot can be read without mu.
//   - statusMu serializes every load-modify-save of a status file
//     (updateStatus), so a run's result and an API change never overwrite
//     each other.
//   - alarmMu keeps the alarm computation and its Sync together, so an
//     older picture never reaches the sink after a newer one.
//   - remoteMu serializes changes of remote-settings.json and members'
//     backup-set, and protects remoteSets (ServeBackupSet takes mu and statusMu under it; neither is
//     ever held while taking remoteMu).
//   - mu also protects statusErrs and missing (leaf use, never while
//     statusMu is held).
//   - Catalogues has its own locks (leaf use).
//
// Order: mu and statusMu are never held while waiting for slot; mu is
// never taken while statusMu is held.
type Manager struct {
	d      Deps
	mu     sync.Mutex
	cfg    Config
	cfgErr error // backup.json could not be loaded: no backups, every call fails
	bg     borg.Borg
	job    *BorgJob
	// statusErrs: pools whose status file the scheduler could not read or
	// write in its last attempt (pool id -> name and error), for alarms.
	statusErrs map[string]statusErr
	// missing: enabled pools the last pool list did not have (left or
	// forgotten); they count as DISABLED even when their file is broken.
	missing  map[string]bool
	slot     chan struct{}
	statusMu sync.Mutex
	alarmMu  sync.Mutex
	remoteMu sync.Mutex
	// remoteSets: times of members' effective backup-set changes in the
	// last hour, by device and pool (under remoteMu; lost on restart).
	remoteSets map[remoteSetKey][]time.Time
	status     *StatusStore
	runs       *RunLog
	index      *Index
	cats       *Catalogues
	reqs       chan runReq
	// stopped is closed when Loop returns: no manual run is served any
	// more, so BackupRun answers at once instead of waiting.
	stopped  chan struct{}
	stopOnce sync.Once

	// poolsTimeout, alarmEvery and sleep are replaced in tests.
	poolsTimeout time.Duration
	alarmEvery   time.Duration
	sleep        func(ctx context.Context, d time.Duration)
}

func NewManager(d Deps) (*Manager, error) {
	if d.Pools == nil {
		return nil, errors.New("backup: Deps.Pools is required")
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	if err := d.Files.Ensure(); err != nil {
		return nil, err
	}
	// A broken backup.json must not stop the daemon (sync matters more):
	// the manager starts without backups and every call reports it.
	cfg, err := LoadConfig(d.Files.Config())
	var cfgErr error
	if err != nil {
		d.Log.Error("backups are off: cannot load the backup settings", "err", err)
		cfgErr = model.Errorf(model.KindConflict, "backup.json is invalid: %v; fix or move it, then restart the blackup daemon", err)
		cfg = Config{RemotePath: DefaultRemotePath, Defaults: DefaultSettings, Pools: map[string]PoolConfig{}}
	}
	runs := NewRunLog(d.Files.RunsDir(), DefaultMaxRuns)
	runs.Logger = d.Log
	log := d.Log
	m := &Manager{d: d, cfg: cfg, cfgErr: cfgErr, slot: make(chan struct{}, 1), status: NewStatusStore(d.Files.StatusDir()), runs: runs,
		index: &Index{Dir: d.Files.IndexDir(), Logf: func(format string, args ...any) { log.Warn(fmt.Sprintf(format, args...)) }},
		reqs:  make(chan runReq, 8), stopped: make(chan struct{}), poolsTimeout: poolsTimeout, alarmEvery: alarmEvery, sleep: sleepCtx}
	m.cats = NewCatalogues(d.Files.CatalogueDir(), m.index, log)
	m.distrustCatalogues()
	m.bg = m.newBorg(cfg)
	return m, nil
}

// distrustCatalogues marks the catalogues incomplete whose pool may have an
// archive that is in no list: the last run did not finish, or a list was
// missing then (possibly in a version without catalogues), or its status, which
// would say so, cannot be read. The next run looks.
func (m *Manager) distrustCatalogues() {
	all, bad, err := m.status.All()
	if err != nil {
		m.d.Log.Warn("cannot read the backup states for the catalogues", "err", err)
	}
	for _, st := range all {
		if st.InRun || st.IndexStale {
			m.cats.MarkIncomplete(st.PoolID)
		}
	}
	for id := range bad {
		m.cats.MarkIncomplete(id)
	}
}

// warmCatalogues brings the catalogues of all pools with a backup up to date,
// one after the other: after an update they do not exist yet, and whoever asks
// first would wait for the build. It lets a running borg job finish before each
// pool, so a job that starts meanwhile shares the machine with one build only.
func (m *Manager) warmCatalogues(ctx context.Context) {
	cfg, _ := m.snapshot()
	if !cfg.Initialized() {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(cfg.Pools)) {
		select {
		case m.slot <- struct{}{}:
			<-m.slot // nobody waits for a build
		case <-ctx.Done():
			return
		}
		if err := m.cats.Warm(ctx, id); err != nil && ctx.Err() == nil {
			m.d.Log.Warn("cannot prepare the catalogue", "pool_id", id, "err", err)
		}
	}
}

// listTimeout bounds one listing by completeCatalogues.
const listTimeout = 5 * time.Minute

// completeCatalogues asks the repository once which archives it has, for each
// pool whose catalogue is Incomplete: a quiet pool would otherwise stay so until
// its next backup, days after an update perhaps. A backup that runs is waited
// for, and may have settled it. A failure is only logged: the next backup does
// the same.
func (m *Manager) completeCatalogues(ctx context.Context) {
	cfg, _ := m.snapshot()
	if !cfg.Initialized() {
		return
	}
	for _, id := range slices.Sorted(maps.Keys(cfg.Pools)) {
		if err := m.completeCatalogue(ctx, id); err != nil && ctx.Err() == nil {
			m.d.Log.Warn("cannot list the archives for the catalogue", "pool_id", id, "err", err)
		}
	}
}

func (m *Manager) completeCatalogue(ctx context.Context, id string) error {
	incomplete := func() bool {
		c, err := m.cats.Get(id)
		return err == nil && c.Incomplete && !m.paused()
	}
	if !incomplete() {
		return nil
	}
	release, err := m.acquire(ctx, "list", model.BackupPool{ID: id, Name: m.poolName(id)})
	if err != nil {
		return err
	}
	defer release()
	if err := ctx.Err(); err != nil { // acquire does not prefer it
		return err
	}
	cfg, bg := m.snapshot() // it may have waited for long
	if _, ok := cfg.Pools[id]; !ok || !cfg.Initialized() || !incomplete() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	as, err := bg.Archives(ctx, repoOf(cfg, id))
	if err != nil {
		return err
	}
	m.cats.Reconciled(id, as)
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

func (m *Manager) execFor(c Config) *borg.Exec {
	x := &borg.Exec{Bin: m.d.BorgBin, SSH: m.d.SSHPath, PassFile: m.d.Files.Passphrase(), SSHKey: c.SSHKey, BaseDir: m.d.Files.BorgBase(), Log: m.d.Log}
	if t, err := borg.ParseTarget(c.Target); err == nil && t.SSH() {
		x.RemotePath = c.RemotePath // Storage Box: "borg-1.4" (spike P17); never for local repos
	}
	return x
}

func (m *Manager) newBorg(c Config) borg.Borg {
	if m.d.NewBorg != nil {
		return m.d.NewBorg(c)
	}
	return m.execFor(c)
}

func (m *Manager) snapshot() (Config, borg.Borg) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cfg, m.bg
}

// cloneConfig returns c with its own Pools map, to be changed and then
// stored as m.cfg (copy-on-write, see Manager).
func cloneConfig(c Config) Config {
	c.Pools = maps.Clone(c.Pools)
	if c.Pools == nil {
		c.Pools = map[string]PoolConfig{}
	}
	return c
}

func (m *Manager) alarmAfter() time.Duration {
	if m.d.AlarmAfter == nil {
		return 6 * time.Hour
	}
	return m.d.AlarmAfter()
}

func (m *Manager) paused() bool { return m.d.Paused != nil && m.d.Paused() }

// refused is why a manual run may not start now, nil if it may.
func (m *Manager) refused() error {
	if m.paused() {
		return model.ErrPaused
	}
	if m.d.Ready != nil {
		return m.d.Ready()
	}
	return nil
}

func (m *Manager) resumedAt() time.Time {
	if m.d.ResumedAt == nil {
		return time.Time{}
	}
	return m.d.ResumedAt()
}

// Busy reports the borg job that holds the slot, e.g. so that a restore
// can say what it waits for.
func (m *Manager) Busy() (BorgJob, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return BorgJob{}, false
	}
	return *m.job, true
}

// acquire waits for the borg slot until ctx ends; release frees it.
func (m *Manager) acquire(ctx context.Context, op string, p model.BackupPool) (release func(), err error) {
	select {
	case m.slot <- struct{}{}:
	case <-ctx.Done():
		if cur, ok := m.Busy(); ok {
			return nil, fmt.Errorf("waiting for the %s of pool %s (running for %s): %w",
				cur.Op, cur.Pool, runningFor(m.d.Now().Sub(cur.Since)), ctx.Err())
		}
		return nil, ctx.Err()
	}
	job := &BorgJob{Op: op, PoolID: p.ID, Pool: p.Name, Since: m.d.Now().UTC()}
	m.mu.Lock()
	m.job = job
	m.mu.Unlock()
	return func() {
		m.mu.Lock()
		m.job = nil
		m.mu.Unlock()
		<-m.slot
	}, nil
}

// running reports whether a backup of poolID runs now.
func (m *Manager) running(poolID string) bool {
	j, ok := m.Busy()
	return ok && j.Op == "backup" && j.PoolID == poolID
}

// updateStatus loads the pool's status, lets fn change it and saves it if
// fn returns true; all under statusMu. It returns the resulting status.
func (m *Manager) updateStatus(id string, fn func(*Status) bool) (Status, error) {
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	st, err := m.status.Load(id)
	if err != nil {
		return st, err
	}
	if !fn(&st) {
		return st, nil
	}
	return st, m.status.Save(st)
}

// listPools asks the pool source with its own timeout.
func (m *Manager) listPools(ctx context.Context) ([]model.BackupPool, error) {
	ctx, cancel := context.WithTimeout(ctx, m.poolsTimeout)
	defer cancel()
	pools, err := m.d.Pools.BackupPools(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot list the pools: %w", err)
	}
	return pools, nil
}

func repoOf(cfg Config, poolID string) string {
	t, err := borg.ParseTarget(cfg.Target)
	if err != nil {
		return ""
	}
	return t.Repo(poolID)
}

// Loop ticks every interval and serves manual runs until ctx ends. It runs
// once per Manager; afterwards BackupRun fails at once. Next to it the
// alarms are re-evaluated every alarmEvery, also while a run blocks the
// loop for hours (final review I3), and the catalogues are prepared once.
func (m *Manager) Loop(ctx context.Context, every time.Duration) {
	defer m.stopOnce.Do(func() { close(m.stopped) })
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { m.alarmLoop(ctx) })
	wg.Go(func() {
		m.warmCatalogues(ctx)
		m.completeCatalogues(ctx)
	})
	t := time.NewTicker(every)
	defer t.Stop()
	m.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-m.reqs:
			if ctx.Err() != nil { // select picked the request over ctx.Done
				if r.done != nil {
					r.done <- runReply{err: errStopping}
				}
				return
			}
			m.manual(ctx, r)
		case <-t.C:
			m.Tick(ctx)
		}
	}
}

// alarmLoop calls syncAlarms every alarmEvery until ctx ends.
func (m *Manager) alarmLoop(ctx context.Context) {
	t := time.NewTicker(m.alarmEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.syncAlarms()
		}
	}
}

// Tick decides for every enabled pool and runs what is due (spec §4.1).
// A run can take hours, so after each run the config and the pool list are
// read again before the remaining pools are decided.
func (m *Manager) Tick(ctx context.Context) {
	defer m.syncAlarms()
	cfg, _ := m.snapshot()
	if !cfg.Initialized() {
		return
	}
	pools, err := m.listPools(ctx)
	if err != nil {
		m.d.Log.Warn("cannot list pools for the backup", "err", err)
		return
	}
	m.pauseMissing(cfg, pools)
	done := map[string]bool{}
	for i := 0; i < len(pools); i++ {
		p := pools[i]
		if done[p.ID] || ctx.Err() != nil {
			continue
		}
		done[p.ID] = true
		if !m.tickPool(ctx, cfg, p) {
			continue
		}
		// the next run may take hours: report this one's result now
		m.syncAlarms()
		cfg, _ = m.snapshot()
		if pools, err = m.listPools(ctx); err != nil {
			m.d.Log.Warn("cannot list pools for the backup", "err", err)
			return
		}
		m.pauseMissing(cfg, pools)
		i = -1 // start over; done skips the pools already decided
	}
}

// tickPool decides one pool and runs it if due; it reports whether a run
// happened.
func (m *Manager) tickPool(ctx context.Context, cfg Config, p model.BackupPool) bool {
	pc, ok := cfg.Pools[p.ID]
	if !ok {
		return false
	}
	set := cfg.Effective(p.ID)
	// asked before ResumedAt: a pause that ends in between then counts
	paused := m.paused()
	resumed := m.resumedAt()
	var dec Decision
	_, err := m.updateStatus(p.ID, func(st *Status) bool {
		dec = Decide(Input{Now: m.d.Now(), Enabled: pc.Enabled, Member: p.Member, Complete: p.Complete,
			LastChange: p.LastChange, Status: *st, Settings: set, ResumedAt: resumed})
		switch {
		case dec.Action == ActPause:
			if st.State == StateDisabled {
				return false
			}
			st.State = StateDisabled
			return true
		case st.State == StateDisabled:
			st.State = StateNew
			return true
		}
		return false
	})
	m.noteStatusErr(p.ID, p.Name, err)
	if err != nil {
		m.d.Log.Error("cannot update the backup status", "pool", p.Name, "err", err)
		return false
	}
	if dec.Action == ActPause {
		return false
	}
	// backup.json is not validated on load: a hand-edited value must not
	// reach borg (e.g. no keep rule would prune every archive).
	if err := set.Validate(); err != nil {
		m.settingsError(p, err)
		return false
	}
	if dec.Action != ActRun || paused {
		return false
	}
	if _, err := m.runPool(ctx, p, cfg, runOpts{partial: dec.Partial}); err != nil {
		m.d.Log.Warn("backup not started", "pool", p.Name, "err", err)
	}
	return true
}

// noteStatusErr remembers (err != nil) or forgets the scheduler's last
// problem with a pool's status file; syncAlarms raises an alarm for it.
func (m *Manager) noteStatusErr(id, name string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		delete(m.statusErrs, id)
		return
	}
	if m.statusErrs == nil {
		m.statusErrs = map[string]statusErr{}
	}
	m.statusErrs[id] = statusErr{name: name, err: err}
}

// pauseMissing sets enabled pools that the pool list no longer has (left
// or forgotten) to DISABLED, like a pool this device is no longer a member
// of; their alarms resolve.
func (m *Manager) pauseMissing(cfg Config, pools []model.BackupPool) {
	listed := map[string]bool{}
	for _, p := range pools {
		listed[p.ID] = true
	}
	missing := map[string]bool{}
	for id, pc := range cfg.Pools {
		if pc.Enabled && !listed[id] {
			missing[id] = true
		}
	}
	m.mu.Lock()
	m.missing = missing
	m.mu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(cfg.Pools)) {
		if listed[id] || !cfg.Pools[id].Enabled {
			continue
		}
		_, err := m.updateStatus(id, func(st *Status) bool {
			if st.State == StateDisabled {
				return false
			}
			st.State = StateDisabled
			return true
		})
		if err != nil {
			m.d.Log.Error("cannot update the backup status", "pool_id", id, "err", err)
		}
	}
}

// settingsError marks the pool CONFIG ERROR for invalid settings (saved only
// when something changes) and returns the new status.
func (m *Manager) settingsError(p model.BackupPool, err error) Status {
	msg := "invalid backup settings: " + err.Error() + " (change them with blackup backup set)"
	st, serr := m.updateStatus(p.ID, func(st *Status) bool {
		if st.State == StateConfigError && st.LastError == msg && st.PoolName == p.Name {
			return false
		}
		st.PoolName, st.State, st.LastError, st.NextAttempt = p.Name, StateConfigError, msg, time.Time{}
		m.d.Log.Error("backup not started", "pool", p.Name, "err", msg)
		return true
	})
	if serr != nil {
		m.d.Log.Error("cannot write the backup status", "pool", p.Name, "err", serr)
	}
	return st
}

// spaceRuns waits until the second after last has begun: archive names have
// one-second resolution (spike P3), so two runs of a pool in the same
// second would name the same archive. A clock that jumped back further is
// not waited for.
func (m *Manager) spaceRuns(ctx context.Context, last time.Time) {
	if last.IsZero() {
		return
	}
	next := last.Truncate(time.Second).Add(time.Second)
	if wait := next.Sub(m.d.Now()); wait > 0 && wait <= 2*time.Second {
		m.sleep(ctx, wait)
	}
}

// runOpts: partial and accept go to the job; reset (a manual run) starts
// a CONFIG ERROR or FAILING pool afresh.
type runOpts struct {
	partial, accept, reset bool
}

// runPool runs one backup in the borg slot. An error means it did not run.
//
// The reset of a manual run is applied only to the status the runner
// starts from, never written before the run: until the run's result is
// saved, the file keeps CONFIG ERROR/FAILING, so the alarm ticker keeps
// the pool's alarm instead of resolving it mid-run (re-review N1). An
// interrupted run keeps the state it had.
func (m *Manager) runPool(ctx context.Context, p model.BackupPool, cfg Config, o runOpts) (Status, error) {
	partial, accept := o.partial, o.accept
	release, err := m.acquire(ctx, "backup", p)
	if err != nil {
		return Status{}, err
	}
	defer release()
	// here, not before the wait for the slot: the pause may have begun
	// meanwhile. A run under way is not cut.
	if m.paused() {
		return Status{}, model.ErrPaused
	}
	last, err := m.status.Load(p.ID)
	if err != nil {
		return Status{}, fmt.Errorf("cannot read the backup status: %w", err)
	}
	m.spaceRuns(ctx, last.LastRun)
	// The marker leaves State alone, so alarms stay as they are during a
	// retry; after a crash InRun tells the runner to break the lock. prev
	// is the status before the marker (its InRun: an unfinished run).
	var prev, orig Status
	if _, err := m.updateStatus(p.ID, func(st *Status) bool {
		prev, orig = *st, *st
		if o.reset && (prev.State == StateConfigError || prev.State == StateFailing) {
			prev.State, prev.NextAttempt = StateNew, time.Time{}
		}
		st.PoolName, st.InRun, st.RunStarted = p.Name, true, m.d.Now().UTC()
		return true
	}); err != nil {
		return Status{}, fmt.Errorf("cannot write the backup status: %w", err)
	}
	r := m.d.Runner
	_, bg := m.snapshot()
	r.Borg, r.Index, r.Catalogues, r.Now, r.Log = bg, m.index, m.cats, m.d.Now, m.d.Log
	job := Job{PoolID: p.ID, PoolName: p.Name, Dir: p.Path, Repo: repoOf(cfg, p.ID), Settings: cfg.Effective(p.ID), Partial: partial, AcceptShrink: accept}
	m.d.Log.Info("backup started", "pool", p.Name, "partial", partial)
	res, entry := r.Run(ctx, job, prev)
	if entry.Result == ResultInterrupted {
		res.State, res.NextAttempt = orig.State, orig.NextAttempt
	}

	// Changes made during the run: an enable may have set EnabledAt, a
	// disable must stay DISABLED.
	now, _ := m.snapshot()
	st, err := m.updateStatus(p.ID, func(cur *Status) bool {
		enabledAt := cur.EnabledAt
		*cur = res
		if cur.EnabledAt.IsZero() {
			cur.EnabledAt = enabledAt
		}
		if pc, ok := now.Pools[p.ID]; !ok || !pc.Enabled {
			cur.State = StateDisabled
		}
		return true
	})
	if err != nil {
		m.d.Log.Error("cannot write the backup status", "pool", p.Name, "err", err)
	}
	if err := m.runs.Append(p.ID, entry); err != nil {
		m.d.Log.Error("cannot write the backup run log", "pool", p.Name, "err", err)
	}
	attrs := []any{"pool", p.Name, "result", entry.Result, "archive", entry.Archive, "files", entry.Files,
		"new_bytes", entry.NewBytes, "pruned", entry.Pruned, "duration", entry.End.Sub(entry.Start).Round(time.Second)}
	switch entry.Result {
	case ResultOK, ResultInterrupted:
		m.d.Log.Info("backup finished", attrs...)
	case ResultWarning, ResultSuspicious:
		m.d.Log.Warn("backup finished with a warning", append(attrs, "message", entry.Message)...)
	default:
		m.d.Log.Error("backup failed", append(attrs, "message", entry.Message)...)
	}
	return st, nil
}

// manual serves `blackup backup run`: it bypasses the scheduler (and its
// backoff); CONFIG ERROR and FAILING are reset for the run (not written
// before it, see runPool), Failures and FailingSince stay until a run
// succeeds. Enabled and Member are checked
// again here: the request may have waited behind a long run.
func (m *Manager) manual(ctx context.Context, r runReq) {
	defer m.syncAlarms()
	reply := func(st Status, err error) {
		switch {
		case r.done != nil:
			r.done <- runReply{st: st, err: err}
		case err != nil: // --no-wait: nobody else hears why it did not run
			m.d.Log.Warn("backup not started", "pool_id", r.poolID, "err", err)
		}
	}
	cfg, _ := m.snapshot()
	pools, err := m.listPools(ctx)
	if err != nil {
		reply(Status{}, err)
		return
	}
	i := slices.IndexFunc(pools, func(p model.BackupPool) bool { return p.ID == r.poolID })
	if i < 0 {
		reply(Status{}, model.Errorf(model.KindNotFound, "pool %s is no longer known", r.poolID))
		return
	}
	p := pools[i]
	if pc, ok := cfg.Pools[p.ID]; !ok || !pc.Enabled {
		reply(Status{}, notEnabled(p))
		return
	}
	if !p.Member {
		reply(Status{}, notMember(p))
		return
	}
	if err := cfg.Effective(p.ID).Validate(); err != nil {
		reply(m.settingsError(p, err), nil)
		return
	}
	if err := m.refused(); err != nil { // since it was queued
		reply(Status{}, err)
		return
	}
	// CONFIG ERROR and FAILING are reset for this run only (runOpts.reset)
	reply(m.runPool(ctx, p, cfg, runOpts{partial: !p.Complete, accept: r.accept, reset: true}))
}

func notEnabled(p model.BackupPool) error {
	return model.Errorf(model.KindUsage, "backup is not enabled for pool %q (blackup backup enable %s)", p.Name, p.Name)
}

func notMember(p model.BackupPool) error {
	return model.Errorf(model.KindUsage, "this device is not a member of pool %q", p.Name)
}

// syncAlarms reports the current backup problems (spec §6.1, plan Task 59).
func (m *Manager) syncAlarms() {
	if m.d.Alarms == nil {
		return
	}
	m.alarmMu.Lock()
	defer m.alarmMu.Unlock()
	if m.cfgErr != nil {
		m.d.Alarms.Sync("backup:", map[string]model.AlarmCondition{"backup:config-file": {
			Severity: model.SeverityAlarm, Title: "Backups are off: the backup settings file is invalid", Text: m.cfgErr.Error(), Code: model.AlarmBackupConfig}})
		return
	}
	m.mu.Lock()
	cfg, broken, missing := m.cfg, maps.Clone(m.statusErrs), m.missing
	m.mu.Unlock()
	if broken == nil {
		broken = map[string]statusErr{}
	}
	active := map[string]model.AlarmCondition{}
	all, bad, err := m.status.All()
	if err != nil {
		m.d.Log.Error("cannot read backup states for alarms", "err", err)
		return
	}
	// A status file that cannot be read stops that pool's backup (the
	// scheduler cannot decide it) but must not hide the others' alarms.
	for id, e := range bad {
		name := id
		if b, ok := broken[id]; ok {
			name = b.name
		}
		broken[id] = statusErr{name: name, err: e}
	}
	for id, b := range broken {
		if pc, ok := cfg.Pools[id]; !ok || !pc.Enabled || missing[id] {
			continue
		}
		active["backup:"+id+":status"] = model.AlarmCondition{Severity: model.SeverityAlarm, PoolID: id,
			Title: "Backup of " + b.name + " is stopped: its status file cannot be read or written",
			Text:  b.err.Error() + " — fix or remove the file; blackup then starts the pool's status over",
			Code:  model.AlarmBackupStatusFile, Args: map[string]string{"pool": b.name}}
	}
	paused := m.paused()
	resumed := m.resumedAt() // before now: an end noticed here is not later
	now := m.d.Now()
	if resumed.After(now) { // the clock was set back: no recent resume
		resumed = time.Time{}
	}
	for _, st := range all {
		if pc, ok := cfg.Pools[st.PoolID]; !ok || !pc.Enabled || st.State == StateDisabled {
			continue
		}
		key, name := "backup:"+st.PoolID, st.PoolName
		cond := func(code, title, text string) model.AlarmCondition {
			return model.AlarmCondition{Severity: model.SeverityAlarm, Title: title, Text: text, PoolID: st.PoolID,
				Code: code, Args: map[string]string{"pool": name}}
		}
		if st.State == StateConfigError {
			active[key+":config"] = cond(model.AlarmBackupConfigError, "Backup of "+name+" has a configuration error", st.LastError+" — fix it, then run: blackup backup run "+name)
		}
		if st.Suspicious != "" {
			active[key+":suspicious"] = cond(model.AlarmBackupSuspicious, "Backup of "+name+" needs a look", st.Suspicious)
		}
		if !st.FailingSince.IsZero() && st.State != StateConfigError {
			// A paused pool cannot retry: that raises no alarm, and after
			// the pause the retry gets alarm_after anew. One raised before
			// stays until a run succeeds.
			from := st.FailingSince
			if resumed.After(from) {
				from = resumed
			}
			due := !paused && now.Sub(from) >= m.alarmAfter()
			held := (paused || resumed.After(st.FailingSince)) && m.d.AlarmActive != nil && m.d.AlarmActive(key+":failing")
			if !due && !held {
				continue
			}
			// the start is a field, so each reader shows it in its own
			// time zone (G13)
			failing := cond(model.AlarmBackupFailing, "Backup of "+name+" is failing", st.LastError)
			failing.Since = st.FailingSince
			active[key+":failing"] = failing
		}
	}
	m.d.Alarms.Sync("backup:", active)
}

// runningFor says how long a job has been running, rounded to minutes; an
// age has no time zone (G13 review), and it never reads "0s".
func runningFor(d time.Duration) string {
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case d < time.Minute:
		return "less than a minute"
	case m < 60:
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}
