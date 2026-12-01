package engine

import (
	"context"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/hyperledger/fabric-config/configtx"

	"github.com/your-org/fabricctl/internal/docker"
	"github.com/your-org/fabricctl/internal/host"
	"github.com/your-org/fabricctl/internal/pki"
	"github.com/your-org/fabricctl/internal/state"
)

// Reenroll renews an identity's enrollment certificate before it expires.
//   - org admins and users (admin machine): new key, new certificate;
//   - peers and orderers: re-enrolled ON THEIR HOST with the existing key (keys never move),
//     then restarted one at a time. Keeping the key matters for orderers: since Fabric 3.1.2 a
//     BFT consenter's enrollment certificate can be rotated without a config update as long as
//     its public key is unchanged.
func (e *Engine) Reenroll(ctx context.Context, org, name string) error {
	if n := e.St.Nodes[state.NodeID(org, name)]; n != nil && (n.Kind == state.KindPeer || n.Kind == state.KindOrderer) {
		return e.reenrollNode(ctx, n)
	}
	dir := filepath.Join(e.userDir(org, name), "msp")
	cn := name
	if name == "orgadmin" {
		dir, cn = filepath.Join(e.adminDir(org), "msp"), "orgadmin"
	}
	msp, err := e.MSPID(org)
	if err != nil {
		return err
	}
	cur, err := pki.LoadMSP(msp, dir)
	if err != nil {
		return fmt.Errorf("%s/%s is not enrolled: %w", org, name, err)
	}
	c, err := e.CAClient(org, "ca")
	if err != nil {
		return err
	}
	return e.Always("reenroll "+org+"/"+name, func() error {
		enr, err := c.Reenroll(ctx, cur, cn, false)
		if err != nil {
			return err
		}
		if err := pki.WriteFile(filepath.Join(dir, "signcerts", "cert.pem"), enr.CertPEM, 0o644); err != nil {
			return err
		}
		if err := pki.WriteFile(filepath.Join(dir, "keystore", "key.pem"), enr.KeyPEM, 0o600); err != nil {
			return err
		}
		exp, _ := pki.Expiry(enr.CertPEM)
		e.Printf("Re-enrolled %s/%s; new certificate valid until %s.\n", org, name, exp.Format("2006-01-02"))
		return nil
	})
}

func (e *Engine) reenrollNode(ctx context.Context, n *state.Node) error {
	_, h, err := e.NodeHost(n)
	if err != nil {
		return err
	}
	user, err := docker.HostUser(ctx, h)
	if err != nil {
		return err
	}
	ca := e.St.Nodes[state.NodeID(n.Org, "ca")]
	if err := e.PushTrust(ctx, n.Host, n.Org); err != nil {
		return err
	}
	msp := path.Join(hostNodeDir(h, n.Org, n.Name), "msp")
	script := strings.Join([]string{
		"set -eu",
		"export FABRIC_CA_CLIENT_HOME=/tmp/fcc",
		fmt.Sprintf("fabric-ca-client reenroll -u %s --caname ca --tls.certfiles %s -M %s --csr.keyrequest.reusekey",
			host.ShellQuote(e.caURL(ca)), host.ShellQuote(hostTrustFile(h, n.Org, "ca")), host.ShellQuote(msp)),
		`chown -R "$OWNER" ` + host.ShellQuote(msp),
	}, "\n")
	if err := e.Always("reenroll "+n.ID+" on "+n.Host+" (existing key)", func() error {
		_, err := h.Docker(ctx, nil, "run", "--rm", "--pull", "never", "--network", "host", "-e", "OWNER="+user,
			"-v", msp+":"+msp, "-v", hostTrustFile(h, n.Org, "ca")+":"+hostTrustFile(h, n.Org, "ca")+":ro",
			e.Pins.ImageCA, "sh", "-c", script)
		return err
	}); err != nil {
		return err
	}
	if e.Opt.DryRun {
		return nil
	}
	if err := e.FetchNodeCerts(ctx, n); err != nil {
		return err
	}
	if err := e.Save(); err != nil {
		return err
	}
	// Restart to load the new certificate; orderers one at a time with a settle check.
	if err := e.Docker(n.Host).Stop(ctx, e.Service(n.Org, n.Name)); err != nil {
		return err
	}
	if err := e.ApplyHost(ctx, n.Host, n.ID); err != nil {
		return err
	}
	if n.Kind == state.KindOrderer {
		for _, ch := range e.ordererChannels(n.Org) {
			if _, err := e.SettleConsensus(ctx, ch.Name, 3*time.Minute); err != nil {
				return err
			}
		}
	}
	e.Printf("Re-enrolled %s (same key); certificate valid until %s.\n", n.ID, n.CertExpiry.Format("2006-01-02"))
	return nil
}

// Revoke revokes every certificate of an identity at the org's CA and distributes the CA's
// new CRL through a config update of the org's MSP on every channel the org belongs to, so
// all peers and orderers reject the identity. The org's own admin signs (an org manages its
// own MSP).
func (e *Engine) Revoke(ctx context.Context, org, name, reason string) error {
	id := name
	if n := e.St.Nodes[state.NodeID(org, name)]; n != nil {
		id = enrollmentID(n)
	}
	if err := e.Confirm(fmt.Sprintf("Revoke all certificates of %s/%s?", org, name)); err != nil {
		return err
	}
	var crlPEM []byte
	if err := e.Always("revoke "+org+"/"+name+" at "+org+" CA", func() error {
		reg, err := e.Registrar(ctx, org, "ca")
		if err != nil {
			return err
		}
		c, err := e.CAClient(org, "ca")
		if err != nil {
			return err
		}
		crlPEM, err = c.Revoke(ctx, reg, id, nil, reason)
		return err
	}); err != nil {
		return err
	}
	if e.Opt.DryRun {
		return nil
	}
	crl, err := parseCRL(crlPEM)
	if err != nil {
		return err
	}
	if err := pki.WriteFile(filepath.Join(e.orgDir(org), "crl.pem"), crlPEM, 0o644); err != nil {
		return err
	}
	admin, err := e.AdminIdentity(org)
	if err != nil {
		return err
	}
	for _, ch := range e.orgChannels(org) {
		if cs := e.St.Channels[ch.Name]; cs == nil || !cs.Created {
			continue
		}
		if err := e.UpdateChannel(ctx, ch, "publish CRL of "+org, []*pki.SigningIdentity{admin}, func(tx *configtx.ConfigTx) error {
			var msp *configtx.OrganizationMSP
			if ao := tx.Application().Organization(org); ao != nil {
				msp = ao.MSP()
			} else if oo := tx.Orderer().Organization(org); oo != nil {
				msp = oo.MSP()
			} else {
				return fmt.Errorf("org %s not in channel %s", org, ch.Name)
			}
			cfg, err := msp.Configuration()
			if err != nil {
				return err
			}
			// The CA's CRL is cumulative: replace earlier CRLs from the same CA.
			var keep []*pkix.CertificateList
			for _, old := range cfg.RevocationList {
				if old.TBSCertList.Issuer.String() != crl.TBSCertList.Issuer.String() {
					keep = append(keep, old)
				}
			}
			cfg.RevocationList = append(keep, crl)
			if ao := tx.Application().Organization(org); ao != nil {
				return ao.SetMSP(cfg)
			}
			return tx.Orderer().Organization(org).SetMSP(cfg)
		}); err != nil {
			return err
		}
	}
	e.Printf("Revoked %s/%s; the CRL (%d revoked certificate(s)) is now in the channel config.\n", org, name, len(crl.TBSCertList.RevokedCertificates))
	return nil
}

func parseCRL(data []byte) (*pkix.CertificateList, error) {
	return x509.ParseCRL(data) //nolint:staticcheck // fabric-config's MSP type uses pkix.CertificateList
}
