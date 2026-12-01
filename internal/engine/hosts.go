package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// HostAdd adds a machine to the inventory and runs the preflight checks on it.
func (e *Engine) HostAdd(ctx context.Context, h spec.Host) ([]Check, error) {
	if e.Net.Host(h.Name) != nil {
		return nil, fmt.Errorf("host %q already exists", h.Name)
	}
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddHost(h) }); err != nil {
		return nil, err
	}
	if e.Opt.DryRun {
		return nil, nil
	}
	if err := docker.EnsureContext(ctx, e.Net.Host(h.Name)); err != nil {
		return nil, err
	}
	if err := e.EnsureImages(ctx, h.Name); err != nil {
		return nil, err
	}
	return e.HostCheck(ctx, h.Name), nil
}

// HostRemove removes a machine from the inventory. Hosts that still run nodes are refused
// unless migrate: then every peer and orderer is re-created on another host first (one at a
// time, new before old, peers onboarded from a snapshot of the node they replace) and the old
// one removed. CAs are never migrated automatically: their database is the org's issuance
// record and must be moved deliberately.
func (e *Engine) HostRemove(ctx context.Context, name string, migrate bool, to string) error {
	if e.Net.Host(name) == nil {
		return fmt.Errorf("host %q not found", name)
	}
	if to != "" && (to == name || e.Net.Host(to) == nil) {
		return fmt.Errorf("invalid --to host %q", to)
	}
	var cas, nodes []*state.Node
	for _, n := range e.HostNodes(name) {
		switch n.Kind {
		case state.KindCA:
			cas = append(cas, n)
		case state.KindPeer, state.KindOrderer:
			nodes = append(nodes, n)
		}
	}
	if len(cas) > 0 {
		var ids []string
		for _, n := range cas {
			ids = append(ids, n.ID)
		}
		return fmt.Errorf("host %s runs CA servers (%s); move them manually (their database is the org's issuance record) before removing the host", name, strings.Join(ids, ", "))
	}
	if len(nodes) > 0 && !migrate {
		var ids []string
		for _, n := range nodes {
			ids = append(ids, n.ID)
		}
		return fmt.Errorf("host %s still runs %s; use --migrate to move them to other hosts", name, strings.Join(ids, ", "))
	}
	if err := e.Confirm(fmt.Sprintf("Migrate %d node(s) off %s and remove the host?", len(nodes), name)); err != nil {
		return err
	}
	yes := e.Opt.Yes
	e.Opt.Yes = true // confirmed once for the whole migration
	defer func() { e.Opt.Yes = yes }()
	// Peers first (cheap), then orderers one consenter change at a time.
	sort.SliceStable(nodes, func(i, j int) bool { return nodes[i].Kind == state.KindPeer && nodes[j].Kind != state.KindPeer })
	for _, n := range nodes {
		target := to
		if target == "" {
			target = e.leastLoadedHostExcept(name, n.Kind)
		}
		switch n.Kind {
		case state.KindPeer:
			newID, err := e.PeerAdd(ctx, n.Org, target, n.ID)
			if err != nil {
				return fmt.Errorf("migrate %s: %w", n.ID, err)
			}
			if err := e.PeerRemove(ctx, n.Org, n.Name, true); err != nil {
				return err
			}
			e.Printf("Migrated %s -> %s on %s.\n", n.ID, newID, target)
		case state.KindOrderer:
			newID, err := e.OrdererAdd(ctx, n.Org, target)
			if err != nil {
				return fmt.Errorf("migrate %s: %w", n.ID, err)
			}
			if err := e.OrdererRemove(ctx, n.ID, true); err != nil {
				return err
			}
			e.Printf("Migrated %s -> %s on %s.\n", n.ID, newID, target)
		}
	}
	if err := e.EditSpec(func(ed *spec.Editor) error { return ed.RemoveHost(name) }); err != nil {
		return err
	}
	e.Printf("Removed host %s.\n", name)
	return e.Save()
}

// leastLoadedHostExcept picks a migration target: for orderers the host (then zone) with the
// fewest orderers, for peers the host with the fewest nodes.
func (e *Engine) leastLoadedHostExcept(exclude string, kind state.NodeKind) string {
	best, bestScore := "", -1
	for _, h := range e.Net.Hosts {
		if h.Name == exclude {
			continue
		}
		score := 0
		for _, n := range e.HostNodes(h.Name) {
			if kind != state.KindOrderer || n.Kind == state.KindOrderer {
				score++
			}
		}
		if bestScore < 0 || score < bestScore {
			best, bestScore = h.Name, score
		}
	}
	return best
}
