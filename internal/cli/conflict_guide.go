package cli

import (
	"bufio"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// guide walks through a pool's conflicts file by file on a terminal.
type guide struct {
	a    *App
	cmd  *cobra.Command
	ref  string
	in   *bufio.Reader
	view model.ConflictsView
}

// guideConflicts asks for every file which version to use. Nothing changes
// without an answer; leaving early keeps what was decided so far.
func (a *App) guideConflicts(cmd *cobra.Command, ref string) error {
	g := &guide{a: a, cmd: cmd, ref: ref, in: bufio.NewReader(cmd.InOrStdin())}
	if err := g.reload(); err != nil {
		return err
	}
	files := groupConflicts(g.view.Items)
	w := a.Stdout
	if len(files) == 0 {
		fmt.Fprintln(w, "No conflicts.")
		return nil
	}
	fmt.Fprintf(w, "%s to decide. Both versions are still there.\n", filesText(len(files)))
	if t := retentionText(g.view); t != "" {
		fmt.Fprintln(w, t)
	}
	decided := 0
	for i, f := range files {
		fmt.Fprintf(w, "\n(%d of %d) ", i+1, len(files))
		done, quit, err := g.file(f)
		if err != nil {
			return err
		}
		if done {
			decided++
		}
		if quit {
			break
		}
	}
	fmt.Fprintf(w, "\n%s decided, %d left.\n", filesText(decided), len(files)-decided)
	return nil
}

// reload reads the list again.
func (g *guide) reload() error {
	s, err := g.a.svc()
	if err != nil {
		return err
	}
	view, err := s.Conflicts(g.cmd.Context(), g.ref)
	if err != nil {
		return err
	}
	if view.Items == nil && len(view.Files) > 0 {
		return errOldDaemon
	}
	g.view = view
	return nil
}

// ask prints the question and reads one answer; ok is false at the end of
// the input.
func (g *guide) ask(question string) (answer string, ok bool) {
	fmt.Fprint(g.a.Stdout, question)
	line, err := g.in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(g.a.Stdout)
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(line)), true
}

// file asks about one file until it is decided, skipped or the user leaves.
func (g *guide) file(f conflictFile) (done, quit bool, err error) {
	w := g.a.Stdout
	g.show(f)
	for {
		answer, ok := g.ask(menu(f))
		if !ok {
			return false, true, nil
		}
		var problem string
		switch answer {
		case "k", "keep":
			problem, err = g.keep(f.Others)
		case "o", "other":
			o, chosen := g.choose(f)
			if !chosen {
				continue
			}
			problem, err = g.take(f, o)
		case "d", "differences":
			for _, o := range f.Others {
				if err := g.a.showConflict(g.cmd, g.ref, o.Path); err != nil {
					fmt.Fprintf(w, "No differences to show: %s\n", escapeControl(err.Error()))
				}
			}
			continue
		case "s", "skip":
			return false, false, nil
		case "q", "quit":
			return false, true, nil
		default:
			fmt.Fprintln(w, "Please answer with one of the letters in brackets.")
			continue
		}
		if err != nil {
			return false, false, err
		}
		if problem == "" {
			fmt.Fprintln(w, "Done.")
			return true, false, nil
		}
		fmt.Fprintf(w, "Not done: %s.\n", escapeControl(problem))
		if err := g.reload(); err != nil {
			return false, false, err
		}
		files := groupConflicts(g.view.Items)
		i := slices.IndexFunc(files, func(n conflictFile) bool { return n.Path == f.Path })
		if i < 0 {
			fmt.Fprintln(w, "This file has no conflict any more.")
			return true, false, nil
		}
		f = files[i]
		g.show(f)
	}
}

// show prints the file and whether its versions are identical.
func (g *guide) show(f conflictFile) {
	w := g.a.Stdout
	printConflictFile(w, f, len(f.Others) > 1)
	if !f.Current.Exists {
		return
	}
	s, err := g.a.svc()
	if err != nil {
		return
	}
	same := 0
	for _, o := range f.Others {
		if d, err := s.ConflictDiff(g.cmd.Context(), g.ref, o.Path); err == nil && d.Identical {
			same++
		}
	}
	if same == len(f.Others) {
		fmt.Fprintln(w, "  The versions are identical, keeping the one in use loses nothing.")
	}
}

func menu(f conflictFile) string {
	other := "[o]ther version"
	if len(f.Others) == 1 {
		other += " (" + clock(f.Others[0], f) + ")"
	}
	keep := "[k]eep"
	if !f.Current.Exists {
		keep = "[k]eep it deleted"
	}
	return keep + "  " + other + "  [d]ifferences  [s]kip  [q]uit: "
}

// clock is the version's time of day, with the date if the days differ.
func clock(o model.ConflictItem, f conflictFile) string {
	t := localMinute(o.Copy.MTime)
	if f.Current.Exists && t[:10] == localMinute(f.Current.MTime)[:10] {
		return t[11:]
	}
	return t
}

// choose returns the other version to use, asking for its number if there
// are several.
func (g *guide) choose(f conflictFile) (model.ConflictItem, bool) {
	if len(f.Others) == 1 {
		return f.Others[0], true
	}
	answer, ok := g.ask(fmt.Sprintf("Which one? 1-%d: ", len(f.Others)))
	n, err := strconv.Atoi(answer)
	if !ok || err != nil || n < 1 || n > len(f.Others) {
		fmt.Fprintln(g.a.Stdout, "Nothing chosen.")
		return model.ConflictItem{}, false
	}
	return f.Others[n-1], true
}

// keep drops the others; problem says why not all could be.
func (g *guide) keep(others []model.ConflictItem) (problem string, err error) {
	return g.resolve(others, "current")
}

// take puts version o in place of the file and then drops the others, which
// have to be listed again first: the file in use is another one now.
func (g *guide) take(f conflictFile, o model.ConflictItem) (problem string, err error) {
	if problem, err = g.resolve([]model.ConflictItem{o}, "copy"); err != nil || problem != "" || len(f.Others) == 1 {
		return problem, err
	}
	const half = "the version you chose is in use, but the others are still there: "
	// said here, since the error may be shown without what is wrapped around it
	tell := func(err error) (string, error) {
		fmt.Fprintln(g.a.Stdout, "The version you chose is in use, but the others are still there.")
		return "", err
	}
	if err := g.reload(); err != nil {
		return tell(err)
	}
	var rest []model.ConflictItem
	for _, it := range g.view.Items {
		i := slices.IndexFunc(f.Others, func(s model.ConflictItem) bool { return s.Path == it.Path })
		if it.CurrentPath != f.Path || i < 0 {
			continue // came in just now, the user has not seen it
		}
		// neither may have changed: this version, nor the file it lost to
		if !sameSide(f.Others[i].Copy, it.Copy) || !sameSide(o.Copy, it.Current) {
			return half + reasonText("changed"), nil
		}
		rest = append(rest, it)
	}
	if len(rest) == 0 {
		return "", nil
	}
	if problem, err = g.resolve(rest, "current"); err != nil {
		return tell(err)
	}
	if problem != "" {
		problem = half + problem
	}
	return problem, nil
}

func sameSide(a, b model.ConflictSide) bool {
	return a.Exists == b.Exists && a.Size == b.Size && a.MTime.Equal(b.MTime)
}

func (g *guide) resolve(items []model.ConflictItem, keep string) (problem string, err error) {
	byPath := make(map[string]model.ConflictItem, len(items))
	paths := make([]string, len(items))
	for i, it := range items {
		byPath[it.Path], paths[i] = it, it.Path
	}
	res, err := g.a.sendResolve(g.cmd, g.ref, paths, byPath, keep)
	if err != nil {
		return "", err
	}
	for _, it := range res.Items {
		if it.Result != "resolved" {
			return reasonText(it.Reason), nil
		}
	}
	return "", nil
}

// printGitHint tells about Git's settings if a conflict is about one of its
// files and they are not set. It is only a hint: errors (an older daemon)
// print nothing.
func (a *App) printGitHint(cmd *cobra.Command, w io.Writer, items []model.ConflictItem) {
	if !slices.ContainsFunc(items, func(it model.ConflictItem) bool { return it.Git != "" }) {
		return
	}
	s, err := a.svc()
	if err != nil {
		return
	}
	if v, err := s.GitSettings(cmd.Context()); err != nil || !v.Installed || v.OK {
		return
	}
	fmt.Fprint(w, "\nConflicts in Git's own files mostly come from two Git settings that are missing here.\n"+
		"Set them on every device that shares the folder:\n  blackup device git-settings --apply\n")
}
