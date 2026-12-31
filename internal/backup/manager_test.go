package backup

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/borg/borgfake"
	"github.com/masteradmin-ch/blackup/internal/model"
)

type fakePools struct {
	mu    sync.Mutex
	pools []model.BackupPool
}

func (f *fakePools) BackupPools(context.Context) ([]model.BackupPool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.BackupPool(nil), f.pools...), nil
}

func (f *fakePools) set(i int, edit func(*model.BackupPool)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	edit(&f.pools[i])
}

func (f *fakePools) replace(pools ...model.BackupPool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pools = pools
}

type fakeAlarms struct {
	mu     sync.Mutex
	active map[string]model.AlarmCondition
	// raised and resolved count the transitions per key, like the
	// notifications Center.Sync would send; syncs counts the calls.
	raised, resolved map[string]int
	syncs            int
}

func (f *fakeAlarms) Sync(prefix string, active map[string]model.AlarmCondition) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if prefix != "backup:" {
		panic(prefix)
	}
	for k, c := range active { // every condition has a code and what that needs
		if want, ok := model.AlarmCodes[c.Code]; !ok || !slices.Equal(slices.Sorted(maps.Keys(c.Args)), want) {
			panic(fmt.Sprintf("%s: code %q with %v, want %v", k, c.Code, c.Args, want))
		}
	}
	if f.raised == nil {
		f.raised, f.resolved = map[string]int{}, map[string]int{}
	}
	for k := range active {
		if _, was := f.active[k]; !was {
			f.raised[k]++
		}
	}
	for k := range f.active {
		if _, still := active[k]; !still {
			f.resolved[k]++
		}
	}
	f.active = active
	f.syncs++
}

// counts returns how often key was raised and resolved, and the syncs.
func (f *fakeAlarms) counts(key string) (raised, resolved, syncs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.raised[key], f.resolved[key], f.syncs
}

func (f *fakeAlarms) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.active {
		out = append(out, k)
	}
	return out
}

type mgrEnv struct {
	clock  *testClock
	fake   *borgfake.Fake
	pools  *fakePools
	alarms *fakeAlarms
	m      *Manager
	deps   Deps
	slept  []time.Duration
	target string
	dir    string
}

const pid = "abcd2345abcd2345"

func newMgrEnv(t *testing.T) *mgrEnv {
	t.Helper()
	c := newTestClock()
	f := borgfake.New(c.Now)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a.txt": "A", "b.txt": "B"})
	e := &mgrEnv{clock: c, fake: f, alarms: &fakeAlarms{}, target: filepath.Join(t.TempDir(), "target"), dir: dir,
		pools: &fakePools{pools: []model.BackupPool{{ID: pid, Name: "projects", Path: dir, Member: true, Complete: true, LastChange: c.Now().Add(-2 * time.Minute)}}}}
	e.deps = Deps{
		Files: Files{Dir: filepath.Join(t.TempDir(), "backup")}, Pools: e.pools, Alarms: e.alarms,
		AlarmAfter: func() time.Duration { return time.Hour },
		NewBorg:    func(Config) borg.Borg { return f }, Now: c.Now, Log: quietLog(),
	}
	e.m = e.newManager(t)
	return e
}

// newManager builds a manager on e's files, e.g. to simulate a restart.
// Its run spacing advances the test clock instead of sleeping.
func (e *mgrEnv) newManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(e.deps)
	if err != nil {
		t.Fatal(err)
	}
	m.sleep = func(_ context.Context, d time.Duration) {
		e.slept = append(e.slept, d)
		e.clock.Advance(d)
	}
	return m
}

// startLoop runs e.m.Loop until the test ends and waits for it to return,
// so that nothing touches the test's directories afterwards.
func (e *mgrEnv) startLoop(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m := e.m
	go func() {
		defer close(done)
		m.Loop(ctx, time.Hour)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return ctx
}

func (e *mgrEnv) setup(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.m.BackupInit(ctx, model.BackupInitRequest{Target: e.target}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.BackupEnable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
}

func (e *mgrEnv) status(t *testing.T) Status {
	t.Helper()
	st, err := e.m.status.Load(pid)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *mgrEnv) runCount(t *testing.T) int {
	t.Helper()
	runs, err := e.m.runs.Read(pid, RunQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return len(runs)
}

func TestInitWritesPassphraseAndConfig(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	res, err := e.m.BackupInit(ctx, model.BackupInitRequest{Target: e.target})
	if err != nil || len(res.Passphrase) != 43 || res.PassphraseFile != e.m.d.Files.Passphrase() {
		t.Fatalf("%+v %v", res, err)
	}
	if b, _ := os.ReadFile(res.PassphraseFile); strings.TrimSpace(string(b)) != res.Passphrase {
		t.Fatal("passphrase file")
	}
	if _, err := e.m.BackupInit(ctx, model.BackupInitRequest{Target: e.target}); model.KindOf(err) != model.KindConflict {
		t.Fatalf("second init: %v", err)
	}
	e2 := newMgrEnv(t)
	for _, req := range []model.BackupInitRequest{
		{Target: "relative"},
		{Target: "ssh://u@h.example.org:23/./b"},
		{Target: "ssh://u@h.example.org:23/./b", SSHKey: "rel/key"},
	} {
		if _, err := e2.m.BackupInit(ctx, req); model.KindOf(err) != model.KindUsage {
			t.Errorf("%+v: %v", req, err)
		}
	}
	key := filepath.Join(t.TempDir(), "key")
	os.WriteFile(key, []byte("k"), 0o644)
	if _, err := e2.m.BackupInit(ctx, model.BackupInitRequest{Target: "ssh://u@h.example.org:23/./b", SSHKey: key}); model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "readable") {
		t.Fatalf("world-readable key: %v", err)
	}
}

func TestInitProbeFailureIsUsageAndWritesNothing(t *testing.T) {
	e := newMgrEnv(t)
	e.fake.FailNext("probe", &borg.Error{Op: "probe", RC: 2, Msg: "Connection refused"})
	_, err := e.m.BackupInit(context.Background(), model.BackupInitRequest{Target: e.target})
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "cannot reach the target") {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.m.d.Files.Passphrase()); err == nil {
		t.Fatal("no passphrase after a failed probe")
	}
	if _, err := e.m.BackupInit(context.Background(), model.BackupInitRequest{Target: e.target}); err != nil {
		t.Fatalf("retry after the probe failure: %v", err)
	}
}

func TestEnableCreatesRepoAndReturnsPaperKey(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	if _, err := e.m.BackupEnable(ctx, "projects"); model.KindOf(err) != model.KindUsage {
		t.Fatalf("enable before init: %v", err)
	}
	e.m.BackupInit(ctx, model.BackupInitRequest{Target: e.target})
	res, err := e.m.BackupEnable(ctx, "projects")
	if err != nil || res.Existed || !strings.Contains(res.PaperKey, "BORG PAPER KEY") || res.Repo != filepath.Join(e.target, pid) {
		t.Fatalf("%+v %v", res, err)
	}
	// the paper key is shown once, when the repository is created
	// (security review Info I7)
	if res, err := e.m.BackupEnable(ctx, "abcd"); err != nil || !res.Existed || res.PaperKey != "" {
		t.Fatalf("second enable must reuse the repository without the key again: %+v %v", res, err)
	}
	e.pools.set(0, func(p *model.BackupPool) { p.Member = false })
	if _, err := e.m.BackupEnable(ctx, "projects"); model.KindOf(err) != model.KindUsage {
		t.Fatalf("non-member: %v", err)
	}
}

func TestEnableExistingRepoWithOtherPassphraseIsUsage(t *testing.T) {
	e := newMgrEnv(t)
	e.m.BackupInit(context.Background(), model.BackupInitRequest{Target: e.target})
	e.fake.Init(context.Background(), filepath.Join(e.target, pid))
	e.fake.FailNext("key-export", &borg.Error{Op: "key", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	_, err := e.m.BackupEnable(context.Background(), "projects")
	if model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "cannot be opened with this device's passphrase") {
		t.Fatal(err)
	}
	if e.m.HasBackup(pid) {
		t.Fatal("a failed enable must not enable the pool")
	}
}

// Decide counts the upper bound from EnabledAt until the first success; a
// pool that never gets complete must still be backed up after max_interval.
func TestEnableSetsEnabledAtSoAnIncompletePoolRunsAfterMaxInterval(t *testing.T) {
	e := newMgrEnv(t)
	e.pools.set(0, func(p *model.BackupPool) { p.Complete = false })
	enabledAt := e.clock.Now()
	e.setup(t)
	if st := e.status(t); !st.EnabledAt.Equal(enabledAt) || st.PoolName != "projects" {
		t.Fatalf("%+v", st)
	}
	for range 5 {
		e.clock.Advance(time.Hour)
		e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now() })
		e.m.Tick(context.Background())
		if e.status(t).Archives != 0 {
			t.Fatal("incomplete: must wait for the upper bound")
		}
	}
	e.clock.Advance(time.Hour)
	e.m.Tick(context.Background())
	if st := e.status(t); st.Archives != 1 || !st.PartialSync {
		t.Fatalf("%+v", st)
	}
	// A second enable keeps the first EnabledAt.
	if _, err := e.m.BackupEnable(context.Background(), "projects"); err != nil {
		t.Fatal(err)
	}
	if !e.status(t).EnabledAt.Equal(enabledAt) {
		t.Fatal("EnabledAt must stay")
	}
}

func TestTickRunsWhenQuietAndComplete(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background()) // first backup: never succeeded -> runs at once
	st := e.status(t)
	if st.State != StateOK || st.Archives != 1 || st.InRun {
		t.Fatalf("%+v", st)
	}
	e.clock.Advance(10 * time.Second)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now() })
	e.m.Tick(context.Background())
	if e.status(t).Archives != 1 {
		t.Fatal("must wait for quiet")
	}
	e.clock.Advance(time.Minute)
	e.m.Tick(context.Background())
	if e.status(t).Archives != 2 {
		t.Fatal("must run after quiet")
	}
	if n := e.runCount(t); n != 2 {
		t.Fatalf("%d runs", n)
	}
}

func TestTickPartialAfterMaxInterval(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	e.pools.set(0, func(p *model.BackupPool) { p.Complete = false })
	e.clock.Advance(time.Hour)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now() })
	e.m.Tick(context.Background())
	if e.status(t).Archives != 1 {
		t.Fatal("incomplete: must wait")
	}
	e.clock.Advance(6 * time.Hour)
	e.m.Tick(context.Background())
	if st := e.status(t); st.Archives != 2 || !st.PartialSync {
		t.Fatalf("%+v", st)
	}
}

func TestTickPausesNonMember(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.pools.set(0, func(p *model.BackupPool) { p.Member = false })
	e.m.Tick(context.Background())
	if st := e.status(t); st.State != StateDisabled || st.Archives != 0 {
		t.Fatalf("%+v", st)
	}
	if len(e.fake.Names(filepath.Join(e.target, pid))) != 0 {
		t.Fatal("no backup of a pool we left")
	}
	// Member again: the pause ends and the backup runs.
	e.pools.set(0, func(p *model.BackupPool) { p.Member = true })
	e.m.Tick(context.Background())
	if st := e.status(t); st.State != StateOK || st.Archives != 1 {
		t.Fatalf("%+v", st)
	}
}

func TestTickIgnoresPoolsWithoutBackup(t *testing.T) {
	e := newMgrEnv(t)
	e.m.Tick(context.Background()) // not initialized: nothing, but no panic
	if _, err := e.m.BackupInit(context.Background(), model.BackupInitRequest{Target: e.target}); err != nil {
		t.Fatal(err)
	}
	e.m.Tick(context.Background())
	if calls := e.fake.Calls(); len(calls) != 1 || !strings.HasPrefix(calls[0], "probe") {
		t.Fatalf("%v", calls)
	}
}

// blockingPools stands for a hung Syncthing: BackupPools only returns when
// its context ends. It records the deadline it was given.
type blockingPools struct {
	mu       sync.Mutex
	block    bool
	deadline time.Duration
	pools    []model.BackupPool
}

func (b *blockingPools) BackupPools(ctx context.Context) ([]model.BackupPool, error) {
	b.mu.Lock()
	if dl, ok := ctx.Deadline(); ok {
		b.deadline = time.Until(dl)
	} else {
		b.deadline = -1
	}
	block := b.block
	b.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return b.pools, nil
}

func TestPoolListingHasItsOwnTimeout(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	bp := &blockingPools{pools: e.pools.pools}
	e.m.d.Pools = bp
	if _, err := e.m.BackupStatus(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if bp.deadline <= 29*time.Second || bp.deadline > 30*time.Second {
		t.Fatalf("pool listing deadline %v, want 30s", bp.deadline)
	}

	bp.block = true
	e.m.poolsTimeout = 20 * time.Millisecond
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.m.Tick(context.Background())
		if _, err := e.m.BackupStatus(context.Background(), "projects"); err == nil {
			t.Error("status with a hung pool listing must fail")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a hung pool listing stalls the manager")
	}
	if e.runCount(t) != 0 {
		t.Fatal("no run without a pool list")
	}
}

func TestAlarmsFailingAfterAlarmAfter(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	for range 3 {
		e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed by remote host"})
	}
	e.m.Tick(context.Background())
	if len(e.alarms.keys()) != 0 {
		t.Fatalf("too early: %v", e.alarms.keys())
	}
	e.clock.Advance(20 * time.Minute)
	e.m.Tick(context.Background()) // second failure (backoff 5m passed)
	e.clock.Advance(50 * time.Minute)
	e.m.Tick(context.Background()) // third failure, failing for 70 min > 1h
	if k := e.alarms.keys(); len(k) != 1 || k[0] != "backup:"+pid+":failing" {
		t.Fatalf("%v", k)
	}
	// G13: the start of the failures is a field each reader shows in its
	// own time zone, not a UTC time baked into the text
	if c := e.alarms.active["backup:"+pid+":failing"]; !strings.Contains(c.Title, "projects") || !strings.Contains(c.Text, "Connection closed") ||
		strings.Contains(c.Text, "since") || strings.Contains(c.Text, "2026") || !c.Since.Equal(time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)) ||
		c.Severity != model.SeverityAlarm || c.PoolID != pid || c.Code != model.AlarmBackupFailing || c.Args["pool"] != "projects" {
		t.Fatalf("%+v", c)
	}
	e.clock.Advance(2 * time.Hour)
	e.m.Tick(context.Background())
	if k := e.alarms.keys(); len(k) != 0 {
		t.Fatalf("recovered, alarm must clear: %v", k)
	}
}

func TestAlarmsSuspiciousAndConfigImmediately(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	os.Remove(filepath.Join(e.dir, "a.txt"))
	os.Remove(filepath.Join(e.dir, "b.txt"))
	e.clock.Advance(time.Hour)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now().Add(-2 * time.Minute) })
	e.m.Tick(context.Background())
	if k := e.alarms.keys(); len(k) != 1 || !strings.HasSuffix(k[0], ":suspicious") || e.alarms.active[k[0]].Code != model.AlarmBackupSuspicious {
		t.Fatalf("%v", k)
	}
	e2 := newMgrEnv(t)
	e2.setup(t)
	e2.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	e2.m.Tick(context.Background())
	if k := e2.alarms.keys(); len(k) != 1 || !strings.HasSuffix(k[0], ":config") {
		t.Fatalf("%v", k)
	}
	c := e2.alarms.active["backup:"+pid+":config"]
	if c.Title != "Backup of projects has a configuration error" || !strings.HasSuffix(c.Text, " — fix it, then run: blackup backup run projects") || c.Code != model.AlarmBackupConfigError {
		t.Fatalf("%+v", c)
	}
	// A disabled pool raises nothing.
	if err := e2.m.BackupDisable(context.Background(), "projects"); err != nil {
		t.Fatal(err)
	}
	if k := e2.alarms.keys(); len(k) != 0 {
		t.Fatalf("disabled: %v", k)
	}
}

// The empty guard makes no archive, so LastSuccess stays; without
// NextAttempt every tick would start (and log) another run.
func TestEmptyGuardDoesNotFloodTheRunLog(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	os.Remove(filepath.Join(e.dir, "a.txt"))
	os.Remove(filepath.Join(e.dir, "b.txt"))
	e.clock.Advance(time.Minute)
	e.pools.set(0, func(p *model.BackupPool) { p.LastChange = e.clock.Now() })
	e.clock.Advance(time.Minute)
	e.m.Tick(context.Background())
	if st := e.status(t); st.State != StateSuspicious || e.runCount(t) != 2 {
		t.Fatalf("%+v", st)
	}
	for range 58 {
		e.clock.Advance(time.Minute)
		e.m.Tick(context.Background())
	}
	if n := e.runCount(t); n != 2 {
		t.Fatalf("%d runs within the hour after the empty guard, want 2", n)
	}
	e.clock.Advance(2 * time.Minute)
	e.m.Tick(context.Background())
	if n := e.runCount(t); n != 3 {
		t.Fatalf("%d runs after the hour, want 3 (one recheck)", n)
	}
}

// backup.json is not validated on load; hand-edited settings that borg
// would reject (or that prune everything) must stop the pool's backup.
func TestInvalidSettingsAreAConfigError(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	cfg, err := LoadConfig(e.deps.Files.Config())
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	pc := cfg.Pools[pid]
	pc.Overrides = Overrides{KeepWithinS: &zero, KeepDaily: &zero, KeepWeekly: &zero, KeepMonthly: &zero}
	cfg.Pools[pid] = pc
	if err := cfg.Save(e.deps.Files.Config()); err != nil {
		t.Fatal(err)
	}
	e.m = e.newManager(t) // restart
	e.m.Tick(context.Background())
	st := e.status(t)
	if st.State != StateConfigError || !strings.Contains(st.LastError, "keep rule") {
		t.Fatalf("%+v", st)
	}
	if k := e.alarms.keys(); len(k) != 1 || !strings.HasSuffix(k[0], ":config") {
		t.Fatalf("%v", k)
	}
	for _, c := range e.fake.Calls() {
		if strings.HasPrefix(c, "create") {
			t.Fatal("no backup with invalid settings")
		}
	}
	// A manual run does not bypass the check either.
	ctx := e.startLoop(t)
	v, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	if err != nil || v.State != model.BackupConfigError || e.status(t).Archives != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	// Fixing the settings clears the error and the backup runs.
	seven := 7
	if _, err := e.m.BackupSet(ctx, model.BackupSetRequest{Pool: "projects", Patch: model.BackupSettingsPatch{KeepDaily: &seven}}); err != nil {
		t.Fatal(err)
	}
	v, err = e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	if err != nil || v.State != model.BackupOK || v.Archives != 1 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestRunNowWaitsAndResetsConfigError(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	e.m.Tick(context.Background())
	if e.status(t).State != StateConfigError {
		t.Fatal("setup")
	}
	ctx := e.startLoop(t)
	v, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	if err != nil || v.State != model.BackupOK || v.Archives != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "nope"}); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
	v, err = e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects", NoWait: true})
	if err != nil || v.State != model.BackupPending {
		t.Fatalf("%+v %v", v, err)
	}
	// The queued run must finish before the test ends (and its temp dirs go).
	deadline := time.Now().Add(10 * time.Second)
	for e.runCount(t) < 3 {
		if time.Now().After(deadline) {
			t.Fatal("the queued run did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st := e.status(t); st.State != StateOK || st.Archives != 2 || st.InRun {
		t.Fatalf("%+v", st)
	}
}

func TestRunRejectsPoolsWithoutEnabledBackup(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	if err := e.m.BackupDisable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	_, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	if model.KindOf(err) != model.KindUsage || err.Error() != `backup is not enabled for pool "projects" (blackup backup enable projects)` {
		t.Fatal(err)
	}
	if _, err := e.m.BackupEnable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	e.pools.set(0, func(p *model.BackupPool) { p.Member = false })
	if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"}); model.KindOf(err) != model.KindUsage {
		t.Fatalf("non-member: %v", err)
	}
}

// Archive names have one-second resolution: a manual run right after a
// scheduled one must not reuse the name (borg would refuse it).
func TestRunsOfAPoolAreAtLeastOneSecondApart(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.clock.Advance(300 * time.Millisecond)
	e.m.Tick(context.Background())
	ctx := e.startLoop(t)
	v, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"})
	if err != nil || v.State != model.BackupOK || v.Archives != 2 || v.LastError != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if len(e.slept) != 1 || e.slept[0] != 700*time.Millisecond {
		t.Fatalf("slept %v, want [700ms]", e.slept)
	}
	names := e.fake.Names(filepath.Join(e.target, pid))
	if len(names) != 2 || names[0] == names[1] {
		t.Fatalf("%v", names)
	}
	// Runs further apart do not wait.
	e.clock.Advance(time.Second)
	if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"}); err != nil || len(e.slept) != 1 {
		t.Fatalf("%v %v", err, e.slept)
	}
}

func TestDisableKeepsRepoAndStatusShowsDisabled(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.m.Tick(context.Background())
	ctx := context.Background()
	if err := e.m.BackupDisable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	vs, err := e.m.BackupStatus(ctx, "")
	if err != nil || len(vs) != 1 || vs[0].State != model.BackupDisabled || vs[0].Enabled || vs[0].Archives != 1 {
		t.Fatalf("%+v %v", vs, err)
	}
	if len(e.fake.Names(filepath.Join(e.target, pid))) != 1 {
		t.Fatal("repository must stay")
	}
	if !e.m.HasBackup(pid) {
		t.Fatal("a disabled pool keeps its versions")
	}
}

func TestDisableNeverEnabledIsNotFound(t *testing.T) {
	e := newMgrEnv(t)
	e.m.BackupInit(context.Background(), model.BackupInitRequest{Target: e.target})
	if err := e.m.BackupDisable(context.Background(), "projects"); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestNewManagerKeepsConfigAcrossRestart(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	m2 := e.newManager(t)
	if !m2.HasBackup(pid) || m2.HasBackup("zzzz2222zzzz2222") {
		t.Fatal("config must survive a restart")
	}
	if m2.runs.max != DefaultMaxRuns {
		t.Fatalf("run log keeps %d runs", m2.runs.max)
	}
}

// hookBorg calls onCreate before every create, i.e. while the run holds
// the borg slot.
type hookBorg struct {
	*borgfake.Fake
	onCreate func(repo string)
}

func (h hookBorg) Create(ctx context.Context, r, name, dir string) (borg.CreateResult, error) {
	h.onCreate(r)
	return h.Fake.Create(ctx, r, name, dir)
}

const pidB = "wxyz2345wxyz2345"

// newTwoPoolEnv has the pools "projects" and "beta" (in that order), both
// enabled and due; onCreate runs during every create.
func newTwoPoolEnv(t *testing.T, onCreate func(e *mgrEnv, repo string)) *mgrEnv {
	t.Helper()
	e := newMgrEnv(t)
	dirB := t.TempDir()
	writeTree(t, dirB, map[string]string{"c.txt": "C"})
	e.pools.pools = append(e.pools.pools, model.BackupPool{ID: pidB, Name: "beta", Path: dirB, Member: true, Complete: true, LastChange: e.clock.Now().Add(-2 * time.Minute)})
	e.deps.NewBorg = func(Config) borg.Borg { return hookBorg{Fake: e.fake, onCreate: func(r string) { onCreate(e, r) }} }
	e.m = e.newManager(t)
	e.setup(t)
	if _, err := e.m.BackupEnable(context.Background(), "beta"); err != nil {
		t.Fatal(err)
	}
	return e
}

// A create can take hours: what happened meanwhile must count for the
// pools decided after it in the same tick.
func TestTickRereadsConfigAndPoolsAfterARun(t *testing.T) {
	for name, change := range map[string]func(e *mgrEnv){
		"disabled": func(e *mgrEnv) {
			if err := e.m.BackupDisable(context.Background(), "beta"); err != nil {
				t.Error(err)
			}
		},
		"left": func(e *mgrEnv) { e.pools.set(1, func(p *model.BackupPool) { p.Member = false }) },
	} {
		t.Run(name, func(t *testing.T) {
			e := newTwoPoolEnv(t, func(e *mgrEnv, r string) {
				if r == filepath.Join(e.target, pid) {
					change(e)
				}
			})
			e.m.Tick(context.Background())
			if n := len(e.fake.Names(filepath.Join(e.target, pid))); n != 1 {
				t.Fatalf("projects: %d archives", n)
			}
			if n := len(e.fake.Names(filepath.Join(e.target, pidB))); n != 0 {
				t.Fatalf("beta was backed up after it was %s", name)
			}
			st, _ := e.m.status.Load(pidB)
			if st.State != StateDisabled {
				t.Fatalf("%+v", st)
			}
		})
	}
	// Without a change both pools run in the same tick.
	e := newTwoPoolEnv(t, func(*mgrEnv, string) {})
	e.m.Tick(context.Background())
	if len(e.fake.Names(filepath.Join(e.target, pid))) != 1 || len(e.fake.Names(filepath.Join(e.target, pidB))) != 1 {
		t.Fatal("both pools are due")
	}
}

// A disable during the pool's own run must survive the run's final save,
// and the run marker must not stick.
func TestDisableDuringItsOwnRunStaysDisabled(t *testing.T) {
	e := newTwoPoolEnv(t, func(e *mgrEnv, r string) {
		if r == filepath.Join(e.target, pid) {
			if err := e.m.BackupDisable(context.Background(), "projects"); err != nil {
				t.Error(err)
			}
		}
	})
	e.m.Tick(context.Background())
	st := e.status(t)
	if st.State != StateDisabled || st.InRun || st.Archives != 1 || st.LastSuccess.IsZero() {
		t.Fatalf("%+v", st)
	}
	vs, _ := e.m.BackupStatus(context.Background(), "projects")
	if vs[0].State != model.BackupDisabled {
		t.Fatalf("%+v", vs[0])
	}
}

// A pool that vanished from the pool list (left, forgotten) counts as "not a
// member": DISABLED, its alarms resolve, and it can still be found and
// disabled through the backup config.
func TestVanishedPoolIsDisabledAndCanBeDisabled(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	for range 2 {
		e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed"})
	}
	e.m.Tick(ctx)
	e.clock.Advance(70 * time.Minute)
	e.m.Tick(ctx)
	if k := e.alarms.keys(); len(k) != 1 || !strings.HasSuffix(k[0], ":failing") {
		t.Fatalf("setup: %v", k)
	}
	e.pools.replace()
	e.m.Tick(ctx)
	if k := e.alarms.keys(); len(k) != 0 {
		t.Fatalf("the alarm of a vanished pool must resolve: %v", k)
	}
	if st := e.status(t); st.State != StateDisabled {
		t.Fatalf("%+v", st)
	}
	vs, err := e.m.BackupStatus(ctx, "")
	if err != nil || len(vs) != 1 || vs[0].Pool != "projects" || vs[0].PoolID != pid || vs[0].State != model.BackupDisabled || !vs[0].Enabled {
		t.Fatalf("%+v %v", vs, err)
	}
	if vs, err := e.m.BackupStatus(ctx, "projects"); err != nil || vs[0].State != model.BackupDisabled {
		t.Fatalf("by remembered name: %+v %v", vs, err)
	}
	if runs, err := e.m.BackupLog(ctx, pid[:4], model.BackupLogQuery{}); err != nil || len(runs) != 2 {
		t.Fatalf("%+v %v", runs, err)
	}
	if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"}); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("no run of a vanished pool: %v", err)
	}
	if err := e.m.BackupDisable(ctx, pid[:4]); err != nil {
		t.Fatal(err)
	}
	if vs, err := e.m.BackupStatus(ctx, ""); err != nil || len(vs) != 0 {
		t.Fatalf("a disabled vanished pool is not listed: %+v %v", vs, err)
	}
	if err := e.m.BackupDisable(ctx, "zzzz"); model.KindOf(err) != model.KindNotFound {
		t.Fatal(err)
	}
}

func TestManualRunReportsWhyItDidNotRun(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx := context.Background()
	call := func(id string) error {
		t.Helper()
		r := runReq{poolID: id, done: make(chan runReply, 1)}
		e.m.manual(ctx, r)
		return (<-r.done).err
	}
	if err := call("zzzz2222zzzz2222"); model.KindOf(err) != model.KindNotFound {
		t.Fatalf("unknown pool: %v", err)
	}
	// Disabled or left while the request waited behind another run.
	if err := e.m.BackupDisable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	if err := call(pid); model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("disabled: %v", err)
	}
	if _, err := e.m.BackupEnable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	e.pools.set(0, func(p *model.BackupPool) { p.Member = false })
	if err := call(pid); model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "not a member") {
		t.Fatalf("left: %v", err)
	}
	if e.runCount(t) != 0 {
		t.Fatal("nothing may run")
	}
}

// Listed and vanished pools are resolved together: a ref that fits more
// than one of them must not silently pick one.
func TestResolveAnyReportsAmbiguityAcrossListedAndVanishedPools(t *testing.T) {
	e := newMgrEnv(t)
	ctx := context.Background()
	listed := e.pools.pools[0]
	e.pools.replace(listed,
		model.BackupPool{ID: "abcd7777abcd7777", Name: "gone", Path: t.TempDir(), Member: true},
		model.BackupPool{ID: "wxyz7777wxyz7777", Name: "gone-too", Path: t.TempDir(), Member: true})
	e.setup(t)
	for _, ref := range []string{"abcd7", "wxyz"} {
		if _, err := e.m.BackupEnable(ctx, ref); err != nil {
			t.Fatal(err)
		}
	}
	// "wxyz7777wxyz7777" was re-created as "gone" before both vanished.
	st, _ := e.m.status.Load("wxyz7777wxyz7777")
	st.PoolName = "gone"
	e.m.status.Save(st)
	e.pools.replace(listed)

	for _, ref := range []string{"abcd", "gone"} {
		if err := e.m.BackupDisable(ctx, ref); model.KindOf(err) != model.KindUsage || !strings.Contains(err.Error(), "ambiguous") {
			t.Errorf("%q: %v", ref, err)
		}
	}
	if !e.m.cfg.Pools[pid].Enabled || !e.m.cfg.Pools["abcd7777abcd7777"].Enabled || !e.m.cfg.Pools["wxyz7777wxyz7777"].Enabled {
		t.Fatal("an ambiguous ref must not disable anything")
	}
	if err := e.m.BackupDisable(ctx, "abcd7"); err != nil || e.m.cfg.Pools["abcd7777abcd7777"].Enabled || !e.m.cfg.Pools[pid].Enabled {
		t.Fatalf("unique prefix: %v", err)
	}
	if err := e.m.BackupDisable(ctx, "projects"); err != nil || e.m.cfg.Pools[pid].Enabled {
		t.Fatalf("listed name: %v", err)
	}
}

// When the daemon stops, Loop ends; a manual run that was queued (or asked
// for afterwards) must return instead of waiting for a loop that is gone.
func TestRunReturnsWhenLoopStops(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); e.m.Loop(ctx, time.Hour) }()
	cancel()
	<-done
	for _, noWait := range []bool{false, true} {
		got := make(chan error, 1)
		go func() {
			_, err := e.m.BackupRun(context.Background(), model.BackupRunRequest{Pool: "projects", NoWait: noWait})
			got <- err
		}()
		select {
		case err := <-got:
			if err == nil || !strings.Contains(err.Error(), "stopping") {
				t.Fatalf("noWait=%v: %v", noWait, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("noWait=%v: BackupRun still waits for a stopped loop", noWait)
		}
	}
}

// A request still queued when the loop's context ends is not run (select
// picks at random between a ready request and ctx.Done).
func TestLoopDoesNotServeRequestsAfterStop(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	before := len(e.fake.Calls())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := range 30 {
		m := e.newManager(t)
		r := runReq{poolID: pid, done: make(chan runReply, 1)}
		m.reqs <- r
		m.Loop(ctx, time.Hour)
		select {
		case rep := <-r.done:
			if rep.err != errStopping {
				t.Fatalf("round %d: %+v", i, rep)
			}
		default: // left unserved; BackupRun sees m.stopped
		}
	}
	if calls := e.fake.Calls()[before:]; len(calls) != 0 {
		t.Fatalf("borg ran after the stop: %v", calls)
	}
}

// One unreadable status file must neither silence the alarms of the other
// pools nor stop its own pool silently (final review I1).
func TestBrokenStatusFileRaisesItsOwnAlarmAndKeepsTheOthers(t *testing.T) {
	e := newTwoPoolEnv(t, func(*mgrEnv, string) {})
	bad := filepath.Join(e.deps.Files.StatusDir(), pidB+".json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	ctx := context.Background()
	e.m.Tick(ctx)
	k := e.alarms.keys()
	slices.Sort(k)
	if want := []string{"backup:" + pid + ":config", "backup:" + pidB + ":status"}; !slices.Equal(k, want) {
		t.Fatalf("alarms %v, want %v", k, want)
	}
	c := e.alarms.active["backup:"+pidB+":status"]
	if c.Title != "Backup of beta is stopped: its status file cannot be read or written" || c.PoolID != pidB ||
		!strings.Contains(c.Text, "corrupt") || c.Severity != model.SeverityAlarm || c.Code != model.AlarmBackupStatusFile || c.Args["pool"] != "beta" {
		t.Fatalf("%+v", c)
	}
	if strings.Contains(c.Title, "/") {
		t.Fatalf("title must not carry a path: %q", c.Title)
	}
	// backup status still lists both; the broken one as CONFIG ERROR.
	vs, err := e.m.BackupStatus(ctx, "")
	if err != nil || len(vs) != 2 {
		t.Fatalf("%+v %v", vs, err)
	}
	var beta model.BackupStatusView
	for _, v := range vs {
		if v.PoolID == pidB {
			beta = v
		}
	}
	if beta.State != model.BackupConfigError || !strings.Contains(beta.LastError, "status file") || !beta.Enabled {
		t.Fatalf("%+v", beta)
	}
	if vs, err := e.m.BackupStatus(ctx, "beta"); err != nil || len(vs) != 1 || vs[0].State != model.BackupConfigError {
		t.Fatalf("%+v %v", vs, err)
	}
	// Once the file is gone, the pool starts over and the alarm resolves.
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	e.m.Tick(ctx)
	if k := e.alarms.keys(); slices.Contains(k, "backup:"+pidB+":status") {
		t.Fatalf("status alarm must resolve: %v", k)
	}
	if n := len(e.fake.Names(filepath.Join(e.target, pidB))); n != 1 {
		t.Fatalf("beta: %d archives", n)
	}
	// a pool that was left while its file is broken raises nothing: it is
	// DISABLED like any pool no longer listed (re-review minor 8)
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.pools.replace(e.pools.pools[0])
	e.m.Tick(ctx)
	if k := e.alarms.keys(); slices.Contains(k, "backup:"+pidB+":status") {
		t.Fatalf("a left pool must not keep its status alarm: %v", k)
	}
}

// A long run of one pool must not delay the alarm of another (final
// review I3): the alarms are synced after every run of a tick.
func TestAlarmIsNotDelayedByAnotherPoolsRun(t *testing.T) {
	entered, unblock := make(chan struct{}), make(chan struct{})
	e := newTwoPoolEnv(t, func(e *mgrEnv, r string) {
		if r == filepath.Join(e.target, pidB) {
			close(entered)
			<-unblock
		}
	})
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	done := make(chan struct{})
	go func() { defer close(done); e.m.Tick(context.Background()) }()
	<-entered
	k := e.alarms.keys()
	close(unblock)
	<-done
	if !slices.Equal(k, []string{"backup:" + pid + ":config"}) {
		t.Fatalf("while beta runs: %v", k)
	}
}

// The time-based failing alarm is raised while another pool's run blocks
// the loop (final review I3).
func TestFailingAlarmIsRaisedDuringAnotherPoolsRun(t *testing.T) {
	var block atomic.Bool
	entered, unblock := make(chan struct{}, 1), make(chan struct{})
	e := newTwoPoolEnv(t, func(e *mgrEnv, r string) {
		if r == filepath.Join(e.target, pidB) && block.Load() {
			entered <- struct{}{}
			<-unblock
		}
	})
	e.m.alarmEvery = 5 * time.Millisecond
	ctx := context.Background()
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed"})
	e.m.Tick(ctx) // projects fails (since now), beta succeeds
	e.clock.Advance(30 * time.Minute)
	e.pools.set(1, func(p *model.BackupPool) { p.LastChange = e.clock.Now().Add(-2 * time.Minute) })
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "Connection closed"})
	block.Store(true)
	e.startLoop(t) // its first tick: projects fails again, beta blocks
	t.Cleanup(func() { close(unblock) })
	<-entered
	if k := e.alarms.keys(); len(k) != 0 {
		t.Fatalf("too early: %v", k)
	}
	e.clock.Advance(40 * time.Minute) // failing for 70 min > alarm_after (1h)
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Equal(e.alarms.keys(), []string{"backup:" + pid + ":failing"}) {
		if time.Now().After(deadline) {
			t.Fatalf("failing alarm not raised while beta runs: %v", e.alarms.keys())
		}
		time.Sleep(time.Millisecond)
	}
}

// A manual run of a pool in CONFIG ERROR must not resolve its alarm while
// it runs (the minute ticker would see the reset): the alarm stands until
// the run's result decides (re-review N1).
func TestManualRunKeepsTheAlarmUntilItsResult(t *testing.T) {
	e := newMgrEnv(t)
	var block atomic.Bool
	entered, unblock, stop := make(chan struct{}, 1), make(chan struct{}), make(chan struct{})
	e.deps.NewBorg = func(Config) borg.Borg {
		return hookBorg{Fake: e.fake, onCreate: func(string) {
			if block.Load() {
				entered <- struct{}{}
				select {
				case <-unblock:
				case <-stop:
				}
			}
		}}
	}
	e.m = e.newManager(t)
	e.setup(t)
	key := "backup:" + pid + ":config"
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	e.m.Tick(context.Background())
	if r, _, _ := e.alarms.counts(key); r != 1 {
		t.Fatalf("setup: %v", e.alarms.keys())
	}
	e.m.alarmEvery = 2 * time.Millisecond
	ctx := e.startLoop(t)
	t.Cleanup(func() { close(stop) }) // runs before the loop is stopped
	block.Store(true)
	run := func(fail bool) (raised, resolved int) {
		t.Helper()
		if fail {
			e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
		}
		e.clock.Advance(time.Minute)
		done := make(chan error, 1)
		go func() { _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects"}); done <- err }()
		<-entered
		ticks := func() {
			t.Helper()
			_, _, s0 := e.alarms.counts(key)
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
				if _, _, s := e.alarms.counts(key); s >= s0+3 {
					return
				}
				if time.Now().After(deadline) {
					t.Fatal("the alarm ticker did not run")
				}
			}
		}
		ticks()
		if r, res, _ := e.alarms.counts(key); r != 1 || res != 0 {
			t.Fatalf("during the run: raised %d, resolved %d", r, res)
		}
		unblock <- struct{}{}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		ticks() // the run's own sync may come just after its answer
		raised, resolved, _ = e.alarms.counts(key)
		return raised, resolved
	}
	if r, res := run(true); r != 1 || res != 0 {
		t.Fatalf("failed again: raised %d, resolved %d", r, res)
	}
	if st := e.status(t); st.State != StateConfigError {
		t.Fatalf("%+v", st)
	}
	if r, res := run(false); r != 1 || res != 1 {
		t.Fatalf("succeeded: raised %d, resolved %d", r, res)
	}
}

// A manual run stopped with the daemon keeps the state it reset only for
// itself (re-review N1).
func TestInterruptedManualRunKeepsConfigError(t *testing.T) {
	e := newMgrEnv(t)
	e.setup(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "wrong"})
	e.m.Tick(context.Background())
	release := e.fake.Hold()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	e.clock.Advance(time.Minute)
	r := runReq{poolID: pid, done: make(chan runReply, 1)}
	e.m.manual(ctx, r)
	if rep := <-r.done; rep.err != nil {
		t.Fatal(rep.err)
	}
	if st := e.status(t); st.State != StateConfigError || !st.InRun {
		t.Fatalf("%+v", st)
	}
	if k := e.alarms.keys(); len(k) != 1 || !strings.HasSuffix(k[0], ":config") {
		t.Fatalf("%v", k)
	}
}

func TestRunningFor(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0: "less than a minute", -time.Minute: "less than a minute", 59 * time.Second: "less than a minute",
		time.Minute: "1 min", 89 * time.Second: "1 min", 90 * time.Second: "2 min", 59 * time.Minute: "59 min",
		59*time.Minute + 31*time.Second: "1 h 0 min", 3 * time.Hour: "3 h 0 min", 26*time.Hour + 5*time.Minute: "26 h 5 min",
	} {
		if got := runningFor(d); got != want {
			t.Errorf("%v: %q, want %q", d, got, want)
		}
	}
}
