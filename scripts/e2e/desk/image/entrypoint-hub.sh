#!/bin/bash
# Hub stack (spec §2): sshd as root, test daemon as bk.
set -euo pipefail
D=/home/bk/.desk
rm -f "$D/ready"
install -d -m 755 /run/sshd   # privilege separation dir; /run is not kept from the image build
/usr/sbin/sshd -E /var/log/sshd.log
[ -e /home/bk/.config/blackup/config.json ] || runuser -u bk -- /opt/desk/image/ctl.sh write-config hub
runuser -u bk -- /opt/desk/image/ctl.sh daemon-start
touch "$D/ready"
exec sleep infinity
