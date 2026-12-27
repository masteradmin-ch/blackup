#!/bin/bash
# Layer 1 of a desk-e2e image (spec §2): packages (same set on both
# distributions, only names differ), pinned Syncthing and borg, user bk,
# sshd. Runs as root at image build time; nothing here changes per build.
set -euo pipefail
# pins.sh is scripts/hub/lib.sh; bash can source it (dash cannot, spec §12 i).
# shellcheck source=/dev/null
. /opt/desk/build/pins.sh
# shellcheck source=/dev/null
. /etc/os-release

# Exact lists from the spike (spec §12 i).
deb="xvfb dbus dbus-x11 at-spi2-core python3 python3-gi gir1.2-atspi-2.0 gir1.2-gtk-3.0 libxtst6 xclip xdotool
  libegl1 libgl1 libgles2 libgpg-error0 fonts-dejavu-core openssh-client openssh-server nftables iproute2 procps
  curl ca-certificates"
rpm="xorg-x11-server-Xvfb dbus-daemon dbus-x11 at-spi2-core python3-gobject gobject-introspection gtk3 libXtst
  xclip xdotool mesa-libEGL mesa-libGL libglvnd-gles mesa-dri-drivers dejavu-sans-fonts openssh-clients
  openssh-server nftables iproute procps-ng curl python3"
case "$ID" in
  debian)
    apt-get update
    # shellcheck disable=SC2086
    DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends $deb
    rm -rf /var/lib/apt/lists/* ;;
  fedora)
    # shellcheck disable=SC2086
    dnf install -y --setopt=install_weak_deps=False $rpm
    dnf clean all ;;
  *) echo "unsupported distribution $ID" >&2; exit 1 ;;
esac

# Pinned Syncthing and borg (single source: scripts/hub/lib.sh).
cd /tmp
curl -fsSL -o st.tgz "https://github.com/syncthing/syncthing/releases/download/$ST_VERSION/$ST_NAME.tar.gz"
echo "$ST_SHA256  st.tgz" | sha256sum -c --quiet -
tar xzf st.tgz
install -m755 "$ST_NAME/syncthing" /usr/local/bin/syncthing
rm -rf st.tgz "$ST_NAME"
curl -fsSL -o /usr/local/bin/borg "https://github.com/borgbackup/borg/releases/download/$BORG_VERSION/$BORG_NAME"
echo "$BORG_SHA256  /usr/local/bin/borg" | sha256sum -c --quiet -
chmod 755 /usr/local/bin/borg

# User bk, UID 1000, unlocked for ssh public key login (no usable password).
if getent passwd 1000 >/dev/null; then userdel -r "$(getent passwd 1000 | cut -d: -f1)"; fi
useradd -m -u 1000 -s /bin/bash bk
usermod -p '*' bk
# Every level listed, parents first: install -d would create missing
# parents owned by root.
for d in /home/bk/.desk /home/bk/.ssh /home/bk/pools /home/bk/restore /home/bk/borg \
         /home/bk/.config /home/bk/.config/blackup /home/bk/.config/glib-2.0 \
         /home/bk/.config/glib-2.0/settings /home/bk/.local /home/bk/.local/bin \
         /home/bk/.local/state /home/bk/.local/state/blackup; do
  install -d -o bk -g bk -m 700 "$d"
done
# X socket directory owned by root as on a real system; Xvfb runs as bk and
# would otherwise create it itself with an error line in its log.
install -d -m 1777 /tmp/.X11-unix
ln -s /home/bk/.local/bin/blackup /usr/local/bin/blackup   # sshd's PATH for the forced command

# GTK file chooser opens in the current folder, not "Recent", so a typed
# location plus Return selects it (spec §12 i, ruling R7).
printf "[org/gtk/settings/file-chooser]\nstartup-mode='cwd'\n" >/home/bk/.config/glib-2.0/settings/keyfile
chown bk:bk /home/bk/.config/glib-2.0/settings/keyfile
chmod 600 /home/bk/.config/glib-2.0/settings/keyfile

# sshd: installed in the one shared image, started only by entrypoint-hub.sh (spec §12 h).
ssh-keygen -A
install -d -m 755 /etc/ssh/sshd_config.d
printf 'PasswordAuthentication no\nPermitRootLogin no\nAllowUsers bk\n' >/etc/ssh/sshd_config.d/desk.conf
grep -q '^Include /etc/ssh/sshd_config.d/' /etc/ssh/sshd_config || \
  sed -i '1i Include /etc/ssh/sshd_config.d/*.conf' /etc/ssh/sshd_config
