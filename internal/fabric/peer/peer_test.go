package peer

import (
	"encoding/json"
	"testing"
)

// Guards the JSON shape of `peer lifecycle chaincode queryapproved -O json` (Fabric 3.1).
func TestQueryApprovedShape(t *testing.T) {
	out := `{"sequence":1,"version":"1.0","source":{"Type":{"LocalPackage":{"package_id":"kv_1.0:abc"}}}}`
	var res struct {
		Version string `json:"version"`
		Source  struct {
			Type struct {
				LocalPackage struct {
					PackageID string `json:"package_id"`
				} `json:"LocalPackage"`
			} `json:"Type"`
		} `json:"source"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || res.Source.Type.LocalPackage.PackageID != "kv_1.0:abc" {
		t.Fatalf("parse: %+v %v", res, err)
	}
}
