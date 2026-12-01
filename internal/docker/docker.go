// Package docker wraps the docker and docker compose CLIs, always targeting a host's docker
// context. Each host gets one compose project; services are started and removed individually
// so nodes can be added or removed without touching their neighbours.
package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/spec"
)

// Client operates docker on one host.
type Client struct {
	H       host.Host
	Project string // compose project name
	// ComposeFile is the admin-side path of the rendered compose file. Compose reads it
	// locally and sends API calls over the context; bind mounts refer to host paths.
	ComposeFile string
}

func New(h host.Host, project, composeFile string) *Client {
	return &Client{H: h, Project: project, ComposeFile: composeFile}
}

func (c *Client) compose(ctx context.Context, args ...string) (string, error) {
	if err := c.EnsureOwner(ctx); err != nil {
		return "", err
	}
	full := append([]string{"compose", "-p", c.Project, "-f", c.ComposeFile}, args...)
	return c.H.Docker(ctx, nil, full...)
}

// ErrForeignProject means the compose project on this host is managed from another state
// directory (two networks with the same name on one Docker daemon).
type ErrForeignProject struct {
	Project, Host, Theirs, Ours string
}

func (e *ErrForeignProject) Error() string {
	return fmt.Sprintf("compose project %q on host %s is managed from %s, not from this network's state (%s).\n"+
		"Two networks with the same `name:` share a Docker daemon; fabricctl refuses to touch the other one's "+
		"containers or volumes. Give this network a different name in network.yaml", e.Project, e.Host, e.Theirs, e.Ours)
}

// EnsureOwner refuses to operate on a compose project whose containers or volumes were
// created from a different directory: compose identifies services only by project and service
// name, so `up` would silently replace and `down -v` would delete another network's nodes.
func (c *Client) EnsureOwner(ctx context.Context) error {
	ours := filepath.Dir(c.ComposeFile)
	out, err := c.H.Docker(ctx, nil, "ps", "-a", "--filter", "label=com.docker.compose.project="+c.Project,
		"--format", `{{.Label "com.docker.compose.project.working_dir"}}`)
	if err != nil {
		return err
	}
	for _, dir := range strings.Fields(out) {
		if dir != ours {
			return &ErrForeignProject{Project: c.Project, Host: c.H.Name(), Theirs: dir, Ours: ours}
		}
	}
	return nil
}

// Up creates or updates the given services (never --remove-orphans: other services on the
// host are managed independently).
func (c *Client) Up(ctx context.Context, services ...string) error {
	_, err := c.compose(ctx, append([]string{"up", "-d", "--no-deps", "--pull", "never"}, services...)...)
	return err
}

// Stop stops services, keeping containers and volumes.
func (c *Client) Stop(ctx context.Context, services ...string) error {
	_, err := c.compose(ctx, append([]string{"stop"}, services...)...)
	return err
}

// Remove stops and removes service containers; volumes are kept unless removeVolumes.
func (c *Client) Remove(ctx context.Context, removeVolumes bool, services ...string) error {
	args := []string{"rm", "-s", "-f"}
	if removeVolumes {
		args = append(args, "-v")
	}
	_, err := c.compose(ctx, append(args, services...)...)
	return err
}

// Down stops the whole project on the host (data kept unless volumes).
func (c *Client) Down(ctx context.Context, volumes bool) error {
	// --remove-orphans: also containers of this project that are no longer in the compose
	// file (e.g. nodes from a run whose state was deleted). The project is ours (EnsureOwner).
	args := []string{"down", "--remove-orphans"}
	if volumes {
		args = append(args, "-v")
	}
	_, err := c.compose(ctx, args...)
	return err
}

// RemoveVolumes deletes named volumes of the project (compose prefixes them with the project).
// `compose rm -v` only removes anonymous volumes, so purging needs this explicitly.
func (c *Client) RemoveVolumes(ctx context.Context, names ...string) error {
	if len(names) == 0 {
		return nil
	}
	if err := c.EnsureOwner(ctx); err != nil {
		return err
	}
	args := []string{"volume", "rm", "-f"}
	for _, n := range names {
		args = append(args, c.Project+"_"+n)
	}
	_, err := c.H.Docker(ctx, nil, args...)
	return err
}

// RemoveProjectVolumes deletes every volume labelled with the compose project, including
// volumes of services no longer in the compose file.
func (c *Client) RemoveProjectVolumes(ctx context.Context) error {
	if err := c.EnsureOwner(ctx); err != nil {
		return err
	}
	out, err := c.H.Docker(ctx, nil, "volume", "ls", "-q", "--filter", "label=com.docker.compose.project="+c.Project)
	if err != nil {
		return err
	}
	vols := strings.Fields(out)
	if len(vols) == 0 {
		return nil
	}
	_, err = c.H.Docker(ctx, nil, append([]string{"volume", "rm", "-f"}, vols...)...)
	return err
}

// Container is a subset of `docker compose ps --format json`.
type Container struct {
	Name    string `json:"Name"`
	Service string `json:"Service"`
	State   string `json:"State"`
	Health  string `json:"Health"`
	Status  string `json:"Status"`
	Image   string `json:"Image"`
}

// PS lists containers of the host's project (including stopped ones).
func (c *Client) PS(ctx context.Context) ([]Container, error) {
	out, err := c.H.Docker(ctx, nil, "compose", "-p", c.Project, "ps", "-a", "--format", "json")
	if err != nil {
		return nil, err
	}
	var cs []Container
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") { // older compose prints a JSON array
			var arr []Container
			if err := json.Unmarshal([]byte(line), &arr); err != nil {
				return nil, err
			}
			cs = append(cs, arr...)
			continue
		}
		var ct Container
		if err := json.Unmarshal([]byte(line), &ct); err != nil {
			return nil, fmt.Errorf("parse compose ps: %w", err)
		}
		cs = append(cs, ct)
	}
	return cs, nil
}

// Logs returns the tail of a service's logs.
func (c *Client) Logs(ctx context.Context, service string, tail int, follow bool, w io.Writer) error {
	args := []string{"--context", c.H.Spec().Docker.Context, "compose", "-p", c.Project, "-f", c.ComposeFile, "logs", "--no-color", "--tail", fmt.Sprint(tail)}
	if follow {
		args = append(args, "-f")
	}
	cmd := exec.CommandContext(ctx, "docker", append(args, service)...)
	cmd.Stdout, cmd.Stderr = w, w
	return cmd.Run()
}

// WaitHealthy polls container health until every service reports healthy (or running, for
// services without a healthcheck).
func (c *Client) WaitHealthy(ctx context.Context, timeout time.Duration, services ...string) error {
	deadline := time.Now().Add(timeout)
	want := map[string]bool{}
	for _, s := range services {
		want[s] = true
	}
	var last string
	restarts := map[string]int{}
	for {
		cs, err := c.PS(ctx)
		if err == nil {
			pending := []string{}
			seen := map[string]bool{}
			for _, ct := range cs {
				if !want[ct.Service] {
					continue
				}
				seen[ct.Service] = true
				ok := ct.State == "running" && (ct.Health == "" || ct.Health == "healthy")
				if ct.State == "restarting" {
					restarts[ct.Service]++
				}
				if ct.State == "exited" || ct.State == "dead" || restarts[ct.Service] >= 10 {
					return fmt.Errorf("%s on %s is crash-looping (%s): %s", ct.Service, c.H.Name(), ct.Status, c.errorLines(ctx, ct.Name))
				}
				if !ok {
					pending = append(pending, ct.Service+"("+ct.State+"/"+ct.Health+")")
				}
			}
			for s := range want {
				if !seen[s] {
					pending = append(pending, s+"(missing)")
				}
			}
			if len(pending) == 0 {
				return nil
			}
			last = strings.Join(pending, ", ")
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timeout waiting for services on %s: %s", c.H.Name(), last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// errorLines extracts the most relevant recent log lines of a failing container.
func (c *Client) errorLines(ctx context.Context, container string) string {
	out, _ := c.H.Docker(ctx, nil, "logs", "--tail", "200", container)
	var hits []string
	for _, l := range strings.Split(out, "\n") {
		low := strings.ToLower(l)
		if strings.Contains(low, "panic") || strings.Contains(low, "erro") || strings.Contains(low, "fatal") {
			hits = append(hits, strings.TrimSpace(l))
		}
	}
	if len(hits) > 3 {
		hits = hits[len(hits)-3:]
	}
	return strings.Join(hits, " | ")
}

// RunOnce runs a throwaway container on the host as the given uid:gid (empty = image default)
// with host bind mounts, returning stdout. Used for on-host key generation and file ops.
func RunOnce(ctx context.Context, h host.Host, image, user string, mounts map[string]string, env map[string]string, network string, cmd ...string) (string, error) {
	args := []string{"run", "--rm", "--pull", "never"}
	if user != "" {
		args = append(args, "--user", user)
	}
	if network != "" {
		args = append(args, "--network", network)
	}
	for hp, cp := range mounts {
		args = append(args, "-v", hp+":"+cp)
	}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	args = append(args, image)
	return h.Docker(ctx, nil, append(args, cmd...)...)
}

// HostUser returns "uid:gid" of the login user on the host, used so helper containers create
// files owned by that user (keys 0600) rather than root.
func HostUser(ctx context.Context, h host.Host) (string, error) {
	out, err := h.Run(ctx, "printf '%s:%s' \"$(id -u)\" \"$(id -g)\"", nil)
	return strings.TrimSpace(out), err
}

// EnsureContext creates the docker context for a remote host if it does not exist.
func EnsureContext(ctx context.Context, h *spec.Host) error {
	if h.IsLoopback() && h.Docker.Context == "default" {
		return nil
	}
	if err := exec.CommandContext(ctx, "docker", "context", "inspect", h.Docker.Context).Run(); err == nil {
		return nil
	}
	if h.IsLoopback() {
		return fmt.Errorf("docker context %q does not exist", h.Docker.Context)
	}
	endpoint := fmt.Sprintf("host=ssh://%s@%s:%d", h.SSH.User, h.Address, h.SSH.Port)
	cmd := exec.CommandContext(ctx, "docker", "context", "create", h.Docker.Context,
		"--description", "fabricctl host "+h.Name, "--docker", endpoint)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ImagePresent reports whether an image (by digest-pinned reference) exists on the host.
func ImagePresent(ctx context.Context, h host.Host, ref string) bool {
	_, err := h.Docker(ctx, nil, "image", "inspect", "--format", "{{.Id}}", ref)
	return err == nil
}

// Pull pulls an image on the host (optionally rewriting it to a registry mirror) and tags the
// digest-pinned reference with its plain tag so compose files stay readable.
func Pull(ctx context.Context, h host.Host, ref, mirror string) error {
	src := ref
	if mirror != "" {
		src = strings.TrimSuffix(mirror, "/") + "/" + ref
	}
	if _, err := h.Docker(ctx, nil, "pull", "-q", src); err != nil {
		return err
	}
	if src != ref {
		_, err := h.Docker(ctx, nil, "tag", src, StripDigest(ref))
		return err
	}
	_, err := h.Docker(ctx, nil, "tag", ref, StripDigest(ref))
	return err
}

// Load loads an image tarball (air-gapped hosts) by streaming it over the docker context.
func Load(ctx context.Context, h host.Host, tarball string) error {
	f, err := os.Open(tarball)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = h.Docker(ctx, f, "load", "-q")
	return err
}

// StripDigest turns name:tag@sha256:... into name:tag.
func StripDigest(ref string) string {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i]
	}
	return ref
}

// Transfer copies an image from the admin machine's Docker daemon to a host by streaming
// `docker save` into `docker load` over the host's context (for locally built images such as
// the explorer; no registry needed).
func Transfer(ctx context.Context, ref string, dst host.Host) error {
	save := exec.CommandContext(ctx, "docker", "save", ref)
	out, err := save.StdoutPipe()
	if err != nil {
		return err
	}
	if err := save.Start(); err != nil {
		return err
	}
	if _, err := dst.Docker(ctx, out, "load", "-q"); err != nil {
		_ = save.Wait()
		return err
	}
	return save.Wait()
}

// LocalImagePresent reports whether an image exists in the admin machine's default daemon.
func LocalImagePresent(ctx context.Context, ref string) bool {
	return exec.CommandContext(ctx, "docker", "image", "inspect", ref).Run() == nil
}
