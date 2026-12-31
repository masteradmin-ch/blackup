#!/usr/bin/env bash
# Sets up or updates a blackup hub: an always-on device running blackup as a
# systemd user service (with linger), reachable on a fixed address.
#
#   scripts/hub/setup.sh <ssh-target> [--jump <host>] [--instance prod|test]
#                        [--address <ip>] [--name <device-name>] [--dry-run]
#
# Idempotent: run it again to update binaries and restart the service; config
# and pool data stay, without --name the device name too. Runs as the
# instance's service user (see create-service-user.sh); needs no sudo.
# See docs/hub.md.
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,11p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"

log "build blackup for linux/amd64"
GOOS=linux GOARCH=amd64 make build

log "syncthing $ST_VERSION (checksum pinned)"
cache=${XDG_CACHE_HOME:-$HOME/.cache}/blackup-hub
mkdir -p "$cache"
tgz=$cache/$ST_NAME.tar.gz
if [ ! -f "$tgz" ]; then
  curl -fsSL -o "$tgz.part" "https://github.com/syncthing/syncthing/releases/download/$ST_VERSION/$ST_NAME.tar.gz"
  mv "$tgz.part" "$tgz"
fi
echo "$ST_SHA256  $tgz" | sha256sum -c --quiet - || { rm -f "$tgz"; die "checksum mismatch for $tgz (deleted, run again)"; }
tar -xzf "$tgz" -C "$cache" "$ST_NAME/syncthing"

log "copy binaries to $TARGET:~/$BIN_REL"
put bin/blackup "$BIN_REL/blackup" 755
put "$cache/$ST_NAME/syncthing" "$BIN_REL/syncthing" 755

keys='syncthing_path, device_name'
listen=''
if [ "$INSTANCE" = test ]; then
  # test instance: own ports; pools joined without --path land in ~/blackup-test
  # and restores without --to in the test home (not under the pool dir, so no
  # pool can lie on top of it), so a test hub never touches ~/blackup or
  # ~/blackup-restore. Keep the relay listener (spec §3.4:
  # discovery/relays stay active) so the hub is still reachable if the
  # provider firewall blocks the port.
  keys+=', listen_addresses, default_pool_dir, restore_dir'
  listen="\"listen_addresses\": [\"tcp://:$PORT\", \"quic://:$PORT\", \"dynamic+https://relays.syncthing.net/endpoint\"], \"default_pool_dir\": os.path.expanduser(\"~/blackup-test\"), \"restore_dir\": os.path.expanduser(\"~/$BH_HOME/restore\"),"
fi
log "config ~/$CONFIG_REL (sets only $keys)"
remote "$(env_prelude)
umask 077
cfg=\$HOME/$CONFIG_REL
mkdir -p \"\$(dirname \"\$cfg\")\"
python3 - \"\$cfg\" \"\$HOME/$BIN_REL/syncthing\" <<'__PY__'
import json, os, sys
path, st = sys.argv[1], sys.argv[2]
cfg = json.load(open(path)) if os.path.exists(path) else {}
cfg.update({$listen \"syncthing_path\": st})
# without --name (empty) a hub keeps the name it has
if \"$NAME\" or not cfg.get(\"device_name\"):
    cfg[\"device_name\"] = \"$NAME\" or \"$DEFAULT_NAME\"
tmp = path + '.new'
with open(tmp, 'w') as f:
    json.dump(cfg, f, indent=2)
    f.write('\n')
os.replace(tmp, path)
__PY__
# \`blackup update\` leaves this installation alone and names this script
echo scripts/hub/setup.sh >\"\$(dirname \"\$cfg\")/managed-by\""

log "systemd unit $UNIT.service (linger and firewall port $PORT: create-service-user.sh)"
unit=$(sed "s|@BINDIR@|%h/$BIN_REL|" packaging/systemd/blackup.service.in)
if [ -n "$BH_HOME" ]; then
  unit=$(printf '%s\n' "$unit" | sed "/^\[Service\]/a Environment=BLACKUP_HOME=%h/$BH_HOME")
fi
remote "$(env_prelude)
loginctl show-user \"\$(id -un)\" -p Linger | grep -qx 'Linger=yes' || { echo \"linger is off for \$(id -un): run scripts/hub/create-service-user.sh <admin-target> --instance $INSTANCE as an admin first\" >&2; exit 1; }
if id -nG | tr ' ' '\\n' | grep -Exq 'sudo|admin|wheel|docker|lxd|disk|root'; then
  echo 'warning: this hub user is privileged (group sudo, admin, wheel, docker, lxd, disk or root); use a service user (create-service-user.sh)' >&2
fi
echo 'ufw rules are managed by create-service-user.sh (not checked here)'
mkdir -p \$HOME/.config/systemd/user
cat >\$HOME/.config/systemd/user/$UNIT.service <<'__UNIT__'
$unit
__UNIT__
systemctl --user daemon-reload
systemctl --user enable $UNIT
systemctl --user restart $UNIT
for _ in \$(seq 90); do \"\$BK\" status >/dev/null 2>&1 && exit 0; sleep 1; done
echo 'daemon did not come up; see: journalctl --user -u $UNIT' >&2
exit 1"

if [ -z "$ADDRESS" ] && [ "$DRY_RUN" = 0 ]; then
  # shellcheck disable=SC2016 # awk program, evaluated on the hub
  ADDRESS=$(remote 'ip -4 route get 1.1.1.1 | awk '\''{for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit }}'\''')
  valid_address "$ADDRESS" || die "could not determine the hub's IPv4 address (got '$ADDRESS'); pass --address"
fi
ADDRESS=${ADDRESS:-<address>}
host=$ADDRESS
if [[ $ADDRESS == *:* ]]; then host="[$ADDRESS]"; fi # IPv6 literal
log "announce tcp://$host:$PORT and quic://$host:$PORT"
remote "$(env_prelude)
\"\$BK\" device addresses set tcp://$host:$PORT quic://$host:$PORT"

if [ "$DRY_RUN" = 0 ]; then
  if timeout 5 bash -c "exec 3<>/dev/tcp/$ADDRESS/$PORT" 2>/dev/null; then
    log "port $PORT reachable from here"
  else
    echo "WARNING: $host:$PORT is not reachable from this machine. Check the provider's cloud firewall; ufw on the hub is open." >&2
  fi
fi

log "status"
remote "$(env_prelude)
\"\$BK\" version
\"\$BK\" device addresses
\"\$BK\" status"
