package model

import "time"

// BackupPool is what the backup scheduler needs to know about a pool.
type BackupPool struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Member     bool      `json:"member"`
	LastChange time.Time `json:"last_change"`
	Complete   bool      `json:"complete"`
	// KeepVersionsS is as in PoolSettings.
	KeepVersionsS int `json:"keep_versions_s"`
	// MarkerPending: Syncthing may not have put its marker into the pool folder
	// yet, because the pool is new here. So a missing one says nothing.
	MarkerPending bool `json:"marker_pending,omitempty"`
}

// SeenDevice is another member of one of this device's pools, for the
// "not seen for a while" hint (Phase-3 spec §6.1).
type SeenDevice struct {
	Device   string     `json:"device"`
	Name     string     `json:"name"`
	LastSeen *time.Time `json:"last_seen"`
	Online   bool       `json:"online"`
	Pools    []string   `json:"pools"`
}

// Display states of `blackup backup status` (spec §7.4).
const (
	BackupOK          = "OK"
	BackupPending     = "PENDING"
	BackupRunning     = "RUNNING"
	BackupFailing     = "FAILING"
	BackupConfigError = "CONFIG ERROR"
	BackupSuspicious  = "SUSPICIOUS"
	BackupDisabled    = "DISABLED"
)

// BackupReasonPaused is the Reason of a backup that waits for the end of a
// pause of this device.
const BackupReasonPaused = "syncing is paused"

// BackupInitRequest sets up the backup of this device; SSHKey is required
// for ssh:// targets.
type BackupInitRequest struct {
	Target string `json:"target"`
	SSHKey string `json:"ssh_key,omitempty"`
}

// BackupInitResult carries the new passphrase; it is shown exactly once.
type BackupInitResult struct {
	Target         string `json:"target"`
	Passphrase     string `json:"passphrase"`
	PassphraseFile string `json:"passphrase_file"`
}

type BackupEnableResult struct {
	Pool     string `json:"pool"`
	PoolID   string `json:"pool_id"`
	Repo     string `json:"repo"`
	PaperKey string `json:"paper_key"`
	Existed  bool   `json:"existed"`
}

type BackupSettings struct {
	QuietS         int `json:"quiet_s"`
	MaxIntervalS   int `json:"max_interval_s"`
	KeepWithinS    int `json:"keep_within_s"`
	KeepDaily      int `json:"keep_daily"`
	KeepWeekly     int `json:"keep_weekly"`
	KeepMonthly    int `json:"keep_monthly"`
	ShrinkGuardPct int `json:"shrink_guard_pct"`
}

// BackupSettingsPatch holds the fields to change; nil = unchanged (in a
// view: inherited from the defaults).
type BackupSettingsPatch struct {
	QuietS         *int `json:"quiet_s,omitempty"`
	MaxIntervalS   *int `json:"max_interval_s,omitempty"`
	KeepWithinS    *int `json:"keep_within_s,omitempty"`
	KeepDaily      *int `json:"keep_daily,omitempty"`
	KeepWeekly     *int `json:"keep_weekly,omitempty"`
	KeepMonthly    *int `json:"keep_monthly,omitempty"`
	ShrinkGuardPct *int `json:"shrink_guard_pct,omitempty"`
}

// BackupSetRequest changes the defaults (Pool "") or one pool's overrides;
// Reset drops the pool's overrides first.
type BackupSetRequest struct {
	Pool  string              `json:"pool,omitempty"`
	Patch BackupSettingsPatch `json:"patch"`
	Reset bool                `json:"reset,omitempty"`
}

type BackupSettingsView struct {
	Pool      string              `json:"pool,omitempty"`
	Effective BackupSettings      `json:"effective"`
	Overrides BackupSettingsPatch `json:"overrides"`
}

// BackupStatusView is one row of `blackup backup status` (spec §7.4).
// OnChange: nothing to do until the pool changes; otherwise Next is due.
type BackupStatusView struct {
	Pool         string     `json:"pool"`
	PoolID       string     `json:"pool_id"`
	State        string     `json:"state"`
	Enabled      bool       `json:"enabled"`
	LastSuccess  *time.Time `json:"last_success,omitempty"`
	Next         *time.Time `json:"next,omitempty"`
	OnChange     bool       `json:"on_change"`
	FailingSince *time.Time `json:"failing_since,omitempty"`
	Archives     int        `json:"archives"`
	LastFiles    int        `json:"last_files"`
	DedupBytes   int64      `json:"dedup_bytes"`
	LastError    string     `json:"last_error,omitempty"`
	LastWarning  string     `json:"last_warning,omitempty"`
	Suspicious   string     `json:"suspicious,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	PartialSync  bool       `json:"partial_sync"`
	ShrinkHold   bool       `json:"shrink_hold"`
}

type BackupRunRequest struct {
	Pool         string `json:"pool"`
	AcceptShrink bool   `json:"accept_shrink,omitempty"`
	NoWait       bool   `json:"no_wait,omitempty"`
}

type BackupLogQuery struct {
	Since      time.Time `json:"since"`
	FailedOnly bool      `json:"failed_only"`
	Limit      int       `json:"limit"`
}

type BackupRunView struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Result   string    `json:"result"`
	Archive  string    `json:"archive,omitempty"`
	Files    int       `json:"files"`
	NewBytes int64     `json:"new_bytes"`
	Pruned   int       `json:"pruned"`
	Partial  bool      `json:"partial"`
	Message  string    `json:"message,omitempty"`
}

// BackupEnvView are the shell lines of `blackup backup env` (no secret).
type BackupEnvView struct {
	Pool  string   `json:"pool"`
	Lines []string `json:"lines"`
}
