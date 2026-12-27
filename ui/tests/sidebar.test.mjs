import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelLabel, displayChannels } from '../src/lib/channels.ts';
import { parseBodySegments } from '../src/lib/format.ts';
import {
  clampSidebarWidth, inlineRename, isUnusedStarter, lensRows, lensTile, moveLens, pruneThreadFolds,
  sidebarPrefs, sidebarStorageKey, sidebarWidth, toggleEntry, trackSidebarResize, trackThreadNavigation
} from '../src/lib/sidebar.ts';

test('Field tiles show one wide anchor and three two-column rows with stable names and icons', () => {
  const rows = lensRows(sidebarPrefs(null).order);
  assert.deepEqual(rows, [['everything'], ['recent', 'media'], ['audio', 'link'], ['file', 'pinned']]);
  const tiles = rows.flatMap(row => row.map(id => lensTile(id, row.length === 1, 148, false)));
  assert.deepEqual(tiles.map(t => t.label), ['Everything', 'From devices', 'Media', 'Audio', 'Links', 'Files', 'Pinned']);
  assert.deepEqual(tiles.map(t => t.caption), ['Everything', 'Devices', 'Media', 'Audio', 'Links', 'Files', 'Pinned']);
  assert.deepEqual(tiles.map(t => t.icon), ['layers', 'smartphone', 'image', 'music', 'link', 'file', 'pin']);
  assert.deepEqual(tiles.filter(t => t.count).map(t => t.label), ['Everything']);
  assert.ok(tiles.every(t => !t.fresh));
});

test('moving or hiding lenses keeps the chosen order and pairs rows into two columns', () => {
  const order = moveLens(sidebarPrefs(null).order, 'recent', -1);
  assert.deepEqual(lensRows(order), [['recent'], ['everything'], ['media', 'audio'], ['link', 'file'], ['pinned']]);
  assert.deepEqual(lensRows(['audio', 'pinned', 'file', 'recent']), [['audio', 'pinned'], ['file', 'recent']]);
  assert.deepEqual(lensRows(['media', 'audio', 'link']), [['media', 'audio'], ['link']]);
  assert.deepEqual(lensRows(['everything']), [['everything']]);
  for (let mask = 1; mask < 1 << order.length; mask++) {
    const visible = order.filter((_, i) => mask & (1 << i));
    const rows = lensRows(visible);
    assert.deepEqual(rows.flat(), visible);
    assert.ok(rows.every(row => row.length <= 2 && (row.length === 1 || !row.includes('everything'))));
  }
});

test('a fresh device save has a separate description and never renames or reorders the lens', () => {
  for (const wide of [false, true]) {
    const quiet = lensTile('recent', wide, 9, false);
    const fresh = lensTile('recent', wide, 9, true);
    assert.equal(fresh.label, 'From devices');
    assert.equal(fresh.caption, wide ? 'From devices' : 'Devices');
    assert.deepEqual(fresh, { ...quiet, fresh: true, description: 'New saves from another device' });
  }
  const active = sidebarPrefs(null).order.filter(id => lensTile(id, false, 9, true).fresh);
  assert.deepEqual(active, ['recent']);
});

test('Everything hides zero, abbreviates large totals and describes the exact library count', () => {
  for (const [total, count] of [[0, ''], [1, '1'], [9, '9'], [148, '148'], [12846, '12.8k'], [99999, '100k'], [1250000, '1.3M']]) {
    const tile = lensTile('everything', true, total, false);
    assert.equal(tile.count, count);
    assert.equal(tile.description, total ? `${total.toLocaleString()} ${total === 1 ? 'item' : 'items'} in library` : undefined);
  }
});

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

test('thread folds round-trip by channel ID in each library alongside existing sidebar choices', () => {
  const storage = new Map();
  const read = library => sidebarPrefs(storage.get(sidebarStorageKey(library)));
  const write = (library, prefs) => storage.set(sidebarStorageKey(library), JSON.stringify(prefs));
  const initial = { ...read('one'), width: 270, favorites: ['channel:a'], hidden: ['audio'] };
  write('one', initial);
  const toggle = id => {
    const prefs = read('one');
    write('one', { ...prefs, collapsedChannels: toggleEntry(prefs.collapsedChannels, id) });
  };
  toggle('a');
  toggle('b');
  assert.deepEqual(read('one').collapsedChannels, ['a', 'b']);
  assert.deepEqual(read('two').collapsedChannels, []);
  assert.deepEqual(read(null).collapsedChannels, []);
  toggle('a');
  assert.deepEqual(read('one'), { ...initial, collapsedChannels: ['b'] });
  toggle('b');
  assert.deepEqual(read('one'), initial);
});

test('older and malformed preferences cannot invent thread folds', () => {
  const parse = collapsedChannels => sidebarPrefs(JSON.stringify({ collapsedChannels })).collapsedChannels;
  for (const bad of [undefined, null, false, 1, 'a', { a: true }]) assert.deepEqual(parse(bad), []);
  assert.deepEqual(parse(['a', '', 1, null, '   ', [], 'a', 'b']), ['a', 'b']);
});

test('entering a thread reveals its channel once, including delayed data and history navigation', () => {
  const enter = trackThreadNavigation();
  const channel = { id: 'a', threads: [{ id: 'first' }, { id: 'second' }] };
  let collapsed = ['a', 'b'];
  function navigate(thread, parent = channel, library = 'one') {
    if (enter(library, parent, thread)) collapsed = collapsed.filter(id => id !== parent.id);
    return collapsed;
  }
  assert.deepEqual(navigate(null), ['a', 'b']);
  assert.deepEqual(navigate('first', { ...channel, threads: [] }), ['a', 'b']);
  assert.deepEqual(navigate('first'), ['b']);
  collapsed = toggleEntry(collapsed, 'a');
  assert.deepEqual(navigate('first', { ...channel, name: 'Renamed' }), ['b', 'a']);
  assert.deepEqual(navigate('second'), ['b']);
  collapsed = toggleEntry(collapsed, 'a');
  assert.deepEqual(navigate(null), ['b', 'a']);
  assert.deepEqual(navigate('second'), ['b']);
  collapsed = ['a'];
  assert.deepEqual(navigate('second', channel, 'two'), []);
});

test('thread folds survive moves and renames and drop deleted or newly empty channels', () => {
  const channels = new Map([
    ['a', { name: 'Moved', category_id: 'group', threads: [{ id: 'new' }] }],
    ['b', { threads: [] }], ['c', {}]
  ]);
  const ids = ['a', 'deleted', 'b', 'c'];
  const next = pruneThreadFolds(ids, channels);
  assert.deepEqual(next, ['a']);
  assert.equal(pruneThreadFolds(next, channels), next);
  assert.deepEqual(ids, ['a', 'deleted', 'b', 'c']);
});

test('the sidebar starts at 240px and restores only usable desktop widths', () => {
  assert.equal(sidebarPrefs(null).width, 240);
  assert.equal(clampSidebarWidth(-15), 196);
  assert.equal(clampSidebarWidth(266.8), 267);
  assert.equal(clampSidebarWidth(580), 360);
  assert.equal(sidebarPrefs('{"width":400}').width, 360);
  assert.equal(sidebarPrefs('{"width":"256"}').width, 240);
});

test('compact mode is opt-in, independent of expanded width and scoped to one library', () => {
  const storage = new Map();
  const read = id => sidebarPrefs(storage.get(sidebarStorageKey(id)));
  const previous = { ...read('one'), width: 317, favorites: ['channel:42'], hidden: ['audio'], collapsedChannels: ['42'] };
  storage.set(sidebarStorageKey('one'), JSON.stringify({ ...previous, compact: true }));
  assert.deepEqual(read('one'), { ...previous, compact: true });
  assert.equal(read('two').compact, false);
  assert.equal(read(null).compact, false);
  storage.set(sidebarStorageKey('one'), JSON.stringify({ ...read('one'), compact: false }));
  assert.deepEqual(read('one'), previous);
});

test('legacy and malformed sidebar records keep safe widths and never imply compact mode', () => {
  for (const compact of [undefined, false, null, 'true', 1, {}, []]) {
    const prefs = sidebarPrefs(JSON.stringify({ compact, width: 288 }));
    assert.equal(prefs.compact, false);
    assert.equal(prefs.width, 288);
  }
  for (const [width, expected] of [[-7, 196], [null, 240], ['312', 240], [287.7, 288], [500, 360]]) {
    const prefs = sidebarPrefs(JSON.stringify({ compact: true, width }));
    assert.equal(prefs.compact, true);
    assert.equal(prefs.width, expected);
  }
});

test('the expanded drag stops at the minimum before the notch, then keeps the original width', () => {
  const start = { width: 287, compact: false };
  const move = trackSidebarResize(start);
  assert.deepEqual(move(900), { width: sidebarWidth.max, compact: false });
  assert.deepEqual(move(214.6), { width: 215, compact: false });
  for (const x of [196, 175, 137]) assert.deepEqual(move(x), { width: 196, compact: false });
  for (const x of [136, 137, 135, -20, 150]) assert.deepEqual(move(x), { width: 287, compact: true });
  for (const x of [152, 151, 145, 230, 287]) assert.deepEqual(move(x), start);
  assert.deepEqual(move(272), { width: 272, compact: false });
  assert.deepEqual(start, { width: 287, compact: false });
});

test('a new drag from the rail restores the saved width until the pointer catches up', () => {
  for (const width of [196, 240, 301, 360]) {
    const move = trackSidebarResize({ compact: true, width });
    for (const x of [42, 80, 111]) assert.deepEqual(move(x), { compact: true, width });
    for (const x of [112, 111, 113, 98, 180, width]) assert.deepEqual(move(x), { compact: false, width });
    assert.deepEqual(move(400), { compact: false, width: 360 });
    assert.deepEqual(move(260), { compact: false, width: 260 });
    assert.deepEqual(move(96), { compact: true, width });
    assert.deepEqual(move(100), { compact: true, width });
    assert.deepEqual(move(112), { compact: false, width });
  }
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

test('leaving a channel name unchanged preserves its custom slug on blur and Enter', () => {
  const channel = { name: 'Reference Library', slug: 'ref' };
  for (const input of [channel.name, ' Reference Library ', '  ']) assert.equal(inlineRename(channel, input), null);
  assert.equal(inlineRename(channel, ' New Library '), 'New Library');
  assert.equal(inlineRename(channel, 'ref'), 'ref');
  assert.equal(inlineRename({ name: 'Work' }, 'Work'), null);
});
