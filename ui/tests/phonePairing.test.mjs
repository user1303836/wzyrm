import assert from 'node:assert/strict';
import { test } from 'node:test';
import { connectEventSocket } from '../src/lib/api.ts';
import { isPairingRoute, parsePairingLink } from '../src/lib/pairing.ts';
import { canRetryPairingLink, joinPairing } from '../src/lib/pairingClient.ts';

const origin = 'https://home.example.ts.net';
const device = { device_name: 'iPhone', device_kind: 'ios', device_platform: 'iOS Safari' };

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

test('a suspended phone resumes WSS with the last sequence, ignoring stale callbacks and cleaning up', t => {
  const document = new EventTarget();
  const location = new URL(origin);
  const sockets = [];
  class Socket {
    constructor(url) { this.url = url; sockets.push(this); }
    close() { this.closed = true; }
  }
  for (const [key, value] of Object.entries({
    document, location, window: { location }, WebSocket: Socket, localStorage: { getItem: () => null }
  })) {
    const previous = Object.getOwnPropertyDescriptor(globalThis, key);
    Object.defineProperty(globalThis, key, { configurable: true, value });
    t.after(() => previous ? Object.defineProperty(globalThis, key, previous) : delete globalThis[key]);
  }
  const visibility = hidden => {
    document.hidden = hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  };
  let now = 100;
  t.mock.method(Date, 'now', () => now);
  let since = 0;
  const states = [];
  const stop = connectEventSocket({
    getSinceSeq: () => since,
    onStatusChange: ok => states.push(ok),
    onEvent: ev => { since = ev.seq; }
  });
  t.after(stop);
  assert.equal(sockets[0].url, 'wss://home.example.ts.net/api/v1/events?since_seq=0');
  sockets[0].onopen();
  sockets[0].onmessage({ data: '{"seq":7}' });
  visibility(true);
  now += 1000;
  visibility(false);
  assert.equal(sockets.length, 1);
  visibility(true);
  now += 40000;
  visibility(false);
  assert.ok(sockets[0].closed);
  assert.equal(sockets[1].url, 'wss://home.example.ts.net/api/v1/events?since_seq=7');
  sockets[1].onopen();
  sockets[0].onerror();
  sockets[0].onmessage({ data: '{"seq":90}' });
  sockets[0].onclose();
  assert.equal(since, 7);
  assert.deepEqual(states, [true, false, true]);
  assert.ok(!sockets[1].closed);
  visibility(true);
  sockets[1].onclose();
  visibility(false);
  assert.equal(sockets.length, 3);
  stop();
  visibility(true);
  now += 40000;
  visibility(false);
  assert.equal(sockets.length, 3);
  assert.ok(sockets[2].closed);
});
