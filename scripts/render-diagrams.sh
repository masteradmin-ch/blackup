#!/usr/bin/env bash
# Renders docs/diagrams/*.html to PNG next to them (needs Node.js; installs Chromium for Playwright once).
set -euo pipefail
cd "$(dirname "$0")/../docs/diagrams"
npx -y playwright@1 install chromium >/dev/null
for f in *.html; do
  npx -y playwright@1 screenshot --full-page --viewport-size=1200,800 "file://$PWD/$f" "${f%.html}.png"
  echo "rendered ${f%.html}.png"
done
