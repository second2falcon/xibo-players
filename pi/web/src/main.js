// Browser host for XLR on the Pi. The Go core (core/cmd/xibo-player) serves this page
// at / and pushes the layout loop over SSE at /events; there is no IPC like Electron has.
import XiboLayoutRenderer, { ConsumerPlatform } from '@xibosignage/xibo-layout-renderer';
import '@xibosignage/xibo-layout-renderer/dist/styles.css';

const APP_HOST = location.origin + '/files/';

const post = (path, body) => fetch(path, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
}).catch(() => {}); // core restarting; stats/faults are best effort in v1

// XLR posts proof-of-play and faults to these channels when platform is ELECTRON.
new BroadcastChannel('statsBC').onmessage = (e) => post('/stats', e.data);
new BroadcastChannel('player-faults-bc').onmessage = (e) => post('/faults', e.data);

async function start() {
  const info = await fetch('/info').then((r) => r.json()).catch(() => ({}));

  // ponytail: ELECTRON platform because the core mirrors electron's file names and routes
  // (layout_{l}_region_{r}_media_{m}.html, /files/*). Revisit if XLR grows a LINUX code path.
  const xlr = XiboLayoutRenderer([{ layoutId: 0, path: '0.xlf', shortPath: '0.xlf', scheduleId: -1, duration: 0 }], [], {
    appHost: APP_HOST,
    htmlPackageUrl: APP_HOST + 'html-package/', // electron's htmlPackageDirName; core must extract .htz there
    platform: ConsumerPlatform.ELECTRON,
    config: {
      cmsUrl: info.cmsUrl ?? null,
      cmsKey: null,
      schemaVersion: 7,
      hardwareKey: info.hardwareKey ?? null,
    },
    displayTags: {},
  });
  window.xlr = xlr;

  const ready = xlr.init().then((r) => xlr.playSchedules(r));
  await ready;

  const handlers = {
    // {loop, unique, overlays}: unique must land before the loop, or XLR falls back to the splash.
    async layouts({ loop = [], unique = [], overlays = [] }) {
      await xlr.updateScheduleLayouts(unique);
      xlr.emitter.emit('updateLoop', loop);
      xlr.emitter.emit('updateOverlays', overlays);
    },
    control({ route, body = {} }) {
      const id = body.id != null ? String(body.id) : undefined;
      if (route === '/trigger') xlr.triggerAction(String(body.trigger), id);
      else if (route === '/duration/expire') xlr.expireWidget(id);
      else if (route === '/duration/extend') xlr.extendWidgetDuration(id, Number(body.duration));
      else if (route === '/duration/set') xlr.setWidgetDuration(id, Number(body.duration));
    },
    // Shows the display code (ACTIVATION) or why the CMS is not playing to us yet (e.g. not
    // authorised). Collection errors are not shown: cached content keeps playing through them.
    status({ code, message }) {
      if (code !== 'ERROR') document.getElementById('status').textContent = code === 'READY' ? '' : message || code;
    },
    xmr(msg) {
      if (msg.action === 'triggerWebhook') xlr.triggerAction(String(msg.triggerCode), msg.widgetId && String(msg.widgetId));
      // Everything else (collectNow, changeLayout, screenShot...) is the core's job.
    },
  };

  // EventSource reconnects by itself, and the core resends the current loop on connect.
  const events = new EventSource('/events');
  for (const [name, fn] of Object.entries(handlers)) {
    events.addEventListener(name, (e) => {
      let data;
      try { data = JSON.parse(e.data); } catch { return console.error('bad event', name, e.data); }
      Promise.resolve(fn(data)).catch((err) => console.error(name, err));
    });
  }
}

start().catch((err) => {
  console.error('XLR failed to start', err);
  setTimeout(() => location.reload(), 10000); // the kiosk has no one to press F5
});
