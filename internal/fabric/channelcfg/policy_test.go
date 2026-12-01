package channelcfg

import (
	"os"
	"strings"
	"testing"

	"github.com/hyperledger/fabric-config/configtx"
	cb "github.com/hyperledger/fabric-protos-go-apiv2/common"
	"google.golang.org/protobuf/proto"

	"github.com/your-org/fabricctl/internal/fabric/bftconfig"
)

func realGenesis(t *testing.T) *cb.Config {
	t.Helper()
	raw, err := os.ReadFile("../bftconfig/testdata/bft-genesis.block")
	if err != nil {
		t.Fatal(err)
	}
	var b cb.Block
	if err := proto.Unmarshal(raw, &b); err != nil {
		t.Fatal(err)
	}
	cfg, err := ConfigFromBlock(&b)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func update(t *testing.T, cfg *cb.Config, modify func(*configtx.ConfigTx)) *cb.ConfigUpdate {
	t.Helper()
	tx := configtx.New(cfg)
	modify(&tx)
	raw, err := ComputeUpdate(&tx, "mychannel")
	if err != nil {
		t.Fatal(err)
	}
	var cu cb.ConfigUpdate
	if err := proto.Unmarshal(raw, &cu); err != nil {
		t.Fatal(err)
	}
	return &cu
}

func TestPoliciesForAddingAnOrg(t *testing.T) {
	cfg := realGenesis(t)
	root, _ := selfSigned(t, "ca")
	tlsRoot, _ := selfSigned(t, "tlsca")
	org, err := OrgDefinition{Name: "Org3", MSPID: "Org3MSP", RootCerts: []string{root}, TLSRootCerts: []string{tlsRoot}}.Organization(true)
	if err != nil {
		t.Fatal(err)
	}
	cu := update(t, cfg, func(tx *configtx.ConfigTx) { _ = tx.Application().SetOrganization(org) })

	req := RequiredPolicies(cfg, cu)
	if len(req) != 1 || req[0] != "/Channel/Application/Admins" {
		t.Fatalf("adding an app org must require /Channel/Application/Admins, got %v", req)
	}
	// MAJORITY of {Org1, Org2} = both.
	if miss, _ := Missing(cfg, cu, []string{"Org1MSP"}); len(miss) != 1 {
		t.Fatalf("one of two orgs is not a majority: %v", miss)
	}
	if miss, _ := Missing(cfg, cu, []string{"Org1MSP", "Org2MSP"}); len(miss) != 0 {
		t.Fatalf("both orgs must satisfy it: %v", miss)
	}
	if miss, _ := Missing(cfg, cu, []string{"OrdererOrgMSP", "Org1MSP"}); len(miss) != 1 {
		t.Fatalf("orderer org admins do not count for the Application group: %v", miss)
	}
	if got := AdminMSPsOf(cfg, req[0]); strings.Join(got, ",") != "Org1MSP,Org2MSP" {
		t.Fatalf("possible signers: %v", got)
	}
	d := strings.Join(Describe(cfg, cu), "\n")
	if !strings.Contains(d, "ADD    /Channel/Application/Org3 (MSP Org3MSP)") {
		t.Fatalf("description:\n%s", d)
	}
}

func TestPoliciesForOwnAnchorPeer(t *testing.T) {
	cfg := realGenesis(t)
	cu := update(t, cfg, func(tx *configtx.ConfigTx) {
		_ = tx.Application().Organization("Org1").AddAnchorPeer(configtx.Address{Host: "new.example", Port: 7051})
	})
	if miss, _ := Missing(cfg, cu, []string{"Org1MSP"}); len(miss) != 0 {
		t.Fatalf("an org manages its own anchor peers alone: %v", miss)
	}
	if miss, _ := Missing(cfg, cu, []string{"Org2MSP"}); len(miss) == 0 {
		t.Fatal("another org must not be able to change Org1's anchor peers")
	}
	if d := strings.Join(Describe(cfg, cu), "\n"); !strings.Contains(d, "AnchorPeers") || !strings.Contains(d, "new.example:7051") {
		t.Fatalf("description:\n%s", d)
	}
}

func TestPoliciesForRemovingAnOrg(t *testing.T) {
	cfg := realGenesis(t)
	cu := update(t, cfg, func(tx *configtx.ConfigTx) { tx.Application().RemoveOrganization("Org2") })
	if d := strings.Join(Describe(cfg, cu), "\n"); !strings.Contains(d, "REMOVE /Channel/Application/Org2 (MSP Org2MSP)") {
		t.Fatalf("description:\n%s", d)
	}
	if miss, _ := Missing(cfg, cu, []string{"Org1MSP"}); len(miss) != 1 {
		t.Fatal("removing an org needs a majority of app org admins")
	}
}

func TestConsenterChangeNeedsOrdererAdmins(t *testing.T) {
	cfg := realGenesis(t)
	cs, err := bftconfig.Consenters(cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := proto.Clone(cs[0]).(*cb.Consenter)
	c.Id, c.Port = 50, 1
	cu := update(t, cfg, func(tx *configtx.ConfigTx) { _ = bftconfig.AddConsenter(tx, c) })
	req := RequiredPolicies(cfg, cu)
	if strings.Join(req, ",") != "/Channel/Orderer/Admins" {
		t.Fatalf("consenter changes must require the orderer admins: %v", req)
	}
	if miss, _ := Missing(cfg, cu, []string{"Org1MSP", "Org2MSP"}); len(miss) == 0 {
		t.Fatal("peer orgs alone must not be able to change the consenter set")
	}
	if miss, _ := Missing(cfg, cu, []string{"OrdererOrgMSP"}); len(miss) != 0 {
		t.Fatalf("the (only) orderer org can: %v", miss)
	}
	if d := strings.Join(Describe(cfg, cu), "\n"); !strings.Contains(d, "consenters 4 -> 5") || !strings.Contains(d, "+ consenter ID 50") {
		t.Fatalf("description:\n%s", d)
	}
}
