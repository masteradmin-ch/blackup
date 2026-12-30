// Package syncname recognizes Syncthing's special file names: conflict copies
// (".sync-conflict-" files), the temp files of a download in progress and
// paths into its own folders (CleanRel). It is a leaf, so that
// internal/conflict (resolving copies), internal/versions (listing the
// versions a resolve kept) and internal/catalogue (checking paths) can use it.
package syncname

import (
	"errors"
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

// Limits of what a list of files may name and a restore writes. They are the
// same wherever a list is made, sent, received or used: otherwise a device
// would refuse what an honest hub sends. The work for a path grows with them.
const (
	MaxPath   = 4096 // bytes of a path (PATH_MAX), also of a link's target
	MaxLevels = 512  // names in a path
	// MaxFolders is how many folders a sorted list may name in its paths. In a
	// list made from files that exist each of them is an entry of its own, so
	// only a made-up list has more folders than entries.
	MaxFolders = 2_000_000
)

// Fits reports whether a path is within the limits.
func Fits(rel string) bool {
	return len(rel) <= MaxPath && strings.Count(rel, "/") < MaxLevels && strings.IndexByte(rel, 0) < 0
}

// ValidRel accepts a path below the pool in its clean form only, and within the
// limits.
func ValidRel(rel string) bool {
	if rel == "" || !Fits(rel) {
		return false
	}
	clean, err := CleanRel(rel)
	return err == nil && clean == rel
}

// NewFolders counts the folders on the way to rel that are not on the way to
// prev, the path before it in a list sorted by bytes. Over the whole list each
// folder is counted once.
func NewFolders(prev, rel string) int {
	same := 0
	for same < len(prev) && same < len(rel) && prev[same] == rel[same] {
		same++
	}
	return strings.Count(rel[same:], "/")
}

// CleanRel normalizes a path below the pool root and refuses anything that
// leaves it or points into Syncthing's own folders.
func CleanRel(p string) (string, error) {
	if strings.HasPrefix(p, "/") {
		return "", errors.New("use a path relative to the pool folder")
	}
	// Any ".." is refused, even one that would stay inside after cleaning
	// ("a/../../x" means the user wanted out of the pool). Paths may come from
	// other devices, so nothing is allocated per segment.
	for seg := range strings.SplitSeq(p, "/") {
		if seg == ".." {
			return "", errors.New("path must not contain a parent reference (..)")
		}
	}
	c := path.Clean("/" + p)[1:]
	first, _, _ := strings.Cut(c, "/")
	if first == ".stversions" || first == ".stfolder" {
		return "", errors.New("path points into Syncthing's own folders")
	}
	return c, nil
}
