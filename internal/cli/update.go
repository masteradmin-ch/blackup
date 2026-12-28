package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) updateCmd() *cobra.Command {
	var check bool
	var auto string
	cmd := &cobra.Command{
		Use:   "update --check | --auto-check on|off",
		Short: "Look for a new version of blackup",
		Long: `--check asks GitHub for the latest release. --auto-check switches the daily
check on or off (default: on); it sends nothing about this device.`,
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auto := auto
			if cmd.Flags().Changed("auto-check") == check || (!check && auto != "on" && auto != "off") {
				return usageError{fmt.Errorf("use --check or --auto-check on|off")}
			}
			s, err := a.svc()
			if err != nil {
				return err
			}
			ask := s.UpdateCheck
			if !check {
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
	cmd.Flags().BoolVar(&check, "check", false, "ask for the latest release now")
	cmd.Flags().StringVar(&auto, "auto-check", "", "the daily check: on or off")
	return cmd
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
