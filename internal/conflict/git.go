package conflict

import "strings"

// Classes of files inside a Git repository's .git (see GitClass).
const (
	GitIndex    = "index"
	GitInternal = "internal"
)

// GitClass tells whether rel (relative, slash-separated) is one of Git's own
// files: GitIndex for a repository's .git/index, where dropping a version
// costs at most a new `git add`, GitInternal for everything else at or below
// a .git (refs, HEAD, packed-refs, …), where taking or dropping a version can
// hide commits, and "" for any other file.
func GitClass(rel string) string {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if p != ".git" {
			continue
		}
		if i == len(parts)-2 && parts[i+1] == "index" {
			return GitIndex
		}
		return GitInternal
	}
	return ""
}
