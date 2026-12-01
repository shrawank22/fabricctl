#!/usr/bin/env bash
# Build the web UI and serve it on http://127.0.0.1:5173, proxying /api/<persona> to the REST
# APIs started by start-apis.sh (API_BASE must match, default 8081).
set -euo pipefail
cd "$(dirname "$0")/../ui"
[ -d node_modules ] || npm ci --no-audit --no-fund
npm run build >/dev/null
mkdir -p ../.run
# Run vite itself (not via npm) so the recorded PID is the server process.
nohup ./node_modules/.bin/vite preview --port 5173 --host 127.0.0.1 --strictPort >../.run/ui.log 2>&1 &
echo $! > ../.run/ui.pid
for _ in $(seq 1 30); do curl -fs 127.0.0.1:5173 >/dev/null && break; sleep 1; done
echo "UI on http://127.0.0.1:5173 (log: .run/ui.log)"
