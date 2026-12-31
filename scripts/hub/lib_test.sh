#!/usr/bin/env bash
# Tests for the pure helpers in scripts/hub/lib.sh (run by `make test`):
# UID choice, process classification and the ssh key choice, all with fake
# passwd/group files, a fake /proc tree and a fake ssh.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")/../.."
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh

T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
fails=0
pass=0

check() { # <name> <want> <got>
  if [ "$2" = "$3" ]; then
    pass=$((pass + 1))
  else
    fails=$((fails + 1))
    printf 'FAIL %s\n  want: %q\n  got:  %q\n' "$1" "$2" "$3" >&2
  fi
}

# fake_proc <dir> <pid> <uids "r e s f"> <gids "r e s f"> <cgroup>
fake_proc() {
  mkdir -p "$1/$2"
  # tabs between the IDs, as in the real /proc/<pid>/status
  printf 'Name:\tx\nUid:\t%s\nGid:\t%s\nGroups:\t\n' "${3// /$'\t'}" "${4// /$'\t'}" >"$1/$2/status"
  printf '0::%s\n' "$5" >"$1/$2/cgroup"
}

passwd() { printf '%s\n' "$@" >"$T/passwd"; }
group() { printf '%s\n' "$@" >"$T/group"; }

base_passwd=(
  'root:x:0:0:root:/root:/bin/bash'
  'alex:x:1000:1000::/home/alex:/bin/bash'
  'nobody:x:65534:65534::/nonexistent:/usr/sbin/nologin'
)
base_group=('root:x:0:' 'alex:x:1000:' 'nogroup:x:65534:')

# --- pick_service_id
passwd "${base_passwd[@]}"
group "${base_group[@]}"
: >"$T/ids"
check "free 2000" 2000 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

passwd "${base_passwd[@]}" 'svc:x:2000:2000::/home/svc:/bin/bash'
check "passwd UID 2000 taken" 2001 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

passwd "${base_passwd[@]}" 'svc:x:2001:2000::/home/svc:/bin/bash'
check "passwd primary GID 2000 taken" 2002 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

passwd "${base_passwd[@]}"
group "${base_group[@]}" 'shared:x:2000:alex'
check "group GID 2000 taken" 2001 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

group "${base_group[@]}"
printf '2000\n2000\n' >"$T/ids"
check "process UID 2000 taken" 2001 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

printf '1001 2000 1001 1001\n2001\n' >"$T/ids"
check "process GIDs 2000/2001 taken" 2002 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

printf '1999\n60000\n' >"$T/ids"
check "ids outside the range ignored" 2000 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

seq 2000 59999 >"$T/ids"
if out=$(pick_service_id "$T/passwd" "$T/group" "$T/ids"); then
  check "range exhausted fails" fail "ok:$out"
else
  check "range exhausted fails" fail fail
fi

# --- proc_ids: every real/effective/saved/fs UID and GID of every process
P=$T/proc1
fake_proc "$P" 1 '0 0 0 0' '0 0 0 0' /init.scope
fake_proc "$P" 4242 '1001 1001 1001 1001' '1001 1001 1001 1001' /system.slice/docker-abc.scope
fake_proc "$P" 4343 '33 2005 33 2005' '33 33 2006 33' /system.slice/docker-def.scope
mkdir -p "$P/self" "$P/sys"
proc_ids "$P" >"$T/ids"
check "proc_ids" '0 33 1001 2005 2006' "$(tr -s ' \t' '\n' <"$T/ids" | sort -nu | paste -sd ' ')"
check "process UID/GID 1001, 2005, 2006 avoided" 2000 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"
fake_proc "$P" 4444 '2000 2000 2000 2000' '2001 2001 2001 2001' /system.slice/docker-ghi.scope
proc_ids "$P" >"$T/ids"
check "container UID 2000 + GID 2001 avoided" 2002 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"
fake_proc "$P" 4545 '33 33 33 33' '33 33 33 33' /system.slice/docker-jkl.scope
sed -i 's/^Groups:.*/Groups:\t33 2002 2003 /' "$P/4545/status"
proc_ids "$P" >"$T/ids"
check "supplementary groups 2002/2003 avoided" 2004 "$(pick_service_id "$T/passwd" "$T/group" "$T/ids")"

# --- id_procs: own (user slice) versus foreign (containers, anything else)
P=$T/proc2
fake_proc "$P" 1 '0 0 0 0' '0 0 0 0' /init.scope
fake_proc "$P" 100 '1001 1001 1001 1001' '1001 1001 1001 1001' /user.slice/user-1001.slice/user@1001.service/init.scope
fake_proc "$P" 101 '1001 1001 1001 1001' '1001 1001 1001 1001' /user.slice/user-1001.slice/session-7.scope
fake_proc "$P" 200 '1001 1001 1001 1001' '1001 1001 1001 1001' /system.slice/docker-0123.scope
fake_proc "$P" 201 '0 0 0 0' '1001 1001 1001 1001' /system.slice/containerd.service
fake_proc "$P" 202 '1000 1000 1000 1000' '1000 1000 1000 1000' /user.slice/user-1000.slice/session-2.scope
fake_proc "$P" 203 '1001 1001 1001 1001' '1001 1001 1001 1001' /user.slice/user-10011.slice/session-9.scope
check "id_procs" "100 own /user.slice/user-1001.slice/user@1001.service/init.scope
101 own /user.slice/user-1001.slice/session-7.scope
200 foreign /system.slice/docker-0123.scope
201 foreign /system.slice/containerd.service
203 foreign /user.slice/user-10011.slice/session-9.scope" "$(id_procs 1001 1001 "$P" | sort -n)"
check "id_procs none" "" "$(id_procs 3000 3000 "$P")"
fake_proc "$P" 300 '33 33 33 33' '33 33 33 33' /system.slice/docker-4567.scope
sed -i 's/^Groups:.*/Groups:\t33 3001 /' "$P/300/status"
check "id_procs supplementary group" "300 foreign /system.slice/docker-4567.scope" "$(id_procs 3001 3001 "$P")"
rm -f "$P/201/status" # a process that ended while scanning
check "id_procs vanished process" 4 "$(id_procs 1001 1001 "$P" | wc -l)"
rm -f "$P/200/cgroup" # ended between reading status and cgroup: skipped, silently
check "id_procs vanished before cgroup" "100 own
101 own
203 foreign" "$(id_procs 1001 1001 "$P" 2>"$T/err" | cut -d' ' -f1,2 | sort -n)"
check "id_procs vanished before cgroup: no noise" "" "$(cat "$T/err")"

# own only when the cgroup path starts with the user's slice
P=$T/proc3
fake_proc "$P" 10 '2000 2000 2000 2000' '2000 2000 2000 2000' \
  /user.slice/user-1000.slice/user@1000.service/x/user.slice/user-2000.slice/y.scope
fake_proc "$P" 11 '2000 2000 2000 2000' '2000 2000 2000 2000' /user.slice/user-2000.slice/session-1.scope
# cgroup v1: the name=systemd line counts
mkdir -p "$P/12"
cp "$P/11/status" "$P/12/status"
printf '12:pids:/user.slice/user-2000.slice/session-2.scope\n1:name=systemd:/user.slice/user-2000.slice/session-2.scope\n' >"$P/12/cgroup"
# hybrid: the unified 0:: line wins
mkdir -p "$P/13"
cp "$P/11/status" "$P/13/status"
printf '1:name=systemd:/user.slice/user-2000.slice/session-3.scope\n0::/system.slice/docker-x.scope\n' >"$P/13/cgroup"
check "id_procs anchored, v1, hybrid" "10 foreign /user.slice/user-1000.slice/user@1000.service/x/user.slice/user-2000.slice/y.scope
11 own /user.slice/user-2000.slice/session-1.scope
12 own /user.slice/user-2000.slice/session-2.scope
13 foreign /system.slice/docker-x.scope" "$(id_procs 2000 2000 "$P" | sort -n)"

# --- pick_pubkey: in ssh -G order the first existing private IdentityFile
# with a usable public key (its .pub, else derived with ssh-keygen -y), then
# ~/.ssh/id_ed25519 and id_rsa. Real keys from ssh-keygen.
H=$T/home
mkdir -p "$H/.ssh"
fake_ssh() { # stands in for `ssh -G <dest>`
  [ "$1" = -G ] || return 9
  printf 'user %s\nhostname docker\n' "${2%@*}"
  local f
  for f in "${IDS[@]}"; do printf 'identityfile %s\n' "$f"; done
}
newkey() { # <type> <name> [passphrase]: a key pair in $H/.ssh
  rm -f "$H/.ssh/$2" "$H/.ssh/$2.pub"
  ssh-keygen -q -t "$1" -N "${3:-}" -C "alex@laptop" -f "$H/.ssh/$2" </dev/null >/dev/null
}
pub() { cut -d' ' -f1,2 "$H/.ssh/$1.pub"; } # type and key, without comment
pick() { HOME=$H BLACKUP_TEST_SSH=${SSHFN:-fake_ssh} pick_pubkey blackup-test@hub.example; }
picked() { # <path line> <key>: path line plus "type key" of the picked key
  local out
  out=$(pick) || { echo FAILED; return 0; }
  printf '%s\n%s\n' "$(head -n1 <<<"$out")" "$(sed 1d <<<"$out" | cut -d' ' -f1,2)"
}
want() { printf '%s\n%s\n' "$1" "$2"; }

newkey ed25519 docker_key
newkey ed25519 id_ed25519
newkey rsa id_rsa

IDS=(\~/.ssh/missing \~/.ssh/docker_key \~/.ssh/id_ed25519) # as ssh -G prints them
check "IdentityFile from ssh -G" "$(want "$H/.ssh/docker_key.pub" "$(pub docker_key)")" "$(picked)"

IDS=("$H/.ssh/id_rsa")
check "absolute IdentityFile" "$(want "$H/.ssh/id_rsa.pub" "$(pub id_rsa)")" "$(picked)"

# E2E: the laptop's docker_key has no .pub next to it
IDS=(\~/.ssh/docker_key \~/.ssh/id_ed25519)
docker_pub=$(pub docker_key)
rm "$H/.ssh/docker_key.pub"
check "no .pub: derived with ssh-keygen -y" \
  "$(want "$H/.ssh/docker_key (public key derived with ssh-keygen -y)" "$docker_pub")" "$(picked)"

# encrypted key without .pub: cannot be derived, next candidate
newkey ed25519 docker_key secret
rm "$H/.ssh/docker_key.pub"
check "encrypted without .pub: next candidate" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(picked)"

# a stale .pub whose private key is gone does not count
newkey ed25519 docker_key
rm "$H/.ssh/docker_key"
check "stale .pub without private key: skipped" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(picked)"
rm "$H/.ssh/docker_key.pub"

IDS=(\~/.ssh/missing)
check "fallback id_ed25519" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(picked)"

rm "$H/.ssh/id_ed25519" # stale id_ed25519.pub stays
check "fallback id_rsa (stale id_ed25519.pub skipped)" "$(want "$H/.ssh/id_rsa.pub" "$(pub id_rsa)")" "$(picked)"

rm "$H/.ssh/id_rsa"
check "no key fails" FAILED "$(picked)"

# ssh's defaults list id_rsa and id_ecdsa before id_ed25519: only usable
# key types (ssh-ed25519, ssh-rsa) count, in ssh -G order
rm -f "$H/.ssh/"*
newkey ecdsa id_ecdsa
newkey ed25519 id_ed25519
IDS=(\~/.ssh/id_rsa \~/.ssh/id_ecdsa \~/.ssh/id_ecdsa_sk \~/.ssh/id_ed25519 \~/.ssh/id_ed25519_sk)
check "ecdsa skipped, ed25519 next in ssh -G order" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(picked)"
rm "$H/.ssh/id_ecdsa.pub"
check "ecdsa without .pub: derived, still skipped" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(picked)"
newkey rsa id_rsa
check "rsa first in ssh -G order" "$(want "$H/.ssh/id_rsa.pub" "$(pub id_rsa)")" "$(picked)"
rm "$H/.ssh/id_rsa" "$H/.ssh/id_rsa.pub" "$H/.ssh/id_ed25519" "$H/.ssh/id_ed25519.pub"
check "only an ecdsa key: fails" FAILED "$(picked)"

newkey ed25519 docker_key
export SSH_CMD=false # the old, generic name is no hook any more
IDS=(\~/.ssh/docker_key)
check "SSH_CMD ignored" "$(want "$H/.ssh/docker_key.pub" "$(pub docker_key)")" "$(picked)"
unset SSH_CMD

failing_ssh() { return 255; }
newkey ed25519 id_ed25519
check "ssh -G fails: fallback" "$(want "$H/.ssh/id_ed25519.pub" "$(pub id_ed25519)")" "$(SSHFN=failing_ssh picked)"

# setup.sh marks the instance as its own (`blackup update` then refuses),
# remove.sh takes the mark away; dry runs with fake build and download tools
mkdir -p "$T/tools" "$T/cache/blackup-hub"
for c in make curl tar sha256sum ssh; do printf '#!/bin/sh\nexit 0\n' >"$T/tools/$c"; done
chmod +x "$T/tools/"*
: >"$T/cache/blackup-hub/$ST_NAME.tar.gz"
dry() { PATH=$T/tools:$PATH XDG_CACHE_HOME=$T/cache bash "scripts/hub/$1.sh" blackup@hub.invalid --dry-run 2>&1; }
# shellcheck disable=SC2016 # text of the remote script
check "setup.sh leaves the mark" 1 "$(dry setup | grep -cF 'echo scripts/hub/setup.sh >"$(dirname "$cfg")/managed-by"')"
check "remove.sh removes the mark" 1 "$(dry remove | grep -c '\.config/blackup/managed-by')"

# setup.sh and the device name: only --name renames an existing hub. The
# Python part of the dry run runs here on a config of our own.
named() { # <config or empty> [setup.sh options…]: device_name afterwards
  local cfg=$T/named.json
  rm -f "$cfg"
  [ -z "$1" ] || printf '%s\n' "$1" >"$cfg"
  shift
  PATH=$T/tools:$PATH XDG_CACHE_HOME=$T/cache bash scripts/hub/setup.sh blackup@hub.invalid --dry-run "$@" 2>&1 |
    sed -n "/<<'__PY__'\$/,/^__PY__\$/p" | sed '1d;$d' >"$T/config.py"
  python3 "$T/config.py" "$cfg" /x/syncthing
  python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["device_name"])' "$cfg"
}
check "new config: default name" hub "$(named '')"
check "new test config: default name" hub-test "$(named '' --instance test)"
check "existing config keeps its name" home-server "$(named '{"device_name": "home-server"}')"
check "existing config without a name: default" hub "$(named '{"restore_dir": "/x"}')"
check "--name renames" desktop "$(named '{"device_name": "home-server"}' --name desktop)"
check "--name on a new config" desktop "$(named '' --name desktop)"

echo "lib_test.sh: $pass passed, $fails failed"
[ "$fails" = 0 ]
