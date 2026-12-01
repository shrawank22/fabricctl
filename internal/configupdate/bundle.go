// Package configupdate implements the multi-party exchange format for channel config
// updates. A bundle is a JSON file carrying an unsigned ConfigUpdate plus the signatures
// collected so far. Each org reviews a summary derived from the update bytes, signs with its
// own admin key on its own machine, and passes the file on; anyone can submit it once the
// channel's policies are satisfied.
package configupdate

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	mspa "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
	"github.com/your-org/fabricctl/internal/pki"
)

const FormatVersion = 1

// Signature is one org admin's signature over the update.
type Signature struct {
	MSPID     string `json:"mspID"`
	Header    []byte `json:"signatureHeader"` // marshaled SignatureHeader (creator + nonce)
	Signature []byte `json:"signature"`
}

// Bundle is the file exchanged between orgs.
type Bundle struct {
	Format       int         `json:"format"`
	ID           string      `json:"id"` // first 16 hex chars of sha256(update)
	Channel      string      `json:"channel"`
	Description  string      `json:"description"` // informational only; never trusted
	BaseSequence uint64      `json:"baseSequence"`
	CreatedBy    string      `json:"createdBy"`
	CreatedAt    time.Time   `json:"createdAt"`
	Update       []byte      `json:"update"` // marshaled common.ConfigUpdate
	Signatures   []Signature `json:"signatures"`
}

// New creates an unsigned bundle.
func New(channel, desc, createdBy string, baseSequence uint64, update []byte) *Bundle {
	sum := sha256.Sum256(update)
	return &Bundle{
		Format: FormatVersion, ID: hex.EncodeToString(sum[:8]), Channel: channel, Description: desc,
		BaseSequence: baseSequence, CreatedBy: createdBy, CreatedAt: time.Now().UTC(), Update: update,
	}
}

// Load reads a bundle and checks its integrity (ID matches the update, signatures verify).
func Load(path string) (*Bundle, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var b Bundle
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("%s is not a config update bundle: %w", path, err)
	}
	if b.Format != FormatVersion {
		return nil, fmt.Errorf("bundle format %d not supported", b.Format)
	}
	sum := sha256.Sum256(b.Update)
	if hex.EncodeToString(sum[:8]) != b.ID {
		return nil, errors.New("bundle ID does not match its update: the file was altered")
	}
	cu, err := b.ConfigUpdate()
	if err != nil {
		return nil, err
	}
	if cu.ChannelId != b.Channel {
		return nil, fmt.Errorf("bundle claims channel %q but the update is for %q", b.Channel, cu.ChannelId)
	}
	for _, s := range b.Signatures {
		if err := verify(b.Update, s); err != nil {
			return nil, fmt.Errorf("signature of %s is invalid: %w", s.MSPID, err)
		}
	}
	return &b, nil
}

// Save writes the bundle (0644: it contains no secrets).
func (b *Bundle) Save(path string) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil { //nolint:gosec // public material
		return err
	}
	return os.Rename(tmp, path)
}

// ConfigUpdate decodes the update.
func (b *Bundle) ConfigUpdate() (*cb.ConfigUpdate, error) {
	cu := &cb.ConfigUpdate{}
	if err := proto.Unmarshal(b.Update, cu); err != nil {
		return nil, fmt.Errorf("invalid config update: %w", err)
	}
	return cu, nil
}

// Signers lists the MSP IDs that have signed.
func (b *Bundle) Signers() []string {
	out := make([]string, len(b.Signatures))
	for i, s := range b.Signatures {
		out[i] = s.MSPID
	}
	return out
}

// HasSigned reports whether an MSP already signed.
func (b *Bundle) HasSigned(msp string) bool {
	for _, s := range b.Signatures {
		if s.MSPID == msp {
			return true
		}
	}
	return false
}

// Sign adds an admin's signature (once per MSP).
func (b *Bundle) Sign(id *pki.SigningIdentity) error {
	if b.HasSigned(id.MSPID) {
		return nil
	}
	cs, err := channelcfg.Sign(b.Update, id)
	if err != nil {
		return err
	}
	s := Signature{MSPID: id.MSPID, Header: cs.SignatureHeader, Signature: cs.Signature}
	if err := verify(b.Update, s); err != nil {
		return fmt.Errorf("self-check of new signature failed: %w", err)
	}
	b.Signatures = append(b.Signatures, s)
	return nil
}

// ConfigSignatures converts the collected signatures for envelope assembly.
func (b *Bundle) ConfigSignatures() []*cb.ConfigSignature {
	out := make([]*cb.ConfigSignature, len(b.Signatures))
	for i, s := range b.Signatures {
		out[i] = &cb.ConfigSignature{SignatureHeader: s.Header, Signature: s.Signature}
	}
	return out
}

// verify checks a signature against the certificate inside its header and that the header's
// MSP ID matches the claimed one. (Whether the certificate is a valid admin of that MSP is
// decided by the orderer; this catches tampering and mislabelling early.)
func verify(update []byte, s Signature) error {
	hdr := &cb.SignatureHeader{}
	if err := proto.Unmarshal(s.Header, hdr); err != nil {
		return err
	}
	sid := &mspa.SerializedIdentity{}
	if err := proto.Unmarshal(hdr.Creator, sid); err != nil {
		return err
	}
	if sid.Mspid != s.MSPID {
		return fmt.Errorf("header names MSP %q", sid.Mspid)
	}
	cert, err := pki.ParseCert(sid.IdBytes)
	if err != nil {
		return err
	}
	pub, ok := cert.PublicKey.(*ecdsa.PublicKey)
	if !ok {
		return errors.New("only ECDSA identities are supported")
	}
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(s.Signature, &sig); err != nil {
		return err
	}
	digest := sha256.Sum256(append(append([]byte{}, s.Header...), update...))
	if !ecdsa.Verify(pub, digest[:], sig.R, sig.S) {
		return errors.New("signature does not verify")
	}
	return nil
}
