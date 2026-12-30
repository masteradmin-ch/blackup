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
// one path, not the whole pool. NewFolder goes with To: the restore
// makes that folder itself, and fails if there is something with its name.
type RestoreRequest struct {
	Pool    string     `json:"pool"`
	Paths   []string   `json:"paths"`
	Version string     `json:"version,omitempty"`
	At      *time.Time `json:"at,omitempty"`
	To      string     `json:"to,omitempty"`
	InPlace bool       `json:"in_place,omitempty"`
	Beside  bool       `json:"beside,omitempty"`

	NewFolder bool `json:"new_folder,omitempty"`
}

// RestoreSummary is what a restore did (Phase-3 spec §7a.5): where it wrote,
// how much, and which entries it skipped and why. With Beside, Target is the
// copy itself; it is empty if nothing could be restored, so that there is none.
// Unchanged counts the files and links that a restore in place did not write,
// because they are the same version already. Skipped has the first
// lines, up to MaxSkipped and MaxSkippedBytes; if there were more, SkippedTotal
// counts all. SkippedEntries
// are the same entries as Skipped, with a code for the reason.
// PoolFolderMissing says that a restore with a time could not look at the pool
// folder: the versions on this device were not considered, so what was restored
// may be older than what the folder has.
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

	SkippedEntries []SkippedEntry `json:"skipped_entries" tstype:"SkippedEntry[] | undefined"`

	PoolFolderMissing bool `json:"pool_folder_missing,omitempty"`
}

// MaxSkipped is how many lines RestoreSummary.Skipped has at most.
const MaxSkipped = 1000

// MaxSkippedBytes is how many bytes the texts of Skipped and SkippedEntries have
// together at most.
const MaxSkippedBytes = 1 << 20

// SkippedEntry is an entry that a restore leaves out. Code is one of the Skip
// codes, or empty if none fits; Text is the reason in words. Both texts are as
// in Line.
type SkippedEntry struct {
	Path string `json:"path"`
	Code string `json:"code"`
	Text string `json:"text"`
}

// Line is the entry as RestoreSummary.Skipped and RestorePreview.Reasons have it.
func (e SkippedEntry) Line() string { return e.Path + ": " + e.Text }

// size is how many bytes the entry has in both lists.
func (e SkippedEntry) size() int { return 2*(len(e.Path)+len(e.Text)) + len(": ") }

// Values of SkippedEntry.Code, besides CodeDiskFull.
const (
	SkipLinkOutside  = "link_outside"   // a link that leads out of the pool, or of the restore
	SkipFolderThere  = "folder_there"   // a folder has the name of the file or link
	SkipNoFolder     = "no_folder"      // something other than a folder has the name of the folder
	SkipBelow        = "below_other"    // a folder on the way to it is a link or a file
	SkipNoPermission = CodeNoPermission // reading or writing it is not allowed
	SkipUnsupported  = "unsupported"    // neither file, folder nor symlink, or a further hard link
	SkipTooLong      = "too_long"       // the name or the path is too long
	SkipInternal     = "internal"       // one of Syncthing's own files
)

// Skip adds entries to those skipped, of which there were n. The first that has
// no room and all after it are only counted.
func (s *RestoreSummary) Skip(n int, entries ...SkippedEntry) {
	total := s.SkippedCount() + n
	if s.SkippedTotal == 0 {
		size := 0
		for _, e := range s.SkippedEntries {
			size += e.size()
		}
		for _, e := range entries {
			if size += e.size(); size > MaxSkippedBytes || len(s.Skipped) == MaxSkipped {
				break
			}
			s.Skipped = append(s.Skipped, e.Line())
			s.SkippedEntries = append(s.SkippedEntries, e)
		}
	}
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
