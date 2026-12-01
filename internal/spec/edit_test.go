package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditorPreservesCommentsAndValidates(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "network.yaml")
	src := strings.Replace(base, "peerOrgs:", "# my org comment\npeerOrgs:", 1)
	if err := os.WriteFile(p, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	ed, err := OpenEditor(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.AddPeer("Org1", Node{Name: "peer2", Host: "h2"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddPeer("Org1", Node{Name: "peer2"}); err == nil {
		t.Fatal("duplicate peer must be rejected")
	}
	if err := ed.AddPeerOrg(PeerOrg{Name: "Org3", CA: CA{Host: "h2"}, Peers: []Node{{Name: "peer0", Anchor: true}}}, []string{"ch1"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(p)
	if !strings.Contains(string(out), "# my org comment") {
		t.Fatal("comment lost")
	}
	n, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.PeerOrg("Org1").Peers) != 3 || n.PeerOrg("Org3") == nil {
		t.Fatal("edits not applied")
	}
	if got := n.Channel("ch1").PeerOrgs; len(got) != 2 || got[1] != "Org3" {
		t.Fatalf("channel membership: %v", got)
	}

	ed, _ = OpenEditor(p)
	if err := ed.RemovePeerOrg("Org3"); err != nil {
		t.Fatal(err)
	}
	if err := ed.RemovePeer("Org1", "peer2"); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetAnchor("Org1", "peer1"); err != nil {
		t.Fatal(err)
	}
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	n, _ = Load(p)
	if n.PeerOrg("Org3") != nil || len(n.Channel("ch1").PeerOrgs) != 1 {
		t.Fatal("org removal incomplete")
	}
	if n.PeerOrg("Org1").Peers[0].Anchor || !n.PeerOrg("Org1").Peers[1].Anchor {
		t.Fatal("anchor not moved")
	}
}

func TestEditorRefusesInvalidResult(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "network.yaml")
	_ = os.WriteFile(p, []byte(base), 0o600)
	ed, _ := OpenEditor(p)
	_ = ed.RemovePeerOrg("Org1") // channel ch1 would have no peer orgs
	if err := ed.Save(); err == nil {
		t.Fatal("invalid edit must not be saved")
	}
}

func TestEditorOrderers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "network.yaml")
	_ = os.WriteFile(p, []byte(base), 0o600)
	ed, _ := OpenEditor(p)
	if err := ed.AddOrderer("Ord", Node{Name: "orderer5", Host: "h2"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddOrdererOrg(OrdererOrg{Name: "Ord2", CA: CA{Host: "h2"}, Orderers: OrdererNodes{Nodes: []Node{{Name: "orderer0", Host: "h1"}}}}, []string{"ch1"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	n, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(n.OrdererOrg("Ord").Orderers.Nodes); got != 5 {
		t.Fatalf("count shorthand must expand to 4 + 1 added, got %d", got)
	}
	if got := n.Channel("ch1").OrdererOrgs; len(got) != 2 || got[0] != "Ord" || got[1] != "Ord2" {
		t.Fatalf("implicit orderer membership must become explicit: %v", got)
	}
	ed, _ = OpenEditor(p)
	_ = ed.RemoveOrderer("Ord", "orderer2")
	_ = ed.RemoveOrdererOrg("Ord2")
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	n, _ = Load(p)
	if len(n.OrdererOrg("Ord").Orderers.Nodes) != 4 || n.OrdererOrg("Ord2") != nil || len(n.Channel("ch1").OrdererOrgs) != 1 {
		t.Fatal("orderer removal edits not applied")
	}
}

func TestAddHostWritesOnlySetFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "network.yaml")
	_ = os.WriteFile(p, []byte(base), 0o600)
	ed, _ := OpenEditor(p)
	if err := ed.AddHost(Host{Name: "h3", Address: "10.0.0.3", SSH: SSH{User: "u", Port: 22}, Zone: "z"}); err != nil {
		t.Fatal(err)
	}
	if err := ed.Save(); err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(p)
	if !strings.Contains(string(out), "- { name: h3, address: 10.0.0.3, ssh: { user: u }, zone: z }") {
		t.Fatalf("unexpected host entry:\n%s", out)
	}
}
