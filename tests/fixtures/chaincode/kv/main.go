// Command kv is a minimal key/value chaincode used by fabricctl's own tests. It runs as a
// service (ccaas): the peer connects to it at CHAINCODE_SERVER_ADDRESS.
package main

import (
	"fmt"
	"log"
	"os"

	"github.com/hyperledger/fabric-chaincode-go/v2/shim"
	"github.com/hyperledger/fabric-protos-go-apiv2/peer"
)

type kv struct{}

func (kv) Init(shim.ChaincodeStubInterface) *peer.Response { return shim.Success(nil) }

func (kv) Invoke(stub shim.ChaincodeStubInterface) *peer.Response {
	fn, args := stub.GetFunctionAndParameters()
	switch fn {
	case "put":
		if len(args) != 2 {
			return shim.Error("put <key> <value>")
		}
		if err := stub.PutState(args[0], []byte(args[1])); err != nil {
			return shim.Error(err.Error())
		}
		_ = stub.SetEvent("put", []byte(args[0]))
		return shim.Success(nil)
	case "get":
		if len(args) != 1 {
			return shim.Error("get <key>")
		}
		v, err := stub.GetState(args[0])
		if err != nil {
			return shim.Error(err.Error())
		}
		if v == nil {
			return shim.Error(fmt.Sprintf("key %q not found", args[0]))
		}
		return shim.Success(v)
	case "whoami":
		creator, err := stub.GetCreator()
		if err != nil {
			return shim.Error(err.Error())
		}
		return shim.Success(creator)
	}
	return shim.Error("unknown function " + fn)
}

func main() {
	srv := &shim.ChaincodeServer{
		CCID:     os.Getenv("CHAINCODE_ID"),
		Address:  os.Getenv("CHAINCODE_SERVER_ADDRESS"),
		CC:       kv{},
		TLSProps: shim.TLSProperties{Disabled: true},
	}
	if err := srv.Start(); err != nil {
		log.Fatalf("chaincode server: %v", err)
	}
}
