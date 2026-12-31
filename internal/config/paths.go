// Package config resolves blackup's file locations and loads config.json.
package config

import (
	"os"
	"path/filepath"
)

// Paths are all locations blackup reads or writes outside of pool folders.
type Paths struct {
	ConfigFile    string
	StateFile     string
	SyncthingHome string
	PoolsDir      string
	// Socket is where the daemon listens (v0.5.1 spec §3.1).
	Socket string
	// SocketCandidates are the sockets a client tries in order (spec §3.2);
	// exactly [Socket] with BLACKUP_HOME.
	SocketCandidates []string
	// RemoteKey is the restore key a client uses to ask its hub (spec
	// §7a.6): ~/.ssh/blackup_restore, below BLACKUP_HOME remote/id_ed25519
	// (test instances must not share the user's key).
	RemoteKey string
}

// StateDir is the folder holding state.json, the Syncthing home and control folders.
func (p Paths) StateDir() string { return filepath.Dir(p.StateFile) }

// HistoryDir holds the local change history, one file per pool.
func (p Paths) HistoryDir() string { return filepath.Join(p.StateDir(), "history") }

// StatsFile holds the local transfer statistics.
func (p Paths) StatsFile() string { return filepath.Join(p.StateDir(), "stats.json") }

// UpdateFile holds the result of the last look for a new release.
func (p Paths) UpdateFile() string { return filepath.Join(p.StateDir(), "update.json") }

// AsideFile says which folders the sets of files belong to that were moved
// aside in the pools.
func (p Paths) AsideFile() string { return filepath.Join(p.StateDir(), "aside.json") }

// PauseFile holds the pause of this device.
func (p Paths) PauseFile() string { return filepath.Join(p.StateDir(), "pause.json") }

// CatalogueDir holds the lists of earlier versions this device got from its
// hub, one file per pool.
func (p Paths) CatalogueDir() string { return filepath.Join(p.StateDir(), "catalogue") }

// ManagedFile says what updates this installation instead of `blackup
// update` (left by the hub's setup script, next to config.json).
func (p Paths) ManagedFile() string { return filepath.Join(filepath.Dir(p.ConfigFile), "managed-by") }

// ResolvePaths uses BLACKUP_HOME if set (everything below it), else XDG directories.
func ResolvePaths() (Paths, error) {
	if base := os.Getenv("BLACKUP_HOME"); base != "" {
		abs, err := filepath.Abs(base)
		if err != nil {
			return Paths{}, err
		}
		return Paths{
			ConfigFile:       filepath.Join(abs, "config.json"),
			StateFile:        filepath.Join(abs, "state.json"),
			SyncthingHome:    filepath.Join(abs, "syncthing"),
			PoolsDir:         filepath.Join(abs, "pools"),
			Socket:           filepath.Join(abs, socketName),
			SocketCandidates: []string{filepath.Join(abs, socketName)},
			RemoteKey:        filepath.Join(abs, "remote", "id_ed25519"),
		}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, err
	}
	cfg := envOr("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	state := filepath.Join(envOr("XDG_STATE_HOME", filepath.Join(home, ".local", "state")), "blackup")
	uid := currentUID()
	socket := filepath.Join(runtimeDir(envOr("XDG_RUNTIME_DIR", ""), uid, runUserBase, state), socketName)
	return Paths{
		ConfigFile:       filepath.Join(cfg, "blackup", "config.json"),
		StateFile:        filepath.Join(state, "state.json"),
		SyncthingHome:    filepath.Join(state, "syncthing"),
		PoolsDir:         filepath.Join(state, "pools"),
		Socket:           socket,
		SocketCandidates: socketCandidates(socket, uid, runUserBase, state),
		RemoteKey:        filepath.Join(home, ".ssh", "blackup_restore"),
	}, nil
}

// envOr returns the environment variable key, or def when it is unset,
// empty or relative: the XDG Base Directory spec says relative paths are
// invalid and must be ignored.
func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" && filepath.IsAbs(v) {
		return v
	}
	return def
}

// BackupDir holds the backup settings, passphrase, status, run log, archive
// index, catalogues and borg's base dir (Phase-3 spec §3.2).
func (p Paths) BackupDir() string { return filepath.Join(p.StateDir(), "backup") }

// NotifyDir holds the notification settings and the alarm log (spec §6).
func (p Paths) NotifyDir() string { return filepath.Join(p.StateDir(), "notify") }

// RemoteDir holds remote.json, the hub a client asks (spec §7a.6).
func (p Paths) RemoteDir() string { return filepath.Join(p.StateDir(), "remote") }
