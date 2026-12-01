#!/usr/bin/env bash
# Supply chain example end to end on its own network name (fctest-sc) and ports (18081-18086):
# full simulation, state-based endorsement check, and a logistics org joining live.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FC=${FABRICCTL:-$ROOT/bin/fabricctl}
W=${1:-$(mktemp -d /tmp/fabricctl-sc.XXXX)}
export API_BASE=18081 FABRICCTL="$FC"
# Copy the example without anything a local run of it left behind (state, keys, builds).
tar -C "$ROOT/examples/supply-chain" --exclude=./.fabricctl --exclude=./.profiles --exclude=./.run \
  --exclude=node_modules --exclude=dist -cf - . | tar -C "$W" -xf -
rm -rf "$W/.fabricctl" "$W/.profiles" "$W/.run"
sed -i 's/^name: supplychain$/name: fctest-sc/' "$W/network.yaml"
# The explorer image is built from the repo (`make explorer-image`); skip it if absent.
VER=$("$FC" version | awk 'NR==1{print $2}')
docker image inspect "fabricctl/explorer:$VER" >/dev/null 2>&1 || sed -i '/^explorer:/d' "$W/network.yaml"
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
cleanup() { (cd "$W" && scripts/stop-apis.sh >/dev/null 2>&1; "$FC" clean -y >/dev/null 2>&1) || true; }
trap cleanup EXIT
cd "$W"

echo "== 1. network up (4 participants, 4 independent orderer orgs)"
out=$("$FC" up 2>&1) || { echo "$out" | tail -5; fail up; }
grep -q "NOT DECENTRALISED" <<<"$out" && fail "one orderer per org must not trigger the trust-concentration note"
pass "network up; ordering decentralised (no org runs more than f orderers)"
if grep -q "^explorer:" network.yaml; then
  EP=$(python3 -c "import json;print(json.load(open('.fabricctl/state.json'))['nodes']['explorer/explorer']['ports']['listen'])")
  curl -fs "127.0.0.1:$EP/api/channels/supplychain/config" | jq -e '.consenters | length == 4' >/dev/null || fail "explorer"
  pass "explorer serves the channel (4 consenters)"
fi

echo "== 2. REST APIs and full simulation"
scripts/start-apis.sh >/dev/null || fail "start APIs"
scripts/simulate.sh | grep -E "PASS|FAIL|SIMULATION" | sed 's/^/   /'
pass "simulation"

echo "== 2b. web UI builds (TypeScript check) and serves through its API proxy"
scripts/start-ui.sh >/dev/null || fail "start UI"
curl -fs 127.0.0.1:5173/ | grep >/dev/null "Supply Chain Traceability" || fail "UI index"
curl -fs "127.0.0.1:5173/api/retailer/batches?owner=RetailerMSP" | jq -e 'length > 0' >/dev/null || fail "UI proxy to the Retailer API"
pass "UI built and proxying to the per-org APIs"

echo "== 3. state-based endorsement enforced at validation"
(cd client && go run ./cmd/sbe-check ../.profiles) | sed 's/^/   /'
pass "sbe-check"

echo "== 4. Logistics joins the running network"
"$FC" org add Logistics --peers 1 --host site-dist >/dev/null 2>&1 || fail "org add Logistics"
"$FC" identity enroll Logistics driver --attr role=carrier >/dev/null 2>&1 || fail "enroll driver"
"$FC" profile Logistics -O .profiles/Logistics >/dev/null
./.run/scapi -profile .profiles/Logistics -user driver -listen 127.0.0.1:$((API_BASE+5)) >.run/api-$((API_BASE+5)).log 2>&1 &
echo $! > .run/api-$((API_BASE+5)).pid
for _ in $(seq 1 30); do curl -fs 127.0.0.1:$((API_BASE+5))/healthz >/dev/null && break; sleep 1; done
B=$(curl -fs "127.0.0.1:$((API_BASE+2))/batches?owner=RetailerMSP" | jq -r '[.[] | select(.status=="ACTIVE")][0].id')
code() { curl -s -o /dev/null -w '%{http_code}' -X "$1" "127.0.0.1:$((API_BASE+5))$2" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
[ "$(code POST /batches/$B/shipment-events '{"type":"DELIVERED_TO_STORE","location":"Store","eventTime":"2026-01-01T00:00:00Z"}')" = 200 ] || fail "carrier must record events"
[ "$(code POST /batches/$B/transfer '{"to":"LogisticsMSP","terms":{"price":1,"currency":"EUR"}}')" = 403 ] || fail "carrier must not transfer"
[ "$(code GET "/batches/$B/terms?between=DistributorMSP,RetailerMSP")" = 403 ] || fail "carrier must not read prices"
pass "carrier records deliveries; cannot transfer batches or read prices"
echo "ALL PASSED"
