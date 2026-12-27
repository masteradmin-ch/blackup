#!/usr/bin/env bash
# Tests for check-doc-links.sh with temporary markdown files.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
pass=0 failed=0

check() { # name want(0|1) file...
  local name=$1 want=$2 got=0; shift 2
  (cd "$tmp" && bash "$here/check-doc-links.sh" "$@" >/dev/null 2>&1) || got=1
  if [ "$got" = "$want" ]; then pass=$((pass + 1)); else failed=$((failed + 1)); echo "FAIL: $name (exit $got, want $want)"; fi
}

cat > "$tmp/t.md" <<'MD'
# Top

## snake_case name

## Same

## Same

<a id='old-anchor'></a>

[u](#snake_case-name) [d1](#same) [d2](#same-1) [q](#old-anchor) [f](other.md)
MD
echo x > "$tmp/other.md"
check "underscore, duplicates, single-quoted id, existing target" 0 t.md

printf '[x](#same-2)\n' > "$tmp/bad1.md"; cat "$tmp/t.md" >> "$tmp/bad1.md"
check "third duplicate does not exist" 1 bad1.md

printf '[x](missing.md)\n' > "$tmp/bad2.md"
check "missing target without anchor" 1 bad2.md

# shellcheck disable=SC2016
printf '```\n[x](#nowhere)\n```\n\n[ok](other.md)\n' > "$tmp/fenced.md"
check "link inside a fence is ignored" 0 fenced.md

# shellcheck disable=SC2016
printf '```\n## Fake\n```\n\n[x](#fake)\n' > "$tmp/fakehead.md"
check "heading inside a fence is no anchor" 1 fakehead.md

printf '~~~\n[x](#nowhere)\n~~~\n\n[ok](other.md)\n' > "$tmp/tilde.md"
check "link inside a ~~~ fence is ignored" 0 tilde.md

printf '~~~\n## Fake\n```\n~~~\n\n[x](#fake)\n' > "$tmp/tilde2.md"
check "heading in a ~~~ fence (with a backtick line inside) is no anchor" 1 tilde2.md

# shellcheck disable=SC2016
printf '  ```\n[x](#nowhere)\n  ```\n' > "$tmp/indent.md"
check "indented fence is skipped" 0 indent.md

check "missing input file fails" 1 does-not-exist.md

echo "check-doc-links_test.sh: $pass passed, $failed failed"
[ "$failed" = 0 ]
