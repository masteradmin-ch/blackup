package backup

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// pausable is newMgrEnv with a pause switch, set up for backups.
func pausable(t *testing.T) (*mgrEnv, *atomic.Bool) {
	t.Helper()
	e, paused := newMgrEnv(t), &atomic.Bool{}
	e.deps.Paused = paused.Load
	e.m = e.newManager(t)
	e.setup(t)
	return e, paused
}

func (e *mgrEnv) view(t *testing.T) model.BackupStatusView {
	t.Helper()
	vs, err := e.m.BackupStatus(context.Background(), "projects")
	if err != nil || len(vs) != 1 {
		t.Fatalf("%+v %v", vs, err)
	}
	return vs[0]
}

func TestBackupWaitsWhilePaused(t *testing.T) {
	ctx := context.Background()
	e, paused := pausable(t)
	paused.Store(true)
	for _, complete := range []bool{true, false} {
		e.pools.set(0, func(p *model.BackupPool) { p.Complete = complete })
		e.m.Tick(ctx)
		e.clock.Advance(48 * time.Hour) // over the upper bound and alarm_after
		e.m.Tick(ctx)
		if v := e.view(t); e.runCount(t) != 0 || v.State != model.BackupPending || v.Reason != "syncing is paused" || v.Next != nil || v.OnChange {
			t.Fatalf("complete %v: %d runs, %+v", complete, e.runCount(t), v)
		}
	}
	if k := e.alarms.keys(); len(k) != 0 {
		t.Fatalf("alarms from waiting: %v", k)
	}
	refused := func(err error) {
		t.Helper()
		if model.CodeOf(err) != model.CodePaused || model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "resume") {
			t.Fatalf("%v", err)
		}
	}
	for _, noWait := range []bool{false, true} {
		_, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects", NoWait: noWait})
		refused(err)
	}
	// one queued before the pause, served after it began
	done := make(chan runReply, 1)
	e.m.manual(ctx, runReq{poolID: pid, done: done})
	refused((<-done).err)
	if st := e.status(t); e.runCount(t) != 0 || st.InRun {
		t.Fatalf("%+v", st)
	}
	// enabling and reindexing make no archive, so they work
	if _, err := e.m.BackupReindex(ctx, "projects"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.BackupEnable(ctx, "projects"); err != nil {
		t.Fatal(err)
	}

	paused.Store(false)
	e.pools.set(0, func(p *model.BackupPool) { p.Complete = true })
	e.m.Tick(ctx)
	if v := e.view(t); e.runCount(t) != 1 || v.State != model.BackupOK {
		t.Fatalf("after resume: %d runs, %+v", e.runCount(t), v)
	}
	// nothing is due: the pause changes nothing about that
	paused.Store(true)
	if v := e.view(t); v.State != model.BackupOK || v.Reason == "syncing is paused" {
		t.Fatalf("not due: %+v", v)
	}
}

func TestBackupUnderWayFinishesDuringPause(t *testing.T) {
	e, paused := pausable(t)
	release := e.fake.Hold()
	done := make(chan struct{})
	go func() { e.m.Tick(context.Background()); close(done) }()
	for !slices.ContainsFunc(e.fake.Calls(), func(c string) bool { return strings.HasPrefix(c, "create ") }) {
		time.Sleep(time.Millisecond)
	}
	paused.Store(true)
	if v := e.view(t); v.State != model.BackupRunning {
		t.Fatalf("%+v", v)
	}
	release()
	<-done
	if st := e.status(t); st.State != StateOK || e.runCount(t) != 1 {
		t.Fatalf("%+v, %d runs", st, e.runCount(t))
	}
}

// failingEnv has one failed run behind it, a pause switch and the end of the
// last pause; alarm_after is an hour.
func failingEnv(t *testing.T) (e *mgrEnv, paused *atomic.Bool, resumed *time.Time, key string) {
	t.Helper()
	e, paused, resumed = newMgrEnv(t), &atomic.Bool{}, &time.Time{}
	e.deps.Paused = paused.Load
	e.deps.ResumedAt = func() time.Time { return *resumed }
	e.deps.AlarmActive = func(key string) bool { return slices.Contains(e.alarms.keys(), key) }
	e.m = e.newManager(t)
	e.setup(t)
	e.fake.FailNext("create", context.DeadlineExceeded)
	e.m.Tick(context.Background())
	return e, paused, resumed, "backup:" + pid + ":failing"
}

// after lets time pass and re-evaluates the alarms, without a retry.
func (e *mgrEnv) after(d time.Duration) {
	e.clock.Advance(d)
	e.m.syncAlarms()
}

func (e *mgrEnv) wantAlarm(t *testing.T, key string, raised, resolved int) {
	t.Helper()
	if r, s, _ := e.alarms.counts(key); r != raised || s != resolved {
		t.Fatalf("raised %d, resolved %d, want %d, %d", r, s, raised, resolved)
	}
}

func TestBackupNoNewFailingAlarmFromThePause(t *testing.T) {
	e, paused, resumed, key := failingEnv(t)
	paused.Store(true)
	e.after(48 * time.Hour)
	e.wantAlarm(t, key, 0, 0)
	if v := e.view(t); v.State != model.BackupFailing || v.Reason != "syncing is paused" {
		t.Fatalf("%+v", v)
	}
	paused.Store(false)
	*resumed = e.clock.Now()
	e.after(0)
	e.after(time.Hour - time.Second) // the retry has its chance
	e.wantAlarm(t, key, 0, 0)
	e.after(time.Second)
	e.wantAlarm(t, key, 1, 0)
}

func TestBackupRetryAfterResumeSucceeds(t *testing.T) {
	e, paused, resumed, key := failingEnv(t)
	paused.Store(true)
	e.after(48 * time.Hour)
	paused.Store(false)
	*resumed = e.clock.Now()
	e.m.Tick(context.Background())
	e.after(2 * time.Hour)
	if st := e.status(t); st.State != StateOK {
		t.Fatalf("%+v", st)
	}
	e.wantAlarm(t, key, 0, 0)
}

func TestBackupActiveFailingAlarmStaysThroughAPause(t *testing.T) {
	e, paused, resumed, key := failingEnv(t)
	e.after(time.Hour)
	e.wantAlarm(t, key, 1, 0)
	paused.Store(true)
	e.after(2 * time.Hour)
	e.m = e.newManager(t) // also after a restart
	e.after(time.Minute)
	e.wantAlarm(t, key, 1, 0)
	paused.Store(false)
	*resumed = e.clock.Now()
	e.after(0)
	e.after(30 * time.Minute)
	e.wantAlarm(t, key, 1, 0)
	e.m.Tick(context.Background()) // the retry succeeds
	e.wantAlarm(t, key, 1, 1)
}

func TestBackupFailingAlarmResumedInTheFuture(t *testing.T) {
	e, _, resumed, key := failingEnv(t)
	*resumed = e.clock.Now().Add(24 * time.Hour)
	e.after(time.Hour)
	e.wantAlarm(t, key, 1, 0)
}

func TestBackupOtherAlarmsGoOnWhilePaused(t *testing.T) {
	e, paused := pausable(t)
	paused.Store(true)
	p, err := e.m.status.path(pid)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.m.Tick(context.Background())
	if k := e.alarms.keys(); len(k) != 1 || k[0] != "backup:"+pid+":status" {
		t.Fatalf("%v", k)
	}
}

func TestBackupOverdueAfterResumeWaits(t *testing.T) {
	ctx := context.Background()
	e := newMgrEnv(t)
	var resumed time.Time
	e.deps.ResumedAt = func() time.Time { return resumed }
	e.m = e.newManager(t)
	e.setup(t)
	e.clock.Advance(48 * time.Hour)
	resumed = e.clock.Now()
	e.pools.set(0, func(p *model.BackupPool) { p.Complete = false })
	e.m.Tick(ctx)
	if v := e.view(t); e.runCount(t) != 0 || v.Next == nil || !v.Next.Equal(resumed.Add(6*time.Hour)) {
		t.Fatalf("%d runs, %+v", e.runCount(t), v)
	}
}

func TestBackupSuspiciousWaitsWhilePaused(t *testing.T) {
	e, paused := pausable(t)
	if _, err := e.m.updateStatus(pid, func(st *Status) bool {
		st.State, st.Suspicious, st.NextAttempt = StateSuspicious, "the pool is empty", e.clock.Now().Add(time.Hour)
		return true
	}); err != nil {
		t.Fatal(err)
	}
	paused.Store(true)
	if v := e.view(t); v.State != model.BackupSuspicious || v.Reason != "syncing is paused" || v.Next != nil {
		t.Fatalf("%+v", v)
	}
}

// Nobody waits for a --no-wait run, so the log says why it did not happen.
func TestBackupNoWaitRunDroppedByPauseIsLogged(t *testing.T) {
	e, paused := pausable(t)
	var log bytes.Buffer
	e.m.d.Log = slog.New(slog.NewTextHandler(&log, nil))
	paused.Store(true)
	e.m.manual(context.Background(), runReq{poolID: pid})
	if s := log.String(); !strings.Contains(s, "level=WARN") || !strings.Contains(s, "syncing is paused") {
		t.Fatalf("%q", s)
	}
}

// While Syncthing is not back after a pause a manual run is refused as well,
// with the reason; also one that waited in the queue.
func TestBackupRunWaitsForSyncthing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	e := newMgrEnv(t)
	var stopped error
	e.deps.Ready = func() error { return stopped }
	e.m = e.newManager(t)
	e.setup(t)
	stopped = model.ErrSyncthingStarting
	for _, noWait := range []bool{false, true} {
		if _, err := e.m.BackupRun(ctx, model.BackupRunRequest{Pool: "projects", NoWait: noWait}); model.CodeOf(err) != model.CodeSyncthingNotReady {
			t.Fatalf("%v", err)
		}
	}
	done := make(chan runReply, 1)
	e.m.manual(ctx, runReq{poolID: pid, done: done})
	if err := (<-done).err; model.CodeOf(err) != model.CodeSyncthingNotReady || e.runCount(t) != 0 {
		t.Fatalf("%v", err)
	}
	stopped = nil
	e.m.manual(ctx, runReq{poolID: pid, done: done})
	if r := <-done; r.err != nil || e.runCount(t) != 1 {
		t.Fatalf("%+v", r)
	}
}
