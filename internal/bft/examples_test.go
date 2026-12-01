package bft_test

import (
	"path/filepath"
	"testing"

	"github.com/your-org/fabricctl/internal/bft"
	"github.com/your-org/fabricctl/internal/spec"
)

// The shipped examples must behave as documented under the placement-safety rules.
func TestExamplePlacement(t *testing.T) {
	cases := map[string]bool{ // example -> expected to be safe without override
		"multihost": true,
		"local":     false,
	}
	for name, safe := range cases {
		n, err := spec.Load(filepath.Join("..", "..", "examples", name, "network.yaml"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var os []bft.Orderer
		for _, o := range n.OrdererOrgs {
			for i, nd := range o.Orderers.Nodes {
				h := nd.Host
				if h == spec.Auto { // auto placement on local example: all on one machine anyway
					h = n.Hosts[i%len(n.Hosts)].Name
				}
				hs := n.Host(h)
				os = append(os, bft.Orderer{ID: nd.Name, Host: hs.PhysicalKey(), Zone: hs.Zone})
			}
		}
		vs, err := bft.Assess(os, n.Consensus.Placement.MaxOrderersPerHost, n.Consensus.Placement.MaxOrderersPerZone)
		if err != nil {
			t.Fatal(err)
		}
		if (len(vs) == 0) != safe {
			t.Errorf("%s: violations %v, expected safe=%v", name, vs, safe)
		}
		err = bft.Enforce(vs, bft.Override{Force: n.Consensus.Placement.AllowUnsafe, AllLocal: n.AllLocal(), NetworkName: n.Name})
		if err != nil {
			t.Errorf("%s: must be accepted as shipped: %v", name, err)
		}
	}
}
