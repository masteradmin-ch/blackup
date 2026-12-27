package cli

import (
	"fmt"
	"io"
	"regexp"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) pendingCmd() *cobra.Command {
	var device string
	var limit int
	var all bool
	cmd := &cobra.Command{Use: "pending <pool> [--device <member>]", Short: "List files not yet synced (to this device or to a member)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 {
				return usagef("--limit must not be negative")
			}
			if all {
				limit = 0
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.Pending(cmd.Context(), args[0], device, limit)
			if err != nil {
				return err
			}
			v.Files = nonNil(v.Files)
			return a.out(v, func(w io.Writer) { printPending(w, v) })
		}}
	cmd.Flags().StringVar(&device, "device", "", "member (name or device ID prefix) whose missing files to list")
	cmd.Flags().IntVar(&limit, "limit", 100, "list at most this many files")
	cmd.Flags().BoolVar(&all, "all", false, "list all files")
	return cmd
}

func printPending(w io.Writer, v model.PendingView) {
	who := "This device is missing"
	if v.Device != "" {
		who = fmt.Sprintf("%s is missing (as far as this device knows)", escapeControl(v.DeviceName))
	}
	if v.TotalItems == 0 && len(v.Files) == 0 {
		if v.Device != "" {
			fmt.Fprintf(w, "%s is missing nothing (as far as this device knows)\n", escapeControl(v.DeviceName))
			return
		}
		fmt.Fprintln(w, "Nothing missing.")
		return
	}
	fmt.Fprintf(w, "%s: %d items, %s\n\n", who, v.TotalItems, humanBytes(v.TotalBytes))
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PATH\tSIZE\tMODIFIED\tACTION\tSTATE")
	for _, f := range v.Files {
		mod := "-"
		if !f.Modified.IsZero() {
			mod = localMinute(f.Modified)
		}
		group := f.Group
		if group == "" {
			group = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", escapeControl(f.Path), humanBytes(f.Size), mod, f.Action, group)
	}
	tw.Flush()
	if v.Truncated {
		fmt.Fprintf(w, "\n(showing the first %d; use --all for everything)\n", len(v.Files))
	}
}

var dayRE = regexp.MustCompile(`^([0-9]+)d$`)

// parseSince accepts a positive duration ("90m", "24h"), whole days ("7d")
// or an RFC 3339 time.
func parseSince(s string, now time.Time) (time.Time, error) {
	if m := dayRE.FindStringSubmatch(s); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return now.AddDate(0, 0, -n), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, usagef("invalid --since %q: use e.g. 90m, 24h, 7d or 2026-09-01T00:00:00Z", s)
}

func (a *App) historyCmd() *cobra.Command {
	var since, device, path string
	var limit int
	cmd := &cobra.Command{Use: "history <pool>", Short: "Show recent file changes in a pool (recorded on this device)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 {
				return usagef("--limit must not be negative")
			}
			q := model.HistoryQuery{Device: device, Path: path, Limit: limit}
			if since != "" {
				t, err := parseSince(since, time.Now())
				if err != nil {
					return err
				}
				q.Since = t
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			es, err := s.History(cmd.Context(), args[0], q)
			if err != nil {
				return err
			}
			es = nonNil(es)
			return a.out(es, func(w io.Writer) { printHistory(w, es) })
		}}
	cmd.Flags().StringVar(&since, "since", "", "only changes since then (90m, 24h, 7d or an RFC 3339 time)")
	cmd.Flags().StringVar(&device, "device", "", "only changes by this member (name or device ID prefix)")
	cmd.Flags().StringVar(&path, "path", "", "only paths starting with this prefix")
	cmd.Flags().IntVar(&limit, "limit", 50, "show at most this many entries (0 = all)")
	return cmd
}

func printHistory(w io.Writer, es []model.HistoryEntry) {
	if len(es) == 0 {
		fmt.Fprintln(w, "No changes recorded.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tACTION\tPATH\tBY")
	for _, e := range es {
		at := e.At.Local().Format("2006-01-02 15:04:05")
		if e.Action == "gap" {
			fmt.Fprintf(tw, "%s\t----\thistory may be incomplete: %s\t\n", at, escapeControl(e.Note))
			continue
		}
		by := "this device"
		if e.Origin == "remote" {
			by = displayName(e.DeviceName, e.Device)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", at, escapeControl(e.Action), escapeControl(e.Path), escapeControl(by))
	}
	tw.Flush()
}

func (a *App) statsCmd() *cobra.Command {
	return &cobra.Command{Use: "stats", Short: "Show how much this device sent to and received from each device", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.Stats(cmd.Context())
			if err != nil {
				return err
			}
			v.Devices = nonNil(v.Devices)
			return a.out(v, func(w io.Writer) { printStats(w, v) })
		}}
}

func printStats(w io.Writer, v model.StatsView) {
	if len(v.Devices) == 0 {
		fmt.Fprintln(w, "No transfers recorded yet.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE\tTODAY IN\tTODAY OUT\t7 DAYS IN\t7 DAYS OUT\tTOTAL IN\tTOTAL OUT")
	for _, d := range v.Devices {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", escapeControl(displayName(d.Name, d.Device)),
			humanBytes(d.Today.In), humanBytes(d.Today.Out), humanBytes(d.Week.In), humanBytes(d.Week.Out),
			humanBytes(d.Total.In), humanBytes(d.Total.Out))
	}
	tw.Flush()
	fmt.Fprintf(w, "\nNote: %s\n", v.Note)
}

func (a *App) eventsCmd() *cobra.Command {
	var limit int
	cmd := &cobra.Command{Use: "events <pool>", Short: "Show the pool's membership and settings history", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 {
				return usagef("--limit must not be negative")
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			evs, err := s.PoolEvents(cmd.Context(), args[0], limit)
			if err != nil {
				return err
			}
			evs = nonNil(evs)
			return a.out(evs, func(w io.Writer) { printEvents(w, evs) })
		}}
	cmd.Flags().IntVar(&limit, "limit", 50, "show at most this many events (0 = all)")
	return cmd
}

func printEvents(w io.Writer, evs []model.PoolEvent) {
	if len(evs) == 0 {
		fmt.Fprintln(w, "No events recorded.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tDEVICE\tEVENT")
	for _, e := range evs {
		text := escapeControl(e.Text)
		if !e.Applied {
			text += "  [not applied: " + e.Reason + "]"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", e.At.Local().Format("2006-01-02 15:04:05"), escapeControl(displayName(e.DeviceName, e.Device)), text)
	}
	tw.Flush()
}

func (a *App) poolStatsCmd() *cobra.Command {
	return &cobra.Command{Use: "stats <pool>", Short: "Show changes per day and when each member was last in sync", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.PoolStats(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			v.Days, v.Members = nonNil(v.Days), nonNilMembers(v.Members)
			return a.out(v, func(w io.Writer) {
				fmt.Fprintf(w, "Pool %s\n\n", escapeControl(v.Pool))
				fmt.Fprintln(w, "Changes per day (on this device / from others):")
				for _, d := range v.Days {
					fmt.Fprintf(w, "  %s  %d / %d\n", d.Day, d.Local, d.Remote)
				}
				fmt.Fprintln(w)
				memberTable(w, v.Members)
			})
		}}
}
