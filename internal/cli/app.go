// Package cli implements the blackup command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/daemon"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/update"
	"github.com/masteradmin-ch/blackup/internal/version"
)

// App holds the injectable dependencies of the CLI.
type App struct {
	Stdout    io.Writer
	Stderr    io.Writer
	Stdin     io.Reader
	Connect   func() (api.Full, error)
	RunDaemon func(ctx context.Context) error
	Editor    func(path string) error
	Getenv    func(string) string // nil: os.Getenv
	Exit      func(code int)      // nil: os.Exit (remote-serve's stall watchdog)
	// IsTerminal reports whether stdin is a terminal (for confirmation
	// prompts); nil: check os.Stdin.
	IsTerminal func() bool
	// UpdateOptions describes the installation `update` works on.
	UpdateOptions func() (update.Options, error)
	Now           func() time.Time // nil: time.Now

	json bool
}

// usageError marks mistakes in the command line itself (exit code 2).
type usageError struct{ error }

// exitError ends the command with a status code and no message; the command
// has already printed what there is to say (e.g. skipped conflicts).
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

func usagef(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }

// isStarting reports whether err is the "daemon is starting" 503 that
// internal/daemon.Run's startingGate returns while waiting for Syncthing.
// It compares against the shared model.DaemonStartingMessage constant
// (rather than a CLI-local copy of the text) so the daemon and the CLI
// cannot drift apart on the exact wording.
func isStarting(err error) bool {
	return model.KindOf(err) == model.KindInternal && err.Error() == model.DaemonStartingMessage
}

func Main(args []string) int {
	a := &App{Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin, Connect: connect, RunDaemon: runDaemon, Editor: runEditor, Getenv: os.Getenv, UpdateOptions: updateOptions}
	return a.Run(args)
}

func (a *App) Run(args []string) int {
	if a.Getenv == nil {
		a.Getenv = os.Getenv
	}
	if a.Exit == nil {
		a.Exit = os.Exit
	}
	root := a.root()
	root.SetArgs(args)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	if a.Stdin != nil {
		root.SetIn(a.Stdin)
	}
	// Notes are hints from the daemon that do not fail the command (e.g.
	// the hub was not reachable); they go to stderr, also with --json.
	ctx, notes := model.WithNotes(context.Background())
	err := root.ExecuteContext(ctx)
	for _, n := range notes.List() {
		fmt.Fprintln(a.Stderr, "note:", escapeControl(n))
	}
	if err == nil {
		return 0
	}
	var xe exitError
	if errors.As(err, &xe) {
		return xe.code
	}
	switch {
	case errors.Is(err, api.ErrUnreachable):
		fmt.Fprintln(a.Stderr, "blackup daemon is not running — start it with `systemctl --user start blackup` or `blackup daemon`")
		return 3
	case isStarting(err):
		fmt.Fprintln(a.Stderr, "blackup daemon is still starting, try again in a moment")
		return 1
	}
	fmt.Fprintln(a.Stderr, "error:", escapeError(err.Error()))
	var ue usageError
	if errors.As(err, &ue) {
		return 2
	}
	switch model.KindOf(err) {
	case model.KindUsage, model.KindNotFound, model.KindConflict:
		return 2
	}
	return 1
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:           "blackup",
		Short:         "Keep folders in sync between your devices",
		Version:       version.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          noArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.SetVersionTemplate(version.String() + "\n")
	root.PersistentFlags().BoolVar(&a.json, "json", false, "print machine readable JSON")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	root.AddCommand(a.versionCmd(), a.statusCmd(), a.daemonCmd(), a.deviceCmd(), a.poolCmd(), a.statsCmd(), a.backupCmd(), a.notifyCmd(), a.updateCmd(), a.pauseCmd(), a.resumeCmd(), a.remoteServeCmd())
	return root
}

func noArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usagef("unknown command %q for %q", args[0], cmd.CommandPath())
	}
	return nil
}

func nArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) != n {
			return usagef("%s expects %d argument(s), got %d (see --help)", cmd.CommandPath(), n, len(args))
		}
		return nil
	}
}

func rangeArgs(lo, hi int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < lo || len(args) > hi {
			return usagef("%s expects %d to %d arguments, got %d (see --help)", cmd.CommandPath(), lo, hi, len(args))
		}
		return nil
	}
}

func minArgs(n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) < n {
			return usagef("%s expects at least %d argument(s) (see --help)", cmd.CommandPath(), n)
		}
		return nil
	}
}

func (a *App) svc() (api.Full, error) { return a.Connect() }

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *App) versionCmd() *cobra.Command {
	return &cobra.Command{Use: "version", Short: "Print the version", Args: nArgs(0),
		RunE: func(*cobra.Command, []string) error {
			return a.out(map[string]string{"version": version.Version}, func(w io.Writer) { fmt.Fprintln(w, version.String()) })
		}}
}

func (a *App) statusCmd() *cobra.Command {
	return &cobra.Command{Use: "status", Short: "Show daemon, Syncthing and pool status", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			sv, err := s.Status(cmd.Context())
			if err != nil {
				return err
			}
			sv.Pools = nonNilPools(sv.Pools)
			if a.json {
				return a.out(sv, nil) // unchanged: alarms are in `notify status --json`
			}
			// unresolved alarms below; an older daemon without the notify
			// API simply has none to show
			nv, nerr := s.NotifyStatus(cmd.Context())
			if nerr == nil && nv.HubError != "" { // F16: the hub's part is a note
				model.AddNote(cmd.Context(), "alarms of the hub not shown: "+nv.HubError)
			}
			uv, uerr := s.UpdateInfo(cmd.Context())
			return a.out(sv, func(w io.Writer) {
				if sv.Paused {
					printPause(w, sv.PauseView, a.now())
					fmt.Fprintln(w)
				}
				printStatus(w, sv)
				if uerr == nil && uv.Enabled && uv.Available {
					fmt.Fprintln(w)
					printUpdateNotice(w, uv)
				}
				if nerr == nil && len(nv.Alarms) > 0 {
					fmt.Fprintln(w, "\nAlarms:")
					printAlarms(w, nv.Alarms)
				}
			})
		}}
}

func (a *App) daemonCmd() *cobra.Command {
	return &cobra.Command{Use: "daemon", Short: "Run the background service (normally started by systemd)", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error { return a.RunDaemon(cmd.Context()) }}
}

func (a *App) deviceCmd() *cobra.Command {
	dev := &cobra.Command{Use: "device", Short: "Settings of this device", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	dev.AddCommand(&cobra.Command{Use: "name [new-name]", Short: "Show or set this device's display name", Args: rangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				sv, err := s.Status(cmd.Context())
				if err != nil {
					return err
				}
				return a.out(map[string]string{"name": sv.DeviceName}, func(w io.Writer) { fmt.Fprintln(w, sv.DeviceName) })
			}
			if err := s.SetDeviceName(cmd.Context(), args[0]); err != nil {
				return err
			}
			return a.out(map[string]string{"name": args[0]}, func(w io.Writer) { fmt.Fprintf(w, "Device name set to %q.\n", args[0]) })
		}})
	dev.AddCommand(a.addressesCmd(), a.gitSettingsCmd())
	return dev
}

func connect() (api.Full, error) {
	p, err := config.ResolvePaths()
	if err != nil {
		return nil, err
	}
	// An unsafe primary socket (not an own socket) is never dialed (spec §3.2).
	socket, err := config.PickSocket(p.SocketCandidates, os.Getuid(), dialUnix)
	if err != nil {
		return nil, err
	}
	return api.NewClient(socket), nil
}

// dialUnix probes a candidate socket (v0.5.1 spec §3.2, at most 1 s).
func dialUnix(socket string) error {
	c, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return err
	}
	return c.Close()
}

// daemonSignalContext derives a context from ctx that is cancelled when the
// process receives SIGTERM or os.Interrupt, so a normal stop shuts the
// daemon down cleanly (daemon.Run then returns nil, exit code 0) instead of
// killing the process outright.
func daemonSignalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
}

func runDaemon(ctx context.Context) error {
	ctx, stop := daemonSignalContext(ctx)
	defer stop()
	paths, err := config.ResolvePaths()
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if strings.EqualFold(os.Getenv("BLACKUP_LOG_LEVEL"), "debug") {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	return daemon.Run(ctx, paths, log)
}

func runEditor(path string) error {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if ed == "" {
		ed = "vi"
	}
	cmd := exec.Command("sh", "-c", ed+` "$1"`, "sh", path)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
