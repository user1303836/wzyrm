import assert from 'node:assert/strict';
import { test } from 'node:test';
import { connectEventSocket } from '../src/lib/api.ts';
import { androidPairingIntent, isPairingRoute, isSessionRejection, parsePairingLink } from '../src/lib/pairing.ts';
import { canRetryPairingLink, hasPairedSession, joinPairing, saveAndroidSession } from '../src/lib/pairingClient.ts';

const origin = 'https://home.example.ts.net';
const device = { device_name: 'iPhone', device_kind: 'ios', device_platform: 'iOS Safari' };

test('the camera passes only the unused invite to the installed Android package', () => {
  for (const hub of ['http://192.168.1.4:8791', origin]) {
    for (const suffix of ['/pair?p=one%2Btwo&id=abc', '/#pair=abc&token=one%2Btwo']) {
      const link = parsePairingLink(hub + suffix);
      const intent = new URL(androidPairingIntent(link));
      assert.equal(intent.protocol, 'intent:');
      assert.equal(intent.host, 'pair');
      assert.equal(intent.hash, '#Intent;scheme=wzyrm;package=io.wzyrm.android;end');
      assert.deepEqual(Object.fromEntries(intent.searchParams), { url: hub, p: 'one+two', id: 'abc' });
    }
  }
});

test('restoring a QR route checks its own cookie before attempting to spend the invite', async t => {
  let result;
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, '/api/v1/bootstrap');
    assert.equal(opts.credentials, 'same-origin');
    assert.equal(opts.referrerPolicy, 'no-referrer');
    assert.equal(opts.redirect, 'error');
    assert.equal(opts.cache, 'no-store');
    assert.equal(opts.headers, undefined);
    if (!result) throw new TypeError('offline');
    return result;
  });
  const probe = () => hasPairedSession(new AbortController().signal);
  result = Response.json({ device_id: 'android' });
  assert.equal(await probe(), true);
  result = Response.json({ device_id: '' });
  assert.equal(await probe(), false, 'local owner has no device cookie');
  for (const error of ['pairing_required', 'invalid_device_session']) {
    result = Response.json({ error }, { status: 401 });
    assert.equal(await probe(), false);
    assert.equal(isSessionRejection(401, error), true);
    assert.equal(isSessionRejection(503, error), false);
  }
  assert.equal(isSessionRejection(401, 'unauthorized'), false);
  assert.equal(isSessionRejection(401, 'unauthorized', true), true);
  for (result of [
    null, Response.json({ ok: true }), new Response('Auth proxy', { status: 401 }),
    Response.json({ error: 'auth_unavailable' }, { status: 503 })
  ]) {
    await assert.rejects(probe(), canRetryPairingLink);
  }
});

test('native pairing waits for a durable acknowledgement and never forwards the device token', async () => {
  const abort = new AbortController();
  const bridge = { postMessage(value) { assert.equal(value, 'library'); } };
  const save = () => saveAndroidSession(bridge, 'library', abort.signal);
  const saved = save();
  bridge.onmessage({ data: 'saved' });
  await saved;
  assert.equal(bridge.onmessage, null);
  const failed = save();
  bridge.onmessage({ data: 'failed' });
  await assert.rejects(failed, /save/);
  const cancelled = save();
  abort.abort();
  await assert.rejects(cancelled, { name: 'AbortError' });
  assert.equal(bridge.onmessage, null);
  await saveAndroidSession(undefined, 'library', new AbortController().signal);
});

test('phone links enter the pairing screen before normal navigation consumes their fragment', () => {
  for (const suffix of ['/pair', '/pair/', '/pair?p=qr', '/#pair=qr', '/#/pair?id=one&token=qr']) {
    assert.equal(isPairingRoute(new URL(origin + suffix)), true, suffix);
  }
  for (const suffix of ['/', '/#channel/general', '/#pair', '/#pair?p=a&p=b', '/?p=qr']) {
    assert.equal(isPairingRoute(new URL(origin + suffix)), false, suffix);
  }
});

test('phone QR retries distinguish a transient failure from an unusable link', async t => {
  const link = parsePairingLink(origin + '/pair?p=qr');
  let status;
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, origin + '/api/v1/pairing/request');
    assert.equal(opts.credentials, 'same-origin');
    assert.equal(opts.referrerPolicy, 'no-referrer');
    if (!status) throw new TypeError('unavailable');
    return Response.json({}, { status });
  });
  for (status of [0, 403, 404, 409, 410, 429, 503]) {
    await assert.rejects(joinPairing(link, device, new AbortController().signal, () => assert.fail()), error => {
      assert.equal(canRetryPairingLink(error), [0, 429, 503].includes(status), String(status));
      return true;
    });
  }
});

function phoneSocket(t, { tauri = false } = {}) {
  const document = new EventTarget();
  const location = new URL(origin);
  const connection = Object.assign(new EventTarget(), { type: 'wifi' });
  const window = Object.assign(new EventTarget(), { location, navigator: { connection } });
  if (tauri) window.__TAURI_INTERNALS__ = {};
  const sockets = [];
  class Socket {
    constructor(url) { this.url = url; sockets.push(this); }
    close() { this.closed = true; }
  }
  for (const [key, value] of Object.entries({
    document, location, window, WebSocket: Socket,
    localStorage: { getItem: key => tauri && key === 'wzyrm_hub_url' ? origin : null }
  })) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, value });
    t.after(() => previous ? Object.defineProperty(globalThis, key, previous) : delete globalThis[key]);
  }
  const visibility = hidden => {
    document.hidden = hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  };
  const show = persisted => window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted }));
  const network = type => {
    connection.type = type;
    connection.dispatchEvent(new Event('change'));
  };
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: 100 });
  let since = 0;
  const states = [];
  const stop = connectEventSocket({
    getSinceSeq: () => since,
    onStatusChange: (ok, resumed) => states.push(ok ? (resumed ? 'resumed' : 'open') : 'closed'),
    onEvent: ev => { since = ev.seq; }
  });
  t.after(stop);
  assert.equal(sockets[0].url, 'wss://home.example.ts.net/api/v1/events?since_seq=0');
  sockets[0].onopen();
  sockets[0].onmessage({ data: '{"seq":7}' });
  return { sockets, states, visibility, show, network, stop, tick: ms => t.mock.timers.tick(ms) };
}

for (const ms of [5000, 40000]) {
  test(`a ${ms}ms suspension replays from the last sequence once and ignores stale callbacks`, t => {
    const { sockets, states, visibility, show, network, stop, tick } = phoneSocket(t);
    visibility(true);
    tick(1000);
    visibility(false);
    assert.equal(sockets.length, 1);
    visibility(true);
    tick(ms);
    visibility(false);
    assert.ok(sockets[0].closed);
    assert.equal(sockets[1].url, 'wss://home.example.ts.net/api/v1/events?since_seq=7');
    sockets[1].onopen();
    show(true);
    window.dispatchEvent(new Event('online'));
    sockets[0].onerror();
    sockets[0].onmessage({ data: '{"seq":90}' });
    sockets[0].onclose();
    assert.deepEqual(states, ['open', 'closed', 'resumed']);
    assert.ok(!sockets[1].closed);
    visibility(true);
    sockets[1].onclose();
    visibility(false);
    assert.equal(sockets.length, 3);
    assert.equal(new URL(sockets[2].url).searchParams.get('since_seq'), '7');
    stop();
    visibility(true);
    tick(ms);
    visibility(false);
    show(true);
    network('cellular');
    window.dispatchEvent(new Event('online'));
    assert.equal(sockets.length, 3);
    assert.ok(sockets[2].closed);
  });
}

test('online preempts retry backoff and recovers a half-open socket without a duplicate timer', t => {
  const { sockets, states, tick } = phoneSocket(t);
  sockets[0].onclose();
  window.dispatchEvent(new Event('online'));
  assert.equal(sockets.length, 2);
  sockets[1].onopen();
  sockets[1].onmessage({ data: '{"seq":12}' });
  tick(13000);
  assert.equal(sockets.length, 2);
  window.dispatchEvent(new Event('offline'));
  window.dispatchEvent(new Event('online'));
  assert.ok(sockets[1].closed);
  assert.equal(new URL(sockets[2].url).searchParams.get('since_seq'), '12');
  sockets[2].onopen();
  assert.deepEqual(states, ['open', 'closed', 'resumed', 'closed', 'resumed']);
});

test('restored pages and changed network transports recover without reacting to connection quality', t => {
  const { sockets, visibility, show, network, tick } = phoneSocket(t);
  show(false);
  network('wifi');
  visibility(false);
  assert.equal(sockets.length, 1);
  show(true);
  assert.equal(sockets.length, 2);
  sockets[1].onopen();
  tick(5000);
  network('cellular');
  assert.equal(sockets.length, 3);
  sockets[2].onopen();
  tick(5000);
  network('cellular');
  visibility(true);
  window.dispatchEvent(new Event('online'));
  assert.equal(sockets.length, 3);
  visibility(false);
  assert.equal(sockets.length, 4);
});

test('browser resume signals leave native Tauri event sockets alone', t => {
  const { sockets, visibility, show, network, tick } = phoneSocket(t, { tauri: true });
  visibility(true);
  tick(40000);
  visibility(false);
  network('cellular');
  show(true);
  window.dispatchEvent(new Event('online'));
  assert.equal(sockets.length, 1);
});
