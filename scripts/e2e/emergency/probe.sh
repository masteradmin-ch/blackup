#!/usr/bin/env bash
# Probe round trip: how long a file takes between this machine and <host>.
#
#   probe.sh <ssh-host>
#
# Writes a probe file into the pool folder here and waits until it shows up
# on <host>; then writes one on <host> and waits until it shows up here.
# Deletes both and waits until they are gone on both sides. Prints the
# seconds for each leg, or TIMEOUT (exit 1).
#
# Touches: one small dot file per direction in the pool folder (POOL_DIR here,
# REMOTE_POOL_DIR on <host>, see lib.sh), deleted again at the end. Nothing
# else; no network or power changes. Safe to run any time.
#
# Environment: MAX  seconds to wait per leg (default 300); POOL_DIR,
# REMOTE_POOL_DIR as in lib.sh.
# shellcheck disable=SC2029 # remote commands are built here on purpose (values quoted with %q)
set -euo pipefail
here_dir=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here_dir/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -eq 1 ] || usage

h=$1
max=${MAX:-300}
need_secs MAX "$max" 1
ts=$(now)
here=$PROBE_PREFIX-probe-$(hostname -s)-$ts
there=$PROBE_PREFIX-probe-$h-$ts
fail=0

# wait_for <cmd…>: run cmd every 2 s until it succeeds; print the seconds
# it took, or TIMEOUT (status 1) after MAX seconds.
wait_for() {
  local s
  s=$(now)
  while ! "$@" >/dev/null 2>&1; do
    if (($(now) - s > max)); then
      echo TIMEOUT
      return 1
    fi
    sleep 2
  done
  echo "$(($(now) - s))s"
}
# shellcheck disable=SC2329 # called through wait_for
local_has() { test -f "$POOL_DIR/$1"; }
# shellcheck disable=SC2329 # called through wait_for
both_gone() {
  ! test -e "$POOL_DIR/$there" &&
    ssh -o ConnectTimeout=8 "$h" "! test -e $RP/$(printf %q "$here") && ! test -e $RP/$(printf %q "$there")"
}

echo "$ts" >"$POOL_DIR/$here"
r=$(wait_for remote_has "$h" "$here") || fail=1
echo "here -> $h:   $r"
ssh "$h" "echo $ts > $RP/$(printf %q "$there")"
r=$(wait_for local_has "$there") || fail=1
echo "$h -> here:   $r"
rm -f "$POOL_DIR/$here"
ssh "$h" "rm -f $RP/$(printf %q "$there")"
r=$(wait_for both_gone) || fail=1
echo "delete both: $r"
exit $fail
