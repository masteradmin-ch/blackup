#!/usr/bin/env bash
# Installs or updates blackup (daemon + GUI) for the current user from a
# GitHub release. Run it on each device one after another (rolling update).
#
#   install.sh [--version vX.Y.Z] [--no-gui] [--no-service] [--from DIR] [--prefix DIR]
#
#   --version  release tag (default: the latest release)
#   --no-gui   daemon only (headless client)
#   --no-service  do not touch the systemd user unit or the daemon (implied by
#              a custom --prefix, so a test install never restarts your real daemon)
#              A custom --prefix also puts the menu entry and icon below DIR/share
#              instead of the real XDG data folder.
#   --from     use release files from DIR instead of downloading (offline, tests)
#   --prefix   install below DIR (default ~/.local)
#
# The hub is installed and updated with scripts/hub/setup.sh, never with
# this script.
#
# At the end it says what is missing (Syncthing 2; glibc for the window); it
# installs all the same.
#
# Needs: curl, sha256sum. No login, no root.
set -euo pipefail

url=https://github.com/masteradmin-ch/blackup/releases
tag_re='^v[0-9]+\.[0-9]+\.[0-9]+$'
prefix_given=0
version='' gui=1 service=1 from='' prefix=${HOME:?}/.local
default_prefix=$prefix

# get <curl args…>: https only, also after a redirect. A stalled download ends.
get() {
  curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 20 --speed-limit 1000 --speed-time 60 "$@"
}

usage() { sed -n '2,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//' >&2; exit 2; }

while [ $# -gt 0 ]; do
  case "$1" in
    --version)
      [ $# -ge 2 ] || usage
      [[ $2 =~ $tag_re ]] || { echo "--version must look like v1.2.3, got: $2" >&2; exit 2; }
      version=$2; shift 2 ;;
    --no-gui) gui=0; shift ;;
    --no-service) service=0; shift ;;
    --from) [ $# -ge 2 ] || usage; from=$2; shift 2 ;;
    --prefix) [ $# -ge 2 ] || usage; prefix=$2; prefix_given=1; shift 2 ;;
    -h | --help) usage ;;
    *) echo "unknown option: $1" >&2; usage ;;
  esac
done

bindir=$prefix/bin
datadir=${XDG_DATA_HOME:-$HOME/.local/share}
unitdir=${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user
# A custom prefix (test install) never touches the real menu entry, icon,
# unit or daemon.
if [ "$prefix" != "$default_prefix" ]; then
  service=0
  datadir=$prefix/share
fi

# These paths end up in a .desktop file and a systemd unit (and in sed
# replacements): refuse whitespace and \ & | % " in any of them. An explicit
# --prefix is also held to the reserved characters of the desktop entry Exec
# key; the default paths below $HOME / XDG_* are not (an unusual $HOME must
# not break a default install).
for path in "$bindir" "$datadir" "$unitdir"; do
  case $path in
    *[[:space:]\\\&\|%\"]*)
      echo "refusing path with whitespace or one of & \\ | % \" in it: $path" >&2
      exit 2 ;;
  esac
done
if [ "$prefix_given" = 1 ]; then
  case $prefix in
    *[\'\$\;\`\<\>\~\?\*\#\(\)]*)
      echo "refusing --prefix with one of ' \$ ; \` < > ~ ? * # ( ) in it: $prefix" >&2
      exit 2 ;;
  esac
fi

# report_missing: what keeps the installed blackup from working. Only says so;
# these are the last lines, also when the daemon did not restart.
report_missing() {
  local guide=https://blackup.app/install/ cfg st out major libc
  # the daemon takes the program its configuration names, else the one in PATH
  cfg=${XDG_CONFIG_HOME:-$HOME/.config}/blackup/config.json
  st=$(sed -n 's/.*"syncthing_path"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$cfg" 2>/dev/null) || st=''
  st=${st:-syncthing}
  if ! command -v "$st" >/dev/null 2>&1; then
    echo "Missing: Syncthing 2 (blackup does not start without it). See $guide"
  else
    out=$("$st" --version 2>/dev/null </dev/null) || out=''
    if [[ $out =~ v([0-9]+)\.[0-9]+\.[0-9]+ ]]; then
      major=${BASH_REMATCH[1]}
      [ "$((10#$major))" -ge 2 ] ||
        echo "Missing: Syncthing 2 (this system has ${BASH_REMATCH[0]#v}). See $guide"
    else
      echo "Syncthing: its version could not be read; blackup needs Syncthing 2. See $guide"
    fi
  fi

  [ "$gui" = 1 ] || return 0
  # glibc ends its first line with the version; musl says its name (exit 1)
  libc=$(ldd --version 2>&1) || true
  libc=${libc%%$'\n'*}
  if [[ $libc == *musl* ]]; then
    echo "The window needs glibc 2.39, this system has musl. The command line works."
  elif [[ $libc =~ \ ([0-9]+)\.([0-9]+)$ ]]; then
    major=$((10#${BASH_REMATCH[1]}))
    if [ "$major" -lt 2 ] || { [ "$major" = 2 ] && [ "$((10#${BASH_REMATCH[2]}))" -lt 39 ]; }; then
      echo "The window needs glibc 2.39, this system has ${libc##* }. The command line works."
    fi
  else
    echo "The window needs glibc 2.39; the version of this system could not be read. The command line works."
  fi
}

files=(blackup-linux-amd64 blackup.service.in)
if [ "$gui" = 1 ]; then
  files+=(blackup-gui-linux-amd64.AppImage blackup-gui.desktop.in blackup-gui.png)
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

if [ -n "$from" ]; then
  for f in "${files[@]}" SHA256SUMS; do
    cp "$from/$f" "$tmp/" 2>/dev/null || { echo "missing in $from: $f" >&2; exit 1; }
  done
else
  command -v curl >/dev/null || { echo "curl is needed to download the release" >&2; exit 1; }
  if [ -z "$version" ]; then
    # /releases/latest redirects to /releases/tag/<tag>
    latest=$(get -o /dev/null -w '%{url_effective}' "$url/latest") || latest=''
    version=${latest##*/}
    [[ $version =~ $tag_re ]] || { echo "cannot find the latest release (no network? try --version vX.Y.Z)" >&2; exit 1; }
  fi
  for f in "${files[@]}" SHA256SUMS; do
    get -o "$tmp/$f" "$url/download/$version/$f" || { echo "download of $f ($version) failed: nothing was installed" >&2; exit 1; }
  done
fi

# Every file we install must be listed in SHA256SUMS and match it.
for f in "${files[@]}"; do
  grep -qE "^[0-9a-f]{64}  $f\$" "$tmp/SHA256SUMS" || { echo "not listed in SHA256SUMS: $f" >&2; exit 1; }
done
(cd "$tmp" && grep -E "  ($(IFS='|'; echo "${files[*]//./\\.}"))\$" SHA256SUMS | sha256sum -c --quiet -) ||
  { echo "checksum mismatch: nothing was installed" >&2; exit 1; }

# Whatever an interrupted `blackup update` left to finish is settled now.
if [ "$prefix" = "$default_prefix" ]; then
  rm -f "${XDG_STATE_HOME:-$HOME/.local/state}/blackup/update/previous/update.json"
fi

# Atomic replace: a running daemon keeps its old file until it restarts.
place() { # <src> <dest> <mode>
  install -d "$(dirname "$2")"
  install -m "$3" "$1" "$2.new"
  mv -f "$2.new" "$2"
}

place "$tmp/blackup-linux-amd64" "$bindir/blackup" 755
echo "installed $bindir/blackup"

if [ "$gui" = 1 ]; then
  place "$tmp/blackup-gui-linux-amd64.AppImage" "$bindir/blackup-gui" 755
  icon=$datadir/icons/hicolor/128x128/apps/blackup-gui.png
  place "$tmp/blackup-gui.png" "$icon" 644
  exec_line=$bindir/blackup-gui
  # Without FUSE (e.g. in containers) an AppImage must unpack itself first.
  # BLACKUP_INSTALL_NO_FUSE=1 / 0 forces either case (tests); unset = look.
  no_fuse=${BLACKUP_INSTALL_NO_FUSE:-}
  [ -n "$no_fuse" ] || { [ -e /dev/fuse ] && no_fuse=0 || no_fuse=1; }
  if [ "$no_fuse" = 1 ]; then
    exec_line="env APPIMAGE_EXTRACT_AND_RUN=1 $exec_line"
  fi
  sed -e "s|@EXEC@|$exec_line|" -e "s|@ICON@|$icon|" "$tmp/blackup-gui.desktop.in" >"$tmp/blackup-gui.desktop"
  place "$tmp/blackup-gui.desktop" "$datadir/applications/blackup-gui.desktop" 644
  echo "installed $bindir/blackup-gui (menu entry: blackup; it adds its own autostart entry on first start)"
fi

if [ "$service" = 0 ]; then
  echo "systemd unit and daemon left alone (--no-service or custom --prefix)"
elif systemctl --user show-environment >/dev/null 2>&1; then
  # Enable on a first install; on an update respect a unit the user disabled
  # or masked (read the state before the file is replaced: a mask is a
  # symlink to /dev/null that placing the unit would overwrite).
  unit_new=0
  [ -e "$unitdir/blackup.service" ] || unit_new=1
  state=$(systemctl --user is-enabled blackup 2>/dev/null || true)
  case $state in
    masked*)
      echo "unit blackup is masked: left alone, the daemon was not restarted (unmask it with: systemctl --user unmask blackup)"
      report_missing
      exit 0 ;;
  esac
  sed "s|@BINDIR@|$bindir|" "$tmp/blackup.service.in" >"$tmp/blackup.service"
  place "$tmp/blackup.service" "$unitdir/blackup.service" 644
  systemctl --user daemon-reload
  if [ "$unit_new" = 0 ] && [ "$state" = disabled ]; then
    echo "unit blackup is disabled: left that way (enable it with: systemctl --user enable blackup)"
  else
    systemctl --user enable blackup >/dev/null
  fi
  systemctl --user restart blackup ||
    { echo "daemon failed to start, see: journalctl --user -u blackup" >&2; report_missing; exit 1; }
  echo "daemon restarted (systemd user unit blackup)"
else
  echo "no systemd user session: restart the daemon yourself, e.g."
  echo "  pkill -u \"\$(id -u)\" -f '^$bindir/blackup daemon'; nohup setsid $bindir/blackup daemon >>~/.local/state/blackup/daemon.log 2>&1 &"
  echo "or start it from the GUI (\"Start blackup\")."
  echo "CLI and GUI find the daemon with or without XDG_RUNTIME_DIR."
fi
report_missing
