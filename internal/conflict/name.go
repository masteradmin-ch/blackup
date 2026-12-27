// Package conflict finds and resolves Syncthing conflict copies
// (".sync-conflict-" files) inside a pool folder.
package conflict

import (
	"path"
	"strings"

	"github.com/masteradmin-ch/blackup/internal/borg"
	"github.com/masteradmin-ch/blackup/internal/syncname"
)

// Parse splits a slash-separated relative path of a conflict copy into the
// path of the file it conflicts with (current) and the short ID of the device
// that produced the copy (see syncname.Conflict; Syncthing temp files are
// not conflict copies). ok is false for non-conflict names.
func Parse(rel string) (current, shortID string, ok bool) {
	return syncname.Conflict(rel)
}

// Internal reports whether a copy or its current file is one of Syncthing's
// own files (.stfolder, .stversions, the root .stignore, temp files). Such a
// pair is never listed, shown or resolved: taking a peer's
// ".stignore.sync-conflict-…" would install its ignore patterns here.
func Internal(copy, current string) bool {
	for _, p := range []string{copy, current} {
		if borg.IsInternal(p) || syncname.IsTemp(path.Base(p)) {
			return true
		}
	}
	return false
}

// Excluded reports whether a listed name below the pool (relative,
// slash-separated) must stay out of the conflict list: a Syncthing temp
// file, or a conflict copy of one of Syncthing's own files.
func Excluded(rel string) bool {
	if syncname.IsTemp(path.Base(rel)) || borg.IsInternal(rel) {
		return true
	}
	current, _, ok := Parse(rel)
	return ok && Internal(rel, current)
}

// OriginName returns the name of the member whose device ID starts with
// shortID (members maps full device ID to name), or shortID if none matches.
func OriginName(shortID string, members map[string]string) string {
	for id, name := range members {
		if strings.HasPrefix(id, shortID) {
			return name
		}
	}
	return shortID
}
