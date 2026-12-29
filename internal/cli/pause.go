package cli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/api"
	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) pauseCmd() *cobra.Command {
	var length time.Duration
	var clock string
	cmd := &cobra.Command{
		Use:   "pause [--for 1h | --until 18:00]",
		Short: "Stop syncing on this device for a while",
		Long: `Pauses all pools of this device, in both directions, until the given time or
until "blackup resume". The files stay usable; changes made in between are
synced afterwards. The pause survives a restart.

--until takes a local time of day, the next one: tomorrow if it has passed.`,
		Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			hasFor, hasUntil := cmd.Flags().Changed("for"), cmd.Flags().Changed("until")
			var until *time.Time
			switch {
			case hasFor && hasUntil:
				return usagef("use only one of --for and --until")
			case hasFor:
				if length <= 0 {
					return usagef("--for takes a duration above zero, such as 1h or 90m")
				}
				t := a.now().Add(length)
				until = &t
			case hasUntil:
				c, err := time.Parse("15:04", clock)
				if err != nil {
					return usagef("--until takes a time of day such as 18:00")
				}
				t := nextClock(a.now(), c.Hour(), c.Minute())
				until = &t
			}
			return a.setPause(cmd, func(ctx context.Context, s api.Full) (model.PauseView, error) { return s.Pause(ctx, until) })
		},
	}
	cmd.Flags().DurationVar(&length, "for", 0, "pause this long, such as 1h or 90m")
	cmd.Flags().StringVar(&clock, "until", "", "pause until this local time, such as 18:00")
	return cmd
}

func (a *App) resumeCmd() *cobra.Command {
	return &cobra.Command{Use: "resume", Short: "Sync again after a pause", Args: nArgs(0),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.setPause(cmd, func(ctx context.Context, s api.Full) (model.PauseView, error) { return s.Resume(ctx) })
		}}
}

// setPause makes the change and prints how it is now. It asks nothing else:
// a status may wait for a Syncthing that hangs. A daemon that knows no
// pause answers that it is older (api.Client).
func (a *App) setPause(cmd *cobra.Command, change func(context.Context, api.Full) (model.PauseView, error)) error {
	s, err := a.svc()
	if err != nil {
		return err
	}
	v, err := change(cmd.Context(), s)
	if err != nil {
		return err
	}
	return a.out(v, func(w io.Writer) {
		switch {
		case v.Paused:
			printPause(w, v, a.now())
		case v.Change == model.PauseFailed:
			fmt.Fprintf(w, "Resumed, but Syncthing did not start: %s\nblackup keeps trying, see: blackup status\n", escapeControl(v.Error))
		case v.Change == model.PauseStarting:
			fmt.Fprintln(w, "Resumed. Syncthing is still starting, see: blackup status")
		default:
			fmt.Fprintln(w, "Resumed.")
		}
	})
}

// printPause says how long the pause lasts, in the local time of now.
func printPause(w io.Writer, v model.PauseView, now time.Time) {
	how := "you resume"
	if v.Until != nil {
		until := v.Until.In(now.Location())
		how = until.Format("15:04")
		if until.Format(time.DateOnly) != now.Format(time.DateOnly) {
			how = until.Format("2006-01-02 15:04")
		}
	}
	still := ""
	if v.Change == model.PauseStopping {
		still = " Syncthing is still stopping."
	}
	fmt.Fprintf(w, "Paused until %s.%s\nResume with: blackup resume\n", how, still)
}

// nextClock is the next time after now at which the local clock shows
// hh:mm. A time the clocks skip that day counts as the hour after it.
func nextClock(now time.Time, hh, mm int) time.Time {
	y, m, d := now.Date()
	for ; ; d++ {
		t := time.Date(y, m, d, hh, mm, 0, 0, now.Location())
		// When the clocks go back, hh:mm comes twice, an hour apart.
		for _, c := range []time.Time{t.Add(-time.Hour), t, t.Add(time.Hour)} {
			if c.After(now) && (c.Equal(t) || (c.Hour() == hh && c.Minute() == mm)) {
				return c
			}
		}
	}
}
