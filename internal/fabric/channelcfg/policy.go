package channelcfg

import (
	"fmt"
	"sort"
	"strings"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	mspa "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"
)

// This file determines which policies a config update must satisfy and whether a set of
// org-admin signatures satisfies them, following Fabric's rules:
//   - an element whose version changes must satisfy its CURRENT mod_policy;
//   - a group's relative mod_policy resolves against the group itself, a value's or policy's
//     against its containing group;
//   - new elements are authorised by their parent group's version change.
// Signers are org admins, so a signature from MSP X satisfies X.admin and X.member.

// RequiredPolicies returns the absolute policy paths an update must satisfy.
func RequiredPolicies(current *cb.Config, update *cb.ConfigUpdate) []string {
	set := map[string]bool{}
	var walk func(path string, w, r, c *cb.ConfigGroup)
	walk = func(path string, w, r, c *cb.ConfigGroup) {
		if c == nil {
			return // new group: authorised by the parent's version change
		}
		if r == nil || w.Version != r.Version {
			set[resolve(path, c.ModPolicy)] = true
		}
		for k, wv := range w.Values {
			cv := c.Values[k]
			if cv == nil {
				continue
			}
			if rv := getValue(r, k); rv == nil || wv.Version != rv.Version {
				set[resolve(path, cv.ModPolicy)] = true
			}
		}
		for k, wp := range w.Policies {
			cp := c.Policies[k]
			if cp == nil {
				continue
			}
			if rp := getPolicy(r, k); rp == nil || wp.Version != rp.Version {
				set[resolve(path, cp.ModPolicy)] = true
			}
		}
		for k, wg := range w.Groups {
			walk(path+"/"+k, wg, getGroup(r, k), c.Groups[k])
		}
	}
	if update.WriteSet != nil {
		walk("/Channel", update.WriteSet, update.ReadSet, current.ChannelGroup)
	}
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func getValue(g *cb.ConfigGroup, k string) *cb.ConfigValue {
	if g == nil {
		return nil
	}
	return g.Values[k]
}

func getPolicy(g *cb.ConfigGroup, k string) *cb.ConfigPolicy {
	if g == nil {
		return nil
	}
	return g.Policies[k]
}

func getGroup(g *cb.ConfigGroup, k string) *cb.ConfigGroup {
	if g == nil {
		return nil
	}
	return g.Groups[k]
}

func resolve(groupPath, modPolicy string) string {
	if strings.HasPrefix(modPolicy, "/") {
		return modPolicy
	}
	return groupPath + "/" + modPolicy
}

// groupAt returns the config group at an absolute path like /Channel/Application/Org1.
func groupAt(cfg *cb.Config, path string) *cb.ConfigGroup {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(parts) == 0 || parts[0] != "Channel" {
		return nil
	}
	g := cfg.ChannelGroup
	for _, p := range parts[1:] {
		if g == nil {
			return nil
		}
		g = g.Groups[p]
	}
	return g
}

// Satisfied reports whether admin signatures from signerMSPs satisfy the policy at path.
func Satisfied(cfg *cb.Config, path string, signerMSPs []string) (bool, error) {
	i := strings.LastIndex(path, "/")
	g := groupAt(cfg, path[:i])
	if g == nil {
		return false, fmt.Errorf("policy %s: group not found", path)
	}
	cp := g.Policies[path[i+1:]]
	if cp == nil || cp.Policy == nil {
		return false, fmt.Errorf("policy %s not found", path)
	}
	switch cb.Policy_PolicyType(cp.Policy.Type) {
	case cb.Policy_IMPLICIT_META:
		im := &cb.ImplicitMetaPolicy{}
		if err := proto.Unmarshal(cp.Policy.Value, im); err != nil {
			return false, err
		}
		names := make([]string, 0, len(g.Groups))
		for n := range g.Groups {
			names = append(names, n)
		}
		sort.Strings(names)
		ok := 0
		for _, n := range names {
			s, err := Satisfied(cfg, path[:i]+"/"+n+"/"+im.SubPolicy, signerMSPs)
			if err != nil {
				return false, err
			}
			if s {
				ok++
			}
		}
		switch im.Rule {
		case cb.ImplicitMetaPolicy_ANY:
			return ok >= 1, nil
		case cb.ImplicitMetaPolicy_ALL:
			return ok == len(names), nil
		default: // MAJORITY
			return ok > len(names)/2, nil
		}
	case cb.Policy_SIGNATURE:
		env := &cb.SignaturePolicyEnvelope{}
		if err := proto.Unmarshal(cp.Policy.Value, env); err != nil {
			return false, err
		}
		used := make([]bool, len(signerMSPs))
		return evalSig(env.Rule, env.Identities, signerMSPs, used), nil
	}
	return false, fmt.Errorf("policy %s has unsupported type %d", path, cp.Policy.Type)
}

func evalSig(rule *cb.SignaturePolicy, ids []*mspa.MSPPrincipal, signers []string, used []bool) bool {
	switch t := rule.Type.(type) {
	case *cb.SignaturePolicy_SignedBy:
		if int(t.SignedBy) >= len(ids) {
			return false
		}
		msp, ok := adminSatisfies(ids[t.SignedBy])
		if !ok {
			return false
		}
		for j, s := range signers {
			if !used[j] && s == msp {
				used[j] = true
				return true
			}
		}
		return false
	case *cb.SignaturePolicy_NOutOf_:
		n := 0
		for _, r := range t.NOutOf.Rules {
			snapshot := append([]bool(nil), used...)
			if evalSig(r, ids, signers, used) {
				n++
			} else {
				copy(used, snapshot)
			}
		}
		return n >= int(t.NOutOf.N)
	}
	return false
}

// adminSatisfies reports whether an org admin signature can satisfy the principal, and for
// which MSP.
func adminSatisfies(p *mspa.MSPPrincipal) (string, bool) {
	if p.PrincipalClassification != mspa.MSPPrincipal_ROLE {
		return "", false
	}
	role := &mspa.MSPRole{}
	if err := proto.Unmarshal(p.Principal, role); err != nil {
		return "", false
	}
	switch role.Role {
	case mspa.MSPRole_ADMIN, mspa.MSPRole_MEMBER:
		return role.MspIdentifier, true
	}
	return "", false
}

// Missing evaluates every required policy and returns the unsatisfied ones.
func Missing(cfg *cb.Config, update *cb.ConfigUpdate, signerMSPs []string) ([]string, error) {
	var out []string
	for _, p := range RequiredPolicies(cfg, update) {
		ok, err := Satisfied(cfg, p, signerMSPs)
		if err != nil {
			return nil, err
		}
		if !ok {
			out = append(out, p)
		}
	}
	return out, nil
}

// AdminMSPsOf lists the MSP IDs whose admins appear in a policy (to tell operators who could
// sign). Implicit-meta policies expand to their sub-groups.
func AdminMSPsOf(cfg *cb.Config, path string) []string {
	i := strings.LastIndex(path, "/")
	g := groupAt(cfg, path[:i])
	if g == nil {
		return nil
	}
	cp := g.Policies[path[i+1:]]
	if cp == nil || cp.Policy == nil {
		return nil
	}
	set := map[string]bool{}
	switch cb.Policy_PolicyType(cp.Policy.Type) {
	case cb.Policy_IMPLICIT_META:
		im := &cb.ImplicitMetaPolicy{}
		_ = proto.Unmarshal(cp.Policy.Value, im)
		for n := range g.Groups {
			for _, m := range AdminMSPsOf(cfg, path[:i]+"/"+n+"/"+im.SubPolicy) {
				set[m] = true
			}
		}
	case cb.Policy_SIGNATURE:
		env := &cb.SignaturePolicyEnvelope{}
		_ = proto.Unmarshal(cp.Policy.Value, env)
		for _, id := range env.Identities {
			if m, ok := adminSatisfies(id); ok {
				set[m] = true
			}
		}
	}
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}
