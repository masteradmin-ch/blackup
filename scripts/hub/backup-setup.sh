#!/usr/bin/env bash
# Sets up the borg backup on the hub: installs the pinned borg 1.4 binary,
# creates the hub's own Storage Box key, checks the Storage Box host key,
# appends the key to the sub-account's authorized_keys via the main account
# (asks for the main account password once, interactively) and runs
# `blackup backup init`. Other keys in authorized_keys are kept.
#
#   scripts/hub/backup-setup.sh <ssh-target> --storagebox <uNNNNNN-subN> --subdir <base dir>
#                               [--jump <host>] [--instance prod|test] [--dry-run]
#
# <ssh-target> is the instance's service user (blackup@… / blackup-test@…),
# no admin rights needed. Idempotent: a second run changes nothing that is in place.
# See docs/hub.md section 8 ("Backup and restore").
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,13p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"
if [ -z "$STORAGEBOX" ] || [ -z "$SUBDIR" ]; then usage; fi
# All names below were checked by parse_args (narrow patterns), so they are
# safe to embed in the remote scripts and the Storage Box commands.
MAIN=${STORAGEBOX%%-sub*}
SUB_HOST=$STORAGEBOX.your-storagebox.de
MAIN_HOST=$MAIN.your-storagebox.de
SB_KEY=.ssh/blackup_storagebox
if [ "$INSTANCE" = test ]; then
  REPO_DIR=blackup-test BACKUP_JSON_REL=$BH_HOME/backup/backup.json
else
  REPO_DIR=blackup BACKUP_JSON_REL=.local/state/blackup/backup/backup.json
fi

# interactive <script>: like remote, but with a terminal, for ssh's
# password prompt (the password goes to ssh only, never into a variable).
# The script travels as the argument of bash -c because stdin must stay
# free for the prompt; it holds only names and paths, no secrets.
interactive() {
  if [ "$DRY_RUN" = 1 ]; then printf -- '--- would run interactively on %s:\n%s\n' "$TARGET" "$1"; return 0; fi
  local q
  q=$(printf %q "$1")
  if [ -n "$JUMP" ]; then
    ssh -t "$JUMP" "ssh -t $(printf %q "$TARGET") bash -c $(printf %q "$q")"
  else
    ssh -t "$TARGET" "bash -c $q"
  fi
}

log "borg $BORG_VERSION (checksum pinned) to $TARGET:~/.local/bin/borg"
cache=${XDG_CACHE_HOME:-$HOME/.cache}/blackup-hub
mkdir -p "$cache"
bin=$cache/$BORG_NAME-$BORG_VERSION
if [ ! -f "$bin" ]; then
  curl -fsSL -o "$bin.part" "https://github.com/borgbackup/borg/releases/download/$BORG_VERSION/$BORG_NAME"
  mv "$bin.part" "$bin"
fi
echo "$BORG_SHA256  $bin" | sha256sum -c --quiet - || { rm -f "$bin"; die "checksum mismatch for $bin (deleted, run again)"; }
have=''
if [ "$DRY_RUN" = 0 ]; then
  # shellcheck disable=SC2016 # expands on the hub
  have=$(remote 'sha256sum "$HOME/.local/bin/borg" 2>/dev/null | cut -d" " -f1 || true')
fi
if [ "$have" = "$BORG_SHA256" ]; then
  echo "borg $BORG_VERSION is already on the hub"
else
  put "$bin" .local/bin/borg 755
fi

log "borg_path in ~/$CONFIG_REL, Storage Box key ~/$SB_KEY"
remote "$(env_prelude)
umask 077
[ -x \"\$BK\" ] || { echo 'blackup ($INSTANCE) is not installed on this hub: run scripts/hub/setup.sh first' >&2; exit 1; }
v=\$(\"\$HOME/.local/bin/borg\" --version </dev/null)
[ \"\$v\" = 'borg $BORG_VERSION' ] || { echo \"~/.local/bin/borg says '\$v', expected 'borg $BORG_VERSION'\" >&2; exit 1; }
cfg=\$HOME/$CONFIG_REL
[ -f \"\$cfg\" ] || { echo \"no \$cfg: run scripts/hub/setup.sh first\" >&2; exit 1; }
# The marker exists from the config change until the restart succeeded, so
# a re-run retries a restart that failed.
pending=\$(dirname \"\$cfg\")/.borg-path-restart-pending
changed=\$(python3 - \"\$cfg\" \"\$HOME/.local/bin/borg\" \"\$pending\" <<'__PY__'
import json, os, sys
path, borg, pending = sys.argv[1], sys.argv[2], sys.argv[3]
cfg = json.load(open(path))
if cfg.get('borg_path') == borg:
    print('same')
    sys.exit(0)
cfg['borg_path'] = borg
open(pending, 'w').close()
tmp = path + '.new'
with open(tmp, 'w') as f:
    json.dump(cfg, f, indent=2)
    f.write('\n')
os.replace(tmp, path)
print('changed')
__PY__
)
if [ \"\$changed\" = changed ] || [ -e \"\$pending\" ]; then
  systemctl --user restart $UNIT </dev/null
  rm -f \"\$pending\"
  echo \"borg_path is \$HOME/.local/bin/borg, $UNIT restarted\"
else
  echo 'borg_path already set'
fi
mkdir -p ~/.ssh && chmod 700 ~/.ssh
if [ -f ~/$SB_KEY ]; then
  echo 'key ~/$SB_KEY exists'
else
  ssh-keygen -q -t ed25519 -N '' -C \"\$(id -un)@\$(hostname)\" -f ~/$SB_KEY </dev/null
  echo \"created ~/$SB_KEY (\$(id -un)@\$(hostname))\"
fi"

# Remote scripts arrive on stdin (bash -s): every command in them that could
# read stdin (ssh above all) gets -n or </dev/null, or it would swallow the
# rest of the script.
# login_test: prints yes when the hub key already logs in to the sub-account
# (host key known, key installed); then the next two steps are not needed.
login_test="if ssh -n -i ~/$SB_KEY -p 23 -o BatchMode=yes -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes $STORAGEBOX@$SUB_HOST ls >/dev/null 2>&1; then echo yes; else echo no; fi"
logged_in=no
if [ "$DRY_RUN" = 0 ]; then
  logged_in=$(remote "$login_test")
fi

if [ "$logged_in" = yes ]; then
  log "the hub key already logs in to $STORAGEBOX: host key and main account steps skipped"
else
  log "Storage Box host key ($SUB_HOST and $MAIN_HOST, port 23)"
  # The scanned keys are kept in a file on the hub, so exactly the keys shown
  # here end up in known_hosts (no second scan after the confirmation).
  # Exit code 3: known_hosts already has exactly these keys (no question).
  hostkeys="\$HOME/$SB_KEY.hostkeys"
  scan="set -euo pipefail
umask 077
s=\$(ssh-keyscan -p 23 $SUB_HOST </dev/null 2>/dev/null) || true
m=\$(ssh-keyscan -p 23 $MAIN_HOST </dev/null 2>/dev/null) || true
[ -n \"\$s\" ] || { echo 'no host key from $SUB_HOST:23 (network?)' >&2; exit 1; }
# the hosts of one account share their host keys: compare without the host names
[ \"\$(cut -d' ' -f2- <<<\"\$s\" | sort)\" = \"\$(cut -d' ' -f2- <<<\"\$m\" | sort)\" ] || { echo '$SUB_HOST and $MAIN_HOST show different host keys; refusing' >&2; exit 1; }
touch ~/.ssh/known_hosts
known=1
while read -r h k; do
  kk=\$(ssh-keygen -F \"\$h\" -f ~/.ssh/known_hosts </dev/null 2>/dev/null | grep -v '^#' | cut -d' ' -f2-) || true
  grep -qxF -- \"\$k\" <<<\"\$kk\" || known=0
done <<<\"\$(printf '%s\n%s\n' \"\$s\" \"\$m\")\"
if [ \$known = 1 ]; then
  echo 'known_hosts already has these host keys:'
  ssh-keygen -lf - <<<\"\$s\"
  exit 3
fi
printf '%s\n%s\n' \"\$s\" \"\$m\" > $hostkeys
ssh-keygen -lf - <<<\"\$s\""
  trust="set -euo pipefail
f=$hostkeys
[ -s \"\$f\" ] || { echo 'scanned host keys are gone; run again' >&2; exit 1; }
touch ~/.ssh/known_hosts
n=0
while IFS= read -r l; do
  grep -qxF -- \"\$l\" ~/.ssh/known_hosts || { printf '%s\n' \"\$l\" >> ~/.ssh/known_hosts; n=\$((n + 1)); }
done < \"\$f\"
rm -f \"\$f\"
echo \"known_hosts: \$n line(s) added\""
  if [ "$DRY_RUN" = 1 ]; then
    remote "$scan"
    echo "--- would ask (unless known_hosts has these keys): Do these match the fingerprints Hetzner publishes? [y/N]"
    remote "$trust"
  else
    rc=0
    remote "$scan" || rc=$?
    if [ "$rc" = 3 ]; then
      echo "host keys already trusted"
    elif [ "$rc" != 0 ]; then
      die "could not check the Storage Box host key (see above)"
    else
      echo "Compare with the host keys Hetzner publishes for Storage Boxes (docs.hetzner.com: Storage Box, \"Access with SSH/rsync/BorgBackup\", SSH host keys)."
      read -r -p "Do these match the fingerprints Hetzner publishes? [y/N] " ok || { echo; ok=''; }
      if [ "$ok" != y ]; then
        remote "rm -f $hostkeys"
        die "host key not confirmed; nothing trusted"
      fi
      remote "$trust"
    fi
  fi

  log "append the hub's key to $STORAGEBOX's authorized_keys via $MAIN (ssh asks for the main account password once)"
  interactive "set -euo pipefail
d=\$(mktemp -d)
cp=\$d/master
ak=\$d/authorized_keys
trap 'ssh -n -p 23 -o ControlPath=\"\$cp\" -O exit $MAIN@$MAIN_HOST 2>/dev/null || true; rm -rf \"\$d\"' EXIT
key=\$(cat ~/$SB_KEY.pub)
echo 'Password of the main account $MAIN (used for this step only, never stored):'
ssh -p 23 -o ControlMaster=yes -o ControlPath=\"\$cp\" -o ControlPersist=120 -fN $MAIN@$MAIN_HOST ||
  { echo 'login to the main account $MAIN failed (wrong password or no access?); nothing changed' >&2; exit 1; }
# m and sc use the master connection only (BatchMode: never a second prompt)
m() { ssh -n -p 23 -o ControlPath=\"\$cp\" -o BatchMode=yes $MAIN@$MAIN_HOST \"\$@\"; }
sc() { scp -q -P 23 -o ControlPath=\"\$cp\" -o BatchMode=yes \"\$@\"; }
# the base directory must exist: a typo in --subdir must not create one
if ! out=\$(m ls -d $SUBDIR 2>&1); then
  printf '%s\n' \"\$out\" >&2
  echo 'no base directory $SUBDIR on $MAIN (check --subdir); nothing changed' >&2
  exit 1
fi
if out=\$(m ls $SUBDIR/.ssh/authorized_keys 2>&1); then
  sc $MAIN@$MAIN_HOST:$SUBDIR/.ssh/authorized_keys \"\$ak\"
elif grep -q 'No such file' <<<\"\$out\"; then
  : > \"\$ak\"
  echo 'no $SUBDIR/.ssh/authorized_keys yet: starting an empty one'
  m mkdir -p $SUBDIR/.ssh
else
  # never write on any other error: that could lock out the other keys
  printf '%s\n' \"\$out\" >&2
  echo 'cannot read $SUBDIR/.ssh/authorized_keys; nothing changed' >&2
  exit 1
fi
if grep -qxF -- \"\$key\" \"\$ak\"; then
  echo 'the hub key is already in authorized_keys; nothing changed'
else
  # a last line without newline must not merge with the hub key
  [ ! -s \"\$ak\" ] || [ -z \"\$(tail -c 1 \"\$ak\")\" ] || echo >> \"\$ak\"
  echo \"keeping \$(grep -c . \"\$ak\" || true) existing key line(s), appending the hub key\"
  printf '%s\n' \"\$key\" >> \"\$ak\"
  sc \"\$ak\" $MAIN@$MAIN_HOST:$SUBDIR/.ssh/authorized_keys.blackup-new
  m mv $SUBDIR/.ssh/authorized_keys.blackup-new $SUBDIR/.ssh/authorized_keys
fi
m chmod 700 $SUBDIR/.ssh
m chmod 600 $SUBDIR/.ssh/authorized_keys"
fi

want=ssh://$STORAGEBOX@$SUB_HOST:23/./$REPO_DIR
log "log in as $STORAGEBOX with the hub key, then blackup backup init"
remote "$(env_prelude)
[ \"\$($login_test)\" = yes ] || { echo 'login as $STORAGEBOX with ~/$SB_KEY failed' >&2; exit 1; }
echo 'ok: login as $STORAGEBOX with the hub key'
for _ in \$(seq 90); do \"\$BK\" status </dev/null >/dev/null 2>&1 && break; sleep 1; done
have=\$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1])).get(\"target\") or \"\")' \"\$HOME/$BACKUP_JSON_REL\" 2>/dev/null || true)
if [ -n \"\$have\" ]; then
  echo \"backup is already set up with target \$have; backup init skipped\"
  [ \"\$have\" = '$want' ] || echo 'warning: this differs from $want (wrong --storagebox or --instance?); change it only on purpose, see docs/hub.md' >&2
  exit 0
fi
\"\$BK\" backup init --target $want --ssh-key \"\$HOME/$SB_KEY\" </dev/null"
echo
if [ "$DRY_RUN" = 1 ]; then echo "Dry run: nothing changed on the hub or the Storage Box."; exit 0; fi
echo "Store the passphrase now (password manager), if it was shown above."
echo "Next, on the hub: blackup backup enable <pool>"
echo "The restic repository next to $REPO_DIR/ is not touched."
