package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"os"
	"path/filepath"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/fabric/tools"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
	"github.com/your-org/fabricctl/internal/versions"
)

// Options are the global CLI switches.
type Options struct {
	DryRun        bool
	Yes           bool
	Force         bool
	ConfirmUnsafe string
	Out           io.Writer
	In            io.Reader
	Interactive   bool
	// ReadOnly commands never create or use org admin keys (status, logs, checks).
	ReadOnly bool
	// ExportUpdates writes every config update to a bundle instead of submitting it, even
	// when local signatures would suffice (multi-party ceremonies, change review).
	ExportUpdates bool
}

// ErrSingleOperatorProduction is returned for mutating commands on production layouts where
// one operator would hold the admin keys of several participants.
var ErrSingleOperatorProduction = errors.New("this network is marked `environment: production`, but this network.yaml operates " +
	"several participants' orgs locally, which would keep all of their admin private keys on this admin machine. In " +
	"production each participant runs fabricctl with only its own orgs (at most one peer org and one orderer org) and " +
	"marks the others `external: true`; config updates are then exchanged as bundles (`fabricctl configupdate`). " +
	"Read-only commands (status, host check, channel info, logs) still work")

// Engine binds a network spec, its state, and live host connections.
type Engine struct {
	Net     *spec.Network
	NetPath string
	Store   *state.Store
	St      *state.State
	Hosts   map[string]host.Host
	Pins    versions.Pins
	Log     *slog.Logger
	Opt     Options

	tools *tools.Tools
}

// Open loads network.yaml and the state dir (taking the state lock).
func Open(netPath, stateDir string, log *slog.Logger, opt Options) (*Engine, error) {
	n, err := spec.Load(netPath)
	if err != nil {
		return nil, err
	}
	if stateDir == "" {
		stateDir = filepath.Join(n.BaseDir, ".fabricctl")
	}
	stateDir, err = filepath.Abs(stateDir)
	if err != nil {
		return nil, err
	}
	store, err := state.Open(stateDir)
	if err != nil {
		return nil, err
	}
	st, err := store.Load(n.Name)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if po, oo := n.LocalOrgs(); n.Environment == spec.EnvProduction && !opt.ReadOnly && (len(po) > 1 || len(oo) > 1) {
		_ = store.Close()
		return nil, ErrSingleOperatorProduction
	}
	pins, err := versions.Load()
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	if opt.Out == nil {
		opt.Out = os.Stdout
	}
	if opt.In == nil {
		opt.In = os.Stdin
	}
	e := &Engine{Net: n, NetPath: netPath, Store: store, St: st, Pins: pins, Log: log, Opt: opt, Hosts: map[string]host.Host{}}
	e.connectHosts()
	return e, nil
}

func (e *Engine) connectHosts() {
	for i := range e.Net.Hosts {
		h := &e.Net.Hosts[i]
		e.Hosts[h.Name] = host.New(h, host.Options{Network: e.Net.Name, StateDir: e.Store.Dir, Log: e.Log, DryRun: e.Opt.DryRun})
	}
}

func (e *Engine) Close() error { return e.Store.Close() }

// Save persists state (no-op in dry-run).
func (e *Engine) Save() error {
	if e.Opt.DryRun {
		return nil
	}
	return e.Store.Save(e.St)
}

// Printf writes user-facing output.
func (e *Engine) Printf(format string, a ...any) { fmt.Fprintf(e.Opt.Out, format, a...) }

// Step runs fn once: completed steps are journalled in state and skipped on re-run, so an
// interrupted command resumes where it stopped. In dry-run mode the step is only printed.
func (e *Engine) Step(key, desc string, fn func() error) error {
	if e.St.Done(key) {
		e.Log.Debug("step already done", "step", key)
		return nil
	}
	if e.Opt.DryRun {
		e.Printf("  [plan] %s\n", desc)
		return nil
	}
	e.Log.Info(desc, "step", key)
	if err := fn(); err != nil {
		return fmt.Errorf("%s: %w", desc, err)
	}
	e.St.Mark(key, desc)
	return e.Save()
}

// Always runs fn every time (reconciliation steps), printing it in dry-run mode.
func (e *Engine) Always(desc string, fn func() error) error {
	if e.Opt.DryRun {
		e.Printf("  [plan] %s\n", desc)
		return nil
	}
	e.Log.Info(desc)
	if err := fn(); err != nil {
		return fmt.Errorf("%s: %w", desc, err)
	}
	return nil
}

// Confirm asks before destructive operations unless --yes.
func (e *Engine) Confirm(prompt string) error {
	if e.Opt.Yes || e.Opt.DryRun {
		return nil
	}
	if !e.Opt.Interactive {
		return errors.New(prompt + " (re-run with --yes to confirm)")
	}
	e.Printf("%s [y/N]: ", prompt)
	line, _ := bufio.NewReader(e.Opt.In).ReadString('\n')
	if line != "y\n" && line != "yes\n" {
		return errors.New("aborted")
	}
	return nil
}

// Ask reads a line interactively (nil if non-interactive).
func (e *Engine) Ask() func(string) (string, error) {
	if !e.Opt.Interactive {
		return nil
	}
	return func(prompt string) (string, error) {
		e.Printf("%s", prompt)
		return bufio.NewReader(e.Opt.In).ReadString('\n')
	}
}

// Tools returns the pinned Fabric binaries, fetching them on first use.
func (e *Engine) Tools(ctx context.Context) (*tools.Tools, error) {
	if e.tools != nil {
		return e.tools, nil
	}
	t, err := tools.Ensure(ctx, e.Pins, e.Log)
	if err != nil {
		return nil, err
	}
	e.tools = t
	return t, nil
}

// Docker returns the compose client for a host.
func (e *Engine) Docker(hostName string) *docker.Client {
	return docker.New(e.Hosts[hostName], e.Project(hostName), e.composeFile(hostName))
}

// Secret returns a stored secret, generating it (alphanumeric, 0600) on first use.
func (e *Engine) Secret(org, id string) (string, error) {
	p := e.secretFile(org, id)
	if data, err := os.ReadFile(p); err == nil {
		return string(data), nil
	}
	s, err := randomString(32)
	if err != nil {
		return "", err
	}
	if e.Opt.DryRun {
		return s, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", err
	}
	return s, os.WriteFile(p, []byte(s), 0o600)
}

func randomString(n int) (string, error) {
	const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	for i := range b {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		b[i] = alphabet[v.Int64()]
	}
	return string(b), nil
}
