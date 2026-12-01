#!/usr/bin/env bash
cd "$(dirname "$0")/.."
for f in .run/api-*.pid; do [ -f "$f" ] && kill "$(cat "$f")" 2>/dev/null; rm -f "$f"; done
[ -f .run/ui.pid ] && { kill "$(cat .run/ui.pid)" 2>/dev/null; rm -f .run/ui.pid; }
echo "APIs and UI stopped"
