package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// gitIndex and gitInternal are the classes in model.ConflictItem.Git.
const (
	gitIndex    = "index"
	gitInternal = "internal"
)

// conflictFile is one file with the versions that compete for its name.
type conflictFile struct {
	Path    string
	Current model.ConflictSide
	// InUseBy names the device that made the version in use, "" if unknown.
	InUseBy string
	Git     string
	Others  []model.ConflictItem // newest first
}

// groupConflicts turns the list of copies into one entry per file, by path.
func groupConflicts(items []model.ConflictItem) []conflictFile {
	byPath := map[string]*conflictFile{}
	for _, it := range items {
		f, ok := byPath[it.CurrentPath]
		if !ok {
			f = &conflictFile{Path: it.CurrentPath, Current: it.Current, Git: it.Git}
			byPath[it.CurrentPath] = f
		}
		if f.InUseBy == "" {
			f.InUseBy = it.InUseBy
		}
		f.Others = append(f.Others, it)
	}
	out := make([]conflictFile, 0, len(byPath))
	for _, p := range slices.Sorted(maps.Keys(byPath)) {
		f := byPath[p]
		slices.SortFunc(f.Others, func(a, b model.ConflictItem) int {
			return cmp.Or(b.Copy.MTime.Compare(a.Copy.MTime), cmp.Compare(a.Path, b.Path))
		})
		out = append(out, *f)
	}
	return out
}

// shellQuote quotes s as one word for a POSIX shell, only if needed.
func shellQuote(s string) string {
	plain := s != ""
	for _, r := range s {
		if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-./:@%+,", r) {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func filesText(n int) string { return countText(n, "file") }

// versionLines lists the version in use and the others below each other.
// numbered puts "1.", "2.", … before the others.
func versionLines(f conflictFile, numbered bool) []string {
	labels, details := []string{"Deleted here"}, []string{"deleted on one device, changed on another"}
	if f.Current.Exists {
		labels[0], details[0] = "In use now", localMinute(f.Current.MTime)+"  "+humanBytes(f.Current.Size)
		if f.InUseBy != "" {
			labels[0] += ", from " + escapeControl(f.InUseBy)
		}
	}
	for i, o := range f.Others {
		label := "Other version"
		if numbered {
			label = fmt.Sprintf("%d. other version", i+1)
		}
		labels, details = append(labels, label), append(details, localMinute(o.Copy.MTime)+"  "+humanBytes(o.Copy.Size))
	}
	width := 0
	for _, l := range labels {
		width = max(width, utf8.RuneCountInString(l))
	}
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = l + strings.Repeat(" ", width-utf8.RuneCountInString(l)+2) + details[i]
	}
	return out
}

// gitText explains Git's own files; "" for all others.
func gitText(class string) string {
	switch class {
	case "":
		return ""
	case gitIndex:
		return "Internal Git file, not your work. Recommended: keep the one in use."
	}
	return "Internal Git file, not your work. Careful: using or dropping a version here\n  can hide commits, so there is no recommendation."
}

func printConflictFile(w io.Writer, f conflictFile, numbered bool) {
	fmt.Fprintln(w, escapeControl(f.Path))
	for _, l := range versionLines(f, numbered) {
		fmt.Fprintln(w, "  "+l)
	}
	if t := gitText(f.Git); t != "" {
		fmt.Fprintln(w, "  "+t)
	}
}

// retentionText tells where the version goes that is not used; "" if the
// daemon is too old to say how long it is kept.
func retentionText(v model.ConflictsView) string {
	switch {
	case v.FileCount == 0:
		return ""
	case v.KeepVersionsS == 0:
		return "The version you do not use is kept in .stversions."
	}
	return "The version you do not use can be restored for " + keepText(v.KeepVersionsS) + "."
}

// conflictsCommand is a command line to paste. A pool name may start with a
// dash; it then follows "--", and so must everything but the flags.
func conflictsCommand(pool, action, flags string, paths ...string) string {
	words := []string{"blackup pool conflicts"}
	add := func(w ...string) {
		for _, s := range w {
			if s != "" {
				words = append(words, s)
			}
		}
	}
	if strings.HasPrefix(pool, "-") {
		add(flags, "--", shellQuote(pool), action)
	} else {
		add(shellQuote(pool), action, flags)
		if len(paths) > 0 {
			add("--")
		}
	}
	for _, p := range paths {
		add(shellQuote(p))
	}
	return strings.Join(words, " ")
}

// maxCommands is the most files that get their own commands in the list.
const maxCommands = 10

// printConflicts is the list for people: what happened, one entry per file,
// and what to do next.
func printConflicts(w io.Writer, pool string, v model.ConflictsView) {
	files := groupConflicts(v.Items)
	were := "files were"
	if len(files) == 1 {
		were = "file was"
	}
	fmt.Fprintf(w, "%d %s changed on two devices at the same time.\n", len(files), were)
	fmt.Fprintln(w, "Both versions are still there. Choose which one to use.")
	for _, f := range files {
		fmt.Fprintln(w)
		printConflictFile(w, f, len(f.Others) > 1)
		// a name that cannot be printed as it is cannot be pasted either
		odd := slices.ContainsFunc(f.Others, func(o model.ConflictItem) bool { return escapeControl(o.Path) != o.Path })
		paths := make([]string, len(f.Others))
		for i, o := range f.Others {
			paths[i] = o.Path
		}
		if len(files) > maxCommands || odd {
			for _, p := range paths {
				fmt.Fprintf(w, "    %s\n", escapeControl(p))
			}
			continue
		}
		keep, take := "Keep the one in use", "Use the version of"
		if !f.Current.Exists {
			keep, take = "Leave it deleted", "Bring back the version of"
		}
		fmt.Fprintf(w, "  %s:\n    %s\n", keep, conflictsCommand(pool, "resolve", "--keep current", paths...))
		for i, o := range f.Others {
			fmt.Fprintf(w, "  %s %s:\n    %s\n", take, localMinute(o.Copy.MTime), conflictsCommand(pool, "resolve", "--keep copy", paths[i]))
			fmt.Fprintf(w, "  Show the differences:\n    %s\n", conflictsCommand(pool, "show", "", paths[i]))
		}
	}
	fmt.Fprintln(w)
	if t := retentionText(v); t != "" {
		fmt.Fprintln(w, t)
	}
	fmt.Fprintf(w, "Go through them one by one:\n  %s\n", conflictsCommand(pool, "resolve", ""))
	fmt.Fprintf(w, "Keep the one in use for all:\n  %s\n", conflictsCommand(pool, "resolve", "--all --keep current"))
}

// reasonText puts the daemon's reason for skipping a version into words.
func reasonText(reason string) string {
	switch reason {
	case "changed":
		return "it changed in the meantime"
	case "not_found":
		return "it is no longer there"
	case "ambiguous":
		return "there are several other versions of this file"
	case "not_regular":
		return "it is not a regular file"
	}
	return reason
}
