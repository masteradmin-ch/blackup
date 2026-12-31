// Package syncthing talks to the Syncthing instance blackup owns: its REST
// API (Client) and its process (Supervisor).
package syncthing

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Device struct {
	DeviceID  string   `json:"deviceID"`
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Paused    bool     `json:"paused"`
}

type FolderDevice struct {
	DeviceID string `json:"deviceID"`
}

type Versioning struct {
	Type             string            `json:"type"`
	Params           map[string]string `json:"params"`
	CleanupIntervalS int               `json:"cleanupIntervalS"`
	FSPath           string            `json:"fsPath"`
	FSType           string            `json:"fsType"`
}

type Folder struct {
	ID               string         `json:"id"`
	Label            string         `json:"label"`
	Path             string         `json:"path"`
	Type             string         `json:"type"`
	Devices          []FolderDevice `json:"devices"`
	FSWatcherEnabled bool           `json:"fsWatcherEnabled"`
	FSWatcherDelayS  float64        `json:"fsWatcherDelayS"`
	RescanIntervalS  int            `json:"rescanIntervalS"`
	Paused           bool           `json:"paused"`
	Versioning       Versioning     `json:"versioning"`
	// MaxConflicts is the number of conflict copies kept per file: -1
	// keeps all, 0 none. Syncthing defaults it to 10 when omitted.
	MaxConflicts int `json:"maxConflicts"`
	// IgnoreDelete makes the folder ignore deletions announced by other
	// devices (local deletions are still announced).
	IgnoreDelete bool `json:"ignoreDelete"`
}

type PendingDevice struct {
	Time    time.Time `json:"time"`
	Name    string    `json:"name"`
	Address string    `json:"address"`
}

type PendingFolderOffer struct {
	Time  time.Time `json:"time"`
	Label string    `json:"label"`
}

type PendingFolder struct {
	OfferedBy map[string]PendingFolderOffer `json:"offeredBy"`
}

type FolderStatus struct {
	State string `json:"state"`
	// StateChanged is when State last changed, cut to the second; zero while
	// the folder is paused.
	StateChanged time.Time `json:"stateChanged"`
	Error        string    `json:"error"`
	GlobalFiles  int       `json:"globalFiles"`
	// GlobalDirectories and GlobalSymlinks count the other kinds of items
	// in the global state (GlobalFiles only counts files).
	GlobalDirectories int   `json:"globalDirectories"`
	GlobalSymlinks    int   `json:"globalSymlinks"`
	NeedFiles         int   `json:"needFiles"`
	GlobalBytes       int64 `json:"globalBytes"`
	InSyncBytes       int64 `json:"inSyncBytes"`
	NeedBytes         int64 `json:"needBytes"`
	// NeedTotalItems also counts needed deletes and directories, which
	// NeedFiles and NeedBytes miss.
	NeedTotalItems int `json:"needTotalItems"`
	// PullErrors counts what FolderErrors lists.
	PullErrors int `json:"pullErrors"`
	// What this device has, without what it ignores.
	LocalFiles       int `json:"localFiles"`
	LocalDirectories int `json:"localDirectories"`
	LocalSymlinks    int `json:"localSymlinks"`
}

// FolderError is what Syncthing could not do with one path of a folder.
type FolderError struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

// Completion is /rest/db/completion for one folder and device.
type Completion struct {
	Completion float64 `json:"completion"`
	NeedBytes  int64   `json:"needBytes"`
	NeedItems  int     `json:"needItems"`
	// RemoteState is RemoteStateValid while the device is connected and
	// shares the folder, else e.g. "notSharing", "paused" or "unknown".
	RemoteState string `json:"remoteState"`
}

// RemoteStateValid is Completion.RemoteState of a connected device that
// shares the folder.
const RemoteStateValid = "valid"

// NeedFile is one entry of Syncthing's need lists (db/need, db/remoteneed).
// Type is "file", "dir" or "symlink": Syncthing 2.1.3 sends a protobuf enum
// name (FILE_INFO_TYPE_FILE, spec §9), which UnmarshalJSON maps. All other
// fields Syncthing sends are ignored.
type NeedFile struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Deleted  bool      `json:"deleted"`
	Type     string    `json:"type"`
}

// UnmarshalJSON decodes a need entry and maps its type enum.
func (f *NeedFile) UnmarshalJSON(b []byte) error {
	type plain NeedFile
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*f = NeedFile(p)
	f.Type = fileType(f.Type)
	return nil
}

// fileType maps Syncthing's FILE_INFO_TYPE_* enum to file, dir or symlink;
// an unknown enum value becomes its lower-cased suffix, anything else is
// kept as it is.
func fileType(t string) string {
	const prefix = "FILE_INFO_TYPE_"
	s, ok := strings.CutPrefix(t, prefix)
	switch {
	case !ok:
		return t
	case s == "FILE":
		return "file"
	case s == "DIRECTORY":
		return "dir"
	case strings.HasPrefix(s, "SYMLINK"):
		return "symlink"
	}
	return strings.ToLower(s)
}

// TreeEntry is one name in a folder's tree (db/browse). Type is as in
// NeedFile. Modified has nanoseconds; for a symlink it is 1970 and Size 0.
type TreeEntry struct {
	Name     string      `json:"name"`
	Modified time.Time   `json:"modTime"`
	Size     int64       `json:"size"`
	Type     string      `json:"type"`
	Children []TreeEntry `json:"children"`
}

func mapTypes(es []TreeEntry) {
	for i := range es {
		es[i].Type = fileType(es[i].Type)
		mapTypes(es[i].Children)
	}
}

// NeedPage is one page of db/need. Syncthing pages over the concatenation
// progress, queued, rest.
type NeedPage struct {
	Progress []NeedFile `json:"progress"`
	Queued   []NeedFile `json:"queued"`
	Rest     []NeedFile `json:"rest"`
}

// Connection is one device's entry in /rest/system/connections. The byte
// counters count since the connection was established: Syncthing resets
// them to 0 on a disconnect (and on its own restart), see spec §9.1.
type Connection struct {
	Connected     bool   `json:"connected"`
	Address       string `json:"address"`
	InBytesTotal  int64  `json:"inBytesTotal"`
	OutBytesTotal int64  `json:"outBytesTotal"`
	// StartedAt is when the current connection was established.
	StartedAt time.Time `json:"startedAt"`
}

type DeviceStat struct {
	LastSeen time.Time `json:"lastSeen"`
}

type Event struct {
	ID   int             `json:"id"`
	Type string          `json:"type"`
	Time time.Time       `json:"time"`
	Data json.RawMessage `json:"data"`
}

// FileInfo is what this device's Syncthing database records for one file.
type FileInfo struct {
	Name string `json:"name"`
	// ModifiedBy is the short ID of the device that made this version.
	ModifiedBy string    `json:"modifiedBy"`
	Modified   time.Time `json:"modified"`
	Size       int64     `json:"size"`
	Deleted    bool      `json:"deleted"`
	Invalid    bool      `json:"invalid"`
	Ignored    bool      `json:"ignored"`
	// Version is the file's version vector, "<short ID>:<counter>" per
	// device that ever changed it.
	Version []string `json:"version"`
}

// None reports whether this device has no record of the file: Syncthing sends an
// empty one if others have it.
func (f FileInfo) None() bool { return f.Name == "" && len(f.Version) == 0 }

// ChangedAt is when the device shortID last changed the file, in Unix
// seconds by that device's clock: Syncthing sets a device's counter to the
// time of its change (or one more than before, if that is later). ok is false
// if the device never changed it.
func (f FileInfo) ChangedAt(shortID string) (unix int64, ok bool) {
	for _, c := range f.Version {
		if id, n, found := strings.Cut(c, ":"); found && id == shortID {
			unix, err := strconv.ParseInt(n, 10, 64)
			return unix, err == nil
		}
	}
	return 0, false
}

// FirstChangedAt is the earliest of all devices' ChangedAt; for a file nobody
// changed since it was made, that is when it was made.
func (f FileInfo) FirstChangedAt() (unix int64, ok bool) {
	for _, c := range f.Version {
		id, _, _ := strings.Cut(c, ":")
		n, valid := f.ChangedAt(id)
		if !valid {
			return 0, false
		}
		if !ok || n < unix {
			unix, ok = n, true
		}
	}
	return unix, ok
}

// HTTPError is returned for non-2xx responses.
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("syncthing API: HTTP %d: %s", e.Status, e.Body)
}
