package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) gitSettingsCmd() *cobra.Command {
	var apply bool
	cmd := &cobra.Command{
		Use:   "git-settings [--apply]",
		Short: "Show or set the Git settings that synced repositories need",
		Long: "Git repositories in a synced folder need two global Git settings on every device, or Git keeps\n" +
			"rewriting .git/index and conflicts follow: core.checkStat = minimal and core.trustctime = false.\n" +
			"Without --apply nothing is changed.",
		Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			read := s.GitSettings
			if apply {
				read = s.ApplyGitSettings
			}
			v, err := read(cmd.Context())
			if err != nil {
				return err
			}
			return a.out(v, func(w io.Writer) { printGitSettings(w, v, apply) })
		},
	}
	cmd.Flags().BoolVar(&apply, "apply", false, "set both in this user's global Git config")
	return cmd
}

func printGitSettings(w io.Writer, v model.GitSettingsView, applied bool) {
	if !v.Installed {
		fmt.Fprintln(w, "Git is not installed on this device, nothing to set.")
		return
	}
	line := func(key, value, want string) {
		if value == "" {
			value = "not set"
		}
		if value != want {
			value += " (should be " + want + ")"
		}
		fmt.Fprintf(w, "%s: %s\n", key, escapeControl(value))
	}
	line("core.checkStat", v.CheckStat, "minimal")
	line("core.trustctime", v.TrustCTime, "false")
	switch {
	case !v.OK && applied:
		fmt.Fprintln(w, "Another file included by your Git config overrides these settings.")
	case !v.OK:
		fmt.Fprintln(w, "Set both with: blackup device git-settings --apply")
	case applied:
		fmt.Fprintln(w, "Do this on every device that shares the folder.")
	default:
		fmt.Fprintln(w, "Good for synced Git repositories. Every device that shares the folder needs this.")
	}
}
