import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setImmediate } from 'node:timers/promises';
import { buildPageBody, buildTabDumpPayload, loadConfig, lookupLink, missingUrls, pageLookupUrl, saveConfig } from '../lib/api.js';
import { createPageBadges, renderSavedPage, savedMatchLabel, savedPageStatus } from '../lib/saved.js';

const hubUrl = 'https://hub.test';
const url = 'https://video.test/watch?v=123&feature=demo';

test('dump and close rechecks URLs, pending navigation, windows and new pins after saving', () => {
  const original = Array.from({ length: 6 }, (_, i) => ({ id: i, windowId: 1, url: `https://docs.test/${i}` }));
  const liveTabs = [
    original[0],
    { ...original[1], url: 'https://docs.test/unsaved' },
    { ...original[2], pendingUrl: 'https://docs.test/next' },
    { ...original[3], pinned: true },
    { ...original[4], windowId: 2 }
  ];
  const result = buildTabDumpPayload(original, { liveTabs });
  assert.deepEqual(result.tabIdsToClose, [0]);
  assert.deepEqual(buildTabDumpPayload(original, { liveTabs, keepPinned: false }).tabIdsToClose, [0, 3]);
  assert.deepEqual(result.tabs, buildTabDumpPayload(original).tabs);
});

test('only web pages go to the configured hub, without credentials, fragments or tracking noise', async t => {
  for (const raw of [hubUrl, hubUrl + '/page', 'about:blank', 'ftp://example.test', 'http://x:y@example.org/', '']) {
    assert.equal(pageLookupUrl(raw, hubUrl), '');
  }
  assert.equal(pageLookupUrl(url, ''), '');
  let request;
  t.mock.method(globalThis, 'fetch', async (target, options) => {
    request = new URL(target);
    assert.equal(options.headers.get('Authorization'), 'Bearer private');
    assert.equal(options.redirect, 'error');
    return Response.json({ saved: true });
  });
  assert.deepEqual(await lookupLink({ hubUrl, apiToken: 'private' }, url + '&utm_source=test&fbclid=1#secret'), { saved: true });
  assert.equal(request.origin + request.pathname, hubUrl + '/api/v1/links/lookup');
  assert.deepEqual([...request.searchParams], [['url', url]]);
});

function badgeFixture(t) {
  const config = { hubUrl };
  const active = { id: 5, active: true, url };
  const badges = new Map();
  function event() {
    return { addListener(fn) { this.emit = fn; } };
  }
  const ext = {
    storage: { local: { get: async () => config }, onChanged: event() },
    tabs: {
      onActivated: event(), onUpdated: event(), onRemoved: event(),
      get: async () => active,
      query: async () => [active]
    },
    action: {
      setBadgeBackgroundColor: () => {},
      setBadgeText: ({ tabId, text }) => badges.set(tabId, text)
    }
  };
  globalThis.chrome = ext;
  t.after(() => { delete globalThis.chrome; });
  const worker = createPageBadges(ext);
  return { worker, ext, config, active, badges };
}

test('per-tab saved badge caches hits and misses briefly, invalidates on save and token changes', async t => {
  const { worker, ext, config, active, badges } = badgeFixture(t);
  const clock = t.mock.method(Date, 'now', () => 100);
  let count = 0;
  t.mock.method(globalThis, 'fetch', async () => Response.json({ saved: ++count > 1 }));
  ext.tabs.onActivated.emit({ tabId: 5 });
  await setImmediate();
  ext.tabs.onUpdated.emit(5, { status: 'complete' }, active);
  await setImmediate();
  assert.equal(count, 1);
  assert.equal(badges.get(5), '');
  await worker.invalidate();
  assert.equal(badges.get(5), '1');
  ext.tabs.onUpdated.emit(6, { status: 'complete' }, { ...active, id: 6 });
  await setImmediate();
  assert.equal(badges.get(6), '1');
  assert.equal(count, 2);
  clock.mock.mockImplementation(() => 60100);
  ext.tabs.onActivated.emit({ tabId: 5 });
  await setImmediate();
  assert.equal(count, 3);
  ext.storage.onChanged.emit({ apiToken: {} });
  await setImmediate();
  assert.equal(count, 4);
  delete config.hubUrl;
  ext.storage.onChanged.emit({ hubUrl: {} });
  await setImmediate();
  assert.equal(badges.get(5), '');
  assert.equal(count, 4);
});

test('a delayed badge invalidation cannot paint a tab from before navigation', async t => {
  const { worker, ext, active, badges } = badgeFixture(t);
  const query = Promise.withResolvers();
  const before = { ...active };
  ext.tabs.query = async () => query.promise;
  t.mock.method(globalThis, 'fetch', async target =>
    Response.json({ saved: new URL(target).searchParams.get('url') === before.url }));
  const refresh = worker.invalidate();
  active.url = 'https://other.test/unsaved';
  ext.tabs.onUpdated.emit(active.id, { status: 'complete' }, active);
  await setImmediate();
  assert.equal(badges.get(active.id), '');
  query.resolve([before]);
  await refresh;
  assert.equal(badges.get(active.id), '');
});

test('a tab activation sees fresh credentials even before the storage notification', async t => {
  const { ext, active, config, badges } = badgeFixture(t);
  t.mock.method(globalThis, 'fetch', async (_url, init) =>
    Response.json({ saved: init.headers.get('Authorization') === 'Bearer first' }));
  for (const apiToken of ['first', 'second']) {
    config.apiToken = apiToken;
    ext.tabs.onActivated.emit({ tabId: active.id });
    await setImmediate();
    assert.equal(badges.get(active.id), apiToken === 'first' ? '1' : '');
  }
});

test('pasted workspace links keep routing fragments and token queries out of synced settings', async t => {
  const { ext, config } = badgeFixture(t);
  const synced = {};
  ext.storage.local.set = async values => Object.assign(config, values);
  ext.storage.sync = { get: async () => synced, set: async values => Object.assign(synced, values) };
  const saved = await saveConfig({ hubUrl: hubUrl + '/base/?token=private#channel/inspo', apiToken: 'local' });
  assert.equal(saved.hubUrl, hubUrl + '/base');
  assert.equal(config.apiToken, 'local');
  assert.deepEqual(synced, { hubUrl: hubUrl + '/base', lastChannel: 'general' });
  await assert.rejects(saveConfig({ hubUrl: 'https://user:pass@hub.test' }));
});

test('moving the popup to another hub never sends a prefilled token to the new origin', async t => {
  const { ext, config } = badgeFixture(t);
  ext.storage.local.set = async values => Object.assign(config, values);
  config.apiToken = 'old';
  config.lastChannel = 'studio';
  const next = await saveConfig({ hubUrl: 'https://second.test', apiToken: 'old' });
  assert.equal(next.apiToken, '');
  assert.equal(next.lastChannel, 'general');
  assert.equal((await saveConfig({ hubUrl, apiToken: 'new' })).apiToken, 'new');
  config.hubUrl = 'invalid';
  assert.equal((await loadConfig()).apiToken, '');
});

test('a slow channel preference write cannot switch the extension back to its previous hub', async t => {
  const { ext, config } = badgeFixture(t);
  config.apiToken = 'old';
  const writing = Promise.withResolvers();
  const finish = Promise.withResolvers();
  ext.storage.local.set = async values => {
    if (values.lastChannel === 'studio') {
      writing.resolve();
      await finish.promise;
    }
    Object.assign(config, values);
  };
  const channel = saveConfig({ lastChannel: 'studio', lastChannelId: 'old-id' });
  await writing.promise;
  const next = saveConfig({ hubUrl: 'https://second.test', apiToken: 'new' });
  await setImmediate();
  finish.resolve();
  await Promise.all([channel, next]);
  assert.deepEqual(await loadConfig(), {
    configured: true, hubUrl: 'https://second.test', apiToken: 'new', lastChannel: 'general', lastChannelId: ''
  });
});

test('choosing a channel alone does not enable background page checks', async t => {
  const { ext, config, active } = badgeFixture(t);
  delete config.hubUrl;
  ext.storage.local.set = async values => Object.assign(config, values);
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json({ saved: true }));
  const updated = await saveConfig({ lastChannel: 'inspo' });
  assert.equal(updated.configured, false);
  assert.equal(config.hubUrl, undefined);
  ext.tabs.onUpdated.emit(5, { status: 'complete' }, active);
  await setImmediate();
  assert.equal(fetch.mock.callCount(), 0);
  await saveConfig({ hubUrl });
  ext.tabs.onUpdated.emit(5, { status: 'complete' }, active);
  await setImmediate();
  assert.equal(fetch.mock.callCount(), 1);
});

test('slow, failed and private lookups never overwrite a later navigation', async t => {
  const { ext, active, badges } = badgeFixture(t);
  const pending = Promise.withResolvers();
  const fetch = t.mock.method(globalThis, 'fetch', () => pending.promise);
  ext.tabs.onActivated.emit({ tabId: 5 });
  await setImmediate();
  ext.tabs.onUpdated.emit(5, { url: hubUrl }, { ...active, url: hubUrl });
  pending.resolve(Response.json({ saved: true }));
  await setImmediate();
  assert.equal(badges.get(5), '');
  active.incognito = true;
  ext.tabs.onActivated.emit({ tabId: 5 });
  await setImmediate();
  assert.equal(fetch.mock.callCount(), 1);
  active.incognito = false;
  active.url = 'https://example.test/';
  fetch.mock.mockImplementation(async () => Response.json({}, { status: 403 }));
  ext.tabs.onActivated.emit({ tabId: 5 });
  await setImmediate();
  assert.equal(badges.get(5), '');
});

test('popup renders dates, notes, tags and a token-free item link without injecting markup', () => {
  const nodes = new Map();
  const card = { querySelector(selector) {
    if (!nodes.has(selector)) nodes.set(selector, {});
    return nodes.get(selector);
  } };
  const date = '2026-12-14T11:25:00Z';
  const note = '<a> handwritten notes\nsecond line';
  const config = { hubUrl, apiToken: 'private' };
  const next = card.querySelector('.saved-next');
  next.querySelector = () => card.querySelector('.saved-next span');
  next.setAttribute = (name, value) => { next[name] = value; };
  const matches = [
    { item_id: 'abc', channel_slug: 'reference', created_at: date, readable_copy: true,
      tags: ['layouts', 'print'], body: buildPageBody({ title: 'Page', url, note }), url },
    { item_id: 'def', channel_slug: 'notes', created_at: date, readable_copy: false, body: url, url }
  ];
  renderSavedPage(card, config, matches, Date.parse(date) + 7200000);
  assert.equal(card.hidden, false);
  assert.equal(nodes.get('strong').textContent, 'Readable copy saved');
  assert.equal(nodes.get('time').textContent, '2 hr ago');
  assert.equal(nodes.get('time').title, new Date(date).toLocaleString());
  assert.equal(nodes.get('.saved-channel').textContent, '#reference');
  assert.equal(nodes.get('.saved-tags').textContent, '#layouts #print');
  assert.equal(nodes.get('.saved-note').textContent, note);
  assert.equal(nodes.get('a').href, hubUrl + '/#channel/reference/item/abc');
  assert.equal(next.hidden, false);
  assert.equal(nodes.get('.saved-next span').textContent, '1 of 2');
  next.onclick();
  assert.equal(nodes.get('strong').textContent, 'Link saved');
  assert.equal(nodes.get('.saved-note').textContent, '');
  assert.equal(nodes.get('.saved-tags').textContent, '');
  assert.equal(nodes.get('a').href, hubUrl + '/#channel/notes/item/def');
  next.onclick();
  assert.equal(nodes.get('strong').textContent, 'Readable copy saved');
  assert.equal(nodes.get('.saved-note').textContent, note);
  renderSavedPage(card, config, matches.slice(0, 1));
  assert.equal(next.hidden, true);
  renderSavedPage(card, config, null);
  assert.equal(card.hidden, true);
});

test('page badges and status distinguish Link saved from Readable copy saved (#238)', async t => {
  assert.equal(savedPageStatus(null), 'unsaved');
  assert.equal(savedPageStatus({ saved: false }), 'unsaved');
  assert.equal(savedPageStatus({ saved: true, readable_copy: false, matches: [{ readable_copy: false }] }), 'link');
  assert.equal(savedPageStatus({ saved: true, readable_copy: true, matches: [{ readable_copy: true }] }), 'readable');
  assert.equal(savedPageStatus({ saved: true, matches: [{ readable_copy: false }, { readable_copy: true }] }), 'readable');
  assert.equal(savedMatchLabel({ readable_copy: false }), 'Link saved');
  assert.equal(savedMatchLabel({ readable_copy: true }), 'Readable copy saved');

  const { ext, active, badges } = badgeFixture(t);
  const colors = new Map();
  const titles = new Map();
  ext.action.setBadgeBackgroundColor = ({ tabId, color }) => colors.set(tabId, color);
  ext.action.setTitle = ({ tabId, title }) => titles.set(tabId, title);

  let mode = 'link';
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ saved: true, readable_copy: mode === 'readable', matches: [{ readable_copy: mode === 'readable' }] })
  );

  ext.tabs.onActivated.emit({ tabId: active.id });
  await setImmediate();
  assert.equal(badges.get(active.id), '1');
  assert.equal(titles.get(active.id), 'Link saved');
  const linkColor = colors.get(active.id);

  mode = 'readable';
  active.url = 'https://docs.test/archived-copy';
  ext.tabs.onUpdated.emit(active.id, { status: 'complete', url: active.url }, active);
  await setImmediate();
  assert.equal(badges.get(active.id), '1');
  assert.equal(titles.get(active.id), 'Readable copy saved');
  assert.notEqual(colors.get(active.id), linkColor);
});

test('resume compares all windows and deduplicates the same pages as capture', () => {
  const variant = 'http://www.video.test/watch/?feature=demo&v=123&utm_medium=mail#anchor';
  const other = 'https://video.test/watch?v=456';
  const saved = [url, variant, other, other, 'chrome://settings'];
  assert.deepEqual(missingUrls(saved, [{ url: variant, windowId: 4 }]), [other]);
  assert.deepEqual(buildTabDumpPayload(saved.map(url => ({ url }))).tabs.map(tab => tab.url), [url, other]);
});
