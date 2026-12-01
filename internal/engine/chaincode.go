package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/fabric/peer"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// Chaincodes run as a service (ccaas): the peer's built-in ccaas builder connects to a
// chaincode container on the same host's compose network. Peers never need the Docker socket.
// The chaincode program must start a shim.ChaincodeServer on CHAINCODE_SERVER_ADDRESS with
// CHAINCODE_ID (see tests/fixtures/chaincode/kv for a minimal example).

func ccAlias(net, org, cc string) string { return spec.Lower(fmt.Sprintf("%s-%s-cc-%s", net, org, cc)) }

// ccNodeName is the state node name of a chaincode container for (cc, host) within an org.
func ccNodeName(cc, hostName string) string { return "cc-" + cc + "-" + hostName }

func (e *Engine) ccSpec(n *state.Node) (nodespec.NodeSpec, error) {
	return nodespec.NodeSpec{
		Service: e.Service(n.Org, n.Name), NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image: n.Meta["image"],
		Env: map[string]string{
			"CHAINCODE_SERVER_ADDRESS": fmt.Sprintf("0.0.0.0:%d", ctrCC),
			"CHAINCODE_ID":             n.Meta["packageID"],
		},
		NetworkAliases: []string{n.Meta["alias"]},
		Health:         nil, // a gRPC server without a health endpoint; readiness is proven by approve/commit
	}, nil
}

// sourceDigest hashes a chaincode source tree (paths + contents) to detect changes.
func sourceDigest(dir string) (string, error) {
	h := sha256.New()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	for _, f := range files {
		rel, _ := filepath.Rel(dir, f)
		data, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", rel, len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// tarGz builds a deterministic gzip'ed tar (fixed mtimes/owners), so identical inputs give an
// identical package and therefore an identical package ID on every run.
func tarGz(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.ModTime = time.Unix(0, 0)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o644, Size: int64(len(files[n])), ModTime: time.Unix(0, 0), Format: tar.FormatPAX}); err != nil {
			return nil, err
		}
		if _, err := tw.Write(files[n]); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ccPackage builds the ccaas package for one org and returns (bytes, packageID).
func (e *Engine) ccPackage(cc *spec.Chaincode, org, label string) ([]byte, string, error) {
	conn, _ := json.Marshal(map[string]any{
		"address":      fmt.Sprintf("%s:%d", ccAlias(e.Net.Name, org, cc.Name), ctrCC),
		"dial_timeout": "10s",
		"tls_required": false,
	})
	code := map[string][]byte{"connection.json": conn}
	// CouchDB index definitions travel inside the package (META-INF/statedb/couchdb/...).
	src := e.Net.Resolve(cc.Path)
	meta := filepath.Join(src, "META-INF")
	if st, err := os.Stat(meta); err == nil && st.IsDir() {
		// Read through os.Root so symlinks cannot escape the chaincode source tree.
		root, err := os.OpenRoot(src)
		if err != nil {
			return nil, "", err
		}
		defer func() { _ = root.Close() }()
		err = fs.WalkDir(root.FS(), "META-INF", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := root.ReadFile(p)
			code[p] = data
			return err
		})
		if err != nil {
			return nil, "", err
		}
	}
	codeTar, err := tarGz(code)
	if err != nil {
		return nil, "", err
	}
	md, _ := json.Marshal(map[string]string{"type": "ccaas", "label": label})
	pkg, err := tarGz(map[string][]byte{"metadata.json": md, "code.tar.gz": codeTar})
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(pkg)
	return pkg, label + ":" + hex.EncodeToString(sum[:]), nil
}

// DeployChaincode installs, runs, approves and commits a chaincode on every channel it lists.
// Re-running with unchanged source is a no-op; a source or version change bumps the sequence.
func (e *Engine) DeployChaincode(ctx context.Context, cc *spec.Chaincode) error {
	src := e.Net.Resolve(cc.Path)
	if _, err := os.Stat(filepath.Join(src, "Dockerfile")); err != nil {
		return fmt.Errorf("chaincode %s: %s must contain a Dockerfile (chaincode-as-a-service)", cc.Name, src)
	}
	digest, err := sourceDigest(src)
	if err != nil {
		return err
	}
	cs := e.St.Chaincodes[cc.Name]
	if cs == nil {
		cs = &state.Chaincode{Name: cc.Name, Packages: map[string]string{}}
	}
	prevSeq := cs.Sequence
	changed := cs.Digest != digest || cs.Version != cc.Version || cs.Policy != cc.EndorsementPolicy
	if changed {
		cs.Sequence++
		e.St.Forget("cc:" + cc.Name + ":")
	}
	cs.Version, cs.Digest, cs.Channels, cs.Policy = cc.Version, digest, cc.Channels, cc.EndorsementPolicy
	cs.Label = spec.Lower(cc.Name + "_" + cc.Version)
	if !e.Opt.DryRun {
		e.St.Chaincodes[cc.Name] = cs
		if err := e.Save(); err != nil {
			return err
		}
	}
	// An org that joins a channel later (or runs in multi-party mode) must approve the
	// definition already committed by the others, not start its own sequence.
	if !e.Opt.DryRun {
		// Only when this operator's record is behind the channel (it joined late, or another
		// org upgraded first) is the sequence aligned with the committed definition.
		if seq, ver := e.committedDefinition(ctx, cc); seq > prevSeq {
			if ver == cc.Version {
				cs.Sequence = seq // approve the definition the others committed
			} else {
				cs.Sequence = seq + 1 // propose an upgrade on top of it
			}
			if err := e.Save(); err != nil {
				return err
			}
		}
	}
	image := spec.Lower(fmt.Sprintf("fabricctl-cc/%s-%s:%s-%s", e.Net.Name, cc.Name, cc.Version, digest[:12]))
	key := fmt.Sprintf("cc:%s:%d:", cc.Name, cs.Sequence)

	t, err := e.Tools(ctx)
	if err != nil && !e.Opt.DryRun {
		return err
	}
	cli := peer.CLI{T: t}

	// Orgs and hosts involved across all channels of the chaincode.
	orgs := map[string]bool{}
	for _, chName := range cc.Channels {
		for _, o := range e.Net.Channel(chName).PeerOrgs {
			if p := e.Net.PeerOrg(o); p != nil && !p.External {
				orgs[o] = true
			}
		}
	}
	orgList := sortedKeys(orgs)

	built := map[string]bool{}
	for _, org := range orgList {
		org := org
		pkg, pkgID, err := e.ccPackage(cc, org, cs.Label)
		if err != nil {
			return err
		}
		pkgFile := e.Store.Path("chaincode", cc.Name, org+".tar.gz")
		if !e.Opt.DryRun {
			if err := pki.WriteFile(pkgFile, pkg, 0o600); err != nil {
				return err
			}
			cs.Packages[org] = pkgID
		}
		for _, p := range e.orgPeers(org) {
			p := p
			// Virtual hosts on one machine share a Docker daemon: build once per daemon.
			daemon := e.Net.Host(p.Host).PhysicalKey() + "|" + e.Net.Host(p.Host).Docker.Context
			if !built[daemon] {
				built[daemon] = true
				hostName := p.Host
				if err := e.Step(key+"build:"+hostName, fmt.Sprintf("build chaincode image %s on %s", image, hostName), func() error {
					_, err := e.Hosts[hostName].Docker(ctx, nil, "build", "-q", "-t", image, src)
					return err
				}); err != nil {
					return err
				}
			}
			if err := e.Step(key+"install:"+p.ID, "install "+cc.Name+" on "+p.ID, func() error {
				return cli.Install(ctx, e.PeerTarget(p), pkgFile, pkgID)
			}); err != nil {
				return err
			}
		}
		// One chaincode container per (org, host) that runs peers of the org.
		for _, hostName := range e.orgHosts(org) {
			name := ccNodeName(cc.Name, hostName)
			id := state.NodeID(org, name)
			hostName := hostName
			if err := e.Step(key+"run:"+id, "run chaincode container "+id, func() error {
				e.St.Nodes[id] = &state.Node{ID: id, Kind: state.KindCC, Org: org, Name: name, Host: hostName, Status: "planned",
					Meta: map[string]string{"image": image, "packageID": pkgID, "alias": ccAlias(e.Net.Name, org, cc.Name), "chaincode": cc.Name}}
				return e.ApplyHost(ctx, hostName, id)
			}); err != nil {
				return err
			}
		}
	}

	for _, chName := range cc.Channels {
		ch := e.Net.Channel(chName)
		ord, err := e.OrdererTarget(ch)
		if err != nil {
			return err
		}
		def := peer.Definition{
			Channel: chName, Name: cc.Name, Version: cc.Version, Sequence: cs.Sequence,
			SignaturePolicy: cc.EndorsementPolicy, ChannelConfigPolicy: cc.ChannelConfigPolicy,
			CollectionsConfig: e.Net.Resolve(cc.Collections), InitRequired: cc.InitRequired,
		}
		for _, org := range ch.PeerOrgs {
			if !orgs[org] {
				continue
			}
			peers := e.orgPeers(org)
			if len(peers) == 0 {
				continue
			}
			tgt := e.PeerTarget(peers[0])
			d := def
			d.PackageID = cs.Packages[org]
			if err := e.Step(key+"approve:"+chName+":"+org, fmt.Sprintf("approve %s seq %d on %s for %s", cc.Name, cs.Sequence, chName, org), func() error {
				ok, err := cli.Approved(ctx, tgt, d)
				if err != nil || ok {
					return err
				}
				return withRetry(ctx, 5, 3*time.Second, func() error { return cli.Approve(ctx, tgt, ord, d) })
			}); err != nil {
				return err
			}
		}
		endorsers := e.Endorsers(ch)
		if len(endorsers) == 0 {
			continue
		}
		local := endorsers[0]
		seq, _, err := cli.Committed(ctx, local, chName, cc.Name)
		if err != nil {
			return err
		}
		if seq >= cs.Sequence {
			continue
		}
		// Commit only once a majority of the channel's orgs approved; in multi-party mode the
		// other orgs approve on their own machines.
		ready, err := cli.CommitReadiness(ctx, local, def)
		if err != nil {
			return err
		}
		var waiting []string
		approved := 0
		for msp, ok := range ready {
			if ok {
				approved++
			} else {
				waiting = append(waiting, msp)
			}
		}
		if approved*2 <= len(ready) {
			sort.Strings(waiting)
			e.Printf("Chaincode %s sequence %d on %s is approved by %d of %d orgs; waiting for approval by %s.\n"+
				"Re-run `fabricctl cc deploy %s` (by any org) once they have approved, to commit it.\n",
				cc.Name, cs.Sequence, chName, approved, len(ready), strings.Join(waiting, ", "), cc.Name)
			continue
		}
		if err := e.Step(key+"commit:"+chName, fmt.Sprintf("commit %s seq %d on %s", cc.Name, cs.Sequence, chName), func() error {
			return withRetry(ctx, 5, 3*time.Second, func() error { return cli.Commit(ctx, local, ord, def, endorsers) })
		}); err != nil {
			return err
		}
	}
	return e.Save()
}

func (e *Engine) orgPeers(org string) []*state.Node {
	var out []*state.Node
	for _, p := range e.St.SortedNodes(state.KindPeer) {
		if p.Org == org {
			out = append(out, p)
		}
	}
	return out
}

func (e *Engine) orgHosts(org string) []string {
	set := map[string]bool{}
	for _, p := range e.orgPeers(org) {
		set[p.Host] = true
	}
	return sortedKeys(set)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// committedDefinition returns the committed sequence/version of a chaincode on its first
// channel where a local peer has joined.
func (e *Engine) committedDefinition(ctx context.Context, cc *spec.Chaincode) (int64, string) {
	t, err := e.Tools(ctx)
	if err != nil {
		return 0, ""
	}
	for _, chName := range cc.Channels {
		cs := e.St.Channels[chName]
		if cs == nil || len(cs.Peers) == 0 {
			continue
		}
		p := e.St.Nodes[cs.Peers[0]]
		if p == nil {
			continue
		}
		seq, ver, err := peer.CLI{T: t}.Committed(ctx, e.PeerTarget(p), chName, cc.Name)
		if err == nil {
			return seq, ver
		}
	}
	return 0, ""
}

// Endorsers returns one peer per channel org: local peers first, then other parties' anchor
// peers from their imported definitions (dialled from the admin machine).
func (e *Engine) Endorsers(ch *spec.Channel) []peer.Target {
	var out []peer.Target
	for _, org := range ch.PeerOrgs {
		if !e.IsExternal(org) {
			if ps := e.orgPeers(org); len(ps) > 0 {
				out = append(out, e.PeerTarget(ps[0]))
			}
		}
	}
	for _, org := range ch.PeerOrgs {
		if !e.IsExternal(org) {
			continue
		}
		d, err := e.Definition(org)
		if err != nil || len(d.AnchorPeers) == 0 {
			continue
		}
		out = append(out, peer.Target{MSPID: d.MSPID, Address: adminDial(d.AnchorPeers[0]), TLSRoot: e.caRootFile(org, "tlsca")})
	}
	return out
}

// Invoke submits a transaction as org's admin, endorsed by one peer of every channel org.
func (e *Engine) Invoke(ctx context.Context, channel, cc, asOrg, user string, args []string) (string, error) {
	ch := e.Net.Channel(channel)
	if ch == nil {
		return "", fmt.Errorf("unknown channel %q", channel)
	}
	t, err := e.Tools(ctx)
	if err != nil {
		return "", err
	}
	ord, err := e.OrdererTarget(ch)
	if err != nil {
		return "", err
	}
	endorsers := e.Endorsers(ch)
	var self *peer.Target
	if ps := e.orgPeers(asOrg); len(ps) > 0 && !e.IsExternal(asOrg) {
		tgt, err := e.asUser(e.PeerTarget(ps[0]), asOrg, user)
		if err != nil {
			return "", err
		}
		self = &tgt
	}
	if self == nil {
		return "", fmt.Errorf("org %q has no peers on channel %s", asOrg, channel)
	}
	return peer.CLI{T: t}.Invoke(ctx, *self, ord, channel, cc, args, endorsers)
}

// Query evaluates a chaincode function on a peer of org.
func (e *Engine) Query(ctx context.Context, channel, cc, asOrg, user string, args []string) (string, error) {
	t, err := e.Tools(ctx)
	if err != nil {
		return "", err
	}
	ps := e.orgPeers(asOrg)
	if len(ps) == 0 {
		return "", fmt.Errorf("org %q has no peers", asOrg)
	}
	tgt, err := e.asUser(e.PeerTarget(ps[0]), asOrg, user)
	if err != nil {
		return "", err
	}
	return peer.CLI{T: t}.Query(ctx, tgt, channel, cc, args)
}

// asUser switches a peer CLI target from the org admin to an enrolled user ("" = admin).
func (e *Engine) asUser(t peer.Target, org, user string) (peer.Target, error) {
	if user == "" || user == "orgadmin" {
		return t, nil
	}
	dir := filepath.Join(e.userDir(org, user), "msp")
	if _, err := os.Stat(dir); err != nil {
		return t, fmt.Errorf("user %s of %s is not enrolled", user, org)
	}
	t.AdminMSP = dir
	return t, nil
}
