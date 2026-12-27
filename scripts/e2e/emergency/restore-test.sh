#!/usr/bin/env bash
# Real restore test from the production borg backup.
#
#   restore-test.sh <pool> [<pool>…]
#
# For each pool: restores the newest backup version (`blackup pool versions
# <pool> .`, first `backup:` line) of the whole pool into a fresh folder with
# `blackup pool restore … --to`, then compares it with the live pool folder by
# checksum (rsync dry run, the pool's ignore patterns and Syncthing's own files
# excluded). A difference counts as
#   changed after backup   live file's mtime is at or after the backup time (ok)
#   deleted since backup   only in the restore (ok, listed in <pool>.gone)
#   UNEXPLAINED            anything else: the test fails (listed in <pool>.bad)
# Prints PASS or FAIL; exit 0 only when every pool passed.
#
# Touches: reads the live pools only (never writes to them); writes the
# restore and the result files into OUT. Needs the restore access to the hub
# (scripts/hub/allow-restore.sh), rsync and python3. The restore is as big as
# the pool: check the free space first.
#
# Environment:
#   OUT      result folder (default: ~/blackup-restore-test-<YYYYmmdd-HHMM>)
#   BLACKUP  blackup binary (default: blackup from PATH)
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -ge 1 ] || usage

OUT=${OUT:-$HOME/blackup-restore-test-$(date +%Y%m%d-%H%M)}
BLACKUP=${BLACKUP:-blackup}
mkdir -p "$OUT"
rc=0
for pool in "$@"; do
  if ! versions=$("$BLACKUP" pool versions "$pool" .); then
    echo "== $pool: VERSIONS FAILED"; rc=1; continue
  fi
  ver=$(awk '/^backup:/ { print $1; exit }' <<<"$versions")
  ts=$(awk '/^backup:/ { print $2 " " $3; exit }' <<<"$versions")
  if [ -z "$ver" ]; then echo "== $pool: no backup version"; rc=1; continue; fi
  if ! path=$("$BLACKUP" pool list --json | python3 -c '
import json, sys
d = json.load(sys.stdin)
print([p["path"] for p in (d["pools"] if isinstance(d, dict) else d) if p["name"] == sys.argv[1]][0])' "$pool"); then
    echo "== $pool: pool not found on this device"; rc=1; continue
  fi
  dest=$OUT/$pool
  echo "== $pool: $ver ($ts) -> $dest"
  start=$(now)
  "$BLACKUP" pool restore "$pool" . --version "$ver" --to "$dest" || { echo "RESTORE FAILED"; rc=1; continue; }
  echo "   restore took $(($(now) - start)) s, $(find "$dest" -type f | wc -l) files, $(du -sh "$dest" | cut -f1)"

  excl=()
  while read -r p; do
    p=${p#(?d)}
    p=${p#/}
    excl+=(--exclude="$p")
  done < <("$BLACKUP" pool ignores "$pool")
  excl+=(--exclude=.stversions --exclude=.stfolder --exclude=.stignore --exclude='*.sync-conflict-*' --exclude='.syncthing.*.tmp')
  bts=$(date -d "$ts" +%s)

  # differences: itemized dry run live -> restored, by checksum
  rsync -rcn --delete --out-format='%i %n' "${excl[@]}" "$path/" "$dest/" >"$OUT/$pool.diff" ||
    echo "   WARN: rsync exit $? (comparing what it listed)"
  drift=0 gone=0 bad=0
  : >"$OUT/$pool.bad"
  : >"$OUT/$pool.gone"
  while read -r flags name; do
    case "$name" in */) continue ;; esac
    if [ "$flags" = "*deleting" ]; then
      gone=$((gone + 1))
      echo "$name" >>"$OUT/$pool.gone"
      continue
    fi
    m=$(stat -c %Y "$path/$name" 2>/dev/null || echo 0)
    if [ "$m" -ge "$bts" ]; then
      drift=$((drift + 1))
    else
      bad=$((bad + 1))
      echo "$flags $name" >>"$OUT/$pool.bad"
    fi
  done <"$OUT/$pool.diff"
  echo "   identical except: $drift changed after backup (ok), $gone deleted since backup (ok), $bad UNEXPLAINED"
  if [ "$bad" -ne 0 ]; then
    rc=1
    head -20 "$OUT/$pool.bad"
  fi
done
echo "result: $([ $rc -eq 0 ] && echo PASS || echo FAIL), details in $OUT"
exit $rc
