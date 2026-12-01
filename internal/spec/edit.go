package spec

import (
	"bytes"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Editor applies topology changes to network.yaml at the YAML node level, so comments and
// layout of the operator's file survive `org add`, `peer remove`, etc.
type Editor struct {
	path string
	orig []byte
	doc  yaml.Node
}

// OpenEditor parses network.yaml for editing.
func OpenEditor(path string) (*Editor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	ed := &Editor{path: path, orig: data}
	if err := yaml.Unmarshal(data, &ed.doc); err != nil {
		return nil, err
	}
	if len(ed.doc.Content) == 0 || ed.doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: top level must be a mapping", path)
	}
	return ed, nil
}

func (ed *Editor) root() *yaml.Node { return ed.doc.Content[0] }

// Bytes renders the edited document.
func (ed *Editor) Bytes() ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&ed.doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	// yaml.v3 normalises layout; restore the operator's style so edits produce small diffs.
	out := buf.Bytes()
	if spacedFlowStyle(ed.orig) {
		out = spaceFlowMappings(out)
	}
	if bytes.Contains(ed.orig, []byte("[ {")) {
		out = bytes.ReplaceAll(bytes.ReplaceAll(out, []byte("[{ "), []byte("[ { ")), []byte(" }]"), []byte(" } ]"))
	}
	return restoreOriginalLines(ed.orig, restoreBlankLines(ed.orig, out)), nil
}

// restoreOriginalLines replaces every output line that differs from a unique original line
// only in whitespace (e.g. aligned inline comments) with the original line verbatim.
func restoreOriginalLines(orig, out []byte) []byte {
	// Compare without any whitespace: `[ { a: b } ]` and `[{ a: b }]` are the same line.
	norm := func(s string) string { return strings.Join(strings.Fields(s), "") }
	byNorm := map[string]string{}
	dup := map[string]bool{}
	for _, l := range strings.Split(string(orig), "\n") {
		k := norm(l)
		if prev, ok := byNorm[k]; ok && prev != l {
			dup[k] = true
		}
		byNorm[k] = l
	}
	lines := strings.Split(string(out), "\n")
	for i, l := range lines {
		if o, ok := byNorm[norm(l)]; ok && !dup[norm(l)] && leadingSpaces(o) == leadingSpaces(l) {
			lines[i] = o
		}
	}
	return []byte(strings.Join(lines, "\n"))
}

func leadingSpaces(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

// spacedFlowStyle reports whether the file writes flow mappings as `{ a: b }` (rather than
// yaml.v3's `{a: b}`).
func spacedFlowStyle(src []byte) bool {
	return bytes.Count(src, []byte("{ ")) > bytes.Count(src, []byte("{"))/2
}

// spaceFlowMappings turns `{a: b}` into `{ a: b }` outside quoted strings and comments.
func spaceFlowMappings(src []byte) []byte {
	lines := strings.Split(string(src), "\n")
	for i, line := range lines {
		var b strings.Builder
		var quote rune
		rs := []rune(line)
		for j, r := range rs {
			switch {
			case quote != 0:
				if r == quote {
					quote = 0
				}
			case r == '"' || r == '\'':
				quote = r
			case r == '#' && (j == 0 || rs[j-1] == ' '):
				b.WriteString(string(rs[j:]))
				lines[i] = b.String()
				goto next
			case r == '}' && j > 0 && rs[j-1] != ' ' && rs[j-1] != '{':
				b.WriteRune(' ')
			}
			b.WriteRune(r)
			if quote == 0 && r == '{' && j+1 < len(rs) && rs[j+1] != ' ' && rs[j+1] != '}' {
				b.WriteRune(' ')
			}
		}
		lines[i] = b.String()
	next:
	}
	return []byte(strings.Join(lines, "\n"))
}

// restoreBlankLines re-inserts the blank lines that preceded top-level keys in the original
// file (before the key's head comments, if any). yaml.v3 drops all blank lines.
func restoreBlankLines(orig, out []byte) []byte {
	keys := map[string]bool{}
	ol := strings.Split(string(orig), "\n")
	for i, line := range ol {
		if !isTopLevelKey(line) {
			continue
		}
		j := i - 1
		for j >= 0 && strings.HasPrefix(ol[j], "#") {
			j--
		}
		if j >= 0 && strings.TrimSpace(ol[j]) == "" {
			keys[topKey(line)] = true
		}
	}
	nl := strings.Split(string(out), "\n")
	var res []string
	for i, line := range nl {
		if isTopLevelKey(line) && keys[topKey(line)] {
			// Insert above the key's head-comment block.
			k := len(res)
			for k > 0 && strings.HasPrefix(res[k-1], "#") {
				k--
			}
			if k > 0 && strings.TrimSpace(res[k-1]) != "" {
				res = append(res[:k], append([]string{""}, res[k:]...)...)
			}
		}
		res = append(res, nl[i])
	}
	return []byte(strings.Join(res, "\n"))
}

func isTopLevelKey(line string) bool {
	return len(line) > 0 && line[0] != ' ' && line[0] != '#' && line[0] != '-' && strings.Contains(line, ":")
}

func topKey(line string) string { return line[:strings.Index(line, ":")] }

// Save validates the result (it must still parse as a valid network) and writes it
// atomically, keeping a .bak of the previous version.
func (ed *Editor) Save() error {
	out, err := ed.Bytes()
	if err != nil {
		return err
	}
	if _, err := Parse(out); err != nil {
		return fmt.Errorf("edited network.yaml would be invalid: %w", err)
	}
	if prev, err := os.ReadFile(ed.path); err == nil {
		if err := os.WriteFile(ed.path+".bak", prev, 0o600); err != nil { //nolint:gosec // G703: operator's own network.yaml path
			return err
		}
	}
	tmp := ed.path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil { //nolint:gosec // network.yaml holds no secrets
		return err
	}
	return os.Rename(tmp, ed.path)
}

func mapGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// mapEnsure returns the value of key, creating it with the given kind if missing.
func mapEnsure(m *yaml.Node, key string, kind yaml.Kind) *yaml.Node {
	if v := mapGet(m, key); v != nil {
		return v
	}
	k := &yaml.Node{Kind: yaml.ScalarNode, Value: key}
	v := &yaml.Node{Kind: kind}
	switch kind {
	case yaml.SequenceNode:
		v.Tag = "!!seq"
	case yaml.MappingNode:
		v.Tag = "!!map"
	}
	m.Content = append(m.Content, k, v)
	return v
}

// seqFindByName returns the index of the element whose "name" equals name.
func seqFindByName(s *yaml.Node, name string) int {
	if s == nil {
		return -1
	}
	for i, el := range s.Content {
		if n := mapGet(el, "name"); n != nil && n.Value == name {
			return i
		}
	}
	return -1
}

func toNode(v any) (*yaml.Node, error) {
	var n yaml.Node
	if err := n.Encode(v); err != nil {
		return nil, err
	}
	return &n, nil
}

func (ed *Editor) peerOrg(org string) (*yaml.Node, error) {
	orgs := mapGet(ed.root(), "peerOrgs")
	i := seqFindByName(orgs, org)
	if i < 0 {
		return nil, fmt.Errorf("peer org %q not found in network.yaml", org)
	}
	return orgs.Content[i], nil
}

// AddPeer appends a peer to an org.
func (ed *Editor) AddPeer(org string, p Node) error {
	o, err := ed.peerOrg(org)
	if err != nil {
		return err
	}
	peers := mapEnsure(o, "peers", yaml.SequenceNode)
	if seqFindByName(peers, p.Name) >= 0 {
		return fmt.Errorf("peer %s/%s already exists", org, p.Name)
	}
	n, err := toNode(p)
	if err != nil {
		return err
	}
	n.Style = yaml.FlowStyle
	peers.Content = append(peers.Content, n)
	return nil
}

// RemovePeer deletes a peer from an org.
func (ed *Editor) RemovePeer(org, name string) error {
	o, err := ed.peerOrg(org)
	if err != nil {
		return err
	}
	peers := mapGet(o, "peers")
	i := seqFindByName(peers, name)
	if i < 0 {
		return fmt.Errorf("peer %s/%s not found in network.yaml", org, name)
	}
	peers.Content = append(peers.Content[:i], peers.Content[i+1:]...)
	return nil
}

// SetAnchor marks exactly the named peer of an org as anchor.
func (ed *Editor) SetAnchor(org, name string) error {
	o, err := ed.peerOrg(org)
	if err != nil {
		return err
	}
	for _, p := range mapGet(o, "peers").Content {
		isTarget := mapGet(p, "name").Value == name
		if a := mapGet(p, "anchor"); a != nil {
			a.Value = fmt.Sprint(isTarget)
			a.Tag = "!!bool"
		} else if isTarget {
			p.Content = append(p.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "anchor"}, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		}
	}
	return nil
}

// AddPeerOrg appends an org and adds it to the given channels.
func (ed *Editor) AddPeerOrg(o PeerOrg, channels []string) error {
	orgs := mapEnsure(ed.root(), "peerOrgs", yaml.SequenceNode)
	if seqFindByName(orgs, o.Name) >= 0 {
		return fmt.Errorf("peer org %q already exists", o.Name)
	}
	n, err := toNode(o)
	if err != nil {
		return err
	}
	for _, p := range mapGet(n, "peers").Content {
		p.Style = yaml.FlowStyle
	}
	if ca := mapGet(n, "ca"); ca != nil {
		ca.Style = yaml.FlowStyle
	}
	orgs.Content = append(orgs.Content, n)
	return ed.setChannelMembership(o.Name, channels, true)
}

// RemovePeerOrg deletes an org and its channel memberships.
func (ed *Editor) RemovePeerOrg(name string) error {
	orgs := mapGet(ed.root(), "peerOrgs")
	i := seqFindByName(orgs, name)
	if i < 0 {
		return fmt.Errorf("peer org %q not found", name)
	}
	orgs.Content = append(orgs.Content[:i], orgs.Content[i+1:]...)
	var all []string
	for _, ch := range mapGet(ed.root(), "channels").Content {
		all = append(all, mapGet(ch, "name").Value)
	}
	return ed.setChannelMembership(name, all, false)
}

func (ed *Editor) setChannelMembership(org string, channels []string, member bool) error {
	chs := mapGet(ed.root(), "channels")
	for _, chName := range channels {
		i := seqFindByName(chs, chName)
		if i < 0 {
			return fmt.Errorf("channel %q not found", chName)
		}
		list := mapEnsure(chs.Content[i], "peerOrgs", yaml.SequenceNode)
		idx := -1
		for j, v := range list.Content {
			if v.Value == org {
				idx = j
			}
		}
		switch {
		case member && idx < 0:
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: org})
		case !member && idx >= 0:
			list.Content = append(list.Content[:idx], list.Content[idx+1:]...)
		}
	}
	return nil
}

func (ed *Editor) ordererOrg(org string) (*yaml.Node, error) {
	orgs := mapGet(ed.root(), "ordererOrgs")
	i := seqFindByName(orgs, org)
	if i < 0 {
		return nil, fmt.Errorf("orderer org %q not found in network.yaml", org)
	}
	return orgs.Content[i], nil
}

// ordererNodes returns the explicit node list of an orderer org, expanding the
// `count: N` shorthand (orderer1..N) the first time an individual orderer is edited.
func (ed *Editor) ordererNodes(org string) (*yaml.Node, error) {
	o, err := ed.ordererOrg(org)
	if err != nil {
		return nil, err
	}
	ords := mapEnsure(o, "orderers", yaml.MappingNode)
	ords.Style = 0
	nodes := mapEnsure(ords, "nodes", yaml.SequenceNode)
	if c := mapGet(ords, "count"); c != nil {
		var count int
		if _, err := fmt.Sscanf(c.Value, "%d", &count); err != nil {
			return nil, fmt.Errorf("orderer org %s: invalid count %q", org, c.Value)
		}
		if len(nodes.Content) == 0 {
			for i := 1; i <= count; i++ {
				n, err := toNode(Node{Name: fmt.Sprintf("orderer%d", i), Host: Auto})
				if err != nil {
					return nil, err
				}
				n.Style = yaml.FlowStyle
				nodes.Content = append(nodes.Content, n)
			}
		}
		for i := 0; i+1 < len(ords.Content); i += 2 {
			if ords.Content[i].Value == "count" {
				ords.Content = append(ords.Content[:i], ords.Content[i+2:]...)
				break
			}
		}
	}
	return nodes, nil
}

// AddOrderer appends an orderer to an orderer org.
func (ed *Editor) AddOrderer(org string, nd Node) error {
	nodes, err := ed.ordererNodes(org)
	if err != nil {
		return err
	}
	if seqFindByName(nodes, nd.Name) >= 0 {
		return fmt.Errorf("orderer %s/%s already exists", org, nd.Name)
	}
	n, err := toNode(nd)
	if err != nil {
		return err
	}
	n.Style = yaml.FlowStyle
	nodes.Content = append(nodes.Content, n)
	return nil
}

// RemoveOrderer deletes an orderer from an orderer org.
func (ed *Editor) RemoveOrderer(org, name string) error {
	nodes, err := ed.ordererNodes(org)
	if err != nil {
		return err
	}
	i := seqFindByName(nodes, name)
	if i < 0 {
		return fmt.Errorf("orderer %s/%s not found in network.yaml", org, name)
	}
	nodes.Content = append(nodes.Content[:i], nodes.Content[i+1:]...)
	return nil
}

// AddOrdererOrg appends an orderer org and adds it to the channels' ordererOrgs.
func (ed *Editor) AddOrdererOrg(o OrdererOrg, channels []string) error {
	orgs := mapEnsure(ed.root(), "ordererOrgs", yaml.SequenceNode)
	if seqFindByName(orgs, o.Name) >= 0 {
		return fmt.Errorf("orderer org %q already exists", o.Name)
	}
	n, err := toNode(o)
	if err != nil {
		return err
	}
	if ca := mapGet(n, "ca"); ca != nil {
		ca.Style = yaml.FlowStyle
	}
	if nodes := mapGet(mapGet(n, "orderers"), "nodes"); nodes != nil {
		for _, c := range nodes.Content {
			c.Style = yaml.FlowStyle
		}
	}
	orgs.Content = append(orgs.Content, n)
	return ed.setOrdererMembership(o.Name, channels, true)
}

// RemoveOrdererOrg deletes an orderer org and its channel memberships.
func (ed *Editor) RemoveOrdererOrg(name string) error {
	orgs := mapGet(ed.root(), "ordererOrgs")
	i := seqFindByName(orgs, name)
	if i < 0 {
		return fmt.Errorf("orderer org %q not found", name)
	}
	orgs.Content = append(orgs.Content[:i], orgs.Content[i+1:]...)
	var all []string
	for _, ch := range mapGet(ed.root(), "channels").Content {
		all = append(all, mapGet(ch, "name").Value)
	}
	return ed.setOrdererMembership(name, all, false)
}

// setOrdererMembership edits channels' ordererOrgs. A channel without an explicit list
// (meaning "all orderer orgs") first gets the explicit list of the current orgs.
func (ed *Editor) setOrdererMembership(org string, channels []string, member bool) error {
	chs := mapGet(ed.root(), "channels")
	var current []string
	for _, o := range mapGet(ed.root(), "ordererOrgs").Content {
		if n := mapGet(o, "name"); n != nil && n.Value != org {
			current = append(current, n.Value)
		}
	}
	for _, chName := range channels {
		i := seqFindByName(chs, chName)
		if i < 0 {
			return fmt.Errorf("channel %q not found", chName)
		}
		list := mapGet(chs.Content[i], "ordererOrgs")
		if list == nil {
			list = mapEnsure(chs.Content[i], "ordererOrgs", yaml.SequenceNode)
			list.Style = yaml.FlowStyle
			for _, o := range current {
				list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: o})
			}
		}
		idx := -1
		for j, v := range list.Content {
			if v.Value == org {
				idx = j
			}
		}
		switch {
		case member && idx < 0:
			list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: org})
		case !member && idx >= 0:
			list.Content = append(list.Content[:idx], list.Content[idx+1:]...)
		}
	}
	return nil
}

// AddExternalOrg registers an org operated by another party (public definition only).
func (ed *Editor) AddExternalOrg(kind, name, mspID, definition string) error {
	key := "peerOrgs"
	if kind == "orderer" {
		key = "ordererOrgs"
	}
	orgs := mapEnsure(ed.root(), key, yaml.SequenceNode)
	if seqFindByName(orgs, name) >= 0 {
		return fmt.Errorf("org %q already exists", name)
	}
	n, err := toNode(map[string]any{"name": name, "mspID": mspID, "external": true, "definition": definition})
	if err != nil {
		return err
	}
	n.Style = yaml.FlowStyle
	orgs.Content = append(orgs.Content, n)
	return nil
}

// AddToChannels adds an existing org to channels (peer or orderer membership).
func (ed *Editor) AddToChannels(kind, org string, channels []string) error {
	if kind == "orderer" {
		return ed.setOrdererMembership(org, channels, true)
	}
	return ed.setChannelMembership(org, channels, true)
}

// AddUser declares a client/admin identity (with ABAC attributes) for a peer org.
func (ed *Editor) AddUser(org string, u User) error {
	o, err := ed.peerOrg(org)
	if err != nil {
		return err
	}
	users := mapEnsure(o, "users", yaml.SequenceNode)
	if seqFindByName(users, u.Name) >= 0 {
		return fmt.Errorf("user %s of %s already exists", u.Name, org)
	}
	n, err := toNode(u)
	if err != nil {
		return err
	}
	n.Style = yaml.FlowStyle
	users.Content = append(users.Content, n)
	return nil
}

// AddHost appends a host to the inventory.
func (ed *Editor) AddHost(h Host) error {
	hosts := mapEnsure(ed.root(), "hosts", yaml.SequenceNode)
	if seqFindByName(hosts, h.Name) >= 0 {
		return fmt.Errorf("host %q already exists", h.Name)
	}
	// Write only what was set, so defaults stay defaults (and the file stays readable).
	m := map[string]any{"name": h.Name, "address": h.Address}
	ssh := map[string]any{}
	if h.SSH.User != "" {
		ssh["user"] = h.SSH.User
		if h.SSH.Port != 0 && h.SSH.Port != 22 {
			ssh["port"] = h.SSH.Port
		}
	}
	if h.SSH.IdentityFile != "" {
		ssh["identityFile"] = h.SSH.IdentityFile
	}
	if len(ssh) > 0 {
		m["ssh"] = ssh
	}
	for k, v := range map[string]string{"zone": h.Zone, "dataDir": h.DataDir} {
		if v != "" {
			m[k] = v
		}
	}
	if h.Ports.Range != [2]int{} {
		m["ports"] = map[string]any{"range": h.Ports.Range}
	}
	n, err := toNode(m)
	if err != nil {
		return err
	}
	n.Style = yaml.FlowStyle
	// Stable key order: name, address, then the rest alphabetically (yaml.v3 sorts map keys).
	order := map[string]int{"name": 0, "address": 1}
	sortMappingKeys(n, order)
	hosts.Content = append(hosts.Content, n)
	return nil
}

// sortMappingKeys orders a mapping node: keys in `first` by rank, then alphabetically.
func sortMappingKeys(n *yaml.Node, first map[string]int) {
	type kv struct{ k, v *yaml.Node }
	var pairs []kv
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, kv{n.Content[i], n.Content[i+1]})
	}
	rank := func(k string) (int, string) {
		if r, ok := first[k]; ok {
			return r, ""
		}
		return len(first), k
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		ri, si := rank(pairs[i].k.Value)
		rj, sj := rank(pairs[j].k.Value)
		if ri != rj {
			return ri < rj
		}
		return si < sj
	})
	n.Content = n.Content[:0]
	for _, p := range pairs {
		n.Content = append(n.Content, p.k, p.v)
	}
}

// RemoveHost deletes a host from the inventory.
func (ed *Editor) RemoveHost(name string) error {
	hosts := mapGet(ed.root(), "hosts")
	i := seqFindByName(hosts, name)
	if i < 0 {
		return fmt.Errorf("host %q not found", name)
	}
	hosts.Content = append(hosts.Content[:i], hosts.Content[i+1:]...)
	return nil
}
