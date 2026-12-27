# shellcheck shell=bash
# Shared helpers for the emergency readiness scripts (sourced, not run).
#
# Environment (all optional):
#   POOL_DIR         pool folder on this machine (default: ~/projects)
#   REMOTE_POOL_DIR  the same pool's folder on the remote host, relative to
#                    its home or absolute (default: POOL_DIR with this
#                    machine's $HOME prefix removed, e.g. "projects")
#   REMOTE_BLACKUP   blackup binary on the remote host, relative to its home
#                    or absolute (default: .local/bin/blackup)
#
# The probe files the scripts write start with PROBE_PREFIX, so a leftover
# from an aborted run is easy to find and delete: ls -a "$POOL_DIR"/.emergency-*

POOL_DIR=${POOL_DIR:-$HOME/projects}
if [ -z "${REMOTE_POOL_DIR:-}" ]; then
  case $POOL_DIR in
    "$HOME"/*) REMOTE_POOL_DIR=${POOL_DIR#"$HOME"/} ;;
    *) REMOTE_POOL_DIR=$POOL_DIR ;;
  esac
fi
REMOTE_BLACKUP=${REMOTE_BLACKUP:-.local/bin/blackup}
# shellcheck disable=SC2034 # used by the sourcing scripts
PROBE_PREFIX=.emergency

# Remote paths quoted for one remote shell (ssh runs commands in the home
# directory, so relative paths need no "~").
RP=$(printf %q "$REMOTE_POOL_DIR")
RBK=$(printf %q "$REMOTE_BLACKUP")

# usage [code]: print the script's header comment (from line 2 to the first
# non-comment line); code 0 goes to stdout, anything else to stderr.
usage() {
  local code=${1:-2}
  if [ "$code" -eq 0 ]; then
    awk 'NR > 1 && /^# shellcheck / { next } NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
  else
    awk 'NR > 1 && /^# shellcheck / { next } NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0" >&2
  fi
  exit "$code"
}

# help_requested "$@": true when the first argument asks for help.
help_requested() { case "${1:-}" in -h | --help) return 0 ;; *) return 1 ;; esac; }

# need_secs <name> <value> <min>: exit 2 unless value is an integer >= min.
need_secs() {
  if ! [[ $2 =~ ^[0-9]+$ ]] || [ "$2" -lt "$3" ]; then
    echo "$1 must be a number of seconds >= $3, got '$2'" >&2
    exit 2
  fi
}

now() { date +%s; }

# sleep_until <epoch>: sleep until that time (no-op when it has passed).
sleep_until() {
  local d=$(($1 - $(now)))
  if [ "$d" -gt 0 ]; then sleep "$d"; fi
}

# reachable <host>: ssh answers within 5 s.
reachable() { ssh -o ConnectTimeout=5 "$1" true 2>/dev/null; }

# remote_has <host> <name>: the file <name> exists in the remote pool folder.
remote_has() { ssh -o ConnectTimeout=5 "$1" "test -f $RP/$(printf %q "$2")" 2>/dev/null; }

# remote_status <host>: blackup status on the host, without its header lines.
# shellcheck disable=SC2029 # $RBK is quoted for the remote shell
remote_status() { ssh "$1" "$RBK status | tail -n +5"; }
