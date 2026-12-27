#!/bin/bash
# make gui-desktop-e2e (spec §8): context, images, venv, one pytest run per
# distribution run and COUNT, compose projects always removed, time limit
# per distribution run (DESK_RUN_LIMIT_S).
set -euo pipefail
cd "$(dirname "$0")/../.."
APPIMAGE=${APPIMAGE:-bin/blackup-gui.AppImage}
DISTROS=${DESK_DISTROS:-fedora debian}
COUNT=${COUNT:-1}
K=${K:-}
LIMIT=${DESK_RUN_LIMIT_S:-2400}   # seconds per distribution run
for d in $DISTROS; do
  case $d in fedora|debian) ;; *) echo "error: DESK_DISTROS entry '$d' is not fedora or debian" >&2; exit 1 ;; esac
done
[ -f "$APPIMAGE" ] || {
  echo "error: $APPIMAGE is missing. The AppImage is built only in CI:" >&2
  echo "  gh workflow run gui.yml --ref <branch> -f appimage=true   # build the commit under test" >&2
  echo "  gh run download <run-id> -n appimage -D bin/ && mv bin/blackup*.AppImage bin/blackup-gui.AppImage" >&2
  exit 1; }
engine=$(python3 -I test/desk/engine.py detect)
cleanup() { python3 -I test/desk/engine.py cleanup || true; }
trap cleanup EXIT
trap 'exit 130' INT TERM
cleanup

run=out/desk-e2e/$(date -u +%Y%m%dT%H%M%SZ)
# which GUI build is tested: CI builds the branch it is dispatched on and the
# artifact carries no commit, so record the file and warn when it predates gui/
mkdir -p "$run"
sha=$(sha256sum "$APPIMAGE" | cut -d' ' -f1)
mtime=$(stat -c %Y "$APPIMAGE")
printf 'appimage %s\nsha256 %s\nmtime %s\nhead %s\n' "$APPIMAGE" "$sha" \
  "$(date -u -d "@$mtime" +%Y-%m-%dT%H:%M:%SZ)" "$(git rev-parse HEAD)" | tee "$run/appimage.txt"
gui_ct=$(git log -1 --format=%ct -- gui/)
if [ -n "$gui_ct" ] && [ "$mtime" -lt "$gui_ct" ]; then
  echo "warning: $APPIMAGE is older than the last commit touching gui/ ($(git log -1 --format=%h -- gui/)); build it from the commit under test" >&2
fi
ctx=out/desk-e2e/ctx
rm -rf "$ctx" && mkdir -p "$ctx"
CGO_ENABLED=0 go build -ldflags "${LDFLAGS:-}" -o "$ctx/blackup" ./cmd/blackup
cp "$APPIMAGE" "$ctx/blackup-gui.AppImage"
cp scripts/hub/lib.sh "$ctx/pins.sh"
cp -r scripts/e2e/desk "$ctx/desk"
for spec in "fedora fedora:44" "debian debian:13-slim"; do
  read -r tag base <<<"$spec"
  "$engine" build -q -f scripts/e2e/desk/image/Containerfile --build-arg "BASE=$base" \
    -t "blackup-desk-e2e:$tag" "$ctx" >/dev/null
done

req=$(sha256sum test/desk/requirements.txt | cut -d' ' -f1)
if [ ! -x .venv-desk/bin/pytest ] || [ "$(cat .venv-desk/requirements.sha256 2>/dev/null)" != "$req" ]; then
  python3 -m venv .venv-desk && .venv-desk/bin/pip install -q -r test/desk/requirements.txt
  echo "$req" >.venv-desk/requirements.sha256
fi

fail=0
for i in $(seq 1 "$COUNT"); do
  for d in $DISTROS; do
    echo "== run $i/$COUNT, distribution run $d"
    mkdir -p "$run/$i/$d"
    DESK_DISTRO=$d DESK_OUT=$run/$i/$d timeout -k 30 --foreground "$LIMIT" \
      .venv-desk/bin/pytest -c test/desk/pytest.ini --rootdir test/desk test/desk ${K:+-k "$K"} \
      --junitxml="$run/$i/$d/junit.xml" || fail=1
    cleanup   # a killed pytest leaves its fixed-name compose project behind
  done
done
echo "artifacts: $run"
exit $fail
