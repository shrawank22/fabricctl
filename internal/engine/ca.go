package engine

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/nodespec"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/state"
)

// Each org runs two CAs: "ca" issues enrollment (MSP) certificates, "tlsca" issues TLS
// certificates. Both are Fabric CA servers on the org's CA host.
var caKinds = []string{"ca", "tlsca"}

// caSpec builds the NodeSpec for one CA server.
func (e *Engine) caSpec(n *state.Node) (nodespec.NodeSpec, error) {
	hs, h, err := e.NodeHost(n)
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	svc := e.Service(n.Org, n.Name)
	env, err := nodespec.ExecuteEnv("nodes/ca.env.tmpl", map[string]any{
		"CAName": n.Name, "ListenPort": ctrCA, "OperationsPort": ctrCAOps,
		"CN": svc, "Hosts": e.SANs(hs, svc),
	})
	if err != nil {
		return nodespec.NodeSpec{}, err
	}
	return nodespec.NodeSpec{
		Service: svc, NodeID: n.ID, Kind: string(n.Kind), Host: n.Host,
		Image:   e.Pins.ImageCA,
		Command: []string{"fabric-ca-server", "start"},
		Env:     env,
		Ports:   []nodespec.PortMap{{Host: n.Ports["listen"], Container: ctrCA}, {Host: n.Ports["operations"], Container: ctrCAOps}},
		Mounts:  []nodespec.Mount{{Source: hostCADir(h, n.Org, n.Name), Target: "/etc/hyperledger/fabric-ca-server"}},
		Health:  nodespec.HTTPHealth(ctrCAOps),
	}, nil
}

// caURL is the CA address as reached from the admin machine and from host-networked helper
// containers on any host: the inventory address (or 127.0.0.1 in all-loopback layouts).
func (e *Engine) caURL(ca *state.Node) string {
	return fmt.Sprintf("https://%s:%d", AdminAddress(e.Net.Host(ca.Host)), ca.Ports["listen"])
}

// InitCA initialises a CA's home directory on its host (bootstrap identity, CA key pair).
// The bootstrap password travels via a local env file over the docker context.
func (e *Engine) InitCA(ctx context.Context, n *state.Node) error {
	hs, h, err := e.NodeHost(n)
	if err != nil {
		return err
	}
	pw, err := e.Secret(n.Org, n.Name+"-bootstrap")
	if err != nil {
		return err
	}
	user, err := docker.HostUser(ctx, h)
	if err != nil {
		return err
	}
	svc := e.Service(n.Org, n.Name)
	dir := hostCADir(h, n.Org, n.Name)
	if _, err := h.Run(ctx, "umask 077 && mkdir -p "+host.ShellQuote(dir), nil); err != nil {
		return err
	}
	envFile, err := os.CreateTemp(e.Store.Dir, "ca-*.env")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(envFile.Name()) }()
	if _, err := fmt.Fprintf(envFile, "CA_BOOTSTRAP=admin:%s\n", pw); err != nil {
		_ = envFile.Close()
		return err
	}
	if err := envFile.Close(); err != nil {
		return err
	}

	env, err := nodespec.ExecuteEnv("nodes/ca.env.tmpl", map[string]any{
		"CAName": n.Name, "ListenPort": ctrCA, "OperationsPort": ctrCAOps, "CN": svc, "Hosts": e.SANs(hs, svc),
	})
	if err != nil {
		return err
	}
	args := []string{"run", "--rm", "--pull", "never", "--user", user, "--env-file", envFile.Name(),
		"-v", dir + ":/etc/hyperledger/fabric-ca-server"}
	for k, v := range env {
		args = append(args, "-e", k+"="+v)
	}
	// The config file written by init contains the bootstrap password: restrict it.
	args = append(args, e.Pins.ImageCA, "sh", "-c",
		`set -e; [ -f /etc/hyperledger/fabric-ca-server/ca-cert.pem ] || fabric-ca-server init -b "$CA_BOOTSTRAP"; chmod 600 /etc/hyperledger/fabric-ca-server/fabric-ca-server-config.yaml`)
	_, err = h.Docker(ctx, nil, args...)
	return err
}

// FetchCARoot copies a CA's public root certificate to the admin machine.
func (e *Engine) FetchCARoot(ctx context.Context, n *state.Node) error {
	_, h, err := e.NodeHost(n)
	if err != nil {
		return err
	}
	data, err := h.ReadFile(ctx, path.Join(hostCADir(h, n.Org, n.Name), "ca-cert.pem"))
	if err != nil {
		return err
	}
	if _, err := pki.ParseCert(data); err != nil {
		return fmt.Errorf("CA root from %s: %w", h.Name(), err)
	}
	return pki.WriteFile(e.caRootFile(n.Org, n.Name), data, 0o644)
}

// CAClient returns an admin-side client for an org's CA ("ca" or "tlsca").
func (e *Engine) CAClient(org, which string) (*pki.CAClient, error) {
	n := e.St.Nodes[state.NodeID(org, which)]
	if n == nil {
		return nil, fmt.Errorf("no %s for org %s in state", which, org)
	}
	root, err := os.ReadFile(e.caRootFile(org, which))
	if err != nil {
		return nil, err
	}
	return pki.NewCAClient(e.caURL(n), which, root)
}

// Registrar loads (enrolling on first use) the CA bootstrap admin used to register identities.
func (e *Engine) Registrar(ctx context.Context, org, which string) (*pki.SigningIdentity, error) {
	dir := e.registrarDir(org, which)
	if id, err := pki.LoadMSP("", dir); err == nil {
		return id, nil
	}
	c, err := e.CAClient(org, which)
	if err != nil {
		return nil, err
	}
	pw, err := e.Secret(org, which+"-bootstrap")
	if err != nil {
		return nil, err
	}
	enr, err := c.Enroll(ctx, "admin", pw, "", nil, nil)
	if err != nil {
		return nil, err
	}
	if err := writeMSP(dir, enr, nil); err != nil {
		return nil, err
	}
	return pki.LoadMSP("", dir)
}

// writeMSP lays out an MSP directory on the admin machine. Keys are 0600.
func writeMSP(dir string, enr *pki.Enrollment, extra func(dir string) error) error {
	if err := pki.WriteFile(filepath.Join(dir, "signcerts", "cert.pem"), enr.CertPEM, 0o644); err != nil {
		return err
	}
	if err := pki.WriteFile(filepath.Join(dir, "keystore", "key.pem"), enr.KeyPEM, 0o600); err != nil {
		return err
	}
	if err := pki.WriteFile(filepath.Join(dir, "cacerts", "ca.pem"), enr.ChainPEM, 0o644); err != nil {
		return err
	}
	if extra != nil {
		return extra(dir)
	}
	return nil
}

// WriteOrgMSP writes the org's public MSP (used in channel config and shared with others).
func (e *Engine) WriteOrgMSP(org string) error {
	ca, err := os.ReadFile(e.caRootFile(org, "ca"))
	if err != nil {
		return err
	}
	tlsca, err := os.ReadFile(e.caRootFile(org, "tlsca"))
	if err != nil {
		return err
	}
	dir := e.orgMSPDir(org)
	for p, data := range map[string][]byte{
		filepath.Join(dir, "cacerts", "ca.pem"):       ca,
		filepath.Join(dir, "tlscacerts", "tlsca.pem"): tlsca,
		filepath.Join(dir, "config.yaml"):             pki.NodeOUConfig("cacerts/ca.pem"),
	} {
		if err := pki.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// EnrollOrgAdmin registers and enrolls the org admin (MSP + TLS client) on the admin machine.
func (e *Engine) EnrollOrgAdmin(ctx context.Context, org string) error {
	const id = "orgadmin"
	secret, err := e.Secret(org, id)
	if err != nil {
		return err
	}
	for _, which := range caKinds {
		reg, err := e.Registrar(ctx, org, which)
		if err != nil {
			return err
		}
		c, err := e.CAClient(org, which)
		if err != nil {
			return err
		}
		typ := "admin"
		if which == "tlsca" {
			typ = "client"
		}
		if err := c.Register(ctx, reg, pki.RegisterRequest{ID: id, Type: typ, Secret: secret}); err != nil {
			return err
		}
	}
	c, _ := e.CAClient(org, "ca")
	enr, err := c.Enroll(ctx, id, secret, "", nil, nil)
	if err != nil {
		return err
	}
	tlsRoot, err := os.ReadFile(e.caRootFile(org, "tlsca"))
	if err != nil {
		return err
	}
	mspDir := filepath.Join(e.adminDir(org), "msp")
	err = writeMSP(mspDir, enr, func(dir string) error {
		if err := pki.WriteFile(filepath.Join(dir, "tlscacerts", "tlsca.pem"), tlsRoot, 0o644); err != nil {
			return err
		}
		return pki.WriteFile(filepath.Join(dir, "config.yaml"), pki.NodeOUConfig("cacerts/ca.pem"), 0o644)
	})
	if err != nil {
		return err
	}
	tc, _ := e.CAClient(org, "tlsca")
	tenr, err := tc.Enroll(ctx, id, secret, "tls", []string{id}, nil)
	if err != nil {
		return err
	}
	tlsDir := filepath.Join(e.adminDir(org), "tls")
	for p, d := range map[string][]byte{"client.crt": tenr.CertPEM, "ca.crt": tlsRoot} {
		if err := pki.WriteFile(filepath.Join(tlsDir, p), d, 0o644); err != nil {
			return err
		}
	}
	return pki.WriteFile(filepath.Join(tlsDir, "client.key"), tenr.KeyPEM, 0o600)
}

// AdminIdentity loads an org admin's signing identity.
func (e *Engine) AdminIdentity(org string) (*pki.SigningIdentity, error) {
	msp, err := e.MSPID(org)
	if err != nil {
		return nil, err
	}
	return pki.LoadMSP(msp, filepath.Join(e.adminDir(org), "msp"))
}

// MSPID returns an org's MSP ID.
func (e *Engine) MSPID(org string) (string, error) {
	if o := e.Net.PeerOrg(org); o != nil {
		return o.MSPID, nil
	}
	if o := e.Net.OrdererOrg(org); o != nil {
		return o.MSPID, nil
	}
	return "", fmt.Errorf("unknown org %q", org)
}

// BootstrapOrg brings up an org's CAs and its admin identity.
func (e *Engine) BootstrapOrg(ctx context.Context, org string) error {
	for _, which := range caKinds {
		n := e.St.Nodes[state.NodeID(org, which)]
		if n == nil {
			return fmt.Errorf("CA %s/%s not resolved", org, which)
		}
		if err := e.Step("ca:"+n.ID+":init", "initialise "+n.ID+" on "+n.Host, func() error { return e.InitCA(ctx, n) }); err != nil {
			return err
		}
	}
	if err := e.ApplyHost(ctx, e.St.Nodes[state.NodeID(org, "ca")].Host, state.NodeID(org, "ca"), state.NodeID(org, "tlsca")); err != nil {
		return err
	}
	for _, which := range caKinds {
		n := e.St.Nodes[state.NodeID(org, which)]
		if err := e.Step("ca:"+n.ID+":root", "fetch "+n.ID+" root certificate", func() error { return e.FetchCARoot(ctx, n) }); err != nil {
			return err
		}
	}
	if err := e.Step("org:"+org+":msp", "write "+org+" MSP", func() error { return e.WriteOrgMSP(org) }); err != nil {
		return err
	}
	if err := e.Step("org:"+org+":admin", "enroll "+org+" admin", func() error {
		return withRetry(ctx, 10, 2*time.Second, func() error { return e.EnrollOrgAdmin(ctx, org) })
	}); err != nil {
		return err
	}
	return e.EnrollUsers(ctx, org)
}

// withRetry retries fn with a fixed backoff (used for services that just became healthy).
func withRetry(ctx context.Context, attempts int, wait time.Duration, fn func() error) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = fn(); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return err
}
