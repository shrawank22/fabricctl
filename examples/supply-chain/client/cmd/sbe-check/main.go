// Command sbe-check demonstrates that custody transfers are protected by state-based
// endorsement at VALIDATION time: an AcceptTransfer endorsed only by the receiver (as a
// malicious or buggy client might do) is ordered but invalidated by every peer, and the batch
// does not change hands.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/hyperledger/fabric-gateway/pkg/client"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"

	sc "supplychain/client"
)

func must[T any](v T, err error) T {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	return v
}

func contract(profile, user string) *client.Contract {
	gw, _, _, err := sc.Connect(profile, user)
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		os.Exit(1)
	}
	return gw.GetNetwork("supplychain").GetContract("supplychain")
}

func main() {
	profiles := os.Args[1] // directory containing Manufacturer/ and Distributor/ profiles
	mfg := contract(profiles+"/Manufacturer", "plant-operator")
	dist := contract(profiles+"/Distributor", "dispatcher")
	id := fmt.Sprintf("SBE-%d", time.Now().Unix())
	terms := map[string][]byte{"terms": []byte(`{"price":10,"currency":"EUR"}`)}

	must(mfg.SubmitTransaction("CreateBatch", id, "09506000134352", "LOT-"+id, "test", "1", "kg"))
	must(mfg.Submit("ProposeTransfer", client.WithArguments(id, "DistributorMSP"), client.WithTransient(terms)))

	// Endorse with the receiver's peer only, although the batch key now requires both parties.
	_, err := dist.Submit("AcceptTransfer", client.WithArguments(id), client.WithTransient(terms),
		client.WithEndorsingOrganizations("DistributorMSP"))
	var commitErr *client.CommitError
	if !errors.As(err, &commitErr) || commitErr.Code != peer.TxValidationCode_ENDORSEMENT_POLICY_FAILURE {
		fmt.Printf("FAIL: expected ENDORSEMENT_POLICY_FAILURE at validation, got: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("PASS: receiver-only acceptance was invalidated by the peers (%s)\n", commitErr.Code)

	var b struct{ Owner, Status string }
	_ = json.Unmarshal(must(mfg.EvaluateTransaction("ReadBatch", id)), &b)
	if b.Owner != "ManufacturerMSP" {
		fmt.Printf("FAIL: owner changed to %s\n", b.Owner)
		os.Exit(1)
	}
	fmt.Printf("PASS: batch %s still owned by %s (%s)\n", id, b.Owner, b.Status)

	// With both parties endorsing, the same acceptance succeeds.
	must(dist.Submit("AcceptTransfer", client.WithArguments(id), client.WithTransient(terms),
		client.WithEndorsingOrganizations("ManufacturerMSP", "DistributorMSP")))
	_ = json.Unmarshal(must(dist.EvaluateTransaction("ReadBatch", id)), &b)
	fmt.Printf("PASS: with both endorsements the transfer completes; owner is now %s\n", b.Owner)
}
