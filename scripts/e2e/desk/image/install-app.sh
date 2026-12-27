#!/bin/bash
# Layer 2 of a desk-e2e image: the static blackup and the extracted AppImage
# (no FUSE in containers). Runs as root at image build time.
set -euo pipefail
install -o bk -g bk -m 755 /opt/desk/build/blackup /home/bk/.local/bin/blackup
chmod +x /opt/desk/build/blackup-gui.AppImage
rm -rf /opt/blackup-gui
cd /opt && /opt/desk/build/blackup-gui.AppImage --appimage-extract >/dev/null
mv /opt/squashfs-root /opt/blackup-gui
chmod -R a+rX /opt/blackup-gui
rm -rf /opt/desk/build
chmod 755 /opt/desk/image/*.sh
