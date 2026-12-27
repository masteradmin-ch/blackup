#!/usr/bin/env bash
# Standby: suspend <host> to RAM, does sync catch up after the wake-up?
#
#   suspend.sh <ssh-host> [seconds]      (default 120, at least 30)
#
# Suspends <host> with `rtcwake -m mem -s N`, writes a probe file into the
# pool folder here while it sleeps, and measures how long after the planned
# wake-up the probe arrives on <host> (FAIL after 600 s). Ends with the
# suspend/resume lines of the host's journal and `blackup status`.
#
# Safety: the wake-up is programmed into the hardware clock (RTC) by rtcwake
# itself before the machine sleeps, so <host> wakes up after N seconds on its
# own; rtcwake runs as a transient system unit (`sudo -n systemd-run`), so
# it does not depend on this ssh session. Run it on a machine whose RTC wake
# works (try a short sleep first while you can reach the power button).
#
# Needs: passwordless sudo on <host> (`sudo -n`), rtcwake (util-linux).
# Touches: suspends <host>; one probe dot file in the pool folder (deleted at
# the end). Environment: POOL_DIR, REMOTE_POOL_DIR, REMOTE_BLACKUP (lib.sh).
# shellcheck disable=SC2029 # remote commands are built here on purpose (values quoted with %q)
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -ge 1 ] && [ $# -le 2 ] || usage

h=$1
s=${2:-120}
need_secs seconds "$s" 30
ts=$(now)
f=$PROBE_PREFIX-suspend-$ts

ssh "$h" "sudo -n systemd-run --quiet --unit=emergency-suspend-$ts rtcwake -m mem -s $s" || exit 1
echo "$(date +%T) $h suspending for ${s}s"
sleep 20
echo "$ts" >"$POOL_DIR/$f"
if reachable "$h"; then echo "WARN: $h still reachable"; else echo "$(date +%T) $h asleep (unreachable)"; fi
sleep $((s - 20))
wake=$(now)
echo "$(date +%T) wake-up due"
until remote_has "$h" "$f"; do
  if (($(now) - wake > 600)); then
    echo "FAIL: probe not there after 600s"
    exit 1
  fi
  sleep 2
done
echo "probe arrived $(($(now) - wake))s after wake-up"
rm -f "$POOL_DIR/$f"
ssh "$h" "journalctl -b --since '-10min' -o short-precise -g 'suspend|resume|Sleep|wake' --no-pager | tail -4"
remote_status "$h"
