#!/usr/bin/env bash
# Tests the wiring of scripts/hub/create-service-user.sh (run by `make test`):
# the real script runs end to end with --jump, but ssh, sudo, getent, id,
# useradd & co. are fakes in a temporary directory, the "hub" is a local
# bash -s, and /proc and the linger directory are fakes (the fake ssh points
# PROC and LINGER_DIR of the remote script at them). The fake sudo runs only
# the fakes and bash, never a real privileged command.
set -euo pipefail
cd "$(dirname "$(readlink -f "$0")")/../.."
REPO=$PWD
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
has() { # <name> <needle> <haystack>
  if [[ $3 == *"$2"* ]]; then
    pass=$((pass + 1))
  else
    fails=$((fails + 1))
    printf 'FAIL %s\n  missing: %q\n  in: %s\n' "$1" "$2" "$3" >&2
  fi
}
lacks() { # <name> <needle> <haystack>
  if [[ $3 != *"$2"* ]]; then
    pass=$((pass + 1))
  else
    fails=$((fails + 1))
    printf 'FAIL %s\n  unexpected: %q\n  in: %s\n' "$1" "$2" "$3" >&2
  fi
}

# setup: a fresh fake world in $F
setup() {
  F=$(mktemp -d)
  export F
  mkdir -p "$F/bin" "$F/proc" "$F/linger" "$F/home/.ssh" "$F/users"
  printf '%s\n' 'root:x:0:0:root:/root:/bin/bash' 'admin:x:1000:1000::/home/admin:/bin/bash' >"$F/passwd"
  printf '%s\n' 'root:x:0:' 'admin:x:1000:' >"$F/group"
  key docker_key
  key id_ed25519
  printf '%s\n' \~/.ssh/docker_key \~/.ssh/id_ed25519 >"$F/identityfiles" # as ssh -G prints them
  pub docker_key >"$F/login-key" # the key ssh offers when logging in
  proc 1 0 0 /init.scope
  proc 500 1000 1000 /user.slice/user-1000.slice/session-1.scope
  proc 600 1001 1001 /system.slice/docker-joplin.scope # a container as 1001
  proc 601 2001 2000 /system.slice/docker-other.scope  # UID 2001, GID 2000

  cat >"$F/bin/ssh" <<'EOF'
#!/usr/bin/env bash
# ssh -G <dest>: the IdentityFile list; ssh -T <host> 'bash -s' (also the
# hop to the hub): runs stdin locally; ssh -T <host> <other cmd>: runs it
# locally; ssh -o BatchMode=yes … <dest> true: the login test, it gets in
# if the user's authorized_keys holds the key in $F/login-key
case $1 in
  -G) echo "user ${2%@*}"; sed 's/^/identityfile /' "$F/identityfiles" ;;
  -T) echo "ssh $2 $3" >>"$F/log"
      if [ "$3" = 'bash -s' ] || [[ $3 == "ssh -T "*" 'bash -s'" ]]; then
        sed -e "s|^PROC=/proc\$|PROC=$F/proc|" -e "s|^LINGER_DIR=.*|LINGER_DIR=$F/linger|" | bash -s
      else
        bash -c "$3"
      fi ;;
  -o) dest=${*: -2:1}
      echo "login $*" >>"$F/log"
      grep -qF "$(cat "$F/login-key")" "$F/users/${dest%@*}/.ssh/authorized_keys" 2>/dev/null ;;
  *) exit 97 ;;
esac
EOF
  cat >"$F/bin/sudo" <<'EOF'
#!/usr/bin/env bash
[ "$*" = "-n true" ] && exit 0
if [ "$1" = -u ]; then
  u=$2; shift 2
  [ "$1" = -H ] && shift
  [ "$1" = sudo ] && exit 1 # the service user has no sudo
  export HOME=$F/users/$u
  mkdir -p "$HOME"
fi
echo "sudo $1 ${2:-} ${3:-}" | cut -c1-60 >>"$F/log"
case $1 in
  bash) exec bash "${@:2}" ;;
  groupadd | useradd | userdel | groupdel | passwd | loginctl | ufw | chown) exec "$F/bin/$1" "${@:2}" ;;
  *) echo "fake sudo: refusing $1" >&2; exit 97 ;;
esac
EOF
  cat >"$F/bin/getent" <<'EOF'
#!/usr/bin/env bash
if [ $# = 1 ]; then cat "$F/$1"; else grep "^$2:" "$F/$1"; fi
EOF
  cat >"$F/bin/id" <<'EOF'
#!/usr/bin/env bash
case $1 in -u) f=3 n=$2 ;; -g) f=4 n=$2 ;; -nG) f=G n=$2 ;; *) f=X n=$1 ;; esac
l=$(grep "^$n:" "$F/passwd") || { echo "id: '$n': no such user" >&2; exit 1; }
case $f in 3 | 4) cut -d: -f$f <<<"$l" ;; G) echo "$n" ;; X) echo "uid=$(cut -d: -f3 <<<"$l")($n)" ;; esac
EOF
  cat >"$F/bin/groupadd" <<'EOF'
#!/usr/bin/env bash
echo "groupadd $*" >>"$F/log"; echo "$3:x:$2:" >>"$F/group"
EOF
  cat >"$F/bin/useradd" <<'EOF'
#!/usr/bin/env bash
echo "useradd $*" >>"$F/log"
[ -e "$F/useradd-fails" ] && { echo "useradd: failed" >&2; exit 1; }
n=${!#}; echo "$n:x:$2:$4:blackup service user:/home/$n:/bin/bash" >>"$F/passwd"
EOF
  cat >"$F/bin/userdel" <<'EOF'
#!/usr/bin/env bash
echo "userdel $*" >>"$F/log"; n=${!#}; sed -i "/^$n:/d" "$F/passwd"; sed -i "/^$n:/d" "$F/group"
EOF
  cat >"$F/bin/groupdel" <<'EOF'
#!/usr/bin/env bash
echo "groupdel $*" >>"$F/log"; sed -i "/^$1:/d" "$F/group"
EOF
  cat >"$F/bin/passwd" <<'EOF'
#!/usr/bin/env bash
[ "$1" = -S ] && { echo "$2 L 2026-10-10 0 99999 7 -1"; exit 0; }
echo "passwd $*" >>"$F/log"
EOF
  cat >"$F/bin/loginctl" <<'EOF'
#!/usr/bin/env bash
echo "loginctl $*" >>"$F/log"
case $1 in
  enable-linger) touch "$F/linger/$2" ;;
  disable-linger) rm -f "$F/linger/$2" ;;
  terminate-user) # the user's own processes end, nothing else
    uid=$(grep "^$2:" "$F/passwd" | cut -d: -f3)
    for d in "$F"/proc/*; do
      if grep -q "^0::/user.slice/user-$uid.slice/" "$d/cgroup" && [ ! -e "$d/stuck" ]; then rm -rf "$d"; fi
    done ;;
esac
EOF
  cat >"$F/bin/ufw" <<'EOF'
#!/usr/bin/env bash
echo "Status: inactive"
EOF
  cat >"$F/bin/chown" <<'EOF'
#!/usr/bin/env bash
echo "chown $*" >>"$F/log"
EOF
  chmod +x "$F"/bin/*
  : >"$F/log"
}

key() { # <name> [passphrase]: a real key pair in the fake ~/.ssh
  rm -f "$F/home/.ssh/$1" "$F/home/.ssh/$1.pub"
  ssh-keygen -q -t ed25519 -N "${2:-}" -C alex@laptop -f "$F/home/.ssh/$1" </dev/null >/dev/null
}
pub() { cut -d' ' -f1,2 "$F/home/.ssh/$1.pub"; } # type and key, no comment
ak() { cut -d' ' -f1,2 "$F/users/blackup-test/.ssh/authorized_keys"; }

proc() { # <pid> <uid> <gid> <cgroup>
  mkdir -p "$F/proc/$1"
  printf 'Name:\tx\nUid:\t%s\t%s\t%s\t%s\nGid:\t%s\t%s\t%s\t%s\nGroups:\t\n' "$2" "$2" "$2" "$2" "$3" "$3" "$3" "$3" >"$F/proc/$1/status"
  printf '0::%s\n' "$4" >"$F/proc/$1/cgroup"
}

user() { # <name> <id>: an account as create-service-user.sh leaves it
  echo "$1:x:$2:$2:blackup service user:/home/$1:/bin/bash" >>"$F/passwd"
  echo "$1:x:$2:" >>"$F/group"
}

run() { # <args…>: runs the script, output in $out, exit code in $rc
  rc=0
  out=$(cd "$REPO" && env HOME="$F/home" PATH="$F/bin:$PATH" \
    scripts/hub/create-service-user.sh admin@hub.example --jump laptop --instance test "$@" 2>&1) || rc=$?
  log=$(cat "$F/log")
}

# --- new user: free ID, key from ssh -G on the jump host
setup
run
check "new: exit" 0 "$rc"
has "new: key from ssh -G on the jump host" "key for blackup-test: laptop:$F/home/.ssh/docker_key.pub" "$out"
has "new: ID announced" "UID/GID for blackup-test: 2002" "$out"
has "new: groupadd" "groupadd --gid 2002 blackup-test" "$log"
has "new: useradd" "useradd --uid 2002 --gid 2002 --create-home --shell /bin/bash --comment blackup service user blackup-test" "$log"
has "new: hub reached through the jump host" "ssh laptop ssh -T admin@hub.example 'bash -s'" "$log"
check "new: authorized_keys" "$(pub docker_key)" "$(ak)"
has "new: login test" "login test: blackup-test@hub.example from laptop: ok" "$out"
has "new: login test from the jump host" "ssh laptop ssh -o BatchMode=yes -o ConnectTimeout=10 blackup-test@hub.example true" "$log"
has "new: linger" "ok: Linger=yes" "$out"
lacks "new: never a real command" "refusing" "$out"
rm -rf "$F"

# --- second run on that user, nothing foreign: passes
setup
user blackup-test 2002
proc 700 2002 2002 /user.slice/user-2002.slice/user@2002.service/init.scope
run
check "existing ok: exit" 0 "$rc"
lacks "existing ok: no useradd" "useradd" "$log"
rm -rf "$F"

# --- existing user sharing its UID with a container: refused
setup
user blackup-test 1001
run
check "collision: exit" 1 "$rc"
has "collision: message" "UID/GID collision" "$out"
has "collision: process listed" "600 foreign /system.slice/docker-joplin.scope" "$out"
has "collision: what to do" "remove the user with --remove" "$out"
has "collision: hint for non-containers" "cron job of blackup-test" "$out"
lacks "collision: no useradd" "useradd" "$log"
rm -rf "$F"

# --- --remove with that collision: removes, the container keeps running
setup
user blackup-test 1001
touch "$F/linger/blackup-test"
proc 700 1001 1001 /user.slice/user-1001.slice/user@1001.service/init.scope
run --remove
check "remove collision: exit" 0 "$rc"
has "remove collision: note" "note: UID/GID collision" "$out"
has "remove collision: container listed" "600 foreign /system.slice/docker-joplin.scope" "$out"
has "remove collision: userdel" "userdel blackup-test" "$log"
check "remove collision: container untouched, own process gone" "1 500 600 601" "$(for d in "$F"/proc/*; do echo "${d##*/}"; done | sort -n | paste -sd ' ')"
has "remove collision: removed" "removed blackup-test" "$out"
rm -rf "$F"

# --- existing group without user: refused
setup
echo 'blackup-test:x:3000:' >>"$F/group"
run
check "stray group: exit" 1 "$rc"
has "stray group: message" "group blackup-test exists without user blackup-test" "$out"
lacks "stray group: no groupadd" "groupadd" "$log"
rm -rf "$F"

# --- useradd fails: the new group is removed again
setup
touch "$F/useradd-fails"
run
check "useradd fails: exit" 1 "$rc"
has "useradd fails: groupdel" "groupdel blackup-test" "$log"
lacks "useradd fails: group gone" "blackup-test" "$(cat "$F/group")"
rm -rf "$F"

# --- E2E finding: the laptop's docker_key has no .pub, the user exists with
# the wrong key (id_ed25519 from the old fallback): a re-run derives the
# public key, adds it and keeps the old line
setup
user blackup-test 2002 # on docker 2000; here 2000 is a fake container's GID
mkdir -p "$F/users/blackup-test/.ssh"
cp "$F/home/.ssh/id_ed25519.pub" "$F/users/blackup-test/.ssh/authorized_keys"
docker_pub=$(pub docker_key)
rm "$F/home/.ssh/docker_key.pub"
run
check "no .pub: exit" 0 "$rc"
has "no .pub: derived" "key for blackup-test: laptop:$F/home/.ssh/docker_key (public key derived with ssh-keygen -y)" "$out"
check "no .pub: key added, old line kept" "$(pub id_ed25519)
$docker_pub" "$(ak)"
has "no .pub: login works now" "login test: blackup-test@hub.example from laptop: ok" "$out"
run
check "no .pub: second run idempotent" 2 "$(ak | wc -l)"
rm -rf "$F"

# --- login test fails (encrypted docker_key without .pub: the fallback key
# is installed, ssh offers docker_key): warning with --key hint, no failure
setup
key docker_key secret
pub docker_key >"$F/login-key"
rm "$F/home/.ssh/docker_key.pub"
run
check "login fails: exit" 0 "$rc"
has "login fails: fallback key named" "key for blackup-test: laptop:$F/home/.ssh/id_ed25519.pub" "$out"
has "login fails: warning" "warning: login test failed: ssh -o BatchMode=yes blackup-test@hub.example true from laptop" "$out"
has "login fails: --key hint" "Run this again with --key <pubkey-file>" "$out"
lacks "login fails: no ok" "login test: blackup-test@hub.example from laptop: ok" "$out"
rm -rf "$F"

# --- --key overrides ssh -G
setup
echo 'ssh-rsa AAAAgiven admin@pc' >"$F/given.pub"
run --key "$F/given.pub"
check "--key: exit" 0 "$rc"
has "--key: named" "key for blackup-test: $F/given.pub (--key)" "$out"
check "--key: authorized_keys" 'ssh-rsa AAAAgiven' "$(ak)"
has "--key: other key, login test warns" "warning: login test failed" "$out"
check "--key: still exit 0" 0 "$rc"
rm -rf "$F"

echo "create-service-user_test.sh: $pass passed, $fails failed"
[ "$fails" = 0 ]
