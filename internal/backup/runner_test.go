package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/borg/borgfake"
)

const testRepo = "/target/abcd2345abcd2345"

type runEnv struct {
	clock *testClock
	fake  *borgfake.Fake
	r     *Runner
	dir   string
	job   Job
}

func newRunEnv(t *testing.T) *runEnv {
	t.Helper()
	c := newTestClock()
	f := borgfake.New(c.Now)
	f.Init(context.Background(), testRepo)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a.txt": "A", "b.txt": "B", "c/d.txt": "D", "c/e.txt": "E"})
	index := &Index{Dir: t.TempDir()}
	return &runEnv{clock: c, fake: f, dir: dir,
		r:   &Runner{Borg: f, Index: index, Catalogues: NewCatalogues(t.TempDir(), index, quietLog()), Now: c.Now, Log: quietLog()},
		job: Job{PoolID: "abcd2345abcd2345", PoolName: "projects", Dir: dir, Repo: testRepo, Settings: DefaultSettings}}
}

func (e *runEnv) run(prev Status) (Status, RunEntry) {
	return e.r.Run(context.Background(), e.job, prev)
}

func ops(f *borgfake.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		out = append(out, strings.Fields(c)[0])
	}
	return out
}

func count(f *borgfake.Fake, op string) int {
	n := 0
	for _, o := range ops(f) {
		if o == op {
			n++
		}
	}
	return n
}

// emptyDir removes the data files of the test tree and leaves only what
// Syncthing itself puts into a pool folder.
func (e *runEnv) emptyDir(t *testing.T) {
	t.Helper()
	for _, p := range []string{"a.txt", "b.txt", "c"} {
		if err := os.RemoveAll(filepath.Join(e.dir, p)); err != nil {
			t.Fatal(err)
		}
	}
	writeTree(t, e.dir, map[string]string{
		".stversions/a~20261009-110000.txt": "old",
		".stfolder/x":                       "",
		".stignore":                         "#include .stglobalignore",
		"sub/.syncthing.f.txt.tmp":          "half",
		"~syncthing~g.tmp":                  "half",
	})
}

func TestRunSuccessWritesIndexAndStatus(t *testing.T) {
	e := newRunEnv(t)
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", EnabledAt: e.clock.Now()})
	if st.State != StateOK || st.LastFiles != 4 || st.Archives != 1 || st.LastArchive != "projects-2026-10-09T12:00:00Z" ||
		!st.LastSuccess.Equal(e.clock.Now()) || st.InRun || st.DedupBytes == 0 || st.IndexStale {
		t.Fatalf("%+v", st)
	}
	if entry.Result != ResultOK || entry.Files != 4 || entry.Archive != st.LastArchive {
		t.Fatalf("%+v", entry)
	}
	as, _ := e.r.Index.Archives("abcd2345abcd2345")
	if len(as) != 1 || as[0].Name != st.LastArchive {
		t.Fatalf("index %+v", as)
	}
	if got := ops(e.fake); !slices.Equal(got, []string{"init", "create", "items", "prune", "compact", "archives", "info"}) {
		t.Fatalf("calls %v", got)
	}
}

func TestRunEmptyFolderIsSuspicious(t *testing.T) {
	e := newRunEnv(t)
	e.emptyDir(t) // only .stfolder, .stversions, .stignore and temp files are left
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 4})
	if st.State != StateSuspicious || !strings.Contains(st.Suspicious, "pool folder is empty") ||
		!strings.Contains(st.Suspicious, "blackup backup run projects --accept-shrink") || entry.Result != ResultSuspicious {
		t.Fatalf("%+v %+v", st, entry)
	}
	if slices.Contains(ops(e.fake), "create") {
		t.Fatal("must not create an archive of an empty folder")
	}
	os.RemoveAll(e.dir)
	st, _ = e.run(Status{PoolID: "abcd2345abcd2345", LastFiles: 4})
	if st.State != StateSuspicious || !strings.Contains(st.Suspicious, "does not exist") || strings.Contains(st.Suspicious, "--accept-shrink") {
		t.Fatalf("missing folder: %+v", st)
	}
}

// The empty guard creates no archive, so LastSuccess does not move and
// Decide would start another run every tick. NextAttempt makes it wait.
func TestRunEmptyGuardSetsARecheckTime(t *testing.T) {
	e := newRunEnv(t)
	e.emptyDir(t)
	lastOK := e.clock.Now().Add(-3 * time.Hour)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 4, LastSuccess: lastOK})
	if !st.NextAttempt.Equal(e.clock.Now().Add(time.Hour)) || !st.LastSuccess.Equal(lastOK) {
		t.Fatalf("%+v", st)
	}
	d := Decide(Input{Now: e.clock.Now().Add(10 * time.Minute), Enabled: true, Member: true, Complete: true,
		LastChange: e.clock.Now().Add(-time.Hour), Status: st, Settings: DefaultSettings})
	if d.Action != ActWait || !d.Next.Equal(st.NextAttempt) || d.State != StateSuspicious {
		t.Fatalf("%+v", d)
	}
	d = Decide(Input{Now: st.NextAttempt, Enabled: true, Member: true, Complete: true,
		LastChange: e.clock.Now().Add(-time.Hour), Status: st, Settings: DefaultSettings})
	if d.Action != ActRun {
		t.Fatalf("%+v", d)
	}
}

func TestRunShrinkSuspiciousNeedsNoWait(t *testing.T) {
	e := newRunEnv(t)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateFailing, Failures: 3, FailingSince: e.clock.Now().Add(-time.Hour),
		NextAttempt: e.clock.Now(), LastError: "x", LastFiles: 10})
	if st.State != StateSuspicious || !st.NextAttempt.IsZero() || st.Failures != 0 || !st.FailingSince.IsZero() || st.LastError != "" {
		t.Fatalf("%+v", st)
	}
}

// A SUSPICIOUS result from the empty guard drops the failure fields of an
// earlier FAILING state, and a FAILING result drops a stale suspicion text,
// so that only one of the two alarms is raised.
func TestRunEmptyGuardClearsFailureFields(t *testing.T) {
	e := newRunEnv(t)
	e.emptyDir(t)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateFailing, Failures: 3, FailingSince: e.clock.Now().Add(-time.Hour), LastError: "x", LastFiles: 4})
	if st.State != StateSuspicious || st.Failures != 0 || !st.FailingSince.IsZero() || st.LastError != "" {
		t.Fatalf("%+v", st)
	}
}

func TestRunFailureKeepsTheTextOfAnActiveShrinkHold(t *testing.T) {
	e := newRunEnv(t)
	text := "the pool shrank from 10 to 4 files (below 50%); old archives are kept until you run: blackup backup run projects --accept-shrink"
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "boom"})
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateSuspicious, ShrinkHold: true, Suspicious: text, LastFiles: 4})
	if st.State != StateFailing || !st.ShrinkHold || st.Suspicious != text {
		t.Fatalf("%+v", st)
	}
	// If the empty guard had overwritten the text, the hold's text returns.
	e.clock.Advance(time.Minute)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "boom"})
	st, _ = e.run(Status{PoolID: "abcd2345abcd2345", State: StateSuspicious, ShrinkHold: true, Suspicious: "pool folder is empty", LastFiles: 4})
	if !st.ShrinkHold || !strings.Contains(st.Suspicious, "shrank") || !strings.Contains(st.Suspicious, "--accept-shrink") {
		t.Fatalf("%+v", st)
	}
	// And the hold still wins once a run succeeds.
	e.clock.Advance(time.Minute)
	st, _ = e.run(st)
	if st.State != StateSuspicious || !st.ShrinkHold {
		t.Fatalf("%+v", st)
	}
}

func TestRunFailureClearsAStaleSuspicion(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "boom"})
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateSuspicious, Suspicious: "pool folder is missing or empty", LastFiles: 4})
	if st.State != StateFailing || st.Suspicious != "" {
		t.Fatalf("%+v", st)
	}
}

func TestRunAcceptShrinkConfirmsEmptiedPool(t *testing.T) {
	e := newRunEnv(t)
	e.emptyDir(t)
	e.job.AcceptShrink = true
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", State: StateSuspicious, LastFiles: 4, Suspicious: "old text", ShrinkHold: true})
	if st.State != StateOK || st.LastFiles != 0 || st.ShrinkHold || st.Suspicious != "" || entry.Result != ResultOK {
		t.Fatalf("%+v %+v", st, entry)
	}
	if !slices.Contains(ops(e.fake), "create") {
		t.Fatal("an accepted empty pool must be backed up")
	}
}

func TestRunAcceptShrinkDoesNotCoverAMissingFolder(t *testing.T) {
	e := newRunEnv(t)
	os.RemoveAll(e.dir)
	e.job.AcceptShrink = true
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 4})
	if st.State != StateSuspicious || entry.Result != ResultSuspicious || slices.Contains(ops(e.fake), "create") {
		t.Fatalf("%+v %+v %v", st, entry, ops(e.fake))
	}
}

func TestRunEmptyFirstBackupIsFine(t *testing.T) {
	e := newRunEnv(t)
	e.job.Dir = t.TempDir()
	if st, _ := e.run(Status{PoolID: "abcd2345abcd2345"}); st.State != StateOK || st.LastFiles != 0 {
		t.Fatalf("%+v", st)
	}
}

func TestRunShrinkHoldsPruneUntilAccepted(t *testing.T) {
	e := newRunEnv(t)
	prev := Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 10, LastSuccess: e.clock.Now().Add(-time.Hour)}
	st, entry := e.run(prev)
	if st.State != StateSuspicious || !st.ShrinkHold || !strings.Contains(st.Suspicious, "from 10 to 4 files") || entry.Result != ResultSuspicious {
		t.Fatalf("%+v %+v", st, entry)
	}
	if got := ops(e.fake); slices.Contains(got, "prune") || slices.Contains(got, "compact") || !slices.Contains(got, "create") {
		t.Fatalf("calls %v", got)
	}
	e.clock.Advance(time.Minute)
	st2, _ := e.run(st)
	if !st2.ShrinkHold || st2.State != StateSuspicious {
		t.Fatalf("hold must persist: %+v", st2)
	}
	e.job.AcceptShrink = true
	e.clock.Advance(time.Minute)
	st3, entry3 := e.run(st2)
	if st3.ShrinkHold || st3.State != StateOK || entry3.Result != ResultOK || !slices.Contains(ops(e.fake), "prune") {
		t.Fatalf("%+v %+v", st3, entry3)
	}
}

func TestRunShrinkGuardOffAllowsAnyShrink(t *testing.T) {
	e := newRunEnv(t)
	e.job.Settings.ShrinkGuardPct = 0
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", LastFiles: 1000})
	if st.State != StateOK || st.ShrinkHold {
		t.Fatalf("%+v", st)
	}
}

func TestRunFailureBackoff(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "ConnectionClosed", Msg: "Connection closed by remote host"})
	start := e.clock.Now()
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 4})
	if st.State != StateFailing || st.Failures != 1 || !st.FailingSince.Equal(start) || !st.NextAttempt.Equal(start.Add(5*time.Minute)) ||
		!strings.Contains(st.LastError, "Connection closed") || entry.Result != ResultFailed {
		t.Fatalf("%+v %+v", st, entry)
	}
	e.clock.Advance(5 * time.Minute)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, Msg: "again"})
	st2, _ := e.run(st)
	if st2.Failures != 2 || !st2.FailingSince.Equal(start) || !st2.NextAttempt.Equal(e.clock.Now().Add(15*time.Minute)) {
		t.Fatalf("%+v", st2)
	}
	st3, _ := e.run(st2)
	if st3.State != StateOK || st3.Failures != 0 || !st3.FailingSince.IsZero() || st3.LastError != "" {
		t.Fatalf("recovered: %+v", st3)
	}
}

func TestRunConfigError(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "PassphraseWrong", Msg: "passphrase is incorrect"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateConfigError || entry.Result != ResultConfigError || !strings.Contains(st.LastError, "incorrect") || !st.NextAttempt.IsZero() {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunInterruptedIsNotAFailure(t *testing.T) {
	e := newRunEnv(t)
	release := e.fake.Hold()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	prev := Status{PoolID: "abcd2345abcd2345", State: StateOK, LastFiles: 4, Failures: 0}
	st, entry := e.r.Run(ctx, e.job, prev)
	// InRun stays: borg may have been SIGKILLed before it released its
	// lock, so the next run breaks it (final review minor 1)
	if entry.Result != ResultInterrupted || st.State != StateOK || st.Failures != 0 || !st.NextAttempt.IsZero() || !st.InRun {
		t.Fatalf("%+v %+v", st, entry)
	}
	if !st.LastRun.Equal(e.clock.Now()) || st.LastError != "" || !st.FailingSince.IsZero() {
		t.Fatalf("%+v", st)
	}
}

func TestRunInterruptedKeepsAFailingStateAsItWas(t *testing.T) {
	e := newRunEnv(t)
	release := e.fake.Hold()
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	next := e.clock.Now().Add(-time.Minute)
	prev := Status{PoolID: "abcd2345abcd2345", State: StateFailing, Failures: 2, NextAttempt: next, LastError: "x", FailingSince: next, InRun: true, RunStarted: next}
	st, entry := e.r.Run(ctx, e.job, prev)
	if entry.Result != ResultInterrupted || st.State != StateFailing || st.Failures != 2 || !st.NextAttempt.Equal(next) || !st.InRun || !st.RunStarted.Equal(e.clock.Now()) {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunCreateTimeoutIsFailure(t *testing.T) {
	e := newRunEnv(t)
	release := e.fake.Hold()
	defer release()
	e.r.CreateTimeout = 30 * time.Millisecond
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK})
	if st.State != StateFailing || !strings.Contains(st.LastError, "create timed out after 30ms") || entry.Result != ResultFailed || st.Failures != 1 {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunBreaksLockOnlyAfterUnfinishedRun(t *testing.T) {
	e := newRunEnv(t)
	e.fake.LockStale(testRepo)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK})
	if st.State != StateFailing || slices.Contains(ops(e.fake), "break-lock") {
		t.Fatalf("a foreign lock must not be broken: %+v %v", st, ops(e.fake))
	}
	st, _ = e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, InRun: true})
	if st.State != StateOK || !slices.Contains(ops(e.fake), "break-lock") {
		t.Fatalf("%+v %v", st, ops(e.fake))
	}
	if st.Failures != 0 || !st.NextAttempt.IsZero() {
		t.Fatalf("the crash recovery must not cost a backoff: %+v", st)
	}
}

// Spike P11: after a crash the first borg call can still fail with
// LockTimeout while borg clears the dead lock. The runner resolves that
// right away (once), not after the backoff.
func TestRunRetriesOnceOnLockTimeoutAfterUnfinishedRun(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "LockTimeout", Msg: "Failed to create/acquire the lock"})
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateOK, InRun: true})
	if st.State != StateOK || st.Failures != 0 || count(e.fake, "create") != 2 || count(e.fake, "break-lock") != 2 {
		t.Fatalf("%+v %v", st, ops(e.fake))
	}
	// Without the InRun marker the lock is not ours: no retry, a failure.
	e2 := newRunEnv(t)
	e2.fake.FailNext("create", &borg.Error{Op: "create", RC: 2, MsgID: "LockTimeout", Msg: "Failed to create/acquire the lock"})
	st2, _ := e2.run(Status{PoolID: "abcd2345abcd2345", State: StateOK})
	if st2.State != StateFailing || count(e2.fake, "create") != 1 || count(e2.fake, "break-lock") != 0 {
		t.Fatalf("%+v %v", st2, ops(e2.fake))
	}
}

func TestRunCompactAtMostWeekly(t *testing.T) {
	e := newRunEnv(t)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345"})
	e.clock.Advance(24 * time.Hour)
	st, _ = e.run(st)
	if n := count(e.fake, "compact"); n != 1 {
		t.Fatalf("compact ran %d times within a week", n)
	}
	e.clock.Advance(7 * 24 * time.Hour)
	e.run(st)
	if n := count(e.fake, "compact"); n != 2 {
		t.Fatalf("compact after a week: %d", n)
	}
}

func TestRunPruneRemovesIndexEntries(t *testing.T) {
	e := newRunEnv(t)
	e.job.Settings = Settings{QuietS: 0, MaxIntervalS: 60, KeepDaily: 1}
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345"})
	first := st.LastArchive
	e.clock.Advance(time.Hour)
	st, entry := e.run(st)
	as, _ := e.r.Index.Archives("abcd2345abcd2345")
	if entry.Pruned != 1 || len(as) != 1 || as[0].Name == first || st.Archives != 1 {
		t.Fatalf("%+v %+v %+v", entry, as, st)
	}
}

func TestRunPartialIsRecorded(t *testing.T) {
	e := newRunEnv(t)
	e.job.Partial = true
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if !st.PartialSync || !entry.Partial {
		t.Fatalf("%+v %+v", st, entry)
	}
	e.job.Partial = false
	e.clock.Advance(time.Minute) // a new archive name
	if st, _ := e.run(st); st.PartialSync {
		t.Fatal("partial flag must clear on a complete run")
	}
}

func TestRunPruneFailureIsOnlyAWarning(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("prune", &borg.Error{Op: "prune", RC: 2, Msg: "boom"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || st.Failures != 0 || !strings.HasPrefix(st.LastWarning, "prune failed: ") ||
		entry.Result != ResultWarning || !st.LastSuccess.Equal(e.clock.Now()) {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunCompactFailureIsOnlyAWarningAndRetriedNextRun(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("compact", &borg.Error{Op: "compact", RC: 2, Msg: "boom"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || !strings.HasPrefix(st.LastWarning, "compact failed: ") || entry.Result != ResultWarning || !st.LastCompact.IsZero() {
		t.Fatalf("%+v %+v", st, entry)
	}
	e.clock.Advance(time.Minute)
	st, entry = e.run(st)
	if st.LastWarning != "" || entry.Result != ResultOK || st.LastCompact.IsZero() {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunCreateWarningsBecomeAWarningResult(t *testing.T) {
	e := newRunEnv(t)
	if os.Geteuid() == 0 {
		t.Skip("root can read everything")
	}
	if err := os.Mkdir(filepath.Join(e.dir, "locked"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(e.dir, "locked"), 0o755) })
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || st.LastWarning == "" || entry.Result != ResultWarning || st.Failures != 0 {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunItemsFailureMarksTheIndexStaleWithoutFailing(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("items", &borg.Error{Op: "list", RC: 2, Msg: "boom"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || !st.IndexStale || entry.Result != ResultOK || st.Failures != 0 {
		t.Fatalf("%+v %+v", st, entry)
	}
}

// itemsStopper stops the daemon while the new archive is being listed.
type itemsStopper struct {
	*borgfake.Fake
	cancel context.CancelFunc
}

func (b *itemsStopper) Items(context.Context, string, string) ([]borg.Item, error) {
	b.cancel()
	return nil, borg.ErrInterrupted
}

// createFails makes the archive and then reports an error, as when the
// connection breaks at the end or the time is up.
type createFails struct {
	*borgfake.Fake
	then func() error
}

func (b createFails) Create(ctx context.Context, repo, name, dir string) (borg.CreateResult, error) {
	if _, err := b.Fake.Create(ctx, repo, name, dir); err != nil {
		return borg.CreateResult{}, err
	}
	return borg.CreateResult{}, b.then()
}

// The new archive has no list and the repository could not be asked either:
// the catalogue must not pass for complete, also not after a restart.
func TestRunWithoutListLeavesTheCatalogueIncomplete(t *testing.T) {
	boom := &borg.Error{Op: "list", RC: 2, Msg: "boom"}
	for name, run := range map[string]func(e *runEnv, st Status){
		"stopped during items": func(e *runEnv, st Status) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.r.Borg = &itemsStopper{Fake: e.fake, cancel: cancel}
			e.r.Run(ctx, e.job, st)
			e.r.Borg = e.fake
		},
		"items and archives fail": func(e *runEnv, st Status) {
			e.fake.FailNext("items", boom)
			e.fake.FailNext("archives", boom)
			e.run(st)
		},
		"index write and archives fail": func(e *runEnv, st Status) {
			good := e.r.Index
			e.r.Index = &Index{Dir: "/dev/null"}
			e.fake.FailNext("archives", boom)
			e.run(st)
			e.r.Index = good
		},
		"create fails after making the archive": func(e *runEnv, st Status) {
			e.r.Borg = createFails{e.fake, func() error { return boom }}
			e.run(st)
			e.r.Borg = e.fake
		},
		"stopped during create": func(e *runEnv, st Status) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.r.Borg = createFails{e.fake, func() error { cancel(); return borg.ErrInterrupted }}
			e.r.Run(ctx, e.job, st)
			e.r.Borg = e.fake
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newRunEnv(t)
			incomplete := func(want bool) {
				t.Helper()
				if c, err := e.r.Catalogues.Get(pid); err != nil || c.Incomplete != want {
					t.Fatalf("%+v %v, want incomplete %v", c, err, want)
				}
			}
			st, _ := e.run(Status{PoolID: pid})
			incomplete(false)
			e.clock.Advance(time.Hour)
			run(e, st)
			if n := len(e.fake.Names(testRepo)); n != 2 {
				t.Fatalf("%d archives, want 2", n)
			}
			incomplete(true)
			e.r.Catalogues = NewCatalogues(e.r.Catalogues.dir, e.r.Index, quietLog())
			incomplete(true)
			e.clock.Advance(time.Hour)
			e.run(st)
			incomplete(false)
		})
	}
}

func TestRunIndexWriteFailureMarksTheIndexStale(t *testing.T) {
	e := newRunEnv(t)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	e.r.Index = &Index{Dir: blocker} // not a directory: nothing can be written below it
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || !st.IndexStale || entry.Result != ResultOK {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunArchiveMissingFromIndexMarksTheIndexStale(t *testing.T) {
	e := newRunEnv(t)
	// An archive that exists in the repository but was never indexed.
	e.fake.Create(context.Background(), testRepo, "projects-2026-10-08T12:00:00Z", e.dir)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345"})
	if !st.IndexStale || st.Archives != 2 {
		t.Fatalf("%+v", st)
	}
}

func TestRunCountFailuresAreOnlyWarnings(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("archives", &borg.Error{Op: "list", RC: 2, Msg: "boom"})
	e.fake.FailNext("info", &borg.Error{Op: "info", RC: 2, Msg: "boom"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || entry.Result != ResultWarning || !strings.Contains(st.LastWarning, "cannot count archives") {
		t.Fatalf("%+v %+v", st, entry)
	}
}

// cancelingBorg cancels the run's context when prune starts, like a daemon
// stop in the middle of the housekeeping after a finished create.
type cancelingBorg struct {
	*borgfake.Fake
	cancel context.CancelFunc
}

func (c *cancelingBorg) Prune(ctx context.Context, repo string, r borg.Retention) (borg.PruneResult, error) {
	c.cancel()
	return borg.PruneResult{}, borg.ErrInterrupted
}

func TestRunStopDuringPruneKeepsTheFinishedBackup(t *testing.T) {
	e := newRunEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.r.Borg = &cancelingBorg{Fake: e.fake, cancel: cancel}
	st, entry := e.r.Run(ctx, e.job, Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || st.Failures != 0 || st.LastWarning != "" || st.LastArchive == "" || entry.Result != ResultOK || st.InRun {
		t.Fatalf("%+v %+v", st, entry)
	}
	if slices.Contains(ops(e.fake), "compact") {
		t.Fatalf("no further borg calls after the stop: %v", ops(e.fake))
	}
}

func TestRunResetsTheRunMarkers(t *testing.T) {
	e := newRunEnv(t)
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345", State: StateRunning, InRun: true, RunStarted: e.clock.Now()})
	if st.InRun || !st.RunStarted.IsZero() || st.State != StateOK {
		t.Fatalf("%+v", st)
	}
}

func TestRunShrinkHoldTextIsRegeneratedAfterTheEmptyGuardOverwroteIt(t *testing.T) {
	e := newRunEnv(t)
	prev := Status{PoolID: "abcd2345abcd2345", State: StateSuspicious, ShrinkHold: true, LastFiles: 4,
		Suspicious: "pool folder is missing or empty, but the last archive had 4 files"}
	st, _ := e.run(prev)
	if !st.ShrinkHold || !strings.Contains(st.Suspicious, "shrank") || !strings.Contains(st.Suspicious, "--accept-shrink") {
		t.Fatalf("%+v", st)
	}
	// An intact shrink text is kept as it was.
	prev.Suspicious = "the pool shrank from 10 to 4 files (below 50%); old archives are kept until you run: blackup backup run projects --accept-shrink"
	e.clock.Advance(time.Minute)
	if st, _ := e.run(prev); st.Suspicious != prev.Suspicious {
		t.Fatalf("%+v", st)
	}
}

func TestRunStopDuringPruneMarksTheIndexStale(t *testing.T) {
	e := newRunEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.r.Borg = &cancelingBorg{Fake: e.fake, cancel: cancel}
	st, _ := e.r.Run(ctx, e.job, Status{PoolID: "abcd2345abcd2345"})
	if !st.IndexStale {
		t.Fatalf("borg may have deleted archives before the stop: %+v", st)
	}
}

func TestRunIndexedArchiveMissingFromTheRepositoryMarksTheIndexStale(t *testing.T) {
	e := newRunEnv(t)
	ghost := borg.Archive{Name: "projects-2026-10-08T12:00:00Z", Time: e.clock.Now().Add(-24 * time.Hour)}
	if err := e.r.Index.Write("abcd2345abcd2345", ghost, nil); err != nil {
		t.Fatal(err)
	}
	st, _ := e.run(Status{PoolID: "abcd2345abcd2345"})
	if !st.IndexStale {
		t.Fatalf("%+v", st)
	}
}

func TestRunRepoInfoFailureIsAWarning(t *testing.T) {
	e := newRunEnv(t)
	e.fake.FailNext("info", &borg.Error{Op: "info", RC: 2, Msg: "boom"})
	st, entry := e.run(Status{PoolID: "abcd2345abcd2345"})
	if st.State != StateOK || entry.Result != ResultWarning || !strings.Contains(st.LastWarning, "repository size") {
		t.Fatalf("%+v %+v", st, entry)
	}
}

func TestRunPoolFolderThatIsASymlinkCountsItsFiles(t *testing.T) {
	e := newRunEnv(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(e.dir, link); err != nil {
		t.Fatal(err)
	}
	if !hasFiles(link) {
		t.Fatal("a symlinked pool folder has files")
	}
}
