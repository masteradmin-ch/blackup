#!/usr/bin/env bash
# Network switch: <host> goes WLAN -> mobile (LTE) -> WLAN; how fast does sync follow?
#
#   netswitch.sh <ssh-host>
#
# Copies netswitch-remote.sh to <host> (~/.cache/blackup-emergency/) and
# starts it there as a transient user unit. On <host> it switches the WLAN
# radio off for OFF seconds (the machine falls back to its other uplink, e.g.
# LTE), then on again; in both phases it writes a probe file and logs when
# the probe from this machine arrives. This side writes its probes at t0+15 s
# (LTE phase) and t0+OFF+12 s (WLAN back), logs when <host>'s probes arrive,
# then prints <host>'s log relative to t0, `blackup status` and the device
# states, and deletes all probes. Exit 1 when a probe did not arrive.
#
# The test is only meaningful when <host> has a second uplink that takes over
# while the WLAN is off. ssh to <host> is used only at the start and the end
# (it waits up to 600 s for <host> to answer again); the probes travel by sync.
#
# Safety: before anything is switched off, a user timer on <host> is
# created that runs `nmcli radio wifi on` after OFF+150 s, whatever happens
# (the switch only starts once that timer exists); the remote script itself
# runs as its own user unit (independent of this ssh session) and switches
# the WLAN back on after OFF seconds and again on any exit. Uses
# `systemd-run --user`, no sudo needed.
#
# Needs: systemd user instance and NetworkManager on <host> (nmcli radio
# switching allowed for the user). Touches: the WLAN radio of <host>; four
# probe dot files in the pool folder (deleted at the end); the script and its
# log in ~/.cache/blackup-emergency/ on <host>.
#
# Environment: OFF  seconds without WLAN (default 150, at least 60);
# POOL_DIR, REMOTE_POOL_DIR, REMOTE_BLACKUP (lib.sh).
# shellcheck disable=SC2029 # remote commands are built here on purpose (values quoted with %q)
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -eq 1 ] || usage

h=$1
OFF=${OFF:-150}
need_secs OFF "$OFF" 60
ts=$(now)
t0=$ts
P=$POOL_DIR
pre=$PROBE_PREFIX
rdir=.cache/blackup-emergency
fail=0

# waitf <file> <max>: wait until <file> exists; log when (status 1: TIMEOUT).
waitf() {
  local s
  s=$(now)
  while [ ! -e "$1" ]; do
    if (($(now) - s > $2)); then
      echo "TIMEOUT $(basename "$1")"
      return 1
    fi
    sleep 1
  done
  echo "$(date +%T) here got $(basename "$1") (t0+$(($(now) - t0))s)"
}

ssh "$h" "mkdir -p $rdir && cat > $rdir/netswitch-remote.sh && chmod 755 $rdir/netswitch-remote.sh" <"$here/netswitch-remote.sh"
ssh "$h" "systemd-run --user --quiet --unit=emergency-wifi-safety-$ts --on-active=$((OFF + 150)) nmcli radio wifi on && \
        systemd-run --user --quiet --unit=emergency-netswitch-$ts --setenv=OFF=$OFF --setenv=POOL_DIR=$RP \
          --setenv=PROBE_PREFIX=$pre ~/$rdir/netswitch-remote.sh $ts" || exit 1
echo "$(date +%T) started (t0=$t0)"

sleep 15
echo "$ts" >"$P/$pre-lte-from-local-$ts"
echo "$(date +%T) wrote lte-from-local (t0+15)"
waitf "$P/$pre-lte-from-remote-$ts" $((OFF - 20)) || fail=1
sleep_until $((t0 + OFF + 12))
echo "$ts" >"$P/$pre-wifi-from-local-$ts"
echo "$(date +%T) wrote wifi-from-local (t0+$(($(now) - t0)))"
waitf "$P/$pre-wifi-from-remote-$ts" 240 || fail=1
sleep 20

s=$(now)
until ssh -o ConnectTimeout=8 "$h" true 2>/dev/null; do
  if (($(now) - s > 600)); then
    echo "FAIL: $h not reachable 600s after the test"
    exit 1
  fi
  sleep 5
done
echo "--- $h log (relative to t0):"
ssh "$h" "cat $rdir/netswitch-$ts.log" | awk -v t0="$t0" '/^[0-9]+ /{ $1 = "t0+" ($1 - t0) "s" } { print }'
remote_status "$h"
ssh "$h" 'nmcli -t -f DEVICE,STATE dev | head -2'
rm -f "$P/$pre"-*-"$ts"
exit $fail
