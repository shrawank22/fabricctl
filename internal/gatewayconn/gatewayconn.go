// Package gatewayconn opens a Fabric Gateway connection from a fabricctl profile directory
// (connection-profile.json + wallet/<user>/{cert.pem,key.pem}).
package gatewayconn

import (
	"crypto/x509"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/hyperledger/fabric-gateway/pkg/hash"
	"github.com/hyperledger/fabric-gateway/pkg/identity"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

type profile struct {
	Client struct {
		Organization string `json:"organization"`
	} `json:"client"`
	Organizations map[string]struct {
		MSPID string   `json:"mspid"`
		Peers []string `json:"peers"`
	} `json:"organizations"`
	Peers map[string]struct {
		URL        string            `json:"url"`
		TLSCACerts map[string]string `json:"tlsCACerts"`
		GRPC       map[string]string `json:"grpcOptions"`
	} `json:"peers"`
	Channels map[string]any `json:"channels"`
}

// Conn is an open gateway connection.
type Conn struct {
	Gateway  *client.Gateway
	grpc     *grpc.ClientConn
	MSPID    string
	Channels []string // channels listed in the profile
}

func (c *Conn) Close() {
	_ = c.Gateway.Close()
	_ = c.grpc.Close()
}

// Open connects as wallet identity `user` to the first peer of the profile's org.
func Open(dir, user string) (*Conn, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "connection-profile.json"))
	if err != nil {
		return nil, err
	}
	var p profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	org := p.Organizations[p.Client.Organization]
	if len(org.Peers) == 0 {
		return nil, fmt.Errorf("profile has no peers for %s", p.Client.Organization)
	}
	names := append([]string(nil), org.Peers...)
	sort.Strings(names)
	peer := p.Peers[names[0]]
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(peer.TLSCACerts["pem"])) {
		return nil, fmt.Errorf("invalid TLS root for %s", names[0])
	}
	cc, err := grpc.NewClient(strings.TrimPrefix(peer.URL, "grpcs://"),
		grpc.WithTransportCredentials(credentials.NewClientTLSFromCert(pool, peer.GRPC["ssl-target-name-override"])))
	if err != nil {
		return nil, err
	}
	w := filepath.Join(dir, "wallet", user)
	certPEM, err := os.ReadFile(filepath.Join(w, "cert.pem"))
	if err != nil {
		_ = cc.Close()
		return nil, fmt.Errorf("identity %q not in wallet: %w", user, err)
	}
	keyPEM, err := os.ReadFile(filepath.Join(w, "key.pem"))
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	id, err := identity.NewX509Identity(org.MSPID, cert)
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	key, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	sign, err := identity.NewPrivateKeySign(key)
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	gw, err := client.Connect(id, client.WithSign(sign), client.WithHash(hash.SHA256), client.WithClientConnection(cc),
		client.WithEvaluateTimeout(30*time.Second))
	if err != nil {
		_ = cc.Close()
		return nil, err
	}
	var chans []string
	for ch := range p.Channels {
		chans = append(chans, ch)
	}
	sort.Strings(chans)
	return &Conn{Gateway: gw, grpc: cc, MSPID: org.MSPID, Channels: chans}, nil
}
