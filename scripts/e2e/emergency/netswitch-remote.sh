#!/usr/bin/env bash
# Remote half of netswitch.sh; runs ON the host under test as a transient
# user unit (netswitch.sh copies it there and starts it). Do not run it by
# hand.
#
#   netswitch-remote.sh <t0>
#
# WLAN off -> (other uplink, e.g. LTE) for OFF seconds -> WLAN on. In each
# phase it writes its own probe into POOL_DIR and logs when the probe from
# the other machine arrives. Log: ~/.cache/blackup-emergency/netswitch-<t0>.log
# (one line per event, "<epoch> <event>", plus the default routes).
#
# Safety: the WLAN goes back on after OFF seconds and, through the EXIT
# trap, whenever the script ends early; netswitch.sh also creates a separate
# user timer that switches it on after OFF+150 s.
#
# Environment (set by netswitch.sh): OFF (seconds, default 150), POOL_DIR
# (absolute or relative to $HOME), PROBE_PREFIX (default .emergency).
set -euo pipefail
[ $# -eq 1 ] || { echo "usage: $0 <t0>" >&2; exit 2; }
OFF=${OFF:-150}
ts=$1
pre=${PROBE_PREFIX:-.emergency}
P=${POOL_DIR:?POOL_DIR not set}
case $P in /*) ;; *) P=$HOME/$P ;; esac
d=$HOME/.cache/blackup-emergency
L=$d/netswitch-$ts.log
mkdir -p "$d"

trap 'nmcli radio wifi on || true' EXIT

now() { date +%s; }
log() { echo "$(now) $*" >>"$L"; }
# waitf <file> <max>: wait until <file> exists; log when (or TIMEOUT).
waitf() {
  local s
  s=$(now)
  while [ ! -e "$1" ]; do
    if (($(now) - s > $2)); then
      log "TIMEOUT $1"
      return 0
    fi
    sleep 1
  done
  log "ARRIVED $(basename "$1") after $(($(now) - s))s"
}

start=$(now)
log "START"
nmcli radio wifi off
log "WIFI_OFF"
sleep 5
ip -4 route show default >>"$L" || true
echo "$ts" >"$P/$pre-lte-from-remote-$ts"
log "WROTE lte-from-remote"
waitf "$P/$pre-lte-from-local-$ts" $((OFF - 10))
left=$((start + OFF - $(now)))
if [ "$left" -gt 0 ]; then sleep "$left"; fi
nmcli radio wifi on
log "WIFI_ON"
sleep 10
ip -4 route show default >>"$L" || true
echo "$ts" >"$P/$pre-wifi-from-remote-$ts"
log "WROTE wifi-from-remote"
waitf "$P/$pre-wifi-from-local-$ts" 240
log "DONE"
