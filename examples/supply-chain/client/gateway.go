// Package client connects to a Fabric peer gateway using a fabricctl connection profile and
// wallet, and exposes the supply chain chaincode as a REST API.
package client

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

// Profile is the subset of fabricctl's connection-profile.json the client needs.
type Profile struct {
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
}

// Connect opens a gateway connection as wallet user `user` to the org's first peer.
func Connect(profileDir, user string) (*client.Gateway, *grpc.ClientConn, string, error) {
	raw, err := os.ReadFile(filepath.Join(profileDir, "connection-profile.json"))
	if err != nil {
		return nil, nil, "", err
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, nil, "", err
	}
	org := p.Organizations[p.Client.Organization]
	if len(org.Peers) == 0 {
		return nil, nil, "", fmt.Errorf("profile has no peers for %s", p.Client.Organization)
	}
	names := append([]string(nil), org.Peers...)
	sort.Strings(names)
	peer := p.Peers[names[0]]
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM([]byte(peer.TLSCACerts["pem"])) {
		return nil, nil, "", fmt.Errorf("invalid TLS root for %s", names[0])
	}
	creds := credentials.NewClientTLSFromCert(pool, peer.GRPC["ssl-target-name-override"])
	conn, err := grpc.NewClient(strings.TrimPrefix(peer.URL, "grpcs://"), grpc.WithTransportCredentials(creds))
	if err != nil {
		return nil, nil, "", err
	}

	wallet := filepath.Join(profileDir, "wallet", user)
	certPEM, err := os.ReadFile(filepath.Join(wallet, "cert.pem"))
	if err != nil {
		return nil, nil, "", fmt.Errorf("user %q not in wallet: %w", user, err)
	}
	cert, err := identity.CertificateFromPEM(certPEM)
	if err != nil {
		return nil, nil, "", err
	}
	id, err := identity.NewX509Identity(org.MSPID, cert)
	if err != nil {
		return nil, nil, "", err
	}
	keyPEM, err := os.ReadFile(filepath.Join(wallet, "key.pem"))
	if err != nil {
		return nil, nil, "", err
	}
	key, err := identity.PrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, nil, "", err
	}
	sign, err := identity.NewPrivateKeySign(key)
	if err != nil {
		return nil, nil, "", err
	}
	gw, err := client.Connect(id, client.WithSign(sign), client.WithHash(hash.SHA256), client.WithClientConnection(conn),
		client.WithEvaluateTimeout(30*time.Second), client.WithEndorseTimeout(60*time.Second),
		client.WithSubmitTimeout(30*time.Second), client.WithCommitStatusTimeout(2*time.Minute))
	if err != nil {
		_ = conn.Close()
		return nil, nil, "", err
	}
	return gw, conn, org.MSPID, nil
}
