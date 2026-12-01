package spec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A realistically commented network.yaml: every comment below must survive every kind of
// topology edit, because operators document their deployment in this file.
const commented = `# HEAD: production-like network for team X
apiVersion: fabricctl/v1
name: t # INLINE-NAME: do not rename, used in compose project names

# BEFORE-HOSTS: inventory maintained by ops
hosts:
  - { name: h1, address: 10.0.0.1, ssh: { user: u } } # INLINE-H1: rack 3
  - { name: h2, address: 10.0.0.2, ssh: { user: u } }

ordererOrgs:
  - name: Ord
    ca: { host: h1 }
    orderers: { count: 4 } # INLINE-ORDERERS: n=4, f=1

peerOrgs:
  # BEFORE-ORG1: the founding member
  - name: Org1
    ca: { host: h1 }
    peers:
      - { name: peer0, anchor: true } # INLINE-PEER0: anchor
      # BEFORE-PEER1: added during pilot
      - { name: peer1, host: h2 }
  - name: Org2 # INLINE-ORG2
    ca: { host: h2 }
    peers:
      - { name: peer0 }

channels:
  # BEFORE-CHANNEL
  - name: ch1
    peerOrgs: [Org1, Org2] # INLINE-MEMBERS
# FOOT: end of file
`

func TestEditsPreserveComments(t *testing.T) {
	p := filepath.Join(t.TempDir(), "network.yaml")
	if err := os.WriteFile(p, []byte(commented), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err != nil {
		t.Fatalf("fixture must be valid: %v", err)
	}
	markers := []string{"HEAD", "INLINE-NAME", "BEFORE-HOSTS", "INLINE-H1", "INLINE-ORDERERS",
		"BEFORE-ORG1", "INLINE-PEER0", "BEFORE-PEER1", "INLINE-ORG2", "BEFORE-CHANNEL", "INLINE-MEMBERS", "FOOT"}

	edits := []struct {
		name string
		fn   func(*Editor) error
	}{
		{"add peer", func(ed *Editor) error { return ed.AddPeer("Org1", Node{Name: "peer2", Host: "h1"}) }},
		{"add org", func(ed *Editor) error {
			return ed.AddPeerOrg(PeerOrg{Name: "Org3", CA: CA{Host: "h2"}, Peers: []Node{{Name: "peer0", Anchor: true}}}, []string{"ch1"})
		}},
		{"move anchor", func(ed *Editor) error { return ed.SetAnchor("Org1", "peer2") }},
		{"remove added peer", func(ed *Editor) error { return ed.RemovePeer("Org1", "peer2") }},
		{"remove added org", func(ed *Editor) error { return ed.RemovePeerOrg("Org3") }},
	}
	for _, step := range edits {
		ed, err := OpenEditor(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := step.fn(ed); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if err := ed.Save(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		out, _ := os.ReadFile(p)
		for _, m := range markers {
			if !strings.Contains(string(out), m) {
				t.Fatalf("after %q the comment %s was lost:\n%s", step.name, m, out)
			}
		}
		if _, err := Load(p); err != nil {
			t.Fatalf("after %q the file is invalid: %v", step.name, err)
		}
	}
}

// Editing must not reformat the operator's file: a save without changes, and an edit followed
// by its inverse, reproduce the file byte for byte.
func TestEditsPreserveFormatting(t *testing.T) {
	files := map[string][]byte{"commented": []byte(commented)}
	for _, ex := range []string{"local", "multihost", "supply-chain"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "examples", ex, "network.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		files[ex] = data
	}
	for name, orig := range files {
		p := filepath.Join(t.TempDir(), "network.yaml")
		if err := os.WriteFile(p, orig, 0o600); err != nil {
			t.Fatal(err)
		}
		roundTrip := func(step string, fn func(*Editor) error) {
			ed, err := OpenEditor(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := fn(ed); err != nil {
				t.Fatalf("%s/%s: %v", name, step, err)
			}
			if err := ed.Save(); err != nil {
				t.Fatalf("%s/%s: %v", name, step, err)
			}
		}
		roundTrip("no-op", func(*Editor) error { return nil })
		if got, _ := os.ReadFile(p); string(got) != string(orig) {
			t.Fatalf("%s: a no-op save changed the file:\n--- want\n%s\n--- got\n%s", name, orig, got)
		}
		org, ch := "Org1", "mychannel"
		if name == "supply-chain" {
			org, ch = "Manufacturer", "supplychain"
		}
		if name == "commented" {
			ch = "ch1"
		}
		parsed, err := Parse(orig)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		firstHost := parsed.Hosts[0].Name
		roundTrip("add", func(ed *Editor) error {
			if err := ed.AddPeer(org, Node{Name: "peerX", Host: Auto}); err != nil {
				return err
			}
			if err := ed.AddPeerOrg(PeerOrg{Name: "OrgX", CA: CA{Host: firstHost}, Peers: []Node{{Name: "peer0", Anchor: true}}}, []string{ch}); err != nil {
				return err
			}
			return ed.AddUser("OrgX", User{Name: "u", Type: "client", Attrs: map[string]string{"role": "r"}})
		})
		roundTrip("remove", func(ed *Editor) error {
			if err := ed.RemovePeerOrg("OrgX"); err != nil {
				return err
			}
			return ed.RemovePeer(org, "peerX")
		})
		if got, _ := os.ReadFile(p); string(got) != string(orig) {
			t.Fatalf("%s: add+remove did not restore the file:\n--- want\n%s\n--- got\n%s", name, orig, got)
		}
	}
}
