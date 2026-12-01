package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/spf13/cobra/doc"
)

// cmdDocs generates the Markdown command reference (docs/commands) from the CLI definition,
// so the reference can never drift from the actual flags.
func cmdDocs() *cobra.Command {
	var out string
	c := &cobra.Command{
		Use:    "docs",
		Short:  "Generate the Markdown command reference",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := os.MkdirAll(out, 0o755); err != nil { //nolint:gosec // documentation
				return err
			}
			root := cmd.Root()
			root.DisableAutoGenTag = true
			if err := doc.GenMarkdownTree(root, out); err != nil {
				return err
			}
			fmt.Printf("Wrote command reference to %s\n", out)
			return nil
		},
	}
	c.Flags().StringVarP(&out, "out", "O", "docs/commands", "output directory")
	return c
}
