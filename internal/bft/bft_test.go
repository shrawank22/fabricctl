package bft

import (
	"errors"
	"strings"
	"testing"
)

func TestQuorumMatchesFabric(t *testing.T) {
	// Expected values from Fabric's policies.ComputeBFTQuorum: ceil((n+f+1)/2).
	cases := []struct{ n, f, q int }{
		{1, 0, 1}, {3, 0, 2}, {4, 1, 3}, {5, 1, 4}, {6, 1, 4}, {7, 2, 5}, {10, 3, 7}, {13, 4, 9},
	}
	for _, c := range cases {
		if Faults(c.n) != c.f || Quorum(c.n) != c.q {
			t.Errorf("n=%d: got f=%d q=%d, want f=%d q=%d", c.n, Faults(c.n), Quorum(c.n), c.f, c.q)
		}
	}
}

func TestCheckRemove(t *testing.T) {
	if CheckRemove(4) == nil {
		t.Fatal("removing from 4 must be refused")
	}
	if err := CheckRemove(5); err != nil {
		t.Fatal(err)
	}
}

func TestTransitionWarning(t *testing.T) {
	if TransitionWarning(4) == "" {
		t.Fatal("4->5 reduces fault tolerance during catch-up; expected a warning")
	}
	if w := TransitionWarning(6); w != "" {
		t.Fatalf("6->7: quorum 5 of 6 live keeps f=1, unexpected warning %q", w)
	}
}

func TestAssess(t *testing.T) {
	spread := []Orderer{{"o1", "h1", "a", ""}, {"o2", "h2", "b", ""}, {"o3", "h3", "c", ""}, {"o4", "h4", "d", ""}}
	vs, err := Assess(spread, "f", "f")
	if err != nil || len(vs) != 0 {
		t.Fatalf("spread layout: %v %v", vs, err)
	}
	twoHosts := []Orderer{{"o1", "h1", "", ""}, {"o2", "h1", "", ""}, {"o3", "h2", "", ""}, {"o4", "h2", "", ""}}
	vs, _ = Assess(twoHosts, "f", "f")
	if len(vs) != 2 || vs[0].Name != "h1" {
		t.Fatalf("expected two host violations, got %v", vs)
	}
	sameZone := []Orderer{{"o1", "h1", "a", ""}, {"o2", "h2", "a", ""}, {"o3", "h3", "b", ""}, {"o4", "h4", "c", ""}}
	vs, _ = Assess(sameZone, "f", "f")
	if len(vs) != 1 || vs[0].Kind != "zone" {
		t.Fatalf("expected one zone violation, got %v", vs)
	}
	vs, _ = Assess(twoHosts, "2", "f")
	if len(vs) != 0 {
		t.Fatalf("explicit limit 2 should allow 2 per host: %v", vs)
	}
}

func TestAssessOrgs(t *testing.T) {
	one := []Orderer{{"o1", "h1", "", "A"}, {"o2", "h2", "", "A"}, {"o3", "h3", "", "A"}, {"o4", "h4", "", "A"}}
	vs, err := AssessOrgs(one, "f")
	if err != nil || len(vs) != 1 || vs[0].Kind != "org" || vs[0].Name != "A" {
		t.Fatalf("single orderer org must be flagged: %v %v", vs, err)
	}
	four := []Orderer{{"o1", "h1", "", "A"}, {"o2", "h2", "", "B"}, {"o3", "h3", "", "C"}, {"o4", "h4", "", "D"}}
	if vs, _ := AssessOrgs(four, "f"); len(vs) != 0 {
		t.Fatalf("one orderer per org is decentralised: %v", vs)
	}
	// n=7, f=2: two orgs with two orderers each plus three singles is fine; three in one org is not.
	seven := []Orderer{{"1", "", "", "A"}, {"2", "", "", "A"}, {"3", "", "", "B"}, {"4", "", "", "B"}, {"5", "", "", "C"}, {"6", "", "", "D"}, {"7", "", "", "E"}}
	if vs, _ := AssessOrgs(seven, "f"); len(vs) != 0 {
		t.Fatalf("n=7 tolerates 2 per org: %v", vs)
	}
	seven[2].Org = "A"
	if vs, _ := AssessOrgs(seven, "f"); len(vs) != 1 {
		t.Fatalf("3 of 7 in one org exceeds f=2: %v", vs)
	}
	if !strings.Contains(TrustBanner(vs), "NOT DECENTRALISED") {
		t.Fatal("banner")
	}
}

func TestEnforceOverrideRules(t *testing.T) {
	vs := []Violation{{Kind: "host", Name: "h1", Orderers: []string{"o1", "o2"}, Limit: 1}}

	if err := Enforce(nil, Override{}); err != nil {
		t.Fatal("no violations must pass")
	}
	if err := Enforce(vs, Override{}); err == nil {
		t.Fatal("violations without override must fail")
	}
	if err := Enforce(vs, Override{Force: true, AllLocal: true}); err != nil {
		t.Fatalf("local + force must pass: %v", err)
	}
	remote := Override{Force: true, NetworkName: "prod"}
	if err := Enforce(vs, remote); err == nil || !strings.Contains(err.Error(), "--confirm-unsafe-placement") {
		t.Fatalf("remote + force without confirmation must fail: %v", err)
	}
	remote.ConfirmToken = "wrong"
	if Enforce(vs, remote) == nil {
		t.Fatal("wrong token must fail")
	}
	remote.ConfirmToken = "prod"
	if err := Enforce(vs, remote); err != nil {
		t.Fatal(err)
	}
	ask := Override{Force: true, NetworkName: "prod", InteractiveAsk: func(string) (string, error) { return "prod\n", nil }}
	if err := Enforce(vs, ask); err != nil {
		t.Fatal(err)
	}
	ask.InteractiveAsk = func(string) (string, error) { return "", errors.New("eof") }
	if Enforce(vs, ask) == nil {
		t.Fatal("failed prompt must fail")
	}
	if !strings.Contains(Banner(vs), "NOT BYZANTINE FAULT TOLERANT") {
		t.Fatal("banner must be loud")
	}
}
