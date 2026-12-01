#!/usr/bin/env bash
# Export a connection profile + wallet per org and start one REST API per identity:
#   (ports from API_BASE, default 8081)
#   8081 Manufacturer/plant-operator   8082 Distributor/dispatcher
#   8083 Retailer/store-manager (+ public trace endpoints)
#   8084 Regulator/inspector           8085 Regulator/recall-officer
set -euo pipefail
cd "$(dirname "$0")/.."
FC=${FABRICCTL:-../../bin/fabricctl}
BASE=${API_BASE:-8081}   # ports BASE..BASE+4
mkdir -p .profiles .run
(cd client && go build -o ../.run/scapi ./cmd/scapi)
for org in Manufacturer Distributor Retailer Regulator; do
  "$FC" profile "$org" -O ".profiles/$org" >/dev/null
done
start() { # port org user [extra flags]
  local port=$1 org=$2 user=$3; shift 3
  ./.run/scapi -profile ".profiles/$org" -user "$user" -listen "127.0.0.1:$port" "$@" >".run/api-$port.log" 2>&1 &
  echo $! > ".run/api-$port.pid"
}
start $((BASE+0)) Manufacturer plant-operator
start $((BASE+1)) Distributor dispatcher
start $((BASE+2)) Retailer store-manager -public -public-url http://127.0.0.1:$((BASE+2))
start $((BASE+3)) Regulator inspector
start $((BASE+4)) Regulator recall-officer
for port in $(seq $BASE $((BASE+4))); do
  for _ in $(seq 1 30); do curl -fs "127.0.0.1:$port/healthz" >/dev/null && break; sleep 1; done
  curl -fs "127.0.0.1:$port/healthz" >/dev/null || { echo "API on :$port failed, see .run/api-$port.log"; exit 1; }
done
echo "APIs up on 127.0.0.1:$BASE-$((BASE+4)) (logs in .run/)"
