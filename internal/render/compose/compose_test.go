package compose

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/render"
)

func TestRenderIsValidAndDeterministic(t *testing.T) {
	nodes := []nodespec.NodeSpec{
		{
			Service: "n-org1-peer0", NodeID: "Org1/peer0", Kind: "peer", Image: "img@sha256:abc",
			Env:    map[string]string{"B": "2", "A": `has "quotes" and $dollar`},
			Ports:  []nodespec.PortMap{{Host: 7101, Container: 7101}},
			Mounts: []nodespec.Mount{{Source: "/data/msp", Target: "/msp", ReadOnly: true}, {Source: "n-org1-peer0-data", Target: "/var"}},
			Health: nodespec.HTTPHealth(9443),
		},
		{Service: "n-org1-cc", NodeID: "Org1/cc", Kind: "chaincode", Image: "cc:1", NetworkAliases: []string{"alias"}},
	}
	t1 := render.Target{Network: "n", Host: "h1", Project: "n-h1", Nodes: nodes}
	out1, err := Renderer{}.Render(t1)
	if err != nil {
		t.Fatal(err)
	}
	t1.Nodes = []nodespec.NodeSpec{nodes[1], nodes[0]}
	out2, _ := Renderer{}.Render(t1)
	if string(out1) != string(out2) {
		t.Fatal("output must not depend on input order")
	}
	var doc struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
			Volumes     []string          `yaml:"volumes"`
		} `yaml:"services"`
		Volumes map[string]any `yaml:"volumes"`
	}
	if err := yaml.Unmarshal(out1, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Services["n-org1-peer0"].Environment["A"] != `has "quotes" and $dollar` {
		t.Fatalf("env not preserved: %q", doc.Services["n-org1-peer0"].Environment["A"])
	}
	if _, ok := doc.Volumes["n-org1-peer0-data"]; !ok || len(doc.Volumes) != 1 {
		t.Fatalf("named volumes: %v", doc.Volumes)
	}
	if !strings.Contains(string(out1), "host.docker.internal:host-gateway") {
		t.Fatal("extra_hosts mapping missing")
	}
}

func TestDuplicateServiceRejected(t *testing.T) {
	n := nodespec.NodeSpec{Service: "dup", Image: "x"}
	if _, err := (Renderer{}).Render(render.Target{Nodes: []nodespec.NodeSpec{n, n}}); err == nil {
		t.Fatal("expected duplicate error")
	}
}
