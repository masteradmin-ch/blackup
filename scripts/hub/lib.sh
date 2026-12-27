# shellcheck shell=bash
# Shared helpers of the hub scripts (source it). Callers set TARGET, JUMP,
# INSTANCE and DRY_RUN via parse_args; SERVICE_USER is the unprivileged user
# of the instance (blackup / blackup-test, overridable with --user).

die() { echo "error: $*" >&2; exit 1; }
log() { echo "== $*"; }

# Syncthing release installed on the hub. An upgrade is a PR changing both
# values (sum from the release's sha256sum.txt.asc), see docs/hub.md.
# shellcheck disable=SC2034 # used by the sourcing scripts
ST_VERSION=v2.1.3
# shellcheck disable=SC2034
ST_NAME=syncthing-linux-amd64-$ST_VERSION
# shellcheck disable=SC2034
ST_SHA256=f929eb8e5b72a85543eeeefb2c38f34a68e0c530e70758a2905b78840c76602c

# borg for the hub's backups: the official standalone binary, pinned. An
# upgrade is a PR changing all three values (sum checked against the
# release's GPG signature, see docs/hub.md).
# shellcheck disable=SC2034 # used by backup-setup.sh
BORG_VERSION=1.4.5
# shellcheck disable=SC2034
BORG_NAME=borg-linux-glibc231-x86_64
# shellcheck disable=SC2034
BORG_SHA256=c8457f70660064d0f45b38283ab4cc65b342970012013201d3aec713a75898fb

# valid_address <string>: an IP address or host name, safe to embed in remote scripts.
valid_address() { [[ $1 =~ ^[A-Za-z0-9.:-]{1,253}$ ]]; }

# parse_args <args…>: common options; the first non-option is the ssh target.
parse_args() {
  TARGET='' JUMP='' INSTANCE=prod ADDRESS='' NAME='' DRY_RUN=0 PURGE=0 REMOVE=0 LOCAL_NAME='' SVC_USER='' KEY_FILE=''
  STORAGEBOX='' SUBDIR='' CLIENT=''
  while [ $# -gt 0 ]; do
    case "$1" in
      --jump) JUMP=${2:?--jump needs a host}; shift 2 ;;
      --instance) INSTANCE=${2:?}; shift 2 ;;
      --address) ADDRESS=${2:?}; shift 2 ;;
      --name) NAME=${2:?}; shift 2 ;;
      --local-name) LOCAL_NAME=${2:?}; shift 2 ;;
      --user) SVC_USER=${2:?}; shift 2 ;;
      --key) KEY_FILE=${2:?}; shift 2 ;;
      --storagebox) STORAGEBOX=${2:?}; shift 2 ;;
      --subdir) SUBDIR=${2:?}; shift 2 ;;
      --client) CLIENT=${2:?}; shift 2 ;;
      --purge) PURGE=1; shift ;;
      --remove) REMOVE=1; shift ;;
      --dry-run) DRY_RUN=1; shift ;;
      -h | --help) usage ;;
      -*) die "unknown option $1" ;;
      *) [ -z "$TARGET" ] || die "unexpected argument $1"; TARGET=$1; shift ;;
    esac
  done
  [ -n "$TARGET" ] || usage
  [[ -z $NAME || $NAME =~ ^[A-Za-z0-9._-]{1,64}$ ]] || die "--name: use letters, digits, . _ - (max 64)"
  [[ -z $LOCAL_NAME || $LOCAL_NAME =~ ^[A-Za-z0-9._-]{1,64}$ ]] || die "--local-name: use letters, digits, . _ - (max 64)"
  [[ -z $SVC_USER || $SVC_USER =~ ^blackup(-[a-z0-9]+)?$ ]] || die "--user: blackup or blackup-<suffix> (other accounts are never touched)"
  # These names end up in command lines on the hub and the Storage Box,
  # hence the narrow patterns (no leading - or ., so never an option or ..).
  [[ -z $STORAGEBOX || $STORAGEBOX =~ ^u[0-9]{1,12}-sub[0-9]{1,6}$ ]] || die "--storagebox: a Storage Box sub-account like u123456-sub1"
  [[ -z $SUBDIR || $SUBDIR =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$ ]] || die "--subdir: the sub-account's base directory (letters, digits, . _ -, not starting with . or -)"
  [[ -z $CLIENT || $CLIENT == local || $CLIENT =~ ^[A-Za-z0-9][A-Za-z0-9@._-]{0,252}$ ]] || die "--client: an ssh target or local"
  [ -z "$ADDRESS" ] || valid_address "$ADDRESS" || die "--address: an IP address or host name"
  case "$INSTANCE" in
    prod) BIN_REL=.local/bin CONFIG_REL=.config/blackup/config.json UNIT=blackup PORT=22000
          BH_HOME='' DEFAULT_NAME=hub DEFAULT_USER=blackup ;;
    test) BIN_REL=.blackup-test-home/bin CONFIG_REL=.blackup-test-home/config.json UNIT=blackup-test PORT=22001
          BH_HOME=.blackup-test-home DEFAULT_NAME=hub-test DEFAULT_USER=blackup-test ;;
    *) die "--instance must be prod or test" ;;
  esac
  SERVICE_USER=${SVC_USER:-$DEFAULT_USER}
  export TARGET JUMP INSTANCE ADDRESS NAME DRY_RUN PURGE REMOVE LOCAL_NAME SVC_USER KEY_FILE STORAGEBOX SUBDIR CLIENT SERVICE_USER BIN_REL CONFIG_REL UNIT PORT BH_HOME DEFAULT_NAME DEFAULT_USER
}

# env_prelude prints shell lines that point blackup at this instance.
env_prelude() {
  echo 'set -euo pipefail'
  echo "BK=\$HOME/$BIN_REL/blackup"
  # shellcheck disable=SC2016 # expands on the hub
  echo 'export XDG_RUNTIME_DIR=/run/user/$(id -u)'
  if [ -n "$BH_HOME" ]; then echo "export BLACKUP_HOME=\$HOME/$BH_HOME"; fi
}

# remote <script>: runs a bash script on the hub, the script travels on stdin
# (never on a command line, so secrets in it stay out of process lists).
remote() {
  if [ "$DRY_RUN" = 1 ]; then printf -- '--- would run on %s:\n%s\n' "$TARGET" "$1"; return 0; fi
  if [ -n "$JUMP" ]; then
    ssh -T "$JUMP" "ssh -T $(printf %q "$TARGET") 'bash -s'" <<<"$1"
  else
    ssh -T "$TARGET" 'bash -s' <<<"$1"
  fi
}

# put <local file> <path below the remote home> <mode>: copies base64 over
# the same ssh path as remote (works through the jump host, no scp).
put() {
  if [ "$DRY_RUN" = 1 ]; then echo "--- would copy $1 to $TARGET:~/$2 (mode $3)"; return 0; fi
  remote "set -euo pipefail
d=\$HOME/$2
mkdir -p \"\$(dirname \"\$d\")\"
base64 -d >\"\$d.new\" <<'__HUB_EOF__'
$(base64 "$1")
__HUB_EOF__
chmod $3 \"\$d.new\"
mv -f \"\$d.new\" \"\$d\""
}

# --- service user helpers (create-service-user.sh). They take their inputs
# as arguments, so scripts/hub/lib_test.sh checks them with fakes; on the
# hub they arrive via `declare -f`.

# pick_service_id <passwd> <group> <process-ids>: prints the lowest ID in
# 2000..59999 that is free as UID and as GID: not in the passwd file (UID
# and primary GID), not in the group file and not among the process IDs
# (numbers separated by blanks or newlines, see proc_ids). Container
# processes run with UIDs that /etc/passwd does not know (E2E: Joplin as
# 1001), hence the process list. Fails when the range is full.
pick_service_id() {
  { cut -d: -f3,4 "$1"; cut -d: -f3 "$2"; cat "$3"; } |
    tr -cs '0-9' '\n' | sort -nu |
    awk 'BEGIN { n = 2000 } NF && $1 == n { n++ } NF && $1 > n { exit } END { if (n >= 60000) exit 1; print n }'
}

# proc_ids [proc-root]: the real, effective, saved and fs UIDs and GIDs and
# the supplementary groups of all processes, one line per process and kind.
proc_ids() {
  local d k ids
  for d in "${1:-/proc}"/[0-9]*; do
    while read -r k ids; do
      case $k in Uid: | Gid: | Groups:) echo "$ids" ;; esac
    done 2>/dev/null <"$d/status" || true
  done
}

# id_procs <uid> <gid> [proc-root]: processes running with this UID or GID
# (real, effective, saved or fs; the GID also as supplementary group), one
# line "<pid> own|foreign <cgroup>".
# own: the cgroup path (the unified 0:: line, on cgroup v1 name=systemd)
# starts with /user.slice/user-<uid>.slice/ (the user's sessions and its
# user@<uid>.service); foreign: anything else, e.g. a container whose
# processes happen to use the same UID (cgroup docker-…/containerd/libpod),
# but also a cron job or a `sudo -u` left in an admin's session. A process
# that ends during the scan is skipped.
id_procs() {
  local uid=$1 gid=$2 d k ids hit cg line
  for d in "${3:-/proc}"/[0-9]*; do
    hit=0
    while read -r k ids; do
      ids=" ${ids//$'\t'/ } "
      case $k in
        Uid:) if [[ $ids == *" $uid "* ]]; then hit=1; fi ;;
        Gid: | Groups:) if [[ $ids == *" $gid "* ]]; then hit=1; fi ;;
      esac
    done 2>/dev/null <"$d/status" || continue
    [ "$hit" = 1 ] || continue
    cg=''
    while IFS= read -r line; do
      case $line in
        0::*) cg=${line#0::}; break ;;
        *:name=systemd:*) cg=${line#*:name=systemd:} ;;
      esac
    done 2>/dev/null <"$d/cgroup" || continue
    [ -n "$cg" ] || cg='?'
    if [[ $cg == "/user.slice/user-$uid.slice/"* ]]; then
      echo "${d##*/} own $cg"
    else
      echo "${d##*/} foreign $cg"
    fi
  done
}

# pick_pubkey <user@host>: the public key the calling machine will log in
# with. Candidates in the order of the IdentityFile list of
# `ssh -G <user@host>` (with no IdentityFile configured, ssh's defaults
# id_rsa, id_ecdsa, id_ecdsa_sk, id_ed25519, id_ed25519_sk), then
# ~/.ssh/id_ed25519 and ~/.ssh/id_rsa. A candidate counts only if the private
# key file exists (a stale .pub alone does not); its public key is the .pub
# next to it or, without one, `ssh-keygen -y` of an unencrypted key; only
# ssh-ed25519 and ssh-rsa (others fail the check of create-service-user.sh).
# Prints where the key came from and then the key line; fails without any.
# BLACKUP_TEST_SSH replaces ssh in scripts/hub/lib_test.sh.
pick_pubkey() {
  local k f key src cands=()
  while read -r k f; do
    [ "$k" = identityfile ] || continue
    case $f in \~/*) f=$HOME/${f#\~/} ;; esac
    cands+=("$f")
  done < <("${BLACKUP_TEST_SSH:-ssh}" -G "$1" 2>/dev/null </dev/null || true)
  cands+=("$HOME/.ssh/id_ed25519" "$HOME/.ssh/id_rsa")
  for f in "${cands[@]}"; do
    [ -f "$f" ] || continue
    key='' src=$f.pub
    if [ -f "$f.pub" ] && [ -r "$f.pub" ]; then key=$(cat "$f.pub") || key=''; fi
    if ! [[ $key =~ ^ssh-(ed25519|rsa)\  ]]; then
      key=$(ssh-keygen -y -P '' -f "$f" 2>/dev/null </dev/null) || key=''
      src="$f (public key derived with ssh-keygen -y)"
    fi
    [[ $key =~ ^ssh-(ed25519|rsa)\  ]] || continue
    printf '%s\n%s\n' "$src" "$key"
    return 0
  done
  return 1
}
