// Package cli wires cobra commands to the engine. Commands stay thin: parse flags, open the
// engine, call one engine operation, print the result.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/your-org/fabricctl/internal/engine"
	"github.com/your-org/fabricctl/internal/logx"
	"github.com/your-org/fabricctl/internal/versions"
)

type globals struct {
	file          string
	stateDir      string
	dryRun        bool
	verbose       bool
	yes           bool
	force         bool
	confirmUnsafe string
	exportUpdates bool
	output        string
}

var g globals

// NewRoot builds the command tree.
func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "fabricctl",
		Short: "Stand up and operate multi-host Hyperledger Fabric 3.x SmartBFT networks",
		Long: `fabricctl manages Hyperledger Fabric networks with SmartBFT ordering across one or more
Docker hosts reached over SSH. network.yaml is the source of truth; every command is
idempotent and resumable, and --dry-run prints the plan without changing anything.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	pf := root.PersistentFlags()
	pf.StringVarP(&g.file, "file", "f", "network.yaml", "network definition")
	pf.StringVar(&g.stateDir, "state-dir", "", "state directory (default: .fabricctl next to network.yaml)")
	pf.BoolVar(&g.dryRun, "dry-run", false, "print the plan without changing anything")
	pf.BoolVarP(&g.verbose, "verbose", "v", false, "debug output")
	pf.BoolVarP(&g.yes, "yes", "y", false, "do not ask for confirmation of destructive operations")
	pf.BoolVar(&g.force, "force", false, "accept a non fault-tolerant orderer placement (same as consensus.placement.allowUnsafe)")
	pf.StringVar(&g.confirmUnsafe, "confirm-unsafe-placement", "", "network name; required with --force when hosts are not local")
	pf.StringVarP(&g.output, "output", "o", "text", "output format: text|json")
	pf.BoolVar(&g.exportUpdates, "export-updates", false, "write every channel config update to a bundle for review/multi-party signing instead of submitting it")

	root.AddCommand(
		cmdUp(), cmdDown(), cmdRestart(), cmdClean(), cmdStatus(),
		cmdHost(), cmdChannel(), cmdCC(), cmdLogs(), cmdVersion(),
		cmdPeer(), cmdOrg(), cmdOrderer(), cmdConfigUpdate(), cmdIdentity(), cmdProfile(), cmdDoctor(), cmdSnapshot(), cmdRestore(), cmdTest(), cmdInit(), cmdDocs(),
	)
	return root
}

// Execute runs the CLI with signal-aware context.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := NewRoot().ExecuteContext(ctx); err != nil {
		var pending *engine.PendingError
		if errors.As(err, &pending) {
			fmt.Fprintln(os.Stderr, "Pending:", pending)
			return 3 // not a failure: waiting for other orgs' signatures
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

// withEngine opens the engine for one command and always closes it.
func withEngine(cmd *cobra.Command, fn func(ctx context.Context, e *engine.Engine) error) error {
	return openEngine(cmd, false, fn)
}

// withReadOnlyEngine opens the engine for commands that never create or use org admin keys.
func withReadOnlyEngine(cmd *cobra.Command, fn func(ctx context.Context, e *engine.Engine) error) error {
	return openEngine(cmd, true, fn)
}

func openEngine(cmd *cobra.Command, readOnly bool, fn func(ctx context.Context, e *engine.Engine) error) error {
	stateDir := g.stateDir
	if stateDir == "" {
		abs, err := filepath.Abs(g.file)
		if err != nil {
			return err
		}
		stateDir = filepath.Join(filepath.Dir(abs), ".fabricctl")
	}
	name := strings.ReplaceAll(strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "fabricctl")), " ", "-")
	log, closeLog, err := logx.New(stateDir, name, g.verbose, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { _ = closeLog() }()
	e, err := engine.Open(g.file, stateDir, log, engine.Options{
		DryRun: g.dryRun, Yes: g.yes, Force: g.force, ConfirmUnsafe: g.confirmUnsafe,
		Out: os.Stdout, In: os.Stdin, Interactive: term.IsTerminal(int(os.Stdin.Fd())), ReadOnly: readOnly, ExportUpdates: g.exportUpdates,
	})
	if err != nil {
		return err
	}
	defer func() { _ = e.Close() }()
	if err := fn(cmd.Context(), e); err != nil {
		return err
	}
	// Topology changed: keep monitoring scrape targets current.
	if !readOnly && !g.dryRun && changesTopology(cmd) {
		return e.RefreshMonitoring(cmd.Context(), false)
	}
	return nil
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func cmdVersion() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print fabricctl and pinned component versions",
		RunE: func(*cobra.Command, []string) error {
			p := versions.MustLoad()
			fmt.Printf("fabricctl %s\nFabric %s, Fabric CA %s, CouchDB %s\n", versions.BuildVersion, p.Fabric, p.FabricCA, p.CouchDB)
			return nil
		},
	}
}

// changesTopology reports whether a command can add or remove nodes.
func changesTopology(cmd *cobra.Command) bool {
	switch strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), "fabricctl")) {
	case "peer add", "peer remove", "org add", "org remove", "org import", "orderer add", "orderer remove",
		"host add", "host remove", "restore", "channel join", "channel create", "identity reenroll":
		return true
	}
	return false
}
