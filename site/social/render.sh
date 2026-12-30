#!/usr/bin/env bash
# Renders preview.html to public/preview-en.png and preview-de.png (needs Node.js; installs Chromium for Playwright once).
set -euo pipefail
cd "$(dirname "$0")"
npx -y playwright@1 install chromium >/dev/null
for lang in en de; do
  npx -y playwright@1 screenshot --viewport-size=1200,630 "file://$PWD/preview.html?$lang" "../public/preview-$lang.png"
done
