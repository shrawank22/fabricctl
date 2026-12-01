package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/your-org/fabricctl/internal/engine"
)

func cmdPeer() *cobra.Command {
	c := &cobra.Command{Use: "peer", Short: "Add or remove peers"}
	var hostName, fromSnapshot string
	add := &cobra.Command{
		Use:   "add <org>",
		Short: "Add a peer: identity (key generated on its host), containers, channel joins, chaincodes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				_, err := e.PeerAdd(ctx, args[0], hostName, fromSnapshot)
				return err
			})
		},
	}
	add.Flags().StringVar(&hostName, "host", "", "target host (default: auto placement)")
	add.Flags().StringVar(&fromSnapshot, "from-snapshot", "", "onboard from ledger snapshots of this peer of the same org (org/name) instead of replaying all blocks")
	var purge bool
	rm := &cobra.Command{
		Use:   "remove <org> <peer>",
		Short: "Remove a peer (moves the anchor role first if needed)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				return e.PeerRemove(ctx, args[0], args[1], purge)
			})
		},
	}
	rm.Flags().BoolVar(&purge, "purge", false, "also delete the peer's ledger volumes and on-host key material")
	c.AddCommand(add, rm)
	return c
}

func cmdSnapshot() *cobra.Command {
	return &cobra.Command{
		Use:   "snapshot <org/peer> <channel>",
		Short: "Take a ledger snapshot of a channel on a peer (at its last committed block)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				block, err := e.Snapshot(ctx, args[0], args[1])
				if err == nil {
					fmt.Printf("Snapshot of %s at block %d is in the peer's snapshots/completed/%s/%d.\n", args[1], block, args[1], block)
				}
				return err
			})
		},
	}
}

func cmdRestore() *cobra.Command {
	var from string
	c := &cobra.Command{
		Use:   "restore <org/peer> --from <org/peer>",
		Short: "Rebuild a peer's ledger from snapshots of a healthy peer of the same org",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Restore(ctx, args[0], from) })
		},
	}
	c.Flags().StringVar(&from, "from", "", "healthy peer of the same org (required)")
	_ = c.MarkFlagRequired("from")
	return c
}

func cmdOrderer() *cobra.Command {
	c := &cobra.Command{Use: "orderer", Short: "Add or remove SmartBFT orderers (one at a time)"}
	var org, hostName string
	add := &cobra.Command{
		Use:   "add",
		Short: "Add an orderer and make it a consenter on its org's channels (waits for catch-up)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				_, err := e.OrdererAdd(ctx, org, hostName)
				return err
			})
		},
	}
	add.Flags().StringVar(&org, "org", "", "orderer org (required when several are managed here)")
	add.Flags().StringVar(&hostName, "host", "", "target host (default: placement-safe auto placement)")
	var purge bool
	rm := &cobra.Command{
		Use:   "remove <org/name>",
		Short: "Remove a consenter (endpoint first, then consenter); refused below 4 orderers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				return e.OrdererRemove(ctx, args[0], purge)
			})
		},
	}
	rm.Flags().BoolVar(&purge, "purge", false, "also delete the orderer's ledger volume and on-host key material")
	c.AddCommand(add, rm)
	return c
}

func cmdOrg() *cobra.Command {
	c := &cobra.Command{Use: "org", Short: "Add or remove organizations"}
	var peers, orderers int
	var ordererOrg bool
	var hostName string
	var channels []string
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Create a peer org, or with --orderer an orderer org, and add it to channels via config updates",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				if ordererOrg {
					return e.OrdererOrgAdd(ctx, args[0], orderers, hostName, channels)
				}
				return e.OrgAdd(ctx, args[0], peers, hostName, channels)
			})
		},
	}
	add.Flags().IntVar(&peers, "peers", 1, "number of peers (peer org)")
	add.Flags().BoolVar(&ordererOrg, "orderer", false, "create an orderer org (its orderers become consenters one at a time)")
	add.Flags().IntVar(&orderers, "orderers", 1, "number of orderers (with --orderer)")
	add.Flags().StringVar(&hostName, "host", "", "host for the org's CA and peers (default: auto placement)")
	add.Flags().StringSliceVar(&channels, "channels", nil, "channels to join (default: all)")
	var purge bool
	rm := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a peer org from every channel (config update), then stop its nodes",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				if e.Net.OrdererOrg(args[0]) != nil {
					return e.OrdererOrgRemove(ctx, args[0], purge)
				}
				return e.OrgRemove(ctx, args[0], purge)
			})
		},
	}
	rm.Flags().BoolVar(&purge, "purge", false, "also delete the org's data, CA databases and crypto material")
	c.AddCommand(add, rm)
	cmdOrgExchange(c)
	return c
}
