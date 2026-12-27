#!/usr/bin/env bash
# Lets a client restore from the hub: puts the client's restore key into the
# hub's authorized_keys, locked to `blackup remote-serve --device <id>`.
# With --remove the client's line is taken out again.
#
#   scripts/hub/allow-restore.sh <hub-ssh-target> --client <ssh-target|local>
#                                [--jump <host>] [--instance prod|test] [--remove] [--dry-run]
#
# <hub-ssh-target> is the instance's service user (blackup@… / blackup-test@…).
# --client local is this machine; --instance applies to the client as well
# (test: ~/.blackup-test-home there). The client needs
# `blackup backup remote set <hub>` first. See docs/hub.md.
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,12p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"
[ -n "$CLIENT" ] || usage

# The client's blackup of the same instance (prod: ~/.local/bin/blackup or
# the one on PATH; test: ~/.blackup-test-home).
if [ "$INSTANCE" = test ]; then
  # shellcheck disable=SC2016 # expands on the client
  show='BLACKUP_HOME=$HOME/.blackup-test-home exec "$HOME/.blackup-test-home/bin/blackup" backup remote show --json'
else
  # shellcheck disable=SC2016
  show='bk=$HOME/.local/bin/blackup; [ -x "$bk" ] || bk=blackup; exec "$bk" backup remote show --json'
fi
if [ "$CLIENT" = local ]; then
  info=$(bash -c "$show") || die "could not ask blackup on this machine (is its daemon running?)"
elif [ "$DRY_RUN" = 1 ]; then
  # a dry run never opens a connection
  echo "--- would ask $CLIENT: $show"
  info='{"device": "AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA-AAAAAAA", "public_key": "ssh-ed25519 AAAAdryRunPlaceholder blackup-restore@client"}'
else
  info=$(ssh -T "$CLIENT" 'bash -s' <<<"$show") || die "could not ask blackup on $CLIENT (is its daemon running?)"
fi
fields=$(printf '%s' "$info" | python3 -c '
import json, sys
v = json.load(sys.stdin)
for k in ("device", "public_key"):
    s = v.get(k) or ""
    if "\n" in s or "\r" in s:
        sys.exit(k + " spans lines")
    print(s)') || die "unexpected answer from blackup backup remote show --json"
{ IFS= read -r dev || true; IFS= read -r key || true; } <<<"$fields"

# Both end up in the hub's authorized_keys and in a remote script: only the
# exact shapes are accepted (device ID as in remote.ValidDevice).
[[ $dev =~ ^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$ ]] || die "unexpected device id: $dev"
if [ "$REMOVE" = 0 ]; then
  [ -n "$key" ] || die "the client has no restore key yet: run blackup backup remote set <hub> on it first"
  [[ $key =~ ^(ssh-ed25519\ [A-Za-z0-9+/]+={0,3})(\ (.*))?$ ]] || die "unexpected public key (ssh-ed25519 expected)"
  # keep the comment (blackup-restore@<name>) only if it is harmless
  comment=${BASH_REMATCH[3]}
  key=${BASH_REMATCH[1]}
  [[ $comment =~ ^[A-Za-z0-9@._-]{1,128}$ ]] && key+=" $comment"
fi

action=allow
[ "$REMOVE" = 0 ] || action=remove
log "authorized_keys of $TARGET: $action device $dev"
# Values first (validated above, no quotes in them), then the single-quoted
# body that expands on the hub. Only lines for this device are touched.
# shellcheck disable=SC2016
remote "set -euo pipefail
DEV='$dev'
KEY='$key'
REMOVE='$REMOVE'
BIN_REL='$BIN_REL'
BH_HOME='$BH_HOME'"'
umask 077
[[ $HOME =~ ^/[A-Za-z0-9/._-]+$ ]] || { echo "unexpected home $HOME" >&2; exit 1; }
mkdir -p ~/.ssh && chmod 700 ~/.ssh
ak=$HOME/.ssh/authorized_keys
touch "$ak" && chmod 600 "$ak"
env="env XDG_RUNTIME_DIR=/run/user/$(id -u)"
[ -z "$BH_HOME" ] || env+=" BLACKUP_HOME=$HOME/$BH_HOME"
line="command=\"$env $HOME/$BIN_REL/blackup remote-serve --device $DEV\",restrict $KEY"
old=$(grep -cF -- "--device $DEV\"" "$ak" || true)
{ grep -vF -- "--device $DEV\"" "$ak" || [ $? = 1 ]; } > "$ak.new"
[ "$REMOVE" = 1 ] || printf "%s\n" "$line" >> "$ak.new"
chmod 600 "$ak.new" && mv -f "$ak.new" "$ak"
if [ "$REMOVE" = 1 ]; then echo "removed $old line(s) for this device"
elif [ "$old" = 0 ]; then echo "added: $line"
else echo "replaced $old line(s): $line"; fi'
if [ "$DRY_RUN" = 1 ]; then
  echo "Dry run: nothing changed."
elif [ "$REMOVE" = 1 ]; then
  echo "Device $dev may no longer restore from this hub."
else
  echo "Device $dev may now restore from this hub. Test on the client: blackup pool versions <pool> <path>"
fi
