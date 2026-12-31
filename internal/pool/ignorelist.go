package pool

import (
	"slices"
	"strings"
)

// A line of the ignore list has up to three forms: as the pool's log stores it,
// as the user sees it, and as it stands in .stignore. They differ in "(?d)",
// which lets Syncthing delete ignored files that are in the way when a folder is
// deleted elsewhere. Up to v0.8.0 nearly every stored line has it. The log is
// left as it is, so that nothing is migrated and older devices go on reading it.

// SoftwareIgnores are the build folders of software projects. They are not in
// the list of every new pool: a folder of photos can have such a name, too.
var SoftwareIgnores = []string{"build", "dist", "target"}

// throwaway are the names whose contents nobody misses. Only these keep "(?d)".
var throwaway = map[string]bool{
	"node_modules": true, "__pycache__": true, ".cache": true, ".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true,
	".gradle": true, ".next": true, ".venv": true, "venv": true, ".DS_Store": true, "Thumbs.db": true, "*.swp": true,
}

const deletable = "(?d)"

// cutDeletable takes every "(?d)" away that stands among the leading "!" and
// "(?x)" of a line, and reports whether there was one. A second one is no flag
// for Syncthing, but would become one if only the first went away.
func cutDeletable(line string) (rest string, had bool) {
	line = strings.TrimSpace(line)
	flags := ""
	for {
		switch {
		case strings.HasPrefix(line, deletable):
			line, had = strings.TrimSpace(line[len(deletable):]), true
		case strings.HasPrefix(line, "!"):
			flags, line = flags+line[:1], line[1:]
		case len(line) >= 4 && strings.HasPrefix(line, "(?") && line[3] == ')':
			flags, line = flags+line[:4], line[4:]
		default:
			return flags + line, had
		}
	}
}

// shownPattern is a stored line as the user sees it, without "(?d)".
func shownPattern(stored string) string {
	line, _ := cutDeletable(stored)
	return line
}

// diskPattern is a stored line as it stands in .stignore: "(?d)" stays only in
// front of a throwaway name. It leaves its own result as it is.
func diskPattern(stored string) string {
	line, had := cutDeletable(stored)
	if had && throwaway[line] {
		return deletable + line
	}
	return line
}

// diskContent is the content of an ignore file with every line in the form of
// today. For a file that v0.8.0 wrote, this is what is written now for the same
// list.
func diskContent(content string) string {
	lines := strings.Split(content, "\n")
	for i, l := range lines {
		lines[i] = diskPattern(l)
	}
	return strings.Join(lines, "\n")
}

// shownList is a list as the user sees it. Lines that show the same are there
// once. It is never nil.
func shownList(stored []string) []string {
	out := []string{}
	for _, l := range stored {
		if s := shownPattern(l); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// mergePatterns is what to store when the user, who sees stored as shownList,
// wants given: a line that shows the same as a stored one becomes that stored
// line, any other goes in without "(?d)". A list that shows no change is
// stored, with its doubles.
func mergePatterns(stored, given []string) []string {
	want := shownList(given)
	if slices.Equal(want, shownList(stored)) {
		return slices.Clone(stored)
	}
	for i, s := range want {
		if j := slices.IndexFunc(stored, func(l string) bool { return shownPattern(l) == s }); j >= 0 {
			want[i] = stored[j]
		}
	}
	return want
}
