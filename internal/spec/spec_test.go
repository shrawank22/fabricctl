package spec

import (
	"strings"
	"testing"
	"time"
)

const base = `
apiVersion: fabricctl/v1
name: t
hosts:
  - { name: h1, address: 10.0.0.1, ssh: { user: u } }
  - { name: h2, address: 10.0.0.2, ssh: { user: u } }
ordererOrgs:
  - name: Ord
    ca: { host: h1 }
    orderers: { count: 4 }
peerOrgs:
  - name: Org1
    ca: { host: h1 }
    peers: [ { name: peer0 }, { name: peer1, host: h2 } ]
channels:
  - name: ch1
    peerOrgs: [Org1]
`

func TestDefaults(t *testing.T) {
	n, err := Parse([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(n.OrdererOrgs[0].Orderers.Nodes); got != 4 {
		t.Fatalf("count expansion: %d", got)
	}
	if n.OrdererOrgs[0].MSPID != "OrdMSP" || n.PeerOrgs[0].StateDB != StateDBCouch {
		t.Fatal("org defaults not applied")
	}
	if !n.PeerOrgs[0].Peers[0].Anchor || n.PeerOrgs[0].Peers[0].Host != Auto {
		t.Fatal("first peer must default to anchor and auto placement")
	}
	if n.Consensus.Profile != ProfileWAN {
		t.Fatal("remote hosts must default to the wan profile")
	}
	if n.Consensus.SmartBFT.ViewChangeTimeout.D() != 40*time.Second {
		t.Fatalf("wan preset not applied: %s", n.Consensus.SmartBFT.ViewChangeTimeout)
	}
	if n.Hosts[0].Docker.Context != "fabricctl-h1" || n.Hosts[0].DataDir != DefaultDataDir {
		t.Fatal("host defaults not applied")
	}
	if n.Channels[0].OrdererOrgs[0] != "Ord" || n.Channels[0].Capabilities.Channel != "V3_0" {
		t.Fatal("channel defaults not applied")
	}
}

func TestExplicitSmartBFTOverridesPreset(t *testing.T) {
	n, err := Parse([]byte(base + "consensus:\n  smartbft:\n    viewChangeTimeout: 90s\n"))
	if err != nil {
		t.Fatal(err)
	}
	if n.Consensus.SmartBFT.ViewChangeTimeout.D() != 90*time.Second {
		t.Fatal("explicit value must win over preset")
	}
}

func TestValidationErrors(t *testing.T) {
	cases := map[string]string{
		"too few orderers":   strings.Replace(base, "count: 4", "count: 3", 1), // channel ch1 is all-local
		"unknown host":       strings.Replace(base, "host: h2", "host: h9", 1),
		"bad channel name":   strings.Replace(base, "name: ch1", "name: Bad_Channel", 1),
		"unknown org":        strings.Replace(base, "peerOrgs: [Org1]", "peerOrgs: [Nope]", 1),
		"remote needs ssh":   strings.Replace(base, "ssh: { user: u } }\n  - { name: h2", "}\n  - { name: h2", 1),
		"unknown field":      base + "bogus: 1\n",
		"raft not supported": base + "consensus: { type: etcdraft }\n",
		"mixed loopback":     strings.Replace(base, "address: 10.0.0.2", "address: localhost", 1),
	}
	for name, doc := range cases {
		if _, err := Parse([]byte(doc)); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
}

func TestLoopbackSemantics(t *testing.T) {
	local := Host{Address: "localhost"}
	lanLocal := Host{Address: "192.168.1.5", Local: true}
	remote := Host{Address: "10.0.0.1"}
	if !local.IsLoopback() || !local.LoopbackAddr() || local.PhysicalKey() != "localhost" {
		t.Fatal("localhost host")
	}
	if !lanLocal.IsLoopback() || lanLocal.LoopbackAddr() {
		t.Fatal("local:true with a LAN address runs locally but is advertised by its address")
	}
	if remote.IsLoopback() || remote.PhysicalKey() != "10.0.0.1" {
		t.Fatal("remote host")
	}
}

func TestByteSize(t *testing.T) {
	for in, want := range map[string]uint64{"10": 10, "2 KB": 2048, "10MB": 10 << 20, "1GB": 1 << 30} {
		got, err := ParseByteSize(in)
		if err != nil || got != want {
			t.Errorf("%s: got %d %v want %d", in, got, err, want)
		}
	}
}
