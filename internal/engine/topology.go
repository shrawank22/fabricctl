package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hyperledger/fabric-config/configtx"

	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/placement"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// EditSpec applies a change to network.yaml (comment-preserving) and reloads it. In dry-run
// mode the change is applied in memory only.
func (e *Engine) EditSpec(fn func(ed *spec.Editor) error) error {
	ed, err := spec.OpenEditor(e.NetPath)
	if err != nil {
		return err
	}
	if err := fn(ed); err != nil {
		return err
	}
	out, err := ed.Bytes()
	if err != nil {
		return err
	}
	n, err := spec.Parse(out)
	if err != nil {
		return fmt.Errorf("resulting network.yaml would be invalid: %w", err)
	}
	n.BaseDir = e.Net.BaseDir
	if !e.Opt.DryRun {
		if err := ed.Save(); err != nil {
			return err
		}
	}
	e.Net = n
	e.connectHosts()
	return nil
}

var nodeIndexRE = regexp.MustCompile(`^(.*?)(\d+)$`)

// nextName returns prefix<N> with N above every index used by this org in spec or state, so
// names of removed nodes (whose certificates may still exist) are never reused.
func (e *Engine) nextName(org, prefix string) string {
	maxIdx := -1
	seen := func(name string) {
		if m := nodeIndexRE.FindStringSubmatch(name); m != nil && m[1] == prefix {
			if i, err := strconv.Atoi(m[2]); err == nil && i > maxIdx {
				maxIdx = i
			}
		}
	}
	for _, n := range e.St.Nodes {
		if n.Org == org {
			seen(n.Name)
		}
	}
	if o := e.Net.PeerOrg(org); o != nil {
		for _, p := range o.Peers {
			seen(p.Name)
		}
	}
	if o := e.Net.OrdererOrg(org); o != nil {
		for _, p := range o.Orderers.Nodes {
			seen(p.Name)
		}
	}
	return fmt.Sprintf("%s%d", prefix, maxIdx+1)
}

func (e *Engine) orgChannels(org string) []*spec.Channel {
	var out []*spec.Channel
	for i := range e.Net.Channels {
		ch := &e.Net.Channels[i]
		for _, o := range append(append([]string{}, ch.PeerOrgs...), ch.OrdererOrgs...) {
			if o == org {
				out = append(out, ch)
				break
			}
		}
	}
	return out
}

func (e *Engine) checkHostFlag(h string) error {
	if h != "" && h != spec.Auto && e.Net.Host(h) == nil {
		return fmt.Errorf("unknown host %q (see `fabricctl host list`)", h)
	}
	return nil
}

// startPeers enrolls and starts peers (and their CouchDBs), then joins them to the org's
// channels from block 0 and installs/runs the org's chaincodes on them.
func (e *Engine) startPeers(ctx context.Context, org string, ids []string) error {
	return e.startPeersFrom(ctx, org, ids, "")
}

// startPeersFrom is startPeers with optional snapshot onboarding from an existing peer.
func (e *Engine) startPeersFrom(ctx context.Context, org string, ids []string, snapshotFrom string) error {
	byHost := map[string][]string{}
	for _, id := range ids {
		n := e.St.Nodes[id]
		if err := e.Step("node:"+id+":enroll", "enroll "+id+" on "+n.Host+" (key generated on host)", func() error {
			return e.EnrollNode(ctx, n)
		}); err != nil {
			return err
		}
		if c := e.St.Nodes[id+"-couchdb"]; c != nil {
			byHost[n.Host] = append(byHost[n.Host], c.ID)
		}
		byHost[n.Host] = append(byHost[n.Host], id)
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
	for _, ch := range e.orgChannels(org) {
		cs := e.St.Channels[ch.Name]
		if cs == nil || !cs.Created {
			continue
		}
		genesis := filepath.Join(e.channelDir(ch.Name), "block0.block")
		for _, id := range ids {
			n := e.St.Nodes[id]
			if err := e.Step("channel:"+ch.Name+":join:"+id, "join "+id+" to "+ch.Name, func() error {
				if snapshotFrom != "" {
					src := e.St.Nodes[snapshotFrom]
					if src == nil {
						return fmt.Errorf("snapshot source %s not found", snapshotFrom)
					}
					return e.JoinFromSnapshot(ctx, src, n, ch.Name)
				}
				// Peers join from the genesis block and catch up from the orderers.
				if _, err := os.Stat(genesis); err != nil {
					if err := e.FetchBlockFile(ctx, ch.Name, "oldest", genesis); err != nil {
						return err
					}
				}
				return e.JoinPeer(ctx, n, ch.Name, genesis)
			}); err != nil {
				return err
			}
			if !e.Opt.DryRun && !contains(cs.Peers, id) {
				cs.Peers = append(cs.Peers, id)
			}
		}
	}
	if err := e.Save(); err != nil {
		return err
	}
	return e.deployOrgChaincodes(ctx, org)
}

// deployOrgChaincodes re-converges every chaincode on the org's channels. Steps already done
// are skipped, so this only installs/runs/approves what the org (or new peers) is missing.
func (e *Engine) deployOrgChaincodes(ctx context.Context, org string) error {
	chans := map[string]bool{}
	for _, ch := range e.orgChannels(org) {
		chans[ch.Name] = true
	}
	for i := range e.Net.Chaincodes {
		cc := &e.Net.Chaincodes[i]
		for _, ch := range cc.Channels {
			if chans[ch] {
				if err := e.DeployChaincode(ctx, cc); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

// PeerAdd adds one peer to an org: spec, identity (key generated on its host), containers,
// channel joins and chaincode installation.
func (e *Engine) PeerAdd(ctx context.Context, org, hostName, snapshotFrom string) (string, error) {
	o := e.Net.PeerOrg(org)
	if o == nil || o.External {
		return "", fmt.Errorf("%q is not a peer org managed here", org)
	}
	if err := e.checkHostFlag(hostName); err != nil {
		return "", err
	}
	if hostName == "" {
		hostName = spec.Auto
	}
	// Resume an interrupted `peer add` of this org instead of adding yet another peer.
	name := ""
	for k := range e.St.Journal {
		if strings.HasPrefix(k, "peeradd:"+org+"/") {
			name = strings.TrimPrefix(k, "peeradd:"+org+"/")
			e.Printf("Resuming the interrupted addition of %s/%s.\n", org, name)
		}
	}
	if name == "" {
		name = e.nextName(org, "peer")
		if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddPeer(org, spec.Node{Name: name, Host: hostName}) }); err != nil {
			return "", err
		}
		if !e.Opt.DryRun {
			e.St.Mark("peeradd:"+org+"/"+name, "peer add in progress")
			if err := e.Save(); err != nil {
				return "", err
			}
		}
	}
	if err := e.Resolve(); err != nil {
		return "", err
	}
	id := state.NodeID(org, name)
	if snapshotFrom != "" {
		if src := e.St.Nodes[snapshotFrom]; src == nil || src.Kind != state.KindPeer || src.Org != org {
			return "", fmt.Errorf("--from-snapshot must name a peer of %s (e.g. %s/peer0)", org, org)
		}
	}
	if err := e.startPeersFrom(ctx, org, []string{id}, snapshotFrom); err != nil {
		return "", err
	}
	e.St.Forget("peeradd:" + id)
	if n := e.St.Nodes[id]; n != nil {
		e.Printf("Added peer %s on host %s (%s).\n", id, n.Host, e.AdminEndpoint(n, "listen"))
	}
	return id, e.Save()
}

// RemoveNodes stops and deletes node containers (and, with purge, volumes and on-host data),
// then marks them removed and re-renders the affected compose files.
func (e *Engine) RemoveNodes(ctx context.Context, ids []string, purge bool) error {
	byHost := map[string][]*state.Node{}
	for _, id := range ids {
		if n := e.St.Nodes[id]; n != nil && n.Status != "removed" {
			byHost[n.Host] = append(byHost[n.Host], n)
		}
	}
	for hostName, nodes := range byHost {
		var svcs []string
		for _, n := range nodes {
			svcs = append(svcs, e.Service(n.Org, n.Name))
		}
		sort.Strings(svcs)
		h := e.Hosts[hostName]
		if err := e.Always(fmt.Sprintf("remove %v from %s", svcs, hostName), func() error {
			if _, err := os.Stat(e.composeFile(hostName)); err == nil {
				if err := e.Docker(hostName).Remove(ctx, purge, svcs...); err != nil {
					return err
				}
			}
			if purge {
				var vols []string
				for _, n := range nodes {
					s, err := e.NodeSpec(n)
					if err != nil {
						continue
					}
					for _, m := range s.Mounts {
						if !strings.HasPrefix(m.Source, "/") {
							vols = append(vols, m.Source)
						}
					}
				}
				if err := e.Docker(hostName).RemoveVolumes(ctx, vols...); err != nil {
					return err
				}
			}
			for _, n := range nodes {
				if purge && (n.Kind == state.KindPeer || n.Kind == state.KindOrderer) {
					if err := e.wipeHostPath(ctx, h, hostNodeDir(h, n.Org, n.Name)); err != nil {
						return err
					}
				}
				n.Status = "removed"
			}
			data, err := e.RenderHost(hostName)
			if err != nil {
				return err
			}
			if err := pki.WriteFile(e.composeFile(hostName), data, 0o600); err != nil {
				return err
			}
			return e.Save()
		}); err != nil {
			return err
		}
	}
	for _, cs := range e.St.Channels {
		cs.Peers = without(cs.Peers, ids)
		cs.Orderers = without(cs.Orderers, ids)
	}
	return e.Save()
}

// wipeHostPath deletes a directory on a host through a container (data may be root-owned).
func (e *Engine) wipeHostPath(ctx context.Context, h host.Host, p string) error {
	if _, err := h.Run(ctx, "test -e "+host.ShellQuote(p), nil); err != nil {
		return nil
	}
	_, err := h.Docker(ctx, nil, "run", "--rm", "--pull", "never", "-v", path.Dir(p)+":/wipe", e.Pins.ImageBusybox, "rm", "-rf", "/wipe/"+path.Base(p))
	return err
}

// orgCCOnHost lists chaincode containers of org on a host.
func (e *Engine) orgCCOnHost(org, hostName string) []string {
	var out []string
	for _, n := range e.St.SortedNodes(state.KindCC) {
		if n.Org == org && n.Host == hostName {
			out = append(out, n.ID)
		}
	}
	return out
}

// PeerRemove removes a peer. An anchor peer hands the anchor role to another peer of the org
// (channel config update) before it is stopped. The last peer of an org cannot be removed.
func (e *Engine) PeerRemove(ctx context.Context, org, name string, purge bool) error {
	id := state.NodeID(org, name)
	n := e.St.Nodes[id]
	if n == nil || n.Status == "removed" || n.Kind != state.KindPeer {
		return fmt.Errorf("peer %s not found", id)
	}
	o := e.Net.PeerOrg(org)
	var rest []spec.Node
	wasAnchor := false
	for _, p := range o.Peers {
		if p.Name == name {
			wasAnchor = p.Anchor
		} else {
			rest = append(rest, p)
		}
	}
	if len(rest) == 0 {
		return fmt.Errorf("%s is the last peer of %s; use `fabricctl org remove %s`", id, org, org)
	}
	if err := e.Confirm(fmt.Sprintf("Remove peer %s from host %s?", id, n.Host)); err != nil {
		return err
	}
	if wasAnchor {
		next := rest[0].Name
		nextNode := e.St.Nodes[state.NodeID(org, next)]
		if err := e.EditSpec(func(ed *spec.Editor) error { return ed.SetAnchor(org, next) }); err != nil {
			return err
		}
		admin, err := e.AdminIdentity(org)
		if err != nil {
			return err
		}
		oldHost, oldPort := Advertise(e.Net.Host(n.Host)), n.Ports["listen"]
		newHost, newPort := Advertise(e.Net.Host(nextNode.Host)), nextNode.Ports["listen"]
		for _, ch := range e.orgChannels(org) {
			if err := e.UpdateChannel(ctx, ch, fmt.Sprintf("move %s anchor peer to %s", org, next), []*pki.SigningIdentity{admin}, func(tx *configtx.ConfigTx) error {
				ao := tx.Application().Organization(org)
				if ao == nil {
					return fmt.Errorf("org %s not in channel %s config", org, ch.Name)
				}
				if err := ao.AddAnchorPeer(configtx.Address{Host: newHost, Port: newPort}); err != nil && !strings.Contains(err.Error(), "already exists") {
					return err
				}
				if err := ao.RemoveAnchorPeer(configtx.Address{Host: oldHost, Port: oldPort}); err != nil && !strings.Contains(err.Error(), "does not exist") {
					return err
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	ids := []string{id}
	if c := e.St.Nodes[id+"-couchdb"]; c != nil {
		ids = append(ids, c.ID)
	}
	stillOnHost := false
	for _, p := range e.orgPeers(org) {
		if p.ID != id && p.Host == n.Host {
			stillOnHost = true
		}
	}
	if !stillOnHost {
		ids = append(ids, e.orgCCOnHost(org, n.Host)...)
	}
	if err := e.RemoveNodes(ctx, ids, purge); err != nil {
		return err
	}
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.RemovePeer(org, name) }); err != nil {
		return err
	}
	e.Printf("Removed peer %s.\n", id)
	return e.Save()
}

// OrgAdd creates a new peer org with its CAs and peers, adds it to channels through config
// updates signed by the existing members, joins its peers and approves/install chaincodes.
func (e *Engine) OrgAdd(ctx context.Context, name string, peers int, hostName string, channels []string) error {
	resuming, err := e.beginOrgAdd(name)
	if err != nil {
		return err
	}
	if err := e.checkHostFlag(hostName); err != nil {
		return err
	}
	if peers < 1 {
		return fmt.Errorf("--peers must be at least 1")
	}
	if len(channels) == 0 {
		for _, ch := range e.Net.Channels {
			channels = append(channels, ch.Name)
		}
	}
	caHost := hostName
	if caHost == "" || caHost == spec.Auto {
		l := placement.FromState(e.Net, e.St)
		h, err := l.PickPeerHost(e.Net, name)
		if err != nil {
			return err
		}
		caHost = h
	}
	po := spec.PeerOrg{Name: name, CA: spec.CA{Host: caHost}, StateDB: spec.StateDBCouch}
	for i := 0; i < peers; i++ {
		ph := hostName
		if ph == "" {
			ph = spec.Auto
		}
		po.Peers = append(po.Peers, spec.Node{Name: fmt.Sprintf("peer%d", i), Host: ph, Anchor: i == 0})
	}
	if resuming {
		po, channels = *e.Net.PeerOrg(name), nil
		for _, ch := range e.orgChannels(name) {
			channels = append(channels, ch.Name)
		}
	} else if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddPeerOrg(po, channels) }); err != nil {
		return err
	}
	e.markOrgAdd(name)
	if err := e.Resolve(); err != nil {
		return err
	}
	if err := e.BootstrapOrg(ctx, name); err != nil {
		return err
	}
	def, err := e.LocalOrgDefinition(name)
	if err != nil && !e.Opt.DryRun {
		return err
	}
	// Anchor peers are part of the org definition: the org enters the channel ready to gossip.
	for _, chName := range channels {
		ch := e.Net.Channel(chName)
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		signers = withoutMSP(signers, def.MSPID) // the new org is not a member yet
		if err := e.UpdateChannel(ctx, ch, "add org "+name, signers, func(tx *configtx.ConfigTx) error {
			org, err := def.Organization(true)
			if err != nil {
				return err
			}
			return tx.Application().SetOrganization(org)
		}); err != nil {
			return err
		}
	}
	var ids []string
	for _, p := range po.Peers {
		ids = append(ids, state.NodeID(name, p.Name))
	}
	if err := e.startPeers(ctx, name, ids); err != nil {
		return err
	}
	e.warnEndorsementPolicies(name)
	e.St.Forget("orgadd:" + name)
	e.Printf("Added org %s (%s) with %d peer(s) to %s.\n", name, def.MSPID, len(po.Peers), strings.Join(channels, ", "))
	return e.Save()
}

// beginOrgAdd allows an `org add` that failed part-way to be re-run: the spec edit is the
// first durable step, and the journal records that the add is still in progress.
func (e *Engine) beginOrgAdd(name string) (resuming bool, err error) {
	exists := e.Net.PeerOrg(name) != nil || e.Net.OrdererOrg(name) != nil
	if !exists {
		return false, nil
	}
	if e.St.Done("orgadd:" + name) {
		e.Printf("Resuming the interrupted addition of org %s.\n", name)
		return true, nil
	}
	return false, fmt.Errorf("org %q already exists", name)
}

func (e *Engine) markOrgAdd(name string) {
	if !e.Opt.DryRun && !e.St.Done("orgadd:"+name) {
		e.St.Mark("orgadd:"+name, "org add in progress")
		_ = e.Save()
	}
}

// warnEndorsementPolicies flags chaincodes whose explicit endorsement policy cannot be
// satisfied by the new org's peers. Policies based on the channel's Endorsement policy
// (the default MAJORITY Endorsement) adapt automatically.
func (e *Engine) warnEndorsementPolicies(org string) {
	msp, _ := e.MSPID(org)
	for _, cc := range e.Net.Chaincodes {
		if cc.EndorsementPolicy != "" && !strings.Contains(cc.EndorsementPolicy, msp) {
			e.Printf("NOTE: chaincode %s has an explicit endorsement policy without %s: %s\n"+
				"      %s peers can execute but not satisfy it. Edit endorsementPolicy in network.yaml and run `fabricctl cc upgrade %s`.\n",
				cc.Name, msp, cc.EndorsementPolicy, org, cc.Name)
		}
	}
}

// OrgRemove removes a peer org: it refuses while an endorsement policy still names the org,
// removes the org from every channel via config update, then stops its containers.
func (e *Engine) OrgRemove(ctx context.Context, name string, purge bool) error {
	o := e.Net.PeerOrg(name)
	if o == nil {
		return fmt.Errorf("peer org %q not found", name)
	}
	chans := e.orgChannels(name)
	for _, ch := range chans {
		if len(ch.PeerOrgs) == 1 {
			return fmt.Errorf("%s is the only peer org of channel %s; cannot remove it", name, ch.Name)
		}
	}
	for _, cc := range e.Net.Chaincodes {
		if cc.EndorsementPolicy != "" && strings.Contains(cc.EndorsementPolicy, o.MSPID) {
			return fmt.Errorf("chaincode %s endorsement policy still references %s (%s).\n"+
				"Update endorsementPolicy in network.yaml so the remaining orgs can endorse, run `fabricctl cc upgrade %s`, then retry",
				cc.Name, o.MSPID, cc.EndorsementPolicy, cc.Name)
		}
		if cs := e.St.Chaincodes[cc.Name]; cs != nil && cs.Policy != cc.EndorsementPolicy {
			return fmt.Errorf("chaincode %s: endorsement policy in network.yaml differs from the committed one; run `fabricctl cc upgrade %s` first", cc.Name, cc.Name)
		}
	}
	if err := e.Confirm(fmt.Sprintf("Remove org %s from %d channel(s) and stop all its nodes?", name, len(chans))); err != nil {
		return err
	}
	for _, ch := range chans {
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		if err := e.UpdateChannel(ctx, ch, "remove org "+name, signers, func(tx *configtx.ConfigTx) error {
			tx.Application().RemoveOrganization(name)
			return nil
		}); err != nil {
			return err
		}
	}
	var ids []string
	for _, n := range e.St.SortedNodes("") {
		if n.Org == name {
			ids = append(ids, n.ID)
		}
	}
	if err := e.RemoveNodes(ctx, ids, purge); err != nil {
		return err
	}
	if purge {
		for _, n := range e.St.Nodes {
			if n.Org == name && n.Kind == state.KindCA {
				h := e.Hosts[n.Host]
				if err := e.wipeHostPath(ctx, h, hostOrgDir(h, name)); err != nil {
					return err
				}
			}
		}
		if !e.Opt.DryRun {
			_ = os.RemoveAll(e.orgDir(name))
			_ = os.RemoveAll(e.Store.Path("secrets", name))
		}
	}
	for _, cs := range e.St.Chaincodes {
		delete(cs.Packages, name)
	}
	e.St.Forget("org:" + name + ":")
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.RemovePeerOrg(name) }); err != nil {
		return err
	}
	e.Printf("Removed org %s.\n", name)
	return e.Save()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func without(list, drop []string) []string {
	var out []string
	for _, v := range list {
		if !contains(drop, v) {
			out = append(out, v)
		}
	}
	return out
}

func withoutMSP(ids []*pki.SigningIdentity, msp string) []*pki.SigningIdentity {
	var out []*pki.SigningIdentity
	for _, id := range ids {
		if id.MSPID != msp {
			out = append(out, id)
		}
	}
	return out
}
