package engine

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/your-org/fabricctl/internal/bft"
	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/state"
)

// NodeStatus is one row of `fabricctl status`.
type NodeStatus struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Host       string    `json:"host"`
	Endpoint   string    `json:"endpoint,omitempty"`
	Container  string    `json:"container"`
	Health     string    `json:"health,omitempty"`
	CertExpiry time.Time `json:"certExpiry,omitzero"`
}

// ChannelStatus reports per-orderer heights of a channel.
type ChannelStatus struct {
	Name    string            `json:"name"`
	Heights map[string]string `json:"heights"`
}

type Status struct {
	Network  string          `json:"network"`
	BFT      bft.Summary     `json:"bft"`
	Nodes    []NodeStatus    `json:"nodes"`
	Channels []ChannelStatus `json:"channels"`
}

// Collect gathers live status from every host and orderer.
func (e *Engine) Collect(ctx context.Context) Status {
	st := Status{Network: e.Net.Name, BFT: bft.Summarize(len(e.St.SortedNodes(state.KindOrderer)))}
	containers := map[string]docker.Container{}
	for _, h := range e.Net.Hosts {
		cs, err := e.Docker(h.Name).PS(ctx)
		if err != nil {
			continue
		}
		for _, c := range cs {
			containers[c.Name] = c
		}
	}
	for _, n := range e.St.SortedNodes("") {
		ns := NodeStatus{ID: n.ID, Kind: string(n.Kind), Host: n.Host, CertExpiry: n.CertExpiry}
		if _, ok := n.Ports["listen"]; ok {
			ns.Endpoint = e.AdminEndpoint(n, "listen")
		}
		if c, ok := containers[e.Service(n.Org, n.Name)]; ok {
			ns.Container, ns.Health = c.State, c.Health
		} else {
			ns.Container = "absent"
		}
		st.Nodes = append(st.Nodes, ns)
	}
	names := make([]string, 0, len(e.St.Channels))
	for name := range e.St.Channels {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cs := ChannelStatus{Name: name, Heights: map[string]string{}}
		for _, id := range e.St.Channels[name].Orderers {
			n := e.St.Nodes[id]
			if n == nil {
				continue
			}
			c, err := e.OSN(n)
			if err != nil {
				cs.Heights[id] = "error"
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			info, err := c.Info(cctx, name)
			cancel()
			if err != nil {
				cs.Heights[id] = "unreachable"
				continue
			}
			cs.Heights[id] = fmt.Sprintf("%d (%s)", info.Height, info.Status)
		}
		st.Channels = append(st.Channels, cs)
	}
	return st
}

// PrintStatus renders Collect output as tables.
func (e *Engine) PrintStatus(st Status) {
	e.Printf("Network %s — %s\n\n", st.Network, st.BFT)
	w := tabwriter.NewWriter(e.Opt.Out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(w, "NODE\tKIND\tHOST\tENDPOINT\tCONTAINER\tCERT EXPIRES")
	for _, n := range st.Nodes {
		state := n.Container
		if n.Health != "" {
			state += "/" + n.Health
		}
		exp := ""
		if !n.CertExpiry.IsZero() {
			days := int(time.Until(n.CertExpiry).Hours() / 24)
			exp = fmt.Sprintf("%s (%dd)", n.CertExpiry.Format("2006-01-02"), days)
			if days < 30 {
				exp += " RENEW SOON"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", n.ID, n.Kind, n.Host, n.Endpoint, state, exp)
	}
	_ = w.Flush()
	for _, c := range st.Channels {
		e.Printf("\nChannel %s (orderer heights):\n", c.Name)
		ids := make([]string, 0, len(c.Heights))
		for id := range c.Heights {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			e.Printf("  %-28s %s\n", id, c.Heights[id])
		}
	}
	missing, orphaned := e.CheckSpecNodesKnown()
	if len(missing) > 0 {
		e.Printf("\nIn network.yaml but not deployed: %s (run `fabricctl up`)\n", strings.Join(missing, ", "))
	}
	if len(orphaned) > 0 {
		e.Printf("\nDeployed but not in network.yaml: %s (see `fabricctl doctor`)\n", strings.Join(orphaned, ", "))
	}
}
