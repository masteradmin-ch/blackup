#!/usr/bin/env bash
# Reboot: is blackup back after a real reboot of <host>, without a login?
#
#   reboot.sh <ssh-host>
#
# Reboots <host>, writes a probe file into the pool folder here while it is
# down, waits until <host> answers ssh with a new boot id (FAIL after 900 s)
# and until the probe has arrived there (FAIL after 1200 s). Ends with the
# state of the user units (UNITS), the number of user login sessions (0
# means the daemon came up without a login, via linger) and `blackup status`.
#
# Safety: the reboot is a transient system unit that fires 2 s after the
# command (`sudo -n systemd-run --on-active=2 systemctl reboot`), so the ssh
# call returns first. There is nothing to undo, but the machine must come up
# unattended: a disk encryption passphrase prompt (LUKS) or a boot menu stops
# it until someone is at the console, and the time limits above then fail
# the run. Plan for that before you start it.
#
# Needs: passwordless sudo on <host> (`sudo -n`), the daemon as a systemd
# user unit with linger. Touches: reboots <host>; one probe dot file in the
# pool folder (deleted at the end).
#
# Environment: UNITS  user units to report (default: blackup; add e.g. a
# tunnel unit the host needs); POOL_DIR, REMOTE_POOL_DIR, REMOTE_BLACKUP
# (lib.sh).
# shellcheck disable=SC2029 # remote commands are built here on purpose (values quoted with %q)
set -euo pipefail
here=$(dirname "$0")
# shellcheck source=scripts/e2e/emergency/lib.sh
. "$here/lib.sh"
if help_requested "$@"; then usage 0; fi
[ $# -eq 1 ] || usage

h=$1
units=${UNITS:-blackup}
ts=$(now)
f=$PROBE_PREFIX-reboot-$ts

old=$(ssh "$h" 'cat /proc/sys/kernel/random/boot_id')
ssh "$h" "sudo -n systemd-run --quiet --on-active=2 systemctl reboot" || exit 1
echo "$(date +%T) $h rebooting"
t0=$(now)
sleep 20
echo "$ts" >"$POOL_DIR/$f"
until b=$(ssh -o ConnectTimeout=5 "$h" 'cat /proc/sys/kernel/random/boot_id' 2>/dev/null) && [ "$b" != "$old" ]; do
  if (($(now) - t0 > 900)); then
    echo "FAIL: not back after 900s"
    exit 1
  fi
  sleep 3
done
echo "ssh back after $(($(now) - t0))s (new boot)"
until remote_has "$h" "$f"; do
  if (($(now) - t0 > 1200)); then
    echo "FAIL: probe missing"
    exit 1
  fi
  sleep 2
done
echo "probe arrived $(($(now) - t0))s after reboot command"
rm -f "$POOL_DIR/$f"
# shellcheck disable=SC2086 # units is a word list
ssh "$h" "systemctl --user is-active $(printf '%q ' $units); echo \"user sessions: \$(loginctl list-sessions --no-legend | grep -c ' user ')\""
remote_status "$h"
