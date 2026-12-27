package model

// Phase-4 spec §4.3: the hub's switch that lets pool members change their
// pools' backup settings from their own device, and what a member sees of
// the hub's backups.

// RemoteSettingsLimits bound what a member may set. Minimums apply to the
// retention and the shrink guard (never 0 = off), maximums to the timing,
// so that a member can neither prune more than allowed nor postpone the
// backups for good.
type RemoteSettingsLimits struct {
	MinKeepWithinS    int `json:"min_keep_within_s"`
	MinKeepDaily      int `json:"min_keep_daily"`
	MinKeepWeekly     int `json:"min_keep_weekly"`
	MinKeepMonthly    int `json:"min_keep_monthly"`
	MinShrinkGuardPct int `json:"min_shrink_guard_pct"`
	MaxQuietS         int `json:"max_quiet_s"`
	MaxMaxIntervalS   int `json:"max_max_interval_s"`
}

// DefaultRemoteSettingsLimits are the limits of `blackup backup
// remote-settings allow` without flags. MinShrinkGuardPct 0 stands for "the
// hub's global shrink guard at that moment" and is filled in by the hub.
func DefaultRemoteSettingsLimits() RemoteSettingsLimits {
	return RemoteSettingsLimits{MinKeepWithinS: 86400, MinKeepDaily: 7, MinKeepWeekly: 4, MinKeepMonthly: 0,
		MaxQuietS: 3600, MaxMaxIntervalS: 86400}
}

// RemoteSettingsView is `blackup backup remote-settings status`.
type RemoteSettingsView struct {
	Allowed bool                 `json:"allowed"`
	Limits  RemoteSettingsLimits `json:"limits"` // the stored limits (defaults while never allowed)
}

// RemoteSettingsRequest switches members' changes on (with limits; nil =
// defaults) or off.
type RemoteSettingsRequest struct {
	Allow  bool                  `json:"allow"`
	Limits *RemoteSettingsLimits `json:"limits,omitempty"`
}

// HubBackupPool is one pool of the asking member as the hub backs it up.
type HubBackupPool struct {
	PoolID   string             `json:"pool_id"`
	Pool     string             `json:"pool"`
	Enabled  bool               `json:"enabled"`
	Status   *BackupStatusView  `json:"status,omitempty"` // nil when the pool was never set up for backup
	Settings BackupSettingsView `json:"settings"`
}

// HubBackupView is the hub's answer to `backup-info` (and to `backup-set`,
// after the change).
type HubBackupView struct {
	RemoteSettings RemoteSettingsView `json:"remote_settings"`
	Pools          []HubBackupPool    `json:"pools"`
}

// HubBackupSetRequest changes one pool's settings on the hub. PoolID is the
// pool's ID; the client daemon also accepts a pool name or an ID prefix of
// at least 4 characters and resolves it before asking the hub.
type HubBackupSetRequest struct {
	PoolID string              `json:"pool_id"`
	Patch  BackupSettingsPatch `json:"patch"`
}
