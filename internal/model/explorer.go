package model

import "time"

// KeptVersion is one version Syncthing kept of a file, in the list of all of
// a pool (v0.8.0 explorer). Path is the file it belongs to; Exists says
// whether that file (or a link) is there now on the device that keeps the
// version. ID is local:… or hub:… as in FileVersion.
type KeptVersion struct {
	ID     string    `json:"id"`
	Path   string    `json:"path"`
	Stored time.Time `json:"stored"`         // when it was replaced or deleted
	Mtime  time.Time `json:"mtime,omitzero"` // missing if no answer can hold it
	Size   int64     `json:"size"`
	// Name is set for a version of a conflict copy of Path, as in FileVersion.
	Name   string `json:"name,omitempty"`
	Exists bool   `json:"exists"`
}

// CatalogueAnswer is the hub's answer to the operation catalogue: what its
// backup of a pool contains, and the versions Syncthing kept there. Unchanged
// means that the device named the current Revision, so Data is left out; Kept
// always comes. Without a backup of the pool Revision is empty. KeptIncomplete
// means that some of what was kept could not be read: Kept has gaps, or says
// Exists of a file that may be gone. LeftOut means that paths over the limits
// are missing in the catalogue.
type CatalogueAnswer struct {
	Revision       string        `json:"revision"`
	Unchanged      bool          `json:"unchanged"`
	Data           []byte        `json:"data,omitempty"` // of catalogue.Encode
	Kept           []KeptVersion `json:"kept"`
	KeptIncomplete bool          `json:"kept_incomplete,omitempty"`
	LeftOut        bool          `json:"left_out,omitempty"`
}

// Origins of a list of a pool's archives.
const (
	OriginOwn  = "own"  // this device's own backup
	OriginHub  = "hub"  // the last list the hub sent
	OriginNone = "none" // there is no list of archives
)

// Why the last attempt to get the hub's list failed.
const (
	ListNoHub       = "no-hub" // no hub is set up on this device
	ListUnreachable = "unreachable"
	ListSlow        = "slow"    // no answer in time
	ListHubOld      = "hub-old" // before v0.8.0
	ListTooLarge    = "too-large"
	ListRefused     = "refused" // the hub answered with an error
	ListBadAnswer   = "bad-answer"
)

// ListInfo says where a list of a pool's archives comes from and how current
// it is. With a Problem the list is the one from before it, if there is one.
type ListInfo struct {
	Origin string `json:"origin"`
	// AsOf is the time of the newest archive in the list whose contents are
	// known; it is missing without one.
	AsOf time.Time `json:"as_of,omitzero"`
	// Reachable: the hub answered the last attempt, be it with an error. Until
	// the first attempt since the daemon started it is false, with no Problem.
	// It is always true for the device's own backup, which needs no hub.
	Reachable bool `json:"reachable"`
	// Incomplete: archives or versions may exist that are not listed.
	Incomplete bool   `json:"incomplete"`
	Problem    string `json:"problem,omitempty"`
	// LeftOut: paths that are too long are not listed, though the backup has
	// them; Incomplete is set, too. OtherGaps then says that the list is
	// incomplete for another reason as well.
	LeftOut   bool `json:"left_out,omitempty"`
	OtherGaps bool `json:"other_gaps,omitempty"`
}

// StatesRequest asks for the states of a pool; Refresh asks the hub first
// whether it has a newer list, at most once a minute.
type StatesRequest struct {
	Pool    string `json:"pool"`
	Refresh bool   `json:"refresh,omitempty"`
}

// PoolState is a point in time at which the whole pool is known: one archive.
// ID is backup:…, as in FolderPoint.
type PoolState struct {
	ID   string    `json:"id"`
	Time time.Time `json:"time"`
}

// StatesView lists the states of a pool, the newest first. Archives whose
// contents are not known are left out.
type StatesView struct {
	Pool   string      `json:"pool"`
	PoolID string      `json:"pool_id"`
	States []PoolState `json:"states"`
	List   ListInfo    `json:"list"`
}

// BrowseRequest asks for the folder Dir ("" is the pool) as it is now, or as
// it was in the state At (a PoolState.ID). With Search it finds what is below
// Dir, at any depth, and has the text in its path from there: the whole pool
// with Dir "". Deleted adds what is no longer there. Offset skips rows of a
// folder; a search has no pages.
type BrowseRequest struct {
	Pool    string `json:"pool"`
	Dir     string `json:"dir"`
	At      string `json:"at,omitempty"`
	Search  string `json:"search,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
	Offset  int    `json:"offset,omitempty"`
}

// Values of BrowseEntry.Status.
const (
	StatusHere    = "here"    // on this device; in a past state: it was there
	StatusDeleted = "deleted" // it was there before
	StatusMissing = "missing" // in the pool, but not on this device yet
)

// BrowseEntry is one row of a folder or one hit. Path is exact: names that
// look alike can be two rows, so ask further with this path. Size is for files
// and links, Files (the number below it) for folders; Mtime is missing if it is
// not known. For something deleted these are the last known values, and at most
// one of DeletedAt (when) and DeletedBefore (the first state without it) is
// set: with neither, only that it is deleted is known. Files may count what this
// device ignores and another member still shares.
type BrowseEntry struct {
	Name          string     `json:"name"`
	Path          string     `json:"path"`
	Kind          string     `json:"kind"` // KindFile, KindDir or KindLink
	Mtime         time.Time  `json:"mtime,omitzero"`
	Size          int64      `json:"size"`
	Files         int        `json:"files"`
	Status        string     `json:"status"`
	DeletedAt     *time.Time `json:"deleted_at,omitempty"`
	DeletedBefore *time.Time `json:"deleted_before,omitempty"`
}

// BrowseView is a page of a folder, or the first hits of a search: folders
// first, then by name. More says that rows follow. Total counts the rows of all
// pages; a search with More has more hits than Total. Bytes and Files are all
// that exists below Dir; they too may count what this device ignores and another
// member still shares.
type BrowseView struct {
	Dir     string        `json:"dir"`
	At      string        `json:"at"`
	Entries []BrowseEntry `json:"entries"`
	Total   int           `json:"total"`
	More    bool          `json:"more"`
	Bytes   int64         `json:"bytes"`
	Files   int           `json:"files"`
}

// PathHistoryRequest asks for the versions of a file, or for the states in which
// a folder changed. Both come in pages; Offset skips entries.
type PathHistoryRequest struct {
	Pool   string `json:"pool"`
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"`
}

// PathHistoryEntry is one version of a file, with the time it was changed, or one
// state of a folder, with the time of the state and what was below it. The
// same version in several places is one entry, for the nearest. Reachable says
// whether its contents can be had now: false for what only the hub has while
// it does not answer.
type PathHistoryEntry struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Kind is what this version is; the path can be something else now.
	Kind    string    `json:"kind" tstype:"string | undefined"`
	Time    time.Time `json:"time"`
	Size    int64     `json:"size"`
	Files   int       `json:"files"`
	Current bool      `json:"current"`
	// Name is set for a version of a conflict copy, as in FileVersion.
	Name      string `json:"name,omitempty"`
	Reachable bool   `json:"reachable"`
}

// PathHistoryView is the history of a path, the newest first. Kind is what the path
// is now, or was last; KindMissing if nothing is known. A file that was a
// folder for a while has only its versions as a file, and the reverse.
type PathHistoryView struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
	// There: something is at the path on this device now, whatever page this is.
	There   bool               `json:"there" tstype:"boolean | undefined"`
	Entries []PathHistoryEntry `json:"entries"`
	More    bool               `json:"more"`
}

// RestorePreview says what a restore would do, without doing it. It is made
// from the lists of versions and the disk, both of which can change until the
// restore runs: its summary says what was done.
//
// Dirs counts the folders that the restore would create.
//
// Back, Changed and Unchanged count files and links: those that are not there
// now, those that get another content, and those that are the same version
// already. Refused counts what the restore would skip, Reasons names the first
// 50 of these as RestoreSummary.Skipped does, and RefusedEntries the same ones
// with a code for the reason. The following is only told of a
// restore in place: Stay counts the files and links at or below the paths that
// the version does not have, so that they remain; NewerKept those files below
// a folder of which there is a kept version newer than the one from the backup.
type RestorePreview struct {
	Back      int      `json:"back"`
	Changed   int      `json:"changed"`
	Unchanged int      `json:"unchanged"`
	Dirs      int      `json:"dirs"`
	Stay      int      `json:"stay"`
	Refused   int      `json:"refused"`
	Reasons   []string `json:"reasons"`

	RefusedEntries []SkippedEntry `json:"refused_entries" tstype:"SkippedEntry[] | undefined"`

	NewerKept int `json:"newer_kept"`
	// Bytes is what will be written, FreeBytes what is free where it goes; -1 if
	// that is not known. Fits is false if the restore would be refused for want
	// of space: it also wants a reserve. It is true if FreeBytes is not known.
	Bytes     int64 `json:"bytes"`
	FreeBytes int64 `json:"free_bytes"`
	Fits      bool  `json:"fits"`
	// Reachable: the version can be had now, as far as the last answer of the
	// hub tells. It is always true for what this device has.
	Reachable bool `json:"reachable"`
	// KeepVersionsS is how long the pool keeps a replaced file, in seconds; 0:
	// it is kept, but nothing ever cleans it up.
	KeepVersionsS int  `json:"keep_versions_s"`
	InSync        bool `json:"in_sync"`
	Paused        bool `json:"paused"`
	Conflicts     int  `json:"conflicts"` // copies in the whole pool, as last counted
	// Name is the name that a copy beside the original gets; empty for other
	// restores, and if there would be no copy because nothing can be restored.
	Name string `json:"name"`
}

// Values of RestoreJob.State.
const (
	RestoreRunning   = "running"
	RestoreDone      = "done"
	RestoreFailed    = "failed"
	RestoreCancelled = "cancelled"
)

// RestoreJob is a restore that runs in the daemon: the one of a pool that runs
// now, or else the last one since the daemon started. Without one State is
// empty. Files counts the files written so far. Summary comes at the end; after
// a failure or a cancel it says what was done until then, and is missing if that
// is nothing. Error is set for a failed one, and ErrorCode if there is a code for
// it: one of the Code constants.
//
// Name is the path that is restored if that is not the one in Request: the
// version of a conflict copy comes back under the name of that copy.
type RestoreJob struct {
	ID       string          `json:"id"`
	Pool     string          `json:"pool"`
	State    string          `json:"state"`
	Request  RestoreRequest  `json:"request"`
	Started  time.Time       `json:"started,omitzero"`
	Finished *time.Time      `json:"finished,omitempty"`
	Files    int             `json:"files"`
	Summary  *RestoreSummary `json:"summary,omitempty"`
	Error    string          `json:"error,omitempty"`

	ErrorCode string `json:"error_code,omitempty"`
	Name      string `json:"name,omitempty"`
}

// RestoreCancelRequest ends the running RestoreJob of a pool.
type RestoreCancelRequest struct {
	Pool string `json:"pool"`
}
