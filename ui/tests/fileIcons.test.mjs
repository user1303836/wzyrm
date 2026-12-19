import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { test } from 'node:test';

const hooks = registerHooks({
  resolve(id, context, next) {
    if (context.parentURL?.endsWith('/native.ts') && id === './usage') {
      return { url: 'data:text/javascript,export const recordFiles = () => {}', shortCircuit: true };
    }
    if (context.parentURL?.includes('/src/lib/') && /^\.\/\w+$/.test(id)) return next(id + '.ts', context);
    return next(id, context);
  }
});
const { fileTypeSymbol, clearFileTypeIconCache, getCachedFileTypeIcon, resolveFileTypeIcon } = await import('../src/lib/fileIcons.ts');
hooks.deregister();

const bytes = readFileSync(new URL('../public/favicon-32.png', import.meta.url));
const icon = 'data:image/png;base64,' + bytes.toString('base64');

function device(t, localResult, respond) {
  clearFileTypeIconCache();
  const calls = [];
  const state = { hub: 'https://first.example', calls };
  globalThis.localStorage = {
    getItem: key => ({ wzyrm_hub_url: state.hub, wzyrm_token: 'hub-token' }[key] ?? null)
  };
  globalThis.window = {
    location: new URL('http://tauri.localhost'),
    __TAURI_INTERNALS__: { invoke: async (command, params) => {
      assert.equal(command, 'get_file_type_icon');
      calls.push(['native', params.extension, params.localPath]);
      return localResult;
    } }
  };
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([init.method ?? 'GET', url, init]);
    return respond(url, init);
  });
  t.after(() => {
    clearFileTypeIconCache();
    delete globalThis.localStorage;
    delete globalThis.window;
  });
  return state;
}

test('machine A uses its registered icon and uploads the PNG once per extension and hub', async t => {
  const state = device(t, icon, () => new Response(null, { status: 204 }));
  assert.equal(await resolveFileTypeIcon('take.XRNS'), icon);
  assert.equal(await resolveFileTypeIcon('next.xrns'), icon);
  const [, [method, url, init]] = state.calls;
  assert.deepEqual(state.calls[0], ['native', 'xrns', null]);
  assert.equal(method, 'PUT');
  assert.equal(url, 'https://first.example/api/v1/ext-icons/xrns');
  assert.equal(init.headers['X-Wzyrm-Icon-Source'], 'registered');
  assert.deepEqual(Buffer.from(await init.body.arrayBuffer()), bytes);
  assert.equal(state.calls.length, 2);
  state.hub = 'https://second.example';
  clearFileTypeIconCache();
  assert.equal(getCachedFileTypeIcon('take.xrns'), undefined);
  assert.equal(await resolveFileTypeIcon('take.xrns'), icon);
  assert.deepEqual(state.calls[3].slice(0, 2), ['PUT', 'https://second.example/api/v1/ext-icons/xrns']);
});

test('machine B without the app reads the shared icon without writing a blank document', async t => {
  const { calls } = device(t, null, () => new Response(bytes, { headers: { 'Content-Type': 'image/png' } }));
  const resolve = () => resolveFileTypeIcon('song.xrns', '/music/song.xrns');
  assert.deepEqual(await Promise.all([resolve(), resolve()]), [icon, icon]);
  assert.equal(getCachedFileTypeIcon('song.xrns'), icon);
  assert.deepEqual(calls[0], ['native', 'xrns', '/music/song.xrns']);
  assert.deepEqual(calls[1].slice(0, 2), ['GET', 'https://first.example/api/v1/ext-icons/xrns']);
  assert.equal(calls[1][2].headers.Authorization, 'Bearer hub-token');
  assert.equal(calls.length, 2);
});

test('no local or shared icon leaves the typographic extension badge', async t => {
  const { calls } = device(t, null, () => new Response(null, { status: 404 }));
  assert.equal(await resolveFileTypeIcon('song.wzyrmxyz12345'), null);
  assert.equal(getCachedFileTypeIcon('song.wzyrmxyz12345'), null);
  assert.deepEqual(calls.map(c => c[0]), ['native', 'GET']);
});

test('malformed native PNG falls through to the hub and cannot be uploaded', async t => {
  const { calls } = device(t, 'data:image/png;base64,YWJj', () => new Response(bytes));
  assert.equal(await resolveFileTypeIcon('song.als'), icon);
  assert.deepEqual(calls.map(c => c[0]), ['native', 'GET']);
});

test('an outstanding native lookup cannot upload or repopulate icons after switching hubs', async t => {
  const pending = Promise.withResolvers();
  const { calls } = device(t, pending.promise, () => new Response(null, { status: 204 }));
  const first = resolveFileTypeIcon('song.als');
  clearFileTypeIconCache();
  pending.resolve(icon);
  assert.equal(await first, null);
  assert.equal(getCachedFileTypeIcon('song.als'), undefined);
  assert.deepEqual(calls.map(c => c[0]), ['native']);
});

test('late shared icons from a previous hub cannot overwrite the new result', async t => {
  const pending = Promise.withResolvers();
  const state = device(t, null, url => url.includes('first.example') ? pending.promise : new Response(null, { status: 404 }));
  delete globalThis.window.__TAURI_INTERNALS__;
  const first = resolveFileTypeIcon('song.als');
  state.hub = 'https://second.example';
  clearFileTypeIconCache();
  assert.equal(await resolveFileTypeIcon('song.als'), null);
  pending.resolve(new Response(bytes));
  assert.equal(await first, null);
  assert.equal(getCachedFileTypeIcon('song.als'), null);
  assert.deepEqual(state.calls.map(c => c[0]), ['GET', 'GET']);
});

test('creative files have deterministic monochrome symbols, including on a fresh browser', () => {
  for (const [icon, extensions] of [
    ['midi', ['mid', 'midi']], ['font', ['ttf', 'otf', 'woff', 'woff2']],
    ['layers', ['psd']], ['image', ['avif', 'svg']], ['waveform', ['aif', 'aiff', 'flac', 'wav']],
    ['book-open', ['epub']], ['file-text', ['pdf']]
  ]) {
    for (const ext of extensions) assert.equal(fileTypeSymbol('Draft.02.' + ext.toUpperCase()), icon);
  }
  assert.equal(fileTypeSymbol('track.als'), null);
  assert.equal(fileTypeSymbol('x.constructor'), null);
});
