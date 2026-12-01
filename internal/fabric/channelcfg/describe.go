package channelcfg

import (
	"fmt"
	"sort"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	mspa "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/protobuf/proto"
)

// Describe derives a human-readable list of changes FROM THE UPDATE BYTES and the signer's own
// copy of the current config. Signers review this before signing; it never relies on a
// description written by whoever produced the update.
func Describe(current *cb.Config, update *cb.ConfigUpdate) []string {
	var out []string
	var walk func(path string, w, c *cb.ConfigGroup)
	walk = func(path string, w, c *cb.ConfigGroup) {
		if c != nil && w.Version != c.Version {
			// Membership changes are visible only on groups whose version changed.
			for name := range c.Groups {
				if _, ok := w.Groups[name]; !ok {
					out = append(out, fmt.Sprintf("REMOVE %s/%s%s", path, name, mspSuffix(c.Groups[name])))
				}
			}
		}
		for name, wg := range w.Groups {
			cg := getGroup(c, name)
			if cg == nil {
				out = append(out, fmt.Sprintf("ADD    %s/%s%s", path, name, mspSuffix(wg)))
				continue
			}
			walk(path+"/"+name, wg, cg)
		}
		for k, wv := range w.Values {
			cv := getValue(c, k)
			if cv != nil && cv.Version == wv.Version {
				continue
			}
			out = append(out, describeValue(path, k, cv, wv)...)
		}
		for k, wp := range w.Policies {
			cp := getPolicy(c, k)
			if cp != nil && cp.Version == wp.Version {
				continue
			}
			verb := "MODIFY"
			if cp == nil {
				verb = "ADD   "
			}
			out = append(out, fmt.Sprintf("%s policy %s/%s", verb, path, k))
		}
	}
	if update.WriteSet != nil {
		walk("/Channel", update.WriteSet, current.ChannelGroup)
	}
	sort.Strings(out)
	if len(out) == 0 {
		out = []string{"(no effective change)"}
	}
	return out
}

func mspSuffix(g *cb.ConfigGroup) string {
	if g == nil || g.Values["MSP"] == nil {
		return ""
	}
	mc := &mspa.MSPConfig{}
	if proto.Unmarshal(g.Values["MSP"].Value, mc) != nil {
		return ""
	}
	fc := &mspa.FabricMSPConfig{}
	if proto.Unmarshal(mc.Config, fc) != nil {
		return ""
	}
	return " (MSP " + fc.Name + ")"
}

func describeValue(path, key string, cur, w *cb.ConfigValue) []string {
	verb := "MODIFY"
	if cur == nil {
		verb = "ADD   "
	}
	head := fmt.Sprintf("%s value %s/%s", verb, path, key)
	switch key {
	case "Orderers":
		before, after := &cb.Orderers{}, &cb.Orderers{}
		if cur != nil {
			_ = proto.Unmarshal(cur.Value, before)
		}
		_ = proto.Unmarshal(w.Value, after)
		lines := []string{fmt.Sprintf("%s: consenters %d -> %d", head, len(before.ConsenterMapping), len(after.ConsenterMapping))}
		had := map[uint32]*cb.Consenter{}
		for _, c := range before.ConsenterMapping {
			had[c.Id] = c
		}
		has := map[uint32]bool{}
		for _, c := range after.ConsenterMapping {
			has[c.Id] = true
			if had[c.Id] == nil {
				lines = append(lines, fmt.Sprintf("         + consenter ID %d %s:%d (%s)", c.Id, c.Host, c.Port, c.MspId))
			}
		}
		for id, c := range had {
			if !has[id] {
				lines = append(lines, fmt.Sprintf("         - consenter ID %d %s:%d (%s)", id, c.Host, c.Port, c.MspId))
			}
		}
		return lines
	case "AnchorPeers":
		ap := &pb.AnchorPeers{}
		_ = proto.Unmarshal(w.Value, ap)
		var s []string
		for _, a := range ap.AnchorPeers {
			s = append(s, fmt.Sprintf("%s:%d", a.Host, a.Port))
		}
		return []string{fmt.Sprintf("%s = %v", head, s)}
	case "Endpoints":
		ep := &cb.OrdererAddresses{}
		_ = proto.Unmarshal(w.Value, ep)
		return []string{fmt.Sprintf("%s = %v", head, ep.Addresses)}
	case "ConsensusType":
		return []string{head + " (SmartBFT options)"}
	}
	return []string{head}
}
