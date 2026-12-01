// Package bft encodes the SmartBFT rules fabricctl enforces: quorum math, minimum consenter
// set size, and placement safety (no single host or zone may hold more than f orderers).
package bft

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// MinConsenters is the smallest consenter set tolerating one Byzantine fault.
const MinConsenters = 4

// Faults returns f, the number of faulty consenters an n-node set tolerates (n >= 3f+1).
func Faults(n int) int {
	if n < 1 {
		return 0
	}
	return (n - 1) / 3
}

// Quorum returns the SmartBFT quorum size, identical to Fabric's policies.ComputeBFTQuorum.
func Quorum(n int) int {
	f := Faults(n)
	return int(math.Ceil(float64(n+f+1) / 2))
}

// Summary is the human summary printed after every consenter-set change.
type Summary struct {
	N, F, Quorum int
}

func Summarize(n int) Summary { return Summary{N: n, F: Faults(n), Quorum: Quorum(n)} }

func (s Summary) String() string {
	return fmt.Sprintf("consenters n=%d, quorum=%d: tolerates f=%d Byzantine orderer(s); ordering continues with up to %d orderer(s) down",
		s.N, s.Quorum, s.F, s.N-s.Quorum)
}

// CheckRemove refuses removals that would drop the set below MinConsenters.
func CheckRemove(current int) error {
	if current-1 < MinConsenters {
		return fmt.Errorf("refusing to remove orderer: consenter set would drop to %d, SmartBFT requires at least %d (n >= 3f+1, f >= 1)",
			current-1, MinConsenters)
	}
	return nil
}

// TransitionWarning describes the reduced fault tolerance while a newly added consenter has
// not caught up yet (e.g. 4 -> 5 raises quorum to 4 while f stays 1).
func TransitionWarning(before int) string {
	after := Summarize(before + 1)
	live := before // the new node does not participate until it has caught up
	slack := live - after.Quorum
	if slack >= Faults(before) {
		return ""
	}
	return fmt.Sprintf("while the new orderer catches up, quorum is %d of %d live consenters: the network tolerates %d failure(s) instead of %d",
		after.Quorum, live, max(slack, 0), Faults(before))
}

// Orderer is the minimal view of an orderer needed for placement decisions.
type Orderer struct {
	ID   string
	Host string
	Zone string
	Org  string // operating organization (trust domain)
}

// Limit parses a placement limit ("f" or an integer) for a consenter set of size n.
func Limit(v string, n int) (int, error) {
	if v == "" || v == "f" {
		return max(Faults(n), 1), nil
	}
	i, err := strconv.Atoi(v)
	if err != nil || i < 1 {
		return 0, fmt.Errorf("invalid placement limit %q", v)
	}
	return i, nil
}

// Violation is a host, zone or org that holds too many orderers.
type Violation struct {
	Kind     string // "host" | "zone" | "org"
	Name     string
	Orderers []string
	Limit    int
}

func (v Violation) String() string {
	if v.Kind == "org" {
		return fmt.Sprintf("org %q operates %d orderers (%s), limit %d: that single organization can halt or subvert ordering",
			v.Name, len(v.Orderers), strings.Join(v.Orderers, ", "), v.Limit)
	}
	return fmt.Sprintf("%s %q holds %d orderers (%s), limit %d: losing it breaks BFT quorum",
		v.Kind, v.Name, len(v.Orderers), strings.Join(v.Orderers, ", "), v.Limit)
}

// Assess returns every host/zone that exceeds its limit (failure-domain concentration).
func Assess(orderers []Orderer, hostLimit, zoneLimit string) ([]Violation, error) {
	n := len(orderers)
	hl, err := Limit(hostLimit, n)
	if err != nil {
		return nil, err
	}
	zl, err := Limit(zoneLimit, n)
	if err != nil {
		return nil, err
	}
	byHost, byZone := map[string][]string{}, map[string][]string{}
	for _, o := range orderers {
		byHost[o.Host] = append(byHost[o.Host], o.ID)
		if o.Zone != "" {
			byZone[o.Zone] = append(byZone[o.Zone], o.ID)
		}
	}
	var out []Violation
	collect := func(kind string, m map[string][]string, limit int) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if len(m[k]) > limit {
				ids := append([]string(nil), m[k]...)
				sort.Strings(ids)
				out = append(out, Violation{Kind: kind, Name: k, Orderers: ids, Limit: limit})
			}
		}
	}
	collect("host", byHost, hl)
	collect("zone", byZone, zl)
	return out, nil
}

// AssessOrgs returns every org operating more than limit orderers (trust concentration).
// With one org above f, BFT protects against machine failures but not against that org.
func AssessOrgs(orderers []Orderer, orgLimit string) ([]Violation, error) {
	l, err := Limit(orgLimit, len(orderers))
	if err != nil {
		return nil, err
	}
	byOrg := map[string][]string{}
	for _, o := range orderers {
		byOrg[o.Org] = append(byOrg[o.Org], o.ID)
	}
	var out []Violation
	orgs := make([]string, 0, len(byOrg))
	for k := range byOrg {
		orgs = append(orgs, k)
	}
	sort.Strings(orgs)
	for _, k := range orgs {
		if len(byOrg[k]) > l {
			ids := append([]string(nil), byOrg[k]...)
			sort.Strings(ids)
			out = append(out, Violation{Kind: "org", Name: k, Orderers: ids, Limit: l})
		}
	}
	return out, nil
}

// TrustBanner warns about orderer orgs operating more than f consenters.
func TrustBanner(vs []Violation) string {
	var b strings.Builder
	line := strings.Repeat("~", 78)
	b.WriteString(line + "\n")
	b.WriteString("~~  NOTE: ORDERING IS NOT DECENTRALISED\n")
	for _, v := range vs {
		b.WriteString("~~  - " + v.String() + "\n")
	}
	b.WriteString("~~  Spreading hosts gives crash tolerance, not protection from the operating org.\n")
	b.WriteString("~~  Use several orderer orgs, each running at most f orderers. Refused in production.\n")
	b.WriteString(line + "\n")
	return b.String()
}

// Override describes how the operator acknowledged an unsafe layout.
type Override struct {
	Force          bool   // --force or consensus.placement.allowUnsafe
	AllLocal       bool   // every host is the admin machine
	NetworkName    string // the confirmation token for non-local layouts
	ConfirmToken   string // --confirm-unsafe-placement value
	InteractiveAsk func(prompt string) (string, error)
}

// Banner is the loud warning printed whenever an unsafe layout is accepted.
func Banner(vs []Violation) string {
	var b strings.Builder
	line := strings.Repeat("!", 78)
	b.WriteString(line + "\n")
	b.WriteString("!!  WARNING: THIS LAYOUT IS NOT BYZANTINE FAULT TOLERANT\n")
	for _, v := range vs {
		b.WriteString("!!  - " + v.String() + "\n")
	}
	b.WriteString("!!  A single host/zone failure will halt ordering on every channel.\n")
	b.WriteString("!!  Acceptable for local development and tests only.\n")
	b.WriteString(line + "\n")
	return b.String()
}

// Enforce applies the approved override rules:
//   - no violations: ok;
//   - violations without override: error;
//   - override on an all-local layout: ok (caller prints Banner);
//   - override with any non-local host: additionally requires the network name, either via
//     ConfirmToken or typed interactively. --yes never satisfies this.
func Enforce(vs []Violation, o Override) error {
	if len(vs) == 0 {
		return nil
	}
	msgs := make([]string, len(vs))
	for i, v := range vs {
		msgs[i] = "  - " + v.String()
	}
	detail := strings.Join(msgs, "\n")
	if !o.Force {
		return fmt.Errorf("unsafe orderer placement:\n%s\nspread orderers across more hosts/zones, or set consensus.placement.allowUnsafe / --force for dev layouts", detail)
	}
	if o.AllLocal {
		return nil
	}
	if o.ConfirmToken != "" {
		if o.ConfirmToken != o.NetworkName {
			return fmt.Errorf("--confirm-unsafe-placement must equal the network name %q", o.NetworkName)
		}
		return nil
	}
	if o.InteractiveAsk == nil {
		return fmt.Errorf("unsafe placement on non-local hosts requires --confirm-unsafe-placement=%s in addition to --force:\n%s", o.NetworkName, detail)
	}
	got, err := o.InteractiveAsk(fmt.Sprintf("Non-local hosts with a non fault-tolerant layout. Type the network name (%s) to continue: ", o.NetworkName))
	if err != nil {
		return err
	}
	if strings.TrimSpace(got) != o.NetworkName {
		return fmt.Errorf("confirmation did not match network name; aborting")
	}
	return nil
}
