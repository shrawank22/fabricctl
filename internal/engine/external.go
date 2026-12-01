package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/spec"
	"github.com/your-org/fabricctl/internal/state"
)

// Definition returns the public definition of any org: built from local state for orgs
// operated here, read from the imported file for external ones.
func (e *Engine) Definition(org string) (channelcfg.OrgDefinition, error) {
	if po := e.Net.PeerOrg(org); po != nil && po.External {
		return e.loadDefinition(po.Definition)
	}
	if oo := e.Net.OrdererOrg(org); oo != nil && oo.External {
		return e.loadDefinition(oo.Definition)
	}
	return e.LocalOrgDefinition(org)
}

func (e *Engine) loadDefinition(path string) (channelcfg.OrgDefinition, error) {
	var d channelcfg.OrgDefinition
	data, err := os.ReadFile(e.Net.Resolve(path))
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, fmt.Errorf("%s: %w", path, err)
	}
	return d, d.Validate()
}

// IsExternal reports whether an org is operated by another party.
func (e *Engine) IsExternal(org string) bool {
	if po := e.Net.PeerOrg(org); po != nil {
		return po.External
	}
	if oo := e.Net.OrdererOrg(org); oo != nil {
		return oo.External
	}
	return false
}

// MaterializeExternal writes an external org's public material where local code expects
// it: org MSP dir (configtxgen), CA/TLS roots (TLS trust for peer CLI and clients), and
// consenter certificates (genesis creation).
func (e *Engine) MaterializeExternal(org string) error {
	d, err := e.Definition(org)
	if err != nil {
		return err
	}
	dir := e.orgMSPDir(org)
	files := map[string][]byte{
		filepath.Join(dir, "cacerts", "ca.pem"):       []byte(strings.Join(d.RootCerts, "")),
		filepath.Join(dir, "tlscacerts", "tlsca.pem"): []byte(strings.Join(d.TLSRootCerts, "")),
		filepath.Join(dir, "config.yaml"):             pki.NodeOUConfig("cacerts/ca.pem"),
		e.caRootFile(org, "ca"):                       []byte(strings.Join(d.RootCerts, "")),
		e.caRootFile(org, "tlsca"):                    []byte(strings.Join(d.TLSRootCerts, "")),
	}
	for i, c := range d.Consenters {
		base := filepath.Join(e.orgDir(org), "consenters", strconv.Itoa(i))
		files[filepath.Join(base, "signcert.pem")] = []byte(c.Identity)
		files[filepath.Join(base, "tls.crt")] = []byte(c.TLSCert)
	}
	for p, data := range files {
		if err := pki.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ExportDefinition returns the public definition of a locally operated org, including its
// consenters for orderer orgs.
func (e *Engine) ExportDefinition(org string) (channelcfg.OrgDefinition, error) {
	if e.IsExternal(org) {
		return channelcfg.OrgDefinition{}, fmt.Errorf("%s is operated by another party; only its operator can export it", org)
	}
	d, err := e.LocalOrgDefinition(org)
	if err != nil {
		return d, err
	}
	d.Format = 1
	if e.Net.OrdererOrg(org) != nil {
		d.Kind = "orderer"
		for _, n := range e.St.SortedNodes(state.KindOrderer) {
			if n.Org != org {
				continue
			}
			pub := e.nodePublicDir(n.Org, n.Name)
			id, err := os.ReadFile(filepath.Join(pub, "signcert.pem"))
			if err != nil {
				return d, fmt.Errorf("%s has not been enrolled yet (run `fabricctl up`): %w", n.ID, err)
			}
			tlsCert, err := os.ReadFile(filepath.Join(pub, "tls.crt"))
			if err != nil {
				return d, err
			}
			d.Consenters = append(d.Consenters, channelcfg.ConsenterDef{
				Host: Advertise(e.Net.Host(n.Host)), Port: n.Ports["listen"], Identity: string(id), TLSCert: string(tlsCert),
			})
		}
	} else {
		d.Kind = "peer"
	}
	return d, d.Validate()
}

// ImportDefinition registers another party's org in network.yaml as external, storing its
// definition next to network.yaml (public material, safe to commit).
func (e *Engine) ImportDefinition(path string) (channelcfg.OrgDefinition, error) {
	var d channelcfg.OrgDefinition
	data, err := os.ReadFile(path)
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(data, &d); err != nil {
		return d, fmt.Errorf("%s: %w", path, err)
	}
	if err := d.Validate(); err != nil {
		return d, err
	}
	if e.Net.PeerOrg(d.Name) != nil || e.Net.OrdererOrg(d.Name) != nil {
		if !e.IsExternal(d.Name) {
			return d, fmt.Errorf("%s is operated locally; refusing to replace it with an imported definition", d.Name)
		}
	}
	rel := filepath.Join("imports", d.Name+".json")
	if !e.Opt.DryRun {
		if err := os.MkdirAll(filepath.Join(e.Net.BaseDir, "imports"), 0o755); err != nil { //nolint:gosec // public material
			return d, err
		}
		if err := os.WriteFile(filepath.Join(e.Net.BaseDir, rel), data, 0o644); err != nil { //nolint:gosec // public material
			return d, err
		}
	}
	if e.Net.PeerOrg(d.Name) == nil && e.Net.OrdererOrg(d.Name) == nil {
		if err := e.EditSpec(func(ed *spec.Editor) error { return ed.AddExternalOrg(d.Kind, d.Name, d.MSPID, rel) }); err != nil {
			return d, err
		}
	}
	if !e.Opt.DryRun {
		return d, e.MaterializeExternal(d.Name)
	}
	return d, nil
}

// adminDial maps an advertised endpoint to one the admin machine can dial: containers on
// loopback-addressed hosts advertise host.docker.internal, which only resolves inside Docker.
func adminDial(endpoint string) string {
	if strings.HasPrefix(endpoint, DockerHostAlias+":") {
		return "127.0.0.1:" + strings.TrimPrefix(endpoint, DockerHostAlias+":")
	}
	return endpoint
}
