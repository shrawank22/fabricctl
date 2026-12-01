package placement

import (
	"testing"

	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

func net(hosts ...spec.Host) *spec.Network {
	n := &spec.Network{Hosts: hosts}
	for i := range n.Hosts {
		n.Hosts[i].Ports.Range = [2]int{7000, 7010}
	}
	return n
}

func TestOrderersSpreadAcrossZonesThenHosts(t *testing.T) {
	n := net(
		spec.Host{Name: "a1", Address: "10.0.0.1", Zone: "a"},
		spec.Host{Name: "a2", Address: "10.0.0.2", Zone: "a"},
		spec.Host{Name: "b1", Address: "10.0.0.3", Zone: "b"},
		spec.Host{Name: "c1", Address: "10.0.0.4", Zone: "c"},
	)
	l := NewLoad()
	var got []string
	for i := 0; i < 4; i++ {
		h, err := l.PickOrdererHost(n)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, h)
		l.Add(n, state.KindOrderer, "Ord", h)
	}
	want := []string{"a1", "b1", "c1", "a2"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("placement %v, want %v", got, want)
		}
	}
}

func TestPeersSpreadPerOrg(t *testing.T) {
	n := net(spec.Host{Name: "h1", Address: "10.0.0.1"}, spec.Host{Name: "h2", Address: "10.0.0.2"})
	l := NewLoad()
	l.Add(n, state.KindOrderer, "Ord", "h1")
	h, _ := l.PickPeerHost(n, "Org1")
	if h != "h2" {
		t.Fatalf("expected least loaded host h2, got %s", h)
	}
	l.Add(n, state.KindPeer, "Org1", h)
	h, _ = l.PickPeerHost(n, "Org1")
	if h != "h1" {
		t.Fatalf("second peer of Org1 must go to a different host, got %s", h)
	}
}

func TestPortsSharedAcrossVirtualHosts(t *testing.T) {
	n := net(spec.Host{Name: "v1", Address: "localhost"}, spec.Host{Name: "v2", Address: "127.0.0.1"}, spec.Host{Name: "r", Address: "10.0.0.9"})
	p := NewPorts()
	a, _ := p.Allocate(&n.Hosts[0], 0, "x")
	b, _ := p.Allocate(&n.Hosts[1], 0, "y")
	c, _ := p.Allocate(&n.Hosts[2], 0, "z")
	if a == b {
		t.Fatal("virtual hosts on the same machine must not share a port")
	}
	if c != 7000 {
		t.Fatalf("a different machine has its own pool, got %d", c)
	}
	if err := p.Reserve(&n.Hosts[1], a, "w"); err == nil {
		t.Fatal("explicit collision must be rejected")
	}
	p.Block(&n.Hosts[2], []int{7001, 7002})
	d, _ := p.Allocate(&n.Hosts[2], 0, "q")
	if d != 7003 {
		t.Fatalf("blocked (foreign) ports must be skipped, got %d", d)
	}
}

func TestPortPoolExhaustion(t *testing.T) {
	n := net(spec.Host{Name: "h", Address: "10.0.0.1"})
	n.Hosts[0].Ports.Range = [2]int{7000, 7001}
	p := NewPorts()
	for i := 0; i < 2; i++ {
		if _, err := p.Allocate(&n.Hosts[0], 0, string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Allocate(&n.Hosts[0], 0, "c"); err == nil {
		t.Fatal("expected exhaustion error")
	}
}
