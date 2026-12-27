#!/usr/bin/env bash
# Creates (or with --remove deletes) the unprivileged service user that runs
# a blackup hub instance: own home, no sudo, not in group docker, linger on,
# password locked, ufw rules for the instance port, and an ssh key so the
# other hub scripts can log in as that user. Run once as an admin with
# passwordless sudo; everything else runs as the service user without sudo.
#
#   scripts/hub/create-service-user.sh <admin-ssh-target> [--jump <host>] [--instance prod|test]
#                                      [--user <name>] [--key <pubkey-file>] [--remove [--purge]] [--dry-run]
#
# Safety: --user must be blackup or blackup-<suffix>, and an existing account
# is only touched if this script created it (GECOS marker, UID >= 1000, home
# /home/<user>); anything else is refused, whatever the group membership.
# A new user gets UID = GID = the lowest ID from 2000 up that no account,
# group or running process uses (container processes have UIDs unknown to
# /etc/passwd). An existing user whose UID/GID is also used by processes
# outside its own session (e.g. a container) is refused: remove it with
# --remove and create it again. --remove leaves such processes running
# (it never kills anything) and only waits for the user's own ones.
# The key for authorized_keys defaults to the first existing IdentityFile of
# `ssh -G <user>@<host>` on the machine that logs in later (the --jump host,
# else this one) with an ed25519/rsa public key (its .pub, else derived with
# ssh-keygen -y), then ~/.ssh/id_ed25519 or id_rsa; existing keys stay. A
# BatchMode login test from that machine warns if the key does not work.
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,24p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"
U=$SERVICE_USER

pubkey=''
if [ "$REMOVE" = 0 ]; then
  # the later logins go to <service user>@<host of the admin target>
  dest="$U@${TARGET#*@}"
  if [ -n "$KEY_FILE" ]; then
    pubkey=$(cat "$KEY_FILE") || die "--key: cannot read $KEY_FILE"
    log "key for $U: $KEY_FILE (--key)"
  elif [ -n "$JUMP" ]; then
    if [ "$DRY_RUN" = 1 ]; then
      # a dry run never opens a connection
      pubkey='ssh-ed25519 AAAA-public-key-of-the-jump-host'
      log "key for $U: chosen on $JUMP at run time (ssh -G $dest)"
    else
      picked=$(ssh -T "$JUMP" 'bash -s' <<<"$(declare -f pick_pubkey)
pick_pubkey $(printf %q "$dest")") ||
        die "no public key on $JUMP (ssh failed, or neither an IdentityFile of ssh -G $dest nor ~/.ssh/id_ed25519 or id_rsa has a .pub); pass --key <pubkey-file>"
      pubkey=$(sed 1d <<<"$picked")
      log "key for $U: $JUMP:$(head -n1 <<<"$picked")"
    fi
  else
    picked=$(pick_pubkey "$dest") ||
      die "no public key on this machine (neither an IdentityFile of ssh -G $dest nor ~/.ssh/id_ed25519 or id_rsa has a .pub); pass --key <pubkey-file>"
    pubkey=$(sed 1d <<<"$picked")
    log "key for $U: $(head -n1 <<<"$picked")"
  fi
  pubkey=${pubkey//$'\r'/}
  # no ' in the comment: the key travels inside a single-quoted remote script
  [[ $(wc -l <<<"$pubkey") = 1 && $pubkey =~ ^ssh-(ed25519|rsa)\ [A-Za-z0-9+/=-]+(\ [^\']*)?$ ]] || die "--key: one ssh-ed25519 or ssh-rsa public key line (comment without ')"
fi

# Remote helpers (single-quoted: expands on the hub). U, PORT and PUBKEY are
# plain assignments in front of it, validated above.
# shellcheck disable=SC2016
common='sudo -n true 2>/dev/null || { echo "run this as an admin with passwordless sudo" >&2; exit 1; }
# adm: sudo with stdin closed, so no command can swallow the rest of the script
# (it arrives on stdin)
adm() { sudo "$@" </dev/null; }
MARKER="blackup service user"
# privileged: root-equivalent groups, never acceptable for the service user
privileged() { id -nG "$1" | tr " " "\n" | grep -Exq "sudo|admin|wheel|docker|lxd|disk|root"; }
# ours: the account was created by this script (marker, regular UID, /home/<user>)
ours() {
  local ent uid gecos home
  ent=$(getent passwd "$1") || return 1
  IFS=: read -r _ _ uid _ gecos home _ <<<"$ent"
  [ "$gecos" = "$MARKER" ] && [ "$uid" -ge 1000 ] && [ "$uid" -lt 60000 ] && [ "$home" = "/home/$1" ]
}
refuse_foreign() { ours "$U" || { echo "user $U was not created by create-service-user.sh (marker \"$MARKER\", UID >= 1000, home /home/$U); refusing" >&2; exit 1; }; }
# ufw_rules <add|delete>: only rules with the comment blackup are ours
ufw_rules() {
  local rules proto
  if ! rules=$(adm ufw status 2>/dev/null) || ! grep -q "^Status: active" <<<"$rules"; then
    echo "ufw is not active; no rules changed"; return 0
  fi
  for proto in tcp udp; do
    if grep -Eq "^$PORT/$proto .*# blackup\$" <<<"$rules"; then
      if [ "$1" = delete ]; then adm ufw delete allow "$PORT/$proto"; else echo "ufw: blackup rule for $PORT/$proto present"; fi
    elif grep -Eq "^$PORT/$proto " <<<"$rules"; then
      echo "ufw: rule for $PORT/$proto exists without blackup comment, leaving it as is"
    elif [ "$1" = add ]; then
      adm ufw allow "$PORT/$proto" comment blackup
    fi
  done
}
# asroot <function> <args…>: runs one of the lib.sh helpers as root (a
# /proc mounted with hidepid hides other users'"'"' processes from the admin)
asroot() { adm bash -c "$LIBFUNCS"'"'"'; "$@"'"'"' asroot "$@"; }
# collisions <uid> <gid>: processes outside the user'"'"'s own session that run
# with its UID or GID (e.g. a container), one "<pid> foreign <cgroup>" line each
collisions() { local p; p=$(asroot id_procs "$1" "$2" "$PROC"); grep " foreign " <<<"$p" || true; }
# hint for a collision: the classification only knows the user'"'"'s own slice
not_container() { echo "if a listed cgroup is no container (e.g. a cron job of $U or a sudo -u $U left in an admin session), end that process instead and run this again" >&2; }'
head="set -euo pipefail
U='$U'
PORT='$PORT'
# fixed paths, as variables so scripts/hub/create-service-user_test.sh can
# point them at fakes
PROC=/proc
LINGER_DIR=/var/lib/systemd/linger
$(declare -f pick_service_id proc_ids id_procs)
LIBFUNCS=$(printf %q "$(declare -f pick_service_id proc_ids id_procs)")"

if [ "$REMOVE" = 1 ]; then
  userdel_opt=''
  [ "$PURGE" = 1 ] && userdel_opt='-r'
  log "remove service user $U (port $PORT rules, linger$([ "$PURGE" = 1 ] && echo ', home'))"
  # shellcheck disable=SC2016
  remote "$head
USERDEL_OPT='$userdel_opt'
$common"'
if id "$U" >/dev/null 2>&1; then
  refuse_foreign
  if privileged "$U"; then echo "refusing: $U is in group $(id -nG "$U")" >&2; exit 1; fi
fi
ufw_rules delete
if ! id "$U" >/dev/null 2>&1; then echo "no user $U (firewall rules cleaned)"; exit 0; fi
h=$(getent passwd "$U" | cut -d: -f6)
uid=$(id -u "$U")
gid=$(id -g "$U")
adm loginctl disable-linger "$U" || true
if ! out=$(adm loginctl terminate-user "$U" 2>&1); then
  case "$out" in
    *"not logged in"* | *"No such"* | *"No sessions"* | *"not known"* | *"not lingering"*) ;;
    *) echo "warning: terminate-user: $out" >&2 ;;
  esac
fi
# only the user'"'"'s own processes (its sessions, its systemd --user) count;
# foreign ones with the same UID/GID (e.g. a container) are left alone
own() { local p; p=$(asroot id_procs "$uid" "$gid" "$PROC"); grep " own " <<<"$p" || true; }
for _ in $(seq 40); do [ -n "$(own)" ] || break; sleep 0.5; done
if [ -n "$(own)" ]; then echo "processes of $U are still running; not removing the user:" >&2; own >&2; exit 1; fi
foreign=$(collisions "$uid" "$gid")
if [ -n "$foreign" ]; then
  echo "note: UID/GID collision: these processes outside the session of $U use UID $uid or GID $gid (e.g. a container); they are left running:"
  echo "$foreign"
  echo "(if userdel refuses because of one of them: a cron job of $U or a sudo -u $U left in an admin session; end it and run this again)"
fi
adm userdel $USERDEL_OPT "$U"
[ -z "$USERDEL_OPT" ] && echo "home kept: $h" || true
echo "removed $U"'
  exit 0
fi

log "service user $U for instance $INSTANCE (port $PORT)"
# shellcheck disable=SC2016
remote "$head
PUBKEY='$pubkey'
$common"'
if id "$U" >/dev/null 2>&1; then
  refuse_foreign
  if privileged "$U"; then echo "user $U is in group $(id -nG "$U"); refusing to run blackup with these rights" >&2; exit 1; fi
  foreign=$(collisions "$(id -u "$U")" "$(id -g "$U")")
  if [ -n "$foreign" ]; then
    echo "UID/GID collision: processes outside the session of $U use its UID $(id -u "$U") or GID $(id -g "$U") (e.g. a container):" >&2
    echo "$foreign" >&2
    echo "remove the user with --remove (those processes keep running) and run this again; it then picks an unused UID" >&2
    not_container
    exit 1
  fi
else
  if getent group "$U" >/dev/null; then echo "group $U exists without user $U; remove it (groupdel $U) and run this again" >&2; exit 1; fi
  kept=0
  [ -e "/home/$U" ] && kept=1
  t=$(mktemp -d)
  trap '"'"'rm -rf "$t"'"'"' EXIT
  getent passwd >"$t/passwd"
  getent group >"$t/group"
  asroot proc_ids "$PROC" >"$t/ids"
  newid=$(pick_service_id "$t/passwd" "$t/group" "$t/ids") || { echo "no free UID/GID in 2000..59999" >&2; exit 1; }
  echo "UID/GID for $U: $newid (unused by accounts, groups and running processes)"
  adm groupadd --gid "$newid" "$U"
  adm useradd --uid "$newid" --gid "$newid" --create-home --shell /bin/bash --comment "$MARKER" "$U" ||
    { adm groupdel "$U"; exit 1; }
  if [ "$kept" = 1 ]; then
    echo "home /home/$U existed (kept from an earlier removal): taking it over"
    adm chown -R -h "$U:$U" "/home/$U"
  fi
fi
adm passwd -l "$U" >/dev/null
adm loginctl enable-linger "$U"
ufw_rules add
# ~/.ssh belongs to the service user, so only the service user touches it:
# root would follow a symlink planted there (e.g. authorized_keys ->
# /etc/passwd) and hand the target over. As the user, a link reaches only
# what the user may write anyway; links are refused all the same.
ssh_key_setup() {
  set -eu
  umask 077
  local d=$HOME/.ssh ak=$HOME/.ssh/authorized_keys
  cd "$HOME"
  if [ -L "$d" ] || [ -L "$ak" ]; then echo "refusing: $d or $ak is a symlink; remove it and run this again" >&2; exit 1; fi
  mkdir -p "$d"
  chmod 700 "$d"
  touch "$ak"
  grep -qxF "$1" "$ak" || printf "%s\n" "$1" >>"$ak"
  chmod 600 "$ak"
}
adm -u "$U" -H bash -c "$(declare -f ssh_key_setup); ssh_key_setup \"\$1\"" ssh_key_setup "$PUBKEY"
echo "--- checks"
if adm -u "$U" -H sudo -n true 2>/dev/null; then echo "FAIL: $U can sudo" >&2; exit 1; else echo "ok: $U has no sudo"; fi
if privileged "$U"; then echo "FAIL: $U is privileged" >&2; exit 1; else echo "ok: groups $(id -nG "$U")"; fi
[ "$(adm passwd -S "$U" | awk "{print \$2}")" = L ] || { echo "FAIL: password of $U is not locked" >&2; exit 1; }
echo "ok: password locked"
[ -e "$LINGER_DIR/$U" ] || { echo "FAIL: linger is off for $U" >&2; exit 1; }
echo "ok: Linger=yes"'

# Login test from the machine that logs in later (the --jump host, else this
# one), non-interactive: a wrong key shows up now, not in setup.sh. Only a
# warning: the account itself is fine.
if [ "$DRY_RUN" = 0 ]; then
  login="ssh -o BatchMode=yes -o ConnectTimeout=10 $(printf %q "$dest") true"
  if [ -n "$JUMP" ]; then
    from=$JUMP
    login_ok=0
    if ssh -T "$JUMP" "$login" </dev/null >/dev/null 2>&1; then login_ok=1; fi
  else
    from='this machine'
    login_ok=0
    if ssh -o BatchMode=yes -o ConnectTimeout=10 "$dest" true </dev/null >/dev/null 2>&1; then login_ok=1; fi
  fi
  if [ "$login_ok" = 1 ]; then
    log "login test: $dest from $from: ok"
  else
    echo "warning: login test failed: ssh -o BatchMode=yes $dest true from $from does not get in with the installed key." >&2
    echo "  Run this again with --key <pubkey-file> of the key ssh uses for $dest there (ssh -G $dest | grep identityfile); existing keys stay." >&2
  fi
fi
echo "Next: scripts/hub/setup.sh $U@<host> --instance $INSTANCE …  (no sudo needed from now on)"
