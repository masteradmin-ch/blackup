package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/ledger"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) poolCmd() *cobra.Command {
	pool := &cobra.Command{Use: "pool", Short: "Create, join and manage pools", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	pool.AddCommand(a.createCmd(), a.joinCmd(), a.listCmd(), a.showCmd(), a.inviteCmd(),
		a.simpleCmd("open", "Allow new devices to join with the invite code"),
		a.simpleCmd("close", "Stop new devices from joining"),
		a.leaveCmd(), a.removeCmd(), a.conflictsCmd(), a.ignoresCmd(), a.poolSetCmd(), a.pendingCmd(), a.historyCmd(), a.poolStatsCmd(), a.eventsCmd(),
		a.poolVersionsCmd(), a.poolBrowseCmd(), a.poolRestoreCmd())
	return pool
}

// softwareLevel is the API level from which the daemon knows --software.
const softwareLevel = 7

var errNoSoftware = errors.New("the running daemon is older and does not know --software; restart it")

func (a *App) createCmd() *cobra.Command {
	var path string
	var software bool
	cmd := &cobra.Command{Use: "create <name> --path <dir>", Short: "Create a pool from a folder and print its invite code", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if path == "" {
				return usagef("--path is required")
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			if software { // an older daemon would refuse the field with a decode error
				sv, err := s.Status(cmd.Context())
				if err != nil {
					return err
				}
				if sv.APILevel < softwareLevel {
					return errNoSoftware
				}
			}
			res, err := s.CreatePool(cmd.Context(), args[0], path, software)
			if err != nil {
				return err
			}
			res.Pool.MemberList = nonNilMembers(res.Pool.MemberList)
			return a.out(res, func(w io.Writer) {
				fmt.Fprintf(w, "Created pool %q at %s.\n\nInvite code (share it privately, e.g. via Signal):\n\n%s\n\n", res.Pool.Name, escapeControl(res.Pool.Path), res.Code)
				fmt.Fprintf(w, "Anyone with this code can join while the pool is open.\nClose it when all devices joined: blackup pool close %s\n", res.Pool.Name)
			})
		}}
	cmd.Flags().StringVar(&path, "path", "", "folder to share (created if missing)")
	cmd.Flags().BoolVar(&software, "software", false, "do not sync folders named build, dist and target")
	return cmd
}

func (a *App) joinCmd() *cobra.Command {
	var path, name string
	cmd := &cobra.Command{Use: "join <code> [--path <dir>]", Short: "Join a pool with an invite code", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			code := args[0]
			if code == "-" {
				line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				if code = strings.TrimSpace(line); code == "" {
					return usagef("no invite code on standard input")
				}
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			sum, err := s.JoinPool(cmd.Context(), code, path, name)
			if err != nil {
				return err
			}
			sum.MemberList = nonNilMembers(sum.MemberList)
			return a.out(sum, func(w io.Writer) {
				fmt.Fprintf(w, "Joining pool %q into %s.\nExisting files there are kept; nothing is deleted.\n", sum.Name, escapeControl(sum.Path))
				fmt.Fprintf(w, "Waiting for a member to come online - check with: blackup pool show %s\n", sum.Name)
			})
		}}
	cmd.Flags().StringVar(&path, "path", "", "local folder for the pool (default: <default_pool_dir>/<pool name>; may already contain files)")
	cmd.Flags().StringVar(&name, "name", "", "local name if the pool's name is already taken here")
	return cmd
}

func (a *App) listCmd() *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List pools on this device", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			pools, err := s.ListPools(cmd.Context())
			if err != nil {
				return err
			}
			pools = nonNilPools(pools)
			return a.out(pools, func(w io.Writer) { poolTable(w, pools) })
		}}
}

func (a *App) showCmd() *cobra.Command {
	return &cobra.Command{Use: "show <pool>", Short: "Show members, sync state and settings of a pool", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			d, err := s.ShowPool(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			d.MemberList, d.Ignores = nonNilMembers(d.MemberList), nonNil(d.Ignores)
			return a.out(d, func(w io.Writer) { printDetail(w, d) })
		}}
}

func (a *App) inviteCmd() *cobra.Command {
	return &cobra.Command{Use: "invite <pool>", Short: "Print the current invite code", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			code, err := s.Invite(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.out(map[string]string{"code": code}, func(w io.Writer) { fmt.Fprintln(w, code) })
		}}
}

var simpleMessages = map[string]string{
	"open":  "Pool %q is open: devices with the invite code can join.\n",
	"close": "Pool %q is closed: nobody can join until a member runs 'blackup pool open'.\n",
}

func (a *App) simpleCmd(action, short string) *cobra.Command {
	return &cobra.Command{Use: action + " <pool>", Short: short, Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			fns := map[string]func() error{
				"open":  func() error { return s.OpenPool(cmd.Context(), args[0]) },
				"close": func() error { return s.ClosePool(cmd.Context(), args[0]) },
			}
			if err := fns[action](); err != nil {
				return err
			}
			return a.out(map[string]bool{"ok": true}, func(w io.Writer) { fmt.Fprintf(w, simpleMessages[action], args[0]) })
		}}
}

// yesHelp describes --yes of the commands that ask before they act.
const yesHelp = "do not ask for confirmation (for scripts that run on a terminal)"

// confirmed asks question, on stderr as confirm does, when somebody is there
// to answer: not with --yes, --json or without a terminal.
func (a *App) confirmed(cmd *cobra.Command, yes bool, question string) bool {
	if yes || a.json || !a.terminal() {
		return true
	}
	fmt.Fprintf(a.Stderr, "%s [y/N] ", question)
	if a.saidYes(cmd) {
		return true
	}
	fmt.Fprintln(a.Stderr, "Aborted.")
	return false
}

func (a *App) leaveCmd() *cobra.Command {
	var yes bool
	c := &cobra.Command{Use: "leave <pool>", Short: "Leave the pool on this device (files stay)", Args: nArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			if !a.confirmed(cmd, yes, fmt.Sprintf(`Leave pool "%s" on this device? Its files stay here.`, escapeControl(args[0]))) {
				return exitError{1}
			}
			res, err := s.LeavePool(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			return a.out(struct {
				OK   bool   `json:"ok"`
				Note string `json:"note,omitempty"`
			}{true, res.Note}, func(w io.Writer) {
				fmt.Fprintf(w, "Left pool %q. The files in its folder stay where they are.\n", args[0])
				if res.Note != "" {
					fmt.Fprintf(w, "Note: %s\n", escapeControl(res.Note))
				}
			})
		}}
	c.Flags().BoolVar(&yes, "yes", false, yesHelp)
	return c
}

func (a *App) removeCmd() *cobra.Command {
	var yes bool
	c := &cobra.Command{Use: "remove <pool> <device>", Short: "Remove another device from the pool (renews the invite code)", Args: nArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			if !a.confirmed(cmd, yes, fmt.Sprintf(`Remove %s from pool "%s"? Its files stay on that device, and old invite codes stop working.`,
				escapeControl(args[1]), escapeControl(args[0]))) {
				return exitError{1}
			}
			if err := s.RemoveMember(cmd.Context(), args[0], args[1]); err != nil {
				return err
			}
			return a.out(map[string]bool{"ok": true}, func(w io.Writer) {
				fmt.Fprintf(w, "Removed %s from pool %q. Old invite codes no longer work; get a new one with: blackup pool invite %s\n", escapeControl(args[1]), args[0], escapeControl(args[0]))
			})
		}}
	c.Flags().BoolVar(&yes, "yes", false, yesHelp)
	return c
}

func (a *App) ignoresCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ignores <pool> [add|remove|edit] [pattern...]",
		Short: "Show or change what is not synced in a pool",
		Args:  minArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			ref, ctx := args[0], cmd.Context()
			var result []string
			if len(args) == 1 {
				result, err = s.Ignores(ctx, ref)
			} else {
				action, patterns := args[1], args[2:]
				switch action {
				case "add", "remove":
					if len(patterns) == 0 {
						return usagef("ignores %s needs at least one pattern", action)
					}
					if action == "add" {
						result, err = s.AddIgnores(ctx, ref, patterns)
					} else {
						result, err = s.RemoveIgnores(ctx, ref, patterns)
					}
				case "edit":
					if len(patterns) != 0 {
						return usagef("ignores edit takes no patterns")
					}
					result, err = a.editIgnores(cmd, s, ref)
				default:
					return usagef("unknown ignores action %q (use add, remove or edit)", action)
				}
			}
			if err != nil {
				return err
			}
			return a.out(map[string][]string{"patterns": nonNil(result)}, func(w io.Writer) {
				if len(result) == 0 {
					fmt.Fprintln(w, "No ignore patterns.")
					return
				}
				for _, p := range result {
					fmt.Fprintln(w, escapeControl(p))
				}
			})
		},
	}
}

func (a *App) editIgnores(cmd *cobra.Command, s api.Service, ref string) ([]string, error) {
	cur, err := s.Ignores(cmd.Context(), ref)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp("", "blackup-ignores-*.txt")
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	// Only these two lines are skipped below: the name of a file may begin with
	// "#", and a line that vanished would let it sync.
	header := fmt.Sprintf("# Ignore patterns for pool %s - one per line. Save and close to apply.\n# These two lines are skipped. Your own comments begin with //.\n", ref)
	fmt.Fprint(f, header)
	skip := map[string]bool{}
	for l := range strings.Lines(header) {
		skip[strings.TrimSpace(l)] = true
	}
	for _, p := range cur {
		fmt.Fprintln(f, p)
	}
	f.Close()
	if err := a.Editor(f.Name()); err != nil {
		return nil, fmt.Errorf("editor: %w", err)
	}
	b, err := os.ReadFile(f.Name())
	if err != nil {
		return nil, err
	}
	var next []string
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	// a longer pattern could never be written to the pool log anyway
	sc.Buffer(make([]byte, 0, 64<<10), ledger.MaxLineBytes)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !skip[line] {
			next = append(next, line)
		}
	}
	if err := sc.Err(); errors.Is(err, bufio.ErrTooLong) {
		return nil, model.Errorf(model.KindUsage, "edited ignore list has a line too long (limit %d bytes); nothing changed", ledger.MaxLineBytes)
	} else if err != nil {
		return nil, fmt.Errorf("read edited ignore list (nothing changed): %w", err)
	}
	return s.SetIgnores(cmd.Context(), ref, next)
}
