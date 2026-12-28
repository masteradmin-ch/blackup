// Package update finds and installs new releases of blackup on a client.
package update

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// Version is a release version. Builds in between are no Version.
type Version struct{ Major, Minor, Patch int }

var versionRE = regexp.MustCompile(`^v?(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

// Parse reads "vX.Y.Z" or "X.Y.Z". Anything else ("dev", "v0.5.2-3-gabc",
// "-dirty", "-rc1") is not a release: ok is false.
func Parse(s string) (v Version, ok bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	n := [3]int{}
	for i := range n {
		n[i], _ = strconv.Atoi(m[i+1]) // at most 6 digits
	}
	return Version{n[0], n[1], n[2]}, true
}

// Compare is negative if v is older than w, 0 if equal, else positive.
func (v Version) Compare(w Version) int {
	return cmp.Or(cmp.Compare(v.Major, w.Major), cmp.Compare(v.Minor, w.Minor), cmp.Compare(v.Patch, w.Patch))
}

// String is the release tag, "vX.Y.Z".
func (v Version) String() string { return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch) }

// Newer reports whether latest is a release after current; never for a
// build that is not a release.
func Newer(current, latest string) bool {
	c, ok1 := Parse(current)
	l, ok2 := Parse(latest)
	return ok1 && ok2 && l.Compare(c) > 0
}
