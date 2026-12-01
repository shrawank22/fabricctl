#!/usr/bin/env bash
# Single-operator regression: one operator runs every org (development layout, 3 virtual
# hosts). Covers network creation, BFT fault tolerance, peer/org and orderer add/remove.
# Usage: tests/scenarios/single-operator.sh [workdir]   (requires `make build`)
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FC=${FABRICCTL:-$ROOT/bin/fabricctl}
W=${1:-$(mktemp -d /tmp/fabricctl-so.XXXX)}
# A dedicated network name: compose projects and container names derive from it, so tests
# never collide with a network the operator is running (e.g. the quickstart "demo").
NET=fctest-so
sed -e "s#path: ../../tests/fixtures/chaincode/kv#path: $ROOT/tests/fixtures/chaincode/kv#" -e "s/^name: demo$/name: $NET/" \
  "$ROOT/examples/local/network.yaml" > "$W/network.yaml"
fc() { (cd "$W" && "$FC" "$@"); }
quiet() { fc "$@" >/dev/null 2>&1; }
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
expect() { local want=$1; shift; local got; got=$(fc "$@" 2>/dev/null | tail -1); [ "$got" = "$want" ] || fail "$* -> '$got', want '$want'"; }
heights() { fc channel info mychannel 2>/dev/null | grep -E '^[A-Za-z0-9]+/orderer' | awk '{print $2}' | sort -u | wc -l; }
trap 'quiet clean -y || true' EXIT

echo "== 1. network up, invoke and query"
out=$(fc up 2>&1) || { echo "$out" | tail -5; fail up; }
grep -q "NOT BYZANTINE FAULT TOLERANT" <<<"$out" || fail "placement-safety warning expected (4 orderers on one machine)"
grep -q "NOT DECENTRALISED" <<<"$out" || fail "trust-concentration note expected (one orderer org runs all orderers)"
pass "placement-safety warning and trust-concentration note shown"
expect committed cc invoke kv put k v -C mychannel --as Org1
expect v cc query kv get k -C mychannel --as Org2
[ "$(fc up 2>&1 | grep -c 'step=')" = 0 ] || fail "re-running up must be a no-op"
pass "network, transactions, idempotent up"

echo "== 2. BFT fault tolerance (n=4, f=1)"
docker stop $NET-ordererorg-orderer2 >/dev/null
expect committed cc invoke kv put f1 ok -C mychannel --as Org1
docker stop $NET-ordererorg-orderer3 >/dev/null
set +e; (cd "$W" && timeout 40 "$FC" cc invoke kv put f2 stall -C mychannel --as Org1) >/dev/null 2>&1; rc=$?; set -e
[ $rc -ne 0 ] || fail "with 2 of 4 orderers down ordering must stall"
docker start $NET-ordererorg-orderer2 $NET-ordererorg-orderer3 >/dev/null
expect committed cc invoke kv put f3 recovered -C mychannel --as Org2
for i in $(seq 1 60); do [ "$(heights)" = 1 ] && break; sleep 2; done
[ "$(heights)" = 1 ] || fail "orderers did not converge after restart"
pass "1 down: commits; 2 down: stalls; restart: recovers and converges"

echo "== 3. peer/org add and remove"
quiet peer add Org1 --host h2 || fail "peer add"
quiet org add Org3 --peers 1 || fail "org add"
sed -i "s/OR('Org1MSP.peer','Org2MSP.peer')/OR('Org1MSP.peer','Org2MSP.peer','Org3MSP.peer')/" "$W/network.yaml"
quiet cc upgrade kv || fail "cc upgrade"
expect committed cc invoke kv put o3 hi -C mychannel --as Org3
set +e; quiet org remove Org3 -y; rc=$?; set -e
[ $rc -ne 0 ] || fail "org remove must be refused while the policy names Org3"
sed -i "s/,'Org3MSP.peer')/)/" "$W/network.yaml"
quiet cc upgrade kv
quiet org remove Org3 --purge -y || fail "org remove"
quiet peer remove Org1 peer0 --purge -y || fail "anchor peer remove"
expect committed cc invoke kv put after ok -C mychannel --as Org1
pass "peer/org lifecycle with endorsement-policy guard"

echo "== 4. orderer add/remove and orderer orgs"
quiet orderer add --org OrdererOrg --host h3 || fail "orderer add"
quiet org add OrdOrg2 --orderer --orderers 1 --host h1 || fail "orderer org add"
docker stop $NET-ordererorg-orderer2 $NET-ordererorg-orderer4 >/dev/null
expect committed cc invoke kv put q4 ok -C mychannel --as Org2   # 4 of 6 live: new consenters vote
docker start $NET-ordererorg-orderer2 $NET-ordererorg-orderer4 >/dev/null
for i in $(seq 1 60); do [ "$(heights)" = 1 ] && break; sleep 2; done
quiet orderer remove OrdererOrg/orderer5 --purge -y || fail "orderer remove"
set +e; quiet orderer remove OrdOrg2/orderer1 -y; rc=$?; set -e
[ $rc -ne 0 ] || fail "removing the last orderer of an org directly must be refused"
quiet org remove OrdOrg2 --purge -y || fail "orderer org remove"
set +e; quiet orderer remove OrdererOrg/orderer1 -y; rc=$?; set -e
[ $rc -ne 0 ] || fail "dropping below 4 consenters must be refused"
expect committed cc invoke kv put end ok -C mychannel --as Org1
pass "orderer lifecycle, quorum participation, minimum enforced"
echo "ALL PASSED"
