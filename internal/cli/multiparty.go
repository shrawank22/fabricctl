package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/your-org/fabricctl/internal/configupdate"
	"github.com/your-org/fabricctl/internal/engine"
)

func cmdConfigUpdate() *cobra.Command {
	c := &cobra.Command{
		Use:   "configupdate",
		Short: "Multi-party channel config updates: inspect, sign and submit bundles",
		Long: `Config updates that need signatures from orgs operated by other parties are written as
bundle files (.fabricctl/updates/). Send a bundle to the other orgs; each reviews and signs it
with its own admin key on its own machine; anyone submits it once the channel's policies are
satisfied. The changes shown are always decoded from the update itself.`,
	}
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List pending bundles created by this operator",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				files, err := e.ListBundles()
				if err != nil {
					return err
				}
				for _, f := range files {
					b, err := configupdate.Load(f)
					if err != nil {
						fmt.Printf("%s\tINVALID: %v\n", f, err)
						continue
					}
					fmt.Printf("%s\t%s\t%s\tsigned by %v\n", f, b.Channel, b.Description, b.Signers())
				}
				return nil
			})
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "inspect <bundle>",
		Short: "Show the decoded changes, required policies and collected signatures",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(ctx context.Context, e *engine.Engine) error {
				r, err := e.InspectBundle(ctx, args[0])
				if err != nil {
					return err
				}
				if g.output == "json" {
					return printJSON(r)
				}
				e.PrintReport(r)
				return nil
			})
		},
	})
	var out string
	sign := &cobra.Command{
		Use:   "sign <bundle>",
		Short: "Review and sign a bundle with this operator's org admin key(s)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.SignBundle(ctx, args[0], out) })
		},
	}
	sign.Flags().StringVarP(&out, "out", "O", "", "write the signed bundle here (default: in place)")
	c.AddCommand(sign)
	c.AddCommand(&cobra.Command{
		Use:   "submit <bundle>",
		Short: "Submit a fully signed bundle and wait for it to be committed",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.SubmitBundle(ctx, args[0]) })
		},
	})
	var exportTo string
	export := &cobra.Command{
		Use:   "export <bundle>",
		Short: "Copy a pending bundle to a file to send to other orgs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			b, err := configupdate.Load(args[0])
			if err != nil {
				return err
			}
			if err := b.Save(exportTo); err != nil {
				return err
			}
			fmt.Printf("Wrote %s (no secrets: update + signatures only).\n", exportTo)
			return nil
		},
	}
	export.Flags().StringVarP(&exportTo, "out", "O", "", "destination file (required)")
	_ = export.MarkFlagRequired("out")
	c.AddCommand(export)
	return c
}

func cmdOrgExchange(org *cobra.Command) {
	var out string
	exp := &cobra.Command{
		Use:   "export-definition <org>",
		Short: "Write an org's public definition (MSP roots, TLS roots, endpoints, consenter certs)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				d, err := e.ExportDefinition(args[0])
				if err != nil {
					return err
				}
				data, err := json.MarshalIndent(d, "", "  ")
				if err != nil {
					return err
				}
				if out == "" {
					_, err = os.Stdout.Write(append(data, '\n'))
					return err
				}
				if err := os.WriteFile(out, data, 0o644); err != nil { //nolint:gosec // public material
					return err
				}
				fmt.Printf("Wrote %s: public material only, safe to share.\n", out)
				return nil
			})
		},
	}
	exp.Flags().StringVarP(&out, "out", "O", "", "output file (default: stdout)")
	var channels []string
	imp := &cobra.Command{
		Use:   "import <definition.json>",
		Short: "Register another party's org; with --channels, propose adding it to those channels",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.ImportOrg(ctx, args[0], channels) })
		},
	}
	imp.Flags().StringSliceVar(&channels, "channels", nil, "channels to add the org to (creates config update bundles)")
	org.AddCommand(exp, imp)
}
