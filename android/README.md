# Open Player for Xibo (Android)

Kotlin app for Android TV sticks (Xiaomi Mi TV Stick, Amazon Fire TV Stick) and other Android 7+ devices.
No Google Play Services; install by sideloading the APK with adb.

An independent open-source player that works with the Xibo CMS. It is not made or endorsed by Xibo Signage Ltd.
Upgrading from a build with app ID `org.xibo.player`: that is a separate app, so `adb uninstall org.xibo.player`
first and set the player up again.

- `MainActivity` is a full-screen WebView running [XLR](https://www.npmjs.com/package/@xibosignage/xibo-layout-renderer).
- The Go player core in `../core` (gomobile AAR) does XMDS, downloads, schedule and WebSocket XMR, and serves
  the player page plus the media library on `http://localhost:9696/`. It registers as `clientType=android`,
  `clientCode=408` (WebSocket XMR, Android display profile) and reports its licence as `OSS`. The CMS only
  records that string (nothing is blocked), so the display list shows the player as "not licensed".

## Build

The GitHub Actions workflow `android` builds the APK and uploads it as an artifact. Locally you need the
Android SDK + NDK, Go, Node and gomobile:

```sh
cd core && gomobile bind -target=android/arm,android/arm64 -androidapi 24 -o ../android/app/libs/core.aar ./mobile
cd ../android && ./fetch-xlr.sh && ./gradlew assembleRelease
```

## Release signing

CI signs the release APK with the key in these repository secrets (Settings > Secrets and variables > Actions):
`KEYSTORE_BASE64` (the .jks file, base64), `KEYSTORE_PASSWORD`, `KEY_ALIAS`, `KEY_PASSWORD`. Without them it falls
back to the debug key. Keep a backup of the keystore: an APK signed with a different key can't update the
installed app, only replace it after an uninstall.

```sh
keytool -genkeypair -v -keystore release.jks -alias openplayer -keyalg RSA -keysize 4096 -validity 10000
base64 -w0 release.jks   # PowerShell: [Convert]::ToBase64String([IO.File]::ReadAllBytes("release.jks"))
```

## Install on a TV stick

Enable developer options and ADB debugging on the stick, then:

```sh
adb connect <stick-ip>
adb install -r open-player-for-xibo-0.1.0-release.apk
# Start on boot on Android 10+ / Fire OS 8:
adb shell appops set io.github.second2falcon.openplayer SYSTEM_ALERT_WINDOW allow
# Optional: pre-fill the settings form so you only press Save on the remote
adb shell am start -n io.github.second2falcon.openplayer/.ConfigActivity --es cmsUrl https://cms.example.com --es serverKey KEY --es displayName Lobby
```

Easiest setup: on first start the player shows an activation code. In the CMS go to Displays > Add Display,
enter the code, and the player connects by itself (it uses Xibo's hosted activation service at
auth.signlicence.co.uk, like the official players). Entering the address and key by hand still works on the
same screen. Press Menu on the remote to reopen it.

## Offline

If the CMS is unreachable after a reboot or a crash, the player keeps playing the last schedule it
received, from the media already on the stick. The status line shows the CMS error until it connects again.

## Picture sharpness: 720p vs 1080p

Many sticks send 1080p to the TV but draw apps on a 1280x720 canvas and stretch it. The player's WebView draws
on that canvas, so text is rendered at 720p and comes out soft. An app cannot change this itself
([Fire TV display and layout](https://developer.amazon.com/docs/fire-tv/display-and-layout.html)). Force a
1080p canvas once over adb (density 320 is the standard for 1080p, so menus keep their normal size). It is
independent of the player's rotation.

## adb cheat sheet

Run these once per stick after `adb connect <stick-ip>`. Check with `adb shell wm size` / `adb shell wm density`.

```sh
# Install / update
adb install -r open-player-for-xibo-<version>-release.apk

# Start on boot on Android 10+ / Fire OS 8
adb shell appops set io.github.second2falcon.openplayer SYSTEM_ALERT_WINDOW allow

# Sharp text: draw apps at 1080p instead of 720p
adb shell wm size 1920x1080
adb shell wm density 320

# Rotation is done by the player (display profile > Orientation); make sure Android itself is not rotated
adb shell wm user-rotation free
adb shell settings put system user_rotation 0
adb shell settings put system accelerometer_rotation 0

# TV on/off (builds with TV power support): let the player put the stick to sleep
adb shell dpm set-active-admin io.github.second2falcon.openplayer/.PowerAdmin

adb reboot
```

Undo everything (back to the stick's defaults):

```sh
adb shell wm size reset
adb shell wm density reset
adb shell wm overscan reset   # older Android only; an error on newer versions is fine
adb shell wm user-rotation free
adb shell settings put system user_rotation 0
# TV power admin: must be off before uninstalling. dpm remove-active-admin is refused for non-test
# apps, so the player releases it itself (or use Settings > Security > Device admin apps):
adb shell am start -n io.github.second2falcon.openplayer/.ConfigActivity --ez removeAdmin true
adb shell appops set io.github.second2falcon.openplayer SYSTEM_ALERT_WINDOW default
adb reboot
```

## Screen rotation (portrait screens)

The player registers with the CMS as an Android player, so set **Orientation** in its Android display profile
(or as a per-display override). The player rotates itself, so this works the same on every stick (Fire TV
ignores orientation requests and `adb shell wm` tricks). Portrait and Reverse Portrait are 90 and 270 degrees;
if the picture is upside down for how the TV is mounted, pick the other one.

The change applies at the next collection (or press Collect Now), without a restart, and is remembered for
offline boots. Undo any old Android rotation tweaks first (see the adb cheat sheet), or they add up.

## Crash watchdog

If the player process dies (crash or out-of-memory kill) an alarm relaunches it within about 3 minutes, and a
crashed WebView is rebuilt on the spot. Five or more crashes within 10 minutes shows a warning bar on screen and reports a fault (code 1004) to the CMS
(it also needs the `SYSTEM_ALERT_WINDOW` adb step above on Android 10+). Crashes are logged under `XiboWatchdog`.

Logs: `adb logcat -c`, start the player, wait a minute, then
`adb logcat -d -s XiboCore XiboGo XiboWeb XiboWatchdog AndroidRuntime`.

## TV on and off (HDMI-CEC)

The player switches the TV by putting the stick to sleep and waking it. With HDMI-CEC on, Android then sends the
TV Standby or One Touch Play, as when you press the remote's power button. The TV and the stick can be on separate
power; the stick stays powered and keeps running the player (and its schedule) while the TV is off.

One-time setup:

```sh
# Lets the player put the stick to sleep (device admin with only the "lock screen" policy)
adb shell dpm set-active-admin io.github.second2falcon.openplayer/.PowerAdmin
```

Turn on CEC on both sides: on the TV (Anynet+, Bravia Sync, SimpLink, ...), on a Fire TV Stick in
Settings > Display & Sounds > HDMI CEC Device Control, on a Mi TV Stick under Settings > Device Preferences
(HDMI-CEC / HDMI control, including the auto power on and off options; names vary by firmware).

From the CMS, either or both:

- **Scheduled commands.** In Displays > Commands add a command, e.g. code `TVON` with command string `tv|on`, and
  `TVOFF` with `tv|off`. Schedule them (Schedule > Add Event > Command), or send one now from the display's
  Send Command menu. A command holds until operating hours next open or close (or until the next command).
- **Operating hours.** Pick a day part as Operating Hours in the display profile (Android, or Linux on older builds). The TV is on inside it and off
  outside it; day-part exceptions per weekday apply, with start = end meaning closed all day. The stock CMS only sends
  the day part's id, so this needs the CMS change that sends its times as `operatingHours`.

The last command is kept across reboots, so a stick that restarts at night keeps the TV off. Logs: `XiboPower`.
To uninstall later, release the device admin first:
`adb shell am start -n io.github.second2falcon.openplayer/.ConfigActivity --ez removeAdmin true`.

## Not in v1

Proof-of-play stats and logs to the CMS, overlays/revertToSchedule over XMR, commands other than TV power,
a foreground service. Screenshots (XMR `screenShot`) do not capture playing video. The page logs XLR stats and faults to logcat (`XiboWeb`).
