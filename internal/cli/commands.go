package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/your-org/fabricctl/internal/engine"
	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

func cmdUp() *cobra.Command {
	return &cobra.Command{
		Use:   "up",
		Short: "Create or converge the network to network.yaml (idempotent, resumable)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Up(ctx) })
		},
	}
}

func cmdDown() *cobra.Command {
	return &cobra.Command{
		Use:   "down",
		Short: "Stop all nodes on all hosts; ledgers, keys and state are kept",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Down(ctx) })
		},
	}
}

func cmdRestart() *cobra.Command {
	return &cobra.Command{
		Use:   "restart",
		Short: "Restart all nodes",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Restart(ctx) })
		},
	}
}

func cmdClean() *cobra.Command {
	return &cobra.Command{
		Use:   "clean",
		Short: "Remove the network: containers, volumes, on-host data, keys and local state",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Clean(ctx) })
		},
	}
}

func cmdStatus() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show nodes, health, channel heights, BFT fault tolerance and certificate expiry",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				st := e.Collect(ctx)
				if g.output == "json" {
					return printJSON(st)
				}
				e.PrintStatus(st)
				return nil
			})
		},
	}
}

func cmdDoctor() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Detect drift between network.yaml, state and running containers; channel, certificate and bundle problems",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				return printChecks(e.Doctor(ctx))
			})
		},
	}
}

// printChecks renders checks as a table (or JSON) and fails if any check failed.
func printChecks(checks []engine.Check) error {
	if g.output == "json" {
		return printJSON(checks)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "SCOPE\tCHECK\tSTATUS\tDETAIL")
	failed := 0
	for _, c := range checks {
		if c.Status == engine.Fail {
			failed++
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", c.Host, c.Name, c.Status, c.Detail)
	}
	_ = w.Flush()
	if failed > 0 {
		return fmt.Errorf("%d check(s) failed", failed)
	}
	return nil
}

func cmdHost() *cobra.Command {
	c := &cobra.Command{Use: "host", Short: "Inspect and check inventory hosts"}
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List hosts and the nodes placed on them",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
				fmt.Fprintln(w, "HOST\tADDRESS\tZONE\tCONTEXT\tNODES")
				for _, h := range e.Net.Hosts {
					var ids []string
					for _, n := range e.HostNodes(h.Name) {
						if n.Kind == state.KindOrderer || n.Kind == state.KindPeer || n.Kind == state.KindCA {
							ids = append(ids, n.ID)
						}
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", h.Name, h.Address, h.Zone, h.Docker.Context, strings.Join(ids, ","))
				}
				return w.Flush()
			})
		},
	})
	var hs spec.Host
	add := &cobra.Command{
		Use:   "add <name> --address <addr>",
		Short: "Add a machine to the inventory, create its docker context, pull images and run preflight checks",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			hs.Name = args[0]
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				checks, err := e.HostAdd(ctx, hs)
				if err != nil {
					return err
				}
				return printChecks(checks)
			})
		},
	}
	add.Flags().StringVar(&hs.Address, "address", "", "DNS name or IP reachable from every other host (required)")
	add.Flags().StringVar(&hs.SSH.User, "ssh-user", "", "SSH user (remote hosts)")
	add.Flags().IntVar(&hs.SSH.Port, "ssh-port", 22, "SSH port")
	add.Flags().StringVar(&hs.SSH.IdentityFile, "ssh-key", "", "SSH private key file")
	add.Flags().StringVar(&hs.Zone, "zone", "", "failure domain (rack, datacentre, region)")
	add.Flags().StringVar(&hs.DataDir, "data-dir", "", "data directory on the host")
	_ = add.MarkFlagRequired("address")
	c.AddCommand(add)
	var migrate bool
	var to string
	rm := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a host; with --migrate, move its peers and orderers elsewhere first (one at a time)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.HostRemove(ctx, args[0], migrate, to) })
		},
	}
	rm.Flags().BoolVar(&migrate, "migrate", false, "re-create the host's peers and orderers on other hosts before removing it")
	rm.Flags().StringVar(&to, "to", "", "migration target host (default: least loaded)")
	c.AddCommand(rm)
	c.AddCommand(&cobra.Command{
		Use:   "check [host...]",
		Short: "Preflight: SSH, Docker, clock drift, disk, ports, images, DNS and cross-host reachability",
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				return printChecks(e.HostCheck(ctx, args...))
			})
		},
	})
	return c
}

func cmdChannel() *cobra.Command {
	c := &cobra.Command{Use: "channel", Short: "Channel operations"}
	c.AddCommand(&cobra.Command{
		Use:   "create <channel>",
		Short: "Create a channel defined in network.yaml and join its orderers and peers",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				ch := e.Net.Channel(args[0])
				if ch == nil {
					return fmt.Errorf("channel %q is not defined in network.yaml", args[0])
				}
				return e.CreateChannel(ctx, ch)
			})
		},
	})
	var block string
	join := &cobra.Command{
		Use:   "join <channel>",
		Short: "Join this operator's orderers and peers to a channel created by another party",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				ch := e.Net.Channel(args[0])
				if ch == nil {
					return fmt.Errorf("channel %q is not defined in network.yaml", args[0])
				}
				return e.JoinChannel(ctx, ch, block)
			})
		},
	}
	join.Flags().StringVar(&block, "block", "", "genesis block from the channel creator (default: fetch block 0; your org must already be a member)")
	c.AddCommand(join)
	var fetchOut string
	fetch := &cobra.Command{
		Use:   "fetch <channel> <newest|oldest|config|N>",
		Short: "Fetch a block (e.g. the genesis block to give to other parties)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				if err := e.FetchBlockFile(ctx, args[0], args[1], fetchOut); err != nil {
					return err
				}
				fmt.Printf("Wrote %s.\n", fetchOut)
				return nil
			})
		},
	}
	fetch.Flags().StringVarP(&fetchOut, "out", "O", "", "output file (required)")
	_ = fetch.MarkFlagRequired("out")
	c.AddCommand(fetch)
	c.AddCommand(&cobra.Command{
		Use:   "update-consensus <channel>",
		Short: "Apply SmartBFT options from network.yaml (timeouts, syncOnStart) to an existing channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				ch := e.Net.Channel(args[0])
				if ch == nil {
					return fmt.Errorf("channel %q is not defined in network.yaml", args[0])
				}
				return e.UpdateConsensusOptions(ctx, ch)
			})
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List channels and their members",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				for _, ch := range e.Net.Channels {
					created := "not created"
					if cs := e.St.Channels[ch.Name]; cs != nil && cs.Created {
						created = fmt.Sprintf("%d orderers, %d peers", len(cs.Orderers), len(cs.Peers))
					}
					fmt.Printf("%s\torgs=%s\t%s\n", ch.Name, strings.Join(ch.PeerOrgs, ","), created)
				}
				return nil
			})
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "info <channel>",
		Short: "Show orderer heights and status for a channel",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				st := e.Collect(ctx)
				for _, c := range st.Channels {
					if c.Name == args[0] {
						if g.output == "json" {
							return printJSON(c)
						}
						for id, h := range c.Heights {
							fmt.Printf("%-28s %s\n", id, h)
						}
						if cfg, _, err := e.FetchConfig(ctx, args[0]); err == nil {
							orgs := channelcfg.ApplicationOrgs(cfg)
							sort.Strings(orgs)
							fmt.Printf("application orgs (from channel config): %s\n", strings.Join(orgs, ", "))
						}
						return nil
					}
				}
				return fmt.Errorf("channel %q not created", args[0])
			})
		},
	})
	return c
}

func cmdCC() *cobra.Command {
	c := &cobra.Command{Use: "cc", Short: "Chaincode lifecycle (chaincode-as-a-service)"}
	deploy := func(use, short string) *cobra.Command {
		return &cobra.Command{
			Use:   use + " [name...]",
			Short: short,
			RunE: func(cmd *cobra.Command, args []string) error {
				return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
					want := map[string]bool{}
					for _, a := range args {
						want[a] = true
					}
					found := 0
					for i := range e.Net.Chaincodes {
						cc := &e.Net.Chaincodes[i]
						if len(want) > 0 && !want[cc.Name] {
							continue
						}
						found++
						if err := e.DeployChaincode(ctx, cc); err != nil {
							return err
						}
					}
					if found == 0 {
						return fmt.Errorf("no matching chaincode in network.yaml")
					}
					return nil
				})
			},
		}
	}
	c.AddCommand(deploy("deploy", "Build, install, run, approve and commit chaincodes"))
	c.AddCommand(deploy("upgrade", "Redeploy chaincodes whose source or version changed (new sequence)"))
	var channel, as, user string
	invoke := &cobra.Command{
		Use:   "invoke <name> <fn> [args...]",
		Short: "Submit a transaction as an org admin (endorsed by one peer per channel org)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				_, err := e.Invoke(ctx, channel, args[0], as, user, args[1:])
				if err == nil {
					fmt.Println("committed")
				}
				return err
			})
		},
	}
	query := &cobra.Command{
		Use:   "query <name> <fn> [args...]",
		Short: "Evaluate a chaincode function on a peer of an org",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				out, err := e.Query(ctx, channel, args[0], as, user, args[1:])
				if err == nil {
					fmt.Println(out)
				}
				return err
			})
		},
	}
	for _, c := range []*cobra.Command{invoke, query} {
		c.Flags().StringVarP(&channel, "channel", "C", "", "channel (required)")
		c.Flags().StringVar(&as, "as", "", "org whose identity is used (required)")
		c.Flags().StringVar(&user, "user", "", "enrolled user of that org (default: the org admin)")
		_ = c.MarkFlagRequired("channel")
		_ = c.MarkFlagRequired("as")
	}
	c.AddCommand(invoke, query)
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List deployed chaincodes",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				for name, cc := range e.St.Chaincodes {
					fmt.Printf("%s\tversion=%s\tsequence=%d\tchannels=%s\n", name, cc.Version, cc.Sequence, strings.Join(cc.Channels, ","))
				}
				return nil
			})
		},
	})
	return c
}

func cmdLogs() *cobra.Command {
	var tail int
	var follow bool
	c := &cobra.Command{
		Use:   "logs <org/node>",
		Short: "Show a node's container logs (e.g. Org1/peer0)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				n := e.St.Nodes[args[0]]
				if n == nil {
					return fmt.Errorf("unknown node %q (use org/name, see `fabricctl status`)", args[0])
				}
				return e.Docker(n.Host).Logs(ctx, e.Service(n.Org, n.Name), tail, follow, os.Stdout)
			})
		},
	}
	c.Flags().IntVar(&tail, "tail", 200, "number of lines")
	c.Flags().BoolVarP(&follow, "follow", "F", false, "follow")
	return c
}
