# Xibo player for Raspberry Pi 3B

An ultra-light Xibo display for a Raspberry Pi 3B (1 GB RAM) on Raspberry Pi OS Lite.
No desktop, no Electron: one Go daemon plus one full-screen browser.

```
 Raspberry Pi OS Lite
 ├─ xibo-core.service   /opt/xibo-player/xibo-player  (Go core, ../core)
 │    XMDS + XMR, downloads, schedule  →  HTTP on 127.0.0.1:9696
 │      /files/*   library (layouts, media, widget HTML)
 │      /          this folder's web/ bundle (XLR)
 │      /events    SSE: "layouts" {loop, unique, overlays}, "control", "xmr"
 └─ xibo-kiosk.service  cage + Chromium (or cog) on tty1 → http://127.0.0.1:9696/
```

The page in `web/` is a ~70-line host for Xibo's layout renderer (XLR): it subscribes to
`/events`, feeds the loop to XLR, forwards `/trigger` and `/duration/*` control calls, and
posts XLR's proof-of-play and faults back to `/stats` and `/faults`.

**Setting up a Pi step by step: see [SETUP.md](SETUP.md).**

## Build (dev machine, needs Go 1.26+ and Node)

```sh
./build.sh                 # out/xibo-pi-arm64.tar.gz and out/xibo-pi-armhf.tar.gz
NO_CORE=1 ./build.sh       # without the core, for the browser bench test below
```

## Install (on the Pi)

Flash Raspberry Pi OS Lite (64-bit recommended, trixie) with SSH enabled, then:

```sh
tar xzf xibo-pi-arm64.tar.gz && cd xibo-pi-arm64
sudo ./install.sh --name "Lobby"   # optional: --cms-url https://cms.example.com --cms-key KEY
sudo reboot
```

Without `--cms-url`/`--cms-key` the screen shows a display code: enter it in the CMS under
Displays → Add Display (needs internet, Xibo's code service). Otherwise authorise the display in the CMS. It registers as `clientType=linux`, so the CMS uses WebSocket XMR.

| Path | What |
|---|---|
| `/etc/xibo-player/config.json` | Name, library dir, optional CMS URL/key. root:xibo, mode 640. |
| `/etc/xibo-player/kiosk.env` | `BROWSER=chromium` or `cog`, extra browser flags. |
| `/var/lib/xibo-player/library` | Downloaded media, plus `.identity.json` (hardwareKey, xmrChannel, CMS URL/key from a display code; mode 600). |
| `journalctl -u xibo-core -u xibo-kiosk` | Logs. |

If the core or the browser crashes 5 times in 10 minutes, `xibo-player-fault@.service` records a fault
(5100 core, 5101 browser) that shows on the display in the CMS for an hour, then restarts the unit after a minute.

If the CMS is unreachable after a reboot or restart, the player keeps playing the last schedule it
received, from the media already in the library. Note the Pi 3B has no real-time clock: offline, Pi OS
starts from the last saved time (`fake-hwclock`), so date-limited schedules may pick the wrong layout
until the network time is back.

The installer also turns off console blanking, the boot splash and cursor, and adds zram swap
if the image has no swap.

## Bench test (do this first on a real Pi 3B)

The open question is the browser, not the protocol. **[BENCH.md](BENCH.md)** is the procedure:
Chromium kiosk in `cage` vs WPE WebKit `cog`, measured against `tools/fake-core.py` (no CMS
needed) for RAM, 1080p/720p H.264 hardware decode, image and HTML widgets, plus an `mpv`
baseline for the video fallback.

## What is still a guess

- **Browser.** Chromium in cage is the default because XLR is developed against Chromium.
  cog (WPE WebKit, DRM backend, no compositor) is lighter but XLR on WebKit is untested.
- **Hardware video decode** in either browser on a Pi 3B is unverified. If 1080p stutters,
  the fallback is to hand full-screen video to `mpv` from the core.
- **Chromium flags** in `kiosk/xibo-kiosk` (`--enable-low-end-device-mode`, tiny disk cache)
  are chosen for 1 GB RAM but not yet measured.
- **Pi OS details**: package names (`chromium` on trixie, `chromium-browser` fallback on
  bookworm), trixie shipping zram swap by default.
- The install script and systemd units have only been syntax-checked, not run on a Pi.

Tested here: the `web/` bundle plays the fake layout (image, HTML widget, video) in headless
Chromium against `fake-core.py`, with the loop delivered over `/events`.

## Not in v1

Screenshots (`SubmitScreenShot` needs a Wayland grab, e.g. `grim`), display power/HDMI-CEC,
on-screen typing of the CMS address (use the display code or the install flags), Wi-Fi setup, read-only root.
