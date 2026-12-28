package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/masteradmin-ch/blackup/internal/fsutil"
	"github.com/masteradmin-ch/blackup/internal/peeraddr"
)

// Config is config.json. Zero values mean "use the default".
type Config struct {
	DeviceName             string              `json:"device_name,omitempty"`
	SyncthingPath          string              `json:"syncthing_path,omitempty"`
	ListenAddresses        []string            `json:"listen_addresses,omitempty"`
	DisableGlobalDiscovery bool                `json:"disable_global_discovery,omitempty"`
	DisableLocalDiscovery  bool                `json:"disable_local_discovery,omitempty"`
	DisableRelays          bool                `json:"disable_relays,omitempty"`
	DisableNAT             bool                `json:"disable_nat,omitempty"`
	PeerAddresses          map[string][]string `json:"peer_addresses,omitempty"`
	ReconcileIntervalS     int                 `json:"reconcile_interval_s,omitempty"`
	JoinProbeTimeoutS      int                 `json:"join_probe_timeout_s,omitempty"`
	JoinBanS               int                 `json:"join_ban_s,omitempty"`
	JoinRejectAfterS       int                 `json:"join_reject_after_s,omitempty"`
	LeaveNotifyTimeoutS    int                 `json:"leave_notify_timeout_s,omitempty"`
	RemovalNoticeS         int                 `json:"removal_notice_s,omitempty"`
	FSWatcherDelayS        int                 `json:"fs_watcher_delay_s,omitempty"`
	ReconnectIntervalS     int                 `json:"reconnect_interval_s,omitempty"`
	AnnounceAddresses      []string            `json:"announce_addresses,omitempty"`
	DefaultPoolDir         string              `json:"default_pool_dir,omitempty"`
	RestoreDir             string              `json:"restore_dir,omitempty"` // default target of pool restore
	StatsIntervalS         int                 `json:"stats_interval_s,omitempty"`
	// BorgPath and SSHPath are the borg and ssh binaries of the backup
	// (Phase-3 spec §2); the integration tests replace ssh by a script.
	BorgPath string `json:"borg_path,omitempty"`
	SSHPath  string `json:"ssh_path,omitempty"`
	// BackupTickS is how often the backup scheduler decides (test knob).
	BackupTickS int `json:"backup_tick_s,omitempty"`
	// NotifyTickS is how often the notification checks run and the outbox
	// is flushed (test knob).
	NotifyTickS int `json:"notify_tick_s,omitempty"`
	// UpdateCheck switches the daily look for a new release; nil is on.
	UpdateCheck *bool `json:"update_check,omitempty"`
}

// Load reads path; a missing file yields the defaults. Unknown fields are an
// error so that typos do not silently fall back to defaults.
func Load(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, err
	}
	if err == nil {
		dec := json.NewDecoder(bytes.NewReader(b))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	if c.DefaultPoolDir != "" && !filepath.IsAbs(c.DefaultPoolDir) {
		return Config{}, fmt.Errorf("%s: default_pool_dir must be an absolute path, got %q", path, c.DefaultPoolDir)
	}
	if c.RestoreDir != "" && !filepath.IsAbs(c.RestoreDir) {
		return Config{}, fmt.Errorf("%s: restore_dir must be an absolute path, got %q", path, c.RestoreDir)
	}
	if c.AnnounceAddresses != nil {
		norm, err := peeraddr.Normalize(c.AnnounceAddresses)
		if err != nil {
			return Config{}, fmt.Errorf("%s: announce_addresses: %w", path, err)
		}
		c.AnnounceAddresses = norm
	}
	return c.withDefaults(), nil
}

// Save writes the config atomically with mode 0600.
func (c Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(b, '\n'), 0o600)
}

func (c Config) withDefaults() Config {
	if c.DeviceName == "" {
		if h, err := os.Hostname(); err == nil {
			c.DeviceName = h
		} else {
			c.DeviceName = "blackup"
		}
	}
	if c.SyncthingPath == "" {
		c.SyncthingPath = "syncthing"
	}
	if len(c.ListenAddresses) == 0 {
		c.ListenAddresses = []string{"default"}
	}
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&c.ReconcileIntervalS, 30)
	def(&c.JoinProbeTimeoutS, 60)
	def(&c.JoinBanS, 600)
	def(&c.JoinRejectAfterS, 120)
	def(&c.LeaveNotifyTimeoutS, 7*24*3600)
	def(&c.RemovalNoticeS, 7*24*3600)
	def(&c.FSWatcherDelayS, 10)
	if c.DefaultPoolDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			c.DefaultPoolDir = filepath.Join(h, "blackup")
		}
	}
	if c.RestoreDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			c.RestoreDir = filepath.Join(h, "blackup-restore")
		}
	}
	def(&c.StatsIntervalS, 60)
	if c.BorgPath == "" {
		c.BorgPath = "borg"
	}
	if c.SSHPath == "" {
		c.SSHPath = "ssh"
	}
	def(&c.BackupTickS, 60)
	def(&c.NotifyTickS, 60)
	return c
}

func secs(n int) time.Duration { return time.Duration(n) * time.Second }

// UpdateCheckOn reports whether the daily look for a new release is on.
func (c Config) UpdateCheckOn() bool { return c.UpdateCheck == nil || *c.UpdateCheck }

func (c Config) ReconcileInterval() time.Duration  { return secs(c.ReconcileIntervalS) }
func (c Config) JoinProbeTimeout() time.Duration   { return secs(c.JoinProbeTimeoutS) }
func (c Config) JoinBan() time.Duration            { return secs(c.JoinBanS) }
func (c Config) JoinRejectAfter() time.Duration    { return secs(c.JoinRejectAfterS) }
func (c Config) LeaveNotifyTimeout() time.Duration { return secs(c.LeaveNotifyTimeoutS) }
func (c Config) RemovalNotice() time.Duration      { return secs(c.RemovalNoticeS) }
func (c Config) StatsInterval() time.Duration      { return secs(c.StatsIntervalS) }
func (c Config) BackupTick() time.Duration         { return secs(c.BackupTickS) }
func (c Config) NotifyTick() time.Duration         { return secs(c.NotifyTickS) }
