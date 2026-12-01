package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

func (e *Engine) userDir(org, name string) string { return filepath.Join(e.orgDir(org), "users", name) }

// EnrollUser registers a client/admin user with its attributes at the org's CA and enrolls it.
// Attributes are registered with ecert=true, so they appear in the enrollment certificate and
// chaincode can use them for attribute-based access control (cid.GetAttributeValue).
func (e *Engine) EnrollUser(ctx context.Context, org string, u spec.User) error {
	secret, err := e.Secret(org, "user-"+u.Name)
	if err != nil {
		return err
	}
	reg, err := e.Registrar(ctx, org, "ca")
	if err != nil {
		return err
	}
	c, err := e.CAClient(org, "ca")
	if err != nil {
		return err
	}
	var attrs []pki.Attr
	keys := make([]string, 0, len(u.Attrs))
	for k := range u.Attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		attrs = append(attrs, pki.Attr{Name: k, Value: u.Attrs[k], ECert: true})
	}
	if err := c.Register(ctx, reg, pki.RegisterRequest{ID: u.Name, Type: u.Type, Secret: secret, Attrs: attrs}); err != nil {
		return err
	}
	enr, err := c.Enroll(ctx, u.Name, secret, "", nil, nil)
	if err != nil {
		return err
	}
	tlsRoot, err := os.ReadFile(e.caRootFile(org, "tlsca"))
	if err != nil {
		return err
	}
	return writeMSP(filepath.Join(e.userDir(org, u.Name), "msp"), enr, func(dir string) error {
		if err := pki.WriteFile(filepath.Join(dir, "tlscacerts", "tlsca.pem"), tlsRoot, 0o644); err != nil {
			return err
		}
		return pki.WriteFile(filepath.Join(dir, "config.yaml"), pki.NodeOUConfig("cacerts/ca.pem"), 0o644)
	})
}

// EnrollUsers enrolls every user declared for an org in network.yaml (idempotent).
func (e *Engine) EnrollUsers(ctx context.Context, org string) error {
	po := e.Net.PeerOrg(org)
	if po == nil {
		return nil
	}
	for _, u := range po.Users {
		u := u
		if err := e.Step("user:"+org+"/"+u.Name+":enroll", "enroll user "+u.Name+" of "+org+attrSummary(u.Attrs), func() error {
			return e.EnrollUser(ctx, org, u)
		}); err != nil {
			return err
		}
	}
	return nil
}

func attrSummary(attrs map[string]string) string {
	if len(attrs) == 0 {
		return ""
	}
	var parts []string
	for k, v := range attrs {
		parts = append(parts, k+"="+v)
	}
	sort.Strings(parts)
	return " (" + strings.Join(parts, ", ") + ")"
}

// IdentityAdd declares a user in network.yaml and enrolls it.
func (e *Engine) IdentityAdd(ctx context.Context, org string, u spec.User) error {
	po := e.Net.PeerOrg(org)
	if po == nil || po.External {
		return fmt.Errorf("%q is not a peer org operated here", org)
	}
	if u.Type == "" {
		u.Type = "client"
	}
	exists := false
	for _, x := range po.Users {
		exists = exists || x.Name == u.Name
	}
	if !exists {
		if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddUser(org, u) }); err != nil {
			return err
		}
	}
	return e.EnrollUsers(ctx, org)
}

// IdentityInfo describes one enrolled identity.
type IdentityInfo struct {
	Org     string            `json:"org"`
	Name    string            `json:"name"`
	Kind    string            `json:"kind"` // admin | user | peer | orderer
	Expires time.Time         `json:"expires"`
	Attrs   map[string]string `json:"attrs,omitempty"`
}

// Identities lists enrolled identities with their certificate expiry.
func (e *Engine) Identities() ([]IdentityInfo, error) {
	var out []IdentityInfo
	orgs, _ := os.ReadDir(e.Store.Path("orgs"))
	for _, o := range orgs {
		org := o.Name()
		if e.IsExternal(org) {
			continue
		}
		if exp, err := certExpiry(filepath.Join(e.adminDir(org), "msp", "signcerts", "cert.pem")); err == nil {
			out = append(out, IdentityInfo{Org: org, Name: "orgadmin", Kind: "admin", Expires: exp})
		}
		users, _ := os.ReadDir(filepath.Join(e.orgDir(org), "users"))
		for _, u := range users {
			exp, err := certExpiry(filepath.Join(e.userDir(org, u.Name()), "msp", "signcerts", "cert.pem"))
			if err != nil {
				continue
			}
			info := IdentityInfo{Org: org, Name: u.Name(), Kind: "user", Expires: exp}
			if po := e.Net.PeerOrg(org); po != nil {
				for _, su := range po.Users {
					if su.Name == u.Name() {
						info.Attrs = su.Attrs
					}
				}
			}
			out = append(out, info)
		}
	}
	for _, n := range e.St.SortedNodes("") {
		if n.Kind == state.KindPeer || n.Kind == state.KindOrderer {
			out = append(out, IdentityInfo{Org: n.Org, Name: n.Name, Kind: string(n.Kind), Expires: n.CertExpiry})
		}
	}
	return out, nil
}

func certExpiry(path string) (time.Time, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}, err
	}
	return pki.Expiry(data)
}

// ConnectionProfile is a minimal common connection profile for client applications
// (Fabric Gateway needs one peer endpoint, its TLS root, and an identity from the wallet).
type ConnectionProfile struct {
	Name          string                    `json:"name"`
	Version       string                    `json:"version"`
	Client        map[string]string         `json:"client"`
	Organizations map[string]ProfileOrg     `json:"organizations"`
	Peers         map[string]ProfilePeer    `json:"peers"`
	Channels      map[string]ProfileChannel `json:"channels"`
}

type ProfileOrg struct {
	MSPID string   `json:"mspid"`
	Peers []string `json:"peers"`
}

type ProfilePeer struct {
	URL        string            `json:"url"`
	TLSCACerts map[string]string `json:"tlsCACerts"`
	GRPC       map[string]string `json:"grpcOptions"`
}

type ProfileChannel struct {
	Peers map[string]map[string]bool `json:"peers"`
}

// WriteProfile writes connection-profile.json and a wallet (one directory per user with
// cert.pem, key.pem and mspid) into dir, for applications on the admin machine. The wallet
// contains private keys: 0700/0600.
func (e *Engine) WriteProfile(org, dir string) error {
	po := e.Net.PeerOrg(org)
	if po == nil || po.External {
		return fmt.Errorf("%q is not a peer org operated here", org)
	}
	users := []string{"orgadmin"}
	for _, u := range po.Users {
		users = append(users, u.Name)
	}
	files, err := e.profileFiles(org, users, func(n *state.Node) string { return e.AdminEndpoint(n, "listen") })
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for rel, f := range files {
		if err := pki.WriteFile(filepath.Join(dir, rel), f.data, f.mode); err != nil {
			return err
		}
	}
	return nil
}

type profileFile struct {
	data []byte
	mode os.FileMode
}

// profileFiles renders a connection profile (peer endpoints from endpoint) and the wallet
// entries of the given users, as relative path -> content.
func (e *Engine) profileFiles(org string, users []string, endpoint func(*state.Node) string) (map[string]profileFile, error) {
	po := e.Net.PeerOrg(org)
	tlsRoot, err := os.ReadFile(e.caRootFile(org, "tlsca"))
	if err != nil {
		return nil, err
	}
	prof := ConnectionProfile{
		Name: e.Net.Name + "-" + org, Version: "1.0.0", Client: map[string]string{"organization": org},
		Organizations: map[string]ProfileOrg{}, Peers: map[string]ProfilePeer{}, Channels: map[string]ProfileChannel{},
	}
	var names []string
	for _, p := range e.orgPeers(org) {
		name := spec.Lower(p.Name + "." + org)
		names = append(names, name)
		addr := endpoint(p)
		host := addr[:strings.LastIndex(addr, ":")]
		prof.Peers[name] = ProfilePeer{URL: "grpcs://" + addr, TLSCACerts: map[string]string{"pem": string(tlsRoot)},
			GRPC: map[string]string{"ssl-target-name-override": host}}
	}
	prof.Organizations[org] = ProfileOrg{MSPID: po.MSPID, Peers: names}
	for _, ch := range e.orgChannels(org) {
		pc := ProfileChannel{Peers: map[string]map[string]bool{}}
		for _, n := range names {
			pc.Peers[n] = map[string]bool{"endorsingPeer": true, "chaincodeQuery": true, "ledgerQuery": true, "eventSource": true}
		}
		prof.Channels[ch.Name] = pc
	}
	data, err := json.MarshalIndent(prof, "", "  ")
	if err != nil {
		return nil, err
	}
	out := map[string]profileFile{"connection-profile.json": {data, 0o644}}
	for _, name := range users {
		msp := filepath.Join(e.userDir(org, name), "msp")
		if name == "orgadmin" {
			msp = filepath.Join(e.adminDir(org), "msp")
		}
		cert, err := os.ReadFile(filepath.Join(msp, "signcerts", "cert.pem"))
		if err != nil {
			return nil, fmt.Errorf("identity %s of %s is not enrolled (run `fabricctl up`): %w", name, org, err)
		}
		key, err := os.ReadFile(filepath.Join(msp, "keystore", "key.pem"))
		if err != nil {
			return nil, err
		}
		out[filepath.Join("wallet", name, "cert.pem")] = profileFile{cert, 0o644}
		out[filepath.Join("wallet", name, "mspid")] = profileFile{[]byte(po.MSPID), 0o644}
		out[filepath.Join("wallet", name, "key.pem")] = profileFile{key, 0o600}
	}
	return out, nil
}
