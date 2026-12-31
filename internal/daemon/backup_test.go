package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/pool"
)

// A typed nil pointer in an interface field would slip past api.need, so
// only managers that exist are put into api.Services.
func TestServicesLeavesMissingManagersNil(t *testing.T) {
	s := services(&pool.Manager{}, nil, nil)
	if s.Pool == nil || s.Backup != nil || s.Notify != nil {
		t.Fatalf("%#v", s)
	}
	if s := services(&pool.Manager{}, &backup.Manager{}, &notify.Service{}); s.Backup == nil || s.Notify == nil {
		t.Fatal("manager dropped")
	}
}

type fakeBusy struct{ left atomic.Int32 }

func (f *fakeBusy) Busy() (backup.BorgJob, bool) {
	if f.left.Add(-1) < 0 {
		return backup.BorgJob{}, false
	}
	return backup.BorgJob{Op: "reindex", Pool: "p"}, true
}

func TestWaitBorgIdle(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	f := &fakeBusy{}
	f.left.Store(3)
	start := time.Now()
	waitBorgIdle(f, 10*time.Second, log)
	if time.Since(start) > 5*time.Second || f.left.Load() >= 0 || logs.Len() != 0 {
		t.Fatalf("left=%d log=%s", f.left.Load(), logs.String())
	}
	f.left.Store(1 << 30)
	start = time.Now()
	waitBorgIdle(f, 200*time.Millisecond, log)
	if d := time.Since(start); d < 200*time.Millisecond || d > 5*time.Second {
		t.Fatalf("waited %v", d)
	}
	if !strings.Contains(logs.String(), "borg still running") || !strings.Contains(logs.String(), "reindex") {
		t.Fatalf("log: %s", logs.String())
	}
}

// fakeBorg writes a borg stand-in into dir: the paper key succeeds; create
// blocks until SIGINT and records it; init succeeds, or with the file
// dir/block-init blocks until SIGINT and then takes a second to finish.
func fakeBorg(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "borg")
	script := "#!/bin/sh\n" +
		"d='" + dir + "'\n" +
		"case \"$1\" in\n" +
		"  init)\n" +
		"    [ -e \"$d/block-init\" ] || exit 0\n" +
		"    trap 'sleep 1; echo done > \"$d/init-finished\"; exit 2' INT\n" +
		"    echo $$ > \"$d/init.pid\"\n" +
		"    while :; do sleep 0.1; done ;;\n" +
		"  key) echo 'BORG PAPER KEY v1'; exit 0 ;;\n" +
		"  create)\n" +
		"    trap 'echo int > \"$d/sigint\"; exit 2' INT\n" +
		"    echo $$ > \"$d/create.pid\"\n" +
		"    while :; do sleep 0.1; done ;;\n" +
		"esac\n" +
		"exit 2\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

type testDaemon struct {
	paths  config.Paths
	c      *api.Client
	marks  string // the fake borg's directory
	cancel context.CancelFunc
	exited chan struct{} // closed when Run returned; err is its result
	err    error
}

// startDaemon runs a daemon with a real Syncthing and the fake borg;
// prepare may change its files before it starts.
func startDaemon(t *testing.T, prepare func(paths config.Paths)) *testDaemon {
	t.Helper()
	if _, err := exec.LookPath("syncthing"); err != nil || testing.Short() {
		t.Skip("syncthing not installed")
	}
	base, err := os.MkdirTemp("", "bkb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	t.Setenv("BLACKUP_HOME", base)
	paths, err := config.ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ListenAddresses = []string{"tcp://127.0.0.1:0"}
	cfg.DisableGlobalDiscovery, cfg.DisableLocalDiscovery, cfg.DisableRelays, cfg.DisableNAT = true, true, true, true
	d := &testDaemon{paths: paths, marks: filepath.Join(base, "marks"), exited: make(chan struct{})}
	if err := os.MkdirAll(d.marks, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg.BorgPath = fakeBorg(t, d.marks)
	cfg.BackupTickS = 3600 // only the requests of the test start borg
	if err := cfg.Save(paths.ConfigFile); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(paths)
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() { d.err = Run(ctx, paths, quiet()); close(d.exited) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-d.exited:
		case <-time.After(60 * time.Second):
		}
	})
	d.c = api.NewClient(paths.Socket)
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := d.c.Status(context.Background()); err == nil {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not come up")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// setupPool creates pool "bk" and sets up its backup to a local target.
func (d *testDaemon) setupPool(t *testing.T, enable bool) {
	t.Helper()
	bg := context.Background()
	dir, err := os.MkdirTemp("", "bkbdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := d.c.CreatePool(bg, "bk", dir, false); err != nil {
		t.Fatal(err)
	}
	if _, err := d.c.BackupInit(bg, model.BackupInitRequest{Target: filepath.Join(filepath.Dir(d.paths.ConfigFile), "target")}); err != nil {
		t.Fatal(err)
	}
	if !enable {
		return
	}
	if r, err := d.c.BackupEnable(bg, "bk"); err != nil || !strings.Contains(r.PaperKey, "BORG PAPER KEY v1") {
		t.Fatalf("%+v %v", r, err)
	}
}

func (d *testDaemon) waitFile(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(d.marks, name)
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never appeared", name)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (d *testDaemon) stop(t *testing.T, within time.Duration) {
	t.Helper()
	d.cancel()
	select {
	case <-d.exited:
		if d.err != nil {
			t.Fatal(d.err)
		}
	case <-time.After(within):
		t.Fatal("daemon did not stop")
	}
}

func assertGone(t *testing.T, pidFile string) {
	t.Helper()
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		t.Fatalf("pid file %q: %v", b, err)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("borg (pid %d) outlived the daemon", pid)
	}
}

// Stopping the daemon interrupts a running borg before the API goes down:
// the waiting `backup run` gets its answer (not a dropped connection), a
// queued one is told the daemon stops, and no borg outlives the daemon.
func TestRunStopsBackupBeforeAPI(t *testing.T) {
	d := startDaemon(t, nil)
	bg := context.Background()
	if vs, err := d.c.BackupStatus(bg, ""); err != nil || len(vs) != 0 {
		t.Fatalf("status before init: %+v %v", vs, err)
	}
	d.setupPool(t, true)

	first := make(chan error, 1)
	go func() { _, err := d.c.BackupRun(bg, model.BackupRunRequest{Pool: "bk"}); first <- err }()
	pidFile := d.waitFile(t, "create.pid")
	second := make(chan error, 1)
	go func() { _, err := d.c.BackupRun(bg, model.BackupRunRequest{Pool: "bk"}); second <- err }()
	time.Sleep(300 * time.Millisecond) // let the second request queue up

	d.cancel()
	// Both answers must come well before the API's shutdown timeout would
	// cut the connections.
	for name, ch := range map[string]chan error{"running": first, "queued": second} {
		select {
		case err := <-ch:
			if errors.Is(err, api.ErrUnreachable) {
				t.Errorf("%s run: connection dropped instead of an answer: %v", name, err)
			}
			if name == "queued" && (err == nil || !strings.Contains(err.Error(), "stopping")) {
				t.Errorf("queued run: %v", err)
			}
		case <-time.After(apiShutdownTimeout - time.Second):
			t.Fatalf("%s run did not return", name)
		}
	}
	d.stop(t, 20*time.Second)
	if _, err := os.Stat(filepath.Join(d.marks, "sigint")); err != nil {
		t.Fatal("borg did not get SIGINT")
	}
	assertGone(t, pidFile)
}

// A borg started by a request (here enable's borg init) is not part of the
// backup loop; the daemon still waits for it before it exits.
func TestRunWaitsForBorgOfRequests(t *testing.T) {
	d := startDaemon(t, nil)
	d.setupPool(t, false)
	if err := os.WriteFile(filepath.Join(d.marks, "block-init"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	go d.c.BackupEnable(context.Background(), "bk") // its answer does not matter
	pidFile := d.waitFile(t, "init.pid")
	d.stop(t, 50*time.Second)
	if _, err := os.Stat(filepath.Join(d.marks, "init-finished")); err != nil {
		t.Fatal("the daemon exited while borg was still finishing")
	}
	assertGone(t, pidFile)
}

// A broken backup.json turns backups off but must not stop the daemon:
// sync matters more.
func TestRunStartsWithBrokenBackupConfig(t *testing.T) {
	d := startDaemon(t, func(paths config.Paths) {
		if err := os.MkdirAll(paths.BackupDir(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(paths.BackupDir(), "backup.json"), []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	bg := context.Background()
	dir, err := os.MkdirTemp("", "bkbdata")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if _, err := d.c.CreatePool(bg, "bk", dir, false); err != nil {
		t.Fatal(err)
	}
	if ps, err := d.c.ListPools(bg); err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	_, err = d.c.BackupStatus(bg, "")
	if model.KindOf(err) != model.KindConflict || !strings.Contains(err.Error(), "backup.json is invalid") {
		t.Fatal(err)
	}
	d.stop(t, 20*time.Second)
}
