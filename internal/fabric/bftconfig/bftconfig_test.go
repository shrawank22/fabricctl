package bftconfig

import (
	"os"
	"strings"
	"testing"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/channelcfg"
)

// testdata/bft-genesis.block is a genesis block produced by Fabric 3.1.5's configtxgen for a
// 4-consenter SmartBFT channel (public certificates only).
func genesisConfig(t *testing.T) *cb.Config {
	t.Helper()
	raw, err := os.ReadFile("testdata/bft-genesis.block")
	if err != nil {
		t.Fatal(err)
	}
	var b cb.Block
	if err := proto.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	cfg, err := channelcfg.ConfigFromBlock(&b)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestEncodingMatchesConfigtxgen(t *testing.T) {
	cfg := genesisConfig(t)
	cs, err := Consenters(cfg)
	if err != nil || len(cs) != 4 {
		t.Fatalf("consenters: %d %v", len(cs), err)
	}
	// Our BlockValidation encoding must be byte-identical to Fabric's, or orderers reject updates.
	if err := Verify(cfg); err != nil {
		t.Fatalf("configtxgen output must verify: %v", err)
	}
	opts, err := Options(cfg)
	if err != nil || opts.RequestBatchMaxCount == 0 {
		t.Fatalf("smartbft options: %v", err)
	}
}

func TestAddRemoveConsenterKeepsConfigValid(t *testing.T) {
	cfg := genesisConfig(t)
	cs, _ := Consenters(cfg)
	tx := configtx.New(cfg)

	newC := proto.Clone(cs[0]).(*cb.Consenter)
	newC.Id, newC.Port = 99, 9999
	if err := AddConsenter(&tx, newC); err != nil {
		t.Fatal(err)
	}
	if err := Verify(tx.UpdatedConfig()); err != nil {
		t.Fatalf("after add: %v", err)
	}
	if err := AddConsenter(&tx, newC); err != nil {
		t.Fatalf("re-adding the same consenter must be idempotent: %v", err)
	}
	dupID := proto.Clone(newC).(*cb.Consenter)
	dupID.Port = 9998
	if err := AddConsenter(&tx, dupID); err == nil {
		t.Fatal("duplicate consenter ID must be rejected")
	}
	upd, err := channelcfg.ComputeUpdate(&tx, "mychannel")
	if err != nil {
		t.Fatal(err)
	}
	var cu cb.ConfigUpdate
	_ = proto.Unmarshal(upd, &cu)
	og := cu.WriteSet.Groups[configtx.OrdererGroupKey]
	if og.Values[OrderersKey] == nil || og.Policies[BlockValidationKey] == nil {
		t.Fatal("update must carry both the consenter mapping and BlockValidation")
	}
	if len(cu.WriteSet.Groups[configtx.OrdererGroupKey].Groups) != 0 && hasModifiedOrg(&cu) {
		t.Fatal("a consenter update must not modify orgs")
	}

	// Back to 4 is allowed; below 4 is refused.
	if err := RemoveConsenter(&tx, 99); err != nil {
		t.Fatal(err)
	}
	if err := Verify(tx.UpdatedConfig()); err != nil {
		t.Fatalf("after remove: %v", err)
	}
	err = RemoveConsenter(&tx, cs[0].Id)
	if err == nil || !strings.Contains(err.Error(), "at least 4") {
		t.Fatalf("dropping below 4 must be refused, got %v", err)
	}
}

func hasModifiedOrg(cu *cb.ConfigUpdate) bool {
	for name, g := range cu.WriteSet.Groups[configtx.OrdererGroupKey].Groups {
		if r := cu.ReadSet.Groups[configtx.OrdererGroupKey].Groups[name]; r == nil || r.Version != g.Version {
			return true
		}
	}
	return false
}

func TestSetOptions(t *testing.T) {
	cfg := genesisConfig(t)
	tx := configtx.New(cfg)
	opts, _ := Options(cfg)
	opts.SyncOnStart = true
	opts.ViewChangeTimeout = "45s"
	if err := SetOptions(&tx, opts); err != nil {
		t.Fatal(err)
	}
	got, err := Options(tx.UpdatedConfig())
	if err != nil || !got.SyncOnStart || got.ViewChangeTimeout != "45s" {
		t.Fatalf("options not applied: %v %v", got, err)
	}
	if err := Verify(tx.UpdatedConfig()); err != nil {
		t.Fatal(err)
	}
	cs1, _ := Consenters(cfg)
	cs2, _ := Consenters(tx.UpdatedConfig())
	if len(cs1) != len(cs2) {
		t.Fatal("an options update must not touch consenters")
	}
	opts.LeaderRotation = 2 // ROTATION_ON
	if err := SetOptions(&tx, opts); err == nil {
		t.Fatal("leader rotation must be refused")
	}
}
