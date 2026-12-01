package main

import (
	"fmt"

	"github.com/hyperledger/fabric-contract-api-go/v2/contractapi"
)

// MSP IDs with authority in this example network. Attributes alone are not enough for
// authority-bearing actions: every org's CA can put any attribute into its own users'
// certificates, so the issuing MSP is checked too.
const (
	ManufacturerMSP = "ManufacturerMSP"
	RegulatorMSP    = "RegulatorMSP"
)

// Roles carried in the `role` certificate attribute (registered with ecert=true).
const (
	RoleProduction    = "production"
	RoleInspector     = "inspector"
	RoleRecallOfficer = "recall-officer"
	RoleCarrier       = "carrier"
)

type caller struct {
	MSP  string
	Role string
	ID   string
}

func whoami(ctx contractapi.TransactionContextInterface) (caller, error) {
	ci := ctx.GetClientIdentity()
	msp, err := ci.GetMSPID()
	if err != nil {
		return caller{}, err
	}
	role, _, err := ci.GetAttributeValue("role")
	if err != nil {
		return caller{}, err
	}
	id, err := ci.GetID()
	if err != nil {
		return caller{}, err
	}
	return caller{MSP: msp, Role: role, ID: id}, nil
}

func (c caller) require(msp, role string) error {
	if msp != "" && c.MSP != msp {
		return fmt.Errorf("access denied: requires an identity of %s (caller is %s)", msp, c.MSP)
	}
	if role != "" && c.Role != role {
		return fmt.Errorf("access denied: requires role %q (caller has %q)", role, c.Role)
	}
	return nil
}
