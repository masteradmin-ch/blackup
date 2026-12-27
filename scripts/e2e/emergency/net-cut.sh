#!/usr/bin/env bash
# Network cut: WLAN off on <host> for a while, does sync catch up afterwards?
#
#   net-cut.sh <ssh-host> [seconds]      (default 120, at least 30)
#
# Switches the WLAN radio of <host> off for N seconds, writes a probe file
# into the pool folder here while <host> is offline, and measures how long
# after the WLAN is back on the probe arrives on <host> (FAIL after 600 s).
# Ends with `blackup status` on <host>.
#
# Safety: both steps run on <host> as transient system units (`sudo -n
# systemd-run`), so they do not depend on this ssh session:
#   1. a safety timer that runs `nmcli radio wifi on` after N+180 s,
#      whatever happens (created first; nothing is switched off without it),
#   2. the cut itself: `nmcli radio wifi off; sleep N; nmcli radio wifi on`.
# A wired or other non-WLAN link of <host> stays up, so check first that
# <host> really goes offline (the script warns when it is still reachable).
#
# Needs: passwordless sudo on <host> (`sudo -n`), NetworkManager. Touches:
# the WLAN radio of <host>, one probe dot file in the pool folder (deleted
# at the end). Environment: POOL_DIR, REMOTE_POOL_DIR, REMOTE_BLACKUP (lib.sh).
# shellcheck disable=SC2029 # remote commands are built here on purpose (values quoted with %q)
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -ge 1 ] && [ $# -le 2 ] || usage

h=$1
off=${2:-120}
need_secs seconds "$off" 30
ts=$(now)
f=$PROBE_PREFIX-netcut-$ts

ssh "$h" "sudo -n systemd-run --quiet --unit=emergency-net-safety-$ts --on-active=$((off + 180)) nmcli radio wifi on && \
        sudo -n systemd-run --quiet --unit=emergency-net-$ts /bin/sh -c 'nmcli radio wifi off; sleep $off; nmcli radio wifi on'" || exit 1
echo "$(date +%T) wifi off on $h for ${off}s"
sleep 15
echo "$ts" >"$POOL_DIR/$f"
if reachable "$h"; then echo "WARN: $h still reachable while off"; else echo "$(date +%T) $h unreachable (expected)"; fi
sleep $((off - 15))
on=$(now)
echo "$(date +%T) wifi should be back on"
until remote_has "$h" "$f"; do
  if (($(now) - on > 600)); then
    echo "FAIL: probe not there after 600s"
    exit 1
  fi
  sleep 2
done
echo "probe arrived $(($(now) - on))s after wifi on"
rm -f "$POOL_DIR/$f"
remote_status "$h"
