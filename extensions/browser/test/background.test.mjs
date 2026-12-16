import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { fetchImageBlob } from '../lib/api.js';

test('Snap resolves a click before the next hover frame and keeps keyboard parent selection', async () => {
  const source = readFileSync(new URL('../content/snap.js', import.meta.url), 'utf8');
  for (const expand of [false, true]) {
    const events = {};
    const frames = new Map();
    let id = 0, sent;
    const node = () => ({
      style: {}, setAttribute() {}, remove() {}, contains: () => false,
      classList: { toggle() {} }, attachShadow: () => ({ getElementById: node })
    });
    const block = left => ({
      nodeType: 1, tagName: 'DIV', isConnected: true,
      getBoundingClientRect: () => ({ left, right: left + 40, top: 0, bottom: 30 })
    });
    const first = block(10), second = block(80);
    first.parentElement = block(0);
    runInNewContext(source, {
      document: {
        createElement: node, documentElement: { clientWidth: 200, clientHeight: 100, appendChild() {} },
        elementsFromPoint: x => [x < 75 ? first : second]
      },
      window: { addEventListener: (name, fn) => { events[name] = fn; }, removeEventListener() {} },
      requestAnimationFrame: fn => { frames.set(++id, fn); return id; },
      cancelAnimationFrame: key => frames.delete(key),
      location: { href: 'https://page.test/' }, setTimeout() {},
      chrome: { runtime: { sendMessage: async msg => { sent = msg; return { ok: true }; } } }
    });
    const event = { clientX: 20, clientY: 10, preventDefault() {}, stopPropagation() {}, stopImmediatePropagation() {} };
    const tick = () => { for (const [key, fn] of [...frames]) { frames.delete(key); fn(); } };
    events.mousemove(event);
    tick();
    if (expand) events.keydown({ ...event, key: 'ArrowUp' });
    else {
      event.clientX = 90;
      events.mousemove(event);
    }
    events.click(event);
    tick();
    tick();
    await new Promise(resolve => setImmediate(resolve));
    assert.equal(sent.rect.x, expand ? 0 : 80);
  }
});

test('image captures skip login pages and partial bodies and use the in-page fallback', async t => {
  let body, status, type;
  t.mock.method(globalThis, 'fetch', async () => new Response(body, { status, headers: { 'Content-Type': type } }));
  let fallback = null;
  globalThis.chrome = { scripting: { executeScript: async () => [{ result: fallback }] } };
  t.after(() => { delete globalThis.chrome; });
  const src = 'https://example.test/hero.png';
  const got = [];
  for ([body, status, type] of [
    ['<html>sign in</html>', 200, 'text/html'],
    ['truncated', 206, 'image/png'],
    ['ok', 200, 'image/png'],
    ['opaque', 200, 'application/octet-stream']
  ]) {
    got.push(await (await fetchImageBlob(src, 1))?.text());
  }
  status = 403;
  for (const dataUrl of ['data:text/html,signin', 'data:image/png,full']) {
    fallback = { dataUrl };
    got.push(await (await fetchImageBlob(src, 1))?.text());
  }
  assert.deepEqual(got, [undefined, undefined, 'ok', 'opaque', undefined, 'full']);
});

test('Snap discards a screenshot if the visible page changes before or during capture', async t => {
  const tab = { id: 1, windowId: 3, active: true, url: 'https://example.test/photo' };
  const event = { addListener() {} };
  let listener, current, next, captures = 0, decoded = 0;
  globalThis.chrome = {
    action: { setBadgeBackgroundColor() {}, setBadgeText() {} },
    contextMenus: { onClicked: event },
    runtime: { onInstalled: event, onMessage: { addListener(fn) { listener = fn; } } },
    storage: { onChanged: event },
    tabs: {
      onActivated: event, onUpdated: event, onRemoved: event,
      get: async () => current,
      captureVisibleTab: async () => {
        captures++;
        current = next;
        return 'data:image/png;base64,AA==';
      }
    }
  };
  globalThis.createImageBitmap = async () => { decoded++; throw new Error('reached crop'); };
  t.after(() => {
    delete globalThis.chrome;
    delete globalThis.createImageBitmap;
  });
  await import('../background.js');
  async function capture(before, after) {
    current = before;
    next = after;
    return new Promise(resolve => listener({ type: 'wzyrm:snap-capture', pageUrl: tab.url }, { tab }, resolve));
  }
  assert.equal((await capture({ ...tab, active: false }, tab)).ok, false);
  assert.equal(captures, 0);
  assert.equal((await capture(tab, { ...tab, active: false })).ok, false);
  assert.equal((await capture(tab, { ...tab, url: 'https://other.test/' })).ok, false);
  assert.equal(decoded, 0);
  assert.equal((await capture(tab, tab)).error, 'reached crop');
  assert.equal(decoded, 1);
});

test('Snap stays bound to the hub chosen before the popup closed', async t => {
  const tab = { id: 2, windowId: 3, active: true, url: 'https://page.test/' };
  const event = { addListener() {} };
  let listener, injected, captures = 0, hubUrl = 'https://first.test';
  globalThis.chrome = {
    action: { setBadgeBackgroundColor() {}, setBadgeText() {} },
    contextMenus: { onClicked: event },
    runtime: { onInstalled: event, onMessage: { addListener(fn) { listener = fn; } } },
    storage: { onChanged: event, local: { get: async () => ({ hubUrl, apiToken: 'local' }) } },
    tabs: {
      onActivated: event, onUpdated: event, onRemoved: event,
      get: async () => tab,
      captureVisibleTab: async () => { captures++; throw new Error('reached screenshot'); }
    },
    scripting: { executeScript: async spec => { if (spec.args) injected = spec.args[0]; } }
  };
  t.after(() => { delete globalThis.chrome; });
  await import('../background.js?hub-change');
  const send = msg => new Promise(resolve => listener(msg, { tab }, resolve));
  await send({ type: 'wzyrm:begin-snap', tabId: tab.id, hubUrl, channel: 'studio', channelId: 'saved-id' });
  assert.equal(injected.channelId, 'saved-id');
  assert.equal(injected.apiToken, undefined);
  hubUrl = 'https://second.test';
  const result = await send({ type: 'wzyrm:snap-capture', pageUrl: tab.url, ...injected });
  assert.equal(captures, 0);
  assert.match(result.error, /hub changed/i);
});
