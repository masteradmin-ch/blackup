package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

// explorerLevel is the API level from which the daemon knows the explorer, the
// preview and copies beside the original.
const explorerLevel = 6

var errRestartDaemon = errors.New("the running daemon is older; restart it")

// needExplorer refuses a daemon that would not know what is asked of it.
func needExplorer(ctx context.Context, s api.Full) error {
	sv, err := s.Status(ctx)
	if err != nil {
		return err
	}
	if sv.APILevel < explorerLevel {
		return errRestartDaemon
	}
	return nil
}

func (a *App) poolBrowseCmd() *cobra.Command {
	var at, search string
	cmd := &cobra.Command{Use: "browse <pool> [folder]", Short: "Look through a pool, also as it was, with what was deleted",
		Args: rangeArgs(1, 2),
		Long: `Lists a folder of the pool: as it is on this device now, or as it was in a
backup. Deleted files and folders are listed too, with a note.

--at picks a backup: the newest one at or before that time, where a time given
to the minute counts that whole minute. Its ID is printed and can be given to pool restore --version. (pool restore --at is different for
single files: it goes by each file's changed time.)`,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := model.BrowseRequest{Pool: args[0], Search: search, Deleted: true}
			if len(args) == 2 {
				req.Dir = args[1]
			}
			return a.browse(cmd.Context(), req, at)
		}}
	cmd.Flags().StringVar(&at, "at", "", "as it was in the newest backup at or before that time (2h, 3d, 2026-10-08 18:00)")
	cmd.Flags().StringVar(&search, "search", "", "find this text in names or paths, in all folders below")
	return cmd
}

func (a *App) browse(ctx context.Context, req model.BrowseRequest, at string) error {
	// a mistake in the time is told before anything is asked
	var state model.PoolState
	if at != "" {
		t, err := parseAtEnd(at, a.now())
		if err != nil {
			return err
		}
		state.Time = t
	}
	s, err := a.svc()
	if err != nil {
		return err
	}
	if err := needExplorer(ctx, s); err != nil {
		return err
	}
	// this also fetches the list from the hub
	states, err := s.States(ctx, model.StatesRequest{Pool: req.Pool, Refresh: true})
	if err != nil {
		return err
	}
	if line := listProblem(req.Pool, states.List); line != "" {
		fmt.Fprintln(a.Stderr, line)
	}
	if at != "" {
		if state, err = stateAt(states.States, state.Time); err != nil {
			return err
		}
		req.At = state.ID
	}
	v, err := s.Browse(ctx, req)
	if err != nil {
		return err
	}
	// a folder comes in pages; a search has none
	for req.Search == "" && v.More {
		req.Offset = len(v.Entries)
		page, err := s.Browse(ctx, req)
		if err != nil {
			return err
		}
		v.Entries, v.More = append(v.Entries, page.Entries...), page.More && len(page.Entries) > 0
	}
	v.Entries = nonNil(v.Entries)
	if v.More {
		fmt.Fprintf(a.Stderr, "only the first %d of %d hits are shown; search for more of the name, or in a folder\n", len(v.Entries), v.Total)
	}
	if len(v.Entries) == 0 && v.Dir != "" {
		if err := knownFolder(ctx, s, req, v.Dir, state.Time); err != nil {
			return err
		}
	}
	return a.out(v, func(w io.Writer) {
		if req.At == "" {
			fmt.Fprintln(w, "Now")
		} else {
			fmt.Fprintf(w, "State of %s (%s)\n", localMinute(state.Time), escapeControl(state.ID))
		}
		printEntries(w, v.Entries, req.Search != "")
	})
}

// stateAt is the newest of the states (newest first) at or before t.
func stateAt(states []model.PoolState, t time.Time) (model.PoolState, error) {
	i := slices.IndexFunc(states, func(s model.PoolState) bool { return !s.Time.After(t) })
	switch {
	case i >= 0:
		return states[i], nil
	case len(states) == 0:
		return model.PoolState{}, model.Errorf(model.KindNotFound, "there is no state of the pool to look into; leave out --at for what is there now")
	}
	oldest := states[len(states)-1]
	asked, first := localMinute(t), localMinute(oldest.Time)
	if asked == first { // only the seconds tell them apart
		asked, first = t.Local().Format(time.DateTime), oldest.Time.Local().Format(time.DateTime)
	}
	if asked == first {
		const fine = time.DateTime + ".999999999"
		asked, first = t.Local().Format(fine), oldest.Time.Local().Format(fine)
	}
	return model.PoolState{}, model.Errorf(model.KindNotFound, "there is no state at or before %s; the oldest is of %s (%s)",
		asked, first, escapeControl(oldest.ID))
}

// knownFolder tells an empty folder from one that there is not: the daemon lists
// both as empty, but only the first is named in the folder above it.
func knownFolder(ctx context.Context, s api.Full, req model.BrowseRequest, dir string, state time.Time) error {
	above := path.Dir(dir)
	if above == "." {
		above = ""
	}
	up := model.BrowseRequest{Pool: req.Pool, Dir: above, At: req.At, Deleted: true}
	other := ""
	for {
		v, err := s.Browse(ctx, up)
		if err != nil {
			return err
		}
		for _, e := range v.Entries {
			if e.Path != dir {
				continue
			}
			if e.Kind == model.KindDir {
				return nil
			}
			other = e.Kind
		}
		if !v.More || len(v.Entries) == 0 {
			break
		}
		up.Offset += len(v.Entries)
	}
	name := escapeControl(dir)
	switch {
	case other != "":
		return model.Errorf(model.KindNotFound, "%s is a %s, not a folder", name, other)
	case req.At != "":
		return model.Errorf(model.KindNotFound, "there is no folder %s in the state of %s", name, localMinute(state))
	}
	// the daemon learns of a new folder with some delay
	return model.Errorf(model.KindNotFound, "the folder %s is not in this list; if it was just made, try again in a moment", name)
}

// listProblem is one line about what the list of states lacks and the way out,
// "" if nothing.
func listProblem(pool string, l model.ListInfo) string {
	if !l.LeftOut {
		return listGap(pool, l)
	}
	// Nothing to do about the paths left out: no advice goes with them.
	const long = "some paths are too long to be listed; the backup has them"
	l.Incomplete = l.OtherGaps
	if other := listGap(pool, l); other != "" {
		return other + "; " + long
	}
	return long
}

// listGap is listProblem without the paths that were left out.
func listGap(pool string, l model.ListInfo) string {
	ref := escapeControl(shellArg(pool))
	perFile := "blackup pool versions " + ref + " <path> asks for a single path"
	var line string
	switch l.Problem {
	case model.ListNoHub:
		return "no hub is set up, so only what is kept on this device is listed; set one up with: blackup backup remote set <hub>"
	case model.ListHubOld:
		return "the hub runs an older blackup and does not list its versions; update blackup on the hub"
	case model.ListUnreachable:
		line = "the hub does not answer; try again when it can be reached"
	case model.ListSlow:
		line = "the hub gave no answer in time; try again later"
	case model.ListTooLarge:
		line = "the hub's list is too large to fetch; " + perFile
	case model.ListRefused:
		line = "the hub refused to send its list; see the log of the daemon"
	case model.ListBadAnswer:
		line = "the hub's list cannot be read; update blackup on this device and on the hub"
	case "":
		switch {
		case !l.Incomplete:
			return ""
		case l.Origin == model.OriginOwn:
			return "the list is incomplete, more versions may exist; rebuild it with: blackup backup reindex " + ref
		}
		return "the list is incomplete, more versions may exist; " + perFile
	default:
		line = "the list of versions could not be had (" + escapeControl(l.Problem) + ")"
	}
	if l.AsOf.IsZero() {
		return line + " (there is no list of its versions yet)"
	}
	return line + " (the list is from " + localMinute(l.AsOf) + ")"
}

func printEntries(w io.Writer, entries []model.BrowseEntry, search bool) {
	if len(entries) == 0 {
		if search {
			fmt.Fprintln(w, "Nothing found.")
		} else {
			fmt.Fprintln(w, "Nothing here.")
		}
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCHANGED\tSIZE\tNOTE")
	for _, e := range entries {
		name := e.Name
		if search { // hits come from any depth
			name = e.Path
		}
		changed, size := "-", humanBytes(e.Size)
		if !e.Mtime.IsZero() {
			changed = localMinute(e.Mtime)
		}
		switch e.Kind {
		case model.KindDir:
			name, size = name+"/", filesText(e.Files)
		case model.KindLink:
			size = "link"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", escapeControl(name), changed, size, entryNote(e))
	}
	tw.Flush()
}

func entryNote(e model.BrowseEntry) string {
	switch {
	case e.Status == model.StatusMissing:
		return "Not on this device yet"
	case e.Status != model.StatusDeleted:
		return ""
	case e.DeletedAt != nil:
		return "Deleted " + localMinute(*e.DeletedAt)
	case e.DeletedBefore != nil:
		return "Deleted before " + localMinute(*e.DeletedBefore)
	}
	return "Deleted"
}
