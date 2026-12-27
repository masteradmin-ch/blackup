package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) notifyCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "notify", Short: "Alarms and how they reach you (ntfy, mail, Uptime Kuma)", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(a.notifyStatusCmd(), a.notifyHistoryCmd(), a.notifyAckCmd(), a.notifySetCmd(),
		a.notifySwitchCmd("enable", true), a.notifySwitchCmd("disable", false), a.notifyStaleCmd(), a.notifyTestCmd())
	return cmd
}

// nonNilNotify makes every list of v marshal as [] instead of null.
func nonNilNotify(v model.NotifyStatusView) model.NotifyStatusView {
	v.Channels, v.Alarms, v.Stale = nonNil(v.Channels), nonNil(v.Alarms), nonNil(v.Stale)
	for i := range v.Channels {
		v.Channels[i].Events = nonNil(v.Channels[i].Events)
	}
	return v
}

// alarmTitle marks the alarms of the hub (F16).
func alarmTitle(al model.AlarmView) string {
	if al.OnHub {
		return "[hub] " + al.Title
	}
	return al.Title
}

// alarmText is an alarm's text with the start of the problem, if known, in
// local time first (G13).
func alarmText(al model.AlarmView) string {
	text := escapeControl(al.Text)
	switch {
	case al.Since == nil:
		return text
	case text == "":
		return "since " + localMinute(*al.Since)
	}
	return "since " + localMinute(*al.Since) + ": " + text
}

func optMinute(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return localMinute(*t)
}

// printAlarms lists unresolved alarms with start, last check and text;
// unacknowledged ones are marked NEW (spec §6.4).
func printAlarms(w io.Writer, as []model.AlarmView) {
	if len(as) == 0 {
		fmt.Fprintln(w, "No unresolved alarms.")
		return
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSINCE\tLAST CHECK\tSTATE\tALARM")
	unread := false
	for _, al := range as {
		state := "NEW"
		if al.Acked != nil {
			state = "read"
		} else {
			unread = true
		}
		if al.Severity == model.SeverityHint {
			state += " (hint)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", escapeControl(al.ID), localMinute(al.Raised), optMinute(al.LastCheck), state, escapeControl(alarmTitle(al)))
	}
	tw.Flush()
	for _, al := range as {
		if text := alarmText(al); text != "" {
			fmt.Fprintf(w, "  %s: %s\n", escapeControl(al.ID), text)
		}
	}
	if unread {
		fmt.Fprintln(w, "Mark as read: blackup notify ack <id> (or --all)")
	}
}

func (a *App) notifyStatusCmd() *cobra.Command {
	return &cobra.Command{Use: "status", Short: "Show channels and unresolved alarms", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			v, err := s.NotifyStatus(cmd.Context())
			if err != nil {
				return err
			}
			v = nonNilNotify(v)
			return a.out(v, func(w io.Writer) { printNotifyStatus(w, v) })
		}}
}

func printNotifyStatus(w io.Writer, v model.NotifyStatusView) {
	if v.ConfigError != "" {
		fmt.Fprintf(w, "Notifications are off: %s\n\n", escapeControl(v.ConfigError))
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "CHANNEL\tON\tEVENTS\tTARGET\tLAST OK\tLAST ERROR")
	for _, c := range v.Channels {
		on := "no"
		if c.Enabled {
			on = "yes"
		}
		bad := c.Problem
		if bad == "" && c.LastError != "" {
			bad = c.LastError
			if c.LastErrorAt != nil {
				bad = localMinute(*c.LastErrorAt) + ": " + bad
			}
		}
		var queue []string
		if c.Pending > 0 {
			queue = append(queue, fmt.Sprintf("%d waiting", c.Pending))
		}
		if c.Dropped > 0 {
			queue = append(queue, fmt.Sprintf("%d dropped", c.Dropped))
		}
		if len(queue) > 0 {
			bad = strings.TrimPrefix(bad+" ("+strings.Join(queue, ", ")+")", " ")
		}
		if bad == "" {
			bad = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", c.Name, on, strings.Join(c.Events, ","), escapeControl(c.Target), optMinute(c.LastOK), escapeControl(bad))
	}
	tw.Flush()
	fmt.Fprintf(w, "\nAlarm after %s of failing backups, disk alarm below %d%% free, reminders: %s\n",
		keepText(v.AlarmAfterS), v.DiskMinFreePct, remindText(v.RemindS))
	for _, s := range v.Stale {
		fmt.Fprintf(w, "Hint when %s is not seen for %s\n", escapeControl(displayName(s.Name, s.Device)), keepText(s.AfterS))
	}
	fmt.Fprintln(w)
	printAlarms(w, v.Alarms)
	if v.HubError != "" {
		fmt.Fprintf(w, "Alarms of the hub not shown: %s\n", escapeControl(v.HubError))
	}
}

func remindText(s int) string {
	if s == 0 {
		return "off"
	}
	return "every " + keepText(s)
}

func (a *App) notifyHistoryCmd() *cobra.Command {
	var since string
	cmd := &cobra.Command{Use: "history [--since 30d]", Short: "Show past alarms, resolved ones too", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			var t time.Time
			if since != "" {
				var err error
				if t, err = parseSince(since, time.Now()); err != nil {
					return err
				}
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			as, err := s.NotifyHistory(cmd.Context(), t)
			if err != nil {
				return err
			}
			as = nonNil(as)
			return a.out(as, func(w io.Writer) {
				if len(as) == 0 {
					fmt.Fprintln(w, "No alarms.")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				fmt.Fprintln(tw, "ID\tRAISED\tREAD\tRESOLVED\tALARM")
				for _, al := range as {
					res := "open"
					if al.Resolved != nil {
						res = localMinute(*al.Resolved)
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", escapeControl(al.ID), localMinute(al.Raised), optMinute(al.Acked), res, escapeControl(alarmTitle(al)))
				}
				tw.Flush()
			})
		}}
	cmd.Flags().StringVar(&since, "since", "", "only alarms raised since then (24h, 30d or an RFC 3339 time)")
	return cmd
}

func (a *App) notifyAckCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{Use: "ack <id> | --all", Short: "Mark alarms as read (they stay listed until resolved)", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) == 1) {
				return usagef("give an alarm id or --all")
			}
			req := model.NotifyAckRequest{All: all}
			if len(args) == 1 {
				req.ID = args[0]
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.NotifyAck(cmd.Context(), req)
			if err != nil {
				return err
			}
			return a.out(r, func(w io.Writer) {
				where := ""
				switch {
				case r.OnHub && req.All:
					where = " (including the hub's)"
				case r.OnHub:
					where = " on the hub"
				}
				fmt.Fprintf(w, "%d alarm(s) marked as read%s.\n", r.Acked, where)
			})
		}}
	cmd.Flags().BoolVar(&all, "all", false, "mark every unresolved alarm as read")
	return cmd
}

// secretPath makes a secret file the user names absolute (the daemon runs
// elsewhere) and refuses one that others can read. The daemon checks again
// when it reads the file.
func secretPath(flag, p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", usagef("--%s: %v", flag, err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", usagef("--%s: %v", flag, err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", usagef("--%s: %s is readable by others; run chmod 600 %s", flag, abs, abs)
	}
	return abs, nil
}

// ntfyServer is the server of the ntfy channel in st, "" if not listed.
func ntfyServer(st model.NotifyStatusView) string {
	for _, c := range st.Channels {
		if c.Name == "ntfy" {
			server, _, _ := strings.Cut(c.Target, " (")
			return server
		}
	}
	return ""
}

var notifySetFlags = []string{"url", "generate-topic", "topic-file", "token-file", "host", "port", "tls", "user", "password-file",
	"from", "to", "push-url-file", "interval", "events", "alarm-after", "disk-min-free", "remind"}

func (a *App) notifySetCmd() *cobra.Command {
	var req model.NotifySetRequest
	var url, topicFile, tokenFile, host, tlsMode, user, pwFile, from, pushFile, interval, alarmAfter, disk, remind string
	var port int
	var to, events []string
	cmd := &cobra.Command{Use: "set [ntfy|mail|kuma] [flags]", Short: "Configure a channel, or (without channel) the alarm settings", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				req.Channel = args[0]
			}
			fl := cmd.Flags()
			changed := false
			for _, n := range notifySetFlags {
				changed = changed || fl.Changed(n)
			}
			if !changed {
				return usagef("nothing to set (see --help)")
			}
			if req.GenerateTopic && fl.Changed("topic-file") {
				return usagef("--generate-topic and --topic-file exclude each other")
			}
			str := func(name, v string) *string {
				if fl.Changed(name) {
					return &v
				}
				return nil
			}
			req.URL, req.Host, req.TLS, req.User, req.From = str("url", url), str("host", host), str("tls", tlsMode), str("user", user), str("from", from)
			for _, sf := range []struct {
				flag, path string
				dst        **string
			}{
				{"topic-file", topicFile, &req.TopicFile}, {"token-file", tokenFile, &req.TokenFile},
				{"password-file", pwFile, &req.PasswordFile}, {"push-url-file", pushFile, &req.PushURLFile},
			} {
				if !fl.Changed(sf.flag) {
					continue
				}
				p, err := secretPath(sf.flag, sf.path)
				if err != nil {
					return err
				}
				*sf.dst = &p
			}
			if fl.Changed("port") {
				req.Port = &port
			}
			if fl.Changed("to") {
				req.To = to
			}
			if fl.Changed("events") {
				req.Events = events
			}
			secs := func(name, v string, offOK bool) (*int, error) {
				if !fl.Changed(name) {
					return nil, nil
				}
				if offOK && v == "off" {
					z := 0
					return &z, nil
				}
				d, err := parseDur(v)
				if err != nil {
					return nil, err
				}
				n := int(d / time.Second)
				return &n, nil
			}
			var err error
			if req.IntervalS, err = secs("interval", interval, false); err != nil {
				return err
			}
			if req.AlarmAfterS, err = secs("alarm-after", alarmAfter, false); err != nil {
				return err
			}
			if req.RemindS, err = secs("remind", remind, true); err != nil {
				return err
			}
			if fl.Changed("disk-min-free") {
				n, err := strconv.Atoi(strings.TrimSuffix(disk, "%"))
				if err != nil {
					return usagef("--disk-min-free: a percentage like 10%%")
				}
				req.DiskMinFreePct = &n
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.NotifySet(cmd.Context(), req)
			if err != nil {
				return err
			}
			r.Status = nonNilNotify(r.Status)
			return a.out(r, func(w io.Writer) {
				if r.Topic != "" {
					fmt.Fprintf(w, "ntfy topic: %s\n", r.Topic)
					if server := ntfyServer(r.Status); server != "" {
						fmt.Fprintf(w, "Subscribe to it in the ntfy app (server %s).", escapeControl(server))
					} else {
						fmt.Fprint(w, "Subscribe to it in the ntfy app.")
					}
					fmt.Fprintln(w, " Treat it like a password: anyone who knows it can read your alarms. It is not shown again.")
					fmt.Fprintln(w)
				}
				for _, c := range r.Status.Channels {
					if c.Name == req.Channel && !c.Enabled {
						fmt.Fprintf(w, "Channel %s is configured but off; turn it on with: blackup notify enable %s\n\n", c.Name, c.Name)
					}
				}
				printNotifyStatus(w, r.Status)
			})
		}}
	f := cmd.Flags()
	f.StringVar(&url, "url", "", "ntfy server (default https://ntfy.sh)")
	f.BoolVar(&req.GenerateTopic, "generate-topic", false, "ntfy: create a new secret topic and show it once")
	f.StringVar(&topicFile, "topic-file", "", "ntfy: file holding the topic (chmod 600)")
	f.StringVar(&tokenFile, "token-file", "", "ntfy: file holding an access token (chmod 600)")
	f.StringVar(&host, "host", "", "mail: SMTP server")
	f.IntVar(&port, "port", 587, "mail: SMTP port")
	f.StringVar(&tlsMode, "tls", "starttls", "mail: starttls or tls")
	f.StringVar(&user, "user", "", "mail: login")
	f.StringVar(&pwFile, "password-file", "", "mail: file holding the password (chmod 600)")
	f.StringVar(&from, "from", "", "mail: sender address")
	f.StringSliceVar(&to, "to", nil, "mail: recipient (repeatable)")
	f.StringVar(&pushFile, "push-url-file", "", "kuma: file holding the push URL (chmod 600)")
	f.StringVar(&interval, "interval", "", "kuma: push every (default 10m)")
	f.StringSliceVar(&events, "events", nil, "ntfy, mail: alarm,recovery,hint (default all)")
	f.StringVar(&alarmAfter, "alarm-after", "", "alarm when a backup fails for this long (default 6h)")
	f.StringVar(&disk, "disk-min-free", "", "alarm below this much free disk (default 10%)")
	f.StringVar(&remind, "remind", "", "repeat unread alarms this often, or off (default off)")
	return cmd
}

func (a *App) notifySwitchCmd(verb string, on bool) *cobra.Command {
	return &cobra.Command{Use: verb + " <ntfy|mail|kuma>", Short: strings.ToUpper(verb[:1]) + verb[1:] + " a notification channel", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "ntfy" && args[0] != "mail" && args[0] != "kuma" {
				return usagef("unknown channel %q (ntfy, mail, kuma)", args[0])
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.NotifySet(cmd.Context(), model.NotifySetRequest{Channel: args[0], Enabled: &on})
			if err != nil {
				return err
			}
			st := nonNilNotify(r.Status)
			return a.out(st, func(w io.Writer) { printNotifyStatus(w, st) })
		}}
}

func (a *App) notifyStaleCmd() *cobra.Command {
	return &cobra.Command{Use: "stale <device> <duration|off>", Short: "Hint when a device has not been seen for this long", Args: nArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			n := 0
			if args[1] != "off" {
				d, err := parseDur(args[1])
				if err != nil {
					return err
				}
				n = int(d / time.Second)
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			r, err := s.NotifySet(cmd.Context(), model.NotifySetRequest{Channel: "stale", Device: args[0], StaleS: &n})
			if err != nil {
				return err
			}
			st := nonNilNotify(r.Status)
			return a.out(st, func(w io.Writer) { printNotifyStatus(w, st) })
		}}
}

var errSomeFailed = errors.New("some channels failed")

func (a *App) notifyTestCmd() *cobra.Command {
	return &cobra.Command{Use: "test [ntfy|mail|kuma]", Short: "Send a test message", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ch := ""
			if len(args) == 1 {
				ch = args[0]
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			rs, err := s.NotifyTest(cmd.Context(), ch)
			if err != nil {
				return err
			}
			rs = nonNil(rs)
			err = a.out(rs, func(w io.Writer) {
				if len(rs) == 0 {
					fmt.Fprintln(w, "No channel is enabled.")
				}
				for _, r := range rs {
					if r.OK {
						fmt.Fprintf(w, "%s: ok\n", r.Channel)
					} else {
						fmt.Fprintf(w, "%s: FAILED (%s)\n", r.Channel, escapeControl(r.Error))
					}
				}
			})
			for _, r := range rs {
				if err == nil && !r.OK {
					return errSomeFailed
				}
			}
			return err
		}}
}
