// Package explorer is a lightweight, project-agnostic Fabric block explorer: it reads blocks,
// transactions, chaincode definitions and channel configuration through the Fabric Gateway
// (qscc and _lifecycle queries) with a read-only member identity.
package explorer

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset"
	"github.com/hyperledger/fabric-protos-go-apiv2/ledger/rwset/kvrwset"
	mspa "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/bftconfig"
	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
)

// BlockSummary is a block as listed by the explorer.
type BlockSummary struct {
	Number       uint64    `json:"number"`
	DataHash     string    `json:"dataHash"`
	PreviousHash string    `json:"previousHash"`
	TxCount      int       `json:"txCount"`
	Timestamp    time.Time `json:"timestamp,omitzero"`
	IsConfig     bool      `json:"isConfig"`
	SizeBytes    int       `json:"sizeBytes"`
}

// Tx is a decoded transaction.
type Tx struct {
	ID         string     `json:"id"`
	Type       string     `json:"type"`
	Timestamp  time.Time  `json:"timestamp,omitzero"`
	Creator    string     `json:"creatorMSP"`
	CreatorCN  string     `json:"creatorCN,omitempty"`
	Chaincode  string     `json:"chaincode,omitempty"`
	Function   string     `json:"function,omitempty"`
	Args       []string   `json:"args,omitempty"`
	Validation string     `json:"validation"`
	Endorsers  []string   `json:"endorsers,omitempty"`
	Writes     []KVWrite  `json:"writes,omitempty"`
	Reads      int        `json:"reads"`
	Block      uint64     `json:"block"`
	Config     *ConfigSum `json:"config,omitempty"`
}

// KVWrite is one key written by a transaction (values are summarised, not shown in full).
type KVWrite struct {
	Namespace string `json:"namespace"`
	Key       string `json:"key"`
	Delete    bool   `json:"delete,omitempty"`
	ValueSize int    `json:"valueSize"`
	Private   bool   `json:"private,omitempty"` // a hashed private-data write (key hash shown)
}

// ConfigSum summarises a channel configuration.
type ConfigSum struct {
	Sequence      uint64      `json:"sequence"`
	Orgs          []string    `json:"applicationOrgs"`
	OrdererOrgs   []string    `json:"ordererOrgs"`
	Consenters    []Consenter `json:"consenters"`
	ConsensusType string      `json:"consensusType"`
}

// Consenter is a SmartBFT consenter.
type Consenter struct {
	ID   uint32 `json:"id"`
	Host string `json:"host"`
	Port uint32 `json:"port"`
	MSP  string `json:"msp"`
}

// Block is a block with its decoded transactions.
type Block struct {
	BlockSummary
	Transactions []Tx `json:"transactions"`
}

func hexHash(b []byte) string { return hex.EncodeToString(b) }

// blockSize is the serialized size of a block.
func blockSize(b *cb.Block) int { s, _ := proto.Marshal(b); return len(s) }

// DecodeBlock decodes a block and its transactions.
func DecodeBlock(b *cb.Block) (*Block, error) {
	out := &Block{BlockSummary: BlockSummary{
		Number: b.Header.Number, DataHash: hexHash(b.Header.DataHash), PreviousHash: hexHash(b.Header.PreviousHash),
		TxCount: len(b.Data.Data), SizeBytes: blockSize(b),
	}}
	var codes []byte
	if md := b.Metadata; md != nil && len(md.Metadata) > int(cb.BlockMetadataIndex_TRANSACTIONS_FILTER) {
		codes = md.Metadata[cb.BlockMetadataIndex_TRANSACTIONS_FILTER]
	}
	for i, raw := range b.Data.Data {
		code := pb.TxValidationCode_VALID
		if i < len(codes) {
			code = pb.TxValidationCode(codes[i])
		}
		tx, err := decodeEnvelope(raw, code)
		if err != nil {
			return nil, fmt.Errorf("block %d tx %d: %w", b.Header.Number, i, err)
		}
		tx.Block = b.Header.Number
		if tx.Type == cb.HeaderType_CONFIG.String() {
			out.IsConfig = true
		}
		if i == 0 {
			out.Timestamp = tx.Timestamp
		}
		out.Transactions = append(out.Transactions, *tx)
	}
	return out, nil
}

func decodeEnvelope(raw []byte, code pb.TxValidationCode) (*Tx, error) {
	env := &cb.Envelope{}
	if err := proto.Unmarshal(raw, env); err != nil {
		return nil, err
	}
	pl := &cb.Payload{}
	if err := proto.Unmarshal(env.Payload, pl); err != nil {
		return nil, err
	}
	ch := &cb.ChannelHeader{}
	if err := proto.Unmarshal(pl.Header.ChannelHeader, ch); err != nil {
		return nil, err
	}
	tx := &Tx{ID: ch.TxId, Type: cb.HeaderType(ch.Type).String(), Validation: code.String()}
	if ch.Timestamp != nil {
		tx.Timestamp = ch.Timestamp.AsTime().UTC()
	}
	sh := &cb.SignatureHeader{}
	if err := proto.Unmarshal(pl.Header.SignatureHeader, sh); err == nil {
		tx.Creator, tx.CreatorCN = identityOf(sh.Creator)
	}
	switch cb.HeaderType(ch.Type) {
	case cb.HeaderType_ENDORSER_TRANSACTION:
		decodeEndorserTx(pl.Data, tx)
	case cb.HeaderType_CONFIG:
		ce := &cb.ConfigEnvelope{}
		if err := proto.Unmarshal(pl.Data, ce); err == nil && ce.Config != nil {
			tx.Config = SummariseConfig(ce.Config)
		}
		if tx.ID == "" {
			sum := sha256.Sum256(raw)
			tx.ID = "config-" + hexHash(sum[:8])
		}
	}
	return tx, nil
}

func identityOf(serialized []byte) (msp, cn string) {
	sid := &mspa.SerializedIdentity{}
	if proto.Unmarshal(serialized, sid) != nil {
		return "", ""
	}
	if c, err := parseCertCN(sid.IdBytes); err == nil {
		cn = c
	}
	return sid.Mspid, cn
}

func decodeEndorserTx(data []byte, tx *Tx) {
	t := &pb.Transaction{}
	if proto.Unmarshal(data, t) != nil || len(t.Actions) == 0 {
		return
	}
	cap := &pb.ChaincodeActionPayload{}
	if proto.Unmarshal(t.Actions[0].Payload, cap) != nil {
		return
	}
	// Invocation: chaincode name, function and arguments from the proposal payload.
	cpp := &pb.ChaincodeProposalPayload{}
	if proto.Unmarshal(cap.ChaincodeProposalPayload, cpp) == nil {
		cis := &pb.ChaincodeInvocationSpec{}
		if proto.Unmarshal(cpp.Input, cis) == nil && cis.ChaincodeSpec != nil {
			if cis.ChaincodeSpec.ChaincodeId != nil {
				tx.Chaincode = cis.ChaincodeSpec.ChaincodeId.Name
			}
			if in := cis.ChaincodeSpec.Input; in != nil && len(in.Args) > 0 {
				tx.Function = printable(in.Args[0])
				for _, a := range in.Args[1:] {
					tx.Args = append(tx.Args, printable(a))
				}
			}
		}
	}
	if cap.Action == nil {
		return
	}
	for _, e := range cap.Action.Endorsements {
		msp, _ := identityOf(e.Endorser)
		tx.Endorsers = append(tx.Endorsers, msp)
	}
	sort.Strings(tx.Endorsers)
	prp := &pb.ProposalResponsePayload{}
	if proto.Unmarshal(cap.Action.ProposalResponsePayload, prp) != nil {
		return
	}
	act := &pb.ChaincodeAction{}
	if proto.Unmarshal(prp.Extension, act) != nil {
		return
	}
	rws := &rwset.TxReadWriteSet{}
	if proto.Unmarshal(act.Results, rws) != nil {
		return
	}
	for _, ns := range rws.NsRwset {
		kv := &kvrwset.KVRWSet{}
		if proto.Unmarshal(ns.Rwset, kv) == nil {
			tx.Reads += len(kv.Reads)
			for _, w := range kv.Writes {
				tx.Writes = append(tx.Writes, KVWrite{Namespace: ns.Namespace, Key: w.Key, Delete: w.IsDelete, ValueSize: len(w.Value)})
			}
		}
		for _, coll := range ns.CollectionHashedRwset {
			h := &kvrwset.HashedRWSet{}
			if proto.Unmarshal(coll.HashedRwset, h) == nil {
				for _, w := range h.HashedWrites {
					tx.Writes = append(tx.Writes, KVWrite{Namespace: ns.Namespace + "$" + coll.CollectionName,
						Key: hexHash(w.KeyHash)[:16] + "…", Delete: w.IsDelete, Private: true})
				}
			}
		}
	}
}

// printable shows UTF-8 text as is and binary data as a short hex prefix.
func printable(b []byte) string {
	for _, r := range string(b) {
		if r == 0xFFFD || (r < 0x20 && r != '\n' && r != '\t') {
			if len(b) > 16 {
				return fmt.Sprintf("0x%s… (%d bytes)", hex.EncodeToString(b[:16]), len(b))
			}
			return "0x" + hex.EncodeToString(b)
		}
	}
	if len(b) > 512 {
		return string(b[:512]) + "…"
	}
	return string(b)
}

// SummariseConfig extracts orgs, orderer orgs and the SmartBFT consenter set.
func SummariseConfig(c *cb.Config) *ConfigSum {
	s := &ConfigSum{Sequence: c.Sequence, Orgs: channelcfg.ApplicationOrgs(c)}
	sort.Strings(s.Orgs)
	if og := c.GetChannelGroup().GetGroups()["Orderer"]; og != nil {
		for name := range og.Groups {
			s.OrdererOrgs = append(s.OrdererOrgs, name)
		}
		sort.Strings(s.OrdererOrgs)
	}
	if ct, err := bftconfig.ConsensusType(c); err == nil {
		s.ConsensusType = ct.Type
	}
	if cs, err := bftconfig.Consenters(c); err == nil {
		for _, x := range cs {
			s.Consenters = append(s.Consenters, Consenter{ID: x.Id, Host: x.Host, Port: x.Port, MSP: x.MspId})
		}
	}
	return s
}
