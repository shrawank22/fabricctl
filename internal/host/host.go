// Package host gives uniform access to the machines in the inventory. Local hosts run
// commands directly; remote hosts use the system ssh client (so ~/.ssh/config, agents and
// jump hosts work) with connection multiplexing. Docker is always driven through a docker
// context, which for remote hosts is ssh://user@host — no Swarm, no exposed daemon socket.
package host

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/your-org/fabricctl/internal/spec"
)

// Host executes commands and moves files on one inventory host.
type Host interface {
	Name() string
	Spec() *spec.Host
	// DataDir is the resolved per-network data directory on the host.
	DataDir() string
	// Run executes a POSIX shell command on the host.
	Run(ctx context.Context, script string, stdin io.Reader) (string, error)
	WriteFile(ctx context.Context, path string, data []byte, mode os.FileMode) error
	ReadFile(ctx context.Context, path string) ([]byte, error)
	// Docker runs the docker CLI (locally) against this host's docker context.
	Docker(ctx context.Context, stdin io.Reader, args ...string) (string, error)
}

// Options configure host construction.
type Options struct {
	Network  string
	StateDir string // admin-side state dir (ssh control sockets, local data dirs)
	Log      *slog.Logger
	DryRun   bool
}

// New builds a Host for an inventory entry.
func New(h *spec.Host, o Options) Host {
	base := base{spec: h, opt: o}
	dd := h.DataDir
	if dd == "" { // loopback hosts default to a directory under the state dir
		dd = filepath.Join(o.StateDir, "hosts", h.Name)
	}
	base.dataDir = filepath.Join(dd, o.Network)
	if h.IsLoopback() {
		return &local{base}
	}
	return &remote{base}
}

type base struct {
	spec    *spec.Host
	opt     Options
	dataDir string
}

func (b *base) Name() string      { return b.spec.Name }
func (b *base) Spec() *spec.Host  { return b.spec }
func (b *base) DataDir() string   { return b.dataDir }
func (b *base) log() *slog.Logger { return b.opt.Log }

func (b *base) Docker(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	full := append([]string{"--context", b.spec.Docker.Context}, args...)
	return execCmd(ctx, b.log(), stdin, "docker", full...)
}

type local struct{ base }

func (l *local) Run(ctx context.Context, script string, stdin io.Reader) (string, error) {
	return execCmd(ctx, l.log(), stdin, "sh", "-c", script)
}

func (l *local) WriteFile(_ context.Context, path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (l *local) ReadFile(_ context.Context, path string) ([]byte, error) { return os.ReadFile(path) }

type remote struct{ base }

func (r *remote) sshArgs() []string {
	s := r.spec
	ctl := filepath.Join(r.opt.StateDir, "ssh", "%C")
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=15",
		"-o", "ControlMaster=auto",
		"-o", "ControlPersist=60s",
		"-o", "ControlPath=" + ctl,
		"-p", strconv.Itoa(s.SSH.Port),
	}
	if s.SSH.IdentityFile != "" {
		args = append(args, "-i", expandHome(s.SSH.IdentityFile))
	}
	return append(args, s.SSH.User+"@"+s.Address)
}

func (r *remote) Run(ctx context.Context, script string, stdin io.Reader) (string, error) {
	if err := os.MkdirAll(filepath.Join(r.opt.StateDir, "ssh"), 0o700); err != nil {
		return "", err
	}
	args := append(r.sshArgs(), "--", "sh -c "+ShellQuote(script))
	return execCmd(ctx, r.log(), stdin, "ssh", args...)
}

// WriteFile streams data over ssh and installs it atomically with the requested mode,
// creating parent directories as 0700. umask 077 ensures the temp file is never readable.
func (r *remote) WriteFile(ctx context.Context, path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	script := fmt.Sprintf("umask 077 && mkdir -p %s && cat > %s.tmp && chmod %o %s.tmp && mv %s.tmp %s",
		ShellQuote(dir), ShellQuote(path), mode.Perm(), ShellQuote(path), ShellQuote(path), ShellQuote(path))
	_, err := r.Run(ctx, script, bytes.NewReader(data))
	return err
}

func (r *remote) ReadFile(ctx context.Context, path string) ([]byte, error) {
	out, err := r.Run(ctx, "cat "+ShellQuote(path), nil)
	return []byte(out), err
}

// ShellQuote quotes s for POSIX sh.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// CmdError carries stderr of a failed command.
type CmdError struct {
	Cmd    string
	Stderr string
	Err    error
}

func (e *CmdError) Error() string {
	msg := strings.TrimSpace(e.Stderr)
	if len(msg) > 2000 {
		msg = "..." + msg[len(msg)-2000:]
	}
	return fmt.Sprintf("%s: %v: %s", e.Cmd, e.Err, msg)
}

func (e *CmdError) Unwrap() error { return e.Err }

func execCmd(ctx context.Context, log *slog.Logger, stdin io.Reader, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr, cmd.Stdin = &stdout, &stderr, stdin
	if log != nil {
		log.Debug("exec", "cmd", name, "args", redact(args))
	}
	if err := cmd.Run(); err != nil {
		return stdout.String(), &CmdError{Cmd: name + " " + firstArgs(args), Stderr: stderr.String() + stdout.String(), Err: err}
	}
	return stdout.String(), nil
}

func firstArgs(args []string) string {
	if len(args) > 6 {
		args = args[:6]
	}
	return strings.Join(redact(args), " ")
}

// redact hides values of arguments that look like credentials.
func redact(args []string) []string {
	out := make([]string, len(args))
	for i, a := range args {
		low := strings.ToLower(a)
		if strings.Contains(low, "password") || strings.Contains(low, "secret") || strings.Contains(low, "://admin:") {
			out[i] = "<redacted>"
			continue
		}
		out[i] = a
	}
	return out
}
