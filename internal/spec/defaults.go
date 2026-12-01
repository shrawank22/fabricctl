package spec

import (
	"fmt"
	"strings"
	"time"
)

const (
	ProfileLAN = "lan"
	ProfileWAN = "wan"

	StateDBCouch   = "couchdb"
	StateDBLevelDB = "leveldb"

	DefaultDataDir = "/var/lib/fabricctl"
)

// SmartBFTPreset returns timeouts for a latency profile. "lan" mirrors Fabric's built-in
// SmartBFT defaults; "wan" relaxes timeouts so ordinary cross-site latency and jitter do not
// trigger needless leader complaints and view changes.
func SmartBFTPreset(profile string) SmartBFT {
	lan := SmartBFT{
		RequestBatchMaxCount:      100,
		RequestBatchMaxBytes:      10 << 20,
		RequestBatchMaxInterval:   Duration(50 * time.Millisecond),
		IncomingMessageBufferSize: 200,
		RequestPoolSize:           400,
		RequestForwardTimeout:     Duration(2 * time.Second),
		RequestComplainTimeout:    Duration(20 * time.Second),
		RequestAutoRemoveTimeout:  Duration(3 * time.Minute),
		ViewChangeResendInterval:  Duration(5 * time.Second),
		ViewChangeTimeout:         Duration(20 * time.Second),
		LeaderHeartbeatTimeout:    Duration(time.Minute),
		LeaderHeartbeatCount:      10,
		CollectTimeout:            Duration(time.Second),
		RequestMaxBytes:           10 << 20,
	}
	if profile != ProfileWAN {
		return lan
	}
	wan := lan
	wan.RequestBatchMaxInterval = Duration(200 * time.Millisecond)
	wan.RequestForwardTimeout = Duration(5 * time.Second)
	wan.RequestComplainTimeout = Duration(40 * time.Second)
	wan.ViewChangeResendInterval = Duration(10 * time.Second)
	wan.ViewChangeTimeout = Duration(40 * time.Second)
	wan.LeaderHeartbeatTimeout = Duration(90 * time.Second)
	wan.CollectTimeout = Duration(2 * time.Second)
	return wan
}

// ApplyDefaults fills omitted fields. It is idempotent.
func (n *Network) ApplyDefaults() {
	if n.APIVersion == "" {
		n.APIVersion = APIVersion
	}
	if n.Environment == "" {
		n.Environment = EnvDevelopment
	}
	if n.Domain == "" {
		n.Domain = "fabric.local"
	}
	for i := range n.Hosts {
		h := &n.Hosts[i]
		if h.DataDir == "" && !h.IsLoopback() {
			h.DataDir = DefaultDataDir // loopback hosts default to <state-dir>/hosts/<name>
		}
		if h.Ports.Range == [2]int{} {
			h.Ports.Range = [2]int{7000, 9999}
		}
		if h.IsLoopback() {
			if h.Docker.Context == "" {
				h.Docker.Context = "default"
			}
		} else {
			if h.SSH.Port == 0 {
				h.SSH.Port = 22
			}
			if h.Docker.Context == "" {
				h.Docker.Context = "fabricctl-" + h.Name
			}
		}
	}

	c := &n.Consensus
	if c.Type == "" {
		c.Type = "BFT"
	}
	if c.Profile == "" {
		if n.AllLocal() {
			c.Profile = ProfileLAN
		} else {
			c.Profile = ProfileWAN
		}
	}
	mergeSmartBFT(&c.SmartBFT, SmartBFTPreset(c.Profile))
	if c.Batch.Timeout == 0 {
		c.Batch.Timeout = Duration(2 * time.Second)
	}
	if c.Batch.MaxMessageCount == 0 {
		c.Batch.MaxMessageCount = 500
	}
	if c.Batch.AbsoluteMaxBytes == 0 {
		c.Batch.AbsoluteMaxBytes = 10 << 20
	}
	if c.Batch.PreferredMaxBytes == 0 {
		c.Batch.PreferredMaxBytes = 2 << 20
	}
	if c.Placement.MaxOrderersPerHost == "" {
		c.Placement.MaxOrderersPerHost = "f"
	}
	if c.Placement.MaxOrderersPerZone == "" {
		c.Placement.MaxOrderersPerZone = "f"
	}
	if c.Placement.MaxOrderersPerOrg == "" {
		c.Placement.MaxOrderersPerOrg = "f"
	}

	for i := range n.OrdererOrgs {
		o := &n.OrdererOrgs[i]
		if o.MSPID == "" {
			o.MSPID = o.Name + "MSP"
		}
		if o.Orderers.Count > 0 && len(o.Orderers.Nodes) == 0 {
			for j := 1; j <= o.Orderers.Count; j++ {
				o.Orderers.Nodes = append(o.Orderers.Nodes, Node{Name: fmt.Sprintf("orderer%d", j)})
			}
		}
		o.Orderers.Count = 0 // expanded; Nodes is authoritative from here on
		for j := range o.Orderers.Nodes {
			if o.Orderers.Nodes[j].Host == "" {
				o.Orderers.Nodes[j].Host = Auto
			}
		}
	}
	for i := range n.PeerOrgs {
		o := &n.PeerOrgs[i]
		if o.MSPID == "" {
			o.MSPID = o.Name + "MSP"
		}
		if o.StateDB == "" {
			o.StateDB = StateDBCouch
		}
		anchor := false
		for j := range o.Peers {
			if o.Peers[j].Host == "" {
				o.Peers[j].Host = Auto
			}
			anchor = anchor || o.Peers[j].Anchor
		}
		if !anchor && len(o.Peers) > 0 {
			o.Peers[0].Anchor = true
		}
		for j := range o.Users {
			if o.Users[j].Type == "" {
				o.Users[j].Type = "client"
			}
		}
	}
	for i := range n.Channels {
		ch := &n.Channels[i]
		if len(ch.OrdererOrgs) == 0 {
			for _, o := range n.OrdererOrgs {
				ch.OrdererOrgs = append(ch.OrdererOrgs, o.Name)
			}
		}
		if ch.Capabilities.Channel == "" {
			ch.Capabilities.Channel = "V3_0"
		}
		if ch.Capabilities.Orderer == "" {
			ch.Capabilities.Orderer = "V2_0"
		}
		if ch.Capabilities.Application == "" {
			ch.Capabilities.Application = "V2_5"
		}
	}
	for i := range n.Chaincodes {
		if n.Chaincodes[i].Version == "" {
			n.Chaincodes[i].Version = "1.0"
		}
	}
}

func mergeSmartBFT(dst *SmartBFT, def SmartBFT) {
	setU := func(p *uint64, v uint64) {
		if *p == 0 {
			*p = v
		}
	}
	setD := func(p *Duration, v Duration) {
		if *p == 0 {
			*p = v
		}
	}
	setB := func(p *ByteSize, v ByteSize) {
		if *p == 0 {
			*p = v
		}
	}
	setU(&dst.RequestBatchMaxCount, def.RequestBatchMaxCount)
	setB(&dst.RequestBatchMaxBytes, def.RequestBatchMaxBytes)
	setD(&dst.RequestBatchMaxInterval, def.RequestBatchMaxInterval)
	setU(&dst.IncomingMessageBufferSize, def.IncomingMessageBufferSize)
	setU(&dst.RequestPoolSize, def.RequestPoolSize)
	setD(&dst.RequestForwardTimeout, def.RequestForwardTimeout)
	setD(&dst.RequestComplainTimeout, def.RequestComplainTimeout)
	setD(&dst.RequestAutoRemoveTimeout, def.RequestAutoRemoveTimeout)
	setD(&dst.ViewChangeResendInterval, def.ViewChangeResendInterval)
	setD(&dst.ViewChangeTimeout, def.ViewChangeTimeout)
	setD(&dst.LeaderHeartbeatTimeout, def.LeaderHeartbeatTimeout)
	setU(&dst.LeaderHeartbeatCount, def.LeaderHeartbeatCount)
	setD(&dst.CollectTimeout, def.CollectTimeout)
	setB(&dst.RequestMaxBytes, def.RequestMaxBytes)
	if dst.SyncOnStart == nil {
		t := true
		dst.SyncOnStart = &t
	}
}

// Lower returns a DNS-safe lowercase form used for container names and FQDNs.
func Lower(s string) string { return strings.ToLower(s) }
