package engine

import (
	"context"
	"fmt"
	"sort"

	"github.com/your-org/fabricctl/internal/bft"
	"github.com/your-org/fabricctl/internal/placement"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// Resolve assigns hosts and ports to every node in the spec that is not yet in state, then
// enforces SmartBFT placement safety over the resulting consenter set.
func (e *Engine) Resolve() error {
	load := placement.FromState(e.Net, e.St)
	ports, err := placement.PortsFromState(e.Net, e.St)
	if err != nil {
		return err
	}

	scanned := map[string]bool{}
	ensure := func(kind state.NodeKind, org, name, hostName string, portNames map[string]int) (*state.Node, error) {
		id := state.NodeID(org, name)
		if n, ok := e.St.Nodes[id]; ok && n.Status != "removed" {
			if hostName != spec.Auto && hostName != n.Host {
				return nil, fmt.Errorf("%s is placed on %s but network.yaml says %s; move nodes with the add/remove commands", id, n.Host, hostName)
			}
			return n, nil
		}
		if hostName == spec.Auto {
			var err error
			if kind == state.KindOrderer {
				hostName, err = load.PickOrdererHost(e.Net)
			} else {
				hostName, err = load.PickPeerHost(e.Net, org)
			}
			if err != nil {
				return nil, err
			}
		}
		h := e.Net.Host(hostName)
		if h == nil {
			return nil, fmt.Errorf("%s: unknown host %q", id, hostName)
		}
		if !scanned[h.PhysicalKey()] && len(portNames) > 0 && !e.Opt.DryRun {
			scanned[h.PhysicalKey()] = true
			busy, err := e.ListeningPorts(context.Background(), hostName)
			if err != nil {
				e.Log.Warn("could not scan listening ports; allocation cannot avoid foreign listeners", "host", hostName, "err", err)
			}
			ports.Block(h, busy)
			reserved, err := e.ReservedPorts(context.Background(), hostName)
			if err != nil {
				e.Log.Warn("could not list ports of stopped containers", "host", hostName, "err", err)
			}
			ports.Block(h, reserved)
		}
		n := &state.Node{ID: id, Kind: kind, Org: org, Name: name, Host: hostName, Ports: map[string]int{}, Status: "planned"}
		names := make([]string, 0, len(portNames))
		for pn := range portNames {
			names = append(names, pn)
		}
		sort.Strings(names) // deterministic allocation order
		for _, pn := range names {
			p, err := ports.Allocate(h, portNames[pn], id+":"+pn)
			if err != nil {
				return nil, err
			}
			n.Ports[pn] = p
		}
		if kind == state.KindOrderer {
			if e.St.NextConsenterID == 0 {
				e.St.NextConsenterID = 1
			}
			n.ConsenterID = e.St.NextConsenterID // monotonic; IDs are never reused
			e.St.NextConsenterID++
		}
		e.St.Nodes[id] = n
		load.Add(e.Net, kind, org, hostName)
		return n, nil
	}

	addCAs := func(org string, ca spec.CA) error {
		if _, err := ensure(state.KindCA, org, "ca", ca.Host, map[string]int{"listen": ca.Ports.Listen, "operations": 0}); err != nil {
			return err
		}
		_, err := ensure(state.KindCA, org, "tlsca", ca.Host, map[string]int{"listen": ca.Ports.TLSCA, "operations": 0})
		return err
	}

	for _, o := range e.Net.OrdererOrgs {
		if o.External {
			continue
		}
		if err := addCAs(o.Name, o.CA); err != nil {
			return err
		}
		for _, nd := range o.Orderers.Nodes {
			if _, err := ensure(state.KindOrderer, o.Name, nd.Name, nd.Host, map[string]int{
				"listen": nd.Ports.Listen, "admin": nd.Ports.Admin, "operations": nd.Ports.Operations,
			}); err != nil {
				return err
			}
		}
	}
	for _, o := range e.Net.PeerOrgs {
		if o.External {
			continue
		}
		if err := addCAs(o.Name, o.CA); err != nil {
			return err
		}
		for _, nd := range o.Peers {
			p, err := ensure(state.KindPeer, o.Name, nd.Name, nd.Host, map[string]int{
				"listen": nd.Ports.Listen, "operations": nd.Ports.Operations,
			})
			if err != nil {
				return err
			}
			if o.StateDB == spec.StateDBCouch {
				if _, err := ensure(state.KindCouchDB, o.Name, nd.Name+"-couchdb", p.Host, nil); err != nil {
					return err
				}
			}
		}
	}
	if err := e.resolveMonitoring(ensure); err != nil {
		return err
	}
	if e.Net.Explorer.Enabled {
		if _, err := ensure(state.KindExplorer, "explorer", "explorer", e.Net.Explorer.Host, map[string]int{"listen": 0}); err != nil {
			return err
		}
	}
	return e.CheckPlacement(e.St.SortedNodes(state.KindOrderer))
}

// CheckPlacement applies the approved placement-safety rules to a prospective consenter set.
func (e *Engine) CheckPlacement(orderers []*state.Node) error {
	os := make([]bft.Orderer, 0, len(orderers))
	for _, n := range orderers {
		// Several inventory hosts may be the same machine (local mode); a machine is the real
		// failure domain, so placement is assessed per physical host.
		zone, phys := "", n.Host
		if h := e.Net.Host(n.Host); h != nil {
			zone, phys = h.Zone, h.PhysicalKey()
		}
		os = append(os, bft.Orderer{ID: n.ID, Host: phys, Zone: zone, Org: n.Org})
	}
	pl := e.Net.Consensus.Placement
	vs, err := bft.Assess(os, pl.MaxOrderersPerHost, pl.MaxOrderersPerZone)
	if err != nil {
		return err
	}
	// Trust concentration: one org operating more than f consenters can halt or subvert
	// ordering by itself. Development layouts get a warning; production layouts must fix it
	// (or explicitly override, like any other placement violation).
	ovs, err := bft.AssessOrgs(os, pl.MaxOrderersPerOrg)
	if err != nil {
		return err
	}
	if e.Net.Environment == spec.EnvProduction {
		vs = append(vs, ovs...)
	} else if len(ovs) > 0 {
		fmt.Fprint(e.Opt.Out, bft.TrustBanner(ovs))
	}
	err = bft.Enforce(vs, bft.Override{
		Force:          e.Opt.Force || pl.AllowUnsafe,
		AllLocal:       e.Net.AllLocal(),
		NetworkName:    e.Net.Name,
		ConfirmToken:   e.Opt.ConfirmUnsafe,
		InteractiveAsk: e.Ask(),
	})
	if err != nil {
		return err
	}
	if len(vs) > 0 {
		fmt.Fprint(e.Opt.Out, bft.Banner(vs))
	}
	return nil
}
