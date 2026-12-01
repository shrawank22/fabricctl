package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/your-org/fabricctl/internal/bft"
	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/state"
)

// EnsureImages makes every pinned image available on a host: present, pulled (optionally
// through a registry mirror) or loaded from an offline tarball directory.
func (e *Engine) EnsureImages(ctx context.Context, hostName string) error {
	h := e.Hosts[hostName]
	refs := e.Pins.Images()
	if e.Net.Monitoring.Enabled && e.Net.Monitoring.Host == hostName {
		refs = append(refs, e.Pins.ImagePrometheus, e.Pins.ImageGrafana)
	}
	for _, ref := range refs {
		if docker.ImagePresent(ctx, h, ref) {
			continue
		}
		if dir := e.Net.Resolve(e.Net.Images.OfflineDir); dir != "" {
			tarball := filepath.Join(dir, imageTarballName(ref))
			if _, err := os.Stat(tarball); err == nil {
				if err := docker.Load(ctx, h, tarball); err != nil {
					return err
				}
				if docker.ImagePresent(ctx, h, ref) {
					continue
				}
				return fmt.Errorf("%s: loaded %s but digest %s is not present", hostName, tarball, ref)
			}
		}
		e.Log.Info("pulling image", "host", hostName, "image", ref)
		if err := docker.Pull(ctx, h, ref, e.Net.Images.Registry); err != nil {
			return fmt.Errorf("%s: pull %s: %w", hostName, ref, err)
		}
	}
	return nil
}

// imageTarballName maps "hyperledger/fabric-peer:3.1.5@sha256:..." to "fabric-peer_3.1.5.tar".
func imageTarballName(ref string) string {
	name := docker.StripDigest(ref)
	name = filepath.Base(name)
	return strings.ReplaceAll(name, ":", "_") + ".tar"
}

// Prepare makes every host usable: docker context, daemon reachable, pinned images present.
func (e *Engine) Prepare(ctx context.Context) error {
	for i := range e.Net.Hosts {
		hs := &e.Net.Hosts[i]
		if err := e.Always("prepare host "+hs.Name+" (docker context, images)", func() error {
			if err := docker.EnsureContext(ctx, hs); err != nil {
				return err
			}
			if _, err := e.Hosts[hs.Name].Docker(ctx, nil, "version", "--format", "{{.Server.Version}}"); err != nil {
				return fmt.Errorf("docker on %s unreachable: %w", hs.Name, err)
			}
			return e.EnsureImages(ctx, hs.Name)
		}); err != nil {
			return err
		}
	}
	return nil
}

// Up converges the network to network.yaml: CAs, identities, nodes, channels, chaincodes.
// It is idempotent and resumable.
func (e *Engine) Up(ctx context.Context) error {
	if e.Opt.DryRun {
		e.Printf("Plan for network %s:\n", e.Net.Name)
	}
	if err := e.Prepare(ctx); err != nil {
		return err
	}
	if err := e.Resolve(); err != nil {
		return err
	}
	if err := e.Save(); err != nil {
		return err
	}
	if _, err := e.Tools(ctx); err != nil && !e.Opt.DryRun {
		return err
	}

	var orgs []string
	for _, o := range e.Net.OrdererOrgs {
		if !o.External {
			orgs = append(orgs, o.Name)
		}
	}
	for _, o := range e.Net.PeerOrgs {
		if !o.External {
			orgs = append(orgs, o.Name)
		}
	}
	for _, org := range orgs {
		if err := e.BootstrapOrg(ctx, org); err != nil {
			return err
		}
	}

	nodes := append(e.St.SortedNodes(state.KindOrderer), e.St.SortedNodes(state.KindPeer)...)
	for _, n := range nodes {
		n := n
		if err := e.Step("node:"+n.ID+":enroll", "enroll "+n.ID+" on "+n.Host+" (key generated on host)", func() error {
			return e.EnrollNode(ctx, n)
		}); err != nil {
			return err
		}
	}

	// Start CouchDB, then orderers, then peers, host by host.
	for _, kinds := range [][]state.NodeKind{{state.KindCouchDB}, {state.KindOrderer}, {state.KindPeer}} {
		byHost := map[string][]string{}
		for _, k := range kinds {
			for _, n := range e.St.SortedNodes(k) {
				byHost[n.Host] = append(byHost[n.Host], n.ID)
			}
		}
		hosts := make([]string, 0, len(byHost))
		for h := range byHost {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		for _, h := range hosts {
			if err := e.ApplyHost(ctx, h, byHost[h]...); err != nil {
				return err
			}
		}
	}

	for i := range e.Net.Channels {
		ch := &e.Net.Channels[i]
		if cs := e.St.Channels[ch.Name]; cs != nil && cs.Created {
			continue
		}
		if !e.ChannelOwnedLocally(ch) {
			e.Printf("Channel %s has orderers operated by other parties: one party creates it with `fabricctl channel create %s`,\n"+
				"the others join with `fabricctl channel join %s [--block genesis.block]`.\n", ch.Name, ch.Name, ch.Name)
			continue
		}
		if err := e.CreateChannel(ctx, ch); err != nil {
			return err
		}
	}
	for i := range e.Net.Chaincodes {
		cc := &e.Net.Chaincodes[i]
		ready := true
		for _, ch := range cc.Channels {
			if cs := e.St.Channels[ch]; cs == nil || !cs.Created {
				ready = false
			}
		}
		if !ready {
			continue
		}
		if err := e.DeployChaincode(ctx, cc); err != nil {
			return err
		}
	}
	if err := e.RefreshMonitoring(ctx, true); err != nil {
		return err
	}
	if err := e.DeployExplorer(ctx); err != nil {
		return err
	}
	if !e.Opt.DryRun {
		if n := len(e.St.SortedNodes(state.KindOrderer)); n > 0 {
			e.Printf("\nNetwork %s is up. Local %s\n", e.Net.Name, bft.Summarize(n))
		} else {
			e.Printf("\nNetwork %s is up (this operator runs no orderers).\n", e.Net.Name)
		}
	}
	return e.Save()
}

// Down stops and removes containers on every host; ledgers, keys and state are kept.
func (e *Engine) Down(ctx context.Context) error {
	for i := range e.Net.Hosts {
		hs := &e.Net.Hosts[i]
		if _, err := os.Stat(e.composeFile(hs.Name)); err != nil {
			continue
		}
		if err := e.Always("stop all nodes on "+hs.Name, func() error { return e.Docker(hs.Name).Down(ctx, false) }); err != nil {
			return err
		}
	}
	for _, n := range e.St.Nodes {
		if n.Status == "running" {
			n.Status = "stopped"
		}
	}
	return e.Save()
}

// Restart restarts every node (down + start of all previously deployed nodes).
func (e *Engine) Restart(ctx context.Context) error {
	if err := e.Down(ctx); err != nil {
		return err
	}
	order := []state.NodeKind{state.KindCA, state.KindCouchDB, state.KindOrderer, state.KindPeer, state.KindCC, state.KindMonitor, state.KindExplorer}
	for _, k := range order {
		byHost := map[string][]string{}
		for _, n := range e.St.SortedNodes(k) {
			if n.Status == "stopped" {
				byHost[n.Host] = append(byHost[n.Host], n.ID)
			}
		}
		for h, ids := range byHost {
			if err := e.ApplyHost(ctx, h, ids...); err != nil {
				return err
			}
		}
	}
	return nil
}

// Clean removes containers, volumes, on-host data and the local state (keys included).
func (e *Engine) Clean(ctx context.Context) error {
	if err := e.Confirm(fmt.Sprintf("Permanently delete ALL data, ledgers and keys of network %q on %d host(s)?", e.Net.Name, len(e.Net.Hosts))); err != nil {
		return err
	}
	for i := range e.Net.Hosts {
		hs := &e.Net.Hosts[i]
		h := e.Hosts[hs.Name]
		if err := e.Always("wipe network data on "+hs.Name, func() error {
			if _, err := os.Stat(e.composeFile(hs.Name)); err == nil {
				if err := e.Docker(hs.Name).Down(ctx, true); err != nil {
					return err
				}
			}
			// Also volumes of services that were removed from the compose file earlier.
			if err := e.Docker(hs.Name).RemoveProjectVolumes(ctx); err != nil {
				return err
			}
			// Files written by containers may be root-owned; delete through a container.
			parent, base := filepath.Dir(h.DataDir()), filepath.Base(h.DataDir())
			if _, err := h.Run(ctx, "test -d "+host.ShellQuote(h.DataDir()), nil); err != nil {
				return nil
			}
			_, err := h.Docker(ctx, nil, "run", "--rm", "--pull", "never", "-v", parent+":/wipe", e.Pins.ImageBusybox, "rm", "-rf", "/wipe/"+base)
			return err
		}); err != nil {
			return err
		}
	}
	if e.Opt.DryRun {
		return nil
	}
	for _, sub := range []string{"orgs", "secrets", "channels", "compose", "chaincode", "hosts", "state.json"} {
		if err := os.RemoveAll(e.Store.Path(sub)); err != nil {
			return err
		}
	}
	e.St = state.New(e.Net.Name)
	e.Printf("Network %s removed.\n", e.Net.Name)
	return nil
}

// CheckSpecNodesKnown reports spec nodes that are not deployed and state nodes missing from
// the spec (used by status and doctor).
func (e *Engine) CheckSpecNodesKnown() (missing, orphaned []string) {
	want := map[string]bool{}
	for _, o := range e.Net.OrdererOrgs {
		for _, n := range o.Orderers.Nodes {
			want[state.NodeID(o.Name, n.Name)] = true
		}
	}
	for _, o := range e.Net.PeerOrgs {
		if o.External {
			continue
		}
		for _, p := range o.Peers {
			want[state.NodeID(o.Name, p.Name)] = true
		}
	}
	for id := range want {
		if n := e.St.Nodes[id]; n == nil || n.Status == "planned" {
			missing = append(missing, id)
		}
	}
	for _, n := range e.St.SortedNodes("") {
		if (n.Kind == state.KindOrderer || n.Kind == state.KindPeer) && !want[n.ID] {
			orphaned = append(orphaned, n.ID)
		}
	}
	sort.Strings(missing)
	return missing, orphaned
}
