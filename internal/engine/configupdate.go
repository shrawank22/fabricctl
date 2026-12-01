package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/configupdate"
	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/fabric/osn"
	"github.com/your-org/fabricctl/internal/fabric/peer"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// liveOSN returns a participation client for the first reachable orderer of a channel.
func (e *Engine) liveOSN(ctx context.Context, ch string) (*osn.Client, *state.Node, error) {
	cs := e.St.Channels[ch]
	if cs == nil {
		return nil, nil, fmt.Errorf("channel %s has not been created", ch)
	}
	var lastErr error
	for _, id := range cs.Orderers {
		n := e.St.Nodes[id]
		if n == nil || n.Status == "removed" {
			continue
		}
		c, err := e.OSN(n)
		if err != nil {
			lastErr = err
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, err = c.Info(cctx, ch)
		cancel()
		if err == nil {
			return c, n, nil
		}
		lastErr = err
	}
	return nil, nil, fmt.Errorf("no orderer of channel %s reachable: %w", ch, lastErr)
}

// FetchConfig returns the latest channel config and, when fetched through a local orderer's
// admin API, the orderer's height (0 otherwise). Operators without orderer admin rights
// fetch through the orderers' deliver service with the peer CLI.
func (e *Engine) FetchConfig(ctx context.Context, ch string) (*cb.Config, uint64, error) {
	if c, _, err := e.liveOSN(ctx, ch); err == nil {
		info, err := c.Info(ctx, ch)
		if err != nil {
			return nil, 0, err
		}
		b, err := c.FetchBlock(ctx, ch, "config")
		if err != nil {
			return nil, 0, err
		}
		cfg, err := channelcfg.ConfigFromBlock(b)
		return cfg, info.Height, err
	}
	b, err := e.fetchBlockViaPeerCLI(ctx, ch, "config")
	if err != nil {
		return nil, 0, err
	}
	cfg, err := channelcfg.ConfigFromBlock(b)
	return cfg, 0, err
}

// clientTarget returns a peer-CLI identity for channel reads/broadcasts: a local admin of an
// org that is a member of the channel.
func (e *Engine) clientTarget(ch *spec.Channel) (peer.Target, error) {
	for _, org := range append(append([]string{}, ch.PeerOrgs...), ch.OrdererOrgs...) {
		if e.IsExternal(org) {
			continue
		}
		if _, err := os.Stat(e.adminDir(org)); err != nil {
			continue
		}
		msp, _ := e.MSPID(org)
		return peer.Target{MSPID: msp, AdminMSP: filepath.Join(e.adminDir(org), "msp"), TLSRoot: e.caRootFile(org, "tlsca")}, nil
	}
	return peer.Target{}, fmt.Errorf("no local admin of a member of channel %s", ch.Name)
}

func (e *Engine) fetchBlockViaPeerCLI(ctx context.Context, chName, which string) (*cb.Block, error) {
	ch := e.Net.Channel(chName)
	if ch == nil {
		return nil, fmt.Errorf("channel %q is not in network.yaml", chName)
	}
	t, err := e.Tools(ctx)
	if err != nil {
		return nil, err
	}
	tgt, err := e.clientTarget(ch)
	if err != nil {
		return nil, err
	}
	ord, err := e.OrdererTarget(ch)
	if err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(e.Store.Dir, "fetch-*.block")
	if err != nil {
		return nil, err
	}
	_ = tmp.Close()
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := (peer.CLI{T: t}).FetchBlock(ctx, tgt, ord, chName, which, tmp.Name()); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(tmp.Name())
	if err != nil {
		return nil, err
	}
	b := &cb.Block{}
	return b, proto.Unmarshal(raw, b)
}

// FetchBlockFile writes a block (number or newest|oldest|config) of a channel to a file.
func (e *Engine) FetchBlockFile(ctx context.Context, ch, id, path string) error {
	var b *cb.Block
	if c, _, err := e.liveOSN(ctx, ch); err == nil {
		if b, err = c.FetchBlock(ctx, ch, id); err != nil {
			return err
		}
	} else if b, err = e.fetchBlockViaPeerCLI(ctx, ch, id); err != nil {
		return err
	}
	data, err := proto.Marshal(b)
	if err != nil {
		return err
	}
	return pki.WriteFile(path, data, 0o600)
}

// ChannelSigners returns the admin identities held locally for orgs of a channel. Single
// operators hold all of them; in multi-party mode only the operator's own org(s).
func (e *Engine) ChannelSigners(ch *spec.Channel) ([]*pki.SigningIdentity, error) {
	var ids []*pki.SigningIdentity
	for _, org := range append(append([]string{}, ch.PeerOrgs...), ch.OrdererOrgs...) {
		if e.IsExternal(org) {
			continue
		}
		if _, err := os.Stat(e.adminDir(org)); err != nil {
			continue
		}
		id, err := e.AdminIdentity(org)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no local admin identities for channel %s", ch.Name)
	}
	return ids, nil
}

// PendingError means a config update needs signatures from other orgs. The bundle file must
// be signed by them (`fabricctl configupdate sign`) and submitted; then re-run the command.
type PendingError struct {
	Channel, Description, Bundle string
	Missing                      []string // unsatisfied policy paths
	Candidates                   []string // MSPs whose admins could sign
}

func (p *PendingError) Error() string {
	return fmt.Sprintf("config update on %s (%s) needs more signatures.\n"+
		"  bundle:            %s\n"+
		"  unsatisfied:       %s\n"+
		"  can be signed by:  %s\n"+
		"Send the bundle to those orgs: each runs `fabricctl configupdate sign <bundle>`, then anyone runs\n"+
		"`fabricctl configupdate submit <bundle>`. Afterwards re-run this command to continue.",
		p.Channel, p.Description, p.Bundle, strings.Join(p.Missing, ", "), strings.Join(p.Candidates, ", "))
}

func (e *Engine) bundlePath(ch, id string) string { return e.Store.Path("updates", ch+"-"+id+".json") }

// UpdateChannel fetches the current config, applies modify and, if anything changed, signs
// with the local admins. If the channel's policies are then satisfied the update is
// submitted and the call waits for it to be committed; otherwise a bundle is written for the
// other orgs and a *PendingError returned. Already-applied updates are a no-op, so commands
// can simply be re-run after a bundle has been submitted.
func (e *Engine) UpdateChannel(ctx context.Context, ch *spec.Channel, desc string, signers []*pki.SigningIdentity, modify func(tx *configtx.ConfigTx) error) error {
	return e.Always(fmt.Sprintf("config update on %s: %s", ch.Name, desc), func() error {
		cfg, height, err := e.FetchConfig(ctx, ch.Name)
		if err != nil {
			return err
		}
		e.pruneStaleBundles(ch.Name, cfg.Sequence)
		tx := configtx.New(cfg)
		if err := modify(&tx); err != nil {
			return err
		}
		upd, err := channelcfg.ComputeUpdate(&tx, ch.Name)
		if errors.Is(err, channelcfg.ErrNoChange) {
			e.Log.Info("config already up to date", "channel", ch.Name, "change", desc)
			return nil
		}
		if err != nil {
			return err
		}
		creator := ""
		if len(signers) > 0 {
			creator = signers[0].MSPID
		}
		b := configupdate.New(ch.Name, desc, creator, cfg.Sequence, upd)
		path := e.bundlePath(ch.Name, b.ID)
		if prev, err := configupdate.Load(path); err == nil {
			b = prev // keep signatures collected so far
		}
		for _, id := range signers {
			if err := b.Sign(id); err != nil {
				return err
			}
		}
		if err := e.submitOrPark(ctx, ch, b, cfg, height, path); err != nil || height == 0 {
			return err
		}
		return e.waitPeersHeight(ctx, ch.Name, height+1, channelcfg.ApplicationOrgs(tx.UpdatedConfig()))
	})
}

// pruneStaleBundles deletes local bundles created against an older config: they were applied
// (possibly submitted by another operator) or can no longer apply.
func (e *Engine) pruneStaleBundles(ch string, seq uint64) {
	files, _ := filepath.Glob(e.Store.Path("updates", ch+"-*.json"))
	for _, f := range files {
		if b, err := configupdate.Load(f); err == nil && b.BaseSequence != seq {
			e.Log.Info("removing stale bundle (config has moved on)", "bundle", f, "description", b.Description)
			_ = os.Remove(f)
		}
	}
}

// submitOrPark submits a bundle whose policies are satisfied, or saves it and returns a
// *PendingError.
func (e *Engine) submitOrPark(ctx context.Context, ch *spec.Channel, b *configupdate.Bundle, cfg *cb.Config, height uint64, path string) error {
	cu, err := b.ConfigUpdate()
	if err != nil {
		return err
	}
	missing, err := channelcfg.Missing(cfg, cu, b.Signers())
	if err != nil {
		return err
	}
	if len(missing) > 0 || e.Opt.ExportUpdates {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := b.Save(path); err != nil {
			return err
		}
		set := map[string]bool{}
		for _, p := range channelcfg.RequiredPolicies(cfg, cu) {
			for _, m := range channelcfg.AdminMSPsOf(cfg, p) {
				if !b.HasSigned(m) {
					set[m] = true
				}
			}
		}
		cands := make([]string, 0, len(set))
		for m := range set {
			cands = append(cands, m)
		}
		sort.Strings(cands)
		return &PendingError{Channel: ch.Name, Description: b.Description, Bundle: path, Missing: missing, Candidates: cands}
	}
	if err := e.submit(ctx, ch, b, cfg.Sequence); err != nil {
		return err
	}
	_ = os.Remove(path)
	if height > 0 {
		return e.WaitChannelHeight(ctx, ch.Name, height+1)
	}
	return nil
}

// submit sends a fully signed bundle: through a local orderer's admin API when available,
// otherwise broadcast with the peer CLI. It waits until the channel config sequence moves.
func (e *Engine) submit(ctx context.Context, ch *spec.Channel, b *configupdate.Bundle, baseSeq uint64) error {
	submitter, err := e.ChannelSigners(ch)
	if err != nil {
		return err
	}
	env, err := channelcfg.Envelope(b.Update, b.ConfigSignatures(), submitter[0])
	if err != nil {
		return err
	}
	if c, _, err := e.liveOSN(ctx, ch.Name); err == nil {
		if err := c.Update(ctx, env); err != nil {
			return err
		}
	} else {
		t, err := e.Tools(ctx)
		if err != nil {
			return err
		}
		tgt, err := e.clientTarget(ch)
		if err != nil {
			return err
		}
		ord, err := e.OrdererTarget(ch)
		if err != nil {
			return err
		}
		raw, err := proto.Marshal(env)
		if err != nil {
			return err
		}
		f := e.Store.Path("updates", "submit-"+b.ID+".pb")
		if err := pki.WriteFile(f, raw, 0o600); err != nil {
			return err
		}
		defer func() { _ = os.Remove(f) }()
		if err := (peer.CLI{T: t}).SubmitUpdate(ctx, tgt, ord, ch.Name, f); err != nil {
			return err
		}
	}
	return withRetry(ctx, 60, 2*time.Second, func() error {
		cfg, _, err := e.FetchConfig(ctx, ch.Name)
		if err != nil {
			return err
		}
		if cfg.Sequence <= baseSeq {
			return fmt.Errorf("config sequence still %d", cfg.Sequence)
		}
		return nil
	})
}

// WaitChannelHeight waits until every live orderer of the channel reaches height.
func (e *Engine) WaitChannelHeight(ctx context.Context, ch string, height uint64) error {
	for _, id := range e.St.Channels[ch].Orderers {
		n := e.St.Nodes[id]
		if n == nil || n.Status != "running" {
			continue
		}
		if err := e.WaitOrdererHeight(ctx, n, ch, height, 2*time.Minute); err != nil {
			return err
		}
	}
	return nil
}

// waitPeersHeight waits until the running local peers of the given orgs reach height, so a
// command run right after a config update (e.g. a revocation) sees it applied. Peers of orgs
// that are no longer members cannot receive the block and are not waited for.
func (e *Engine) waitPeersHeight(ctx context.Context, ch string, height uint64, orgs []string) error {
	var cli *peer.CLI
	for _, id := range e.St.Channels[ch].Peers {
		n := e.St.Nodes[id]
		if n == nil || n.Status != "running" || !contains(orgs, n.Org) {
			continue
		}
		if cli == nil {
			t, err := e.Tools(ctx)
			if err != nil {
				return err
			}
			cli = &peer.CLI{T: t}
		}
		tgt := e.PeerTarget(n)
		if err := withRetry(ctx, 120, time.Second, func() error {
			h, err := cli.Height(ctx, tgt, ch)
			if err == nil && h < height {
				err = fmt.Errorf("%s at height %d < %d", id, h, height)
			}
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// LocalOrgDefinition builds the public definition of an org managed by this operator.
func (e *Engine) LocalOrgDefinition(org string) (channelcfg.OrgDefinition, error) {
	msp, err := e.MSPID(org)
	if err != nil {
		return channelcfg.OrgDefinition{}, err
	}
	ca, err := os.ReadFile(e.caRootFile(org, "ca"))
	if err != nil {
		return channelcfg.OrgDefinition{}, err
	}
	tlsca, err := os.ReadFile(e.caRootFile(org, "tlsca"))
	if err != nil {
		return channelcfg.OrgDefinition{}, err
	}
	d := channelcfg.OrgDefinition{Name: org, MSPID: msp, RootCerts: []string{string(ca)}, TLSRootCerts: []string{string(tlsca)}}
	if po := e.Net.PeerOrg(org); po != nil {
		for _, p := range po.Peers {
			if n := e.St.Nodes[state.NodeID(org, p.Name)]; p.Anchor && n != nil {
				d.AnchorPeers = append(d.AnchorPeers, e.Endpoint(n, "listen"))
			}
		}
	} else {
		for _, n := range e.St.SortedNodes(state.KindOrderer) {
			if n.Org == org {
				d.OrdererEndpoints = append(d.OrdererEndpoints, e.Endpoint(n, "listen"))
			}
		}
	}
	return d, nil
}
