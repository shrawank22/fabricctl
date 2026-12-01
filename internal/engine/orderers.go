package engine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/orderer/smartbft"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/bft"
	"github.com/your-org/fabricctl/internal/fabric/bftconfig"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// SettleConsensus waits until every running consenter of the channel is active and at the same
// height. Consenter changes are only made on a settled channel: one change at a time, and the
// previous change (including a new node's catch-up) must be complete.
func (e *Engine) SettleConsensus(ctx context.Context, ch string, timeout time.Duration) (uint64, error) {
	deadline := time.Now().Add(timeout)
	for {
		heights := map[string]uint64{}
		var maxH, minH uint64
		pending := ""
		for _, id := range e.St.Channels[ch].Orderers {
			n := e.St.Nodes[id]
			if n == nil || n.Status != "running" {
				continue
			}
			c, err := e.OSN(n)
			if err != nil {
				return 0, err
			}
			info, err := c.Info(ctx, ch)
			if err != nil {
				pending = fmt.Sprintf("%s: %v", id, err)
				break
			}
			if info.Status != "active" {
				pending = fmt.Sprintf("%s is %s", id, info.Status)
				break
			}
			heights[id] = info.Height
			if minH == 0 || info.Height < minH {
				minH = info.Height
			}
			if info.Height > maxH {
				maxH = info.Height
			}
		}
		if pending == "" && minH == maxH && maxH > 0 {
			return maxH, nil
		}
		if pending == "" {
			pending = fmt.Sprintf("heights differ: %v", heights)
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("channel %s consensus not settled (%s); a previous change may still be in progress", ch, pending)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// consenter builds the consenter entry of an orderer from its public certificates.
func (e *Engine) consenter(n *state.Node) (*cb.Consenter, error) {
	pub := e.nodePublicDir(n.Org, n.Name)
	identity, err := os.ReadFile(filepath.Join(pub, "signcert.pem"))
	if err != nil {
		return nil, err
	}
	tlsCert, err := os.ReadFile(filepath.Join(pub, "tls.crt"))
	if err != nil {
		return nil, err
	}
	msp, err := e.MSPID(n.Org)
	if err != nil {
		return nil, err
	}
	return &cb.Consenter{
		Id: n.ConsenterID, Host: Advertise(e.Net.Host(n.Host)), Port: uint32(n.Ports["listen"]), //nolint:gosec // port range validated
		MspId: msp, Identity: identity, ClientTlsCert: tlsCert, ServerTlsCert: tlsCert,
	}, nil
}

// ordererChannels lists created channels the orderer's org orders.
func (e *Engine) ordererChannels(org string) []*spec.Channel {
	var out []*spec.Channel
	for _, ch := range e.orgChannels(org) {
		if cs := e.St.Channels[ch.Name]; cs != nil && cs.Created && contains(ch.OrdererOrgs, org) {
			out = append(out, ch)
		}
	}
	return out
}

// verifyBFT wraps a config modification with the orderer's own BFT validity checks so an
// invalid consenter update is caught before it is submitted.
func verifyBFT(modify func(tx *configtx.ConfigTx) error) func(tx *configtx.ConfigTx) error {
	return func(tx *configtx.ConfigTx) error {
		if err := modify(tx); err != nil {
			return err
		}
		return bftconfig.Verify(tx.UpdatedConfig())
	}
}

func (e *Engine) consenterCount(ctx context.Context, ch string) (int, error) {
	cfg, _, err := e.FetchConfig(ctx, ch)
	if err != nil {
		return 0, err
	}
	cs, err := bftconfig.Consenters(cfg)
	return len(cs), err
}

// joinConsenter adds an orderer (already enrolled and running) to every channel of its org,
// one channel at a time: consenter update, join + catch-up, then endpoint update.
func (e *Engine) joinConsenter(ctx context.Context, n *state.Node) error {
	for _, ch := range e.ordererChannels(n.Org) {
		cs := e.St.Channels[ch.Name]
		if contains(cs.Orderers, n.ID) {
			continue
		}
		key := "orderer:" + n.ID + ":" + ch.Name
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		if !e.Opt.DryRun {
			if _, err := e.SettleConsensus(ctx, ch.Name, 2*time.Minute); err != nil {
				return err
			}
			before, err := e.consenterCount(ctx, ch.Name)
			if err != nil {
				return err
			}
			if w := bft.TransitionWarning(before); w != "" {
				e.Printf("WARNING (%s): %s\n", ch.Name, w)
			}
		}
		c, err := e.consenter(n)
		if err != nil && !e.Opt.DryRun {
			return err
		}
		if err := e.UpdateChannel(ctx, ch, fmt.Sprintf("add consenter %s", n.ID), signers,
			verifyBFT(func(tx *configtx.ConfigTx) error {
				// Other operators allocate IDs too: take the next free ID from the live config,
				// unless this exact consenter is already present.
				cur, err := bftconfig.Consenters(tx.UpdatedConfig())
				if err != nil {
					return err
				}
				maxID := uint32(0)
				for _, x := range cur {
					if bytes.Equal(x.Identity, c.Identity) {
						c.Id = x.Id
						return nil
					}
					maxID = max(maxID, x.Id)
				}
				if c.Id <= maxID {
					c.Id = maxID + 1
				}
				if c.Id != n.ConsenterID && !e.Opt.DryRun {
					n.ConsenterID = c.Id
					_ = e.Save()
				}
				return bftconfig.AddConsenter(tx, c)
			})); err != nil {
			return err
		}
		if err := e.Step(key+":join", fmt.Sprintf("join %s to %s and wait for catch-up", n.ID, ch.Name), func() error {
			target, err := e.SettleConsensus(ctx, ch.Name, 2*time.Minute)
			if err != nil {
				return err
			}
			src, _, err := e.liveOSN(ctx, ch.Name)
			if err != nil {
				return err
			}
			block, err := src.FetchBlock(ctx, ch.Name, "config")
			if err != nil {
				return err
			}
			raw, err := proto.Marshal(block)
			if err != nil {
				return err
			}
			return e.JoinOrderer(ctx, n, ch.Name, raw, target)
		}); err != nil {
			return err
		}
		if !e.Opt.DryRun {
			cs.Orderers = append(cs.Orderers, n.ID)
			if err := e.Save(); err != nil {
				return err
			}
		}
		// Separate update: clients and peers learn the new endpoint only once it has caught up.
		hostAddr, port := Advertise(e.Net.Host(n.Host)), n.Ports["listen"]
		if err := e.UpdateChannel(ctx, ch, "add endpoint of "+n.ID, signers, func(tx *configtx.ConfigTx) error {
			oo := tx.Orderer().Organization(n.Org)
			if oo == nil {
				return fmt.Errorf("orderer org %s not in channel %s", n.Org, ch.Name)
			}
			return oo.SetEndpoint(configtx.Address{Host: hostAddr, Port: port})
		}); err != nil {
			return err
		}
		if !e.Opt.DryRun {
			cnt, err := e.consenterCount(ctx, ch.Name)
			if err == nil {
				e.Printf("%s: %s\n", ch.Name, bft.Summarize(cnt))
			}
		}
	}
	return nil
}

// OrdererAdd adds one orderer to an orderer org on a host, then makes it a consenter on every
// channel of the org, one channel at a time.
func (e *Engine) OrdererAdd(ctx context.Context, org, hostName string) (string, error) {
	if org == "" {
		var local []string
		for _, o := range e.Net.OrdererOrgs {
			if !o.External {
				local = append(local, o.Name)
			}
		}
		if len(local) != 1 {
			return "", fmt.Errorf("several orderer orgs are managed here (%v); choose one with --org", local)
		}
		org = local[0]
	}
	o := e.Net.OrdererOrg(org)
	if o == nil || o.External {
		return "", fmt.Errorf("%q is not an orderer org managed here", org)
	}
	if err := e.checkHostFlag(hostName); err != nil {
		return "", err
	}
	if hostName == "" {
		hostName = spec.Auto
	}
	name := e.nextName(org, "orderer")
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddOrderer(org, spec.Node{Name: name, Host: hostName}) }); err != nil {
		return "", err
	}
	if err := e.Resolve(); err != nil { // includes placement safety for the new consenter set
		return "", err
	}
	id := state.NodeID(org, name)
	n := e.St.Nodes[id]
	if err := e.Step("node:"+id+":enroll", "enroll "+id+" on "+n.Host+" (key generated on host)", func() error {
		return e.EnrollNode(ctx, n)
	}); err != nil {
		return "", err
	}
	if err := e.ApplyHost(ctx, n.Host, id); err != nil {
		return "", err
	}
	if err := e.joinConsenter(ctx, n); err != nil {
		return "", err
	}
	e.Printf("Added orderer %s on host %s.\n", id, n.Host)
	return id, e.Save()
}

// OrdererRemove removes a consenter from every channel (endpoint first, then the consenter),
// then stops the node. Refused if any channel would drop below 4 consenters.
func (e *Engine) OrdererRemove(ctx context.Context, id string, purge bool) error {
	return e.ordererRemove(ctx, id, purge, false)
}

func (e *Engine) ordererRemove(ctx context.Context, id string, purge, orgRemoval bool) error {
	n := e.St.Nodes[id]
	if n == nil || n.Kind != state.KindOrderer || n.Status == "removed" {
		return fmt.Errorf("orderer %s not found (use org/name, e.g. OrdererOrg/orderer2)", id)
	}
	last := true
	for _, o := range e.St.SortedNodes(state.KindOrderer) {
		if o.Org == n.Org && o.ID != id {
			last = false
		}
	}
	if last && !orgRemoval {
		return fmt.Errorf("%s is the last orderer of %s; Fabric requires every orderer org to keep an endpoint. Use `fabricctl org remove %s`", id, n.Org, n.Org)
	}
	chans := e.ordererChannels(n.Org)
	for _, ch := range chans {
		if !contains(e.St.Channels[ch.Name].Orderers, id) {
			continue
		}
		cnt, err := e.consenterCount(ctx, ch.Name)
		if err != nil {
			return err
		}
		if err := bft.CheckRemove(cnt); err != nil {
			return fmt.Errorf("channel %s: %w", ch.Name, err)
		}
	}
	var rest []*state.Node
	for _, o := range e.St.SortedNodes(state.KindOrderer) {
		if o.ID != id {
			rest = append(rest, o)
		}
	}
	if err := e.CheckPlacement(rest); err != nil {
		return err
	}
	if err := e.Confirm(fmt.Sprintf("Remove orderer %s (consenter ID %d) from %d channel(s)?", id, n.ConsenterID, len(chans))); err != nil {
		return err
	}
	for _, ch := range chans {
		cs := e.St.Channels[ch.Name]
		if !contains(cs.Orderers, id) {
			continue
		}
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		if !e.Opt.DryRun {
			if _, err := e.SettleConsensus(ctx, ch.Name, 2*time.Minute); err != nil {
				return err
			}
		}
		hostAddr, port := Advertise(e.Net.Host(n.Host)), n.Ports["listen"]
		// The last orderer of an org keeps its endpoint until the org itself is removed.
		if !last {
			if err := e.UpdateChannel(ctx, ch, "remove endpoint of "+id, signers, func(tx *configtx.ConfigTx) error {
				oo := tx.Orderer().Organization(n.Org)
				if oo == nil {
					return nil
				}
				return oo.RemoveEndpoint(configtx.Address{Host: hostAddr, Port: port})
			}); err != nil {
				return err
			}
		}
		// Stop treating the node as part of the channel before evicting it, so submissions and
		// commit waits go to the remaining consenters.
		if !e.Opt.DryRun {
			cs.Orderers = without(cs.Orderers, []string{id})
			if err := e.Save(); err != nil {
				return err
			}
		}
		if err := e.UpdateChannel(ctx, ch, fmt.Sprintf("remove consenter %s (ID %d)", id, n.ConsenterID), signers,
			verifyBFT(func(tx *configtx.ConfigTx) error { return bftconfig.RemoveConsenter(tx, n.ConsenterID) })); err != nil {
			return err
		}
		if err := e.Always("remove channel "+ch.Name+" from "+id, func() error {
			c, err := e.OSN(n)
			if err != nil {
				return err
			}
			cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			if err := c.Remove(cctx, ch.Name); err != nil {
				e.Log.Warn("could not remove channel from evicted orderer (it is no longer a consenter)", "node", id, "err", err)
			}
			return nil
		}); err != nil {
			return err
		}
		if !e.Opt.DryRun {
			if cnt, err := e.consenterCount(ctx, ch.Name); err == nil {
				e.Printf("%s: %s\n", ch.Name, bft.Summarize(cnt))
			}
		}
	}
	if err := e.RemoveNodes(ctx, []string{id}, purge); err != nil {
		return err
	}
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.RemoveOrderer(n.Org, n.Name) }); err != nil {
		return err
	}
	e.Printf("Removed orderer %s.\n", id)
	return e.Save()
}

// OrdererOrgAdd creates a new orderer org (its own CAs and admin), adds it to the channels'
// orderer group, then adds its orderers as consenters one at a time.
func (e *Engine) OrdererOrgAdd(ctx context.Context, name string, count int, hostName string, channels []string) error {
	resuming, err := e.beginOrgAdd(name)
	if err != nil {
		return err
	}
	if count < 1 {
		return fmt.Errorf("--orderers must be at least 1")
	}
	if err := e.checkHostFlag(hostName); err != nil {
		return err
	}
	if len(channels) == 0 {
		for _, ch := range e.Net.Channels {
			channels = append(channels, ch.Name)
		}
	}
	caHost := hostName
	if caHost == "" || caHost == spec.Auto {
		caHost = e.Net.Hosts[0].Name
		least := -1
		for _, h := range e.Net.Hosts {
			if c := len(e.HostNodes(h.Name)); least < 0 || c < least {
				caHost, least = h.Name, c
			}
		}
	}
	oo := spec.OrdererOrg{Name: name, CA: spec.CA{Host: caHost}}
	for i := 1; i <= count; i++ {
		h := hostName
		if h == "" {
			h = spec.Auto
		}
		oo.Orderers.Nodes = append(oo.Orderers.Nodes, spec.Node{Name: fmt.Sprintf("orderer%d", i), Host: h})
	}
	if resuming {
		oo, channels = *e.Net.OrdererOrg(name), nil
		for _, ch := range e.orgChannels(name) {
			channels = append(channels, ch.Name)
		}
	} else if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddOrdererOrg(oo, channels) }); err != nil {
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
	// Fabric 3.1 rejects orderer orgs with no endpoints, so a NEW org enters the channel with
	// the endpoints of all its (not yet consenting) orderers. Clients and peers fall back to
	// other endpoints until each node has joined and caught up.
	def.OrdererEndpoints = nil
	for _, nd := range oo.Orderers.Nodes {
		if n := e.St.Nodes[state.NodeID(name, nd.Name)]; n != nil {
			def.OrdererEndpoints = append(def.OrdererEndpoints, e.Endpoint(n, "listen"))
		}
	}
	for _, chName := range channels {
		ch := e.Net.Channel(chName)
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		signers = withoutMSP(signers, def.MSPID)
		if err := e.UpdateChannel(ctx, ch, "add orderer org "+name, signers, func(tx *configtx.ConfigTx) error {
			org, err := def.Organization(false)
			if err != nil {
				return err
			}
			return tx.Orderer().SetOrganization(org)
		}); err != nil {
			return err
		}
	}
	for _, nd := range oo.Orderers.Nodes {
		id := state.NodeID(name, nd.Name)
		n := e.St.Nodes[id]
		if err := e.Step("node:"+id+":enroll", "enroll "+id+" on "+n.Host+" (key generated on host)", func() error {
			return e.EnrollNode(ctx, n)
		}); err != nil {
			return err
		}
		if err := e.ApplyHost(ctx, n.Host, id); err != nil {
			return err
		}
		if err := e.joinConsenter(ctx, n); err != nil {
			return err
		}
	}
	e.St.Forget("orgadd:" + name)
	e.Printf("Added orderer org %s with %d orderer(s).\n", name, len(oo.Orderers.Nodes))
	return e.Save()
}

// OrdererOrgRemove removes all orderers of an orderer org (one at a time, each refused if it
// would break the BFT minimum), then the org itself from every channel.
func (e *Engine) OrdererOrgRemove(ctx context.Context, name string, purge bool) error {
	o := e.Net.OrdererOrg(name)
	if o == nil {
		return fmt.Errorf("orderer org %q not found", name)
	}
	if len(e.Net.OrdererOrgs) == 1 {
		return fmt.Errorf("%s is the only orderer org", name)
	}
	if err := e.Confirm(fmt.Sprintf("Remove orderer org %s and all %d of its orderers?", name, len(o.Orderers.Nodes))); err != nil {
		return err
	}
	yes := e.Opt.Yes
	e.Opt.Yes = true // confirmed once for the whole org
	defer func() { e.Opt.Yes = yes }()
	for _, n := range e.St.SortedNodes(state.KindOrderer) {
		if n.Org == name {
			if err := e.ordererRemove(ctx, n.ID, purge, true); err != nil {
				return err
			}
		}
	}
	for _, ch := range e.orgChannels(name) {
		if cs := e.St.Channels[ch.Name]; cs == nil || !cs.Created {
			continue
		}
		signers, err := e.ChannelSigners(ch)
		if err != nil {
			return err
		}
		if err := e.UpdateChannel(ctx, ch, "remove orderer org "+name, signers, func(tx *configtx.ConfigTx) error {
			tx.Orderer().RemoveOrganization(name)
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
	if purge && !e.Opt.DryRun {
		_ = os.RemoveAll(e.orgDir(name))
		_ = os.RemoveAll(e.Store.Path("secrets", name))
	}
	e.St.Forget("org:" + name + ":")
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.RemoveOrdererOrg(name) }); err != nil {
		return err
	}
	e.Printf("Removed orderer org %s.\n", name)
	return e.Save()
}

// smartBFTOptions converts the spec's SmartBFT settings into channel config options,
// keeping fields the spec does not manage (e.g. decisions per leader) from current.
func (e *Engine) smartBFTOptions(current *smartbft.Options) *smartbft.Options {
	s := e.Net.Consensus.SmartBFT
	o := proto.Clone(current).(*smartbft.Options)
	o.RequestBatchMaxCount = s.RequestBatchMaxCount
	o.RequestBatchMaxBytes = uint64(s.RequestBatchMaxBytes)
	o.RequestBatchMaxInterval = s.RequestBatchMaxInterval.String()
	o.IncomingMessageBufferSize = s.IncomingMessageBufferSize
	o.RequestPoolSize = s.RequestPoolSize
	o.RequestForwardTimeout = s.RequestForwardTimeout.String()
	o.RequestComplainTimeout = s.RequestComplainTimeout.String()
	o.RequestAutoRemoveTimeout = s.RequestAutoRemoveTimeout.String()
	o.ViewChangeResendInterval = s.ViewChangeResendInterval.String()
	o.ViewChangeTimeout = s.ViewChangeTimeout.String()
	o.LeaderHeartbeatTimeout = s.LeaderHeartbeatTimeout.String()
	o.LeaderHeartbeatCount = s.LeaderHeartbeatCount
	o.CollectTimeout = s.CollectTimeout.String()
	o.RequestMaxBytes = uint64(s.RequestMaxBytes)
	o.SyncOnStart = s.SyncOnStart != nil && *s.SyncOnStart
	o.SpeedUpViewChange = s.SpeedUpViewChange
	o.LeaderRotation = smartbft.Options_ROTATION_OFF
	return o
}

// UpdateConsensusOptions applies the SmartBFT options from network.yaml to an existing
// channel (WAN timeout tuning, syncOnStart). A dedicated config update: no consenter or
// org changes are mixed in.
func (e *Engine) UpdateConsensusOptions(ctx context.Context, ch *spec.Channel) error {
	signers, err := e.ChannelSigners(ch)
	if err != nil {
		return err
	}
	if !e.Opt.DryRun {
		if _, err := e.SettleConsensus(ctx, ch.Name, 2*time.Minute); err != nil {
			return err
		}
	}
	return e.UpdateChannel(ctx, ch, "apply SmartBFT options from network.yaml", signers,
		verifyBFT(func(tx *configtx.ConfigTx) error {
			cur, err := bftconfig.Options(tx.UpdatedConfig())
			if err != nil {
				return err
			}
			return bftconfig.SetOptions(tx, e.smartBFTOptions(cur))
		}))
}
