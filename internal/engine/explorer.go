package engine

import (
	"context"
	"fmt"
	"path"
	"path/filepath"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
	"github.com/your-org/fabricctl/internal/versions"
)

const explorerUser = "explorer"

func (e *Engine) explorerImage() string {
	if img := e.Net.Explorer.Image; img != "" {
		return img
	}
	return "fabricctl/explorer:" + versions.BuildVersion
}

func (e *Engine) explorerDir() string {
	return path.Join(e.Hosts[e.Net.Explorer.Host].DataDir(), "explorer")
}

func (e *Engine) explorerSpec(n *state.Node) (nodespec.NodeSpec, error) {
	return nodespec.NodeSpec{
		Service: e.Service(n.Org, n.Name), NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image:   e.explorerImage(),
		Command: []string{"-profile", "/profile", "-user", explorerUser},
		Ports:   []nodespec.PortMap{{Host: n.Ports["listen"], Container: 8090}},
		Mounts:  []nodespec.Mount{{Source: path.Join(e.explorerDir(), "profile"), Target: "/profile", ReadOnly: true}},
	}, nil
}

// DeployExplorer runs the block explorer as a dedicated read-only client identity of the
// configured org. The profile it uses points at peers by their advertised addresses (as
// reachable from containers), and only contains the explorer's own key.
func (e *Engine) DeployExplorer(ctx context.Context) error {
	if !e.Net.Explorer.Enabled {
		return nil
	}
	org := e.Net.Explorer.Org
	n := e.St.Nodes[state.NodeID("explorer", "explorer")]
	if n == nil {
		return fmt.Errorf("explorer not resolved")
	}
	if err := e.Step("user:"+org+"/"+explorerUser+":enroll", "enroll read-only identity "+explorerUser+" of "+org, func() error {
		return e.EnrollUser(ctx, org, spec.User{Name: explorerUser, Type: "client"})
	}); err != nil {
		return err
	}
	return e.Always("deploy explorer on "+n.Host, func() error {
		h := e.Hosts[n.Host]
		img := e.explorerImage()
		if !docker.ImagePresent(ctx, h, img) {
			if !docker.LocalImagePresent(ctx, img) {
				return fmt.Errorf("explorer image %s not found: build it with `make explorer-image` (or set explorer.image)", img)
			}
			e.Log.Info("transferring explorer image", "image", img, "host", n.Host)
			if err := docker.Transfer(ctx, img, h); err != nil {
				return err
			}
		}
		files, err := e.profileFiles(org, []string{explorerUser}, func(p *state.Node) string { return e.Endpoint(p, "listen") })
		if err != nil {
			return err
		}
		dir := path.Join(e.explorerDir(), "profile")
		for rel, f := range files {
			if err := h.WriteFile(ctx, path.Join(dir, filepath.ToSlash(rel)), f.data, f.mode); err != nil {
				return err
			}
		}
		// The explorer runs as the distroless nonroot user (65532): hand it its profile.
		if _, err := h.Docker(ctx, nil, "run", "--rm", "--pull", "never", "-v", dir+":/p", e.Pins.ImageBusybox,
			"chown", "-R", "65532:65532", "/p"); err != nil {
			return err
		}
		// Recreate so a changed profile is picked up (absent on first deployment: ignore).
		_ = e.Docker(n.Host).Remove(ctx, false, e.Service(n.Org, n.Name))
		if err := e.ApplyHost(ctx, n.Host, n.ID); err != nil {
			return err
		}
		e.Printf("Explorer: http://%s (reading as %s/%s)\n", e.AdminEndpoint(n, "listen"), org, explorerUser)
		return nil
	})
}
