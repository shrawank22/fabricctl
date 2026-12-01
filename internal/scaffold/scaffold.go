// Package scaffold generates a new fabricctl project: a commented network.yaml and a
// chaincode skeleton. The generated network.yaml is validated before anything is written.
package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	root "github.com/your-org/fabricctl"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/spec"
)

// Options select the generated layout.
type Options struct {
	Name          string
	Orgs          int
	Channel       string
	Chaincode     string
	Hosts         []string // addresses; empty = 4 virtual hosts on this machine
	SSHUser       string
	Decentralized bool // one orderer org per peer org (needs >= 4 orgs)
}

type hostT struct{ Name, Address, User, Zone string }
type ordT struct{ Name, Host string }
type ordOrgT struct {
	Name, CAHost string
	Orderers     []ordT
}
type peerOrgT struct{ Name, CAHost, PeerHost string }

type data struct {
	Name, Channel, Chaincode string
	Local                    bool
	Hosts                    []hostT
	OrdererOrgs              []ordOrgT
	PeerOrgs                 []peerOrgT
}

func (o Options) model() (data, error) {
	if o.Orgs < 1 {
		return data{}, errors.New("--orgs must be at least 1")
	}
	if o.Decentralized && o.Orgs < 4 {
		return data{}, errors.New("--decentralized needs at least 4 orgs (each runs one of n >= 4 SmartBFT orderers)")
	}
	d := data{Name: o.Name, Channel: o.Channel, Chaincode: o.Chaincode}
	if len(o.Hosts) == 0 {
		d.Local = true
		for i := 1; i <= 4; i++ {
			d.Hosts = append(d.Hosts, hostT{Name: fmt.Sprintf("h%d", i), Address: "localhost", Zone: fmt.Sprintf("zone%d", i)})
		}
	} else {
		if o.SSHUser == "" {
			return data{}, errors.New("--ssh-user is required with --hosts")
		}
		for i, a := range o.Hosts {
			d.Hosts = append(d.Hosts, hostT{Name: fmt.Sprintf("h%d", i+1), Address: a, User: o.SSHUser, Zone: fmt.Sprintf("zone%d", i+1)})
		}
	}
	host := func(i int) string { return d.Hosts[i%len(d.Hosts)].Name }
	for i := 0; i < o.Orgs; i++ {
		d.PeerOrgs = append(d.PeerOrgs, peerOrgT{Name: fmt.Sprintf("Org%d", i+1), CAHost: host(i), PeerHost: host(i)})
	}
	if o.Decentralized {
		for i, po := range d.PeerOrgs {
			d.OrdererOrgs = append(d.OrdererOrgs, ordOrgT{Name: po.Name + "Orderer", CAHost: host(i), Orderers: []ordT{{"orderer1", host(i)}}})
		}
	} else {
		oo := ordOrgT{Name: "OrdererOrg", CAHost: host(0)}
		for i := 0; i < 4; i++ { // spread over hosts: one per host when there are >= 4
			oo.Orderers = append(oo.Orderers, ordT{fmt.Sprintf("orderer%d", i+1), host(i)})
		}
		d.OrdererOrgs = []ordOrgT{oo}
	}
	return d, nil
}

// Render returns the generated files (relative path -> content) after validating network.yaml.
func Render(o Options) (map[string][]byte, error) {
	d, err := o.model()
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	err = fs.WalkDir(root.Templates, "templates/init", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(p, "templates/init/"), ".tmpl")
		if rel == "gitignore" {
			rel = ".gitignore"
		}
		b, err := nodespec.Execute(strings.TrimPrefix(p, "templates/"), d)
		if err != nil {
			return err
		}
		out[rel] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, err := spec.Parse(out["network.yaml"]); err != nil {
		return nil, fmt.Errorf("generated network.yaml is invalid (please report): %w", err)
	}
	return out, nil
}

// Write renders into dir, refusing to overwrite existing files.
func Write(dir string, o Options) ([]string, error) {
	files, err := Render(o)
	if err != nil {
		return nil, err
	}
	for rel := range files {
		if _, err := os.Stat(filepath.Join(dir, rel)); err == nil {
			return nil, fmt.Errorf("%s already exists; refusing to overwrite", filepath.Join(dir, rel))
		}
	}
	var written []string
	for rel, b := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil { //nolint:gosec // project files, not secrets
			return nil, err
		}
		if err := os.WriteFile(p, b, 0o644); err != nil { //nolint:gosec // project files, not secrets
			return nil, err
		}
		written = append(written, rel)
	}
	return written, nil
}
