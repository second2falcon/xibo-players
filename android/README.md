# Open Player for Xibo (Android)

Kotlin app for Android TV sticks (Xiaomi Mi TV Stick, Amazon Fire TV Stick) and other Android 7+ devices.
No Google Play Services; install by sideloading the APK with adb.

An independent open-source player that works with the Xibo CMS. It is not made or endorsed by Xibo Signage Ltd.
Upgrading from a build with app ID `org.xibo.player`: that is a separate app, so `adb uninstall org.xibo.player`
first and set the player up again.

- `MainActivity` is a full-screen WebView running [XLR](https://www.npmjs.com/package/@xibosignage/xibo-layout-renderer).
- The Go player core in `../core` (gomobile AAR) does XMDS, downloads, schedule and WebSocket XMR, and serves
  the player page plus the media library on `http://localhost:9696/`. It registers as `clientType=linux`,
  `clientCode=400` so the CMS uses WebSocket XMR.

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

## Screen rotation (portrait screens)

The player rotates itself, so it works the same on every stick (Fire TV ignores orientation requests and
`adb shell wm` tricks). The CMS's display profile for this player type (Linux) has no Orientation setting,
so it is set through a display profile command, with a value of `90`, `180` or `270` (degrees clockwise):

1. Once: Library > Commands > add a command with code `rotation` (leave its command string empty; "Available on" empty or Linux).
2. In the display profile's Commands tab, set the `rotation` command string to e.g. `90`.
   Every display on that profile rotates; use a separate profile (e.g. "Portrait") for portrait screens.

The change applies at the next collection (or press Collect Now), without a restart, and is remembered for
offline boots. If `90` turns the picture the wrong way for how the TV is mounted, use `270`.
Undo any old `adb shell wm`/`settings put system user_rotation` tweaks first, or they add up.

## Crash watchdog

If the player process dies (crash or out-of-memory kill) an alarm relaunches it within about 3 minutes, and a
crashed WebView is rebuilt on the spot. Five or more crashes within 10 minutes shows a warning bar on screen and reports a fault (code 1004) to the CMS
(it also needs the `SYSTEM_ALERT_WINDOW` adb step above on Android 10+). Crashes are logged under `XiboWatchdog`.

Logs: `adb logcat -c`, start the player, wait a minute, then
`adb logcat -d -s XiboCore XiboGo XiboWeb XiboWatchdog AndroidRuntime`.

## Not in v1

Proof-of-play stats and logs to the CMS, overlays/revertToSchedule over XMR, commands,
a foreground service. Screenshots (XMR `screenShot`) do not capture playing video. The page logs XLR stats and faults to logcat (`XiboWeb`).
