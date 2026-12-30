package model

import (
	"errors"
	"time"
)

// ErrHubUnreachable marks a hub that could not be asked at all (ssh could
// not connect, or no answer in time), as opposed to a hub that answered
// with an error. Where it reaches a client as an error of its own (the
// hub's backup view), it is KindConflict with CodeHubUnreachable.
var ErrHubUnreachable = errors.New("hub not reachable")

const (
	SourceCurrent = "current"
	SourceLocal   = "local"
	SourceHub     = "hub"
	SourceBackup  = "backup"

	KindFile    = "file"
	KindDir     = "dir"
	KindLink    = "link" // a symbolic link; only the explorer tells it from a file
	KindMissing = "missing"
)

// FileVersion is one version of a file (Phase-3 spec §7a.2). For backups,
// First/Last/Archives say which archives hold this same content.
type FileVersion struct {
	ID       string    `json:"id"`
	Source   string    `json:"source"`
	Mtime    time.Time `json:"mtime"`
	Size     int64     `json:"size"`
	Replaced time.Time `json:"replaced,omitzero"`
	First    time.Time `json:"first,omitzero"`
	Last     time.Time `json:"last,omitzero"`
	Archives int       `json:"archives,omitempty"`
	// Name is set when the version is not of the listed file itself but of
	// a conflict copy of it that a resolve kept (pool-relative path):
	// restoring it brings it back under this name, as a conflict copy.
	Name string `json:"name,omitempty"`
}

// FolderPoint is a point in time with a consistent state of a folder.
type FolderPoint struct {
	ID     string    `json:"id"`
	Source string    `json:"source"`
	Time   time.Time `json:"time"`
	Files  int       `json:"files"`
	Bytes  int64     `json:"bytes"`
}

type VersionsRequest struct {
	Pool string `json:"pool"`
	Path string `json:"path"`
}

type VersionsView struct {
	Pool   string        `json:"pool"`
	PoolID string        `json:"pool_id"`
	Path   string        `json:"path"`
	Kind   string        `json:"kind"`
	Files  []FileVersion `json:"files"`
	Points []FolderPoint `json:"points"`
	Notes  []string      `json:"notes"`
	// HubUnknown is set if the hub's versions could not be had: the words with
	// which a restore by time is refused then.
	HubUnknown string `json:"hub_unknown,omitempty"`
}

// RestoreRequest restores paths of a pool (Phase-3 spec §7a.5): exactly one
// of Version and At; To (absolute, new or empty), InPlace, Beside or none of
// them (a new folder below the restore folder). Beside puts a copy next to the
// original, with the version's time in its name; it needs Version and exactly
// one path, not the whole pool.
type RestoreRequest struct {
	Pool    string     `json:"pool"`
	Paths   []string   `json:"paths"`
	Version string     `json:"version,omitempty"`
	At      *time.Time `json:"at,omitempty"`
	To      string     `json:"to,omitempty"`
	InPlace bool       `json:"in_place,omitempty"`
	Beside  bool       `json:"beside,omitempty"`
}

// RestoreSummary is what a restore did (Phase-3 spec §7a.5): where it wrote,
// how much, and which entries it skipped and why. With Beside, Target is the
// copy itself; it is empty if nothing could be restored, so that there is none.
// Unchanged counts the files and links that a restore in place did not write,
// because they are the same version already. Skipped has the first
// MaxSkipped lines; if there were more, SkippedTotal counts all.
type RestoreSummary struct {
	Target       string   `json:"target"`
	Source       string   `json:"source"`
	Files        int      `json:"files"`
	Dirs         int      `json:"dirs"`
	Links        int      `json:"links"`
	Replaced     int      `json:"replaced"`
	Unchanged    int      `json:"unchanged"`
	Bytes        int64    `json:"bytes"`
	Skipped      []string `json:"skipped"`
	SkippedTotal int      `json:"skipped_total,omitempty"`
}

// MaxSkipped is how many lines RestoreSummary.Skipped has at most.
const MaxSkipped = 1000

// Skip adds lines to Skipped, of which there were n.
func (s *RestoreSummary) Skip(n int, lines ...string) {
	total := s.SkippedCount() + n
	s.Skipped = append(s.Skipped, lines[:min(len(lines), max(0, MaxSkipped-len(s.Skipped)))]...)
	if s.SkippedTotal = 0; total > len(s.Skipped) {
		s.SkippedTotal = total
	}
}

// SkippedCount is how many entries were skipped, also those not in Skipped.
func (s RestoreSummary) SkippedCount() int { return max(len(s.Skipped), s.SkippedTotal) }

// RemoteRequest is what a client asks its hub over ssh (Phase-3 spec
// §7a.6). Op is one of versions (Pool, Path), catalogue (Pool,
// Revision: the one this device has, if any), export (Pool, Paths, Version
// hub:… or backup:…), alarms, alarm-history (Since), ack (AlarmID or All),
// backup-info and backup-set (Pool, Patch); remote.Decode refuses every
// other field. At is reserved: a client resolves
// --at itself and always names the version.
type RemoteRequest struct {
	Op      string               `json:"op"`
	Pool    string               `json:"pool,omitempty"`
	Path    string               `json:"path,omitempty"`
	Paths   []string             `json:"paths,omitempty"`
	Version string               `json:"version,omitempty"`
	At      *time.Time           `json:"at,omitempty"`
	AlarmID string               `json:"alarm_id,omitempty"`
	All     bool                 `json:"all,omitempty"`
	Since   time.Time            `json:"since,omitzero"`
	Patch   *BackupSettingsPatch `json:"patch,omitempty"` // backup-set (Phase-4 spec §4.3)
	// Revision is left out when empty: older hubs do not know the field.
	Revision string `json:"revision,omitempty"`
}

// RemoteView is `blackup backup remote show`: the hub this device asks, its
// restore key and the authorized_keys line for the hub.
type RemoteView struct {
	Configured         bool   `json:"configured"`
	Target             string `json:"target,omitempty"`
	KeyFile            string `json:"key_file"`
	PublicKey          string `json:"public_key,omitempty"`
	Device             string `json:"device"`
	AuthorizedKeysLine string `json:"authorized_keys_line,omitempty"`
}
