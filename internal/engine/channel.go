package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/bftconfig"
	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/fabric/osn"
	"github.com/your-org/fabricctl/internal/fabric/peer"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// ChannelOrderers returns the consenters of a channel (orderers of its orderer orgs).
func (e *Engine) ChannelOrderers(ch *spec.Channel) []*state.Node {
	in := map[string]bool{}
	for _, o := range ch.OrdererOrgs {
		in[o] = true
	}
	var out []*state.Node
	for _, n := range e.St.SortedNodes(state.KindOrderer) {
		if in[n.Org] {
			out = append(out, n)
		}
	}
	return out
}

// ChannelPeers returns the peers of a channel's peer orgs.
func (e *Engine) ChannelPeers(ch *spec.Channel) []*state.Node {
	in := map[string]bool{}
	for _, o := range ch.PeerOrgs {
		in[o] = true
	}
	var out []*state.Node
	for _, n := range e.St.SortedNodes(state.KindPeer) {
		if in[n.Org] {
			out = append(out, n)
		}
	}
	return out
}

// OSN returns a channel participation client for an orderer, authenticated as its org admin.
func (e *Engine) OSN(n *state.Node) (*osn.Client, error) {
	ca, err := os.ReadFile(e.caRootFile(n.Org, "tlsca"))
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(e.adminDir(n.Org), "tls")
	crt, err := os.ReadFile(filepath.Join(dir, "client.crt"))
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(filepath.Join(dir, "client.key"))
	if err != nil {
		return nil, err
	}
	return osn.New(e.AdminEndpoint(n, "admin"), osn.TLSMaterial{CACert: ca, ClientCert: crt, ClientKey: key})
}

// PeerTarget returns a peer CLI target acting as the peer's org admin.
func (e *Engine) PeerTarget(n *state.Node) peer.Target {
	msp, _ := e.MSPID(n.Org)
	return peer.Target{
		MSPID: msp, AdminMSP: filepath.Join(e.adminDir(n.Org), "msp"),
		Address: e.AdminEndpoint(n, "listen"), TLSRoot: e.caRootFile(n.Org, "tlsca"),
	}
}

// OrdererTarget picks the first reachable orderer of the channel for transaction submission,
// so admin operations keep working while up to f orderers are down.
func (e *Engine) OrdererTarget(ch *spec.Channel) (peer.Orderer, error) {
	ords := e.ChannelOrderers(ch)
	var cands []peer.Orderer
	joined := map[string]bool{}
	if cs := e.St.Channels[ch.Name]; cs != nil {
		for _, id := range cs.Orderers {
			joined[id] = true
		}
	}
	for _, n := range ords {
		// A local orderer that has not joined this channel would answer NOT_FOUND.
		if !joined[n.ID] {
			continue
		}
		cands = append(cands, peer.Orderer{Address: e.AdminEndpoint(n, "listen"), TLSRoot: e.caRootFile(n.Org, "tlsca")})
	}
	// Orderers operated by other parties, from their imported definitions.
	for _, org := range ch.OrdererOrgs {
		if !e.IsExternal(org) {
			continue
		}
		d, err := e.Definition(org)
		if err != nil {
			continue
		}
		for _, ep := range d.OrdererEndpoints {
			cands = append(cands, peer.Orderer{Address: adminDial(ep), TLSRoot: e.caRootFile(org, "tlsca")})
		}
	}
	for _, o := range cands {
		if c, err := net.DialTimeout("tcp", o.Address, 2*time.Second); err == nil {
			_ = c.Close()
			return o, nil
		}
	}
	return peer.Orderer{}, fmt.Errorf("no orderer of channel %s is reachable", ch.Name)
}

func (e *Engine) genesisFile(ch string) string {
	return filepath.Join(e.channelDir(ch), "genesis.block")
}

// GenerateGenesis renders configtx.yaml for a channel and runs the pinned configtxgen.
func (e *Engine) GenerateGenesis(ctx context.Context, ch *spec.Channel) error {
	type consenter struct {
		ID                       uint32
		Host                     string
		Port                     int
		MSPID, Identity, TLSCert string
	}
	type anchor struct {
		Host string
		Port int
	}
	type org struct {
		Name, MSPID, MSPDir string
		Endpoints           []string
		AnchorPeers         []anchor
	}
	var ordOrgs, peerOrgs []org
	var consenters []consenter
	nextExternalID := e.St.NextConsenterID
	for _, name := range ch.OrdererOrgs {
		o := e.Net.OrdererOrg(name)
		og := org{Name: o.Name, MSPID: o.MSPID, MSPDir: e.orgMSPDir(o.Name)}
		if o.External {
			// Another party's orderers: consenter IDs are assigned by the channel creator
			// after the local ones, so they never collide.
			d, err := e.Definition(name)
			if err != nil {
				return err
			}
			if err := e.MaterializeExternal(name); err != nil {
				return err
			}
			og.Endpoints = d.OrdererEndpoints
			for i, c := range d.Consenters {
				base := filepath.Join(e.orgDir(name), "consenters", fmt.Sprint(i))
				consenters = append(consenters, consenter{ID: nextExternalID, Host: c.Host, Port: c.Port, MSPID: o.MSPID,
					Identity: filepath.Join(base, "signcert.pem"), TLSCert: filepath.Join(base, "tls.crt")})
				nextExternalID++
			}
			ordOrgs = append(ordOrgs, og)
			continue
		}
		for _, n := range e.ChannelOrderers(ch) {
			if n.Org != o.Name {
				continue
			}
			og.Endpoints = append(og.Endpoints, e.Endpoint(n, "listen"))
			hs := e.Net.Host(n.Host)
			pub := e.nodePublicDir(n.Org, n.Name)
			consenters = append(consenters, consenter{
				ID: n.ConsenterID, Host: Advertise(hs), Port: n.Ports["listen"], MSPID: o.MSPID,
				Identity: filepath.Join(pub, "signcert.pem"), TLSCert: filepath.Join(pub, "tls.crt"),
			})
		}
		ordOrgs = append(ordOrgs, og)
	}
	if !e.Opt.DryRun && nextExternalID != e.St.NextConsenterID {
		e.St.NextConsenterID = nextExternalID
	}
	if len(consenters) < spec.MinConsenters {
		return fmt.Errorf("channel %s: %d consenters, SmartBFT needs at least %d", ch.Name, len(consenters), spec.MinConsenters)
	}
	for _, name := range ch.PeerOrgs {
		o := e.Net.PeerOrg(name)
		og := org{Name: o.Name, MSPID: o.MSPID, MSPDir: e.orgMSPDir(o.Name)}
		if o.External {
			d, err := e.Definition(name)
			if err != nil {
				return err
			}
			if err := e.MaterializeExternal(name); err != nil {
				return err
			}
			for _, a := range d.AnchorPeers {
				i := strings.LastIndex(a, ":")
				port, _ := strconv.Atoi(a[i+1:])
				og.AnchorPeers = append(og.AnchorPeers, anchor{Host: a[:i], Port: port})
			}
			peerOrgs = append(peerOrgs, og)
			continue
		}
		for _, p := range o.Peers {
			n := e.St.Nodes[state.NodeID(o.Name, p.Name)]
			if p.Anchor && n != nil {
				og.AnchorPeers = append(og.AnchorPeers, anchor{Host: Advertise(e.Net.Host(n.Host)), Port: n.Ports["listen"]})
			}
		}
		peerOrgs = append(peerOrgs, og)
	}
	policies := ch.Policies
	if policies == nil {
		policies = map[string]string{}
	}
	out, err := nodespec.Execute("configtx/configtx.yaml.tmpl", map[string]any{
		"Channel": ch.Name, "OrdererOrgs": ordOrgs, "PeerOrgs": peerOrgs, "Consenters": consenters,
		"Capabilities": ch.Capabilities, "Policies": policies,
		"Batch": e.Net.Consensus.Batch, "SmartBFT": e.Net.Consensus.SmartBFT,
	})
	if err != nil {
		return err
	}
	dir := e.channelDir(ch.Name)
	if err := pki.WriteFile(filepath.Join(dir, "configtx.yaml"), out, 0o644); err != nil {
		return err
	}
	t, err := e.Tools(ctx)
	if err != nil {
		return err
	}
	_, err = t.Run(ctx, map[string]string{"FABRIC_CFG_PATH": dir}, nil, "configtxgen",
		"-configPath", dir, "-profile", "Channel", "-channelID", ch.Name, "-outputBlock", e.genesisFile(ch.Name))
	return err
}

// JoinOrderer joins one orderer to a channel and waits until it is active.
func (e *Engine) JoinOrderer(ctx context.Context, n *state.Node, channel string, block []byte, minHeight uint64) error {
	c, err := e.OSN(n)
	if err != nil {
		return err
	}
	if _, err := c.Join(ctx, block); err != nil && !errors.Is(err, osn.ErrAlreadyExists) {
		return err
	}
	return e.WaitOrdererHeight(ctx, n, channel, minHeight, 3*time.Minute)
}

// WaitOrdererHeight polls the participation API until the orderer reaches a height.
func (e *Engine) WaitOrdererHeight(ctx context.Context, n *state.Node, channel string, height uint64, timeout time.Duration) error {
	c, err := e.OSN(n)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	var last string
	for {
		info, err := c.Info(ctx, channel)
		if err == nil {
			last = fmt.Sprintf("status=%s relation=%s height=%d", info.Status, info.ConsensusRelation, info.Height)
			if info.Status == "active" && info.Height >= height {
				return nil
			}
		} else {
			last = err.Error()
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("orderer %s on channel %s did not reach height %d: %s", n.ID, channel, height, last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// JoinPeer joins a peer to a channel from a block and waits for it to have the block.
func (e *Engine) JoinPeer(ctx context.Context, n *state.Node, channel, blockFile string) error {
	t, err := e.Tools(ctx)
	if err != nil {
		return err
	}
	cli := peer.CLI{T: t}
	tgt := e.PeerTarget(n)
	joined, err := cli.JoinedChannels(ctx, tgt)
	if err != nil {
		return err
	}
	for _, c := range joined {
		if c == channel {
			return nil
		}
	}
	if err := withRetry(ctx, 5, 3*time.Second, func() error { return cli.Join(ctx, tgt, blockFile) }); err != nil {
		return err
	}
	return withRetry(ctx, 60, time.Second, func() error {
		h, err := cli.Height(ctx, tgt, channel)
		if err == nil && h < 1 {
			err = fmt.Errorf("height %d", h)
		}
		return err
	})
}

// CreateChannel creates a channel end-to-end: genesis block, orderers join, peers join.
func (e *Engine) CreateChannel(ctx context.Context, ch *spec.Channel) error {
	key := "channel:" + ch.Name
	if err := e.Step(key+":genesis", "generate genesis block for "+ch.Name, func() error { return e.GenerateGenesis(ctx, ch) }); err != nil {
		return err
	}
	for _, n := range e.ChannelOrderers(ch) {
		n := n
		if err := e.Step(key+":join:"+n.ID, "join "+n.ID+" to "+ch.Name, func() error {
			block, err := os.ReadFile(e.genesisFile(ch.Name))
			if err != nil {
				return err
			}
			return e.JoinOrderer(ctx, n, ch.Name, block, 1)
		}); err != nil {
			return err
		}
	}
	for _, n := range e.ChannelPeers(ch) {
		n := n
		if err := e.Step(key+":join:"+n.ID, "join "+n.ID+" to "+ch.Name, func() error {
			return e.JoinPeer(ctx, n, ch.Name, e.genesisFile(ch.Name))
		}); err != nil {
			return err
		}
	}
	if !e.Opt.DryRun {
		cs := e.St.Channels[ch.Name]
		if cs == nil {
			cs = &state.Channel{Name: ch.Name}
			e.St.Channels[ch.Name] = cs
		}
		cs.Created = true
		cs.Orderers, cs.Peers = nil, nil
		for _, n := range e.ChannelOrderers(ch) {
			cs.Orderers = append(cs.Orderers, n.ID)
		}
		for _, n := range e.ChannelPeers(ch) {
			cs.Peers = append(cs.Peers, n.ID)
		}
		return e.Save()
	}
	return nil
}

// waitCaughtUp waits until an orderer's height reaches the channel height as seen through the
// deliver service (works whoever operates the other orderers).
func (e *Engine) waitCaughtUp(ctx context.Context, n *state.Node, ch string) error {
	b, err := e.fetchBlockViaPeerCLI(ctx, ch, "newest")
	if err != nil {
		e.Log.Warn("could not determine channel height; skipping catch-up wait", "err", err)
		return nil
	}
	return e.WaitOrdererHeight(ctx, n, ch, b.Header.Number+1, 3*time.Minute)
}

// ChannelOwnedLocally reports whether every orderer org of the channel is operated here, in
// which case `up` may create it. Otherwise one designated party runs `channel create` and
// the others `channel join`, so no two parties ever produce conflicting genesis blocks.
func (e *Engine) ChannelOwnedLocally(ch *spec.Channel) bool {
	for _, o := range ch.OrdererOrgs {
		if e.IsExternal(o) {
			return false
		}
	}
	return true
}

// JoinChannel joins this operator's orderers and peers to a channel created by someone else.
// blockFile is the genesis block (as distributed by the creator); if empty, block 0 is
// fetched from the orderers, which requires this operator's org to already be a member.
func (e *Engine) JoinChannel(ctx context.Context, ch *spec.Channel, blockFile string) error {
	for _, o := range ch.OrdererOrgs {
		if e.IsExternal(o) {
			if err := e.MaterializeExternal(o); err != nil {
				return err
			}
		}
	}
	for _, o := range ch.PeerOrgs {
		if e.IsExternal(o) {
			if err := e.MaterializeExternal(o); err != nil {
				return err
			}
		}
	}
	cs := e.St.Channels[ch.Name]
	if cs == nil {
		cs = &state.Channel{Name: ch.Name}
		if !e.Opt.DryRun {
			e.St.Channels[ch.Name] = cs
		}
	}
	genesis := filepath.Join(e.channelDir(ch.Name), "block0.block")
	if err := e.Step("channel:"+ch.Name+":block0", "obtain the genesis block of "+ch.Name, func() error {
		if blockFile != "" {
			data, err := os.ReadFile(blockFile)
			if err != nil {
				return err
			}
			return pki.WriteFile(genesis, data, 0o600)
		}
		return e.FetchBlockFile(ctx, ch.Name, "oldest", genesis)
	}); err != nil {
		return err
	}
	var cfg *cb.Config
	if !e.Opt.DryRun {
		raw, err := os.ReadFile(genesis)
		if err != nil {
			return err
		}
		b := &cb.Block{}
		if err := proto.Unmarshal(raw, b); err != nil {
			return err
		}
		if b.Header.Number != 0 {
			return fmt.Errorf("%s is block %d; peers must join from the genesis block (block 0)", blockFile, b.Header.Number)
		}
		if cfg, err = channelcfg.ConfigFromBlock(b); err != nil {
			return err
		}
	}
	for _, n := range e.ChannelOrderers(ch) {
		if err := e.Step("channel:"+ch.Name+":join:"+n.ID, "join "+n.ID+" to "+ch.Name, func() error {
			// An orderer added after genesis is a consenter only in later config blocks: it
			// joins from the latest config block (the channel's own orderers onboard it).
			joinBlock, err := os.ReadFile(genesis)
			if err != nil {
				return err
			}
			joinCfg := cfg
			if blockFile == "" {
				latest := filepath.Join(e.channelDir(ch.Name), "config.block")
				if err := e.FetchBlockFile(ctx, ch.Name, "config", latest); err != nil {
					return err
				}
				if joinBlock, err = os.ReadFile(latest); err != nil {
					return err
				}
				b := &cb.Block{}
				if err := proto.Unmarshal(joinBlock, b); err != nil {
					return err
				}
				if joinCfg, err = channelcfg.ConfigFromBlock(b); err != nil {
					return err
				}
			}
			cons, err := bftconfig.Consenters(joinCfg)
			if err != nil {
				return err
			}
			mine, err := os.ReadFile(filepath.Join(e.nodePublicDir(n.Org, n.Name), "signcert.pem"))
			if err != nil {
				return err
			}
			found := false
			for _, c := range cons {
				if string(c.Identity) == string(mine) {
					n.ConsenterID, found = c.Id, true
				}
			}
			if !found {
				return fmt.Errorf("%s is not a consenter of %s yet; its addition must be proposed and signed first (`fabricctl org import` by a member)", n.ID, ch.Name)
			}
			if err := e.JoinOrderer(ctx, n, ch.Name, joinBlock, 1); err != nil {
				return err
			}
			// Then wait until it has caught up with the channel (a follower on an idle channel
			// may otherwise sit behind until the next transaction).
			return e.waitCaughtUp(ctx, n, ch.Name)
		}); err != nil {
			return err
		}
		if !e.Opt.DryRun && !contains(cs.Orderers, n.ID) {
			cs.Orderers = append(cs.Orderers, n.ID)
		}
	}
	for _, n := range e.ChannelPeers(ch) {
		if err := e.Step("channel:"+ch.Name+":join:"+n.ID, "join "+n.ID+" to "+ch.Name, func() error {
			return e.JoinPeer(ctx, n, ch.Name, genesis)
		}); err != nil {
			return err
		}
		if !e.Opt.DryRun && !contains(cs.Peers, n.ID) {
			cs.Peers = append(cs.Peers, n.ID)
		}
	}
	if !e.Opt.DryRun {
		cs.Created = true
		if err := e.Save(); err != nil {
			return err
		}
	}
	for i := range e.Net.Chaincodes {
		cc := &e.Net.Chaincodes[i]
		if contains(cc.Channels, ch.Name) {
			if err := e.DeployChaincode(ctx, cc); err != nil {
				return err
			}
		}
	}
	return nil
}
