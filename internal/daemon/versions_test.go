package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masteradmin-ch/blackup/internal/backup"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/notify"
	"github.com/masteradmin-ch/blackup/internal/versions"
)

// Without a backup manager the version service must see a nil Archives
// (not a typed nil pointer), so it lists only this device's versions.
func TestArchivesOfMissingManagerIsNil(t *testing.T) {
	if a := archivesOf(nil); a != nil {
		t.Fatalf("%#v", a)
	}
	if a := archivesOf(&backup.Manager{}); a == nil {
		t.Fatal("backup manager dropped")
	}
}

// Without notifications or backups the hub server's Notify and Backup are
// nil interfaces, so they answer "not available" instead of calling a nil
// pointer.
func TestHubServerWithoutNotifyOrBackup(t *testing.T) {
	s := hubServer(nil, nil, nil, nil, nil)
	if s.Notify != nil || s.Backup != nil || s.DeviceName != nil {
		t.Fatalf("%#v", s)
	}
	if s := hubServer(nil, nil, &backup.Manager{}, nil, nil); s.Backup == nil {
		t.Fatal("backup manager dropped")
	}
}

// Notifications see "no hub" until the version service exists and while no
// hub is set up.
func TestNotifyHubWithoutHub(t *testing.T) {
	var vs *versions.Service
	hub := notifyHub(func() *versions.Service { return vs })
	if ok, err := hub(context.Background(), model.RemoteRequest{Op: "alarms"}, io.Discard); ok || err != nil {
		t.Fatal(ok, err)
	}
	vs = versions.NewService(versions.Deps{RemoteDir: t.TempDir()})
	if ok, err := hub(context.Background(), model.RemoteRequest{Op: "alarms"}, io.Discard); ok || err != nil {
		t.Fatal(ok, err)
	}
}

func TestHubAlarmKeys(t *testing.T) {
	keys := hubAlarmKeys("/state", func(p string) (notify.Disk, error) { return notify.Disk{ID: "/mnt" + p}, nil })
	if strings.Join(keys, ",") != "backup:config-file,notify:config-file,notify:alarm-log,pause:device,pause:syncthing,disk:/mnt/state" {
		t.Fatal(keys)
	}
	keys = hubAlarmKeys("/state", func(string) (notify.Disk, error) { return notify.Disk{}, errors.New("no") })
	if len(keys) != 5 {
		t.Fatal(keys)
	}
}

func TestAlarmActive(t *testing.T) {
	nt, err := notify.NewService(notify.Deps{Dir: t.TempDir(), Log: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	active := alarmActive(nt.Center())
	nt.Center().Sync("backup:", map[string]model.AlarmCondition{"backup:x:failing": {Severity: model.SeverityAlarm, Title: "t"}})
	if !active("backup:x:failing") || active("backup:x") {
		t.Fatal("raised")
	}
	nt.Center().Sync("backup:", nil)
	if active("backup:x:failing") {
		t.Fatal("resolved")
	}
}

// The first tick removes the list of a pool this device has left.
func TestDaemonSweepsHubCopies(t *testing.T) {
	var left string
	startDaemon(t, func(paths config.Paths) {
		left = filepath.Join(paths.CatalogueDir(), "abcd2345abcd2345.json")
		if err := os.MkdirAll(filepath.Dir(left), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(left, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(left); errors.Is(err, os.ErrNotExist) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("still there")
		}
	}
}

// At its start the daemon removes what a restore left in a pool when the daemon
// died, also while it is paused.
func TestRunSweepsWorkFolders(t *testing.T) {
	d := startDaemon(t, nil)
	d.setupPool(t, false)
	ps, err := d.c.ListPools(context.Background())
	if err != nil || len(ps) != 1 {
		t.Fatalf("%+v %v", ps, err)
	}
	d.stop(t, borgStopTimeout)
	left := filepath.Join(ps[0].Path, ".stversions", versions.WorkPrefix+"x")
	if err := os.MkdirAll(filepath.Join(left, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Syncthing itself removes only empty folders.
	if err := os.WriteFile(filepath.Join(left, "a", "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(left, ".syncthing.blackup-restore.tmp"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	writePause(t, d.paths, pausedSince(time.Hour))
	d.restart(t)
	waitFor(t, "the end of the working folder", func() bool { _, err := os.Lstat(left); return errors.Is(err, os.ErrNotExist) })
	d.stop(t, borgStopTimeout)
}

func TestFreeSpace(t *testing.T) {
	if n, err := freeSpace(t.TempDir()); err != nil || n <= 0 {
		t.Fatal(n, err)
	}
	if _, err := freeSpace(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("no error")
	}
}
