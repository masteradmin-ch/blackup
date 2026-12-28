#!/bin/bash
# In-container control for the desk-e2e suite (Cross-Task Interfaces).
set -euo pipefail
D=/home/bk/.desk
BK=/home/bk/.local/bin/blackup
CFG=/home/bk/.config/blackup/config.json
DAEMON='(^|/)blackup daemon$'   # entrypoint-started and GUI-started daemons alike

case "${1:?command}" in
  write-config)
    role=${2:?role}
    extra=''
    [ "$role" = hub ] && extra=', "borg_path": "/usr/local/bin/borg"'
    cat >"$CFG" <<JSON
{"device_name": "desk-$role", "listen_addresses": ["tcp://:22000"],
 "disable_global_discovery": true, "disable_relays": true, "disable_nat": true, "update_check": false,
 "default_pool_dir": "/home/bk/pools", "restore_dir": "/home/bk/restore",
 "reconcile_interval_s": 2, "reconnect_interval_s": 2, "fs_watcher_delay_s": 1,
 "backup_tick_s": 5, "notify_tick_s": 5$extra}
JSON
    ;;
  daemon-start)
    "$0" daemon-running && exit 0
    setsid -f "$BK" daemon >>"$D/daemon.log" 2>&1 </dev/null
    for _ in $(seq 1 100); do "$BK" status >/dev/null 2>&1 && exit 0; sleep 0.2; done
    echo "daemon did not answer within 20s" >&2; tail -20 "$D/daemon.log" >&2; exit 1 ;;
  daemon-stop)
    pkill -TERM -u bk -f "$DAEMON" 2>/dev/null || true
    for _ in $(seq 1 150); do "$0" daemon-running || exit 0; sleep 0.2; done
    echo "daemon still running after 30s" >&2; exit 1 ;;
  daemon-running)
    pgrep -u bk -f "$DAEMON" >/dev/null ;;
  gui-start)
    "$0" gui-running && exit 0
    setsid -f /opt/blackup-gui/AppRun >>"$D/gui.log" 2>&1 </dev/null ;;
  gui-running)
    pgrep -u bk -x blackup-gui >/dev/null ;;
  ready)
    [ -e "$D/ready" ] ;;
  selfcheck)
    "$BK" version >/dev/null
    /usr/local/bin/syncthing --version >/dev/null
    /usr/local/bin/borg --version >/dev/null
    test -x /opt/blackup-gui/AppRun
    python3 -I -c 'import gi; gi.require_version("Atspi", "2.0"); gi.require_version("Gdk", "3.0"); from gi.repository import Atspi, Gdk' ;;
  net-down) ip link set eth0 down ;;
  net-up) ip link set eth0 up ;;
  net-drop)
    nft add table inet desk
    nft add chain inet desk in '{ type filter hook input priority -300; policy drop; }'
    nft add rule inet desk in iif lo accept
    nft add chain inet desk out '{ type filter hook output priority -300; policy drop; }'
    nft add rule inet desk out oif lo accept ;;
  net-undrop) nft delete table inet desk ;;
  *) echo "unknown command $1" >&2; exit 2 ;;
esac
