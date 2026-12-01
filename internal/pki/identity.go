// Package pki handles Fabric identities: key/CSR generation, a native Fabric CA REST client
// (register/enroll/revoke/CRL) for admin-side operations, MSP directory layout, and signing.
// Node identities are NOT enrolled here: their keys are generated on the node's own host by a
// pinned fabric-ca-client container (see enroll_remote.go).
package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"
)

// GenerateKey creates a P-256 key (the curve Fabric's default BCCSP uses).
func GenerateKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

// CSR builds a PEM certificate request for cn with optional SANs.
func CSR(key *ecdsa.PrivateKey, cn string, hosts []string) ([]byte, error) {
	tmpl := &x509.CertificateRequest{Subject: pkix.Name{CommonName: cn}}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else if h != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, tmpl, key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), nil
}

func KeyPEM(key *ecdsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func ParseKey(data []byte) (*ecdsa.PrivateKey, error) {
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, errors.New("no PEM block in key")
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		if ek, err2 := x509.ParseECPrivateKey(b.Bytes); err2 == nil {
			return ek, nil
		}
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("key is not ECDSA")
	}
	return ek, nil
}

func ParseCert(data []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(data)
	if b == nil {
		return nil, errors.New("no PEM block in certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}

// Expiry returns NotAfter of a PEM certificate.
func Expiry(certPEM []byte) (time.Time, error) {
	c, err := ParseCert(certPEM)
	if err != nil {
		return time.Time{}, err
	}
	return c.NotAfter, nil
}

// SignECDSA signs a SHA-256 digest of msg and normalises S to the lower half of the curve
// order, which Fabric requires.
func SignECDSA(key *ecdsa.PrivateKey, msg []byte) ([]byte, error) {
	digest := sha256.Sum256(msg)
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return nil, err
	}
	halfOrder := new(big.Int).Rsh(key.Params().N, 1)
	if s.Cmp(halfOrder) > 0 {
		s.Sub(key.Params().N, s)
	}
	return asn1.Marshal(struct{ R, S *big.Int }{r, s})
}

// SigningIdentity is an MSP identity able to sign (an org admin on the admin machine).
type SigningIdentity struct {
	MSPID   string
	CertPEM []byte
	Key     *ecdsa.PrivateKey
}

// LoadMSP reads signcerts/ and keystore/ of an MSP directory.
func LoadMSP(mspID, dir string) (*SigningIdentity, error) {
	cert, err := firstFile(filepath.Join(dir, "signcerts"))
	if err != nil {
		return nil, err
	}
	keyData, err := firstFile(filepath.Join(dir, "keystore"))
	if err != nil {
		return nil, err
	}
	key, err := ParseKey(keyData)
	if err != nil {
		return nil, err
	}
	return &SigningIdentity{MSPID: mspID, CertPEM: cert, Key: key}, nil
}

func (s *SigningIdentity) Serialize() ([]byte, error) {
	return proto.Marshal(&msp.SerializedIdentity{Mspid: s.MSPID, IdBytes: s.CertPEM})
}

func (s *SigningIdentity) Sign(msg []byte) ([]byte, error) { return SignECDSA(s.Key, msg) }

// Public returns the crypto.PublicKey (used to match a cert to its key).
func (s *SigningIdentity) Public() crypto.PublicKey { return s.Key.Public() }

func firstFile(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("no files in %s", dir)
	}
	sort.Strings(names)
	return os.ReadFile(filepath.Join(dir, names[0]))
}

// NodeOUConfig is the MSP config.yaml enabling NodeOUs; Fabric CA puts the identity type
// (client/peer/admin/orderer) into the OU, so policies like 'Org1MSP.peer' work.
func NodeOUConfig(caCertRel string) []byte {
	return fmt.Appendf(nil, `NodeOUs:
  Enable: true
  ClientOUIdentifier:
    Certificate: %[1]s
    OrganizationalUnitIdentifier: client
  PeerOUIdentifier:
    Certificate: %[1]s
    OrganizationalUnitIdentifier: peer
  AdminOUIdentifier:
    Certificate: %[1]s
    OrganizationalUnitIdentifier: admin
  OrdererOUIdentifier:
    Certificate: %[1]s
    OrganizationalUnitIdentifier: orderer
`, caCertRel)
}

// WriteFile writes data creating parent dirs with 0700.
func WriteFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, mode)
}
