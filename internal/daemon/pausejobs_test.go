package daemon

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/store"
)

// restart runs the stopped daemon again on the same files.
func (d *testDaemon) restart(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel, d.exited = cancel, make(chan struct{})
	exited := d.exited
	go func() { d.err = Run(ctx, d.paths, quiet()); close(exited) }()
	t.Cleanup(func() {
		cancel()
		<-exited
	})
	waitFor(t, "the daemon", func() bool { _, err := d.c.Status(context.Background()); return err == nil })
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%s never came", what)
		}
	}
}

// What notifications and backups ask the pause and the alarm center reaches
// them in a running daemon.
func TestRunWiresThePause(t *testing.T) {
	d := startDaemon(t, func(paths config.Paths) {
		cfg, err := config.Load(paths.ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		cfg.NotifyTickS = 1
		if err := cfg.Save(paths.ConfigFile); err != nil {
			t.Fatal(err)
		}
	})
	bg := context.Background()
	d.setupPool(t, true)
	vs, err := d.c.BackupStatus(bg, "bk")
	if err != nil || len(vs) != 1 {
		t.Fatalf("%+v %v", vs, err)
	}
	id := vs[0].PoolID
	d.stop(t, borgStopTimeout)

	// Paused for more than a day, with a failing pool whose alarm is raised
	// and a "not seen" hint.
	now := time.Now()
	if err := backup.NewStatusStore(backup.Files{Dir: d.paths.BackupDir()}.StatusDir()).Save(backup.Status{PoolID: id, PoolName: "bk",
		State: backup.StateFailing, EnabledAt: now.Add(-90 * time.Hour), LastSuccess: now.Add(-30 * time.Hour),
		FailingSince: now.Add(-time.Minute), LastError: "no connection"}); err != nil {
		t.Fatal(err)
	}
	center, err := notify.OpenCenter(filepath.Join(d.paths.NotifyDir(), "alarms.jsonl"), time.Now, notify.NewOutbox(time.Now, quiet()), quiet())
	if err != nil {
		t.Fatal(err)
	}
	failing := "backup:" + id + ":failing"
	center.Sync("backup:", map[string]model.AlarmCondition{failing: {Severity: model.SeverityAlarm, Title: "failing", Text: "no connection", PoolID: id}})
	center.Sync("stale:", map[string]model.AlarmCondition{"stale:GONE": {Severity: model.SeverityHint, Title: "gone"}})
	since := now.Add(-25 * time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(d.paths.PauseFile(), []byte(`{"since":"`+since+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d.restart(t)

	alarm := func(key string) (a model.AlarmView) {
		t.Helper()
		as, err := d.c.NotifyHistory(bg, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range as {
			if x.Key == key {
				a = x
			}
		}
		return a
	}
	waitFor(t, "the pause alarm", func() bool { return alarm("pause:device").ID != "" }) // notify Pause
	// The status lists the active alarms, with LastCheck once their checker
	// has reported since the start; a resolved one leaves it.
	waitFor(t, "the backup check", func() bool {
		st, err := d.c.NotifyStatus(bg)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(st.Alarms, func(a model.AlarmView) bool { return a.Key == failing && a.LastCheck != nil }) {
			return true
		}
		if alarm(failing).Resolved != nil { // backup AlarmActive
			t.Fatal("the failing alarm was resolved by the pause")
		}
		return false
	})

	if _, err := d.c.Resume(bg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end of the pause alarm", func() bool { return alarm("pause:device").Resolved != nil })
	time.Sleep(2500 * time.Millisecond)                            // more checks
	if a := alarm("stale:GONE"); a.ID == "" || a.Resolved != nil { // notify ResumedAt
		t.Fatalf("hint right after the resume: %+v", a)
	}
	// backup ResumedAt: overdue without it, so the next run would be now
	quietS := 3600
	if _, err := d.c.BackupSet(bg, model.BackupSetRequest{Pool: "bk", Patch: model.BackupSettingsPatch{QuietS: &quietS}}); err != nil {
		t.Fatal(err)
	}
	vs, err = d.c.BackupStatus(bg, "bk")
	if err != nil || len(vs) != 1 || vs[0].Next == nil || vs[0].Next.Before(time.Now().Add(30*time.Minute)) {
		t.Fatalf("after resume: %+v %v", vs, err)
	}
	d.stop(t, borgStopTimeout)
}

// The pause reaches the backups of a running daemon; the update check goes on.
func TestRunPausedBackupsAndUpdateCheck(t *testing.T) {
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"tag_name":"v9.9.9"}`)
	}))
	defer releases.Close()
	t.Setenv("BLACKUP_UPDATE_URL", releases.URL)
	d := startDaemon(t, func(config.Paths) {})
	bg := context.Background()
	d.setupPool(t, true)
	if _, err := d.c.Pause(bg, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := d.c.BackupRun(bg, model.BackupRunRequest{Pool: "bk"}); model.CodeOf(err) != model.CodePaused {
		t.Fatalf("run: %v", err)
	}
	if _, err := d.c.Invite(bg, "bk"); model.CodeOf(err) != model.CodePaused {
		t.Fatalf("invite: %v", err)
	}
	if ps, err := d.c.ListPools(bg); err != nil || len(ps) != 1 || ps[0].State != "paused" {
		t.Fatalf("pools: %+v %v", ps, err)
	}
	if vs, err := d.c.BackupStatus(bg, "bk"); err != nil || len(vs) != 1 || vs[0].State != model.BackupPending || vs[0].Reason != "syncing is paused" {
		t.Fatalf("status: %+v %v", vs, err)
	}
	if v, err := d.c.UpdateCheck(bg); err != nil || v.Latest != "v9.9.9" {
		t.Fatalf("update check: %+v %v", v, err)
	}
	d.stop(t, borgStopTimeout)
}

// brokenSyncthing makes the daemon use Syncthing through a script that exits
// at once while the returned file exists.
func brokenSyncthing(t *testing.T, paths config.Paths) string {
	t.Helper()
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	real, err := exec.LookPath(cfg.SyncthingPath)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	broken, script := filepath.Join(dir, "broken"), filepath.Join(dir, "syncthing")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = serve ] && [ -e '"+broken+"' ] && exit 3\nexec '"+real+"' \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.SyncthingPath = script
	if err := cfg.Save(paths.ConfigFile); err != nil {
		t.Fatal(err)
	}
	return broken
}

// Syncthing does not start at the resume: a manual backup is refused with
// the reason, the notifications see it, and the ignores were written before.
func TestRunSyncthingNotBack(t *testing.T) {
	engineTimes(t, 500*time.Millisecond, 10*time.Second)
	deps := captureNotify(t)
	var broken string
	d := startDaemon(t, func(paths config.Paths) { broken = brokenSyncthing(t, paths) })
	nt, bg := deps(), context.Background()
	d.setupPool(t, true)
	ps, err := d.c.ListPools(bg)
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	ignore := filepath.Join(ps[0].Path, ".stignore")
	waitFor(t, "the folder", func() bool {
		_, err := os.Stat(ignore)
		_, merr := os.Stat(filepath.Join(ps[0].Path, ".stfolder"))
		return err == nil && merr == nil
	})
	if _, err := d.c.Pause(bg, nil); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(ignore)
	if err != nil {
		t.Fatal(err)
	}
	for f, content := range map[string]string{broken: "", ignore: "old\n"} {
		if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if v, err := d.c.Resume(bg); err != nil || v.Change != model.PauseFailed {
		t.Fatalf("%+v %v", v, err)
	}
	if got, err := os.ReadFile(ignore); err != nil || string(got) != string(want) {
		t.Fatalf("%q %v, want %q", got, err, want)
	}
	if v := nt.Pause(); v.Paused || v.Change != model.PauseFailed {
		t.Fatalf("%+v", v)
	}
	for _, noWait := range []bool{false, true} {
		if _, err := d.c.BackupRun(bg, model.BackupRunRequest{Pool: "bk", NoWait: noWait}); model.CodeOf(err) != model.CodeSyncthingNotReady {
			t.Fatalf("run: %v", err)
		}
	}
	if err := os.Remove(broken); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "syncthing", func() bool { return nt.Pause().Change == "" })
	d.stop(t, borgStopTimeout)
}

// The conflict copies are counted by walking every pool folder: once when
// the daemon starts paused, then not again before the resume.
func TestRunPausedCountsConflictsOnce(t *testing.T) {
	old := conflictMinInterval
	conflictMinInterval = 50 * time.Millisecond
	t.Cleanup(func() { conflictMinInterval = old })
	d := startDaemon(t, func(paths config.Paths) {
		cfg, err := config.Load(paths.ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ReconcileIntervalS = 1
		if err := cfg.Save(paths.ConfigFile); err != nil {
			t.Fatal(err)
		}
	})
	bg := context.Background()
	d.setupPool(t, false)
	ps, err := d.c.ListPools(bg)
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	conflict := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(ps[0].Path, name+".sync-conflict-20261228-120000-ABCDEFG.txt"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	conflict("a")
	d.stop(t, borgStopTimeout)
	writePause(t, d.paths, pausedSince(time.Hour))
	d.restart(t)
	count := func() int {
		t.Helper()
		ctx, cancel := context.WithCancel(bg)
		defer cancel()
		n, done := -1, errors.New("done")
		if err := d.c.Watch(ctx, func(ev model.WatchEvent) error {
			if ev.Summary.ConflictsPending {
				return nil
			}
			n = ev.Summary.ConflictFiles
			return done
		}); !errors.Is(err, done) {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("first count: %d", n)
	}
	conflict("b")
	time.Sleep(3500 * time.Millisecond) // a few ticks
	if n := count(); n != 1 {
		t.Fatalf("counted again while paused: %d", n)
	}
	if _, err := d.c.Resume(bg); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the count after the resume", func() bool { return count() == 2 })
	d.stop(t, borgStopTimeout)
}

// Something may have changed during the pause that nobody saw, so a backup
// is due afterwards as after a start of the daemon.
func TestRunPauseCountsAsChange(t *testing.T) {
	d := startDaemon(t, nil)
	bg := context.Background()
	d.setupPool(t, true)
	view := func() model.BackupStatusView {
		t.Helper()
		vs, err := d.c.BackupStatus(bg, "bk")
		if err != nil || len(vs) != 1 {
			t.Fatalf("%+v %v", vs, err)
		}
		return vs[0]
	}
	st := backup.Status{PoolID: view().PoolID, PoolName: "bk", State: backup.StateOK, EnabledAt: time.Now()}
	waitFor(t, "a pool without changes", func() bool {
		st.LastSuccess = time.Now()
		if err := backup.NewStatusStore(backup.Files{Dir: d.paths.BackupDir()}.StatusDir()).Save(st); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		return view().OnChange
	})
	if _, err := d.c.Pause(bg, nil); err != nil {
		t.Fatal(err)
	}
	if v := view(); !v.OnChange {
		t.Fatalf("paused: %+v", v)
	}
	if v, err := d.c.Resume(bg); err != nil || v.Change != "" {
		t.Fatalf("%+v %v", v, err)
	}
	if v := view(); v.OnChange || v.Next == nil {
		t.Fatalf("nothing due after the pause: %+v", v)
	}
	d.stop(t, borgStopTimeout)
}

// Leaving gives the others time to hear of it; a pause that ended just before
// the daemon started was none of that time.
func TestRunLeavingWaitsAfterAPause(t *testing.T) {
	d := startDaemon(t, nil)
	bg := context.Background()
	d.setupPool(t, false)
	d.stop(t, borgStopTimeout)
	st, err := store.Open(d.paths.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	p := st.Pools()[0]
	p.Status, p.LeftAt = store.StatusLeaving, time.Now().Add(-1000*time.Hour)
	if err := st.Put(p); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(d.paths.PoolsDir, p.ID)); err != nil { // nobody can be asked
		t.Fatal(err)
	}
	writePause(t, d.paths, `{"resumed_at":"`+time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)+`"}`)
	d.restart(t)
	time.Sleep(2 * time.Second) // the first tick
	if ps, err := d.c.ListPools(bg); err != nil || len(ps) != 1 {
		t.Fatalf("forgotten: %+v %v", ps, err)
	}
	d.stop(t, borgStopTimeout)
}

// Syncthing's first scan must already see the list as it is now: at a normal
// start, as after an update that writes it in another form, and after a pause
// that ran out while the daemon was off. A list that cannot be written does not
// stop the daemon.
func TestRunWritesIgnoresFirst(t *testing.T) {
	dir := t.TempDir()
	watched, seen := filepath.Join(dir, "watched"), filepath.Join(dir, "seen")
	d := startDaemon(t, func(paths config.Paths) {
		cfg, err := config.Load(paths.ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		real, err := exec.LookPath(cfg.SyncthingPath)
		if err != nil {
			t.Fatal(err)
		}
		// keeps the list as Syncthing finds it when it starts
		cfg.SyncthingPath = filepath.Join(dir, "syncthing")
		script := "#!/bin/sh\n[ \"$1\" = serve ] && [ -e '" + watched + "' ] && cat \"$(cat '" + watched + "')\" > '" + seen + "' 2>/dev/null\nexec '" + real + "' \"$@\"\n"
		if err := os.WriteFile(cfg.SyncthingPath, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := cfg.Save(paths.ConfigFile); err != nil {
			t.Fatal(err)
		}
	})
	bg := context.Background()
	d.setupPool(t, false)
	ps, err := d.c.ListPools(bg)
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	ignore := filepath.Join(ps[0].Path, ".stignore")
	waitFor(t, "the folder", func() bool {
		_, err := os.Stat(ignore)
		_, merr := os.Stat(filepath.Join(ps[0].Path, ".stfolder"))
		return err == nil && merr == nil
	})
	d.stop(t, borgStopTimeout)
	want, err := os.ReadFile(ignore)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(watched, []byte(ignore), 0o644); err != nil {
		t.Fatal(err)
	}
	firstSeen := func(when string) {
		t.Helper()
		if err := os.WriteFile(ignore, []byte("old\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		d.restart(t)
		waitFor(t, "syncthing", func() bool { s := mustStatus(t, d.c); return !s.Paused && s.Change == "" && s.Syncthing.Running })
		if got, err := os.ReadFile(seen); err != nil || string(got) != string(want) {
			t.Fatalf("%s: %q %v, want %q", when, got, err, want)
		}
		d.stop(t, borgStopTimeout)
		if err := os.Remove(seen); err != nil {
			t.Fatal(err)
		}
	}
	firstSeen("normal start")
	ended := func() string {
		at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339) }
		return `{"since":"` + at(2*time.Hour) + `","until":"` + at(time.Hour) + `"}`
	}
	writePause(t, d.paths, ended())
	firstSeen("after the pause")

	if err := os.Remove(ignore); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ignore, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, pause := range []string{ended(), `{}`} {
		writePause(t, d.paths, pause)
		d.restart(t)
		waitFor(t, "syncthing", func() bool { s := mustStatus(t, d.c); return s.Change == "" && s.Syncthing.Running })
		d.stop(t, borgStopTimeout)
	}
}

// Files that were moved aside in a pool become a hint of a running daemon.
func TestRunWiresTheIgnoredHint(t *testing.T) {
	d := startDaemon(t, func(paths config.Paths) {
		cfg, err := config.Load(paths.ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		cfg.NotifyTickS = 1
		if err := cfg.Save(paths.ConfigFile); err != nil {
			t.Fatal(err)
		}
	})
	bg := context.Background()
	dir := t.TempDir()
	res, err := d.c.CreatePool(bg, "bk", dir, true)
	if err != nil {
		t.Fatal(err)
	}
	set := filepath.Join(dir, ".stversions", ".blackup-ignored", time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(filepath.Join(set, "House", "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(set, "House", "build", "a.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the hint", func() bool {
		st, err := d.c.NotifyStatus(bg)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(st.Alarms, func(a model.AlarmView) bool {
			return a.Key == "ignored:"+res.Pool.ID && a.Code == model.AlarmIgnoredKept && a.Args["path"] == "House" && a.Args["folder"] == set
		})
	})
}
