package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"time"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/render"
	"github.com/your-org/fabricctl/internal/render/compose"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// enrollmentID is the CA identity name of a node.
func enrollmentID(n *state.Node) string { return spec.Lower(n.Name + "." + n.Org) }

// PushTrust writes an org's CA TLS roots onto a host so on-host enrollment can verify the CA.
func (e *Engine) PushTrust(ctx context.Context, hostName, org string) error {
	h := e.Hosts[hostName]
	for _, which := range caKinds {
		data, err := os.ReadFile(e.caRootFile(org, which))
		if err != nil {
			return err
		}
		if err := h.WriteFile(ctx, hostTrustFile(h, org, which), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// EnrollNode registers a node at its org's CAs and enrolls it ON ITS OWN HOST: the private
// keys are generated there and never leave it. Public certificates are copied back.
func (e *Engine) EnrollNode(ctx context.Context, n *state.Node) error {
	hs, h, err := e.NodeHost(n)
	if err != nil {
		return err
	}
	id := enrollmentID(n)
	secret, err := e.Secret(n.Org, id)
	if err != nil {
		return err
	}
	typ := string(n.Kind) // "peer" | "orderer" => NodeOU
	for _, which := range caKinds {
		reg, err := e.Registrar(ctx, n.Org, which)
		if err != nil {
			return err
		}
		c, err := e.CAClient(n.Org, which)
		if err != nil {
			return err
		}
		if err := c.Register(ctx, reg, pki.RegisterRequest{ID: id, Type: typ, Secret: secret}); err != nil {
			return err
		}
	}
	if err := e.PushTrust(ctx, n.Host, n.Org); err != nil {
		return err
	}
	user, err := docker.HostUser(ctx, h)
	if err != nil {
		return err
	}
	dir := hostNodeDir(h, n.Org, n.Name)
	sans := e.SANs(hs, e.Service(n.Org, n.Name))
	for _, which := range caKinds {
		ca := e.St.Nodes[state.NodeID(n.Org, which)]
		r := pki.RemoteEnroll{
			Image: e.Pins.ImageCA, User: user, CAURL: e.caURL(ca), CAName: which,
			TLSRoot: hostTrustFile(h, n.Org, which), ID: id, Secret: secret,
			Hosts: sans, OutDir: path.Join(dir, "msp"), EnvDir: e.Store.Dir,
		}
		if which == "tlsca" {
			r.Profile, r.OutDir, r.TLSLayout = "tls", path.Join(dir, "tls"), true
		}
		if err := r.Run(ctx, h); err != nil {
			return err
		}
	}
	if err := h.WriteFile(ctx, path.Join(dir, "msp", "config.yaml"), pki.NodeOUConfig("cacerts/ca.pem"), 0o644); err != nil {
		return err
	}
	return e.FetchNodeCerts(ctx, n)
}

// FetchNodeCerts copies a node's PUBLIC certificates to the admin machine and records expiry.
func (e *Engine) FetchNodeCerts(ctx context.Context, n *state.Node) error {
	_, h, err := e.NodeHost(n)
	if err != nil {
		return err
	}
	dir := hostNodeDir(h, n.Org, n.Name)
	sign, err := h.ReadFile(ctx, path.Join(dir, "msp", "signcerts", "cert.pem"))
	if err != nil {
		return err
	}
	tlsCert, err := h.ReadFile(ctx, path.Join(dir, "tls", "server.crt"))
	if err != nil {
		return err
	}
	pub := e.nodePublicDir(n.Org, n.Name)
	if err := pki.WriteFile(filepath.Join(pub, "signcert.pem"), sign, 0o644); err != nil {
		return err
	}
	if err := pki.WriteFile(filepath.Join(pub, "tls.crt"), tlsCert, 0o644); err != nil {
		return err
	}
	if n.CertExpiry, err = pki.Expiry(sign); err != nil {
		return err
	}
	n.TLSExpiry, err = pki.Expiry(tlsCert)
	return err
}

// NodeSpec builds the deployment description of any managed node.
func (e *Engine) NodeSpec(n *state.Node) (nodespec.NodeSpec, error) {
	switch n.Kind {
	case state.KindCA:
		return e.caSpec(n)
	case state.KindOrderer:
		return e.ordererSpec(n)
	case state.KindPeer:
		return e.peerSpec(n)
	case state.KindCouchDB:
		return e.couchSpec(n)
	case state.KindCC:
		return e.ccSpec(n)
	case state.KindMonitor:
		return e.monitorSpec(n)
	case state.KindExplorer:
		return e.explorerSpec(n)
	}
	return nodespec.NodeSpec{}, fmt.Errorf("unknown node kind %q", n.Kind)
}

func (e *Engine) ordererSpec(n *state.Node) (nodespec.NodeSpec, error) {
	_, h, err := e.NodeHost(n)
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	msp, _ := e.MSPID(n.Org)
	env, err := nodespec.ExecuteEnv("nodes/orderer.env.tmpl", map[string]any{
		"LogSpec": "INFO", "MSPID": msp, "ListenPort": ctrOrderer, "AdminPort": ctrAdmin, "OperationsPort": ctrOperations,
	})
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	svc := e.Service(n.Org, n.Name)
	dir := hostNodeDir(h, n.Org, n.Name)
	return nodespec.NodeSpec{
		Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image: e.Pins.ImageOrderer, Env: env,
		Ports: []nodespec.PortMap{
			{Host: n.Ports["listen"], Container: ctrOrderer},
			{Host: n.Ports["admin"], Container: ctrAdmin},
			{Host: n.Ports["operations"], Container: ctrOperations},
		},
		Mounts: []nodespec.Mount{
			{Source: path.Join(dir, "msp"), Target: "/var/hyperledger/orderer/msp", ReadOnly: true},
			{Source: path.Join(dir, "tls"), Target: "/var/hyperledger/orderer/tls", ReadOnly: true},
			{Source: svc + "-data", Target: "/var/hyperledger/production/orderer"},
		},
		Health: nodespec.HTTPHealth(ctrOperations),
	}, nil
}

func (e *Engine) couchService(peer *state.Node) string {
	return e.Service(peer.Org, peer.Name+"-couchdb")
}

func (e *Engine) peerSpec(n *state.Node) (nodespec.NodeSpec, error) {
	hs, h, err := e.NodeHost(n)
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	org := e.Net.PeerOrg(n.Org)
	if org == nil {
		return nodespec.NodeSpec{}, fmt.Errorf("peer %s: org not in network.yaml", n.ID)
	}
	data := map[string]any{
		"LogSpec": "INFO", "ID": spec.Lower(n.Name + "." + n.Org), "MSPID": org.MSPID, "Service": e.Service(n.Org, n.Name),
		"ListenPort": ctrPeer, "OperationsPort": ctrOperations,
		"Advertise": Advertise(hs), "CensorshipTimeout": "30s",
		"GossipBootstrap": e.gossipBootstrap(n),
		"CouchDB":         nil,
	}
	if org.StateDB == spec.StateDBCouch {
		pw, err := e.Secret(n.Org, n.Name+"-couchdb")
		if err != nil {
			return nodespec.NodeSpec{}, err
		}
		data["CouchDB"] = map[string]string{"Service": e.couchService(n), "User": "fabric", "Password": pw}
	}
	// The listen port inside the container must equal the advertised port so the address
	// peers gossip about is the published one.
	data["ListenPort"] = n.Ports["listen"]
	env, err := nodespec.ExecuteEnv("nodes/peer.env.tmpl", data)
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	svc := e.Service(n.Org, n.Name)
	dir := hostNodeDir(h, n.Org, n.Name)
	return nodespec.NodeSpec{
		Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image: e.Pins.ImagePeer, Env: env,
		Ports: []nodespec.PortMap{
			{Host: n.Ports["listen"], Container: n.Ports["listen"]},
			{Host: n.Ports["operations"], Container: ctrOperations},
		},
		Mounts: []nodespec.Mount{
			{Source: path.Join(dir, "msp"), Target: "/etc/hyperledger/fabric/msp", ReadOnly: true},
			{Source: path.Join(dir, "tls"), Target: "/etc/hyperledger/fabric/tls", ReadOnly: true},
			{Source: svc + "-data", Target: "/var/hyperledger/production"},
		},
		Health: nodespec.HTTPHealth(ctrOperations),
	}, nil
}

// gossipBootstrap points a peer at another peer of its org (itself if it is the only one).
func (e *Engine) gossipBootstrap(n *state.Node) string {
	var peers []*state.Node
	for _, p := range e.St.SortedNodes(state.KindPeer) {
		if p.Org == n.Org {
			peers = append(peers, p)
		}
	}
	for _, p := range peers {
		if p.ID != n.ID {
			return e.Endpoint(p, "listen")
		}
	}
	return e.Endpoint(n, "listen")
}

func (e *Engine) couchSpec(n *state.Node) (nodespec.NodeSpec, error) {
	peerName := n.Name[:len(n.Name)-len("-couchdb")]
	pw, err := e.Secret(n.Org, peerName+"-couchdb")
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	env, err := nodespec.ExecuteEnv("nodes/couchdb.env.tmpl", map[string]string{"User": "fabric", "Password": pw})
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	svc := e.Service(n.Org, n.Name)
	return nodespec.NodeSpec{
		Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image: e.Pins.ImageCouchDB, Env: env,
		// Not published: only the peer on the same compose network talks to CouchDB.
		Mounts: []nodespec.Mount{{Source: svc + "-data", Target: "/opt/couchdb/data"}},
		Health: &nodespec.Health{Test: []string{"CMD", "curl", "-fs", "http://127.0.0.1:5984/_up"}, Interval: "5s", Retries: 30, StartPeriod: "5s"},
	}, nil
}

// HostNodes lists the deployable nodes placed on a host.
func (e *Engine) HostNodes(hostName string) []*state.Node {
	var out []*state.Node
	for _, n := range e.St.SortedNodes("") {
		if n.Host == hostName {
			out = append(out, n)
		}
	}
	return out
}

// RenderHost renders the compose file for one host from every node placed there.
func (e *Engine) RenderHost(hostName string) ([]byte, error) {
	var specs []nodespec.NodeSpec
	for _, n := range e.HostNodes(hostName) {
		s, err := e.NodeSpec(n)
		if err != nil {
			return nil, err
		}
		specs = append(specs, s)
	}
	var r render.Renderer = compose.Renderer{}
	return r.Render(render.Target{Network: e.Net.Name, Host: hostName, Project: e.Project(hostName), Nodes: specs})
}

// ApplyHost re-renders a host's compose file and (re)starts the given nodes, waiting until
// they are healthy. Other services on the host are left untouched.
func (e *Engine) ApplyHost(ctx context.Context, hostName string, nodeIDs ...string) error {
	desc := fmt.Sprintf("start %v on %s", nodeIDs, hostName)
	return e.Always(desc, func() error {
		data, err := e.RenderHost(hostName)
		if err != nil {
			return err
		}
		if err := pki.WriteFile(e.composeFile(hostName), data, 0o600); err != nil {
			return err
		}
		var svcs []string
		for _, id := range nodeIDs {
			n := e.St.Nodes[id]
			if n == nil {
				return fmt.Errorf("unknown node %s", id)
			}
			svcs = append(svcs, e.Service(n.Org, n.Name))
		}
		sort.Strings(svcs)
		d := e.Docker(hostName)
		if err := d.Up(ctx, svcs...); err != nil {
			return err
		}
		if err := d.WaitHealthy(ctx, 3*time.Minute, svcs...); err != nil {
			return err
		}
		for _, id := range nodeIDs {
			e.St.Nodes[id].Status = "running"
		}
		return e.Save()
	})
}
