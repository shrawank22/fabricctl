#!/usr/bin/env bash
# Day-2 operations on a dedicated network (fctest-ops): doctor, revocation, re-enrolment,
# snapshots, restore, host migration and monitoring.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FC=${FABRICCTL:-$ROOT/bin/fabricctl}
W=${1:-$(mktemp -d /tmp/fabricctl-ops.XXXX)}
NET=fctest-ops
cat > "$W/network.yaml" <<EOF
apiVersion: fabricctl/v1
name: $NET
hosts:
  - { name: n1, address: localhost, zone: a }
  - { name: n2, address: localhost, zone: b }
  - { name: n3, address: localhost, zone: c }
  - { name: n4, address: localhost, zone: d }
consensus: { placement: { allowUnsafe: true } }
ordererOrgs: [ { name: OrdererOrg, ca: { host: n1 }, orderers: { count: 4 } } ]
peerOrgs:
  - name: Org1
    ca: { host: n1 }
    peers: [ { name: peer0, host: n2 }, { name: peer1, host: n3 } ]
    users: [ { name: alice, attrs: { role: tester } } ]
  - { name: Org2, ca: { host: n1 }, peers: [ { name: peer0, host: n3 } ] }
channels: [ { name: mychannel, peerOrgs: [Org1, Org2] } ]
chaincodes: [ { name: kv, path: $ROOT/tests/fixtures/chaincode/kv, channels: [mychannel] } ]
monitoring: { enabled: true, host: n1 }
EOF
fc() { (cd "$W" && "$FC" "$@"); }
quiet() { fc "$@" >/dev/null 2>&1; }
pass() { echo "PASS: $*"; }
fail() { echo "FAIL: $*" >&2; exit 1; }
last() { fc "$@" 2>/dev/null | tail -1; }
trap 'quiet clean -y || true' EXIT
prom() { python3 -c "import json;print(json.load(open('$W/.fabricctl/state.json'))['nodes']['monitoring/prometheus']['ports']['listen'])"; }

echo "== 1. up with monitoring; doctor"
quiet up || fail up
fc doctor >/dev/null 2>&1 || fail "doctor must pass on a fresh network"
P=127.0.0.1:$(prom)
for _ in $(seq 1 30); do [ "$(curl -s $P/api/v1/targets | jq '[.data.activeTargets[] | select(.health=="up")] | length')" = 13 ] && break; sleep 3; done
[ "$(curl -s $P/api/v1/targets | jq '[.data.activeTargets[] | select(.health=="up")] | length')" = 13 ] || fail "prometheus must scrape 13 targets"
pass "doctor clean; Prometheus scrapes all 13 operations endpoints"

echo "== 2. revoke a user"
[ "$(last cc invoke kv put a 1 -C mychannel --as Org1 --user alice)" = committed ] || fail "alice before revocation"
quiet identity revoke Org1 alice -y || fail revoke
out=$(fc cc invoke kv put b 2 -C mychannel --as Org1 --user alice 2>&1 || true)
grep -q "access denied" <<<"$out" || { echo "$out" | tail -5; fail "revoked alice must be rejected"; }
[ "$(last cc invoke kv put c 3 -C mychannel --as Org1)" = committed ] || fail "admin after revocation"
pass "revoked identity rejected network-wide; others unaffected"

echo "== 3. re-enrol an orderer with its existing key; it still votes"
O="$W/.fabricctl/orgs/OrdererOrg/nodes/orderer1/signcert.pem"
before=$(openssl x509 -in "$O" -noout -serial -pubkey | sha256sum); pk1=$(openssl x509 -in "$O" -noout -pubkey | sha256sum)
quiet identity reenroll OrdererOrg orderer1 || fail reenroll
[ "$(openssl x509 -in "$O" -noout -serial -pubkey | sha256sum)" != "$before" ] || fail "certificate must change"
[ "$(openssl x509 -in "$O" -noout -pubkey | sha256sum)" = "$pk1" ] || fail "public key must be kept"
docker stop $NET-ordererorg-orderer2 >/dev/null
[ "$(timeout 150 "$FC" -f "$W/network.yaml" cc invoke kv put d 4 -C mychannel --as Org2 2>/dev/null | tail -1)" = committed ] || fail "rotated orderer1 must take part in quorum"
docker start $NET-ordererorg-orderer2 >/dev/null
pass "new certificate, same key, still a voting consenter"

echo "== 4. snapshot onboarding and restore"
quiet peer add Org1 --host n4 --from-snapshot Org1/peer0 || fail "peer add --from-snapshot"
docker logs $NET-org1-peer2 2>&1 | grep >/dev/null "Created ledger \[mychannel\] from snapshot" || fail "peer2 must be built from a snapshot"
quiet restore Org1/peer1 --from Org1/peer0 -y || fail restore
docker logs $NET-org1-peer1 2>&1 | grep >/dev/null "Created ledger \[mychannel\] from snapshot" || fail "peer1 must be rebuilt from a snapshot"
[ "$(last cc invoke kv put e 5 -C mychannel --as Org1)" = committed ] || fail "invoke after restore"
pass "peer onboarded from a snapshot; damaged peer restored from a snapshot"

echo "== 5. host removal and migration; monitoring follows"
quiet host remove n4 -y && fail "removing a host that runs nodes must be refused"
quiet host remove n4 --migrate --to n2 -y || fail "migrate"
fc host list 2>/dev/null | grep >/dev/null "^n4 " && fail "n4 must be gone"
fc doctor >/dev/null 2>&1 || fail "doctor after migration"
sleep 3
[ "$(curl -s $P/api/v1/targets | jq '[.data.activeTargets[] | select(.labels.host=="n4")] | length')" = 0 ] || fail "prometheus must stop scraping n4"
[ "$(last cc invoke kv put f 6 -C mychannel --as Org2)" = committed ] || fail "invoke after migration"
pass "nodes migrated one at a time; doctor clean; monitoring targets updated"
echo "ALL PASSED"
