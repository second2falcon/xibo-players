# Xibo player core (Go)

Shared core for the Raspberry Pi and Android players. It talks to the CMS, keeps the
library in sync and serves it to XLR (xibo-layout-renderer) running in a browser or WebView.

- **XMDS v7** (SOAP, hand-built envelopes): RegisterDisplay → RequiredFiles → downloads
  (HTTP or XMDS GetFile/GetDependency chunks, md5-checked, atomic rename) → GetResource /
  GetData → MediaInventory → Schedule → NotifyStatus. Registers as `clientType=linux`,
  `clientCode=400` so the CMS gives it WebSocket XMR and no licence checks.
  RequiredFiles/Schedule are only re-fetched when the CMS checksum changes or files are missing.
  HTTP 429 `Retry-After` backs off per method.
- **XMR** over WebSocket: `{cms}/xmr` (or `xmrWebSocketAddress`), `init` with `xmrCmsKey` and
  the persisted channel, `H` heartbeats with a 95 s dead-socket timeout, reconnect with backoff,
  expired messages (`createdDt + ttl`) dropped. The core handles `collectNow`, `purgeAll` and
  `dataUpdate`; every action is also forwarded to the platform.
- **TV power** (`power.go`): emits `power` `{"on","reason"}` from the `operatingHours` setting and
  `tv|on` / `tv|off` commands (scheduled `<command>` events or XMR `commandAction`); state is kept in
  `libraryDir/.power.json`. The platform sleeps/wakes the display.
- **Local HTTP** on `127.0.0.1:9696`: `/files/*` (electron file names: `<id>.xlf`, `saveAs`,
  `layout_L_region_R_media_M.html`, `<widgetId>.json`, `html-package/<name>/`), `/info`,
  `GET /events` (SSE: `layouts`, `power`, `xmr`, `status`, `control`, `: ping` every 15 s),
  `POST /trigger` and `/duration/{expire,extend,set}` (re-broadcast as `control`),
  `POST /stats` and `/fault(s)` (accepted, dropped for now), and `webDir` at `/`.

`layouts` JSON: `{"loop":[...],"unique":[...],"overlays":[...]}`, items in electron's
InputLayoutType shape (`layoutId, path, shortPath, response, scheduleId, shareOfVoice,
duration, code, isOverlay`). The loop falls back to the default layout, then to the splash
(`layoutId 0`). The last schedule and file list are saved in the library (`.schedule.xml`,
`.files.json`), so after a restart without the CMS the player keeps playing what it has on disk.

## Config

```json
{ "cmsUrl": "https://cms.example.com", "cmsKey": "…", "displayName": "Lobby",
  "libraryDir": "/var/lib/xibo-player",
  "port": 9696, "webDir": "/opt/xibo-player/web" }
```

Optional: `hardwareKey`, `xmrChannel` (generated once and kept in `libraryDir/.identity.json`),
`clientType`, `clientCode`, `clientVersion`.

`cmsUrl`/`cmsKey` are optional too. Without them the core gets a display code from Xibo's
activation service (`auth.signlicence.co.uk`, as electron and the Android app do), emits it as
`status` `{"code":"ACTIVATION","message":"Display code: …"}`, polls until the code is entered
in the CMS (Displays → Add Display), keeps the address and key in `.identity.json` (mode 600)
and carries on as normal. Config values always win over the stored ones. `/events` replays the
last `status` on connect, like `layouts`.

## Use

```sh
go test -race ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o xibo-player ./cmd/xibo-player
./xibo-player -config /etc/xibo-player/config.json [-web-dir DIR] [-port N]
gomobile bind -target=android/arm,android/arm64 -androidapi 24 ./mobile
```

Android: `mobile.Start(cfgJSON, libraryDir, listener)`, `Stop()`, `CollectNow()`,
`SubmitScreenshot(jpeg)`; `Listener.OnLayouts / OnXmr(action, json) / OnStatus / OnLog(line)`.
`ReportFault(code, reason)` queues a fault (kept 1 h in `libraryDir/.faults.json`, sent with
every collection); on the Pi, `xibo-player -config … -fault 'code:reason'` does the same from a
systemd `OnFailure=` unit. `Stop()` returns once the port is free. Until the display is READY (e.g. awaiting
authorisation) the core re-registers every 30 s instead of every `collectInterval`.

## Not yet (v1 limits)

- Schedule: only date window + priority + default; criteria, interrupts/shareOfVoice,
  maxPlaysPerHour, geo, sync events are not evaluated (events with criteria are skipped).
  Port `electron-player/src/main/common/scheduleManager.ts` next.
- changeLayout / overlayLayout / revertToSchedule / commandAction / screenShot are forwarded
  to the platform, not acted on by the core. Display commands are not parsed.
- No SubmitLog, SubmitStats, GetWeather yet; no per-widget data refresh timers.
- Downloads are sequential. `currentLayoutId` in NotifyStatus is a guess (first loop item).
- Schedule dates are read in the device's time zone, as electron does.
