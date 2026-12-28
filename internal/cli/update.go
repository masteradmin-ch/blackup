package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/config"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/update"
	"github.com/masteradmin-ch/blackup/internal/version"
)

func (a *App) updateCmd() *cobra.Command {
	var check, yes bool
	var auto string
	cmd := &cobra.Command{
		Use:   "update [--yes] | --check | --auto-check on|off",
		Short: "Update blackup to the latest version",
		Long: `Downloads the latest release from GitHub, checks it, replaces the installed
files and restarts the daemon. If the new version does not answer within a
minute, everything is put back and the old version runs again.

--check only looks whether there is a new version. --auto-check switches the
daily check on or off (default: on); it sends nothing about this device.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			setAuto := cmd.Flags().Changed("auto-check")
			if (check && setAuto) || (yes && (check || setAuto)) {
				return usagef("use only one of --yes, --check and --auto-check")
			}
			if setAuto && auto != "on" && auto != "off" {
				return usagef("--auto-check takes on or off")
			}
			if !check && !setAuto {
				return a.update(cmd, yes)
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			ask := s.UpdateCheck
			if setAuto {
				ask = func(ctx context.Context) (model.UpdateView, error) {
					return s.UpdateSettings(ctx, model.UpdateSettingsRequest{Enabled: auto == "on"})
				}
			}
			v, err := ask(cmd.Context())
			if err != nil {
				return err
			}
			return a.out(v, func(w io.Writer) {
				if check {
					printUpdate(w, v)
				}
				printAutoCheck(w, v)
			})
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "only look for a new version")
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	cmd.Flags().StringVar(&auto, "auto-check", "", "the daily check: on or off")
	return cmd
}

// update installs the latest release. With --json every step is one line.
func (a *App) update(cmd *cobra.Command, yes bool) error {
	if !yes && !a.terminal() {
		return usagef("this needs a terminal to ask, or --yes")
	}
	opts, err := a.UpdateOptions()
	if err != nil {
		return err
	}
	// A signal stops the update while nothing has changed yet; later it is
	// ignored. Someone who no longer reads the output does not matter either.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer stop()
	if !yes {
		opts.Confirm = func(from, to string) bool {
			fmt.Fprintf(a.Stderr, "Update blackup %s to %s and restart the daemon? [y/N] ", from, to)
			answer := make(chan bool, 1)
			go func() { answer <- a.saidYes(cmd) }()
			select {
			case yes := <-answer:
				return yes
			case <-ctx.Done():
				fmt.Fprintln(a.Stderr)
				return false
			}
		}
	}
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	defer signal.Stop(pipe)

	say := func(s update.Step) {
		if a.json {
			json.NewEncoder(a.Stdout).Encode(s)
		} else {
			fmt.Fprintln(a.Stdout, escapeError(s.Text))
		}
	}
	res, err := update.Run(ctx, opts, say)
	switch {
	case errors.Is(err, update.ErrUpToDate):
		say(update.Step{Step: "done", Text: fmt.Sprintf("blackup %s is the latest version.", res.From), Result: &res})
		return nil
	case errors.Is(err, update.ErrDeclined):
		fmt.Fprintln(a.Stderr, "Nothing changed.")
		return exitError{1}
	case err != nil:
		if a.json {
			failed := update.Step{Step: "failed", Text: err.Error(), Result: &res}
			if errors.Is(err, update.ErrRunning) {
				failed.Code = update.CodeRunning
			}
			say(failed)
			return exitError{1}
		}
		return err
	}
	text := fmt.Sprintf("Updated blackup %s to %s. The daemon runs the new version.", res.From, res.To)
	if res.Daemon == update.DaemonNotRunning {
		text = fmt.Sprintf("Updated blackup %s to %s. The daemon was not running and was not started.", res.From, res.To)
	}
	say(update.Step{Step: "done", Text: text, Result: &res})
	return nil
}

// updateOptions describes this installation to internal/update.
func updateOptions() (update.Options, error) {
	paths, err := config.ResolvePaths()
	if err != nil {
		return update.Options{}, err
	}
	if by := update.ManagedBy(paths.ManagedFile()); by != "" {
		return update.Options{}, usagef("this installation is updated with %s, not with this command", by)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return update.Options{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return update.Options{}, err
	}
	target, err := update.Locate(exe, update.Env{Getenv: os.Getenv, Home: home, StateDir: paths.StateDir()})
	if err != nil {
		return update.Options{}, usageError{err}
	}
	return update.Options{
		Current: version.Version, Target: target, Source: update.DefaultSource(os.Getenv),
		ConfigFile: paths.ConfigFile, Getenv: os.Getenv, Systemd: os.Getenv("BLACKUP_HOME") == "",
		Socket: func() string {
			s, err := config.PickSocket(paths.SocketCandidates, os.Getuid(), dialUnix)
			if err != nil || dialUnix(s) != nil {
				return ""
			}
			return s
		},
		Starting: isStarting,
		Status: func(ctx context.Context) (string, error) {
			s, err := config.PickSocket(paths.SocketCandidates, os.Getuid(), dialUnix)
			if err != nil {
				return "", err
			}
			v, err := api.NewClient(s).Status(ctx)
			return strings.TrimPrefix(v.Version, "blackup "), err // see version.String
		},
	}, nil
}

func printUpdate(w io.Writer, v model.UpdateView) {
	switch {
	case v.Available:
		printUpdateNotice(w, v)
	case v.Latest == v.Current:
		fmt.Fprintf(w, "blackup %s is the latest version.\n", escapeControl(v.Current))
	default: // a development build, or newer than the release
		fmt.Fprintf(w, "The latest release is %s. This is %s, there is nothing to update.\n", escapeControl(v.Latest), escapeControl(v.Current))
	}
}

// printUpdateNotice is the one line about a new version.
func printUpdateNotice(w io.Writer, v model.UpdateView) {
	how := "install it with: blackup update"
	if v.Managed != "" {
		how = "update this installation with " + escapeControl(v.Managed)
	}
	fmt.Fprintf(w, "Version %s is available, %s\n", escapeControl(v.Latest), how)
}

func printAutoCheck(w io.Writer, v model.UpdateView) {
	if v.Enabled {
		fmt.Fprintln(w, "Daily check: on")
		return
	}
	fmt.Fprintln(w, "Daily check: off (switch it on with: blackup update --auto-check on)")
}
