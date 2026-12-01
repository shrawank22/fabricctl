package scaffold

import (
	"strings"
	"testing"

	"github.com/your-org/fabricctl/internal/spec"
)

func TestLayoutsAreValid(t *testing.T) {
	cases := map[string]Options{
		"local":         {Name: "demo", Orgs: 2, Channel: "main", Chaincode: "assets"},
		"multihost":     {Name: "prod", Orgs: 3, Channel: "main", Chaincode: "assets", Hosts: []string{"a.example", "b.example", "c.example", "d.example"}, SSHUser: "fabric"},
		"decentralized": {Name: "consortium", Orgs: 4, Channel: "trade", Chaincode: "assets", Decentralized: true},
	}
	for name, o := range cases {
		files, err := Render(o)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		n, err := spec.Parse(files["network.yaml"])
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(n.PeerOrgs) != o.Orgs || n.Channels[0].Name != o.Channel {
			t.Fatalf("%s: unexpected spec %+v", name, n)
		}
		for _, f := range []string{"chaincode/main.go", "chaincode/contract.go", "chaincode/go.mod", "chaincode/Dockerfile", "README.md", ".gitignore"} {
			if len(files[f]) == 0 {
				t.Fatalf("%s: %s missing", name, f)
			}
		}
		if !strings.Contains(string(files["chaincode/go.mod"]), "module "+o.Name+"/chaincode") {
			t.Fatalf("%s: go.mod module", name)
		}
	}
}

func TestDecentralizedLayout(t *testing.T) {
	files, _ := Render(Options{Name: "c", Orgs: 4, Channel: "ch", Chaincode: "cc", Decentralized: true})
	n, _ := spec.Parse(files["network.yaml"])
	if len(n.OrdererOrgs) != 4 {
		t.Fatalf("each org must run its own orderer org, got %d", len(n.OrdererOrgs))
	}
	if _, err := Render(Options{Name: "c", Orgs: 3, Channel: "ch", Chaincode: "cc", Decentralized: true}); err == nil {
		t.Fatal("3 orgs cannot provide n >= 4 independent orderers")
	}
}
