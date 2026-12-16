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
