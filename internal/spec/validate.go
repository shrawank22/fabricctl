package spec

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	nameRE    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{0,62}$`)
	channelRE = regexp.MustCompile(`^[a-z][a-z0-9.-]{0,248}$`) // Fabric channel name rules
	ccRE      = regexp.MustCompile(`^[a-zA-Z0-9]+([-_][a-zA-Z0-9]+)*$`)
)

// MinConsenters is the smallest SmartBFT consenter set that tolerates one fault (n = 3f+1, f = 1).
const MinConsenters = 4

// Validate checks structural and cross-reference rules. It does not touch the network.
func (n *Network) Validate() error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if n.APIVersion != APIVersion {
		add("apiVersion must be %q", APIVersion)
	}
	if !nameRE.MatchString(n.Name) {
		add("name %q must match %s", n.Name, nameRE)
	}
	if n.Environment != EnvDevelopment && n.Environment != EnvProduction {
		add("environment must be %q or %q", EnvDevelopment, EnvProduction)
	}
	if n.Consensus.Type != "BFT" {
		add("consensus.type must be BFT (got %q); fabricctl only manages SmartBFT networks", n.Consensus.Type)
	}
	if p := n.Consensus.Profile; p != ProfileLAN && p != ProfileWAN {
		add("consensus.profile must be lan or wan")
	}
	for _, v := range []string{n.Consensus.Placement.MaxOrderersPerHost, n.Consensus.Placement.MaxOrderersPerZone, n.Consensus.Placement.MaxOrderersPerOrg} {
		if v != "f" && !regexp.MustCompile(`^[1-9][0-9]*$`).MatchString(v) {
			add("consensus.placement limits must be \"f\" or a positive integer (got %q)", v)
		}
	}
	if n.Consensus.Batch.PreferredMaxBytes > n.Consensus.Batch.AbsoluteMaxBytes {
		add("consensus.batch.preferredMaxBytes must not exceed absoluteMaxBytes")
	}

	if len(n.Hosts) == 0 {
		add("at least one host is required")
	}
	hosts := map[string]bool{}
	for _, h := range n.Hosts {
		if !nameRE.MatchString(h.Name) {
			add("host name %q is invalid", h.Name)
		}
		if hosts[h.Name] {
			add("duplicate host %q", h.Name)
		}
		hosts[h.Name] = true
		if h.Address == "" {
			add("host %s: address is required", h.Name)
		}
		if !h.IsLoopback() && h.SSH.User == "" {
			add("host %s: ssh.user is required for remote hosts", h.Name)
		}
		if r := h.Ports.Range; r[0] < 1024 || r[1] > 65535 || r[0] >= r[1] {
			add("host %s: ports.range %v is invalid", h.Name, r)
		}
		if h.DataDir != "" && !strings.HasPrefix(h.DataDir, "/") {
			add("host %s: dataDir must be absolute", h.Name)
		}
	}
	loop, nonLoop := []string{}, []string{}
	for _, h := range n.Hosts {
		if h.LoopbackAddr() {
			loop = append(loop, h.Name)
		} else {
			nonLoop = append(nonLoop, h.Name)
		}
	}
	if len(loop) > 0 && len(nonLoop) > 0 {
		add("hosts %v use loopback addresses but hosts %v are remote and could not reach them; give every host a routable address", loop, nonLoop)
	}
	checkHost := func(owner, h string, allowAuto bool) {
		if h == Auto && allowAuto {
			return
		}
		if !hosts[h] {
			add("%s: unknown host %q", owner, h)
		}
	}

	mspIDs := map[string]string{}
	orgNames := map[string]bool{}
	checkOrg := func(kind, name, msp string) {
		if !nameRE.MatchString(name) {
			add("%s org name %q is invalid", kind, name)
		}
		if orgNames[name] {
			add("duplicate org name %q", name)
		}
		orgNames[name] = true
		if prev, ok := mspIDs[msp]; ok {
			add("MSP ID %q used by both %s and %s", msp, prev, name)
		}
		mspIDs[msp] = name
	}

	for _, o := range n.OrdererOrgs {
		checkOrg("orderer", o.Name, o.MSPID)
		if o.External {
			if o.Definition == "" {
				add("ordererOrg %s: external orgs require a definition file", o.Name)
			}
			continue
		}
		checkHost("ordererOrg "+o.Name+" ca", o.CA.Host, false)
		seen := map[string]bool{}
		for _, nd := range o.Orderers.Nodes {
			if !nameRE.MatchString(nd.Name) || seen[nd.Name] {
				add("ordererOrg %s: invalid or duplicate orderer name %q", o.Name, nd.Name)
			}
			seen[nd.Name] = true
			if !o.External {
				checkHost("orderer "+nd.Name, nd.Host, true)
			}
		}
	}

	for _, o := range n.PeerOrgs {
		checkOrg("peer", o.Name, o.MSPID)
		if o.External {
			if o.Definition == "" {
				add("peerOrg %s: external orgs require a definition file", o.Name)
			}
			continue
		}
		checkHost("peerOrg "+o.Name+" ca", o.CA.Host, false)
		if o.StateDB != StateDBCouch && o.StateDB != StateDBLevelDB {
			add("peerOrg %s: stateDB must be couchdb or leveldb", o.Name)
		}
		if len(o.Peers) == 0 {
			add("peerOrg %s: at least one peer is required", o.Name)
		}
		seen := map[string]bool{}
		for _, p := range o.Peers {
			if !nameRE.MatchString(p.Name) || seen[p.Name] {
				add("peerOrg %s: invalid or duplicate peer name %q", o.Name, p.Name)
			}
			seen[p.Name] = true
			checkHost("peer "+o.Name+"/"+p.Name, p.Host, true)
		}
		for _, u := range o.Users {
			if u.Type != "client" && u.Type != "admin" {
				add("peerOrg %s user %s: type must be client or admin", o.Name, u.Name)
			}
		}
	}

	chans := map[string]bool{}
	for _, ch := range n.Channels {
		if !channelRE.MatchString(ch.Name) {
			add("channel name %q is invalid (lowercase letters, digits, '.', '-')", ch.Name)
		}
		if chans[ch.Name] {
			add("duplicate channel %q", ch.Name)
		}
		chans[ch.Name] = true
		if len(ch.PeerOrgs) == 0 {
			add("channel %s: at least one peer org is required", ch.Name)
		}
		if len(ch.OrdererOrgs) == 0 {
			add("channel %s: at least one orderer org is required", ch.Name)
		}
		for _, o := range ch.PeerOrgs {
			if n.PeerOrg(o) == nil {
				add("channel %s: unknown peer org %q", ch.Name, o)
			}
		}
		for _, o := range ch.OrdererOrgs {
			if n.OrdererOrg(o) == nil {
				add("channel %s: unknown orderer org %q", ch.Name, o)
			}
		}
	}

	// SmartBFT minimum per channel whose orderer orgs are all operated here. Channels with
	// other parties' orderers are checked at creation, from their definitions; an operator
	// with orderers but no channels yet (about to join someone else's) is fine.
	for _, ch := range n.Channels {
		count, allLocal := 0, true
		for _, name := range ch.OrdererOrgs {
			o := n.OrdererOrg(name)
			if o == nil {
				continue
			}
			if o.External {
				allLocal = false
			}
			count += len(o.Orderers.Nodes)
		}
		if allLocal && count < MinConsenters {
			add("channel %s: SmartBFT needs at least %d orderers (n >= 3f+1 with f >= 1); it has %d", ch.Name, MinConsenters, count)
		}
	}

	for _, cc := range n.Chaincodes {
		if !ccRE.MatchString(cc.Name) {
			add("chaincode name %q is invalid", cc.Name)
		}
		if cc.Path == "" {
			add("chaincode %s: path is required", cc.Name)
		}
		if cc.EndorsementPolicy != "" && cc.ChannelConfigPolicy != "" {
			add("chaincode %s: set only one of endorsementPolicy and channelConfigPolicy", cc.Name)
		}
		for _, ch := range cc.Channels {
			if !chans[ch] {
				add("chaincode %s: unknown channel %q", cc.Name, ch)
			}
		}
	}
	if n.Monitoring.Enabled {
		checkHost("monitoring", n.Monitoring.Host, false)
	}
	if n.Explorer.Enabled {
		checkHost("explorer", n.Explorer.Host, false)
		if o := n.PeerOrg(n.Explorer.Org); o == nil || o.External {
			add("explorer.org must be a peer org operated here (got %q)", n.Explorer.Org)
		}
	}
	return errors.Join(errs...)
}
