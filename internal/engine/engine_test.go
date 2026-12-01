package engine

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Two local peer orgs: one operator would hold two participants' admin keys.
const prodNet = `
apiVersion: fabricctl/v1
name: p
environment: production
hosts: [ { name: h1, address: localhost } ]
consensus: { placement: { allowUnsafe: true } }
ordererOrgs: [ { name: Ord, ca: { host: h1 }, orderers: { count: 4 } } ]
peerOrgs:
  - { name: Org1, ca: { host: h1 }, peers: [ { name: peer0 } ] }
  - { name: Org2, ca: { host: h1 }, peers: [ { name: peer0 } ] }
channels: [ { name: ch, peerOrgs: [Org1, Org2] } ]
`

func TestProductionRefusesSingleOperatorMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "network.yaml")
	if err := os.WriteFile(p, []byte(prodNet), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := Open(p, "", log, Options{}); !errors.Is(err, ErrSingleOperatorProduction) {
		t.Fatalf("mutating commands must be refused on production layouts, got %v", err)
	}
	e, err := Open(p, "", log, Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("read-only commands must work: %v", err)
	}
	_ = e.Close()

	dev := strings.Replace(prodNet, "environment: production", "environment: development", 1)
	if err := os.WriteFile(p, []byte(dev), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err = Open(p, "", log, Options{})
	if err != nil {
		t.Fatalf("development layouts run in single-operator mode: %v", err)
	}
	_ = e.Close()

	// One participant (one peer org + one orderer org), the other org external: allowed.
	single := strings.Replace(prodNet, "  - { name: Org2, ca: { host: h1 }, peers: [ { name: peer0 } ] }",
		"  - { name: Org2, external: true, definition: org2.json }", 1)
	if err := os.WriteFile(p, []byte(single), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err = Open(p, "", log, Options{})
	if err != nil {
		t.Fatalf("a single participant may operate a production network: %v", err)
	}
	_ = e.Close()
}
