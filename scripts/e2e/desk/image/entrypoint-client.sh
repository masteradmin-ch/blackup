#!/bin/bash
# Desktop stack of a client (spec §2): Xvfb, session bus, AT-SPI, SNI
# watcher, notification sink, test daemon, GUI. Stays in the foreground.
set -euo pipefail
role=${1:?gui or peer}
D=/home/bk/.desk
rm -f "$D/ready" "$D/bus" /tmp/.X99-lock /tmp/.X11-unix/X99   # left over after a container restart
Xvfb :99 -screen 0 1280x900x24 -nolisten tcp >"$D/xvfb.log" 2>&1 &
for _ in $(seq 1 50); do [ -e /tmp/.X11-unix/X99 ] && break; sleep 0.1; done
dbus-daemon --session --address="$DBUS_SESSION_BUS_ADDRESS" --nofork --nopidfile >"$D/dbus.log" 2>&1 &
for _ in $(seq 1 50); do [ -S "$D/bus" ] && break; sleep 0.1; done
/usr/libexec/at-spi-bus-launcher --launch-immediately >"$D/atspi.log" 2>&1 &
sleep 0.5
/usr/libexec/at-spi2-registryd >>"$D/atspi.log" 2>&1 &
python3 -I /opt/desk/sni_watcher.py >"$D/sni.log" 2>&1 &
python3 -I /opt/desk/notify_sink.py >"$D/notify.log" 2>&1 &
[ -e /home/bk/.config/blackup/config.json ] || /opt/desk/image/ctl.sh write-config "$role"
/opt/desk/image/ctl.sh daemon-start
/opt/desk/image/ctl.sh gui-start
touch "$D/ready"
# Stay up while the background services run. If one of them dies (Xvfb, D-Bus,
# sink ...) leave with an error, so the container exits and the test fails fast.
# SIGTERM from a container stop is trapped and ends the script cleanly.
trap 'exit 0' TERM INT
wait -n || true
exit 1
