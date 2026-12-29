package cli

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

// parseDur reads "0", a Go duration of at least a second ("90s", "6h") or
// whole days ("2d").
func parseDur(s string) (time.Duration, error) {
	if s == "0" {
		return 0, nil
	}
	if m := dayRE.FindStringSubmatch(s); m != nil {
		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil || n > math.MaxInt64/int64(24*time.Hour) {
			return 0, usagef("invalid duration %q: too many days", s)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < time.Second {
		return 0, usagef("invalid duration %q: use 0, 90s, 1m, 6h or 2d", s)
	}
	return d, nil
}

func (a *App) backupCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "backup", Short: "Back pools up with borg on this device", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(a.backupInitCmd(), a.backupEnableCmd(), a.backupDisableCmd(), a.backupSetCmd(), a.backupStatusCmd(),
		a.backupRunCmd(), a.backupLogCmd(), a.backupEnvCmd(), a.backupReindexCmd(), a.backupRemoteCmd(), a.backupRemoteSettingsCmd())
	return cmd
}

func (a *App) backupInitCmd() *cobra.Command {
	var target, key string
	cmd := &cobra.Command{Use: "init --target <ssh://user@host:port/path | /abs/dir> [--ssh-key <file>]",
		Short: "Set up the backup target and create the passphrase (shown once)", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if target == "" {
				return usagef("--target is required")
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.BackupInit(cmd.Context(), model.BackupInitRequest{Target: target, SSHKey: key})
			if err != nil {
				return err
			}
			return a.out(r, func(w io.Writer) {
				fmt.Fprintf(w, "Backup target: %s\nPassphrase:    %s\nStored in:     %s\n\n", escapeControl(r.Target), r.Passphrase, escapeControl(r.PassphraseFile))
				fmt.Fprintln(w, "IMPORTANT: store this passphrase in your password manager now. It is shown only once.")
				fmt.Fprintln(w, "Without it the backups cannot be read. Next: blackup backup enable <pool>")
			})
		}}
	cmd.Flags().StringVar(&target, "target", "", "where the repositories go")
	cmd.Flags().StringVar(&key, "ssh-key", "", "private key for an ssh:// target")
	return cmd
}

func (a *App) backupEnableCmd() *cobra.Command {
	return &cobra.Command{Use: "enable <pool>", Short: "Back a pool up (creates its repository, prints its key once)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.BackupEnable(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.out(r, func(w io.Writer) {
				if r.Existed {
					fmt.Fprintf(w, "Backup enabled again for %s (repository %s already existed).\n", r.Pool, escapeControl(r.Repo))
				} else {
					fmt.Fprintf(w, "Backup enabled for %s, repository %s.\n", r.Pool, escapeControl(r.Repo))
				}
				if r.PaperKey == "" {
					fmt.Fprintf(w, "Its key was shown when it was created; to show it again:\n  eval \"$(blackup backup env %s)\" && borg key export --paper\n",
						escapeControl(shellArg(r.Pool)))
					return
				}
				fmt.Fprintln(w, "\nStore this key next to the passphrase in your password manager:")
				fmt.Fprintln(w, r.PaperKey)
			})
		}}
}

func (a *App) backupDisableCmd() *cobra.Command {
	return &cobra.Command{Use: "disable <pool>", Short: "Stop backing a pool up (the repository is kept)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			if err := s.BackupDisable(cmd.Context(), args[0]); err != nil {
				return err
			}
			return a.out(map[string]string{"pool": args[0]}, func(w io.Writer) {
				fmt.Fprintf(w, "Backup of %s disabled; the repository is kept.\n", escapeControl(args[0]))
			})
		}}
}

func (a *App) backupSetCmd() *cobra.Command {
	var quiet, maxInterval, keepWithin string
	var daily, weekly, monthly, shrink int
	var reset, viaHub bool
	cmd := &cobra.Command{Use: "set [<pool>] [--quiet 1m] [--max-interval 6h] [--keep-within 2d] [--keep-daily 7] [--keep-weekly 4] [--keep-monthly 12] [--shrink-guard 50] [--reset] [--via-hub]",
		Short: "Change backup settings (defaults, or one pool)", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := model.BackupSetRequest{Reset: reset}
			if len(args) == 1 {
				req.Pool = args[0]
			}
			if reset && req.Pool == "" {
				return usagef("--reset needs a pool")
			}
			secs := func(flag, v string) (*int, error) {
				if !cmd.Flags().Changed(flag) {
					return nil, nil
				}
				d, err := parseDur(v)
				if err != nil {
					return nil, err
				}
				n := int(d / time.Second)
				return &n, nil
			}
			num := func(flag string, v int) *int {
				if !cmd.Flags().Changed(flag) {
					return nil
				}
				return &v
			}
			var err error
			p := &req.Patch
			if p.QuietS, err = secs("quiet", quiet); err != nil {
				return err
			}
			if p.MaxIntervalS, err = secs("max-interval", maxInterval); err != nil {
				return err
			}
			if p.KeepWithinS, err = secs("keep-within", keepWithin); err != nil {
				return err
			}
			p.KeepDaily, p.KeepWeekly, p.KeepMonthly, p.ShrinkGuardPct = num("keep-daily", daily), num("keep-weekly", weekly), num("keep-monthly", monthly), num("shrink-guard", shrink)
			if *p == (model.BackupSettingsPatch{}) && !reset {
				return usagef("nothing to set (see --help)")
			}
			if viaHub {
				switch {
				case req.Pool == "":
					return usagef("--via-hub needs a pool")
				case reset:
					return usagef("--reset is only available on the hub")
				}
				s, err := a.svc()
				if err != nil {
					return err
				}
				v, err := s.HubBackupSet(cmd.Context(), model.HubBackupSetRequest{PoolID: req.Pool, Patch: req.Patch})
				if err != nil {
					return err
				}
				return a.out(v, func(w io.Writer) {
					for _, p := range hubPools(v.Pools, req.Pool) {
						printBackupSettings(w, p.Settings)
					}
				})
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.BackupSet(cmd.Context(), req)
			if err != nil {
				return err
			}
			return a.out(v, func(w io.Writer) { printBackupSettings(w, v) })
		}}
	f := cmd.Flags()
	f.BoolVar(&viaHub, "via-hub", false, "change the settings on the hub, if it allows members to (pool required)")
	f.StringVar(&quiet, "quiet", "", "wait this long after the last change (0 = at once)")
	f.StringVar(&maxInterval, "max-interval", "", "back up changes at least this often, even if never quiet")
	f.StringVar(&keepWithin, "keep-within", "", "keep every archive of this period")
	f.IntVar(&daily, "keep-daily", 0, "keep one archive per day for this many days")
	f.IntVar(&weekly, "keep-weekly", 0, "keep one archive per week for this many weeks")
	f.IntVar(&monthly, "keep-monthly", 0, "keep one archive per month for this many months")
	f.IntVar(&shrink, "shrink-guard", 0, "hold pruning if a backup has fewer than this percent of the files (0 = off)")
	f.BoolVar(&reset, "reset", false, "drop the pool's own settings first")
	return cmd
}

func printBackupSettings(w io.Writer, v model.BackupSettingsView) {
	who := "Defaults"
	if v.Pool != "" {
		who = "Pool " + v.Pool
	}
	e := v.Effective
	fmt.Fprintf(w, "%s: quiet %v, max interval %v, keep within %v, daily %d, weekly %d, monthly %d, shrink guard %d%%\n", who,
		time.Duration(e.QuietS)*time.Second, time.Duration(e.MaxIntervalS)*time.Second, time.Duration(e.KeepWithinS)*time.Second,
		e.KeepDaily, e.KeepWeekly, e.KeepMonthly, e.ShrinkGuardPct)
}

func (a *App) backupStatusCmd() *cobra.Command {
	var viaHub bool
	cmd := &cobra.Command{Use: "status [<pool>] [--via-hub]", Short: "Show the backup state of the pools", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := ""
			if len(args) == 1 {
				ref = args[0]
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			if viaHub {
				v, err := s.HubBackupInfo(cmd.Context())
				if err != nil {
					return err
				}
				if ref != "" {
					v.Pools = hubPools(v.Pools, ref)
					if len(v.Pools) == 0 {
						return usagef("the hub lists no pool %q of this device", ref)
					}
				}
				return a.out(v, func(w io.Writer) { printHubBackup(w, v, time.Now()) })
			}
			vs, err := s.BackupStatus(cmd.Context(), ref)
			if err != nil {
				return err
			}
			vs = nonNil(vs)
			return a.out(vs, func(w io.Writer) { printBackupStatus(w, vs, time.Now()) })
		}}
	cmd.Flags().BoolVar(&viaHub, "via-hub", false, "show the hub's backups of this device's pools (blackup backup remote set)")
	return cmd
}

// hubPools returns the pools ref names: by exact ID, else by name, else by an
// ID prefix of at least 4 characters. The order is that of store.Resolve: a
// name that looks like the ID of another pool must not take its place.
func hubPools(pools []model.HubBackupPool, ref string) []model.HubBackupPool {
	for _, names := range []func(model.HubBackupPool) bool{
		func(p model.HubBackupPool) bool { return p.PoolID == ref },
		func(p model.HubBackupPool) bool { return p.Pool == ref },
		func(p model.HubBackupPool) bool {
			return len(ref) >= 4 && strings.HasPrefix(p.PoolID, strings.ToLower(ref))
		},
	} {
		var hits []model.HubBackupPool
		for _, p := range pools {
			if names(p) {
				hits = append(hits, p)
			}
		}
		if len(hits) > 0 {
			return hits
		}
	}
	return nil
}

// printHubBackup shows the hub's backups of this device's pools, their
// settings and whether they can be changed from here.
func printHubBackup(w io.Writer, v model.HubBackupView, now time.Time) {
	var sts []model.BackupStatusView
	for _, p := range v.Pools {
		if p.Status != nil {
			sts = append(sts, *p.Status)
		}
	}
	if len(sts) > 0 {
		printBackupStatus(w, sts, now)
		fmt.Fprintln(w)
	}
	for _, p := range v.Pools {
		if p.Status == nil {
			fmt.Fprintf(w, "%s: not backed up on the hub\n", escapeControl(p.Pool))
			continue
		}
		printBackupSettings(w, p.Settings)
	}
	if v.RemoteSettings.Allowed {
		fmt.Fprintln(w, "\nSettings can be changed from here: blackup backup set <pool> --via-hub …")
		printRemoteSettings(w, v.RemoteSettings)
	} else {
		fmt.Fprintln(w, "\nSettings can be changed only on the hub (there: blackup backup remote-settings allow).")
	}
}

// relTime is when a due time comes, seen from now: "now", "in 12 min" or
// the local time.
func relTime(t time.Time, now time.Time) string {
	d := t.Sub(now)
	switch {
	case d <= 0:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("in %d min", int(math.Ceil(d.Minutes())))
	}
	return "at " + localMinute(t)
}

// ago is a past time as in spec §7.4: "today 14:02", "yesterday 09:15",
// "2 days ago", or the date for anything older than a week.
func ago(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	day := func(x time.Time) time.Time {
		y, m, d := x.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	switch days := int(day(now).Sub(day(t)) / (24 * time.Hour)); {
	case days == 0:
		return "today " + t.Format("15:04")
	case days == 1:
		return "yesterday " + t.Format("15:04")
	case days > 1 && days < 7:
		return fmt.Sprintf("%d days ago", days)
	}
	return localMinute(t)
}

// printBackupStatus prints the table of spec §7.4; a pool's notes (why it
// fails, what looks suspicious) follow its row, indented to the STATE
// column.
func printBackupStatus(w io.Writer, vs []model.BackupStatusView, now time.Time) {
	if len(vs) == 0 {
		fmt.Fprintln(w, "No pool is backed up on this device (blackup backup enable <pool>).")
		return
	}
	var table bytes.Buffer
	tw := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "POOL\tSTATE\tLAST SUCCESS\tNEXT\tARCHIVES\tSIZE (dedup)")
	for _, v := range vs {
		last := "never"
		if v.LastSuccess != nil {
			last = ago(*v.LastSuccess, now)
		}
		next := "-"
		switch {
		case v.OnChange:
			next = "on change"
		case v.Next != nil:
			next = relTime(*v.Next, now)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", escapeControl(v.Pool), v.State, last, next, v.Archives, humanBytes(v.DedupBytes))
	}
	tw.Flush()
	rows := strings.Split(strings.TrimSuffix(table.String(), "\n"), "\n")
	fmt.Fprintln(w, rows[0])
	indent := strings.Repeat(" ", strings.Index(rows[0], "STATE"))
	for i, v := range vs {
		fmt.Fprintln(w, rows[i+1])
		for _, n := range backupNotes(v) {
			fmt.Fprintf(w, "%s%s\n", indent, escapeControl(n))
		}
	}
}

func backupNotes(v model.BackupStatusView) []string {
	var notes []string
	if v.FailingSince != nil {
		notes = append(notes, fmt.Sprintf("since %s: %s", localMinute(*v.FailingSince), v.LastError))
	} else if v.LastError != "" && v.State == model.BackupConfigError {
		notes = append(notes, v.LastError)
	}
	if v.Suspicious != "" {
		notes = append(notes, v.Suspicious)
	}
	if v.PartialSync {
		notes = append(notes, "the last archive was taken while the pool was still syncing")
	}
	if v.LastWarning != "" {
		notes = append(notes, "warning: "+v.LastWarning)
	}
	if v.Reason == model.BackupReasonPaused {
		notes = append(notes, v.Reason)
	}
	return notes
}

func (a *App) backupRunCmd() *cobra.Command {
	var noWait, accept bool
	cmd := &cobra.Command{Use: "run <pool> [--no-wait] [--accept-shrink]", Short: "Back a pool up now", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.BackupRun(cmd.Context(), model.BackupRunRequest{Pool: args[0], NoWait: noWait, AcceptShrink: accept})
			if err != nil {
				return err
			}
			if err := a.out(v, func(w io.Writer) { printBackupStatus(w, []model.BackupStatusView{v}, time.Now()) }); err != nil {
				return err
			}
			// the status is printed; a run that did not succeed exits 1, so
			// that scripts notice
			switch v.State {
			case model.BackupFailing, model.BackupConfigError, model.BackupSuspicious:
				if !noWait {
					return fmt.Errorf("the backup of %s did not succeed (%s)", escapeControl(v.Pool), v.State)
				}
			}
			return nil
		}}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "queue the run and return at once")
	cmd.Flags().BoolVar(&accept, "accept-shrink", false, "confirm that the pool shrank on purpose (prunes again)")
	return cmd
}

func (a *App) backupLogCmd() *cobra.Command {
	var since string
	var failed bool
	var limit int
	cmd := &cobra.Command{Use: "log <pool> [--since 7d] [--failed] [--limit n]", Short: "Show past backup runs", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			q := model.BackupLogQuery{FailedOnly: failed, Limit: limit}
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
			es, err := s.BackupLog(cmd.Context(), args[0], q)
			if err != nil {
				return err
			}
			es = nonNil(es)
			return a.out(es, func(w io.Writer) {
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "START\tRESULT\tARCHIVE\tFILES\tNEW\tPRUNED\tMESSAGE")
				for _, e := range es {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%d\t%s\n", localMinute(e.Start), e.Result, escapeControl(e.Archive), e.Files, humanBytes(e.NewBytes), e.Pruned,
						escapeControl(strings.ReplaceAll(e.Message, "\n", " ")))
				}
				tw.Flush()
			})
		}}
	cmd.Flags().StringVar(&since, "since", "", "only runs since then (24h, 7d or an RFC 3339 time)")
	cmd.Flags().BoolVar(&failed, "failed", false, "only failed or suspicious runs")
	cmd.Flags().IntVar(&limit, "limit", 50, "show at most this many runs (0 = all)")
	return cmd
}

func (a *App) backupEnvCmd() *cobra.Command {
	return &cobra.Command{Use: "env <pool>", Short: "Print shell exports for using borg by hand (borg list, extract, mount)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.BackupEnv(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			v.Lines = nonNil(v.Lines)
			return a.out(v, func(w io.Writer) { fmt.Fprintln(w, strings.Join(v.Lines, "\n")) })
		}}
}

func (a *App) backupReindexCmd() *cobra.Command {
	return &cobra.Command{Use: "reindex <pool>", Short: "Rebuild the local list of what each archive contains", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.BackupReindex(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.out(v, func(w io.Writer) { fmt.Fprintf(w, "Index of %s rebuilt: %d archives.\n", v.Pool, v.Archives) })
		}}
}

func (a *App) backupRemoteSettingsCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "remote-settings", Short: "Let pool members change their pools' backup settings from their devices",
		Args: noArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	set := func(cmd *cobra.Command, req model.RemoteSettingsRequest) error {
		s, err := a.svc()
		if err != nil {
			return err
		}
		v, err := s.SetRemoteSettings(cmd.Context(), req)
		if err != nil {
			return err
		}
		return a.out(v, func(w io.Writer) { printRemoteSettings(w, v) })
	}
	var minWithin, maxQuiet, maxMaxInterval string
	var minDaily, minWeekly, minMonthly, minShrink int
	allow := &cobra.Command{
		Use:   "allow [--min-keep-within 1d] [--min-keep-daily 7] [--min-keep-weekly 4] [--min-keep-monthly 0] [--min-shrink-guard <pct>] [--max-quiet 1h] [--max-max-interval 1d]",
		Short: "Allow members to change their pools' backup settings within limits", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			lim := model.DefaultRemoteSettingsLimits()
			secs := func(flag, v string, dst *int) error {
				if !cmd.Flags().Changed(flag) {
					return nil
				}
				d, err := parseDur(v)
				if err != nil {
					return err
				}
				*dst = int(d / time.Second)
				return nil
			}
			num := func(flag string, v int, dst *int) error {
				if !cmd.Flags().Changed(flag) {
					return nil
				}
				if v < 0 {
					return usagef("--%s must not be negative", flag)
				}
				*dst = v
				return nil
			}
			for _, err := range []error{
				secs("min-keep-within", minWithin, &lim.MinKeepWithinS), num("min-keep-daily", minDaily, &lim.MinKeepDaily),
				num("min-keep-weekly", minWeekly, &lim.MinKeepWeekly), num("min-keep-monthly", minMonthly, &lim.MinKeepMonthly),
				secs("max-quiet", maxQuiet, &lim.MaxQuietS), secs("max-max-interval", maxMaxInterval, &lim.MaxMaxIntervalS),
			} {
				if err != nil {
					return err
				}
			}
			if cmd.Flags().Changed("min-shrink-guard") {
				if minShrink < 1 || minShrink > 100 {
					return usagef("--min-shrink-guard must be between 1 and 100 (members can never switch the guard off)")
				}
				lim.MinShrinkGuardPct = minShrink
			}
			return set(cmd, model.RemoteSettingsRequest{Allow: true, Limits: &lim})
		}}
	f := allow.Flags()
	f.StringVar(&minWithin, "min-keep-within", "", "members cannot keep every archive for less than this (default 1d)")
	f.IntVar(&minDaily, "min-keep-daily", 0, "members cannot keep fewer daily archives (default 7)")
	f.IntVar(&minWeekly, "min-keep-weekly", 0, "members cannot keep fewer weekly archives (default 4)")
	f.IntVar(&minMonthly, "min-keep-monthly", 0, "members cannot keep fewer monthly archives (default 0)")
	f.IntVar(&minShrink, "min-shrink-guard", 0, "members cannot set the shrink guard below this percent (default: the current default shrink guard)")
	f.StringVar(&maxQuiet, "max-quiet", "", "members cannot wait longer than this after a change (default 1h)")
	f.StringVar(&maxMaxInterval, "max-max-interval", "", "members cannot set a longer max interval (default 1d)")
	deny := &cobra.Command{Use: "deny", Short: "Only this device can change the backup settings (the default)", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error { return set(cmd, model.RemoteSettingsRequest{}) }}
	status := &cobra.Command{Use: "status", Short: "Show whether members may change backup settings, and the limits", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.RemoteSettingsStatus(cmd.Context())
			if err != nil {
				return err
			}
			return a.out(v, func(w io.Writer) { printRemoteSettings(w, v) })
		}}
	cmd.AddCommand(allow, deny, status)
	return cmd
}

func printRemoteSettings(w io.Writer, v model.RemoteSettingsView) {
	yes := "no (only on this device)"
	if v.Allowed {
		yes = "yes"
	}
	l := v.Limits
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	fmt.Fprintf(w, "Members may change backup settings: %s\n", yes)
	fmt.Fprintf(w, "Limits: keep within ≥ %v, daily ≥ %d, weekly ≥ %d, monthly ≥ %d, shrink guard ≥ %d%%, quiet ≤ %v, max interval ≤ %v\n",
		sec(l.MinKeepWithinS), l.MinKeepDaily, l.MinKeepWeekly, l.MinKeepMonthly, l.MinShrinkGuardPct, sec(l.MaxQuietS), sec(l.MaxMaxIntervalS))
}
