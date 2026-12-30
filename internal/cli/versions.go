package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

const maxKeepDays = 3650

// parseKeep reads a version retention: "off", whole days ("7d") or a Go
// duration ("36h"); 1h to 3650d.
func parseKeep(s string) (int, error) {
	if s == "off" {
		return 0, nil
	}
	var d time.Duration
	if m := dayRE.FindStringSubmatch(s); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, usagef("invalid duration %q", s)
		}
		if n > maxKeepDays { // before multiplying: a huge n would overflow into range
			return 0, usagef("keep-versions must be off or between 1h and 3650d, got %q", s)
		}
		d = time.Duration(n) * 24 * time.Hour
	} else if v, err := time.ParseDuration(s); err == nil {
		d = v
	} else {
		return 0, usagef("invalid duration %q: use off, 7d, 36h or 90m", s)
	}
	if d < time.Hour || d > maxKeepDays*24*time.Hour {
		return 0, usagef("keep-versions must be off or between 1h and 3650d, got %q", s)
	}
	return int(d / time.Second), nil
}

// keepText renders a retention for people: "off", "1 day", "7 days",
// "36 hours".
func keepText(s int) string {
	switch {
	case s == 0:
		return "off (no versions)"
	case s%86400 == 0:
		return countText(s/86400, "day")
	case s%3600 == 0:
		return countText(s/3600, "hour")
	}
	return (time.Duration(s) * time.Second).String()
}

// countText writes n units in words, singular for one ("1 hour", "2 hours").
func countText(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

func (a *App) poolSetCmd() *cobra.Command {
	var keep string
	cmd := &cobra.Command{Use: "set <pool> --keep-versions <duration|off>", Short: "Change this device's settings of a pool", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("keep-versions") {
				return usagef("nothing to set (see --help)")
			}
			v, err := parseKeep(keep)
			if err != nil {
				return err
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			got, err := s.SetPoolSettings(cmd.Context(), args[0], model.PoolSettingsPatch{KeepVersionsS: &v})
			if err != nil {
				return err
			}
			return a.out(got, func(w io.Writer) {
				fmt.Fprintf(w, "Versions of replaced or deleted files are kept for: %s\n", keepText(got.KeepVersionsS))
				if deletesVersions(v, got.PreviousKeepVersionsS) {
					fmt.Fprintln(w, "Note: older versions are deleted by Syncthing within the hour.")
				}
			})
		}}
	cmd.Flags().StringVar(&keep, "keep-versions", "", "how long to keep replaced versions (7d, 36h, off)")
	return cmd
}

// deletesVersions tells whether changing the keep period to newS makes
// Syncthing delete versions now: only when a versioner remains (newS > 0)
// and the period got shorter. Without a versioner (off) nothing is deleted;
// an unknown previous value (older daemon) counts as shorter.
func deletesVersions(newS int, prev *int) bool {
	return newS > 0 && (prev == nil || newS < *prev)
}

// maxAgoS bounds a relative time ("3650d"): anything older predates every
// backup.
const maxAgoS = 100 * 365 * 86400

var (
	agoRE   = regexp.MustCompile(`^-?([0-9]+)([smhd])$`)
	clockRE = regexp.MustCompile(`^([0-9]{1,2}):([0-9]{2})$`)
)

// parseAt reads a point in time: "90s"/"2h"/"-3d" ago, a date
// ("2026-10-08"), date and time ("2026-10-08 18:00", "2026-10-08T18:00"),
// RFC 3339, or "yesterday"/"today" with an optional "HH:MM" (local time).
func parseAt(s string, now time.Time) (time.Time, error) {
	bad := usagef("invalid time %q: use e.g. 2h, 3d, 2026-10-08 18:00 or \"yesterday 18:00\"", s)
	if m := agoRE.FindStringSubmatch(s); m != nil {
		unit := map[string]int64{"s": 1, "m": 60, "h": 3600, "d": 86400}[m[2]]
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n > maxAgoS/unit { // before multiplying: no overflow
			return time.Time{}, bad
		}
		if m[2] == "d" {
			return now.AddDate(0, 0, -int(n)), nil // calendar days (DST)
		}
		return now.Add(-time.Duration(n*unit) * time.Second), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			return t, nil
		}
	}
	day, rest, _ := strings.Cut(s, " ")
	var base time.Time
	y, mo, d := now.Date()
	switch day {
	case "today":
		base = time.Date(y, mo, d, 0, 0, 0, 0, now.Location())
	case "yesterday":
		base = time.Date(y, mo, d-1, 0, 0, 0, 0, now.Location())
	default:
		return time.Time{}, bad
	}
	if rest == "" {
		return base, nil
	}
	m := clockRE.FindStringSubmatch(rest)
	if m == nil {
		return time.Time{}, bad
	}
	h, _ := strconv.Atoi(m[1])
	mi, _ := strconv.Atoi(m[2])
	if h > 23 || mi > 59 {
		return time.Time{}, bad
	}
	by, bm, bd := base.Date()
	return time.Date(by, bm, bd, h, mi, 0, 0, now.Location()), nil
}

// endsInMinuteRE matches a time that was typed to the minute, without seconds.
var endsInMinuteRE = regexp.MustCompile(`(^|[ T])[0-9]{1,2}:[0-9]{2}$`)

// parseAtEnd is parseAt for --at of pool browse and pool restore, which take
// what was there at or before a time. Times are shown to the minute, so one
// typed like that includes the whole minute.
func parseAtEnd(s string, now time.Time) (time.Time, error) {
	t, err := parseAt(s, now)
	if err == nil && endsInMinuteRE.MatchString(s) {
		t = t.Add(time.Minute - time.Nanosecond) // versions.TimeText shows it as typed
	}
	return t, err
}

func (a *App) poolVersionsCmd() *cobra.Command {
	return &cobra.Command{Use: "versions <pool> <path>", Short: "List earlier versions of a file or folder (also deleted ones)", Args: nArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.Versions(cmd.Context(), model.VersionsRequest{Pool: args[0], Path: args[1]})
			if err != nil {
				return err
			}
			v.Files, v.Points, v.Notes = nonNil(v.Files), nonNil(v.Points), nonNil(v.Notes)
			// notes go to stderr, also with --json (spec §12aq)
			for _, n := range v.Notes {
				model.AddNote(cmd.Context(), n)
			}
			return a.out(v, func(w io.Writer) { printVersions(w, v) })
		}}
}

func printVersions(w io.Writer, v model.VersionsView) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	switch v.Kind {
	case model.KindMissing:
		fmt.Fprintf(w, "No versions of %s found.\n", escapeControl(orRoot(v.Path)))
	case model.KindDir:
		fmt.Fprintf(w, "Folder %s – restore a whole state with: blackup pool restore %s %s --version <id>\n\n",
			escapeControl(orRoot(v.Path)), escapeControl(shellArg(v.Pool)), escapeControl(shellArg(orRoot(v.Path))))
		fmt.Fprintln(tw, "ID\tTIME\tFILES\tSIZE")
		for _, p := range v.Points {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\n", escapeControl(p.ID), localMinute(p.Time), p.Files, humanBytes(p.Bytes))
		}
	default:
		fmt.Fprintln(tw, "ID\tMODIFIED\tSIZE\tWHERE")
		for _, f := range v.Files {
			where := f.Source
			switch f.Source {
			case model.SourceCurrent:
				where = "current file"
			case model.SourceLocal, model.SourceHub:
				where = fmt.Sprintf("%s versions (replaced %s)", f.Source, localMinute(f.Replaced))
				if f.Name != "" {
					where += ", other version " + escapeControl(f.Name)
				}
			case model.SourceBackup:
				where = fmt.Sprintf("in %d backups, %s … %s", f.Archives, localMinute(f.First), localMinute(f.Last))
				if f.Archives == 1 {
					where = "in the backup of " + localMinute(f.First)
				}
			}
			changed := "-" // a time that no answer can hold
			if !f.Mtime.IsZero() {
				changed = localMinute(f.Mtime)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", escapeControl(f.ID), changed, humanBytes(f.Size), where)
		}
	}
	tw.Flush()
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9._/@%+=:,-]+$`)

// shellArg quotes s for a POSIX shell unless it needs no quoting, so a
// suggested command can be copied as it is.
func shellArg(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func orRoot(p string) string {
	if p == "" {
		return "."
	}
	return p
}

// restoreWaitHint is how long a restore that needs borg runs before the CLI
// looks whether it waits for a running backup (one borg at a time).
var restoreWaitHint = 2 * time.Second

// hintWait tells the user, once restoreWaitHint has passed, if a backup is
// running (the restore may then wait for it). stop ends the watch.
func (a *App) hintWait(ctx context.Context, s api.Full) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTimer(restoreWaitHint)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		rows, err := s.BackupStatus(ctx, "")
		if err != nil || ctx.Err() != nil {
			return
		}
		for _, r := range rows {
			if r.State == model.BackupRunning {
				fmt.Fprintf(a.Stderr, "a backup of %s is running; the restore may wait for it…\n", r.Pool)
				return
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (a *App) poolRestoreCmd() *cobra.Command {
	var at, version, to string
	var inPlace, beside, dryRun, yes bool
	cmd := &cobra.Command{Use: "restore <pool> <path>... (--at <time> | --version <id>) [--to <dir> | --in-place | --beside] [--dry-run]",
		Short: "Bring files or folders back to an earlier state", Args: minArgs(2),
		Long: `Without --to, --in-place or --beside the files go into a new folder below the
restore folder, outside of all pools.

--at goes by the changed time of each file, across everything that is known of
it: the version that was in place then. For a folder it is the newest backup
taken at or before that time. (pool browse --at always picks a backup.) As
there, a time given to the minute counts that whole minute.

--beside puts a copy of one file or folder next to the original, with the
version's time in its name. The copy goes to every device of the pool, so from
1 GB on it asks first; --yes answers that.

--dry-run writes nothing and tells what the restore would do.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			req := model.RestoreRequest{Pool: args[0], Paths: args[1:], Version: version, InPlace: inPlace, Beside: beside}
			if (at == "") == (version == "") {
				return usagef("give exactly one of --at and --version (see blackup pool versions)")
			}
			// what the daemon refuses too, but --at is resolved before it is asked
			switch {
			case beside && (inPlace || to != ""):
				return usagef("a copy beside the original excludes --to and --in-place")
			case beside && len(req.Paths) != 1:
				return usagef("a copy beside the original is made of exactly one file or folder")
			}
			if at != "" {
				t, err := parseAtEnd(at, time.Now())
				if err != nil {
					return err
				}
				req.At = &t
			}
			if to != "" {
				abs, err := filepath.Abs(to) // the daemon has another working folder
				if err != nil {
					return err
				}
				req.To = abs
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			if beside || dryRun { // an older daemon would restore elsewhere instead
				if err := needExplorer(cmd.Context(), s); err != nil {
					return err
				}
			}
			// note is what a dry run says of the choice --at made
			note := ""
			switch {
			case req.At == nil:
			case beside || dryRun && len(req.Paths) == 1:
				id, err := versionAt(cmd.Context(), s, req)
				if err != nil {
					return err
				}
				note = "--at chooses " + escapeControl(id)
				// The current file is no version that can be restored in place: with
				// the time the daemon says what the restore would.
				if !inPlace || id != model.SourceCurrent {
					req.Version, req.At = id, nil
				}
			case dryRun:
				note = "For several paths, what --at chooses comes from the list on this device; the restore may choose differently."
			}
			if dryRun {
				return a.previewRestore(cmd.Context(), s, req, note)
			}
			if beside && !yes {
				if err := a.confirmCopy(cmd, s, req); err != nil {
					return err
				}
			}
			stop := func() {}
			if req.Version == "" || strings.HasPrefix(req.Version, model.SourceBackup+":") {
				stop = a.hintWait(cmd.Context(), s)
			}
			sum, err := s.Restore(cmd.Context(), req)
			stop()
			if err != nil {
				return err
			}
			sum.Skipped, sum.SkippedEntries = nonNil(sum.Skipped), nonNil(sum.SkippedEntries)
			return a.out(sum, func(w io.Writer) { printRestored(w, sum, beside) })
		}}
	cmd.Flags().StringVar(&at, "at", "", "the state at that time, by each file's changed time (2h, 3d, \"yesterday 18:00\", 2026-10-08 18:00)")
	cmd.Flags().StringVar(&version, "version", "", "a version id from blackup pool versions")
	cmd.Flags().StringVar(&to, "to", "", "restore into this (new or empty) folder outside of all pools")
	cmd.Flags().BoolVar(&inPlace, "in-place", false, "write back into the pool (replaced files are kept in .stversions)")
	cmd.Flags().BoolVar(&beside, "beside", false, "put a copy next to the original, on every device of the pool")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "write nothing, tell what would happen")
	cmd.Flags().BoolVar(&yes, "yes", false, "with --beside: do not ask before a large copy")
	return cmd
}

func printRestored(w io.Writer, sum model.RestoreSummary, beside bool) {
	switch {
	case beside && sum.Target == "":
		fmt.Fprintln(w, "No copy was made.")
	case beside:
		fmt.Fprintf(w, "Copied next to the original: %s\n", escapeControl(sum.Target))
		fmt.Fprintf(w, "%s, %s, %s (%s) from %s\n", filesText(sum.Files), countText(sum.Dirs, "folder"), countText(sum.Links, "link"),
			humanBytes(sum.Bytes), escapeControl(sum.Source))
	default:
		fmt.Fprintf(w, "Restored %d files, %d folders, %d links (%s) from %s to %s\n", sum.Files, sum.Dirs, sum.Links,
			humanBytes(sum.Bytes), escapeControl(sum.Source), escapeControl(sum.Target))
	}
	if sum.PoolFolderMissing {
		fmt.Fprintln(w, "note: the pool folder is not there; versions on this device were not considered")
	}
	if sum.Replaced > 0 {
		fmt.Fprintf(w, "%d replaced files were kept in .stversions\n", sum.Replaced)
	}
	if sum.Unchanged > 0 {
		fmt.Fprintf(w, "%s already the same\n", filesAre(sum.Unchanged, "was", "were"))
	}
	for _, s := range sum.Skipped {
		fmt.Fprintln(w, "skipped:", escapeControl(s))
	}
	if more := sum.SkippedCount() - len(sum.Skipped); more > 0 {
		fmt.Fprintf(w, "skipped: and %d more\n", more)
	}
}

// filesAre is "1 file is" or "2 files are", with the verb in both numbers.
func filesAre(n int, one, many string) string {
	verb := many
	if n == 1 {
		verb = one
	}
	return filesText(n) + " " + verb
}
