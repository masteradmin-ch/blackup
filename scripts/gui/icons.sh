#!/usr/bin/env bash
# Draws all icons in gui/src-tauri/icons from the SVGs in icons/src. Run it
# after changing one of those; a second run changes nothing.
# Needs the GUI's node modules (tauri icon) and python3.
set -euo pipefail

cd "$(dirname "$0")/../../gui"
icons=$PWD/src-tauri/icons
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

tauri_icon() { npm run --silent tauri -- icon "$@"; }

# both signs with the black tile behind them on Android too
for name in icon icon-small-app; do
  cp "$icons/src/$name.svg" "$tmp/"
  printf '{"default": "%s.svg", "bg_color": "#000"}\n' "$name" >"$tmp/$name.json"
  tauri_icon "$tmp/$name.json" -o "$tmp/$name"
done

# 32 px and below take the heavier sign, inside .ico and .icns as well
python3 - "$tmp/icon" "$tmp/icon-small-app" <<'PY'
import pathlib, struct, sys

big, small = map(pathlib.Path, sys.argv[1:])


def width(png):
    return struct.unpack(">I", png[16:20])[0]


for path in big.rglob("*.png"):
    if width(path.read_bytes()) <= 32:
        path.write_bytes((small / path.relative_to(big)).read_bytes())


def ico_entries(path):
    data = path.read_bytes()
    entries = []
    for i in range(struct.unpack_from("<H", data, 4)[0]):
        head = data[6 + 16 * i : 18 + 16 * i]
        size, offset = struct.unpack_from("<II", data, 14 + 16 * i)
        entries.append((head[:8], data[offset : offset + size]))
    return entries


# a width byte of 0 means 256
entries = [s if 0 < s[0][0] <= 32 else b for b, s in zip(ico_entries(big / "icon.ico"), ico_entries(small / "icon.ico"), strict=True)]
offset = 6 + 16 * len(entries)
head, body = struct.pack("<HHH", 0, 1, len(entries)), b""
for entry, data in entries:
    head += entry + struct.pack("<II", len(data), offset + len(body))
    body += data
(big / "icon.ico").write_bytes(head + body)


def icns_chunks(path):
    data, at, chunks = path.read_bytes(), 8, {}
    while at < len(data):
        size = struct.unpack_from(">I", data, at + 4)[0]
        chunks[data[at : at + 4]] = data[at : at + size]
        at += size
    return chunks


chunks = icns_chunks(big / "icon.icns")
for kind, chunk in icns_chunks(small / "icon.icns").items():
    if kind in (b"is32", b"s8mk", b"il32", b"l8mk", b"ic11"):  # 16 and 32 px
        chunks[kind] = chunk
# sorted: tauri writes them in a different order on every run
body = b"".join(chunks[k] for k in sorted(chunks))
(big / "icon.icns").write_bytes(b"icns" + struct.pack(">I", 8 + len(body)) + body)
PY

find "$icons" -mindepth 1 -maxdepth 1 ! -name src -exec rm -rf {} +
cp -r "$tmp/icon/." "$icons/"

mkdir "$icons/tray"
for state in ok syncing problem off; do
  tauri_icon "$icons/src/tray-$state.svg" --png 44 -o "$tmp/tray-$state"
  cp "$tmp/tray-$state/44x44.png" "$icons/tray/tray-$state.png"
done
