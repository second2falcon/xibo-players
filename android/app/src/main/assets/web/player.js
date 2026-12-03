// Glue between the native player core and XLR (xibo-layout-renderer).
// Served by the core at http://localhost:9696/, next to the library at /files/.
// The native side pushes with xiboPlayer.onLayouts(json) / xiboPlayer.onXmr(action, json)
// and is reachable as window.Android (layouts(), collectNow()).
(function () {
  'use strict';
  var APP_HOST = location.origin + '/files/';
  var XLR = window.XiboLayoutRenderer.default;
  var xlr = null;

  // XLR's "electron" platform reads everything from appHost; that is exactly what the core serves.
  var options = {
    appHost: APP_HOST,
    htmlPackageUrl: APP_HOST + 'html-package/', // GUESS: core must extract .htz here like Electron
    platform: 'electron',
    config: { cmsUrl: '', cmsKey: '', schemaVersion: 7, hardwareKey: '' },
    displayTags: {},
  };

  // Splash until the first schedule arrives (same as Electron's DefaultLayout with 0.xlf).
  var splash = { id: 0, layoutId: 0, path: '0.xlf', shortPath: '0.xlf', duration: 0, response: null };

  // XLR reports proof-of-play and faults on BroadcastChannels in Electron mode.
  // v1: log them; the core does not take stats from the page yet.
  ['statsBC', 'player-faults-bc'].forEach(function (name) {
    new BroadcastChannel(name).onmessage = function (e) { console.log('[' + name + ']', JSON.stringify(e.data)); };
  });

  function apply(data) {
    if (!xlr || !data) return;
    if (data.uniqueLayouts) xlr.updateScheduleLayouts(data.uniqueLayouts);
    if (data.loop) xlr.emitter.emit('updateLoop', data.loop);
    if (data.overlays) xlr.emitter.emit('updateOverlays', data.overlays);
  }

  window.xiboPlayer = {
    onLayouts: apply,
    onXmr: function (action, msg) {
      if (!xlr) return;
      if (action === 'triggerWebhook') {
        xlr.triggerAction(msg.triggerCode, msg.widgetId);
      } else if (action === 'changeLayout') {
        xlr.playInterruptLayout({ layoutId: msg.layoutId, path: msg.layoutId + '.xlf', response: null });
      }
      // collectNow is handled in the core; other actions are not wired up in v1.
    },
  };

  xlr = XLR([splash], [], options);
  xlr.init().then(function (res) {
    return xlr.playSchedules(res);
  }).then(function () {
    // Pull whatever the core already has; later updates are pushed.
    apply(JSON.parse(window.Android ? window.Android.layouts() : 'null'));
  }).catch(function (e) {
    console.error('XLR failed to start', e && e.stack || e);
  });
})();
