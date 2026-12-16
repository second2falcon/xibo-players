# Browser bench test on a Raspberry Pi 3B

The Pi player is one Go core plus one full-screen browser running Xibo's layout renderer (XLR).
The protocol side is known; **the browser is the open question**. This page is the procedure to
pick one on real hardware, before relying on the Pi player for a screen.

Two candidates, both already supported by `xibo-kiosk` and `install.sh --browser`:

| | Chromium kiosk in `cage` | WPE WebKit `cog` |
|---|---|---|
| How it runs | `cage` (tiny Wayland compositor) + Chromium `--kiosk` | `cog --platform=drm`, straight on DRM/KMS, no compositor |
| Packages | `cage chromium` (`chromium-browser` on older bookworm) | `cog`, plus GStreamer plugins for video |
| Expected RAM | ~250–400 MB | lower (to be measured) |
| For | XLR is developed against Chromium; familiar flags and DevTools | built for embedded, lighter |
| Against | heavy for 1 GB RAM | XLR on WebKit never tested |
| Video path | Chromium's V4L2 decoder, if this build has it enabled | GStreamer, `v4l2h264dec` if present |

On a Pi 3B the H.264 hardware decoder is the `bcm2835-codec` V4L2 device (normally
`/dev/video10`). A browser only gets hardware decode if it opens that device. That is the thing
to check, together with RAM.

If neither browser plays 1080p H.264 smoothly, the fallback is `mpv` (section 5).

## 1. What you need

- Pi 3B or 3B+ with the official 2.5 A supply (a weak supply gives throttling and false results).
- Raspberry Pi OS Lite 64-bit (trixie), flashed as in [SETUP.md](SETUP.md) step 1. Also worth
  one run on 32-bit if 64-bit fails on video.
- An HDMI screen and a keyboard on the Pi; SSH from a laptop for measuring.
- The player package built without the core (on a dev machine, see [README.md](README.md#build-dev-machine-needs-go-126-and-node)):

  ```sh
  NO_CORE=1 ./build.sh        # out/xibo-pi-arm64.tar.gz (contains web/, xibo-kiosk, fake-core.py)
  ```

- Test videos. Make them on the dev machine with `ffmpeg` (H.264 High profile, the kind a CMS
  user would upload):

  ```sh
  for r in 1920x1080 1280x720; do
    ffmpeg -f lavfi -i testsrc2=size=$r:rate=30 -t 120 -c:v libx264 -profile:v high \
      -pix_fmt yuv420p -b:v 8M -g 60 sample-${r#*x}p.mp4
  done
  ```

  `testsrc2` is easy to decode. Also bring one real 1080p H.264 clip (camera footage, ~10 Mbit/s),
  which is closer to what signage plays.

Copy the tarball and videos to the Pi (`scp`), then on the Pi:

```sh
tar xzf xibo-pi-arm64.tar.gz && cd xibo-pi-arm64
```

## 2. Install both browsers

```sh
sudo apt update
sudo apt install -y cage chromium cog \
  gstreamer1.0-plugins-good gstreamer1.0-plugins-bad gstreamer1.0-libav
# bookworm only, if "chromium" is not found: sudo apt install -y chromium-browser
```

The GStreamer packages are for cog's video (WPE plays `<video>` through GStreamer;
`plugins-good` has the V4L2 decoder `v4l2h264dec`). Check the decoder is there:

```sh
gst-inspect-1.0 v4l2h264dec | head -3      # "Factory Details" = present
ls /dev/video1*                            # /dev/video10 should exist (bcm2835-codec)
```

If `cog --platform=drm` later says the platform plugin is missing, look for it with
`apt-cache search cog` / `dpkg -L cog | grep -i platform` and note it in the results.

## 3. Run each browser against the fake core

`fake-core.py` (Python stdlib only) serves one layout on the same routes as the real core:
left half an image, right top an HTML clock widget, right bottom the video, muted and looped.

Log in **on the Pi's own console** (HDMI + keyboard, not SSH): `cage` and `cog --platform=drm`
need the seat. Then:

```sh
python3 fake-core.py --web-dir web --video ~/sample-1080p.mp4 &

BROWSER=chromium ./xibo-kiosk      # stop from SSH with: pkill cage
BROWSER=cog ./xibo-kiosk           # stop from SSH with: pkill cog
```

Restart `fake-core.py` with `--video ~/sample-720p.mp4` and the real clip for the other runs.
Give each run **at least 2 minutes** before measuring, so startup is out of the numbers.

Useful while debugging (from the console, not part of the measured run):

```sh
BROWSER=chromium EXTRA_FLAGS=--remote-debugging-port=9222 ./xibo-kiosk
# laptop: ssh -L 9222:127.0.0.1:9222 pi@<pi> then open http://127.0.0.1:9222 in Chrome
BROWSER=cog EXTRA_FLAGS=--enable-developer-extras ./xibo-kiosk
GST_DEBUG=2 BROWSER=cog ./xibo-kiosk 2> cog-gst.log   # GStreamer errors/warnings for video
```

## 4. What to measure

Do all of these over SSH while the browser runs on the screen.

**Hardware decode (the key result).** Is the browser using the decoder device?

```sh
sudo fuser -v /dev/video10       # lists the process holding the decoder; nothing = software decode
top -d 5                         # software 1080p decode on a Pi 3B shows ~100%+ CPU in the browser
```

For Chromium, if nothing holds `/dev/video10`, try once more with
`EXTRA_FLAGS="--enable-features=AcceleratedVideoDecodeLinuxGL,AcceleratedVideoDecodeLinuxZeroCopyGL"`
and record whether it changes anything.

**Smoothness.** Watch the moving parts of `testsrc2` and the real clip for 2 minutes: steady,
occasional stutter, or slideshow. Note whether the clock widget keeps ticking each second.

**Memory.**

```sh
free -m                                                         # "used", whole system
ps -eo rss,comm --sort=-rss | head -12                          # biggest processes
ps -eo rss,comm | awk '/chrom|cage/ {s+=$1} END {print s/1024 " MB chromium+cage"}'
ps -eo rss,comm | awk '/cog|WPE/ {s+=$1} END {print s/1024 " MB cog+WPE"}'
```

Target: under ~600 MB used in total, so the core, the page cache and zram have room.
RSS double-counts shared libraries, so treat the sums as an upper bound.

**Health.**

```sh
vcgencmd get_throttled           # 0x0 = fine; anything else = undervoltage or heat, rerun
vcgencmd measure_temp
dmesg | grep -iE 'oom|cma|bcm2835-codec' | tail   # out-of-memory kills, CMA shortage for video
```

**Soak.** For the browser that wins, leave the 1080p run for **an hour** and compare `free -m`
at start and end (growth = leak), and check `dmesg` for OOM kills.

**Widgets.** The image and HTML clock must render correctly in both browsers (no blank region,
right fonts, right position). This is the first real test of XLR on WebKit.

## 5. mpv fallback baseline

The fallback, if a browser can't play 1080p well, is that the core hands full-screen video
widgets to `mpv` while the browser keeps everything else. That is not built yet; this step just
shows whether it would work, and is the baseline to compare the browsers to.

```sh
sudo apt install -y mpv
# from the console, nothing else on screen:
mpv --fs --loop --hwdec=v4l2m2m-copy --vo=gpu --gpu-context=drm ~/sample-1080p.mp4
mpv --fs --loop --hwdec=drm --vo=gpu --gpu-context=drm ~/sample-1080p.mp4   # alternative
```

mpv prints `Using hardware decoding (...)` when it works. Measure CPU and smoothness as above.
If mpv is smooth at 1080p and the browsers are not, the fallback is worth building.

## 6. Results

Fill in one row per run and paste the table into the PR or issue that picks the browser.

| Run | OS (32/64-bit) | Video | `/dev/video10` held? | Browser CPU | Smooth? | `free -m` used | Browser RSS sum | Widgets OK? | Throttled? |
|---|---|---|---|---|---|---|---|---|---|
| Chromium | | 1080p testsrc | | | | | | | |
| Chromium | | 720p testsrc | | | | | | | |
| Chromium | | 1080p real | | | | | | | |
| cog | | 1080p testsrc | | | | | | | |
| cog | | 720p testsrc | | | | | | | |
| cog | | 1080p real | | | | | | | |
| mpv | | 1080p real | | | — | | — | — | |

**Deciding:** pick the browser whose widgets render correctly and that leaves the most RAM.
If it can't play 1080p smoothly but mpv can, build the mpv hand-off. If it can't play 720p
either, Pi 3B screens are limited to images and HTML until the hand-off exists.

## Expectations

Images, text/HTML widgets and 720p/1080p H.264 should be fine once hardware decode works.
Not expected to work on a Pi 3B: several video regions at once, 4K, HEVC (no decoder on the
Pi 3), and heavy animated web widgets.

To make the winner the default on installed players: set `BROWSER=` in
`/etc/xibo-player/kiosk.env` and `sudo systemctl restart xibo-kiosk`, or re-run
`sudo ./install.sh --browser cog|chromium` (installs the browser; for cog, also the GStreamer
packages from step 2, which `install.sh` does not install yet).
