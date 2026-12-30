// Package versions lists earlier versions of files and folders (Syncthing's
// .stversions and borg archives) and restores them safely (Phase-3 spec §7a).
package versions

import (
	"path"
	"regexp"
	"time"

	"github.com/masteradmin-ch/blackup/internal/syncname"
)

const tagLayout = "20060102-150405"

// tagRE anchors the tag at the extension or the end of the name, like
// Syncthing's own parsing; "a~20261001-1000001.txt" is not a version name.
var tagRE = regexp.MustCompile(`~(\d{8}-\d{6})(\.[^.]*)?$`)

// VersionName is Syncthing's name for a version of orig kept at time at.
func VersionName(orig string, at time.Time) string {
	dir, file := path.Split(orig)
	ext := path.Ext(file)
	return dir + file[:len(file)-len(ext)] + "~" + at.Local().Format(tagLayout) + ext
}

// ParseVersionName undoes VersionName on a base name; only the tag directly
// before the extension counts, so earlier tag-like text stays part of the name.
func ParseVersionName(name string) (string, time.Time, bool) {
	l := tagRE.FindStringSubmatchIndex(name)
	if l == nil {
		return "", time.Time{}, false
	}
	at, err := time.ParseInLocation(tagLayout, name[l[2]:l[3]], time.Local)
	if err != nil {
		return "", time.Time{}, false
	}
	return name[:l[0]] + name[l[3]:], at, true
}

// CleanRel normalizes a path below the pool root and refuses anything that
// leaves it or points into Syncthing's own folders (see syncname.CleanRel).
func CleanRel(p string) (string, error) { return syncname.CleanRel(p) }
