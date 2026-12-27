#!/usr/bin/env bash
# Checks every relative markdown link in the given files (links inside fenced
# code blocks are ignored): the target file must exist and, for file.md#anchor
# or #anchor, contain a heading whose GitHub slug is the anchor (duplicate
# headings get -1, -2, ...) or an explicit <a id="anchor">.
#   scripts/check-doc-links.sh README.md docs/*.md
set -euo pipefail
export LC_ALL=C.UTF-8

# Fences: ``` or ~~~ (up to 3 spaces of indent; no {n,m} interval, old mawk lacks it); a fence closes only with the
# same character.
unfenced() {
  awk '{ if (match($0, /^ ? ? ?(```|~~~)/)) { ch = substr($0, RLENGTH, 1); if (!c) { c = ch; next } else if (c == ch) { c = ""; next } } } !c' "$1"
}

slugs() { # prints every anchor a markdown file offers, one per line
  local f=$1
  unfenced "$f" | grep -oE "<a id=[\"'][^\"']+[\"']" | sed -E "s/<a id=[\"']([^\"']+)[\"']/\1/" || true
  unfenced "$f" | grep -E '^#{1,6} ' |
    sed -E 's/^#{1,6} +//; s/[`*]//g' |
    sed -E 's/.*/\L&/' |
    sed -E 's/[^[:alnum:] _-]//g; s/ /-/g' |
    awk '{ n = seen[$0]++; print (n ? $0 "-" n : $0) }'
}

fail=0
for src in "$@"; do
  if [ ! -f "$src" ]; then
    echo "$src: input file missing" >&2; fail=1; continue
  fi
  dir=$(dirname "$src")
  # relative links only: no scheme (colon), with or without an anchor
  while IFS= read -r link; do
    target=${link%%#*}
    anchor=''
    case $link in *'#'*) anchor=${link#*#} ;; esac
    if [ -z "$target" ]; then file=$src; else file=$dir/$target; fi
    if [ ! -e "$file" ]; then
      echo "$src: link to missing file $target" >&2; fail=1; continue
    fi
    [ -n "$anchor" ] || continue
    if ! slugs "$file" | grep -xF "$anchor" >/dev/null; then
      echo "$src: no anchor #$anchor in $file" >&2; fail=1
    fi
  done < <(unfenced "$src" | grep -oE '\]\([^)#: ]*(#[^) ]+)?\)' | sed -E 's/^\]\(//; s/\)$//' | grep -v '^$' || true)
done
exit $fail
