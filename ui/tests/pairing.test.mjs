import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  createPairingSession, denyPairingSession, enableTailscaleServe, getPairingSession, HttpError,
  isLoopbackHub, normalizeHubUrl, startEmbeddedTailscale, testHubConnection
} from '../src/lib/api.ts';
import {
  formatPairingCodeInput,
  formatShortHubAddress,
  isLanHubUrl,
  mergeDiscoveredHubs,
  normalizePairingCode,
  parsePairingLink,
  pairingState,
  pairingArrival,
  pairingCodes,
  privateAccessUrl,
  retryTailscalePairing
} from '../src/lib/pairing.ts';
import { joinPairing, probeTailscaleUpgrade } from '../src/lib/pairingClient.ts';
import { generateQrCode } from '../src/lib/qr.ts';

const origin = 'https://studio.example.ts.net';
const device = { device_name: 'Studio', device_kind: 'desktop', device_platform: 'macOS' };

function mockStorage(t, getItem) {
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem } });
  t.after(() => storage ? Object.defineProperty(globalThis, 'localStorage', storage) : delete globalThis.localStorage);
}

test('a bare Wi-Fi address asks for approval without reusing the current hub credential', async t => {
  mockStorage(t, key => key === 'wzyrm_token' ? 'old-library-secret' : null);
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, 'http://192.168.1.10:7433/api/v1/status');
    assert.equal(new Headers(opts.headers).get('authorization'), null);
    return Response.json({ error: 'pairing_required' }, { status: 401 });
  });
  const result = await testHubConnection('192.168.1.10:7433');
  assert.equal(result.ok, false);
  assert.match(result.error, /pairing link/);
  assert.equal(isLoopbackHub('http://[::1]:7433'), true);
  assert.equal(isLoopbackHub('http://localhost:7433'), true);
  assert.equal(isLoopbackHub('http://localhost.example.org:7433'), false);
  assert.equal(isLoopbackHub('http://192.168.1.10:7433'), false);
});

test('a copied QR link, ID and token link, or fragment yields only the hub origin and pairing credentials', () => {
  const lan = 'http://192.168.1.10:7433';
  assert.deepEqual(parsePairingLink('  ' + lan + '/pair?p=abc012\n'), { hubUrl: lan, pairToken: 'abc012' });
  for (const suffix of ['/#pair=abc', '/#pair/abc', '/#/pair?p=abc', '/pair#token=abc']) {
    assert.deepEqual(parsePairingLink(origin + suffix), { hubUrl: origin, pairToken: 'abc' });
  }
  for (const suffix of [
    '/pair?id=one&token=T-1', '/pair/?token=T%2D1&id=one', '/pair?id=one#token=T-1',
    '/#pair?id=one&token=T-1', '/#pair=one&token=T-1', '/#/pair/one/T-1', '/#pair?pair_token=T-1&id=one'
  ]) {
    assert.deepEqual(parsePairingLink(origin + suffix), { hubUrl: origin, id: 'one', pairToken: 'T-1' }, suffix);
  }
});

test('ordinary hub addresses, malformed links and conflicting credentials never initiate pairing', () => {
  for (const input of [
    '', origin, origin + '/', '/pair?p=abc', 'file:///pair?p=abc', 'https://user:pass@host/pair?p=abc',
    'https://host:0/pair?p=abc', 'https:///host/pair?p=abc', 'http://host\\bad/pair?p=abc',
    ...['/?p=x', '/app?p=abc', '/pair', '/pair?id=s', '/pair?p=', '/pair?p=t&token=t', '/pair?p=bad%20token',
      '/pair?id=i&id=i&p=t', '/pair?p=x#token=other', '/pair?id=&token=x', '/#pair', '/#pair/a/b/c',
      '/#pair?token=t&id=%2Fbad', '/#pair?token=x#other', '/pair?p=' + 'x'.repeat(513)].map(s => origin + s)
  ]) assert.equal(parsePairingLink(input), null, input);
});

test('waiting and requested are pending, approval does not mean a device has claimed access', () => {
  assert.deepEqual(['waiting', 'requested', 'approved', 'claimed', 'connected', 'expired', 'denied'].map(pairingState),
    ['waiting', 'waiting', 'approved', 'connected', 'connected', 'expired', 'denied']);
});

test('the first live item belongs to the claimed device even with duplicate device names', () => {
  const payload = { id: 'photo', device: 'iPhone', attachments: [{ kind: 'image', filename: 'first.jpg' }] };
  const arrival = { type: 'item.created', actor_id: 'device:one', client_id: 'remote', item_id: payload.id, payload };
  assert.equal(pairingArrival(arrival, 'one', 'self'), payload);
  for (const changes of [
    { actor_id: 'device:two' }, { actor_id: 'local-owner' }, { type: 'item.updated' },
    { replayed: true }, { restored: true }, { client_id: 'self' }, { item_id: 'different' }, { payload: null }
  ]) assert.equal(pairingArrival({ ...arrival, ...changes }, 'one', 'self'), null);
  assert.equal(pairingArrival(arrival, undefined, 'self'), null);
});

test('a ready embedded hub returns a link through loopback without a WebView DNS or HTTPS probe', async t => {
  const local = 'http://127.0.0.1:7433';
  mockStorage(t, key => key === 'wzyrm_hub_url' ? local : null);
  const link = { id: 's1', method: 'tailscale', pair_url: origin + '/pair?p=fresh' };
  const problem = { error: 'tailscale_https_disabled', action: 'enable_https', message: 'Turn on HTTPS Certificates.' };
  let count = 0;
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(url, local + '/api/v1/pairing');
    assert.equal(opts.method, 'POST');
    assert.deepEqual(JSON.parse(opts.body), { method: 'tailscale' });
    return ++count === 1 ? Response.json(problem, { status: 409 }) : Response.json(link, { status: 201 });
  });
  const links = pairingCodes(createPairingSession, denyPairingSession);
  await assert.rejects(links.next('tailscale'), err => err instanceof HttpError && err.data.action === 'enable_https');
  assert.deepEqual(await links.next('tailscale'), link);
  assert.equal(count, 2);
});

test('Anywhere retries only provisioning and initiated setup, with a finite deadline', () => {
  assert.equal(retryTailscalePairing('wait', '', 59_999), true);
  assert.equal(retryTailscalePairing('wait', '', 60_000), false);
  for (const setup of ['connect_tailscale', 'enable_serve']) {
    assert.equal(retryTailscalePairing(setup, '', 0), false);
    assert.equal(retryTailscalePairing(setup, setup, 119_999), true);
    assert.equal(retryTailscalePairing(setup, setup, 120_000), false);
    assert.equal(retryTailscalePairing('wait', setup, 75_000), true);
    for (const action of ['retry', 'enable_https', 'unexpected']) {
      assert.equal(retryTailscalePairing(action, setup, 0), false);
    }
  }
  assert.equal(retryTailscalePairing('enable_serve', 'connect_tailscale', 0), false);
});

test('host pairing requests bound a stalled hub, bypass cached polls and respect cancellation', async t => {
  mockStorage(t, () => null);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  t.mock.method(globalThis, 'fetch', async (_, { signal, cache }) => {
    assert.equal(cache, 'no-store');
    return new Promise((_, reject) => signal.addEventListener('abort', () => reject(signal.reason), { once: true }));
  });
  const ctrl = new AbortController();
  const poll = getPairingSession('id', ctrl.signal);
  ctrl.abort();
  await assert.rejects(poll, { name: 'AbortError' });
  for (const request of [() => createPairingSession('tailscale'), startEmbeddedTailscale, enableTailscaleServe]) {
    const pending = request();
    t.mock.timers.tick(25_000);
    await assert.rejects(pending, /took too long/);
  }
});

test('private access requires HTTPS, including when embedded Tailscale is signed in', () => {
  const ready = { connected: true, serve_active: true, serve_verified: true, serve_url: origin, dns_name: 'Studio.example.ts.net.' };
  for (const embedded_active of [true, false]) {
    const ts = { ...ready, embedded_active };
    assert.equal(privateAccessUrl(ts), origin);
    assert.equal(privateAccessUrl({ ...ts, issue: 'network' }), origin);
    assert.equal(privateAccessUrl({ ...ts, dns_name: 'other.example.ts.net' }), null);
    assert.equal(privateAccessUrl({ ...ts, serve_url: origin + '/other' }), null);
    for (const issue of ['starting', 'https_disabled', 'listener_failed', 'cert_failed', 'cert_pending']) {
      assert.equal(privateAccessUrl({ ...ts, issue }), null);
    }
    for (const patch of [{ connected: false }, { serve_active: false }, { serve_verified: false }, { serve_url: 'http://studio.ts.net' }]) {
      assert.equal(privateAccessUrl({ ...ts, ...patch }), null);
    }
  }
});

test('switching methods explicitly requests a new link and retires each previous code', async t => {
  mockStorage(t, () => null);
  const chosen = [];
  const retired = [];
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(opts.method, 'POST');
    if (url.endsWith('/deny')) {
      retired.push(url.split('/').at(-2));
      return Response.json({ status: 'denied' });
    }
    assert.equal(url, '/api/v1/pairing');
    const { method } = JSON.parse(opts.body);
    chosen.push(method);
    return Response.json({ id: 's' + chosen.length, method, state: 'waiting' }, { status: 201 });
  });
  const links = pairingCodes(createPairingSession, denyPairingSession);
  const ids = [];
  for (const method of ['lan', 'tailscale', 'lan']) ids.push((await links.next(method)).id);
  assert.deepEqual(chosen, ['lan', 'tailscale', 'lan']);
  assert.deepEqual(ids, ['s1', 's2', 's3']);
  assert.deepEqual(retired, ['s1', 's2']);
});

test('a slow response or mismatched legacy hub never replaces the selected code', async () => {
  const slow = Promise.withResolvers();
  const retired = [];
  const links = pairingCodes(method => method === 'lan' ? slow.promise : Promise.resolve({ id: 'new', method }),
    async id => retired.push(id));
  const old = links.next('lan');
  assert.equal((await links.next('tailscale')).id, 'new');
  slow.resolve({ id: 'stale', method: 'lan' });
  assert.equal(await old, null);
  assert.deepEqual(retired, ['stale']);
  const legacy = pairingCodes(async () => ({ id: 'legacy', method: 'tailscale' }), async id => retired.push(id));
  await assert.rejects(legacy.next('lan'), /Update wzyrm/);
  assert.deepEqual(retired, ['stale', 'legacy']);
});

test('desktop pairing verifies the code then claims once without sending the old hub token', async t => {
  mockStorage(t, key => key === 'wzyrm_token' ? 'old-library-secret' : null);
  const steps = [];
  const calls = [];
  const request = { id: 's1', verify_code: '001 234', library_id: 'lib1', hub_name: 'Home' };
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(opts.credentials, 'same-origin');
    assert.equal(opts.redirect, 'error');
    assert.equal(opts.cache, 'no-store');
    assert.equal(new Headers(opts.headers).get('authorization'), null);
    const path = url.replace(origin + '/api/v1/pairing/', '');
    calls.push(path);
    if (path === 'request') {
      assert.deepEqual(JSON.parse(opts.body), { ...device, id: 's1', pair_token: 'abc' });
      return Response.json({ ...request, status: 'requested' });
    }
    if (path.startsWith('poll?')) {
      if (calls.length === 2) throw new TypeError('brief Wi-Fi interruption');
      return Response.json({ ...request, status: 'approved' });
    }
    assert.equal(path, 'claim');
    assert.deepEqual(JSON.parse(opts.body), { id: 's1', pair_token: 'abc' });
    return Response.json({ session_token: 'wzyrm_dev_claimed', device: { id: 'd1' }, library_id: 'lib1' });
  });
  const target = parsePairingLink(origin + '/pair?id=s1&token=abc');
  const reply = await joinPairing(target, device, new AbortController().signal, step => steps.push(step));
  assert.equal(reply.session_token, 'wzyrm_dev_claimed');
  assert.deepEqual(calls, ['request', 'poll?id=s1&pair_token=abc', 'poll?id=s1&pair_token=abc', 'claim']);
  assert.deepEqual(steps, [false, true].map(approved => ({ name: 'Home', code: '001 234', approved })));
});

test('a successful claim must refer to the same library and return a device credential', async t => {
  let reply;
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/request')) return Response.json({
      id: 's1', status: 'approved', library_id: 'lib1', verify_code: '123456'
    });
    assert.equal(url, origin + '/api/v1/pairing/claim');
    return Response.json(reply);
  });
  for (reply of [
    { device: { id: 'd' }, session_token: 'other', library_id: 'lib2' },
    { device: { id: 'd' }, library_id: 'lib1' },
    { session_token: 'missing-device', library_id: 'lib1' }
  ]) {
    await assert.rejects(joinPairing({ hubUrl: origin, pairToken: 'abc' }, device, new AbortController().signal,
      () => {}), /confirm this library/);
  }
});

test('nearby pairing supports existing clients, and cancellation prevents a late claim', async t => {
  const ctrl = new AbortController();
  let count = 0;
  t.mock.method(globalThis, 'fetch', async url => {
    assert.equal(url, origin + '/api/v1/pairing/nearby-request');
    count++;
    return Response.json({ id: 's1', verify_code: '012345', pair_token: 'abc', status: 'requested' });
  });
  await assert.rejects(joinPairing({ hubUrl: origin }, device, ctrl.signal, () => ctrl.abort()), { name: 'AbortError' });
  assert.equal(count, 1);
});

test('a mismatched session, denial, or expired code cannot proceed to claim', async t => {
  const target = { hubUrl: origin, pairToken: 'abc', id: 's1' };
  const request = { id: 's1', verify_code: '012345', status: 'approved' };
  let next;
  t.mock.method(globalThis, 'fetch', async url => {
    assert.equal(url, origin + '/api/v1/pairing/request');
    return Response.json({ ...request, ...next });
  });
  for (const changes of [{ id: 's2' }, { verify_code: '' }, { status: 'denied' }, { status: 'expired' }, { status: 'claimed' }]) {
    next = changes;
    await assert.rejects(joinPairing(target, device, new AbortController().signal, () => assert.fail('unexpected confirmation')),
      /match|denied|expired|already been used/);
  }
});

test('long Tailscale links keep the alignment patterns that cross QR timing lines', () => {
  const link = 'https://long-studio-computer-name.example-library.ts.net/pair?p=' + 'a'.repeat(48);
  for (const [version, length] of [[7, 115], [8, 140], [9, 166], [10, 213]]) {
    const qr = generateQrCode(link.padEnd(length, 'b'));
    assert.equal(qr.version, version);
    const center = Math.floor(qr.size / 2);
    for (const [row, col] of [[6, center], [center, 6]]) {
      for (let i = -2; i <= 2; i++) for (let j = -2; j <= 2; j++) {
        const distance = Math.max(Math.abs(i), Math.abs(j));
        assert.equal(qr.modules[(row + i) * qr.size + col + j], Number(distance !== 1));
      }
    }
  }
});

test('hub address normalization handles bare Tailscale hosts, trailing dots, and LAN addresses', () => {
  assert.equal(normalizeHubUrl('jeremys-mac-mini.tail6fb64f.ts.net'), 'https://jeremys-mac-mini.tail6fb64f.ts.net');
  assert.equal(normalizeHubUrl('jeremys-mac-mini.tail6fb64f.ts.net.'), 'https://jeremys-mac-mini.tail6fb64f.ts.net');
  assert.equal(normalizeHubUrl('192.168.1.50:7433'), 'http://192.168.1.50:7433');
  assert.equal(normalizeHubUrl('home-nas.local:7433/'), 'http://home-nas.local:7433');
  assert.equal(normalizeHubUrl('100.64.0.5:7433'), 'http://100.64.0.5:7433');

  assert.equal(formatShortHubAddress('https://jeremys-mac-mini.tail6fb64f.ts.net/pair?p=secret'), 'jeremys-mac-mini.tail6fb64f.ts.net');
  assert.equal(formatShortHubAddress('http://192.168.1.50:7433/pair?p=secret'), '192.168.1.50:7433');
  assert.equal(isLanHubUrl('http://192.168.1.50:7433'), true);
  assert.equal(isLanHubUrl('http://studio.local:7433'), true);
  assert.equal(isLanHubUrl('https://studio.tail6fb64f.ts.net'), false);
  assert.equal(isLanHubUrl('http://127.0.0.1:7433'), false);
});

test('6-digit code normalization, input formatting, and request-by-code pairing flow', async t => {
  assert.equal(normalizePairingCode('482 910'), '482910');
  assert.equal(normalizePairingCode('482-910'), '482910');
  assert.equal(normalizePairingCode('482910'), '482910');
  assert.equal(normalizePairingCode('48291'), null);
  assert.equal(normalizePairingCode('48291a'), null);
  assert.equal(formatPairingCodeInput('48291099'), '482 910');
  assert.equal(formatPairingCodeInput('48a2'), '482');

  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    const path = url.replace(origin + '/api/v1/pairing/', '');
    calls.push(path);
    if (path === 'request-by-code') {
      assert.deepEqual(JSON.parse(opts.body), { ...device, verify_code: '482910' });
      return Response.json({
        id: 's-code',
        pair_token: 'fresh-claim-tok',
        verify_code: '482 910',
        status: 'requested',
        library_id: 'lib1',
        hub_name: 'Mac mini'
      });
    }
    if (path.startsWith('poll?')) {
      assert.equal(path, 'poll?id=s-code&pair_token=fresh-claim-tok');
      return Response.json({ id: 's-code', verify_code: '482 910', status: 'approved' });
    }
    assert.equal(path, 'claim');
    assert.deepEqual(JSON.parse(opts.body), { id: 's-code', pair_token: 'fresh-claim-tok' });
    return Response.json({
      session_token: 'wzyrm_dev_code_ok',
      device: { id: 'd2', name: 'Studio' },
      library_id: 'lib1'
    });
  });

  const steps = [];
  const reply = await joinPairing(
    { hubUrl: origin, verifyCode: '482 910' },
    device,
    new AbortController().signal,
    step => steps.push(step)
  );
  assert.equal(reply.session_token, 'wzyrm_dev_code_ok');
  assert.deepEqual(calls, ['request-by-code', 'poll?id=s-code&pair_token=fresh-claim-tok', 'claim']);
  assert.deepEqual(steps, [
    { name: 'Mac mini', code: '482 910', approved: false },
    { name: 'Mac mini', code: '482 910', approved: true }
  ]);
});

test('mergeDiscoveredHubs deduplicates LAN and Tailscale by library_id preferring Tailscale and excludes self', () => {
  const merged = mergeDiscoveredHubs(
    [
      { name: 'Mac mini', host: 'mac-mini.local', ip: '192.168.1.40', port: 7433, url: 'http://192.168.1.40:7433', library_id: 'lib-mini', role: 'desktop', pair_enabled: true, transport: 'lan' },
      { name: 'Home NAS', host: 'nas.local', ip: '192.168.1.50', port: 7433, url: 'http://192.168.1.50:7433', library_id: 'lib-nas', role: 'nas', pair_enabled: true, transport: 'lan' },
      { name: 'Self', host: 'self.local', ip: '192.168.1.99', port: 7433, url: 'http://192.168.1.99:7433', library_id: 'lib-self', role: 'desktop', pair_enabled: true, transport: 'lan' }
    ],
    [
      { name: "Jeremy's Mac mini", host: 'jeremys-mac-mini.tail6fb64f.ts.net', ip: '100.64.0.10', port: 443, url: 'https://jeremys-mac-mini.tail6fb64f.ts.net', library_id: 'lib-mini', role: 'desktop', pair_enabled: true, transport: 'tailscale', tailscale_url: 'https://jeremys-mac-mini.tail6fb64f.ts.net' },
      { name: 'Self TS', host: 'self.tail6fb64f.ts.net', ip: '100.64.0.1', port: 443, url: 'https://self.tail6fb64f.ts.net', library_id: 'lib-self', role: 'desktop', pair_enabled: true, transport: 'tailscale' }
    ],
    'lib-self'
  );
  assert.equal(merged.length, 2);
  const mini = merged.find(h => h.library_id === 'lib-mini');
  assert.equal(mini.transport, 'tailscale');
  assert.equal(mini.url, 'https://jeremys-mac-mini.tail6fb64f.ts.net');
  const nas = merged.find(h => h.library_id === 'lib-nas');
  assert.equal(nas.transport, 'lan');
});

test('probeTailscaleUpgrade promotes LAN hub to verified Tailscale HTTPS and falls back safely', async t => {
  const lan = 'http://192.168.1.40:7433';
  const ts = 'https://mini.tail6fb64f.ts.net';

  // 1. Reachable with matching library_id + valid authenticated status + credentials: omit -> upgrades!
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(opts.credentials, 'omit');
    if (url === ts + '/api/v1/health') {
      assert.equal(opts.headers, undefined);
      return Response.json({ ok: true, service: 'wzyrm', library_id: 'lib-mini' });
    }
    if (url === ts + '/api/v1/status') {
      assert.equal(opts.headers.Authorization, 'Bearer wzyrm_dev_abc');
      return Response.json({ hub: { library_id: 'lib-mini' } });
    }
    throw new Error('unexpected url: ' + url);
  });
  assert.equal(await probeTailscaleUpgrade(lan, ts, 'lib-mini', 'wzyrm_dev_abc'), ts);

  // 2. Already on Tailscale -> skips probe and returns null.
  assert.equal(await probeTailscaleUpgrade(ts, ts, 'lib-mini', 'wzyrm_dev_abc'), null);

  // 3. Empty/missing expectedLibraryId or invalid origin -> rejected BEFORE any fetch!
  let fetchCalled = false;
  t.mock.method(globalThis, 'fetch', async () => {
    fetchCalled = true;
    return Response.json({ ok: true });
  });
  for (const [badTs, badLib] of [
    [ts, ''],
    [ts, undefined],
    [ts, '   '],
    ['http://mini.tail6fb64f.ts.net', 'lib-mini'],
    ['https://localhost', 'lib-mini'],
    ['https://foo.localhost', 'lib-mini'],
    ['https://100.64.0.1', 'lib-mini'],
    ['https://[fd7a:115c:a1e0::1]', 'lib-mini'],
    ['https://mini.tail6fb64f.ts.net/extra', 'lib-mini'],
    ['https://mini.tail6fb64f.ts.net?foo=1', 'lib-mini'],
    ['https://mini.tail6fb64f.ts.net#frag', 'lib-mini'],
    ['https://user:pass@mini.tail6fb64f.ts.net', 'lib-mini']
  ]) {
    assert.equal(await probeTailscaleUpgrade(lan, badTs, badLib, 'wzyrm_dev_abc'), null, `${badTs} (${badLib})`);
  }
  assert.equal(fetchCalled, false, 'invalid origin or empty library_id must not trigger fetch');

  // 4. Mismatched library_id, missing health.library_id, or wrong health.service -> refuses upgrade AND never sends Authorization!
  for (const badHealth of [
    { ok: true, service: 'wzyrm', library_id: 'wrong-lib' },
    { ok: true, service: 'wzyrm' },
    { ok: true, service: 'grafana', library_id: 'lib-mini' }
  ]) {
    const calledUrls = [];
    t.mock.method(globalThis, 'fetch', async (url, opts) => {
      calledUrls.push(url);
      assert.equal(opts.credentials, 'omit');
      if (url.endsWith('/api/v1/status')) {
        assert.fail('must never send Authorization to unverified origin');
      }
      return Response.json(badHealth);
    });
    assert.equal(await probeTailscaleUpgrade(lan, ts, 'lib-mini', 'wzyrm_dev_abc'), null);
    assert.deepEqual(calledUrls, [ts + '/api/v1/health']);
  }

  // 5. Missing status.hub.library_id -> rejected!
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    assert.equal(opts.credentials, 'omit');
    if (url === ts + '/api/v1/health') {
      return Response.json({ ok: true, service: 'wzyrm', library_id: 'lib-mini' });
    }
    return Response.json({ hub: {} });
  });
  assert.equal(await probeTailscaleUpgrade(lan, ts, 'lib-mini', 'wzyrm_dev_abc'), null);

  // 6. Unreachable / network error -> falls back silently to null!
  t.mock.method(globalThis, 'fetch', async () => { throw new TypeError('network down'); });
  assert.equal(await probeTailscaleUpgrade(lan, ts, 'lib-mini', 'wzyrm_dev_abc'), null);
});
