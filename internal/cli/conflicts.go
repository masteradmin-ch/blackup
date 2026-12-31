package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// errOldDaemon: API level 2 sends no items at all (a current daemon always
// sends a list, empty when no name parses), so nothing can be resolved.
var errOldDaemon = errors.New("the daemon is older than this CLI and cannot resolve conflicts, restart it")

// resolveBatch is the most copies sent in one resolve request.
const resolveBatch = 1000

// resolveBatchBytes is the most encoded JSON of items sent in one resolve
// request, comfortably below the daemon's 1 MiB body limit.
const resolveBatchBytes = 900 << 10

// conflictsCmd handles `pool conflicts <pool> [show <copy> | resolve ...]`.
// The pool comes before the subcommand, so (like ignores) it dispatches on
// the second argument itself instead of using cobra subcommands.
func (a *App) conflictsCmd() *cobra.Command {
	var keep, under string
	var all, yes bool
	cmd := &cobra.Command{
		Use:   "conflicts <pool> [show <version> | resolve [<version>... --keep current|copy | --all | --under <folder>] [--yes]]",
		Short: "Files changed on two devices at once: list, compare, decide",
		Long: `When two devices changed the same file at the same time, blackup keeps both
versions: one is in use, the other lies next to it under a longer name. This
command lists such files, shows the differences and lets you decide.

"resolve" alone goes through them one by one. With names, --all or --under it
decides at once: --keep current keeps the version in use, --keep copy uses the
other one. The version that is not used is moved to .stversions and can be
restored as long as the pool keeps versions.`,
		Args: minArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				return a.listConflicts(cmd, args[0])
			}
			switch args[1] {
			case "show":
				if len(args) != 3 {
					return usagef("conflicts show takes exactly one version")
				}
				return a.showConflict(cmd, args[0], args[2])
			case "resolve":
				return a.resolveConflicts(cmd, args[0], args[2:], keep, under, all, yes)
			}
			return usagef("unknown conflicts action %q (use show or resolve)", args[1])
		}}
	cmd.Flags().StringVar(&keep, "keep", "", "resolve: current keeps the version in use, copy uses the other one")
	cmd.Flags().BoolVar(&all, "all", false, "resolve: every file of the pool")
	cmd.Flags().StringVar(&under, "under", "", "resolve: every file below this folder")
	cmd.Flags().BoolVar(&yes, "yes", false, "resolve: do not ask for confirmation")
	return cmd
}

func (a *App) listConflicts(cmd *cobra.Command, ref string) error {
	s, err := a.svc()
	if err != nil {
		return err
	}
	view, err := s.Conflicts(cmd.Context(), ref)
	if err != nil {
		return err
	}
	view.Files, view.Items = nonNil(view.Files), nonNil(view.Items)
	return a.out(view, func(w io.Writer) {
		if len(view.Items) == 0 && len(view.Files) == 0 {
			fmt.Fprintln(w, "No conflicts.")
			return
		}
		if len(view.Items) == 0 { // a daemon that only lists names
			for _, f := range view.Files {
				fmt.Fprintln(w, escapeControl(f))
			}
			return
		}
		printConflicts(w, ref, view)
		a.printGitHint(cmd, w, view.Items)
	})
}

func sideText(s model.ConflictSide) string {
	if !s.Exists {
		return "deleted"
	}
	return fmt.Sprintf("%s, changed %s", humanBytes(s.Size), localMinute(s.MTime))
}

func (a *App) showConflict(cmd *cobra.Command, ref, copyPath string) error {
	s, err := a.svc()
	if err != nil {
		return err
	}
	v, err := s.ConflictDiff(cmd.Context(), ref, copyPath)
	if err != nil {
		return err
	}
	v.Lines = nonNil(v.Lines)
	return a.out(v, func(w io.Writer) {
		current := sideText(v.Item.Current)
		if v.Item.InUseBy != "" {
			current += ", from " + escapeControl(v.Item.InUseBy)
		}
		fmt.Fprintf(w, "In use now:    %s (%s)\n", escapeControl(v.Item.CurrentPath), current)
		fmt.Fprintf(w, "Other version: %s (%s)\n\n", escapeControl(v.Item.Path), sideText(v.Item.Copy))
		switch {
		case v.Identical, v.Text && len(v.Lines) == 0 && v.Item.Current.Exists:
			fmt.Fprintln(w, "The versions are identical.")
			return
		case !v.Text && v.TooLarge:
			fmt.Fprintln(w, "too large to show the differences (over 1 MiB or 50000 lines)")
			return
		case !v.Text:
			fmt.Fprintln(w, "not a text file, the differences cannot be shown")
			return
		}
		fmt.Fprintln(w, "Lines with - are only in the version in use, lines with + only in the other one.")
		for _, l := range v.Lines {
			if l.Op == "@" {
				fmt.Fprintln(w, safeLine(l.Text))
				continue
			}
			fmt.Fprintln(w, l.Op+safeLine(l.Text))
		}
	})
}

// safeLine escapes control characters of file content (a tab stays), so a
// diffed file cannot drive the terminal.
func safeLine(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			q := strconv.QuoteToASCII(string(r))
			b.WriteString(q[1 : len(q)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (a *App) terminal() bool {
	if a.IsTerminal != nil {
		return a.IsTerminal()
	}
	f, ok := a.Stdin.(*os.File)
	if !ok {
		return false
	}
	// not "is a character device": /dev/null, the input of cron jobs and
	// services, is one too and nobody there can answer
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

func (a *App) resolveConflicts(cmd *cobra.Command, ref string, copies []string, keep, under string, all, yes bool) error {
	if cmd.Flags().NFlag() == 0 && len(copies) == 0 && !a.json && a.terminal() {
		return a.guideConflicts(cmd, ref)
	}
	if keep != "current" && keep != "copy" {
		return usagef("resolve needs --keep current or --keep copy")
	}
	bulk := all || under != ""
	switch {
	case all && under != "":
		return usagef("use either --all or --under, not both")
	case bulk && len(copies) > 0:
		return usagef("name the versions or use --all/--under, not both")
	case !bulk && len(copies) == 0:
		return usagef("name the versions to resolve, or use --all or --under <folder>")
	case bulk && !yes && !a.terminal():
		return usagef("resolving in bulk asks for confirmation; add --yes when there is no terminal")
	}
	s, err := a.svc()
	if err != nil {
		return err
	}
	view, err := s.Conflicts(cmd.Context(), ref)
	if err != nil {
		return err
	}
	if view.Items == nil && len(view.Files) > 0 {
		return errOldDaemon
	}
	byPath := make(map[string]model.ConflictItem, len(view.Items))
	for _, it := range view.Items {
		byPath[it.Path] = it
	}
	if under != "" {
		dir := path.Clean(under)
		for _, it := range view.Items {
			if dir == "." || strings.HasPrefix(it.Path, dir+"/") {
				copies = append(copies, it.Path)
			}
		}
		if len(copies) == 0 {
			fmt.Fprintf(a.Stderr, "no conflicts below %s\n", escapeControl(dir))
			return exitError{1}
		}
	} else if all {
		for _, it := range view.Items {
			copies = append(copies, it.Path)
		}
	}
	if bulk && len(copies) > 0 && !yes {
		if !a.confirm(cmd, copies, byPath, keep) {
			fmt.Fprintln(a.Stderr, "Aborted.")
			return exitError{1}
		}
	}

	res, err := a.sendResolve(cmd, ref, copies, byPath, keep)
	if err != nil && len(res.Items) == 0 {
		return err
	}
	// After a failed request, what the earlier ones did is reported first.
	if perr := a.out(res, func(w io.Writer) {
		for _, it := range res.Items {
			if it.Result == "resolved" {
				fmt.Fprintf(w, "resolved  %s\n", escapeControl(it.Path))
			} else {
				fmt.Fprintf(w, "skipped   %s: %s\n", escapeControl(it.Path), escapeControl(it.Reason))
			}
		}
		fmt.Fprintf(w, "%d resolved, %d skipped\n", res.Resolved, res.Skipped)
	}); perr != nil {
		return perr
	}
	if err != nil {
		return err
	}
	if res.Skipped > 0 {
		return exitError{1}
	}
	return nil
}

// confirm asks on stderr (stdout may be redirected, e.g. --json into a file)
// whether to decide all these copies at once, naming the number of files and
// how many of them are Git's own, and reads the answer from stdin.
func (a *App) confirm(cmd *cobra.Command, copies []string, byPath map[string]model.ConflictItem, keep string) bool {
	files, git := map[string]bool{}, map[string]bool{}
	for _, c := range copies {
		it := byPath[c]
		files[it.CurrentPath] = true
		if it.Git == gitInternal {
			git[it.CurrentPath] = true
		}
	}
	what := "Keep the version in use"
	if keep == "copy" {
		what = "Use the other version"
	}
	note := ""
	if len(git) > 0 {
		note = fmt.Sprintf(" (internal Git files among them: %d, where a wrong choice can hide commits)", len(git))
	}
	fmt.Fprintf(a.Stderr, "%s for %s%s? [y/N] ", what, filesText(len(files)), note)
	return a.saidYes(cmd)
}

// saidYes reads the answer to a [y/N] question.
func (a *App) saidYes(cmd *cobra.Command) bool {
	line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// sendResolve resolves the copies in request order. A copy that is not in
// the fresh list is skipped as not_found without being sent; the rest goes
// in batches (resolveBatches). If a request fails after earlier ones went
// through, the result holds what was done so far (the unsent copies skipped
// as "not sent") together with the error; if the first one fails, the
// result is empty.
func (a *App) sendResolve(cmd *cobra.Command, ref string, copies []string, byPath map[string]model.ConflictItem, keep string) (model.ResolveResult, error) {
	s, err := a.svc()
	if err != nil {
		return model.ResolveResult{}, err
	}
	out := make([]model.ResolveItemResult, len(copies))
	var listed []int // indexes into copies of the listed ones
	for i, c := range copies {
		if _, ok := byPath[c]; !ok {
			out[i] = model.ResolveItemResult{Path: c, Result: "skipped", Reason: "not_found"}
			continue
		}
		listed = append(listed, i)
	}
	current := func(i int) string { return byPath[copies[i]].CurrentPath }
	item := func(i int) model.ResolveItem {
		it := byPath[copies[i]]
		return model.ResolveItem{Path: copies[i], Expect: model.ResolveExpect{Copy: it.Copy, Current: it.Current}}
	}
	encodedLen := func(i int) int {
		b, _ := json.Marshal(item(i))
		return len(b) + 1 // the comma between items
	}
	batches, tooBig := resolveBatches(listed, current, resolveBatch, resolveBatchBytes, encodedLen, keep == "copy")
	for _, i := range tooBig {
		out[i] = model.ResolveItemResult{Path: copies[i], CurrentPath: current(i), Result: "skipped", Reason: "ambiguous"}
	}
	for b, batch := range batches {
		items := make([]model.ResolveItem, len(batch))
		for k, i := range batch {
			items[k] = item(i)
		}
		r, err := s.ResolveConflicts(cmd.Context(), ref, model.ResolveRequest{Keep: keep, Items: items})
		if err == nil && len(r.Items) != len(batch) {
			err = model.Errorf(model.KindInternal, "the daemon answered %d results for %d conflict copies", len(r.Items), len(batch))
		}
		if err != nil {
			if b == 0 {
				return model.ResolveResult{}, err
			}
			for _, rest := range batches[b:] {
				for _, i := range rest {
					out[i] = model.ResolveItemResult{Path: copies[i], CurrentPath: current(i), Result: "skipped", Reason: "not sent"}
				}
			}
			return countResults(out), err
		}
		for k, it := range r.Items {
			out[batch[k]] = it
		}
	}
	return countResults(out), nil
}

func countResults(items []model.ResolveItemResult) model.ResolveResult {
	res := model.ResolveResult{Items: items}
	for _, it := range items {
		if it.Result == "resolved" {
			res.Resolved++
		} else {
			res.Skipped++
		}
	}
	return res
}

// resolveBatches splits the copies (indexes, in order) into requests of at
// most size copies and maxBytes of encoded items (encodedLen of each),
// keeping the copies of one current file in one request: the daemon detects
// the ambiguity of take copy per request (like the GUI's batches in
// gui/src/lib/conflicts.ts). A group over either limit on its own is cut for
// keep current; for take copy (takeCopy) it is not sent at all but returned
// in tooBig, as it would be ambiguous anyway.
func resolveBatches(idx []int, current func(int) string, size, maxBytes int, encodedLen func(int) int, takeCopy bool) (batches [][]int, tooBig []int) {
	var order []string
	groups := map[string][]int{}
	for _, i := range idx {
		c := current(i)
		if _, ok := groups[c]; !ok {
			order = append(order, c)
		}
		groups[c] = append(groups[c], i)
	}
	var cur []int
	curBytes := 0
	flush := func() {
		if len(cur) > 0 {
			batches = append(batches, cur)
			cur, curBytes = nil, 0
		}
	}
	for _, c := range order {
		g := groups[c]
		lens := make([]int, len(g))
		gBytes := 0
		for k, i := range g {
			lens[k] = encodedLen(i)
			gBytes += lens[k]
		}
		if takeCopy && (len(g) > size || gBytes > maxBytes) {
			tooBig = append(tooBig, g...)
			continue
		}
		if len(cur)+len(g) > size || curBytes+gBytes > maxBytes {
			flush()
		}
		for k, i := range g {
			if len(cur) > 0 && (len(cur) == size || curBytes+lens[k] > maxBytes) {
				flush()
			}
			cur = append(cur, i)
			curBytes += lens[k]
		}
	}
	flush()
	return batches, tooBig
}
