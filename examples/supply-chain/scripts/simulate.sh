#!/usr/bin/env bash
# Full supply chain flow against the REST APIs (scripts/start-apis.sh), with assertions:
# manufacture -> inspect -> split -> ship -> distribute -> retail -> merge -> recall.
set -euo pipefail
BASE=${API_BASE:-8081}
MFG=127.0.0.1:$BASE DIST=127.0.0.1:$((BASE+1)) RET=127.0.0.1:$((BASE+2)) INSP=127.0.0.1:$((BASE+3)) RECALL=127.0.0.1:$((BASE+4))
GTIN=09506000134352
RUN=$(date +%s)            # unique IDs so the simulation can be re-run on the same ledger
LOT1="LOT-$RUN-A" LOT2="LOT-$RUN-B" MLOT="LOT-$RUN-M"
B1="B-$RUN-1" B2="B-$RUN-2" B1A="B-$RUN-1A" B1B="B-$RUN-1B" M1="B-$RUN-M"

step() { echo; echo "== $*"; }
pass() { echo "   PASS: $*"; }
fail() { echo "   FAIL: $*" >&2; exit 1; }
# call METHOD HOST PATH [JSON] -> prints body; sets CODE
call() {
  local out; out=$(curl -s -w '\n%{http_code}' -X "$1" "http://$2$3" -H 'Content-Type: application/json' ${4:+-d "$4"})
  CODE=${out##*$'\n'}; BODY=${out%$'\n'*}; echo "$BODY"
}
ok() { call "$@" >/dev/null; [[ $CODE == 2* ]] || fail "$1 $3 -> HTTP $CODE: $BODY"; }
denied() { call "$@" >/dev/null; [[ $CODE != 2* ]] || fail "$1 $3 should have been refused"; echo "   refused as expected (HTTP $CODE): $(jq -r .error <<<"$BODY" | cut -c1-110)"; }
sha() { printf '%s' "$1" | sha256sum | cut -d' ' -f1; }

step "1. Manufacturer produces two lots and anchors the certificate of origin"
ok POST $MFG /batches "{\"id\":\"$B1\",\"gtin\":\"$GTIN\",\"lot\":\"$LOT1\",\"product\":\"Organic tomatoes\",\"quantity\":1000,\"unit\":\"kg\"}"
ok POST $MFG /batches "{\"id\":\"$B2\",\"gtin\":\"$GTIN\",\"lot\":\"$LOT2\",\"product\":\"Organic tomatoes\",\"quantity\":500,\"unit\":\"kg\"}"
ok POST $MFG /batches/$B1/documents "{\"kind\":\"certificate-of-origin\",\"sha256\":\"$(sha origin-$RUN)\",\"uri\":\"s3://docs/origin-$RUN.pdf\"}"
pass "batches $B1, $B2 created; document anchored by hash (file stays off-chain)"
denied POST $DIST /batches "{\"id\":\"X-$RUN\",\"gtin\":\"$GTIN\",\"lot\":\"L\",\"product\":\"fake\",\"quantity\":1,\"unit\":\"kg\"}"
pass "ABAC: only Manufacturer production staff can create batches"

step "2. Regulator inspects lot 1"
ok POST $INSP /batches/$B1/inspections "{\"result\":\"PASS\",\"certificateHash\":\"$(sha cert-$RUN)\",\"uri\":\"https://regulator.example/cert/$RUN\",\"notes\":\"pesticide residue below limits\"}"
pass "inspection recorded"

step "3. Manufacturer splits lot 1 for two customers"
ok POST $MFG /batches/$B1/split "{\"children\":[{\"id\":\"$B1A\",\"quantity\":600},{\"id\":\"$B1B\",\"quantity\":400}]}"
pass "$B1 -> $B1A (600 kg) + $B1B (400 kg), lineage kept"

step "4. Manufacturer -> Distributor transfer with private price"
ok POST $MFG /batches/$B1A/transfer '{"to":"DistributorMSP","terms":{"price":1200,"currency":"EUR"}}'
ok POST $DIST /batches/$B1A/shipment-events "{\"type\":\"PICKED_UP\",\"location\":\"Farm gate, Almería\",\"eventTime\":\"2026-11-09T06:00:00Z\"}"
ok POST $DIST /batches/$B1A/shipment-events "{\"type\":\"TEMP_EXCURSION\",\"location\":\"A7 motorway\",\"eventTime\":\"2026-11-09T09:12:00Z\",\"dataHash\":\"$(sha iot-$RUN)\",\"uri\":\"https://iot.example/readings/$RUN\"}"
denied POST $DIST /batches/$B1A/accept '{"terms":{"price":999,"currency":"EUR"}}'
pass "acceptance with different terms is rejected (hash mismatch)"
ok POST $DIST /batches/$B1A/accept '{"terms":{"price":1200,"currency":"EUR"}}'
[ "$(call GET $DIST /batches/$B1A | jq -r .owner)" = DistributorMSP ] || fail "owner"
pass "custody transferred (endorsed by both Manufacturer and Distributor peers)"

step "5. Price privacy"
[ "$(call GET $DIST "/batches/$B1A/terms?counterparty=ManufacturerMSP" | jq -r .price)" = 1200 ] || fail "Distributor must see the price"
[ "$(call GET $MFG "/batches/$B1A/terms?counterparty=DistributorMSP" | jq -r .price)" = 1200 ] || fail "Manufacturer must see the price"
pass "both trading partners read price 1200 EUR"
denied GET $INSP "/batches/$B1A/terms?between=ManufacturerMSP,DistributorMSP"
denied GET $RET "/batches/$B1A/terms?between=ManufacturerMSP,DistributorMSP"
grep -q '"price"' <(call GET $RET /batches/$B1A/provenance) && fail "price leaked into public provenance"
pass "Regulator and Retailer cannot see the Manufacturer-Distributor price; it is not on the public ledger"

step "6. Distributor -> Retailer"
ok POST $DIST /batches/$B1A/shipment-events "{\"type\":\"ARRIVED\",\"location\":\"Distribution centre Madrid\",\"eventTime\":\"2026-11-09T14:00:00Z\"}"
ok POST $DIST /batches/$B1A/transfer '{"to":"RetailerMSP","terms":{"price":1500,"currency":"EUR"}}'
ok POST $RET /batches/$B1A/accept '{"terms":{"price":1500,"currency":"EUR"}}'
denied GET $MFG "/batches/$B1A/terms?between=DistributorMSP,RetailerMSP"
pass "Retailer owns $B1A; the Manufacturer cannot see the Distributor-Retailer price"

step "7. Manufacturer merges the rest of lot 1 with lot 2 and sells it to the Retailer"
ok POST $MFG /batches/merge "{\"id\":\"$M1\",\"lot\":\"$MLOT\",\"parents\":[\"$B1B\",\"$B2\"]}"
ok POST $MFG /batches/$M1/transfer '{"to":"RetailerMSP","terms":{"price":700,"currency":"EUR"}}'
ok POST $RET /batches/$M1/accept '{"terms":{"price":700,"currency":"EUR"}}'
prov=$(call GET $RET /batches/$M1/provenance)
[ "$(jq '[.ancestors[].id] | sort' <<<"$prov" | tr -d ' \n')" = "[\"$B1\",\"$B1B\",\"$B2\"]" ] || fail "lineage: $(jq -c '[.ancestors[].id]' <<<"$prov")"
pass "provenance of $M1 walks back to $B1B, $B2 and the original $B1"

step "8. Recall of lot 1"
denied POST $RET /recalls "{\"gtin\":\"$GTIN\",\"lot\":\"$LOT1\",\"reason\":\"self-declared\"}"
denied POST $INSP /recalls "{\"gtin\":\"$GTIN\",\"lot\":\"$LOT1\",\"reason\":\"wrong role\"}"
pass "ABAC: only Regulator recall officers can recall"
ok POST $RECALL /recalls "{\"gtin\":\"$GTIN\",\"lot\":\"$LOT1\",\"reason\":\"Salmonella found in retained sample\"}"
impact=$(call GET $RECALL /recalls/$GTIN/$LOT1/impact)
echo "$impact" | jq -r '.[] | "   impacted: \(.id) lot=\(.lot) owner=\(.owner) depth=\(.depth)"'
for id in "$B1" "$B1A" "$B1B" "$M1"; do jq -e --arg id "$id" 'any(.id == $id)' <<<"$impact" >/dev/null || fail "$id missing from recall impact"; done
jq -e --arg id "$B2" 'any(.id == $id) | not' <<<"$impact" >/dev/null || fail "$B2 (other lot, not derived) must not be impacted"
pass "impact covers the lot, its split children and the merged batch at the Retailer; not the unrelated lot"
denied POST $RET /batches/$M1/transfer '{"to":"DistributorMSP","terms":{"price":1,"currency":"EUR"}}'
pass "batches derived from a recalled lot cannot be transferred"

step "9. Consumer scans the QR code"
trace=$(curl -fs "http://$RET/public/01/$GTIN/10/$LOT1")
[ "$(jq -r .recalled <<<"$trace")" = true ] || fail "public trace must show the recall"
jq -r '"   recalled=\(.recalled) reason=\(.recallReason)\n   custody of \(.batches[0].id): \(.batches[0].custodians | join(" -> "))"' <<<"$trace"
curl -fs -o /dev/null -w '   QR PNG: %{size_download} bytes, link %header{x-digital-link}\n' "http://$RET/public/qr/01/$GTIN/10/$LOT1"
pass "public trace by GS1 Digital Link"

step "10. Regulator clears the recall"
ok POST $RECALL /recalls/clear "{\"gtin\":\"$GTIN\",\"lot\":\"$LOT1\",\"reason\":\"re-test negative\"}"
[ "$(curl -fs "http://$RET/public/01/$GTIN/10/$LOT1" | jq -r .recalled)" = false ] || fail "recall must be cleared"
pass "recall cleared"
echo; echo "SIMULATION PASSED (run $RUN)"
