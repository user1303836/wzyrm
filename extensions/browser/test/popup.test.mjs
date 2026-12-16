import { test } from 'node:test';
import assert from 'node:assert/strict';
import { setImmediate } from 'node:timers/promises';

async function openPopup(t, channels, lastChannel) {
  const inputs = new Map();
  const requests = [];
  const local = { hubUrl: 'https://popup.test', lastChannel };
  const element = id => {
    if (!inputs.has(id)) inputs.set(id, {
      value: id === 'channel-select' ? '_' : '',
      addEventListener(event, listener) { this[event] = listener; },
      appendChild() {}, focus() {}, setAttribute() {}
    });
    return inputs.get(id);
  };
  globalThis.document = { getElementById: element, querySelectorAll: () => [], createElement: () => ({}) };
  globalThis.chrome = {
    storage: { local: { get: async () => local, set: async patch => Object.assign(local, patch) } },
    tabs: { query: async () => [{ id: 1, url: 'https://page.test/', title: 'Note', incognito: true }] },
    runtime: { sendMessage: async () => {} }
  };
  t.after(() => {
    delete globalThis.document;
    delete globalThis.chrome;
  });
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/channels')) return Response.json(typeof channels === 'function' ? await channels(url) : channels);
    requests.push(url);
    if (requests.length === 1) throw new TypeError('offline');
    return Response.json({ id: 'saved' });
  });
  await import('../popup.js?' + encodeURIComponent(t.name));
  await setImmediate();
  return { element, local, requests };
}

test('a late channel response cannot restore the previous hub after switching settings', async t => {
  let finish;
  const old = new Promise(resolve => { finish = resolve; });
  const { element } = await openPopup(t, url => url.startsWith('https://popup.test/')
    ? old : [{ id: 'new', slug: 'studio' }], 'general');
  element('input-hub-url').value = 'https://other.test';
  element('btn-save-settings').click();
  await setImmediate();
  assert.equal(element('channel-select').value, 'studio');
  finish([{ id: 'old', slug: 'general' }]);
  await setImmediate();
  assert.equal(element('channel-select').value, 'studio');
});

for (const switchHub of [false, true]) {
  test('an in-flight page save preserves later edits' + (switchHub ? ' and new hub status' : ''), async t => {
    const { element } = await openPopup(t, [{ slug: 'studio', id: 'one' }], 'studio');
    const pending = Promise.withResolvers();
    globalThis.fetch.mock.mockImplementation(async url => {
      if (url.endsWith('/channels')) throw new TypeError('offline');
      return pending.promise;
    });
    element('page-note').value = 'first note';
    element('btn-save-page').click();
    await setImmediate();
    if (switchHub) {
      element('input-hub-url').value = 'https://offline.test';
      element('btn-save-settings').click();
      await setImmediate();
      assert.equal(element('offline-banner').hidden, false);
    }
    element('page-note').value = 'next note';
    pending.resolve(Response.json({ id: 'saved' }));
    await setImmediate();
    assert.deepEqual([element('page-note').value, element('offline-banner').hidden], ['next note', !switchHub]);
  });
}

for (const switchHub of [false, true]) {
  test('Tab Dump preserves later drafts and closes only on the initiating hub, switched=' + switchHub, async t => {
    const { element, local } = await openPopup(t, [{ slug: 'studio', id: 'one' }], 'studio');
    document.createElement = document.createDocumentFragment = () => ({
      dataset: {}, addEventListener() {}, appendChild() {}
    });
    const pending = Promise.withResolvers();
    const closed = [];
    chrome.tabs.query = async () => [{ id: 1, windowId: 7, url: 'https://page.test/', title: 'Note' }];
    chrome.tabs.remove = async ids => closed.push(...ids);
    globalThis.fetch.mock.mockImplementation(async url => url.endsWith('/channels')
      ? Response.json([{ slug: 'another', id: 'two' }]) : pending.promise);
    element('btn-refresh-tabs').click();
    await setImmediate();
    element('btn-dump-close').click();
    element('btn-tabs-confirm-close').click();
    await setImmediate();
    if (switchHub) {
      element('input-hub-url').value = 'https://second.test';
      element('btn-save-settings').click();
      await setImmediate();
    }
    element('tabs-title').value = 'next';
    pending.resolve(Response.json({ item: { id: 'old' }, tab_count: 1 }));
    await setImmediate();
    assert.equal(element('tabs-title').value, 'next');
    assert.deepEqual(closed, switchHub ? [] : [1]);
    assert.equal(local.lastDump?.id, switchHub ? undefined : 'old');
  });
}

test('a temporary popup selection does not become the next automatic destination', async t => {
  const channels = [
    { slug: 'general', default_ttl_sec: 60 },
    { slug: 'scratch', kind: 'scratchpad' },
    { slug: 'studio' }
  ];
  const { element, local } = await openPopup(t, channels, 'general');
  const select = element('channel-select');
  assert.equal(select.value, 'studio');
  await select.change();
  select.value = 'general';
  await select.change();
  assert.equal(local.lastChannel, 'studio');
  assert.equal(element('btn-save-page').textContent, 'Save to #general');
});

test('a popup with only temporary channels requires a choice before saving', async t => {
  const { element, requests } = await openPopup(t, [{ slug: 'general', default_ttl_sec: 30 }], 'general');
  element('btn-save-page').click();
  await setImmediate();
  assert.deepEqual(requests, []);
  assert.equal(element('channel-select').value, '');
});

test('offline popup saves resolve the permanent default on reconnect', async t => {
  let offline = true;
  const { element, requests } = await openPopup(t, () => {
    if (offline) throw new TypeError('offline');
    return [{ slug: 'general', default_ttl_sec: 30 }, { slug: 'studio', id: 'permanent' }];
  }, 'general');
  element('btn-save-page').click();
  await setImmediate();
  offline = false;
  element('retry-clips').click();
  await setImmediate();
  assert.deepEqual(requests, ['https://popup.test/api/v1/channels/permanent/items']);
  element('retry-clips').click();
  await setImmediate();
});

test('popup retry uses the selected channel ID after the old name is reassigned', async t => {
  const channels = [{ slug: 'music', id: 'original' }];
  const { element, requests } = await openPopup(t, channels, 'music');
  await element('channel-select').change();
  element('btn-save-page').click();
  await setImmediate();
  channels[0].slug = 'renamed';
  channels.push({ slug: 'music', id: 'replacement' });
  element('btn-refresh-channels').click();
  await setImmediate();
  assert.equal(element('channel-select').value, 'renamed');
  element('retry-clips').click();
  await setImmediate();
  assert.deepEqual(requests, Array(2).fill('https://popup.test/api/v1/channels/original/items'));
});
