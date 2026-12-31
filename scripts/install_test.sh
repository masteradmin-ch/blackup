#!/usr/bin/env bash
# Tests scripts/install.sh against a fake release directory (no network).
set -euo pipefail
cd "$(dirname "$0")/.."
script=$PWD/scripts/install.sh
fail() { echo "FAIL: $*" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

make_release() { # <dir>
  local d=$1
  mkdir -p "$d"
  printf '#!/bin/sh\necho "blackup test"\n' >"$d/blackup-linux-amd64"
  printf 'fake appimage\n' >"$d/blackup-gui-linux-amd64.AppImage"
  printf '[Service]\nExecStart=@BINDIR@/blackup daemon\n' >"$d/blackup.service.in"
  printf '[Desktop Entry]\nType=Application\nName=blackup\nExec=@EXEC@\nIcon=@ICON@\n' >"$d/blackup-gui.desktop.in"
  printf 'png' >"$d/blackup-gui.png"
  (cd "$d" && sha256sum blackup-linux-amd64 blackup-gui-linux-amd64.AppImage blackup.service.in blackup-gui.desktop.in blackup-gui.png >SHA256SUMS)
}

# fake systemctl that records its calls; "show-environment" succeeds = systemd present
mkdir -p "$work/fakebin"
cat >"$work/fakebin/systemctl" <<'EOF'
#!/bin/sh
echo "$*" >>"$FAKE_SYSTEMCTL_LOG"
case "$*" in *is-enabled*) echo "${FAKE_SYSTEMCTL_STATE:-enabled}"; [ "${FAKE_SYSTEMCTL_STATE:-enabled}" != disabled ] || exit 1; exit 0 ;; esac
case "$*" in *"$FAKE_SYSTEMCTL_FAIL"*) [ -n "$FAKE_SYSTEMCTL_FAIL" ] && exit 1 ;; esac
exit 0
EOF
chmod +x "$work/fakebin/systemctl"

# stand-ins for the checks at the end of an installation, so that no test
# depends on what this machine has
cat >"$work/fakebin/syncthing" <<'EOF'
#!/bin/sh
echo "${FAKE_ST_OUT-syncthing v2.1.3 \"Hafnium Hornet\" (go1.26 linux-amd64)}"
EOF
cat >"$work/fakebin/ldd" <<'EOF'
#!/bin/sh
case "${FAKE_LDD_OUT-}" in
  musl) printf 'musl libc (x86_64)\nVersion 1.2.5\n' >&2; exit 1 ;;
  '') echo "ldd (GNU libc) 2.39" ;;
  *) echo "$FAKE_LDD_OUT" ;;
esac
EOF
chmod +x "$work/fakebin/syncthing" "$work/fakebin/ldd"

run() { # <home> <args…>
  local h=$1
  shift
  HOME=$h XDG_CONFIG_HOME=$h/.config XDG_DATA_HOME=$h/.local/share PATH=$work/fakebin:$PATH \
    FAKE_SYSTEMCTL_LOG=$h/systemctl.log bash "$script" "$@"
}

# 1. full install with systemd
rel=$work/rel
make_release "$rel"
h1=$work/h1
mkdir -p "$h1"
BLACKUP_INSTALL_NO_FUSE=0 run "$h1" --from "$rel" >/dev/null || fail "install failed"
[ -x "$h1/.local/bin/blackup" ] || fail "blackup not installed executable"
[ -x "$h1/.local/bin/blackup-gui" ] || fail "gui not installed executable"
grep -q "ExecStart=$h1/.local/bin/blackup daemon" "$h1/.config/systemd/user/blackup.service" || fail "unit BINDIR not replaced"
grep -q "^Exec=$h1/.local/bin/blackup-gui$" "$h1/.local/share/applications/blackup-gui.desktop" || fail "desktop entry Exec wrong"
grep -q "^Icon=$h1/.local/share/icons/hicolor/128x128/apps/blackup-gui.png$" "$h1/.local/share/applications/blackup-gui.desktop" || fail "desktop entry Icon wrong"
grep -q "restart blackup" "$h1/systemctl.log" || fail "daemon not restarted"
grep -q " enable blackup" "$h1/systemctl.log" || fail "first install did not enable the unit"
# update: an enabled unit stays enabled; one the user disabled is not re-enabled (SR-M9a)
: >"$h1/systemctl.log"
BLACKUP_INSTALL_NO_FUSE=0 FAKE_SYSTEMCTL_STATE=enabled run "$h1" --from "$rel" >/dev/null || fail "update failed"
grep -q " enable blackup" "$h1/systemctl.log" || fail "update did not keep the unit enabled"
: >"$h1/systemctl.log"
out=$(BLACKUP_INSTALL_NO_FUSE=0 FAKE_SYSTEMCTL_STATE=disabled run "$h1" --from "$rel" 2>&1) || fail "update with disabled unit failed"
! grep -q " enable blackup" "$h1/systemctl.log" || fail "update re-enabled a disabled unit"
grep -q "restart blackup" "$h1/systemctl.log" || fail "update of a disabled unit did not restart the daemon"
echo "$out" | grep -q "left that way" || fail "disabled unit: message missing"

# first install while the unit state reads disabled (new unit file): still enabled
h1b=$work/h1b
mkdir -p "$h1b"
BLACKUP_INSTALL_NO_FUSE=0 FAKE_SYSTEMCTL_STATE=disabled run "$h1b" --from "$rel" >/dev/null || fail "first install (state disabled) failed"
grep -q " enable blackup" "$h1b/systemctl.log" || fail "first install with state disabled did not enable the unit"

# a masked unit stays masked (symlink to /dev/null kept), no enable, no restart
h1c=$work/h1c
mkdir -p "$h1c/.config/systemd/user"
ln -s /dev/null "$h1c/.config/systemd/user/blackup.service"
out=$(BLACKUP_INSTALL_NO_FUSE=0 FAKE_SYSTEMCTL_STATE=masked run "$h1c" --from "$rel" 2>&1) || fail "install with masked unit failed"
[ "$(readlink "$h1c/.config/systemd/user/blackup.service")" = /dev/null ] || fail "masked unit was overwritten"
! grep -qE " (enable|restart) blackup" "$h1c/systemctl.log" || fail "masked unit was enabled or restarted"
echo "$out" | grep -q "masked" || fail "masked unit: message missing"
[ -x "$h1c/.local/bin/blackup" ] || fail "masked unit: binary not installed"

# an unusual $HOME does not break a default install (only an explicit --prefix is held to the Exec set)
h1d="$work/home(odd)#x"
mkdir -p "$h1d"
BLACKUP_INSTALL_NO_FUSE=0 run "$h1d" --from "$rel" >/dev/null || fail "default install below an unusual HOME failed"
[ -x "$h1d/.local/bin/blackup" ] || fail "unusual HOME: blackup missing"
[ "$(stat -c %a "$h1/.local/bin/blackup")" = 755 ] || fail "wrong mode"

# an interrupted `blackup update` is settled by an installation, but not by a test one
mark=$h1/.local/state/blackup/update/previous/update.json
mkdir -p "${mark%/*}"
echo '{}' >"$mark"
run "$h1" --from "$rel" --prefix "$h1/pfx" >/dev/null || fail "install below a test prefix failed"
[ -e "$mark" ] || fail "a test install removed the mark of the real one"
XDG_STATE_HOME='' run "$h1" --from "$rel" >/dev/null || fail "install after an interrupted update failed"
[ ! -e "$mark" ] || fail "the mark of an interrupted update is still there"

# 2. tampered file: nothing installed, exit 1
rel2=$work/rel2
make_release "$rel2"
echo tampered >>"$rel2/blackup-linux-amd64"
h2=$work/h2
mkdir -p "$h2"
run "$h2" --from "$rel2" >/dev/null 2>&1 && rc=0 || rc=$?
[ "$rc" = 1 ] || fail "tampered release: exit $rc, want 1"
[ ! -e "$h2/.local/bin/blackup" ] || fail "something was installed despite a bad checksum"

# 3. file missing from SHA256SUMS: refused
rel3=$work/rel3
make_release "$rel3"
sed -i '/AppImage/d' "$rel3/SHA256SUMS"
h3=$work/h3
mkdir -p "$h3"
out=$(run "$h3" --from "$rel3" 2>&1) && rc=0 || rc=$?
[ "$rc" = 1 ] || fail "unlisted file: exit $rc, want 1"
echo "$out" | grep -q "not listed in SHA256SUMS" || fail "unlisted file: message missing"
[ ! -e "$h3/.local/bin/blackup" ] || fail "unlisted file: something was installed"

# 4. --no-gui installs only the daemon
h4=$work/h4
mkdir -p "$h4"
run "$h4" --from "$rel" --no-gui >/dev/null || fail "--no-gui failed"
[ -x "$h4/.local/bin/blackup" ] || fail "--no-gui: blackup missing"
[ ! -e "$h4/.local/bin/blackup-gui" ] || fail "--no-gui installed the gui"

# 5. no FUSE: the desktop entry runs the AppImage extracted
h5=$work/h5
mkdir -p "$h5"
BLACKUP_INSTALL_NO_FUSE=1 run "$h5" --from "$rel" >/dev/null || fail "no-fuse install failed"
grep -q "^Exec=env APPIMAGE_EXTRACT_AND_RUN=1 $h5/.local/bin/blackup-gui$" "$h5/.local/share/applications/blackup-gui.desktop" || fail "no-fuse Exec wrong"

# 5b. FUSE present: plain Exec
h6=$work/h6
mkdir -p "$h6"
BLACKUP_INSTALL_NO_FUSE=0 run "$h6" --from "$rel" >/dev/null || fail "fuse install failed"
grep -q "^Exec=$h6/.local/bin/blackup-gui$" "$h6/.local/share/applications/blackup-gui.desktop" || fail "fuse Exec wrong"

# 6. usage errors exit 2
run "$h5" --bogus >/dev/null 2>&1 && rc=0 || rc=$?
[ "$rc" = 2 ] || fail "unknown option: exit $rc, want 2"
run "$h5" --version 1.2.3 >/dev/null 2>&1 && rc=0 || rc=$?
[ "$rc" = 2 ] || fail "bad --version: exit $rc, want 2"
run "$h5" --version "v1.2.3/../x" >/dev/null 2>&1 && rc=0 || rc=$?
[ "$rc" = 2 ] || fail "--version with a path: exit $rc, want 2"
run "$h5" --version -x >/dev/null 2>&1 && rc=0 || rc=$?
[ "$rc" = 2 ] || fail "option-like --version: exit $rc, want 2"

# 7. unsafe paths are refused with exit 2 and nothing is installed
for bad in "$work/with space" "$work/pipe|x" "$work/amp&x" "$work/back\\slash" "$work/pct%x" "$work/quo\"te" "$work/sq'x" "$work/dollar\$x" "$work/semi;x" "$work/bt\`x" "$work/lt<x" "$work/gt>x" "$work/tilde~x" "$work/q?x" "$work/star*x" "$work/hash#x" "$work/par(x" "$work/par)x"; do
  run "$h5" --from "$rel" --prefix "$bad" >/dev/null 2>&1 && rc=0 || rc=$?
  [ "$rc" = 2 ] || fail "unsafe prefix '$bad': exit $rc, want 2"
done
[ ! -e "$work/with space" ] || fail "unsafe prefix: directory created"

# 8. custom --prefix leaves systemd alone; so does --no-service
h8=$work/h8
mkdir -p "$h8"
BLACKUP_INSTALL_NO_FUSE=0 run "$h8" --from "$rel" --prefix "$h8/pfx" >/dev/null || fail "custom prefix install failed"
[ -x "$h8/pfx/bin/blackup" ] || fail "custom prefix: blackup missing"
[ ! -e "$h8/systemctl.log" ] || fail "custom prefix touched systemctl"
[ ! -e "$h8/.config/systemd/user/blackup.service" ] || fail "custom prefix wrote the unit"
# ... and never touches the real menu entry or icon (deferred T93): they go below the prefix
[ ! -e "$h8/.local/share/applications/blackup-gui.desktop" ] || fail "custom prefix wrote the real menu entry"
[ ! -e "$h8/.local/share/icons/hicolor/128x128/apps/blackup-gui.png" ] || fail "custom prefix wrote the real icon"
grep -q "^Exec=$h8/pfx/bin/blackup-gui$" "$h8/pfx/share/applications/blackup-gui.desktop" || fail "custom prefix: menu entry not below the prefix"
grep -q "^Icon=$h8/pfx/share/icons/hicolor/128x128/apps/blackup-gui.png$" "$h8/pfx/share/applications/blackup-gui.desktop" || fail "custom prefix: icon not below the prefix"
h9=$work/h9
mkdir -p "$h9"
run "$h9" --from "$rel" --no-service >/dev/null || fail "--no-service failed"
[ ! -e "$h9/systemctl.log" ] || fail "--no-service touched systemctl"
[ -x "$h9/.local/bin/blackup" ] || fail "--no-service: blackup missing"

# 9. a failing restart is reported and exits 1
h10=$work/h10
mkdir -p "$h10"
out=$(FAKE_SYSTEMCTL_FAIL=restart run "$h10" --from "$rel" 2>&1) && rc=0 || rc=$?
[ "$rc" = 1 ] || fail "failed restart: exit $rc, want 1"
echo "$out" | grep -q "journalctl --user -u blackup" || fail "failed restart: hint missing"

# ... and still says what is missing, last: that is then the best hint
out=$(FAKE_ST_OUT='syncthing v1.27.2' FAKE_SYSTEMCTL_FAIL=restart run "$h10" --from "$rel" 2>&1) && rc=0 || rc=$?
[ "$rc" = 1 ] || fail "failed restart with old syncthing: exit $rc, want 1"
[[ $(echo "$out" | tail -n 1) == "Missing: Syncthing 2 (this system has 1.27.2)."* ]] || fail "failed restart: Missing line not last: $out"

# 9b. no systemd user session: a restart hint that says CLI and GUI find the
# daemon either way (v0.5.1 spec 3.4); systemctl is only asked, never used
h10b=$work/h10b
mkdir -p "$h10b"
out=$(FAKE_SYSTEMCTL_FAIL=show-environment run "$h10b" --from "$rel" 2>&1) || fail "no-systemd install failed"
echo "$out" | grep -q "no systemd user session: restart the daemon yourself" || fail "no-systemd: restart hint missing"
echo "$out" | grep -qF "CLI and GUI find the daemon with or without XDG_RUNTIME_DIR." || fail "no-systemd: socket hint missing"
! grep -qE " (enable|restart) blackup" "$h10b/systemctl.log" || fail "no-systemd: systemctl was used"

# 10. download with a fake curl; gh is never needed
cat >"$work/fakebin/gh" <<'EOF'
#!/bin/sh
echo "$*" >>"$HOME/gh.log"
exit 1
EOF
cat >"$work/fakebin/curl" <<'EOF'
#!/bin/sh
echo "$*" >>"$HOME/curl.log"
case "$*" in *"--proto =https --proto-redir =https"*) ;; *) echo "not limited to https" >&2; exit 99 ;; esac
out='' url=''
while [ $# -gt 0 ]; do
  case "$1" in -o) out=$2; shift ;; https://*) url=$1 ;; esac
  shift
done
[ -z "$FAKE_CURL_FAIL" ] || case "$url" in *"$FAKE_CURL_FAIL") echo part >"$out"; exit 22 ;; esac
case "$url" in
  */releases/latest) printf %s "$FAKE_LATEST" ;;
  *) cp "$FAKE_RELEASE/${url##*/}" "$out" ;;
esac
EOF
chmod +x "$work/fakebin/gh" "$work/fakebin/curl"
base=https://github.com/masteradmin-ch/blackup/releases
export FAKE_RELEASE=$rel FAKE_LATEST=$base/tag/v9.9.9 FAKE_CURL_FAIL=''

h11=$work/h11
mkdir -p "$h11"
run "$h11" >/dev/null || fail "download install failed"
grep -q "$base/download/v9.9.9/blackup-linux-amd64\$" "$h11/curl.log" || fail "latest tag not resolved"
[ -x "$h11/.local/bin/blackup-gui" ] || fail "download install: gui missing"
[ ! -e "$h11/gh.log" ] || fail "gh was called"

h12=$work/h12
mkdir -p "$h12"
run "$h12" --version v1.0.0 --no-gui >/dev/null || fail "--version install failed"
grep -q "$base/download/v1.0.0/" "$h12/curl.log" || fail "explicit tag not used"
! grep -qE "/latest|AppImage" "$h12/curl.log" || fail "--version --no-gui asked for more than it needs"

refused() { # <name> <message>: exit 1, the message, nothing installed
  local h=$work/refused-$1 out rc
  mkdir -p "$h"
  out=$(run "$h" 2>&1) && rc=0 || rc=$?
  [ "$rc" = 1 ] || fail "$1: exit $rc, want 1"
  echo "$out" | grep -q "$2" || fail "$1: message missing in: $out"
  [ ! -e "$h/.local/bin" ] || fail "$1: something was installed"
}
FAKE_CURL_FAIL=/latest refused offline "cannot find the latest release"
FAKE_LATEST=$base refused no-release "cannot find the latest release"
FAKE_LATEST=$base/tag/v1.0.0-rc.1 refused odd-tag "cannot find the latest release"
FAKE_LATEST='https://github.com/login?x=/v1.0.0;id' refused login-page "cannot find the latest release"
FAKE_CURL_FAIL=/blackup-gui.png refused broken-download "download of blackup-gui.png (v9.9.9) failed"
FAKE_RELEASE=$rel2 refused bad-sum "checksum mismatch"

# without curl: a clear message (a PATH with only what the script needs before)
mkdir -p "$work/nocurl" "$work/h13"
for c in bash mktemp rm; do ln -s "$(command -v "$c")" "$work/nocurl/$c"; done
out=$(HOME=$work/h13 PATH=$work/nocurl bash "$script" 2>&1) && rc=0 || rc=$?
[ "$rc" = 1 ] || fail "curl missing: exit $rc, want 1"
echo "$out" | grep -q "curl is needed" || fail "curl missing: message missing in: $out"

# 11. the last lines say what is missing; the installation succeeds all the same
guide=https://blackup.app/install/
# a PATH without any syncthing: only what the script needs
mkdir -p "$work/bare"
for c in bash cat cp grep sed sha256sum install mv rm mktemp dirname; do ln -s "$(command -v "$c")" "$work/bare/$c"; done
cp "$work/fakebin/ldd" "$work/fakebin/systemctl" "$work/bare/"

n=0
says() { # <name> <wanted last lines, empty: nothing to report> [args…]; H = home, PATHDIR = PATH
  local name=$1 want=$2 h out got
  shift 2
  n=$((n + 1))
  h=${H:-$work/says$n}
  mkdir -p "$h"
  out=$(HOME=$h XDG_CONFIG_HOME=$h/.config XDG_DATA_HOME=$h/.local/share PATH=${PATHDIR:-$work/fakebin:$PATH} \
    FAKE_SYSTEMCTL_LOG=$h/systemctl.log bash "$script" --from "$rel" "$@" 2>&1) || fail "$name: exit $?, want 0: $out"
  [ -x "$h/.local/bin/blackup" ] || fail "$name: not installed"
  got=$(echo "$out" | grep -E '^(Missing|Syncthing|The window)' || true)
  [ "$got" = "$want" ] || fail "$name: want '$want', got '$got' in: $out"
  [ -z "$want" ] || [ "$(echo "$out" | tail -n "$(echo "$want" | wc -l)")" = "$want" ] || fail "$name: not the last lines: $out"
}

none="Missing: Syncthing 2 (blackup does not start without it). See $guide"
old="Missing: Syncthing 2 (this system has 1.27.2). See $guide"
unread="Syncthing: its version could not be read; blackup needs Syncthing 2. See $guide"
says st-ok ''
PATHDIR=$work/bare says st-missing "$none"
FAKE_ST_OUT='syncthing v1.27.2 "Gold Grasshopper"' says st-old "$old"
FAKE_ST_OUT='something else' says st-unreadable "$unread"
FAKE_ST_OUT='' says st-silent "$unread"
FAKE_ST_OUT='syncthing v10.0.0' says st-newer ''

# the program named in the configuration counts, as for the daemon
configured() { # <home> <syncthing_path>
  mkdir -p "$1/.config/blackup"
  printf '{\n  "device_name": "desktop",\n  "syncthing_path": "%s"\n}\n' "$2" >"$1/.config/blackup/config.json"
}
printf '#!/bin/sh\necho "syncthing v1.27.2"\n' >"$work/st1"
printf '#!/bin/sh\necho "syncthing v2.1.3"\n' >"$work/st2"
chmod +x "$work/st1" "$work/st2"
configured "$work/cfg-new" "$work/st2"
H=$work/cfg-new PATHDIR=$work/bare says configured-only ''
configured "$work/cfg-old" "$work/st1"
H=$work/cfg-old says configured-before-path "$old"
configured "$work/cfg-gone" "$work/nowhere/syncthing"
H=$work/cfg-gone says configured-gone "$none"

window='The window needs glibc 2.39, this system has'
FAKE_LDD_OUT='ldd (Debian GLIBC 2.36-9+deb12u9) 2.36' says glibc-old "$window 2.36. The command line works."
FAKE_LDD_OUT='ldd (Ubuntu GLIBC 2.39-0ubuntu8.3) 2.39' says glibc-enough ''
FAKE_LDD_OUT='ldd (GNU libc) 2.41' says glibc-newer ''
FAKE_LDD_OUT=musl says musl "$window musl. The command line works."
FAKE_LDD_OUT='what' says glibc-unreadable "The window needs glibc 2.39; the version of this system could not be read. The command line works."
FAKE_LDD_OUT=musl says no-window '' --no-gui
FAKE_LDD_OUT=musl FAKE_ST_OUT='syncthing v1.27.2' says both "$old
$window musl. The command line works."
mkdir -p "$work/masked/.config/systemd/user"
ln -s /dev/null "$work/masked/.config/systemd/user/blackup.service"
H=$work/masked FAKE_SYSTEMCTL_STATE=masked FAKE_ST_OUT='syncthing v1.27.2' says masked "$old"

echo "install_test.sh: OK"
