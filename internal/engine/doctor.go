package engine

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/configupdate"
	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/fabric/peer"
)

// Doctor detects drift between network.yaml, the state file and what actually runs on each
// host, plus channel, certificate and multi-party problems. It changes nothing.
func (e *Engine) Doctor(ctx context.Context) []Check {
	var out []Check
	add := func(host, name string, st CheckStatus, format string, a ...any) {
		out = append(out, Check{Host: host, Name: name, Status: st, Detail: fmt.Sprintf(format, a...)})
	}

	// 1. network.yaml vs state.
	missing, orphaned := e.CheckSpecNodesKnown()
	if len(missing) > 0 {
		add("(spec)", "not deployed", Warn, "%s in network.yaml but not deployed; run `fabricctl up`", strings.Join(missing, ", "))
	}
	if len(orphaned) > 0 {
		add("(spec)", "not in spec", Warn, "%s deployed but no longer in network.yaml; remove with `peer|orderer remove`", strings.Join(orphaned, ", "))
	}
	for _, n := range e.St.SortedNodes("") {
		if e.Net.Host(n.Host) == nil {
			add("(spec)", "unknown host", Fail, "%s runs on host %q which is not in network.yaml", n.ID, n.Host)
		}
	}
	if len(missing)+len(orphaned) == 0 {
		add("(spec)", "spec vs state", OK, "every node in network.yaml is deployed and vice versa")
	}

	// 2. state vs containers, per host.
	for i := range e.Net.Hosts {
		hs := &e.Net.Hosts[i]
		d := e.Docker(hs.Name)
		var foreign *docker.ErrForeignProject
		if err := d.EnsureOwner(ctx); errors.As(err, &foreign) {
			add(hs.Name, "ownership", Fail, "%v", err)
			continue
		} else if err != nil {
			add(hs.Name, "docker", Fail, "%v", err)
			continue
		}
		cs, err := d.PS(ctx)
		if err != nil {
			add(hs.Name, "containers", Fail, "%v", err)
			continue
		}
		byName := map[string]docker.Container{}
		for _, c := range cs {
			byName[c.Name] = c
		}
		expected := map[string]bool{}
		var problems []string
		for _, n := range e.HostNodes(hs.Name) {
			svc := e.Service(n.Org, n.Name)
			expected[svc] = true
			if n.Status == "planned" {
				continue
			}
			c, ok := byName[svc]
			switch {
			case !ok:
				problems = append(problems, svc+" missing")
			case c.State != "running":
				problems = append(problems, svc+" "+c.State)
			case c.Health != "" && c.Health != "healthy":
				problems = append(problems, svc+" "+c.Health)
			}
		}
		var stray []string
		for name := range byName {
			if !expected[name] {
				stray = append(stray, name)
			}
		}
		sort.Strings(problems)
		sort.Strings(stray)
		if len(problems) > 0 {
			add(hs.Name, "containers", Fail, "%s (run `fabricctl up` or `restart`)", strings.Join(problems, ", "))
		} else {
			add(hs.Name, "containers", OK, "%d node containers running and healthy", len(expected))
		}
		if len(stray) > 0 {
			add(hs.Name, "untracked", Warn, "containers in this network's project but not in state: %s", strings.Join(stray, ", "))
		}
	}

	// 3. channels: membership and height convergence.
	t, _ := e.Tools(ctx)
	names := make([]string, 0, len(e.St.Channels))
	for n := range e.St.Channels {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, chName := range names {
		cs := e.St.Channels[chName]
		if !cs.Created {
			continue
		}
		heights := map[string]uint64{}
		var errs []string
		for _, id := range cs.Orderers {
			n := e.St.Nodes[id]
			if n == nil {
				continue
			}
			c, err := e.OSN(n)
			if err != nil {
				errs = append(errs, id+": "+err.Error())
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			info, err := c.Info(cctx, chName)
			cancel()
			if err != nil {
				errs = append(errs, id+": "+err.Error())
				continue
			}
			heights[id] = info.Height
		}
		var minH, maxH uint64
		first := true
		for _, h := range heights {
			if first || h < minH {
				minH = h
			}
			if h > maxH {
				maxH = h
			}
			first = false
		}
		switch {
		case len(errs) > 0:
			add(chName, "orderers", Fail, "%s", strings.Join(errs, "; "))
		case maxH-minH > 1:
			add(chName, "orderers", Warn, "heights diverge %v (a node may be catching up)", heights)
		case len(heights) > 0:
			add(chName, "orderers", OK, "%d local orderers at height %d", len(heights), maxH)
		}
		if t != nil {
			var notJoined []string
			for _, id := range cs.Peers {
				n := e.St.Nodes[id]
				if n == nil || n.Status == "removed" {
					continue
				}
				cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
				joined, err := peer.CLI{T: t}.JoinedChannels(cctx, e.PeerTarget(n))
				cancel()
				if err != nil || !contains(joined, chName) {
					notJoined = append(notJoined, id)
				}
			}
			if len(notJoined) > 0 {
				add(chName, "peers", Fail, "not joined (or unreachable): %s", strings.Join(notJoined, ", "))
			} else if len(cs.Peers) > 0 {
				add(chName, "peers", OK, "%d local peers joined", len(cs.Peers))
			}
		}
	}

	// 4. certificates.
	if ids, err := e.Identities(); err == nil {
		var soon, expired []string
		for _, id := range ids {
			if id.Expires.IsZero() {
				continue
			}
			left := time.Until(id.Expires)
			label := id.Org + "/" + id.Name
			switch {
			case left <= 0:
				expired = append(expired, label)
			case left < 30*24*time.Hour:
				soon = append(soon, fmt.Sprintf("%s (%dd)", label, int(left.Hours()/24)))
			}
		}
		switch {
		case len(expired) > 0:
			add("(certs)", "expiry", Fail, "expired: %s; run `fabricctl identity reenroll`", strings.Join(expired, ", "))
		case len(soon) > 0:
			add("(certs)", "expiry", Warn, "expiring within 30 days: %s", strings.Join(soon, ", "))
		default:
			add("(certs)", "expiry", OK, "%d identities valid for more than 30 days", len(ids))
		}
	}

	// 5. multi-party: imported definitions and pending bundles.
	for _, o := range append(e.externalPeerOrgs(), e.externalOrdererOrgs()...) {
		if _, err := e.Definition(o); err != nil {
			add("(multi-party)", "definition", Fail, "%s: %v", o, err)
		}
	}
	if files, _ := e.ListBundles(); len(files) > 0 {
		var pending []string
		for _, f := range files {
			if b, err := configupdate.Load(f); err == nil {
				pending = append(pending, fmt.Sprintf("%s (%s, signed by %s)", f, b.Description, strings.Join(b.Signers(), ",")))
			}
		}
		add("(multi-party)", "bundles", Warn, "pending config updates: %s", strings.Join(pending, "; "))
	}
	return out
}

func (e *Engine) externalPeerOrgs() []string {
	var out []string
	for _, o := range e.Net.PeerOrgs {
		if o.External {
			out = append(out, o.Name)
		}
	}
	return out
}

func (e *Engine) externalOrdererOrgs() []string {
	var out []string
	for _, o := range e.Net.OrdererOrgs {
		if o.External {
			out = append(out, o.Name)
		}
	}
	return out
}
