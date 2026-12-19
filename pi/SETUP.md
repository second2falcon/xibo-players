# Setting up a Raspberry Pi 3B as a Xibo display

Step by step, from an empty SD card to a Pi that plays your CMS schedule on boot.
For how the player is built inside, see [README.md](README.md).

> **Status: not yet tested on a real Pi.** The core has been tested against a CMS (on Android),
> and the `web/` page plays layouts in headless Chromium. The installer, the systemd units, the
> browser choice, the Chromium flags and hardware video decode on a Pi 3B have not been run on
> real hardware yet. Steps that depend on those are marked **(unverified)**. If one fails,
> the [Troubleshooting](#8-troubleshooting) section says where to look.

## What you need

- Raspberry Pi 3B or 3B+, with the official 5 V 2.5 A power supply. A weak supply causes
  random crashes and SD card corruption.
- microSD card, 16 GB or more, A1/A2 rated (e.g. SanDisk Extreme / Samsung EVO).
- HDMI cable and screen. Ethernet is the most reliable; Wi-Fi also works.
- A computer to flash the card and build the player (Linux, macOS, or Windows with WSL).
- Your Xibo CMS: its address (e.g. `https://cms.example.com`) and its **CMS Secret Key**
  (CMS: *Administration → Settings → Configuration → CMS Secret Key*).

## 1. Flash Raspberry Pi OS Lite

1. Install **Raspberry Pi Imager** from <https://www.raspberrypi.com/software/>.
2. Choose device **Raspberry Pi 3**, OS **Raspberry Pi OS (other) → Raspberry Pi OS Lite (64-bit)**.
   Lite has no desktop, which leaves the 1 GB of RAM for the player. 64-bit is recommended;
   32-bit also works (use the `armhf` build below).
3. When Imager offers to customise the OS, set:
   - a hostname, e.g. `xibo-lobby`
   - a user name and password (you'll SSH in with these; the player runs as its own user)
   - Wi-Fi name, password and country, if you're not using Ethernet
   - your time zone
   - **Enable SSH** (password or your public key)
4. Write the card, put it in the Pi, connect HDMI and network, then power on.

## 2. First boot

Give it a few minutes (the first boot resizes the file system and reboots once). Then from
your computer:

```sh
ssh youruser@xibo-lobby.local        # or use the Pi's IP address from your router
sudo apt update && sudo apt full-upgrade -y
sudo reboot
```

Check the clock is right after the reboot (`date`). HTTPS to the CMS fails if it is far off;
Pi OS syncs it over the network by itself.

## 3. Build the player (on your computer)

There are no prebuilt releases yet, so build the package yourself. You need **Git**,
**Go 1.26.11 or newer** (<https://go.dev/dl/>) and **Node.js 20+** with npm.

```sh
git clone https://github.com/second2falcon/xibo-players.git
cd xibo-players/pi
./build.sh
```

This makes two packages in `pi/out/`:

| File | For |
|---|---|
| `xibo-pi-arm64.tar.gz` | Raspberry Pi OS **64-bit** (recommended) |
| `xibo-pi-armhf.tar.gz` | Raspberry Pi OS 32-bit |

If your Go is older, `GOTOOLCHAIN=auto ./build.sh` downloads the right one automatically.

Copy the package to the Pi:

```sh
scp out/xibo-pi-arm64.tar.gz youruser@xibo-lobby.local:
```

## 4. Install the player (on the Pi)

```sh
ssh youruser@xibo-lobby.local
tar xzf xibo-pi-arm64.tar.gz
cd xibo-pi-arm64
sudo ./install.sh --name "Lobby"
sudo reboot
```

After the reboot the screen shows a **display code**; enter it in the CMS (step 6). If you
prefer to give the CMS address and key up front instead, add them:

```sh
sudo ./install.sh --cms-url https://cms.example.com --cms-key YOUR_CMS_SECRET_KEY --name "Lobby"
```

Options of `install.sh`:

| Option | Meaning |
|---|---|
| `--cms-url` | CMS address, exactly as you use it in a browser (optional, give with `--cms-key`) |
| `--cms-key` | CMS Secret Key (optional; without both the display shows a code instead) |
| `--name` | Display name shown in the CMS (default: the Pi's hostname) |
| `--browser` | `chromium` (default) or `cog`, see [Tuning and options](#tuning-and-options) |

What it does **(unverified on hardware)**:

- installs `cage` and `chromium` (or `chromium-browser` on older bookworm images), plus `wget`,
  fonts and CA certificates
- adds zram swap if the image has no swap
- creates the system user `xibo`
- installs the player to `/opt/xibo-player/`, the config to `/etc/xibo-player/`, and the
  media library to `/var/lib/xibo-player/library/`
- installs and enables `xibo-core.service` and `xibo-kiosk.service`, and turns off the
  login prompt on the HDMI screen (tty1)
- hides the boot splash, the console cursor and console blanking

It is safe to run again (for example to update the player): an existing
`/etc/xibo-player/config.json` is kept.

## 5. The config file

`install.sh` writes `/etc/xibo-player/config.json` (owner `root:xibo`, mode `640`, because it
can hold the CMS key). With `--cms-url`/`--cms-key`:

```json
{
  "cmsUrl": "https://cms.example.com",
  "cmsKey": "YOUR_CMS_SECRET_KEY",
  "displayName": "Lobby",
  "libraryDir": "/var/lib/xibo-player/library"
}
```

All keys the player reads:

| Key | Required | Meaning |
|---|---|---|
| `cmsUrl` | no | CMS address. Without it (and `cmsKey`) the display shows a code; what the CMS sends back is kept in `libraryDir/.identity.json` |
| `cmsKey` | no | CMS Secret Key |
| `displayName` | yes | Name the display registers with |
| `libraryDir` | yes | Where media is downloaded; must be writable by `xibo` |
| `hardwareKey` | no | Display identity. Generated on first start and kept in `libraryDir/.identity.json` |
| `xmrChannel` | no | XMR channel. Generated the same way |
| `port` | no | Local web server port on 127.0.0.1 (default `9696`). If you change it, change `URL` in `kiosk.env` too |
| `clientType` / `clientCode` / `clientVersion` | no | Defaults `linux` / `400`. Leave them, the CMS uses them to pick WebSocket XMR |

To change the CMS later, edit the file and restart the core:

```sh
sudo nano /etc/xibo-player/config.json
sudo systemctl restart xibo-core
```

The display's identity is in `/var/lib/xibo-player/library/.identity.json` (mode `600`), together
with the CMS address and key when it was connected with a display code. Keep it and the CMS
sees the same display; delete it and the Pi registers as a new display (and shows a new code
if the config has no `cmsUrl`/`cmsKey`). `cmsUrl`/`cmsKey` in the config always win.

## 6. Authorise the display in the CMS

1. **With a display code** (installed without `--cms-url`/`--cms-key`): the screen shows
   *Display code: XXXXXX*. In the CMS open **Displays → Add Display**, enter the code and
   save. Within about 15 seconds the Pi picks up the CMS address and key and registers. The
   code service is Xibo's own (`auth.signlicence.co.uk`), so the Pi needs internet access
   for this step; a CMS on a closed network needs the install flags instead.
2. In the CMS, open **Displays**. The new display appears with the name you gave it. Unless
   *Add Display* authorised it already, it is not authorised yet and the screen says so at
   the bottom (follow progress with `journalctl -u xibo-core -f`).
3. Authorise it (row menu → **Authorise**, or edit the display and tick *Authorise display*).
   It gets the default *Linux* display profile.
4. Within about 30 seconds the Pi picks up the authorisation, downloads its files, and
   starts playing the schedule.
5. Schedule a layout for the display (or its display group) if nothing plays.

**Instant updates (XMR).** The player registers as a Linux player, so the CMS uses WebSocket
XMR. It connects to the CMS setting *Administration → Settings → Displays → XMR WebSocket
Address*, or, if that's empty, to `wss://<your CMS>/xmr`. That address must be reachable from
the Pi. Without XMR the player still works, it just picks up changes on its normal collection
interval instead of immediately.

## 7. Autostart and the crash watchdog

Nothing extra to set up: both services are enabled by `install.sh` and start on every boot.

| Service | Runs | On a crash |
|---|---|---|
| `xibo-core` | the Go core: talks to the CMS, downloads media, serves it on 127.0.0.1:9696 | restarted after 5 s |
| `xibo-kiosk` | `cage` + full-screen Chromium on the HDMI screen, showing the layouts | restarted after 3 s |

The browser waits up to 2 minutes for the core before it starts, so it never shows an error
page after boot.

**Crash-loop watchdog.** If either service crashes 5 times within 10 minutes, systemd stops
restarting it and starts `xibo-player-fault@<service>`, which:

1. records a fault that the core reports to the CMS (code `5100` = core crash loop,
   `5101` = browser crash loop), so it shows on the display in the CMS;
2. waits 60 seconds;
3. starts the service again, so the display recovers on its own.

This works the same way on every boot; there is nothing to configure **(unverified on
hardware)**. To see whether it has fired: `journalctl -u 'xibo-player-fault@*'`.

### Tuning and options

`/etc/xibo-player/kiosk.env`:

```sh
BROWSER=chromium          # or cog
URL=http://127.0.0.1:9696/
EXTRA_FLAGS=              # extra browser flags
```

Apply changes with `sudo systemctl restart xibo-kiosk`.

- **cog** (WPE WebKit straight on the screen, no compositor) uses less memory than Chromium,
  but the Xibo layout renderer has not been tested in it **(unverified)**. Switch with
  `sudo ./install.sh --browser cog` from the package folder.
- **Video**: hardware video decoding on a Pi 3B is **unverified** in both browsers. If 1080p
  video stutters, try `EXTRA_FLAGS=--enable-features=AcceleratedVideoDecodeLinuxGL`, or use
  720p videos.
- The Chromium flags in `/opt/xibo-player/xibo-kiosk` are picked for 1 GB of RAM but not yet
  measured **(unverified)**.
- To compare the two browsers on your Pi before choosing, follow [BENCH.md](BENCH.md).

Screen resolution comes from the screen over HDMI. To force one, add e.g.
`video=HDMI-A-1:1920x1080@60` to the end of the line in `/boot/firmware/cmdline.txt` and reboot.

## 8. Troubleshooting

Logs (live):

```sh
journalctl -u xibo-core -u xibo-kiosk -f
```

Status at a glance:

```sh
systemctl status xibo-core xibo-kiosk
wget -qO- http://127.0.0.1:9696/info; echo     # the core answers?
free -m                                         # memory (aim for < 600 MB used)
```

| Symptom | Check |
|---|---|
| Black screen, nothing happens | `systemctl status xibo-kiosk`. If cage fails to start, check the `xibo` user is in groups `video,render,input` (`id xibo`) and that `getty@tty1` is disabled. |
| Login prompt on the screen instead of the player | `sudo systemctl disable --now getty@tty1 && sudo systemctl restart xibo-kiosk` |
| Display never shows up in the CMS | `journalctl -u xibo-core`: wrong `cmsUrl`, wrong `cmsKey`, no network, or the clock is wrong (`date`). |
| Shows up but nothing plays | Display authorised? Layout scheduled for this display? Files downloading (core log)? |
| Changes in the CMS only arrive after minutes | XMR isn't connected. Check the XMR WebSocket Address (step 6) is reachable from the Pi. |
| Video stutters, high CPU in `top` | Software decoding; see [Tuning and options](#tuning-and-options). |
| CMS shows fault 5100 or 5101 | The core (5100) or browser (5101) crash-looped. Look in `journalctl -u xibo-core -u xibo-kiosk` around that time. |
| Pi reboots or freezes under load | Power supply (`vcgencmd get_throttled` should print `0x0`), then memory (`free -m`). |
| Need to re-register as a new display | `sudo systemctl stop xibo-core && sudo rm /var/lib/xibo-player/library/.identity.json && sudo systemctl start xibo-core` |

### Updating the player

Build a new package (step 3), copy it to the Pi, extract it and run `sudo ./install.sh` again
(no options needed, the config is kept), then `sudo reboot`.

### Uninstalling

```sh
sudo systemctl disable --now xibo-kiosk xibo-core
sudo systemctl enable getty@tty1
sudo rm -rf /opt/xibo-player /etc/xibo-player /var/lib/xibo-player \
  /etc/systemd/system/xibo-core.service /etc/systemd/system/xibo-kiosk.service \
  /etc/systemd/system/xibo-player-fault@.service
sudo userdel xibo
```

## Not supported yet

Screenshots in the CMS, turning the screen on and off (HDMI-CEC), on-screen first-run setup,
Wi-Fi setup from the CMS, and a read-only root file system.
