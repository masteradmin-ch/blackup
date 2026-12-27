package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadMissingGivesDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil {
		t.Fatal(err)
	}
	host, _ := os.Hostname()
	if c.DeviceName != host || c.SyncthingPath != "syncthing" || len(c.ListenAddresses) != 1 || c.ListenAddresses[0] != "default" {
		t.Fatalf("defaults = %+v", c)
	}
	if c.ReconcileInterval() != 30*time.Second || c.JoinProbeTimeout() != time.Minute || c.JoinBan() != 10*time.Minute ||
		c.JoinRejectAfter() != 2*time.Minute || c.LeaveNotifyTimeout() != 7*24*time.Hour || c.RemovalNotice() != 7*24*time.Hour || c.FSWatcherDelayS != 10 {
		t.Fatalf("durations = %+v", c)
	}
}

func TestLoadOverridesAndKeepsDefaults(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte(`{"device_name":"lap","reconcile_interval_s":2,"disable_relays":true,"peer_addresses":{"X":["tcp://1.2.3.4:5"]}}`), 0o600)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.DeviceName != "lap" || c.ReconcileInterval() != 2*time.Second || !c.DisableRelays || c.PeerAddresses["X"][0] != "tcp://1.2.3.4:5" || c.JoinProbeTimeoutS != 60 {
		t.Fatalf("config = %+v", c)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte(`{"devce_name":"typo"}`), 0o600)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "devce_name") {
		t.Fatalf("err = %v, want unknown field error", err)
	}
}

func TestSaveFileMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	c, _ := Load(p)
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", fi.Mode().Perm())
	}
}

func TestSaveRoundTrip(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	c, _ := Load(p)
	c.DeviceName = "neu"
	if err := c.Save(p); err != nil {
		t.Fatal(err)
	}
	c2, _ := Load(p)
	if c2.DeviceName != "neu" {
		t.Fatalf("saved name = %s", c2.DeviceName)
	}
}

func TestLoadPhase2Defaults(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	c, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if c.DefaultPoolDir != "/home/tester/blackup" || c.StatsIntervalS != 60 || c.StatsInterval() != time.Minute {
		t.Fatalf("defaults: %+v", c)
	}
	if c.AnnounceAddresses != nil {
		t.Fatalf("announce default = %#v", c.AnnounceAddresses)
	}
}

func TestLoadRejectsRelativeDefaultPoolDir(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte(`{"default_pool_dir":"blackup"}`), 0o600)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "default_pool_dir") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadNormalizesAnnounceAddresses(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte(`{"announce_addresses":[" TCP://h:1 ","tcp://h:1"]}`), 0o600)
	c, err := Load(p)
	if err != nil || !slices.Equal(c.AnnounceAddresses, []string{"tcp://h:1"}) {
		t.Fatalf("%v %v", c.AnnounceAddresses, err)
	}
	os.WriteFile(p, []byte(`{"announce_addresses":["http://h:1"]}`), 0o600)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "announce_addresses") {
		t.Fatalf("err = %v", err)
	}
}

func TestBackupDefaults(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "none.json"))
	if err != nil || c.BorgPath != "borg" || c.SSHPath != "ssh" || c.BackupTick() != time.Minute || c.NotifyTick() != time.Minute {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestBackupKeysFromFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"borg_path": "/opt/borg", "ssh_path": "/t/ssh.sh", "backup_tick_s": 2, "notify_tick_s": 3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(p)
	if err != nil || c.BorgPath != "/opt/borg" || c.SSHPath != "/t/ssh.sh" || c.BackupTick() != 2*time.Second || c.NotifyTick() != 3*time.Second {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestRestoreDir(t *testing.T) {
	t.Setenv("HOME", "/home/tester")
	c, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil || c.RestoreDir != "/home/tester/blackup-restore" {
		t.Fatalf("default: %q %v", c.RestoreDir, err)
	}
	p := filepath.Join(t.TempDir(), "c.json")
	os.WriteFile(p, []byte(`{"restore_dir":"/data/r"}`), 0o600)
	if c, err = Load(p); err != nil || c.RestoreDir != "/data/r" {
		t.Fatalf("set: %q %v", c.RestoreDir, err)
	}
	os.WriteFile(p, []byte(`{"restore_dir":"r"}`), 0o600)
	if _, err := Load(p); err == nil || !strings.Contains(err.Error(), "restore_dir") {
		t.Fatalf("relative: %v", err)
	}
}
