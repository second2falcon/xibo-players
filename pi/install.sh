#!/bin/sh
# Installs the Xibo kiosk player on Raspberry Pi OS Lite (bookworm or trixie, 32 or 64 bit).
# Run from the extracted release folder:
#   sudo ./install.sh [--cms-url https://cms.example.com --cms-key KEY] [--name "Lobby"] [--browser chromium|cog]
# Without --cms-url/--cms-key the display shows a code to enter in the CMS (Displays > Add Display).
# Safe to re-run: keeps an existing /etc/xibo-player/config.json.
set -eu
CMS_URL= CMS_KEY= NAME=$(hostname) BROWSER=chromium
while [ $# -gt 0 ]; do
  case $1 in
    --cms-url) CMS_URL=$2; shift 2 ;;
    --cms-key) CMS_KEY=$2; shift 2 ;;
    --name) NAME=$2; shift 2 ;;
    --browser) BROWSER=$2; shift 2 ;;
    *) echo "unknown option $1"; exit 1 ;;
  esac
done
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
cd "$(dirname "$0")"
[ -x xibo-player ] || { echo "xibo-player binary missing from this folder (built with NO_CORE?)"; exit 1; }
CFG=/etc/xibo-player/config.json
if { [ -n "$CMS_URL" ] || [ -n "$CMS_KEY" ]; } && { [ -z "$CMS_URL" ] || [ -z "$CMS_KEY" ]; }; then
  echo "give both --cms-url and --cms-key, or neither to connect with a display code"; exit 1
fi

case $BROWSER in
  chromium) PKGS="cage chromium" ;;
  cog) PKGS="cog" ;;
  *) echo "--browser must be chromium or cog"; exit 1 ;;
esac
apt-get update
# shellcheck disable=SC2086
apt-get install -y --no-install-recommends $PKGS wget fonts-dejavu-core ca-certificates \
  || { [ "$BROWSER" = chromium ] && apt-get install -y --no-install-recommends cage chromium-browser wget fonts-dejavu-core ca-certificates; }

# 1 GB RAM: make sure there is compressed swap. Trixie images ship it (rpi-swap); older ones may not.
if [ -z "$(swapon --noheadings)" ]; then
  apt-get install -y --no-install-recommends zram-tools
  printf 'ALGO=zstd\nPERCENT=50\n' > /etc/default/zramswap
  systemctl restart zramswap || true
fi

id xibo >/dev/null 2>&1 || useradd --system --create-home --home-dir /var/lib/xibo-player --shell /bin/sh xibo
usermod -aG video,render,input,audio xibo

install -d /opt/xibo-player /etc/xibo-player
install -d -o xibo -g xibo /var/lib/xibo-player/library
install -m 755 xibo-player xibo-kiosk /opt/xibo-player/
rm -rf /opt/xibo-player/web && cp -r web /opt/xibo-player/web
install -m 644 systemd/xibo-core.service systemd/xibo-kiosk.service systemd/xibo-player-fault@.service /etc/systemd/system/

if [ ! -f $CFG ]; then
  # No cmsUrl/cmsKey: the core shows a display code and keeps what the CMS sends in the library dir.
  CMS_URL=$CMS_URL CMS_KEY=$CMS_KEY NAME=$NAME python3 -c 'import json, os
cfg = {"displayName": os.environ["NAME"], "libraryDir": "/var/lib/xibo-player/library"}
if os.environ["CMS_URL"]: cfg.update(cmsUrl=os.environ["CMS_URL"], cmsKey=os.environ["CMS_KEY"])
print(json.dumps(cfg, indent=2))' > $CFG
fi
chown root:xibo $CFG && chmod 640 $CFG  # holds the CMS key
[ -f /etc/xibo-player/kiosk.env ] || install -m 644 kiosk.env /etc/xibo-player/kiosk.env
sed -i "s/^BROWSER=.*/BROWSER=$BROWSER/" /etc/xibo-player/kiosk.env

# Quiet boot, no console blanking or cursor on the display.
BOOT=/boot/firmware; [ -d $BOOT ] || BOOT=/boot
grep -q consoleblank=0 $BOOT/cmdline.txt || \
  sed -i '1 s/$/ consoleblank=0 vt.global_cursor_default=0 logo.nologo quiet/' $BOOT/cmdline.txt
grep -q '^disable_splash=1' $BOOT/config.txt || echo 'disable_splash=1' >> $BOOT/config.txt

systemctl daemon-reload
systemctl disable getty@tty1.service || true
systemctl enable xibo-core.service xibo-kiosk.service
systemctl set-default graphical.target
if grep -q cmsKey $CFG; then
  echo "Installed. Reboot, then authorise display '$NAME' in the CMS."
else
  echo "Installed. Reboot; the screen shows a code. In the CMS, Displays > Add Display, enter it."
fi
