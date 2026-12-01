package channelcfg

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/pki"
)

func selfSigned(t *testing.T, cn string) (string, *ecdsa.PrivateKey) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		SubjectKeyId: []byte{1, 2, 3},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), key
}

// emptyChannelConfig builds a minimal config with one existing application org (proto.Clone
// turns empty maps into nil, and real channels always have at least one org).
func emptyChannelConfig() *cb.Config {
	return &cb.Config{ChannelGroup: &cb.ConfigGroup{
		Groups: map[string]*cb.ConfigGroup{
			configtx.ApplicationGroupKey: {Groups: map[string]*cb.ConfigGroup{"Org1": {ModPolicy: "Admins"}}, Values: map[string]*cb.ConfigValue{}, Policies: map[string]*cb.ConfigPolicy{}, ModPolicy: "Admins"},
		},
		Values: map[string]*cb.ConfigValue{}, Policies: map[string]*cb.ConfigPolicy{},
	}}
}

func TestAddOrgUpdateAndSignatures(t *testing.T) {
	root, _ := selfSigned(t, "ca")
	tlsRoot, _ := selfSigned(t, "tlsca")
	def := OrgDefinition{Name: "Org3", MSPID: "Org3MSP", RootCerts: []string{root}, TLSRootCerts: []string{tlsRoot}, AnchorPeers: []string{"h:7051"}}
	org, err := def.Organization(true)
	if err != nil {
		t.Fatal(err)
	}
	if len(org.AnchorPeers) != 1 || org.Policies[configtx.EndorsementPolicyKey].Rule != "OR('Org3MSP.peer')" {
		t.Fatalf("unexpected org: %+v", org)
	}

	base := emptyChannelConfig()
	tx := configtx.New(base)
	if _, err := ComputeUpdate(&tx, "ch"); !errors.Is(err, ErrNoChange) {
		t.Fatalf("unchanged config must report ErrNoChange, got %v", err)
	}
	if err := tx.Application().SetOrganization(org); err != nil {
		t.Fatal(err)
	}
	upd, err := ComputeUpdate(&tx, "ch")
	if err != nil {
		t.Fatal(err)
	}
	var cu cb.ConfigUpdate
	if err := proto.Unmarshal(upd, &cu); err != nil || cu.ChannelId != "ch" {
		t.Fatalf("bad update: %v", err)
	}
	if _, ok := cu.WriteSet.Groups[configtx.ApplicationGroupKey].Groups["Org3"]; !ok {
		t.Fatal("write set must contain the new org")
	}

	certPEM, key := selfSigned(t, "admin")
	admin := &pki.SigningIdentity{MSPID: "Org1MSP", CertPEM: []byte(certPEM), Key: key}
	sig, err := Sign(upd, admin)
	if err != nil {
		t.Fatal(err)
	}
	env, err := Envelope(upd, []*cb.ConfigSignature{sig}, admin)
	if err != nil || len(env.Signature) == 0 {
		t.Fatalf("envelope not signed: %v", err)
	}
}

func TestOrgDefinitionRequiresCerts(t *testing.T) {
	if _, err := (OrgDefinition{Name: "X", MSPID: "XMSP"}).Organization(true); err == nil {
		t.Fatal("missing certificates must be rejected")
	}
}
