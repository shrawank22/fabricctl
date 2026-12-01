package cli

import (
	"context"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/your-org/fabricctl/internal/engine"
	"github.com/your-org/fabricctl/internal/spec"
)

func cmdIdentity() *cobra.Command {
	c := &cobra.Command{Use: "identity", Short: "Client/admin identities (with ABAC attributes)"}
	var attrs []string
	var typ string
	enroll := &cobra.Command{
		Use:   "enroll <org> <name>",
		Short: "Declare a user in network.yaml (attributes go into its certificate) and enroll it",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			u := spec.User{Name: args[1], Type: typ, Attrs: map[string]string{}}
			for _, a := range attrs {
				k, v, ok := strings.Cut(a, "=")
				if !ok {
					return fmt.Errorf("--attr must be key=value, got %q", a)
				}
				u.Attrs[k] = v
			}
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.IdentityAdd(ctx, args[0], u) })
		},
	}
	enroll.Flags().StringSliceVar(&attrs, "attr", nil, "attribute key=value (repeatable), e.g. --attr role=inspector")
	enroll.Flags().StringVar(&typ, "type", "client", "client | admin")
	c.AddCommand(enroll)
	c.AddCommand(&cobra.Command{
		Use:   "reenroll <org> <name>",
		Short: "Renew a certificate (users/admins: new key; peers/orderers: on their host with the same key, then restart)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Reenroll(ctx, args[0], args[1]) })
		},
	})
	var reason string
	revoke := &cobra.Command{
		Use:   "revoke <org> <name>",
		Short: "Revoke an identity at its CA and publish the CRL in the org's MSP on every channel",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withEngine(cmd, func(ctx context.Context, e *engine.Engine) error { return e.Revoke(ctx, args[0], args[1], reason) })
		},
	}
	revoke.Flags().StringVar(&reason, "reason", "keycompromise", "revocation reason (RFC 5280 name)")
	c.AddCommand(revoke)
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List enrolled identities and certificate expiry",
		RunE: func(cmd *cobra.Command, _ []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				ids, err := e.Identities()
				if err != nil {
					return err
				}
				if g.output == "json" {
					return printJSON(ids)
				}
				w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
				fmt.Fprintln(w, "ORG\tNAME\tKIND\tEXPIRES\tATTRIBUTES")
				for _, id := range ids {
					var a []string
					for k, v := range id.Attrs {
						a = append(a, k+"="+v)
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s (%dd)\t%s\n", id.Org, id.Name, id.Kind, id.Expires.Format("2006-01-02"),
						int(time.Until(id.Expires).Hours()/24), strings.Join(a, ","))
				}
				return w.Flush()
			})
		},
	})
	return c
}

func cmdProfile() *cobra.Command {
	var out string
	c := &cobra.Command{
		Use:   "profile <org>",
		Short: "Write a connection profile and wallet (identities incl. PRIVATE KEYS) for client applications",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return withReadOnlyEngine(cmd, func(_ context.Context, e *engine.Engine) error {
				if out == "" {
					out = "profile-" + strings.ToLower(args[0])
				}
				if err := e.WriteProfile(args[0], out); err != nil {
					return err
				}
				fmt.Printf("Wrote %s/connection-profile.json and %s/wallet/ (contains private keys: keep it secret, 0600).\n", out, out)
				return nil
			})
		},
	}
	c.Flags().StringVarP(&out, "out", "O", "", "output directory (default: ./profile-<org>)")
	return c
}
