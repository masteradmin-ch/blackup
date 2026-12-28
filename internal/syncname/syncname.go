// Package syncname recognizes Syncthing's special file names: conflict copies
// (".sync-conflict-" files) and the temp files of a download in progress. It
// is a leaf, so that both internal/conflict (resolving copies) and
// internal/versions (listing the versions a resolve kept) can use it.
package syncname

import (
	"path"
	"regexp"
	"strings"
	"time"
)

// marker matches the conflict suffix Syncthing inserts before the extension.
var marker = regexp.MustCompile(`\.sync-conflict-\d{8}-\d{6}-([A-Z0-9]{7})`)

// madeAt matches the time in the last conflict suffix.
var madeAt = regexp.MustCompile(`.*\.sync-conflict-(\d{8}-\d{6})-[A-Z0-9]{7}`)

// ConflictTime is the time in the name of a conflict copy: when the copy was
// made, in the local time of the device that made it (the name does not say
// which zone), read here as this device's local time.
func ConflictTime(rel string) (time.Time, bool) {
	m := madeAt.FindStringSubmatch(path.Base(rel))
	if m == nil {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation("20060102-150405", m[1], time.Local)
	return t, err == nil
}

// Conflict splits a slash-separated relative path of a conflict copy into the
// path of the file it conflicts with (current) and the short ID of the device
// whose version won and kept the name. Only the base name is inspected; the
// directory part is kept unchanged. For a copy of a copy, only the last marker is removed, so
// current is exactly one level up. ok is false for non-conflict names and for
// a bare marker name (nothing left of the base name), and for a Syncthing temp file (a copy still in transit is not a copy yet).
func Conflict(rel string) (current, shortID string, ok bool) {
	dir, base := path.Split(rel)
	if IsTemp(base) {
		return "", "", false
	}
	matches := marker.FindAllStringSubmatchIndex(base, -1)
	if len(matches) == 0 {
		return "", "", false
	}
	m := matches[len(matches)-1]
	stem := base[:m[0]] + base[m[1]:]
	if stem == "" { // a bare marker name has no file it could conflict with
		return "", "", false
	}
	return dir + stem, base[m[2]:m[3]], true
}

// IsTemp reports whether the base name is a file Syncthing is still
// downloading (".syncthing.<name>.tmp", or "~syncthing~<name>.tmp").
func IsTemp(name string) bool {
	return strings.HasSuffix(name, ".tmp") && (strings.HasPrefix(name, ".syncthing.") || strings.HasPrefix(name, "~syncthing~"))
}
