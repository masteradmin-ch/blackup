package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
	"github.com/masteradmin-ch/blackup/internal/remote"
)

// maxServeErr bounds an error text remote-serve sends to the client.
const maxServeErr = 300

// remoteServeCmd runs on the hub as the forced command of a client's
// restore key (spec §7a.6): `command="blackup remote-serve --device <id>"`.
// The client's request arrives only in SSH_ORIGINAL_COMMAND; it is decoded
// and checked (remote.Decode) and answered by the daemon. Nothing of it is
// ever run. Exit codes: 0 answered, 2 refused, 1 failed, 3 daemon not
// running (ssh's own failures are 255).
func (a *App) remoteServeCmd() *cobra.Command {
	var device string
	cmd := &cobra.Command{Use: "remote-serve --device <id>", Short: "Answer a client's request over ssh (forced command on a hub)",
		Hidden: true, Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if device == "" {
				return usagef("--device is required")
			}
			if !remote.ValidDevice(device) {
				return usagef("invalid device id")
			}
			req, err := remote.Decode(a.Getenv("SSH_ORIGINAL_COMMAND"))
			if err != nil {
				return err
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			out := &watchedWriter{w: a.Stdout}
			stop := a.watchServe(out)
			err = s.RemoteServe(cmd.Context(), device, req, out)
			stop()
			a.closeStdio()
			return serveError(err)
		}}
	cmd.Flags().StringVar(&device, "device", "", "the client's device ID (set in authorized_keys)")
	return cmd
}

// serveStall is how long one write to the client (ssh) may block before
// remote-serve gives up and exits: longer than the daemon's own stall guard
// (2 min), which aborts the export and frees the borg slot first, so this
// only ends the process that would otherwise wait for a dead connection.
var serveStall = 3 * time.Minute

// watchedWriter records when a write started that has not returned yet.
type watchedWriter struct {
	w     io.Writer
	since atomic.Int64 // unix nanos of the pending write's start; 0: none
}

func (o *watchedWriter) Write(p []byte) (int, error) {
	o.since.Store(time.Now().UnixNano())
	defer o.since.Store(0)
	return o.w.Write(p)
}

// watchServe exits the process if a write to the client blocks for longer
// than serveStall (a blocked write cannot be interrupted otherwise).
func (a *App) watchServe(out *watchedWriter) (stop func()) {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(max(serveStall/4, time.Millisecond))
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if s := out.since.Load(); s != 0 && time.Since(time.Unix(0, s)) > serveStall {
					fmt.Fprintln(a.Stderr, "error: the client stopped reading; giving up")
					a.closeStdio()
					a.Exit(1)
					return
				}
			}
		}
	}()
	return func() { close(done); <-finished }
}

// closeStdio closes stdin and stdout of remote-serve, so ssh sees the end of
// the answer at once.
func (a *App) closeStdio() {
	for _, f := range []any{a.Stdout, a.Stdin} {
		if f, ok := f.(*os.File); ok {
			_ = f.Close()
		}
	}
}

// serveError makes an error fit for the client: one short line, its kind
// (and so the exit code) kept. Internal errors (e.g. borg's, which name the
// backup target) stay in the hub's log; the client learns only that the
// request failed there (M5).
func serveError(err error) error {
	if err == nil || errors.Is(err, api.ErrUnreachable) || isStarting(err) {
		return err
	}
	if model.KindOf(err) == model.KindInternal {
		return &model.Error{Kind: model.KindInternal, Message: "the request failed on the hub (see its log)"}
	}
	msg := escapeControl(err.Error())
	if r := []rune(msg); len(r) > maxServeErr {
		msg = string(r[:maxServeErr]) + "…"
	}
	code := model.CodeOf(err)
	if code != "" {
		// the client's remote.Client.Call reads it back (Phase-4 spec §4.3 rule 5)
		msg = "[" + code + "] " + msg
	}
	return &model.Error{Kind: model.KindOf(err), Code: code, Message: msg}
}

func printRemote(w io.Writer, v model.RemoteView) {
	if v.Configured {
		fmt.Fprintf(w, "Hub: %s\n", escapeControl(v.Target))
	} else {
		fmt.Fprintln(w, "No hub set up.")
	}
	fmt.Fprintf(w, "Key: %s\n", escapeControl(v.KeyFile))
	if v.AuthorizedKeysLine != "" {
		fmt.Fprintf(w, "\nOn the hub, allow this device with:\n  scripts/hub/allow-restore.sh <hub> --client <this device>\n"+
			"or add this line to ~/.ssh/authorized_keys there, adapted to the hub: the absolute path of blackup, and in front of it\n"+
			"env XDG_RUNTIME_DIR=/run/user/<uid> (plus BLACKUP_HOME=… for a test instance), as allow-restore.sh writes it:\n  %s\n",
			escapeControl(v.AuthorizedKeysLine))
	}
}

func (a *App) backupRemoteCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "remote", Short: "Ask a hub for versions, restores and alarms from this device", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	cmd.AddCommand(
		&cobra.Command{Use: "set <ssh-target>", Short: "Use this hub (creates the restore key if needed)", Args: nArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				s, err := a.svc()
				if err != nil {
					return err
				}
				v, err := s.RemoteSet(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return a.out(v, func(w io.Writer) { printRemote(w, v) })
			}},
		&cobra.Command{Use: "show", Short: "Show the hub and the restore key", Args: nArgs(0),
			RunE: func(cmd *cobra.Command, _ []string) error {
				s, err := a.svc()
				if err != nil {
					return err
				}
				v, err := s.RemoteShow(cmd.Context())
				if err != nil {
					return err
				}
				return a.out(v, func(w io.Writer) { printRemote(w, v) })
			}},
		&cobra.Command{Use: "clear", Short: "Stop asking the hub (the key is kept)", Args: nArgs(0),
			RunE: func(cmd *cobra.Command, _ []string) error {
				s, err := a.svc()
				if err != nil {
					return err
				}
				if err := s.RemoteClear(cmd.Context()); err != nil {
					return err
				}
				return a.out(map[string]bool{"configured": false}, func(w io.Writer) { fmt.Fprintln(w, "Hub removed; the key is kept.") })
			}},
	)
	return cmd
}
