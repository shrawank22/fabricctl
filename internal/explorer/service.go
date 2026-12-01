package explorer

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	pb "github.com/hyperledger/fabric-protos-go-apiv2/peer"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer/lifecycle"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
)

// Service queries ledger data through the gateway (system chaincodes qscc and _lifecycle).
type Service struct {
	GW       *client.Gateway
	Channels []string
}

// ChainInfo is the current height and hash of a channel.
type ChainInfo struct {
	Channel     string `json:"channel"`
	Height      uint64 `json:"height"`
	CurrentHash string `json:"currentBlockHash"`
}

func (s *Service) qscc(ch string) *client.Contract { return s.GW.GetNetwork(ch).GetContract("qscc") }

func (s *Service) allowed(ch string) error {
	for _, c := range s.Channels {
		if c == ch {
			return nil
		}
	}
	return fmt.Errorf("channel %q is not served by this explorer", ch)
}

// Info returns the channel height.
func (s *Service) Info(ch string) (*ChainInfo, error) {
	if err := s.allowed(ch); err != nil {
		return nil, err
	}
	raw, err := s.qscc(ch).EvaluateTransaction("GetChainInfo", ch)
	if err != nil {
		return nil, err
	}
	bi := &cb.BlockchainInfo{}
	if err := proto.Unmarshal(raw, bi); err != nil {
		return nil, err
	}
	return &ChainInfo{Channel: ch, Height: bi.Height, CurrentHash: hex.EncodeToString(bi.CurrentBlockHash)}, nil
}

func (s *Service) rawBlock(ch string, n uint64) (*cb.Block, error) {
	raw, err := s.qscc(ch).EvaluateTransaction("GetBlockByNumber", ch, strconv.FormatUint(n, 10))
	if err != nil {
		return nil, err
	}
	b := &cb.Block{}
	return b, proto.Unmarshal(raw, b)
}

// Block returns one decoded block.
func (s *Service) Block(ch string, n uint64) (*Block, error) {
	if err := s.allowed(ch); err != nil {
		return nil, err
	}
	b, err := s.rawBlock(ch, n)
	if err != nil {
		return nil, err
	}
	return DecodeBlock(b)
}

// Blocks lists up to limit block summaries, newest first, starting below `before` (0 = tip).
func (s *Service) Blocks(ch string, before uint64, limit int) ([]BlockSummary, error) {
	info, err := s.Info(ch)
	if err != nil {
		return nil, err
	}
	top := info.Height
	if before > 0 && before < top {
		top = before
	}
	out := []BlockSummary{}
	for n := top; n > 0 && len(out) < limit; n-- {
		b, err := s.Block(ch, n-1)
		if err != nil {
			return nil, err
		}
		out = append(out, b.BlockSummary)
	}
	return out, nil
}

// Transaction returns a decoded transaction by ID.
func (s *Service) Transaction(ch, txID string) (*Tx, error) {
	if err := s.allowed(ch); err != nil {
		return nil, err
	}
	raw, err := s.qscc(ch).EvaluateTransaction("GetTransactionByID", ch, txID)
	if err != nil {
		return nil, err
	}
	pt := &pb.ProcessedTransaction{}
	if err := proto.Unmarshal(raw, pt); err != nil {
		return nil, err
	}
	envRaw, err := proto.Marshal(pt.TransactionEnvelope)
	if err != nil {
		return nil, err
	}
	tx, err := decodeEnvelope(envRaw, pb.TxValidationCode(pt.ValidationCode))
	if err != nil {
		return nil, err
	}
	if braw, err := s.qscc(ch).EvaluateTransaction("GetBlockByTxID", ch, txID); err == nil {
		b := &cb.Block{}
		if proto.Unmarshal(braw, b) == nil {
			tx.Block = b.Header.Number
		}
	}
	return tx, nil
}

// Chaincode is a committed chaincode definition.
type Chaincode struct {
	Name         string `json:"name"`
	Version      string `json:"version"`
	Sequence     int64  `json:"sequence"`
	InitRequired bool   `json:"initRequired"`
	Collections  int    `json:"collections"`
}

// Chaincodes lists committed chaincode definitions (_lifecycle).
func (s *Service) Chaincodes(ch string) ([]Chaincode, error) {
	if err := s.allowed(ch); err != nil {
		return nil, err
	}
	arg, err := proto.Marshal(&lifecycle.QueryChaincodeDefinitionsArgs{})
	if err != nil {
		return nil, err
	}
	raw, err := s.GW.GetNetwork(ch).GetContract("_lifecycle").Evaluate("QueryChaincodeDefinitions", client.WithBytesArguments(arg))
	if err != nil {
		return nil, err
	}
	res := &lifecycle.QueryChaincodeDefinitionsResult{}
	if err := proto.Unmarshal(raw, res); err != nil {
		return nil, err
	}
	out := []Chaincode{}
	for _, d := range res.ChaincodeDefinitions {
		c := Chaincode{Name: d.Name, Version: d.Version, Sequence: d.Sequence, InitRequired: d.InitRequired}
		if d.Collections != nil {
			c.Collections = len(d.Collections.Config)
		}
		out = append(out, c)
	}
	return out, nil
}

// Config returns the channel's current configuration summary (from the last config block).
func (s *Service) Config(ch string) (*ConfigSum, error) {
	info, err := s.Info(ch)
	if err != nil {
		return nil, err
	}
	tip, err := s.rawBlock(ch, info.Height-1)
	if err != nil {
		return nil, err
	}
	idx, err := lastConfigIndex(tip)
	if err != nil {
		return nil, err
	}
	cfgBlock, err := s.rawBlock(ch, idx)
	if err != nil {
		return nil, err
	}
	cfg, err := channelcfg.ConfigFromBlock(cfgBlock)
	if err != nil {
		return nil, err
	}
	return SummariseConfig(cfg), nil
}

// lastConfigIndex reads the last-config pointer from a block's signatures metadata.
func lastConfigIndex(b *cb.Block) (uint64, error) {
	if b.Metadata == nil || len(b.Metadata.Metadata) <= int(cb.BlockMetadataIndex_SIGNATURES) {
		return 0, fmt.Errorf("block %d has no signatures metadata", b.Header.Number)
	}
	md := &cb.Metadata{}
	if err := proto.Unmarshal(b.Metadata.Metadata[cb.BlockMetadataIndex_SIGNATURES], md); err != nil {
		return 0, err
	}
	obm := &cb.OrdererBlockMetadata{}
	if err := proto.Unmarshal(md.Value, obm); err != nil {
		return 0, err
	}
	if obm.LastConfig == nil {
		return 0, nil // genesis
	}
	return obm.LastConfig.Index, nil
}

// Subscribe streams decoded block summaries as they are committed.
func (s *Service) Subscribe(ctx context.Context, ch string, from uint64) (<-chan BlockSummary, error) {
	if err := s.allowed(ch); err != nil {
		return nil, err
	}
	events, err := s.GW.GetNetwork(ch).BlockEvents(ctx, client.WithStartBlock(from))
	if err != nil {
		return nil, err
	}
	out := make(chan BlockSummary)
	go func() {
		defer close(out)
		for b := range events {
			d, err := DecodeBlock(b)
			if err != nil {
				continue
			}
			select {
			case out <- d.BlockSummary:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}
