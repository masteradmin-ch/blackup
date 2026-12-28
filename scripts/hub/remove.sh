#!/usr/bin/env bash
# Removes a hub installation: stops and deletes the service and the
# binaries. Data is only deleted with --purge (asks first):
# exactly the pool folders this instance knows, plus its config and state.
# The test instance always deletes ~/.blackup-test-home and ~/blackup-test.
# Firewall rules, linger and the user itself are not touched (no sudo needed
# here): use create-service-user.sh --remove for those.
#
#   scripts/hub/remove.sh <ssh-target> [--jump <host>] [--instance prod|test] [--purge] [--dry-run]
set -euo pipefail
self=$(readlink -f "$0")
cd "$(dirname "$self")/../.."
usage() { sed -n '2,9p' "$self" | sed 's/^# \{0,1\}//' >&2; exit 2; }
# shellcheck source=scripts/hub/lib.sh
. scripts/hub/lib.sh
parse_args "$@"

# list_pool_folders prints (on the hub) the folder of every pool this prod
# instance knows, one per line as "<real path>" or "<real path><TAB><note>".
# Runs while the daemon still lives: the daemon (`pool list --json`) and the
# persisted state (~/.local/state/blackup/state.json, also readable when the
# daemon is down or broken) are both asked, the union is printed. Paths are
# resolved with realpath (a symlinked parent cannot escape $HOME); only real
# paths strictly below the real $HOME are printed, anything else is reported
# on stderr and never deleted. XDG_* variables are ignored on purpose:
# setup.sh installs the instance at the fixed default locations, and the
# purge deletes exactly those.
list_pool_folders() {
  printf '%s\n' "$(env_prelude)
python3 - \"\$BK\" <<'__PY__'
import json, os, subprocess, sys
bk = sys.argv[1]
home = os.path.realpath(os.path.expanduser('~'))
state = os.path.join(home, '.local', 'state', 'blackup', 'state.json')
config = os.path.join(home, '.config', 'blackup', 'config.json')
paths, sources = set(), []
try:
    out = subprocess.run([bk, 'pool', 'list', '--json'], capture_output=True, text=True, timeout=30)
    if out.returncode == 0:
        paths.update(p['path'] for p in json.loads(out.stdout) if p.get('path'))
        sources.append('daemon')
except Exception as e:
    print('pool list failed: %s' % e, file=sys.stderr)
try:
    with open(state) as f:
        paths.update(p['path'] for p in json.load(f).get('pools') or [] if p.get('path'))
    sources.append('state.json')
except FileNotFoundError:
    pass
if not sources:
    sys.exit('neither the daemon nor ' + state + ' could list the pools; refusing to guess')
default = os.path.join(home, 'blackup')
try:
    with open(config) as f:
        default = json.load(f).get('default_pool_dir') or default
except FileNotFoundError:
    pass
default = os.path.realpath(default)
for p in sorted(paths):
    if not os.path.isabs(p) or any(c in p for c in '\t\n'):
        print('skipped (not an absolute path): %r' % p, file=sys.stderr)
        continue
    r = os.path.realpath(p)
    if not r.startswith(home + '/'):
        print('skipped (not below %s): %r -> %r' % (home, p, r), file=sys.stderr)
        continue
    if r.startswith(default + '/'):
        print(r)
    else:
        print('%s\t(outside %s, joined with --path)' % (r, default))
print('sources: ' + ', '.join(sources), file=sys.stderr)
__PY__"
}

purge=''
if [ "$INSTANCE" = test ]; then
  # shellcheck disable=SC2016 # expands on the hub
  purge='rm -rf "$HOME/.blackup-test-home" "$HOME/blackup-test"'
elif [ "$PURGE" = 1 ]; then
  folders=()
  if [ "$DRY_RUN" = 1 ]; then
    remote "$(list_pool_folders)"
    folders=('<pool-folder>')
  else
    log "pool folders of the blackup instance on $TARGET"
    out=$(remote "$(list_pool_folders)") || die "could not list the pool folders; nothing was changed"
    lines=()
    if [ -n "$out" ]; then mapfile -t lines <<<"$out"; fi
    for l in "${lines[@]}"; do folders+=("${l%%$'\t'*}"); printf '  %s\n' "${l/$'\t'/ }"; done
    if [ ${#lines[@]} -eq 0 ]; then echo "  (no pool folders)"; fi
    echo "  plus config and state: ~/.config/blackup ~/.local/state/blackup"
    read -r -p "Delete these folders on $TARGET (pool data, config, state)? Type yes: " ok
    [ "$ok" = yes ] || die "aborted"
  fi
  # shellcheck disable=SC2016 # expands on the hub
  purge='rm -rf "$HOME/.config/blackup" "$HOME/.local/state/blackup"'
  # shellcheck disable=SC2016 # expands on the hub
  purge+=$'\nrhome=$(realpath "$HOME")'
  for f in "${folders[@]}"; do
    # re-resolved on the hub right before deleting: must still be below the real $HOME
    q=$(printf %q "$f")
    purge+=$'\n'"r=\$(realpath -m -- $q); case \"\$r\" in \"\$rhome\"/?*) rm -rf -- \"\$r\" ;; *) printf 'skipped (not below %s): %s -> %s\\n' \"\$rhome\" $q \"\$r\" >&2 ;; esac"
  done
  # shellcheck disable=SC2016 # expands on the hub
  purge+=$'\nrmdir "$HOME/blackup" 2>/dev/null || true'
fi
remote "$(env_prelude)
systemctl --user disable --now $UNIT 2>/dev/null || true
rm -f \$HOME/.config/systemd/user/$UNIT.service
systemctl --user daemon-reload
rm -f \$HOME/$BIN_REL/blackup \$HOME/$BIN_REL/syncthing \$HOME/${CONFIG_REL%/*}/managed-by
$purge
echo 'removed. Firewall rules, linger and the user itself: scripts/hub/create-service-user.sh <admin-target> --instance $INSTANCE --remove [--purge]'"
