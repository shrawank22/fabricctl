package configupdate

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/pki"
)

func admin(t *testing.T, msp string) *pki.SigningIdentity {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: msp + "-admin"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	return &pki.SigningIdentity{MSPID: msp, CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), Key: key}
}

func sampleUpdate(t *testing.T) []byte {
	raw, err := proto.Marshal(&cb.ConfigUpdate{ChannelId: "ch", WriteSet: &cb.ConfigGroup{Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSignSaveLoadRoundTrip(t *testing.T) {
	b := New("ch", "add org", "Org1MSP", 3, sampleUpdate(t))
	for _, msp := range []string{"Org1MSP", "Org2MSP"} {
		if err := b.Sign(admin(t, msp)); err != nil {
			t.Fatal(err)
		}
	}
	_ = b.Sign(admin(t, "Org1MSP")) // second signature of the same MSP is ignored
	if len(b.Signatures) != 2 {
		t.Fatalf("signatures: %v", b.Signers())
	}
	p := filepath.Join(t.TempDir(), "b.json")
	if err := b.Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.BaseSequence != 3 || strings.Join(got.Signers(), ",") != "Org1MSP,Org2MSP" {
		t.Fatalf("round trip: %+v", got)
	}
}

func TestTamperingIsDetected(t *testing.T) {
	b := New("ch", "x", "Org1MSP", 1, sampleUpdate(t))
	_ = b.Sign(admin(t, "Org1MSP"))
	p := filepath.Join(t.TempDir(), "b.json")

	// 1. Altered update.
	evil := *b
	evil.Update, _ = proto.Marshal(&cb.ConfigUpdate{ChannelId: "ch", WriteSet: &cb.ConfigGroup{Version: 2}})
	_ = evil.Save(p)
	if _, err := Load(p); err == nil {
		t.Fatal("altered update must be rejected")
	}
	// 2. Signature relabelled as another org.
	evil = *b
	evil.Signatures = []Signature{b.Signatures[0]}
	evil.Signatures[0].MSPID = "Org2MSP"
	_ = evil.Save(p)
	if _, err := Load(p); err == nil {
		t.Fatal("relabelled signature must be rejected")
	}
	// 3. Corrupted signature bytes.
	raw, _ := json.Marshal(b)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	sigs := m["signatures"].([]any)
	sigs[0].(map[string]any)["signature"] = "MEUCIQDdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefAiBkZWFkYmVlZmRlYWRiZWVmZGVhZGJlZWZkZWFkYmVlZg=="
	raw, _ = json.Marshal(m)
	_ = os.WriteFile(p, raw, 0o600)
	if _, err := Load(p); err == nil {
		t.Fatal("bad signature must be rejected")
	}
}
