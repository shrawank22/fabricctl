// Package bftconfig edits the SmartBFT-specific parts of a channel config, which
// fabric-config v0.3.1 does not support: the consenter mapping (/Channel/Orderer/Orderers),
// the SmartBFT options (ConsensusType metadata) and the BlockValidation policy.
//
// Fabric 3.1's orderer verifies that BlockValidation is EXACTLY a signature policy requiring
// ceil((n+f+1)/2) of the n consenter identities, in consenter-mapping order
// (orderer/consensus/smartbft/configverifier.go). Every consenter change therefore rewrites
// BlockValidation in the same update; nothing else may change in that update.
package bftconfig

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	mspa "github.com/hyperledger/fabric-protos-go-apiv2/msp"
	ob "github.com/hyperledger/fabric-protos-go-apiv2/orderer"
	"github.com/hyperledger/fabric-protos-go-apiv2/orderer/smartbft"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/bft"
)

const (
	OrderersKey        = "Orderers"
	ConsensusTypeKey   = "ConsensusType"
	BlockValidationKey = "BlockValidation"
	TypeBFT            = "BFT"
)

func ordererGroup(cfg *cb.Config) (*cb.ConfigGroup, error) {
	g := cfg.GetChannelGroup().GetGroups()[configtx.OrdererGroupKey]
	if g == nil {
		return nil, errors.New("config has no Orderer group")
	}
	return g, nil
}

// ConsensusType returns the consensus type and its metadata.
func ConsensusType(cfg *cb.Config) (*ob.ConsensusType, error) {
	g, err := ordererGroup(cfg)
	if err != nil {
		return nil, err
	}
	v := g.Values[ConsensusTypeKey]
	if v == nil {
		return nil, errors.New("config has no ConsensusType")
	}
	ct := &ob.ConsensusType{}
	return ct, proto.Unmarshal(v.Value, ct)
}

// Options returns the SmartBFT options of a BFT channel.
func Options(cfg *cb.Config) (*smartbft.Options, error) {
	ct, err := ConsensusType(cfg)
	if err != nil {
		return nil, err
	}
	if ct.Type != TypeBFT {
		return nil, fmt.Errorf("channel consensus type is %q, not BFT", ct.Type)
	}
	opts := &smartbft.Options{}
	return opts, proto.Unmarshal(ct.Metadata, opts)
}

// Consenters returns the consenter mapping in order.
func Consenters(cfg *cb.Config) ([]*cb.Consenter, error) {
	g, err := ordererGroup(cfg)
	if err != nil {
		return nil, err
	}
	v := g.Values[OrderersKey]
	if v == nil {
		return nil, errors.New("config has no Orderers value (not a BFT channel?)")
	}
	o := &cb.Orderers{}
	if err := proto.Unmarshal(v.Value, o); err != nil {
		return nil, err
	}
	return o.ConsenterMapping, nil
}

// BlockValidationPolicy is the policy Fabric requires for a consenter set (identical to
// policies.EncodeBFTBlockVerificationPolicy).
func BlockValidationPolicy(cs []*cb.Consenter) (*cb.Policy, error) {
	n := len(cs)
	var identities []*mspa.MSPPrincipal
	var rules []*cb.SignaturePolicy
	for i, c := range cs {
		rules = append(rules, &cb.SignaturePolicy{Type: &cb.SignaturePolicy_SignedBy{SignedBy: int32(i)}})
		principal, err := proto.Marshal(&mspa.SerializedIdentity{Mspid: c.MspId, IdBytes: c.Identity})
		if err != nil {
			return nil, err
		}
		identities = append(identities, &mspa.MSPPrincipal{PrincipalClassification: mspa.MSPPrincipal_IDENTITY, Principal: principal})
	}
	env := &cb.SignaturePolicyEnvelope{
		Rule: &cb.SignaturePolicy{Type: &cb.SignaturePolicy_NOutOf_{NOutOf: &cb.SignaturePolicy_NOutOf{
			N: int32(bft.Quorum(n)), Rules: rules, //nolint:gosec // n is a small consenter count
		}}},
		Identities: identities,
	}
	raw, err := proto.Marshal(env)
	if err != nil {
		return nil, err
	}
	return &cb.Policy{Type: int32(cb.Policy_SIGNATURE), Value: raw}, nil
}

// setConsenters writes the mapping and the matching BlockValidation policy into the
// (updated) Orderer group, keeping existing mod policies.
func setConsenters(g *cb.ConfigGroup, cs []*cb.Consenter) error {
	raw, err := proto.Marshal(&cb.Orderers{ConsenterMapping: cs})
	if err != nil {
		return err
	}
	modPolicy := configtx.AdminsPolicyKey
	if v := g.Values[OrderersKey]; v != nil && v.ModPolicy != "" {
		modPolicy = v.ModPolicy
	}
	g.Values[OrderersKey] = &cb.ConfigValue{Value: raw, ModPolicy: modPolicy}
	pol, err := BlockValidationPolicy(cs)
	if err != nil {
		return err
	}
	bvMod := configtx.AdminsPolicyKey
	if p := g.Policies[BlockValidationKey]; p != nil && p.ModPolicy != "" {
		bvMod = p.ModPolicy
	}
	g.Policies[BlockValidationKey] = &cb.ConfigPolicy{Policy: pol, ModPolicy: bvMod}
	return nil
}

func updatedOrdererGroup(tx *configtx.ConfigTx) (*cb.ConfigGroup, error) {
	return ordererGroup(tx.UpdatedConfig())
}

// AddConsenter appends a consenter. IDs and endpoints must be unique; IDs are never reused.
func AddConsenter(tx *configtx.ConfigTx, c *cb.Consenter) error {
	g, err := updatedOrdererGroup(tx)
	if err != nil {
		return err
	}
	cs, err := Consenters(tx.UpdatedConfig())
	if err != nil {
		return err
	}
	for _, e := range cs {
		switch {
		case e.Id == c.Id && e.Host == c.Host && e.Port == c.Port && bytes.Equal(e.Identity, c.Identity):
			return nil // already present: idempotent
		case e.Id == c.Id:
			return fmt.Errorf("consenter ID %d already used by %s:%d", c.Id, e.Host, e.Port)
		case e.Host == c.Host && e.Port == c.Port:
			return fmt.Errorf("consenter endpoint %s:%d already in the set (ID %d)", c.Host, c.Port, e.Id)
		}
	}
	return setConsenters(g, append(cs, c))
}

// RemoveConsenter removes a consenter by ID, refusing to go below the BFT minimum.
func RemoveConsenter(tx *configtx.ConfigTx, id uint32) error {
	g, err := updatedOrdererGroup(tx)
	if err != nil {
		return err
	}
	cs, err := Consenters(tx.UpdatedConfig())
	if err != nil {
		return err
	}
	var out []*cb.Consenter
	for _, c := range cs {
		if c.Id != id {
			out = append(out, c)
		}
	}
	if len(out) == len(cs) {
		return nil // already removed: idempotent
	}
	if err := bft.CheckRemove(len(cs)); err != nil {
		return err
	}
	return setConsenters(g, out)
}

// Verify applies the same checks as Fabric's BFT config verifier, plus fabricctl's minimum
// consenter count. Used as a guard before submitting and by tests.
func Verify(cfg *cb.Config) error {
	g, err := ordererGroup(cfg)
	if err != nil {
		return err
	}
	cs, err := Consenters(cfg)
	if err != nil {
		return err
	}
	if len(cs) < bft.MinConsenters {
		return fmt.Errorf("%d consenters, SmartBFT needs at least %d", len(cs), bft.MinConsenters)
	}
	want, err := BlockValidationPolicy(cs)
	if err != nil {
		return err
	}
	got := g.Policies[BlockValidationKey]
	if got == nil || !proto.Equal(got.Policy, want) {
		return errors.New("BlockValidation policy does not match the consenter set")
	}
	opts, err := Options(cfg)
	if err != nil {
		return err
	}
	if opts.LeaderRotation == smartbft.Options_ROTATION_ON {
		return errors.New("leader rotation must be off for Fabric 3.1 SmartBFT")
	}
	return nil
}

// SetOptions replaces the SmartBFT options of a channel. Must be its own config update
// (never combined with consenter changes). Leader rotation stays off.
func SetOptions(tx *configtx.ConfigTx, opts *smartbft.Options) error {
	g, err := updatedOrdererGroup(tx)
	if err != nil {
		return err
	}
	ct, err := ConsensusType(tx.UpdatedConfig())
	if err != nil {
		return err
	}
	if ct.Type != TypeBFT {
		return fmt.Errorf("consensus type is %q, not BFT", ct.Type)
	}
	if opts.LeaderRotation == smartbft.Options_ROTATION_ON {
		return errors.New("leader rotation must be off for Fabric 3.1 SmartBFT")
	}
	meta, err := proto.Marshal(opts)
	if err != nil {
		return err
	}
	ct.Metadata = meta
	raw, err := proto.Marshal(ct)
	if err != nil {
		return err
	}
	modPolicy := configtx.AdminsPolicyKey
	if v := g.Values[ConsensusTypeKey]; v != nil && v.ModPolicy != "" {
		modPolicy = v.ModPolicy
	}
	g.Values[ConsensusTypeKey] = &cb.ConfigValue{Value: raw, ModPolicy: modPolicy}
	return nil
}
