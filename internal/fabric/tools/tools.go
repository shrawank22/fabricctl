// Package tools provides the pinned Fabric binaries (peer, configtxgen, osnadmin, ...) on the
// admin machine. There is no fabric-tools image for 3.x, so the release tarball is downloaded,
// verified against the SHA256 pinned in versions.env (a mismatch is fatal), and cached.
package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/your-org/fabricctl/internal/versions"
)

type Tools struct {
	Dir string // extracted release: bin/, config/, builders/
	Log *slog.Logger
}

// CacheDir is ~/.cache/fabricctl/<fabric-version>; FABRICCTL_CACHE overrides the root
// (pre-seed it for air-gapped admin machines).
func CacheDir(pins versions.Pins) (string, error) {
	root := os.Getenv("FABRICCTL_CACHE")
	if root == "" {
		c, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(c, "fabricctl")
	}
	return filepath.Join(root, pins.Fabric), nil
}

// Ensure returns tools for this machine, downloading and verifying the tarball if needed.
func Ensure(ctx context.Context, pins versions.Pins, log *slog.Logger) (*Tools, error) {
	dir, err := CacheDir(pins)
	if err != nil {
		return nil, err
	}
	url, sum, err := pins.Host()
	if err != nil {
		return nil, err
	}
	marker := filepath.Join(dir, ".verified-"+sum)
	if _, err := os.Stat(marker); err == nil {
		return &Tools{Dir: dir, Log: log}, nil
	}
	tarball := filepath.Join(dir, filepath.Base(url))
	data, err := os.ReadFile(tarball)
	if err != nil {
		log.Info("downloading Fabric binaries", "url", url)
		if data, err = download(ctx, url); err != nil {
			return nil, err
		}
	}
	if err := Verify(data, sum); err != nil {
		_ = os.Remove(tarball)
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(tarball, data, 0o600); err != nil { //nolint:gosec // G703: path is under the fabricctl cache dir, name from the pinned URL
		return nil, err
	}
	if err := extract(data, dir); err != nil {
		return nil, err
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		return nil, err
	}
	return &Tools{Dir: dir, Log: log}, nil
}

// Verify fails unless data hashes to the pinned SHA256.
func Verify(data []byte, want string) error {
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != strings.ToLower(want) {
		return fmt.Errorf("SHA256 mismatch: got %x, pinned %s; refusing to use these binaries", got, want)
	}
	return nil
}

func download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<30))
}

func extract(data []byte, dir string) error {
	// os.Root confines every write to dir: "../" or absolute names cannot escape it.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o750); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(name), 0o750); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755 // executables (peer, configtxgen, ...)
			}
			f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, io.LimitReader(tr, 500<<20)); err != nil {
				_ = f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		}
	}
}

func (t *Tools) Bin(name string) string { return filepath.Join(t.Dir, "bin", name) }

// ConfigDir holds the release's sample core.yaml (FABRIC_CFG_PATH for the peer CLI).
func (t *Tools) ConfigDir() string { return filepath.Join(t.Dir, "config") }

// Run executes a Fabric binary with extra env, returning combined output on error.
func (t *Tools) Run(ctx context.Context, env map[string]string, stdin io.Reader, bin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, t.Bin(bin), args...)
	cmd.Env = append(os.Environ(), "FABRIC_CFG_PATH="+t.ConfigDir())
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = stdin
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if t.Log != nil {
		t.Log.Debug("exec", "bin", bin, "args", args)
	}
	if err := cmd.Run(); err != nil {
		return out.String(), fmt.Errorf("%s %s: %w: %s", bin, strings.Join(args[:min(len(args), 4)], " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String() + errb.String(), nil
}
