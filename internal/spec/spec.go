// Package spec defines network.yaml, the declarative source of truth for a fabricctl network.
// It is deliberately project-agnostic: it describes hosts, orgs, nodes, channels and
// chaincodes, never what a chaincode does.
package spec

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const APIVersion = "fabricctl/v1"

// Environments. A production network must not be operated in single-operator mode, where
// every org's admin key sits on one admin machine.
const (
	EnvDevelopment = "development"
	EnvProduction  = "production"
)

// Auto is the placeholder for values fabricctl chooses (host placement, ports).
const Auto = "auto"

type Network struct {
	APIVersion  string       `yaml:"apiVersion"`
	Name        string       `yaml:"name"`
	Environment string       `yaml:"environment,omitempty"` // development (default) | production
	Domain      string       `yaml:"domain,omitempty"`
	Hosts       []Host       `yaml:"hosts"`
	Consensus   Consensus    `yaml:"consensus"`
	OrdererOrgs []OrdererOrg `yaml:"ordererOrgs"`
	PeerOrgs    []PeerOrg    `yaml:"peerOrgs"`
	Channels    []Channel    `yaml:"channels"`
	Chaincodes  []Chaincode  `yaml:"chaincodes,omitempty"`
	Images      Images       `yaml:"images,omitempty"`
	Monitoring  Monitoring   `yaml:"monitoring,omitempty"`
	Explorer    Explorer     `yaml:"explorer,omitempty"`

	// BaseDir is the directory network.yaml was loaded from; relative paths resolve against it.
	BaseDir string `yaml:"-"`
}

type Host struct {
	Name    string            `yaml:"name"`
	Address string            `yaml:"address"`
	Local   bool              `yaml:"local,omitempty"`
	SSH     SSH               `yaml:"ssh,omitempty"`
	Docker  DockerTarget      `yaml:"docker,omitempty"`
	DataDir string            `yaml:"dataDir,omitempty"`
	Zone    string            `yaml:"zone,omitempty"`
	Labels  map[string]string `yaml:"labels,omitempty"`
	Ports   PortPool          `yaml:"ports,omitempty"`
}

type SSH struct {
	User         string `yaml:"user,omitempty"`
	Port         int    `yaml:"port,omitempty"`
	IdentityFile string `yaml:"identityFile,omitempty"`
}

type DockerTarget struct {
	Context string `yaml:"context,omitempty"`
}

type PortPool struct {
	Range [2]int `yaml:"range,omitempty"`
}

type Consensus struct {
	Type      string    `yaml:"type"`
	Profile   string    `yaml:"profile,omitempty"`
	Batch     Batch     `yaml:"batch,omitempty"`
	SmartBFT  SmartBFT  `yaml:"smartbft,omitempty"`
	Placement Placement `yaml:"placement,omitempty"`
}

type Batch struct {
	Timeout           Duration `yaml:"timeout,omitempty"`
	MaxMessageCount   uint32   `yaml:"maxMessageCount,omitempty"`
	AbsoluteMaxBytes  ByteSize `yaml:"absoluteMaxBytes,omitempty"`
	PreferredMaxBytes ByteSize `yaml:"preferredMaxBytes,omitempty"`
}

// SmartBFT exposes the timeouts that matter for WAN deployments. Leader rotation is not
// exposed: Fabric 3.1's BFT config verifier rejects ROTATION_ON.
type SmartBFT struct {
	RequestBatchMaxCount      uint64   `yaml:"requestBatchMaxCount,omitempty"`
	RequestBatchMaxBytes      ByteSize `yaml:"requestBatchMaxBytes,omitempty"`
	RequestBatchMaxInterval   Duration `yaml:"requestBatchMaxInterval,omitempty"`
	IncomingMessageBufferSize uint64   `yaml:"incomingMessageBufferSize,omitempty"`
	RequestPoolSize           uint64   `yaml:"requestPoolSize,omitempty"`
	RequestForwardTimeout     Duration `yaml:"requestForwardTimeout,omitempty"`
	RequestComplainTimeout    Duration `yaml:"requestComplainTimeout,omitempty"`
	RequestAutoRemoveTimeout  Duration `yaml:"requestAutoRemoveTimeout,omitempty"`
	ViewChangeResendInterval  Duration `yaml:"viewChangeResendInterval,omitempty"`
	ViewChangeTimeout         Duration `yaml:"viewChangeTimeout,omitempty"`
	LeaderHeartbeatTimeout    Duration `yaml:"leaderHeartbeatTimeout,omitempty"`
	LeaderHeartbeatCount      uint64   `yaml:"leaderHeartbeatCount,omitempty"`
	CollectTimeout            Duration `yaml:"collectTimeout,omitempty"`
	RequestMaxBytes           ByteSize `yaml:"requestMaxBytes,omitempty"`
	// SyncOnStart makes a restarted orderer catch up immediately instead of waiting until it
	// notices it is behind the leader (minutes on an idle channel). Default true.
	SyncOnStart *bool `yaml:"syncOnStart,omitempty"`
	// SpeedUpViewChange lets a node join a view change as soon as f+1 others request it.
	SpeedUpViewChange bool `yaml:"speedUpViewChange,omitempty"`
}

type Placement struct {
	// MaxOrderersPerHost / MaxOrderersPerZone: "f" (default) or an integer.
	MaxOrderersPerHost string `yaml:"maxOrderersPerHost,omitempty"`
	MaxOrderersPerZone string `yaml:"maxOrderersPerZone,omitempty"`
	// MaxOrderersPerOrg limits trust concentration: an org operating more than f consenters
	// can halt or subvert ordering on its own. Warned in development, refused in production.
	MaxOrderersPerOrg string `yaml:"maxOrderersPerOrg,omitempty"`
	AllowUnsafe       bool   `yaml:"allowUnsafe,omitempty"`
}

type CA struct {
	Host  string `yaml:"host"`
	Ports Ports  `yaml:"ports,omitempty"`
}

type OrdererOrg struct {
	Name     string       `yaml:"name"`
	MSPID    string       `yaml:"mspID"`
	CA       CA           `yaml:"ca,omitempty"`
	Orderers OrdererNodes `yaml:"orderers,omitempty"`
	// External orgs are operated by another party; only their public definition is known.
	External   bool   `yaml:"external,omitempty"`
	Definition string `yaml:"definition,omitempty"`
}

type OrdererNodes struct {
	Count int    `yaml:"count,omitempty"`
	Nodes []Node `yaml:"nodes,omitempty"`
}

type PeerOrg struct {
	Name       string `yaml:"name"`
	MSPID      string `yaml:"mspID"`
	CA         CA     `yaml:"ca,omitempty"`
	StateDB    string `yaml:"stateDB,omitempty"`
	Peers      []Node `yaml:"peers,omitempty"`
	Users      []User `yaml:"users,omitempty"`
	External   bool   `yaml:"external,omitempty"`
	Definition string `yaml:"definition,omitempty"`
}

type Node struct {
	Name   string `yaml:"name"`
	Host   string `yaml:"host,omitempty"`
	Anchor bool   `yaml:"anchor,omitempty"`
	Ports  Ports  `yaml:"ports,omitempty"`
}

// Ports holds explicit port numbers; 0 means auto-allocate.
type Ports struct {
	Listen     int `yaml:"listen,omitempty"`
	Admin      int `yaml:"admin,omitempty"`
	Operations int `yaml:"operations,omitempty"`
	Chaincode  int `yaml:"chaincode,omitempty"`
	CouchDB    int `yaml:"couchdb,omitempty"`
	TLSCA      int `yaml:"tlsca,omitempty"`
}

type User struct {
	Name  string            `yaml:"name"`
	Type  string            `yaml:"type,omitempty"` // client (default) | admin
	Attrs map[string]string `yaml:"attrs,omitempty"`
}

type Channel struct {
	Name         string            `yaml:"name"`
	PeerOrgs     []string          `yaml:"peerOrgs"`
	OrdererOrgs  []string          `yaml:"ordererOrgs"`
	Capabilities Capabilities      `yaml:"capabilities,omitempty"`
	Policies     map[string]string `yaml:"policies,omitempty"`
}

type Capabilities struct {
	Channel     string `yaml:"channel,omitempty"`
	Orderer     string `yaml:"orderer,omitempty"`
	Application string `yaml:"application,omitempty"`
}

type Chaincode struct {
	Name                string   `yaml:"name"`
	Path                string   `yaml:"path"`
	Version             string   `yaml:"version"`
	Channels            []string `yaml:"channels"`
	EndorsementPolicy   string   `yaml:"endorsementPolicy,omitempty"`
	ChannelConfigPolicy string   `yaml:"channelConfigPolicy,omitempty"`
	Collections         string   `yaml:"collections,omitempty"`
	InitRequired        bool     `yaml:"initRequired,omitempty"`
}

type Images struct {
	Registry   string `yaml:"registry,omitempty"`
	OfflineDir string `yaml:"offlineDir,omitempty"`
}

// Explorer deploys fabricctl's block explorer, reading the ledger as a dedicated read-only
// client identity of Org.
type Explorer struct {
	Enabled bool   `yaml:"enabled,omitempty"`
	Host    string `yaml:"host,omitempty"`
	Org     string `yaml:"org,omitempty"`
	Image   string `yaml:"image,omitempty"` // default fabricctl/explorer:<fabricctl version>
}

type Monitoring struct {
	Enabled bool   `yaml:"enabled,omitempty"`
	Host    string `yaml:"host,omitempty"`
}

// Load reads, defaults and validates a network.yaml.
func Load(path string) (*Network, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	n, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	abs, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	n.BaseDir = abs
	return n, nil
}

// Parse decodes YAML (unknown fields are errors), applies defaults and validates.
func Parse(data []byte) (*Network, error) {
	var n Network
	dec := yaml.NewDecoder(strings.NewReader(string(data)))
	dec.KnownFields(true)
	if err := dec.Decode(&n); err != nil {
		return nil, err
	}
	n.ApplyDefaults()
	if err := n.Validate(); err != nil {
		return nil, err
	}
	return &n, nil
}

// Save writes the network back as YAML (used by topology commands that edit the spec).
func (n *Network) Save(path string) error {
	data, err := yaml.Marshal(n)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Resolve returns p relative to the network.yaml directory unless already absolute.
func (n *Network) Resolve(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(n.BaseDir, p)
}

func (n *Network) Host(name string) *Host {
	for i := range n.Hosts {
		if n.Hosts[i].Name == name {
			return &n.Hosts[i]
		}
	}
	return nil
}

func (n *Network) PeerOrg(name string) *PeerOrg {
	for i := range n.PeerOrgs {
		if n.PeerOrgs[i].Name == name {
			return &n.PeerOrgs[i]
		}
	}
	return nil
}

func (n *Network) OrdererOrg(name string) *OrdererOrg {
	for i := range n.OrdererOrgs {
		if n.OrdererOrgs[i].Name == name {
			return &n.OrdererOrgs[i]
		}
	}
	return nil
}

func (n *Network) Channel(name string) *Channel {
	for i := range n.Channels {
		if n.Channels[i].Name == name {
			return &n.Channels[i]
		}
	}
	return nil
}

// IsLoopback reports whether the host is the admin machine itself (no SSH needed).
func (h *Host) IsLoopback() bool { return h.Local || h.LoopbackAddr() }

// LoopbackAddr reports whether the host's address is a loopback name/IP. Such an address is
// only meaningful on the admin machine; containers reach it via host.docker.internal.
func (h *Host) LoopbackAddr() bool {
	if h.Address == "localhost" {
		return true
	}
	ip := net.ParseIP(h.Address)
	return ip != nil && ip.IsLoopback()
}

// PhysicalKey identifies the real machine behind a host entry. Several "virtual hosts"
// may point at the same machine (local mode); they share one port space.
func (h *Host) PhysicalKey() string {
	if h.IsLoopback() {
		return "localhost"
	}
	return h.Address
}

// LocalOrgs returns the names of peer and orderer orgs operated by this operator.
func (n *Network) LocalOrgs() (peerOrgs, ordererOrgs []string) {
	for _, o := range n.PeerOrgs {
		if !o.External {
			peerOrgs = append(peerOrgs, o.Name)
		}
	}
	for _, o := range n.OrdererOrgs {
		if !o.External {
			ordererOrgs = append(ordererOrgs, o.Name)
		}
	}
	return peerOrgs, ordererOrgs
}

// AllLocal reports whether every host is a loopback address on the admin machine (a
// dev/local layout). Hosts marked local but addressed by a LAN IP do not count: other
// machines could depend on them.
func (n *Network) AllLocal() bool {
	for i := range n.Hosts {
		if !n.Hosts[i].LoopbackAddr() {
			return false
		}
	}
	return true
}

// Duration is a time.Duration that (un)marshals as a Go duration string ("2s").
type Duration time.Duration

func (d Duration) D() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

func (d *Duration) UnmarshalYAML(v *yaml.Node) error {
	parsed, err := time.ParseDuration(v.Value)
	if err != nil {
		return fmt.Errorf("line %d: invalid duration %q", v.Line, v.Value)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) MarshalYAML() (any, error) { return d.String(), nil }

// ByteSize accepts plain integers or KB/MB/GB suffixes (powers of 1024).
type ByteSize uint64

func (b *ByteSize) UnmarshalYAML(v *yaml.Node) error {
	parsed, err := ParseByteSize(v.Value)
	if err != nil {
		return fmt.Errorf("line %d: %w", v.Line, err)
	}
	*b = ByteSize(parsed)
	return nil
}

func ParseByteSize(s string) (uint64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))
	mult := uint64(1)
	for _, suf := range []struct {
		s string
		m uint64
	}{{"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(s, suf.s) {
			mult, s = suf.m, strings.TrimSpace(strings.TrimSuffix(s, suf.s))
			break
		}
	}
	var v uint64
	if _, err := fmt.Sscanf(s, "%d", &v); err != nil {
		return 0, fmt.Errorf("invalid byte size %q", s)
	}
	return v * mult, nil
}
