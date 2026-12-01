// Command supplychain is the chaincode of the supply chain traceability example. It runs as a
// service (chaincode-as-a-service): the peer connects to CHAINCODE_SERVER_ADDRESS.
package main

import (
	"log"
	"os"

	"github.com/hyperledger/fabric-chaincode-go/v2/shim"
	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

func main() {
	cc, err := contractapi.NewChaincode(&SupplyChainContract{})
	if err != nil {
		log.Fatalf("create chaincode: %v", err)
	}
	cc.Info.Title = "supply-chain-traceability"
	cc.Info.Version = "1.0"
	srv := &shim.ChaincodeServer{
		CCID:     os.Getenv("CHAINCODE_ID"),
		Address:  os.Getenv("CHAINCODE_SERVER_ADDRESS"),
		CC:       cc,
		TLSProps: shim.TLSProperties{Disabled: true}, // peer and chaincode share a private host network
	}
	if err := srv.Start(); err != nil {
		log.Fatalf("chaincode server: %v", err)
	}
}
