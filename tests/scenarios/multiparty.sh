#!/usr/bin/env bash
# Multi-party scenario: four independent operators on one machine, each with its own
# network.yaml, state dir and ONLY its own keys. They exchange public org definitions, a
# genesis block and config-update bundles — nothing else.
#   A: orderer org (4 orderers) + Org1      B: Org2 only (no orderer rights)
#   C: Org3, joins later via import + bundle signed by B
#   D: independent orderer org, joins as consenter (co-signs its own addition)
# Usage: tests/scenarios/multiparty.sh [workdir]   (requires `make build`)
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FC=${FABRICCTL:-$ROOT/bin/fabricctl}
W=${1:-$(mktemp -d /tmp/fabricctl-mp.XXXX)}
CC="$ROOT/tests/fixtures/chaincode/kv"
POLICY="OR('Org1MSP.peer','Org2MSP.peer')"
mkdir -p "$W"/{A,B,C,D}

fc() { (cd "$W/$1" && shift && "$FC" "$@"); }
quiet() { fc "$@" >/dev/null 2>&1; }
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
expect() { local want=$1; shift; local got; got=$(fc "$@" 2>/dev/null | tail -1); [ "$got" = "$want" ] || fail "$* -> '$got', want '$want'"; }
cleanup() { for o in D C B A; do quiet "$o" clean -y || true; done; }
trap cleanup EXIT

chaincode_block() { cat <<EOF
chaincodes:
  - { name: kv, path: $CC, channels: [mychannel], endorsementPolicy: "$POLICY" }
EOF
}
cat > "$W/A/network.yaml" <<EOF
apiVersion: fabricctl/v1
name: fctest-mp
hosts:
  - { name: a1, address: localhost, ports: { range: [7000, 7499] } }
  - { name: a2, address: localhost, ports: { range: [7000, 7499] } }
consensus: { placement: { allowUnsafe: true } }
ordererOrgs: [ { name: OrdererOrg, ca: { host: a1 }, orderers: { count: 4 } } ]
peerOrgs:
  - { name: Org1, ca: { host: a2 }, peers: [ { name: peer0 } ] }
  - { name: Org2, external: true, definition: imports/Org2.json }
channels: [ { name: mychannel, peerOrgs: [Org1, Org2] } ]
$(chaincode_block)
EOF
peer_only() { cat <<EOF
apiVersion: fabricctl/v1
name: fctest-mp
hosts: [ { name: $2, address: localhost, ports: { range: [$3, $4] } } ]
peerOrgs: [ { name: $1, ca: { host: $2 }, peers: [ { name: peer0 } ] } ]
EOF
}
peer_only Org2 b1 7500 7999 > "$W/B/network.yaml"
peer_only Org3 c1 8000 8499 > "$W/C/network.yaml"
cat > "$W/D/network.yaml" <<EOF
apiVersion: fabricctl/v1
name: fctest-mp
hosts: [ { name: d1, address: localhost, ports: { range: [8500, 8999] } } ]
ordererOrgs: [ { name: IndepOrderer, ca: { host: d1 }, orderers: { nodes: [ { name: orderer1, host: d1 } ] } } ]
EOF
join_channel() { # $1 operator, $2 peer orgs, $3 orderer orgs, $4 with chaincode?
  cat >> "$W/$1/network.yaml" <<EOF
channels: [ { name: mychannel, peerOrgs: [$2], ordererOrgs: [$3] } ]
EOF
  [ "${4:-}" = cc ] && chaincode_block >> "$W/$1/network.yaml"
  return 0
}

echo "== 1. B, C, D bring up their own orgs and export public definitions"
for o in B C D; do quiet "$o" up || fail "$o up"; done
quiet B org export-definition Org2 -O "$W/org2.json"
quiet C org export-definition Org3 -O "$W/org3.json"
quiet D org export-definition IndepOrderer -O "$W/indep.json"
grep -q PRIVATE "$W"/*.json && fail "a definition contains private key material"
pass "definitions contain public material only"

echo "== 2. A creates the channel with B's org from its definition"
mkdir -p "$W/A/imports" && cp "$W/org2.json" "$W/A/imports/Org2.json"
quiet A up || fail "A up"
quiet A org export-definition OrdererOrg -O "$W/ordererorg.json"
quiet A org export-definition Org1 -O "$W/org1.json"
quiet A channel fetch mychannel oldest -O "$W/genesis.block"

echo "== 3. B joins with the genesis block, approves and commits the chaincode"
for f in ordererorg org1; do quiet B org import "$W/$f.json"; done
join_channel B "Org1, Org2" OrdererOrg cc
quiet B channel join mychannel --block "$W/genesis.block" || fail "B join"
expect "committed" A cc invoke kv put fromA a -C mychannel --as Org1
expect "a" B cc query kv get fromA -C mychannel --as Org2
expect "committed" B cc invoke kv put fromB b -C mychannel --as Org2
expect "b" A cc query kv get fromB -C mychannel --as Org1
pass "cross-operator transactions"

echo "== 4. C is added via import + bundle (needs Org2's signature)"
set +e; fc A org import "$W/org3.json" --channels mychannel >/dev/null 2>&1; rc=$?; set -e
[ $rc -eq 3 ] || fail "expected pending (exit 3), got $rc"
fc A configupdate export "$W"/A/.fabricctl/updates/mychannel-*.json -O "$W/add-org3.json" >/dev/null 2>&1
fc B configupdate inspect "$W/add-org3.json" 2>/dev/null | grep >/dev/null "ADD    /Channel/Application/Org3 (MSP Org3MSP)" || fail "inspect"
quiet B configupdate sign "$W/add-org3.json" -y || fail "B sign"
quiet B configupdate submit "$W/add-org3.json" -y || fail "B submit"
quiet A org import "$W/org3.json" --channels mychannel || fail "A resume should be a no-op"
for f in ordererorg org1 org2; do quiet C org import "$W/$f.json"; done
join_channel C "Org1, Org2, Org3" OrdererOrg cc
quiet C channel join mychannel || fail "C join"
expect "a" C cc query kv get fromA -C mychannel --as Org3
expect "committed" C cc invoke kv put fromC c -C mychannel --as Org3
expect "c" A cc query kv get fromC -C mychannel --as Org1
pass "org added through the multi-party bundle flow"

echo "== 5. D's independent orderer org joins the consenter set (co-signed by D)"
set +e; fc A org import "$W/indep.json" --channels mychannel >/dev/null 2>&1; rc=$?; set -e
[ $rc -eq 3 ] || fail "expected the consenter addition to need D's signature (exit 3), got $rc"
fc A configupdate export "$W"/A/.fabricctl/updates/mychannel-*.json -O "$W/add-consenter.json" >/dev/null 2>&1
for f in ordererorg org1 org2 org3; do quiet D org import "$W/$f.json"; done
join_channel D "Org1, Org2, Org3" "OrdererOrg, IndepOrderer"
quiet D configupdate sign "$W/add-consenter.json" -y || fail "D sign"
quiet D configupdate submit "$W/add-consenter.json" -y || fail "D submit"
quiet D channel join mychannel || fail "D join"
docker stop fctest-mp-ordererorg-orderer4 >/dev/null
expect "committed" B cc invoke kv put needsD yes -C mychannel --as Org2
docker start fctest-mp-ordererorg-orderer4 >/dev/null
pass "independent orderer is part of the quorum (4 of 5 live)"
echo "ALL PASSED"
