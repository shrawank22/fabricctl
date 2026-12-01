// Package engine orchestrates network operations: it resolves the spec against state into
// concrete nodes, plans idempotent steps, and executes them across hosts.
package engine

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"

	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// Container-side ports. Host-side ports are allocated per physical host.
const (
	ctrPeer       = 7051
	ctrOrderer    = 7050
	ctrAdmin      = 7053
	ctrOperations = 9443
	ctrCA         = 7054
	ctrCAOps      = 9443
	ctrCC         = 9999
)

// DockerHostAlias is how containers on a loopback host reach ports published on that host.
const DockerHostAlias = "host.docker.internal"

// Service returns the container/service name of a node.
func (e *Engine) Service(org, name string) string {
	return spec.Lower(fmt.Sprintf("%s-%s-%s", e.Net.Name, org, name))
}

// Advertise is the address other containers use to reach ports published on h.
func Advertise(h *spec.Host) string {
	if h.LoopbackAddr() {
		return DockerHostAlias
	}
	return h.Address
}

// AdminAddress is the address the admin machine uses to reach ports published on h.
func AdminAddress(h *spec.Host) string {
	if h.LoopbackAddr() {
		return "127.0.0.1"
	}
	return h.Address
}

// SANs lists every name a node's TLS certificate must cover.
func (e *Engine) SANs(h *spec.Host, service string) []string {
	set := map[string]bool{service: true, h.Address: true, "localhost": true, "127.0.0.1": true, Advertise(h): true}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// --- host-side paths (under host.DataDir()) ---

func hostOrgDir(h host.Host, org string) string { return path.Join(h.DataDir(), "orgs", org) }

func hostCADir(h host.Host, org, which string) string { return path.Join(hostOrgDir(h, org), which) }

// hostTrustFile is the CA server TLS root used by on-host enrollment containers.
func hostTrustFile(h host.Host, org, which string) string {
	return path.Join(hostOrgDir(h, org), "trust", which+"-tls-root.pem")
}

func hostNodeDir(h host.Host, org, name string) string {
	return path.Join(h.DataDir(), "nodes", org, name)
}

// --- admin-side paths (under the state dir) ---

func (e *Engine) orgDir(org string) string { return e.Store.Path("orgs", org) }

func (e *Engine) caRootFile(org, which string) string {
	return filepath.Join(e.orgDir(org), which+"-root.pem")
}

func (e *Engine) orgMSPDir(org string) string { return filepath.Join(e.orgDir(org), "msp") }

func (e *Engine) registrarDir(org, which string) string {
	return filepath.Join(e.orgDir(org), "registrar", which)
}

func (e *Engine) adminDir(org string) string { return filepath.Join(e.orgDir(org), "admin") }

func (e *Engine) nodePublicDir(org, name string) string {
	return filepath.Join(e.orgDir(org), "nodes", name)
}

func (e *Engine) secretFile(org, id string) string { return e.Store.Path("secrets", org, id) }

func (e *Engine) channelDir(ch string) string { return e.Store.Path("channels", ch) }

func (e *Engine) composeFile(hostName string) string {
	return e.Store.Path("compose", hostName+".yaml")
}

// Project is the compose project name for a host.
func (e *Engine) Project(hostName string) string {
	return spec.Lower(e.Net.Name + "-" + hostName)
}

// NodeHost returns the inventory host and live Host of a state node.
func (e *Engine) NodeHost(n *state.Node) (*spec.Host, host.Host, error) {
	hs := e.Net.Host(n.Host)
	if hs == nil {
		return nil, nil, fmt.Errorf("node %s is placed on host %q which is not in network.yaml", n.ID, n.Host)
	}
	return hs, e.Hosts[n.Host], nil
}

// Endpoint returns the advertised host:port of a node port.
func (e *Engine) Endpoint(n *state.Node, port string) string {
	hs := e.Net.Host(n.Host)
	return fmt.Sprintf("%s:%d", Advertise(hs), n.Ports[port])
}

// AdminEndpoint returns the admin-machine host:port of a node port.
func (e *Engine) AdminEndpoint(n *state.Node, port string) string {
	hs := e.Net.Host(n.Host)
	return fmt.Sprintf("%s:%d", AdminAddress(hs), n.Ports[port])
}
