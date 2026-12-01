// Package channelcfg implements channel configuration updates: extract the current config
// from a config block, modify it (fabric-config for application/org/policy changes; the
// bftconfig package for SmartBFT consenter changes), compute the delta, collect signatures
// and wrap it in an envelope for submission.
package channelcfg

import (
	"crypto/x509"
	"errors"
	"fmt"
	"strings"

	"github.com/hyperledger/fabric-config/configtx"
	"github.com/hyperledger/fabric-config/configtx/membership"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/pki"
)

// ErrNoChange means the desired config equals the current one (the update was already applied).
var ErrNoChange = errors.New("no config change")

// ConfigFromBlock extracts the channel config from a config block.
func ConfigFromBlock(b *cb.Block) (*cb.Config, error) {
	if b == nil || b.Data == nil || len(b.Data.Data) == 0 {
		return nil, errors.New("empty block")
	}
	env := &cb.Envelope{}
	if err := proto.Unmarshal(b.Data.Data[0], env); err != nil {
		return nil, fmt.Errorf("unmarshal envelope: %w", err)
	}
	payload := &cb.Payload{}
	if err := proto.Unmarshal(env.Payload, payload); err != nil {
		return nil, fmt.Errorf("unmarshal payload: %w", err)
	}
	ce := &cb.ConfigEnvelope{}
	if err := proto.Unmarshal(payload.Data, ce); err != nil {
		return nil, fmt.Errorf("unmarshal config envelope: %w", err)
	}
	if ce.Config == nil {
		return nil, errors.New("block is not a config block")
	}
	return ce.Config, nil
}

// ComputeUpdate returns the marshaled ConfigUpdate turning tx's original into its updated
// config, or ErrNoChange.
func ComputeUpdate(tx *configtx.ConfigTx, channel string) ([]byte, error) {
	upd, err := tx.ComputeMarshaledUpdate(channel)
	if err != nil {
		if strings.Contains(err.Error(), "no differences detected") {
			return nil, ErrNoChange
		}
		return nil, err
	}
	return upd, nil
}

// Signer converts an MSP identity into fabric-config's signer.
func Signer(id *pki.SigningIdentity) (*configtx.SigningIdentity, error) {
	cert, err := pki.ParseCert(id.CertPEM)
	if err != nil {
		return nil, err
	}
	return &configtx.SigningIdentity{Certificate: cert, PrivateKey: id.Key, MSPID: id.MSPID}, nil
}

// Sign produces a config signature over a marshaled update.
func Sign(update []byte, id *pki.SigningIdentity) (*cb.ConfigSignature, error) {
	s, err := Signer(id)
	if err != nil {
		return nil, err
	}
	return s.CreateConfigSignature(update)
}

// Envelope wraps an update and its signatures, signed by submitter (any channel writer).
func Envelope(update []byte, sigs []*cb.ConfigSignature, submitter *pki.SigningIdentity) (*cb.Envelope, error) {
	env, err := configtx.NewEnvelope(update, sigs...)
	if err != nil {
		return nil, err
	}
	s, err := Signer(submitter)
	if err != nil {
		return nil, err
	}
	if err := s.SignEnvelope(env); err != nil {
		return nil, err
	}
	return env, nil
}

// OrgDefinition is the PUBLIC material describing an organization: everything other orgs
// need to add it to a channel, and nothing secret.
type OrgDefinition struct {
	Format           int            `json:"format"`
	Kind             string         `json:"kind"` // "peer" | "orderer"
	Name             string         `json:"name"`
	MSPID            string         `json:"mspID"`
	RootCerts        []string       `json:"rootCerts"`    // PEM
	TLSRootCerts     []string       `json:"tlsRootCerts"` // PEM
	AnchorPeers      []string       `json:"anchorPeers,omitempty"`
	OrdererEndpoints []string       `json:"ordererEndpoints,omitempty"`
	Consenters       []ConsenterDef `json:"consenters,omitempty"` // orderer orgs: for channel genesis
}

// ConsenterDef is the public part of a consenter: where it listens and its certificates.
type ConsenterDef struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Identity string `json:"identity"` // enrollment certificate (PEM)
	TLSCert  string `json:"tlsCert"`  // TLS certificate, used as client and server cert (PEM)
}

// Validate checks that a definition is complete and its certificates parse.
func (d OrgDefinition) Validate() error {
	if d.Name == "" || d.MSPID == "" {
		return errors.New("org definition needs name and mspID")
	}
	if d.Kind != "peer" && d.Kind != "orderer" {
		return fmt.Errorf("org definition %s: kind must be peer or orderer", d.Name)
	}
	if _, err := d.Organization(d.Kind == "peer"); err != nil {
		return err
	}
	for _, c := range d.Consenters {
		for _, p := range []string{c.Identity, c.TLSCert} {
			if _, err := pki.ParseCert([]byte(p)); err != nil {
				return fmt.Errorf("org definition %s: consenter %s:%d: %w", d.Name, c.Host, c.Port, err)
			}
		}
	}
	if d.Kind == "orderer" && len(d.OrdererEndpoints) == 0 {
		return fmt.Errorf("orderer org definition %s has no endpoints (Fabric requires at least one)", d.Name)
	}
	return nil
}

func parseCerts(pems []string) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	for _, p := range pems {
		c, err := pki.ParseCert([]byte(p))
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// Organization converts the definition into a fabric-config Organization with NodeOUs
// enabled and the standard Readers/Writers/Admins/Endorsement policies.
func (d OrgDefinition) Organization(peerOrg bool) (configtx.Organization, error) {
	roots, err := parseCerts(d.RootCerts)
	if err != nil {
		return configtx.Organization{}, fmt.Errorf("%s root certs: %w", d.Name, err)
	}
	tlsRoots, err := parseCerts(d.TLSRootCerts)
	if err != nil {
		return configtx.Organization{}, fmt.Errorf("%s TLS root certs: %w", d.Name, err)
	}
	if len(roots) == 0 || len(tlsRoots) == 0 {
		return configtx.Organization{}, fmt.Errorf("%s: root and TLS root certificates are required", d.Name)
	}
	ou := func(id string) membership.OUIdentifier {
		return membership.OUIdentifier{Certificate: roots[0], OrganizationalUnitIdentifier: id}
	}
	m := d.MSPID
	sig := func(rule string) configtx.Policy {
		return configtx.Policy{Type: configtx.SignaturePolicyType, Rule: rule, ModPolicy: configtx.AdminsPolicyKey}
	}
	org := configtx.Organization{
		Name: d.Name,
		MSP: configtx.MSP{
			Name:         m,
			RootCerts:    roots,
			TLSRootCerts: tlsRoots,
			CryptoConfig: membership.CryptoConfig{SignatureHashFamily: "SHA2", IdentityIdentifierHashFunction: "SHA256"},
			NodeOUs: membership.NodeOUs{
				Enable:              true,
				ClientOUIdentifier:  ou("client"),
				PeerOUIdentifier:    ou("peer"),
				AdminOUIdentifier:   ou("admin"),
				OrdererOUIdentifier: ou("orderer"),
			},
		},
	}
	if peerOrg {
		org.Policies = map[string]configtx.Policy{
			configtx.ReadersPolicyKey:     sig(fmt.Sprintf("OR('%s.admin', '%s.peer', '%s.client')", m, m, m)),
			configtx.WritersPolicyKey:     sig(fmt.Sprintf("OR('%s.admin', '%s.client')", m, m)),
			configtx.AdminsPolicyKey:      sig(fmt.Sprintf("OR('%s.admin')", m)),
			configtx.EndorsementPolicyKey: sig(fmt.Sprintf("OR('%s.peer')", m)),
		}
		for _, a := range d.AnchorPeers {
			host, port, err := splitHostPort(a)
			if err != nil {
				return configtx.Organization{}, err
			}
			org.AnchorPeers = append(org.AnchorPeers, configtx.Address{Host: host, Port: port})
		}
	} else {
		org.Policies = map[string]configtx.Policy{
			configtx.ReadersPolicyKey: sig(fmt.Sprintf("OR('%s.member')", m)),
			configtx.WritersPolicyKey: sig(fmt.Sprintf("OR('%s.member')", m)),
			configtx.AdminsPolicyKey:  sig(fmt.Sprintf("OR('%s.admin')", m)),
		}
		org.OrdererEndpoints = d.OrdererEndpoints
	}
	return org, nil
}

func splitHostPort(a string) (string, int, error) {
	i := strings.LastIndex(a, ":")
	if i < 0 {
		return "", 0, fmt.Errorf("address %q must be host:port", a)
	}
	var port int
	if _, err := fmt.Sscanf(a[i+1:], "%d", &port); err != nil {
		return "", 0, fmt.Errorf("address %q: bad port", a)
	}
	return a[:i], port, nil
}

// ApplicationOrgs lists the application org names (config group keys) in a config.
func ApplicationOrgs(c *cb.Config) []string {
	app := c.GetChannelGroup().GetGroups()[configtx.ApplicationGroupKey]
	var out []string
	for name := range app.GetGroups() {
		out = append(out, name)
	}
	return out
}
