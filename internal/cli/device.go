package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/masteradmin-ch/blackup/internal/model"
)

func (a *App) addressesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "addresses [set <address>... | clear]",
		Short: "Show or set the fixed addresses other devices use to reach this one",
		Long: "Fixed addresses (e.g. tcp://203.0.113.5:22000 quic://203.0.113.5:22000) are announced to all\n" +
			"members of this device's pools, in addition to automatic discovery. Useful for an always-on hub.",
		Args: minArgs(0),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := a.svc()
			if err != nil {
				return err
			}
			var v model.AddressesView
			switch {
			case len(args) == 0:
				v, err = s.DeviceAddresses(cmd.Context())
			case args[0] == "set" && len(args) > 1:
				v, err = s.SetDeviceAddresses(cmd.Context(), args[1:])
			case args[0] == "set":
				return usagef("addresses set needs at least one address")
			case args[0] == "clear" && len(args) == 1:
				v, err = s.SetDeviceAddresses(cmd.Context(), nil)
			case args[0] == "clear":
				return usagef("addresses clear takes no arguments")
			default:
				return usagef("unknown addresses action %q (use set or clear)", args[0])
			}
			if err != nil {
				return err
			}
			v.Addresses, v.Pools = nonNil(v.Addresses), nonNil(v.Pools)
			return a.out(v, func(w io.Writer) { printAddresses(w, v) })
		},
	}
}

func printAddresses(w io.Writer, v model.AddressesView) {
	if len(v.Addresses) == 0 {
		fmt.Fprintln(w, "Addresses: none (other devices find this one via discovery and relays)")
	} else {
		fmt.Fprintf(w, "Addresses: %s\n", strings.Join(v.Addresses, " "))
	}
	if len(v.Pools) == 0 {
		return
	}
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "POOL\tANNOUNCED")
	for _, p := range v.Pools {
		state := "pending"
		if p.Announced {
			state = "announced"
		}
		fmt.Fprintf(tw, "%s\t%s\n", p.Pool, state)
	}
	tw.Flush()
}
