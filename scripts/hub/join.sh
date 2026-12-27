#!/usr/bin/env bash
# Adds the hub to a pool: reads the invite code from standard input (so it
# never shows up in a process list) and runs `blackup pool join -` there.
#
#   scripts/hub/join.sh <service-user>@<host> [--jump <host>] [--instance prod|test]
#                       [--local-name <name>] [--dry-run] < code
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,6p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"
# On a terminal the code is read without echo, so it never stays on screen.
if [ -t 0 ]; then
	printf 'Invite code: ' >&2
	IFS= read -rs code || true
	printf '\n' >&2
else
	IFS= read -r code || true
fi
code=$(printf '%s' "$code" | tr -d '[:space:]')
[[ $code =~ ^BLK1-[A-Za-z0-9]+$ ]] || die "that does not look like an invite code (BLK1-…)"
# The dry run prints the remote script: keep the secret out of it.
if [ "$DRY_RUN" = 1 ]; then code='BLK1-<code>'; fi
name_opt=''
if [ -n "$LOCAL_NAME" ]; then name_opt="--name $LOCAL_NAME"; fi
# The code is part of the script that travels on ssh's stdin; on the hub
# printf is a bash builtin, so it never appears in any argv. The pool name
# is not known here, hence `pool list` instead of `pool show`.
remote "$(env_prelude)
printf '%s\n' '$code' | \"\$BK\" pool join - $name_opt
sleep 2
\"\$BK\" pool list"
