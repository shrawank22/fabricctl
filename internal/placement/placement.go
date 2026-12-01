// Package placement resolves "auto" host placement and allocates ports per physical host.
package placement

import (
	"fmt"
	"sort"

	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// Load counts what already runs on each host, so new nodes are spread out.
type Load struct {
	OrderersByHost map[string]int
	OrderersByZone map[string]int
	NodesByHost    map[string]int
	OrgByHost      map[string]map[string]int // host -> org -> peers
}

func NewLoad() *Load {
	return &Load{
		OrderersByHost: map[string]int{},
		OrderersByZone: map[string]int{},
		NodesByHost:    map[string]int{},
		OrgByHost:      map[string]map[string]int{},
	}
}

// FromState seeds a Load from nodes already placed.
func FromState(n *spec.Network, s *state.State) *Load {
	l := NewLoad()
	for _, nd := range s.SortedNodes("") {
		l.Add(n, nd.Kind, nd.Org, nd.Host)
	}
	return l
}

func (l *Load) Add(n *spec.Network, kind state.NodeKind, org, host string) {
	l.NodesByHost[host]++
	switch kind {
	case state.KindOrderer:
		l.OrderersByHost[host]++
		if h := n.Host(host); h != nil && h.Zone != "" {
			l.OrderersByZone[h.Zone]++
		}
	case state.KindPeer:
		if l.OrgByHost[host] == nil {
			l.OrgByHost[host] = map[string]int{}
		}
		l.OrgByHost[host][org]++
	}
}

// PickOrdererHost spreads orderers: fewest orderers in the zone, then on the host, then fewest
// nodes overall, then declaration order. This maximises the number of distinct failure domains.
func (l *Load) PickOrdererHost(n *spec.Network) (string, error) {
	return pick(n, func(h *spec.Host) []int {
		zone := 0
		if h.Zone != "" {
			zone = l.OrderersByZone[h.Zone]
		}
		return []int{zone, l.OrderersByHost[h.Name], l.NodesByHost[h.Name]}
	})
}

// PickPeerHost spreads an org's peers across hosts first, then balances total load.
func (l *Load) PickPeerHost(n *spec.Network, org string) (string, error) {
	return pick(n, func(h *spec.Host) []int {
		return []int{l.OrgByHost[h.Name][org], l.NodesByHost[h.Name]}
	})
}

func pick(n *spec.Network, score func(*spec.Host) []int) (string, error) {
	if len(n.Hosts) == 0 {
		return "", fmt.Errorf("no hosts defined")
	}
	type cand struct {
		idx   int
		name  string
		score []int
	}
	cs := make([]cand, len(n.Hosts))
	for i := range n.Hosts {
		cs[i] = cand{i, n.Hosts[i].Name, score(&n.Hosts[i])}
	}
	sort.SliceStable(cs, func(a, b int) bool {
		for k := range cs[a].score {
			if cs[a].score[k] != cs[b].score[k] {
				return cs[a].score[k] < cs[b].score[k]
			}
		}
		return cs[a].idx < cs[b].idx
	})
	return cs[0].name, nil
}

// Ports allocates ports from each host's pool. Hosts that resolve to the same physical
// machine (e.g. several localhost "virtual hosts") share one port space, so they never collide.
type Ports struct {
	used map[string]map[int]string // physical -> port -> owner
}

func NewPorts() *Ports { return &Ports{used: map[string]map[int]string{}} }

// PortsFromState registers every port already assigned in state.
func PortsFromState(n *spec.Network, s *state.State) (*Ports, error) {
	p := NewPorts()
	ids := make([]string, 0, len(s.Nodes))
	for id := range s.Nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		nd := s.Nodes[id]
		if nd.Status == "removed" {
			continue
		}
		h := n.Host(nd.Host)
		if h == nil {
			continue // host vanished from spec; doctor reports it
		}
		for name, port := range nd.Ports {
			if err := p.Reserve(h, port, id+":"+name); err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// Reserve claims a specific port; it fails if another node already holds it.
func (p *Ports) Reserve(h *spec.Host, port int, owner string) error {
	key := h.PhysicalKey()
	if p.used[key] == nil {
		p.used[key] = map[int]string{}
	}
	if prev, ok := p.used[key][port]; ok && prev != owner {
		return fmt.Errorf("port %d on %s (%s) already assigned to %s, cannot assign to %s", port, h.Name, key, prev, owner)
	}
	p.used[key][port] = owner
	return nil
}

// Block marks ports used by processes outside fabricctl (detected on the host) so automatic
// allocation skips them. Explicitly requested ports that collide still fail in Reserve.
func (p *Ports) Block(h *spec.Host, ports []int) {
	key := h.PhysicalKey()
	if p.used[key] == nil {
		p.used[key] = map[int]string{}
	}
	for _, port := range ports {
		if _, ok := p.used[key][port]; !ok {
			p.used[key][port] = "(in use on host)"
		}
	}
}

// Allocate returns want if non-zero (after reserving it), else the lowest free port in the
// host's pool.
func (p *Ports) Allocate(h *spec.Host, want int, owner string) (int, error) {
	if want != 0 {
		return want, p.Reserve(h, want, owner)
	}
	key := h.PhysicalKey()
	for port := h.Ports.Range[0]; port <= h.Ports.Range[1]; port++ {
		if _, taken := p.used[key][port]; !taken {
			return port, p.Reserve(h, port, owner)
		}
	}
	return 0, fmt.Errorf("host %s: port pool %v exhausted", h.Name, h.Ports.Range)
}
