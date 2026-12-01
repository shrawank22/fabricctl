package main

import "testing"

func TestTermsCollectionIsPairwiseAndSymmetric(t *testing.T) {
	a := termsCollection("ManufacturerMSP", "DistributorMSP")
	b := termsCollection("DistributorMSP", "ManufacturerMSP")
	if a != b || a != "termsDistributorManufacturer" {
		t.Fatalf("got %q / %q", a, b)
	}
}

func TestValidateNewBatch(t *testing.T) {
	if err := validateNewBatch("B-1", "09506000134352", "LOT-1", 10); err != nil {
		t.Fatal(err)
	}
	bad := []struct {
		id, gtin, lot string
		q             float64
	}{
		{"B 1", "09506000134352", "L", 1},  // space in id
		{"B-1", "123", "L", 1},             // short GTIN
		{"B-1", "09506000134352", "", 1},   // empty lot
		{"B-1", "09506000134352", "L", -1}, // negative quantity
	}
	for _, c := range bad {
		if validateNewBatch(c.id, c.gtin, c.lot, c.q) == nil {
			t.Errorf("expected rejection of %+v", c)
		}
	}
}

func TestRoleRequirement(t *testing.T) {
	c := caller{MSP: "ManufacturerMSP", Role: "production"}
	if c.require(ManufacturerMSP, RoleProduction) != nil {
		t.Fatal("matching MSP and role must pass")
	}
	// The same attribute issued by another org's CA must not grant authority.
	rogue := caller{MSP: "RetailerMSP", Role: "recall-officer"}
	if rogue.require(RegulatorMSP, RoleRecallOfficer) == nil {
		t.Fatal("an attribute from another MSP must not grant regulator authority")
	}
}
