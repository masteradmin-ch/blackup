package daemon

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/masteradmin-ch/blackup/internal/backup"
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
