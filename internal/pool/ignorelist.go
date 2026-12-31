package pool

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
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

const (
	deletable = "(?d)"
	// Syncthing reads a line that begins like this, in just this spelling, as
	// an order and not as a pattern. Behind a "(?d)" it is a pattern.
	includeLine = "#include"
	escapeLine  = "#escape"
)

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
	switch {
	case !had:
		return line
	case throwaway[line]:
		return deletable + line
	case strings.HasPrefix(line, includeLine), strings.HasPrefix(line, escapeLine):
		// The name of a file, which would become an order without its "(?d)".
		// This means the same, unless "*" is the escape character, and Syncthing
		// never takes a line that begins with "**/" for an order.
		return "**/" + line
	}
	return line
}

// setsEscape reports whether Syncthing takes line as a valid "#escape=" line.
func setsEscape(line string) bool {
	rest, ok := strings.CutPrefix(line, escapeLine)
	if !ok {
		return false
	}
	char, ok := strings.CutPrefix(strings.TrimSpace(rest), "=")
	return ok && utf8.RuneCountInString(strings.TrimSpace(char)) == 1
}

// checkEscape refuses a list, in stored form, with an "#escape" line for which
// Syncthing would refuse the whole file, on every device of the pool.
func checkEscape(stored []string) error {
	seen := false
	for i, l := range stored {
		disk := diskPattern(l)
		switch {
		case !strings.HasPrefix(disk, escapeLine):
		case !setsEscape(disk):
			return model.Errorf(model.KindUsage, "a line that begins with #escape must read #escape= and one character: %q; for a file of that name write **/ in front of it", disk)
		case seen || hasPattern(stored[:i]):
			return model.Errorf(model.KindUsage, "%q must stand before all patterns, and only once", disk)
		default:
			seen = true
		}
	}
	return nil
}

// hasPattern reports whether one of the stored lines is a pattern in .stignore,
// and not a comment or an order.
func hasPattern(stored []string) bool {
	return slices.ContainsFunc(stored, func(l string) bool {
		disk := diskPattern(l)
		return disk != "" && !strings.HasPrefix(disk, "//") && !strings.HasPrefix(disk, includeLine) && !strings.HasPrefix(disk, escapeLine)
	})
}

// diskContent is the content of an ignore file with every line in the form of
// today. For a file that v0.8.0 wrote, this is what is written now for the same
// list.
func diskContent(content string) string {
	var out []string
	for l := range strings.SplitSeq(content, "\n") {
		if d := diskPattern(l); d != "" || strings.TrimSpace(l) == "" {
			out = append(out, d)
		}
	}
	return strings.Join(out, "\n")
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
// stored, with its doubles. A stored "(?d)#escape=" line never had an effect; it
// is not kept when the user moves it before all patterns, where it can have one.
func mergePatterns(stored, given []string) []string {
	want := shownList(given)
	if slices.Equal(want, shownList(stored)) {
		return slices.Clone(stored)
	}
	for i, s := range want {
		if j := slices.IndexFunc(stored, func(l string) bool { return shownPattern(l) == s }); j >= 0 {
			if setsEscape(s) && !hasPattern(want[:i]) && hasPattern(stored[:j]) {
				continue
			}
			want[i] = stored[j]
		}
	}
	return want
}
