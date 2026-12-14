import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelLabel, displayChannels } from '../src/lib/channels.ts';
import { parseBodySegments } from '../src/lib/format.ts';
import { clampSidebarWidth, isUnusedStarter, moveLens, sidebarPrefs, toggleEntry } from '../src/lib/sidebar.ts';

test('lens order round-trips, repairs duplicates and appends new lenses without hiding everything', () => {
  const defaults = sidebarPrefs(null);
  assert.deepEqual(sidebarPrefs('broken'), defaults);
  const order = moveLens(defaults.order, 'recent', -1);
  assert.deepEqual(order.slice(0, 3), ['recent', 'everything', 'media']);
  assert.equal(defaults.order[0], 'everything');
  assert.equal(moveLens(order, 'recent', -1), order);
  assert.deepEqual(moveLens(order, 'recent', 1), defaults.order);
  const prefs = { ...defaults, order, hidden: ['audio', 'link'] };
  assert.deepEqual(sidebarPrefs(JSON.stringify(prefs)), prefs);
  const partial = sidebarPrefs(JSON.stringify({ order: ['recent', 'unknown', 'recent'], hidden: [...order, 'other'] }));
  assert.deepEqual(partial.order, order);
  assert.deepEqual(partial.hidden, []);
});

test('favorite channels and views keep distinct stable IDs and can be removed independently', () => {
  const favorites = toggleEntry(toggleEntry([], 'view:42'), 'channel:42');
  const normalized = sidebarPrefs(JSON.stringify({ favorites: [...favorites, 'view:42', null, 'channel:', 'bad'] }));
  assert.deepEqual(normalized.favorites, ['view:42', 'channel:42']);
  assert.deepEqual(toggleEntry(normalized.favorites, 'view:42'), ['channel:42']);
  assert.deepEqual(toggleEntry(['channel:42'], 'channel:42'), []);
});

test('the sidebar starts at 240px and restores only usable desktop widths', () => {
  assert.equal(sidebarPrefs(null).width, 240);
  assert.equal(clampSidebarWidth(-15), 196);
  assert.equal(clampSidebarWidth(266.8), 267);
  assert.equal(clampSidebarWidth(580), 360);
  assert.equal(sidebarPrefs('{"width":400}').width, 360);
  assert.equal(sidebarPrefs('{"width":"256"}').width, 240);
});

test('Scratchpad is a display name while ordinary channel labels retain their prefix', () => {
  assert.equal(channelLabel('_'), 'Scratchpad');
  assert.equal(channelLabel('#_'), 'Scratchpad');
  assert.equal(channelLabel('_', false), 'Scratchpad');
  assert.equal(channelLabel('general'), '#general');
  assert.equal(channelLabel('general', false), 'general');
  assert.equal(channelLabel('my_notes'), '#my_notes');
  const scratch = { slug: '_', name: '_', kind: 'scratchpad' };
  assert.deepEqual(displayChannels([scratch]), [{ ...scratch, name: 'Scratchpad' }]);
  assert.equal(scratch.name, '_');
});

test('a standalone #_ mention links to its channel without changing code, URLs or tags', () => {
  const segments = parseBodySegments('See #_ and #print, `#_`, #_internal and https://example.test/#_');
  assert.deepEqual(segments.filter(s => s.kind === 'channel'), [{ kind: 'channel', value: '_' }]);
  assert.deepEqual(segments.filter(s => s.kind === 'tag'), [{ kind: 'tag', value: 'print' }]);
});

test('only unused starter channels fold into More channels', () => {
  const general = { name: 'general', slug: 'general', created_at: 'initial' };
  const audio = { ...general, name: 'audio', slug: 'audio' };
  assert.equal(isUnusedStarter(audio, general), true);
  assert.equal(isUnusedStarter(general, general), false);
  for (const change of [
    { name: 'Audio' }, { created_at: 'later' }, { item_count: 1 }, { threads: [{}] }, { category_id: 'c' }
  ]) assert.equal(isUnusedStarter({ ...audio, ...change }, general), false);
});
