package config

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestResolvePathsBlackupHome(t *testing.T) {
	base := t.TempDir()
	t.Setenv("BLACKUP_HOME", base)
	p, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	want := Paths{
		ConfigFile:       filepath.Join(base, "config.json"),
		StateFile:        filepath.Join(base, "state.json"),
		SyncthingHome:    filepath.Join(base, "syncthing"),
		PoolsDir:         filepath.Join(base, "pools"),
		Socket:           filepath.Join(base, "blackup.sock"),
		SocketCandidates: []string{filepath.Join(base, "blackup.sock")},
		RemoteKey:        filepath.Join(base, "remote", "id_ed25519"),
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("got %+v\nwant %+v", p, want)
	}
	if p.StateDir() != base {
		t.Fatalf("StateDir = %s", p.StateDir())
	}
	if p.RemoteDir() != filepath.Join(base, "remote") {
		t.Fatalf("RemoteDir = %s", p.RemoteDir())
	}
}

// Without BLACKUP_HOME the restore key is ~/.ssh/blackup_restore (spec
// §7a.6); remote.json is in the state folder.
func TestResolvePathsRemote(t *testing.T) {
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_STATE_HOME", "/x/state")
	p, err := ResolvePaths()
	if err != nil || p.RemoteKey != "/h/.ssh/blackup_restore" || p.RemoteDir() != "/x/state/blackup/remote" {
		t.Fatalf("paths = %+v", p)
	}
}

func TestResolvePathsXDG(t *testing.T) {
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "/x/cfg")
	t.Setenv("XDG_STATE_HOME", "/x/state")
	run := privateDir(t)
	t.Setenv("XDG_RUNTIME_DIR", run)
	p, _ := ResolvePaths()
	if p.ConfigFile != "/x/cfg/blackup/config.json" || p.StateFile != "/x/state/blackup/state.json" ||
		p.SyncthingHome != "/x/state/blackup/syncthing" || p.PoolsDir != "/x/state/blackup/pools" || p.Socket != filepath.Join(run, "blackup.sock") {
		t.Fatalf("paths = %+v", p)
	}
}

func TestResolvePathsNoRuntimeDir(t *testing.T) {
	stubRunUser(t, filepath.Join(t.TempDir(), "none"), 1000)
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("XDG_STATE_HOME", "/x/state")
	t.Setenv("XDG_RUNTIME_DIR", "")
	p, _ := ResolvePaths()
	if p.Socket != "/x/state/blackup/blackup.sock" {
		t.Fatalf("socket = %s", p.Socket)
	}
}

// Per the XDG Base Directory spec, relative XDG_* values are invalid and
// must be ignored; blackup falls back to the defaults below $HOME instead of
// resolving them against whatever the current directory happens to be.
func TestResolvePathsIgnoresRelativeXDG(t *testing.T) {
	stubRunUser(t, filepath.Join(t.TempDir(), "none"), 1000)
	t.Setenv("BLACKUP_HOME", "")
	t.Setenv("HOME", "/h")
	t.Setenv("XDG_CONFIG_HOME", "rel/cfg")
	t.Setenv("XDG_STATE_HOME", "rel/state")
	t.Setenv("XDG_RUNTIME_DIR", "rel/run")
	p, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.ConfigFile != "/h/.config/blackup/config.json" || p.StateFile != "/h/.local/state/blackup/state.json" ||
		p.SyncthingHome != "/h/.local/state/blackup/syncthing" || p.Socket != "/h/.local/state/blackup/blackup.sock" {
		t.Fatalf("paths = %+v", p)
	}
}

func TestHistoryAndStatsPaths(t *testing.T) {
	t.Setenv("BLACKUP_HOME", "/b")
	p, err := ResolvePaths()
	if err != nil {
		t.Fatal(err)
	}
	if p.HistoryDir() != "/b/history" || p.StatsFile() != "/b/stats.json" {
		t.Fatalf("%s %s", p.HistoryDir(), p.StatsFile())
	}
}

func TestBackupAndNotifyDirs(t *testing.T) {
	t.Setenv("BLACKUP_HOME", "/tmp/bh")
	p, err := ResolvePaths()
	if err != nil || p.BackupDir() != "/tmp/bh/backup" || p.NotifyDir() != "/tmp/bh/notify" {
		t.Fatalf("%v %s %s", err, p.BackupDir(), p.NotifyDir())
	}
}
