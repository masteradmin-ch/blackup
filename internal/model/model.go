// Package model holds the data types exchanged between daemon, API and CLI.
package model

import (
	"errors"
	"fmt"
	"time"
)

// ErrorKind classifies errors for HTTP status codes and CLI exit codes.
type ErrorKind string

const (
	KindUsage    ErrorKind = "usage"
	KindNotFound ErrorKind = "not_found"
	KindConflict ErrorKind = "conflict"
	KindInternal ErrorKind = "internal"
)

// Error is an error the user can act on; Kind maps to HTTP status and exit
// code. Code, when set, names a specific case a client reacts to (e.g. the
// GUI's "only changeable on the hub").
type Error struct {
	Kind    ErrorKind `json:"kind"`
	Message string    `json:"error"`
	Code    string    `json:"code,omitempty"`
	cause   error
}

func (e *Error) Error() string { return e.Message }

// Unwrap returns the error given to WithKind, if any.
func (e *Error) Unwrap() error { return e.cause }

// WithKind classifies err as kind, keeping it in the chain for errors.Is.
func WithKind(kind ErrorKind, err error) error {
	return &Error{Kind: kind, Message: err.Error(), cause: err}
}

// Errorf returns an *Error of the given kind with a formatted message.
func Errorf(kind ErrorKind, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

// KindOf returns the kind of the first *Error in err's chain, else KindInternal.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindInternal
}

// Error codes (Error.Code) clients react to (Phase-4 spec §4.3).
const (
	CodeRemoteSettingsDenied = "remote_settings_denied"
	CodeHubUnsupported       = "hub_unsupported"
	CodeHubUnreachable       = "hub_unreachable"
	CodeStateGone            = "state-gone"          // the state of a pool that was asked for no longer exists
	CodeTooLarge             = "too_large"           // the list of a pool's versions is over the limit
	CodePoolFolderMissing    = "pool_folder_missing" // the folder of a pool, or its marker, is not there
	CodeRestoreRunning       = "restore_running"     // a restore of the pool is running already
	CodePaused               = "paused"              // refused while this device is paused
	CodeDiskFull             = "disk_full"           // no space left, or too little for a restore
	CodeNoPermission         = "no_permission"       // blackup may not write to the target of a restore
	CodeInsidePool           = "inside_pool"         // the target of a restore lies in a pool, this one or another
	CodeTargetExists         = "target_exists"       // the new folder to restore into is there already
	CodeSyncthingNotReady    = "syncthing_not_ready" // after a pause: still starting, or it does not start
)

// ErrPaused refuses what needs the other devices while this one is paused.
var ErrPaused = ErrorWithCode(KindConflict, CodePaused, "syncing is paused on this device; resume it first")

// ErrSyncthingStarting refuses the same until Syncthing is back after a pause.
var ErrSyncthingStarting = ErrorWithCode(KindConflict, CodeSyncthingNotReady, "Syncthing is still starting, try again shortly")

// ErrorWithCode is Errorf with a code.
func ErrorWithCode(kind ErrorKind, code, format string, args ...any) error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...), Code: code}
}

// WithCode is WithKind with a code.
func WithCode(kind ErrorKind, code string, err error) error {
	return &Error{Kind: kind, Message: err.Error(), Code: code, cause: err}
}

// CodeOf returns the code of the first *Error in err's chain that has one
// ("" if none). It looks past outer *Errors without a code, e.g. WithKind's.
func CodeOf(err error) string {
	for err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return ""
		}
		if e.Code != "" {
			return e.Code
		}
		err = e.cause
	}
	return ""
}

// DaemonStartingMessage is the message the API returns (kind internal, HTTP
// 503) for any request received before the daemon has finished starting
// (see internal/daemon.Run's startingGate). internal/cli matches on this
// exact message to show a friendlier hint instead of a generic error.
const DaemonStartingMessage = "blackup daemon is starting (waiting for Syncthing), try again shortly"

// PoolSummary is the one-line view of a pool.
type PoolSummary struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	Status     string  `json:"status"` // joining | member | rejected | removed | leaving
	Open       bool    `json:"open"`
	Members    int     `json:"members"`
	Online     int     `json:"online"`     // other members currently connected
	State      string  `json:"state"`      // Syncthing folder state or a blackup phase
	Completion float64 `json:"completion"` // 0..100, this device's own progress
	// MembersSynced counts the other members whose completion is 100;
	// OtherMembers is the number of other members. Both stay 0 unless the
	// pool is member.
	MembersSynced int    `json:"members_synced"`
	OtherMembers  int    `json:"other_members"`
	Error         string `json:"error,omitempty"`
	// MemberList are the pool's members (API level 5; before that only
	// PoolDetail had it).
	MemberList []MemberView `json:"member_list" tstype:"MemberView[] | undefined"`
	// The settings (API level 5; before that only PoolDetail had them).
	// Ignores is nil, and left out, if the pool log cannot be read.
	Ignores       []string `json:"ignores,omitzero"`
	KeepVersionsS int      `json:"keep_versions_s" tstype:"number | undefined"`
}

// MemberView is one member of a pool as shown to the user. The sync fields
// describe another member as this device knows it; for this device itself
// they stay empty.
type MemberView struct {
	Device string `json:"device"`
	Name   string `json:"name"`
	Self   bool   `json:"self"`
	Online bool   `json:"online"`
	// LastSeen is nil if the member was never seen, or if that is not known
	// (see NeverSeen).
	LastSeen *time.Time `json:"last_seen"`
	// NeverSeen says that Syncthing was asked and has never seen the member
	// (since API level 5).
	NeverSeen bool `json:"never_seen,omitempty"`
	// Completion (0..100) is nil if unknown: pool not member or query failed.
	Completion *float64 `json:"completion"`
	NeedFiles  int      `json:"need_files"`
	NeedBytes  int64    `json:"need_bytes"`
	// Addresses are the fixed addresses the member announced in the ledger.
	Addresses []string `json:"addresses"`
	// LastSynced is the last time this device saw the member connected and
	// completely in sync; nil if never (spec §5a.3).
	LastSynced *time.Time `json:"last_synced"`
}

// PoolSettingsPatch changes a pool's local settings; nil fields stay.
type PoolSettingsPatch struct {
	KeepVersionsS *int `json:"keep_versions_s,omitempty"`
}

// PoolSettings are a pool's local settings.
type PoolSettings struct {
	KeepVersionsS int `json:"keep_versions_s"`
	// PreviousKeepVersionsS is the value before a change (set by a change
	// of keep_versions_s only); the CLI uses it to tell whether versions
	// will be deleted now.
	PreviousKeepVersionsS *int `json:"previous_keep_versions_s,omitempty"`
}

// PoolDetail is the full view of a pool.
type PoolDetail struct {
	PoolSummary `tstype:",extends"`
	Conflicts   int `json:"conflicts"` // conflict copies
	// ConflictFiles is the number of files they belong to (API level 4).
	ConflictFiles int `json:"conflict_files"`
	// ConflictsError is set when the pool folder could not be scanned; Conflicts is then unknown.
	ConflictsError string `json:"conflicts_error,omitempty"`
}

// LeaveResult is returned by leaving a pool. Note is set when the pool was
// left without telling the other members, and says why.
type LeaveResult struct {
	Note string `json:"note,omitempty"`
}

// CreateResult is returned by pool creation: the pool and its first invite code.
type CreateResult struct {
	Pool PoolSummary `json:"pool"`
	Code string      `json:"code"`
}

// SyncthingView describes the supervised Syncthing process.
type SyncthingView struct {
	Running   bool   `json:"running"`
	PID       int    `json:"pid"`
	Version   string `json:"version"`
	Restarts  int    `json:"restarts"`
	LastError string `json:"last_error,omitempty"`
}

// AddressPool tells whether a pool's ledger already carries this device's
// configured addresses.
type AddressPool struct {
	Pool      string `json:"pool"`
	Announced bool   `json:"announced"`
}

// AddressesView is this device's configured fixed addresses.
type AddressesView struct {
	Addresses []string      `json:"addresses"`
	Pools     []AddressPool `json:"pools"`
}

// PendingFile is one file a device still needs.
type PendingFile struct {
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Action   string    `json:"action"`          // change | delete
	Group    string    `json:"group,omitempty"` // in progress | queued | rest (this device only)
}

// PendingView lists what this device (Device empty) or a member still needs
// of a pool. The totals count everything; Files holds at most the requested
// number, Truncated tells whether more exist.
type PendingView struct {
	Pool       string        `json:"pool"`
	Device     string        `json:"device,omitempty"`
	DeviceName string        `json:"device_name,omitempty"`
	TotalItems int           `json:"total_items"`
	TotalBytes int64         `json:"total_bytes"`
	Files      []PendingFile `json:"files"`
	Truncated  bool          `json:"truncated"`
}

// HistoryQuery filters a pool's change history. Zero values do not filter;
// Limit <= 0 means no limit.
type HistoryQuery struct {
	Since  time.Time `json:"since"`
	Device string    `json:"device,omitempty"` // member name or device ID prefix
	Path   string    `json:"path,omitempty"`   // path prefix
	Limit  int       `json:"limit"`
}

// HistoryEntry is one recorded change (or a gap: Action "gap", see Note).
type HistoryEntry struct {
	At         time.Time `json:"at"`
	Action     string    `json:"action"` // modified | deleted | conflict | gap
	Kind       string    `json:"kind,omitempty"`
	Path       string    `json:"path,omitempty"`
	Device     string    `json:"device,omitempty"`
	DeviceName string    `json:"device_name,omitempty"`
	Origin     string    `json:"origin,omitempty"` // local | remote
	Note       string    `json:"note,omitempty"`
}

// StatusView is the overall daemon status.
type StatusView struct {
	PauseView  `tstype:",extends"`
	Version    string        `json:"version"`
	APILevel   int           `json:"api_level" tstype:"number | undefined"` // old daemons omit it (counts as 1)
	DeviceID   string        `json:"device_id"`
	DeviceName string        `json:"device_name"`
	Syncthing  SyncthingView `json:"syncthing"`
	Pools      []PoolSummary `json:"pools"`
}

// Traffic is a number of bytes received from (In) and sent to (Out) a device.
type Traffic struct {
	In  int64 `json:"in"`
	Out int64 `json:"out"`
}

// DeviceTraffic is this device's traffic with one other device: today, over
// the last 7 days (today included) and in total.
type DeviceTraffic struct {
	Device string  `json:"device"`
	Name   string  `json:"name"`
	Today  Traffic `json:"today"`
	Week   Traffic `json:"week"`
	Total  Traffic `json:"total"`
}

// StatsView is this device's traffic per device. Syncthing counts bytes per
// connection, not per pool; Note says so.
type StatsView struct {
	Devices []DeviceTraffic `json:"devices"`
	Note    string          `json:"note"`
}

// DayCount is the number of changes recorded in a pool on one local day,
// made on this device (Local) or received from others (Remote).
type DayCount struct {
	Day    string `json:"day"`
	Local  int    `json:"local"`
	Remote int    `json:"remote"`
}

// PoolStatsView is a pool's changes per day (last 7 days, oldest first) and
// its members' sync state.
type PoolStatsView struct {
	Pool    string       `json:"pool"`
	Days    []DayCount   `json:"days"`
	Members []MemberView `json:"members"`
}

// PoolEvent is one event from a pool's ledger, rendered for people (Phase-2
// spec §5a.4). Applied is false when the event did not change the pool's
// state when the logs were merged (Reason then says why). It never carries
// the pool secret or any other raw event data.
type PoolEvent struct {
	At         time.Time `json:"at"`
	Lamport    uint64    `json:"lamport"`
	Device     string    `json:"device"`
	DeviceName string    `json:"device_name,omitempty"`
	Type       string    `json:"type"`
	Text       string    `json:"text"`
	Applied    bool      `json:"applied"`
	Reason     string    `json:"reason,omitempty"`
}
