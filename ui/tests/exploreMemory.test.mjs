import { test, beforeEach, afterEach } from 'node:test';
import assert from 'node:assert/strict';
import {
  clearRecentSearches, recallItems, recentlyOpened, recentSearches, rememberOpened, rememberSearch, selectedResult, withoutChannelScope
} from '../src/lib/exploreMemory.ts';
import { rememberUse, usedTargets } from '../src/lib/quickFind.ts';

let values;
beforeEach(() => {
  values = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: key => values.get(key), setItem: (key, value) => values.set(key, value) }
  });
});
afterEach(() => { delete globalThis.localStorage; });

test('executed queries are trimmed, bounded, and deduplicated with the latest spelling first', () => {
  for (const q of [' ', '', 'x'.repeat(2049)]) rememberSearch('A', q);
  assert.deepEqual(recentSearches('A'), []);
  for (let i = 0; i < 12; i++) rememberSearch('A', 'study ' + i);
  rememberSearch('A', '   Study 5  ');
  assert.deepEqual(recentSearches('A'), [5, 11, 10, 9, 8, 7, 6, 4, 3, 2].map(i => (i === 5 ? 'Study ' : 'study ') + i));
  rememberSearch('A', 'in:#photos "blue  sky"');
  assert.equal(recentSearches('A')[0], 'in:#photos "blue  sky"');
});

test('clearing one library only clears its queries, leaving opened and used identifiers intact', () => {
  for (const library of ['A', 'B']) {
    rememberSearch(library, 'sample ' + library);
    rememberOpened(library, 'seen', library);
    rememberUse(library, 'copied', 'item-' + library);
  }
  clearRecentSearches('A');
  assert.deepEqual(recentSearches('A'), []);
  assert.deepEqual(recentSearches('B'), ['sample B']);
  assert.deepEqual(recentlyOpened('A'), [{ id: 'seen', attachmentId: 'A' }]);
  assert.deepEqual(recentlyOpened('B'), [{ id: 'seen', attachmentId: 'B' }]);
  assert.deepEqual(usedTargets('A'), [{ id: 'copied', attachmentId: 'item-A' }]);
});

test('scoped recall removes a repeated scope and never replays a different channel', () => {
  for (const q of ['cat', 'blue', 'in:#photos Blue', 'in:#photos-two red', 'channel:music beat', '"in:#music"']) {
    rememberSearch('A', q);
  }
  assert.deepEqual(recentSearches('A', 'photos'), ['"in:#music"', 'Blue', 'cat']);
  assert.equal(recentSearches('A').length, 6);
});

test('a selection follows its file across ranking changes, channel hits, and regrouping', () => {
  const pick = { id: 'p', key: 'p:b', attachmentId: 'b' };
  function index(rows, selected = pick) {
    const hits = rows.map((key) => {
      const [id, file] = key.split(':').slice(-2);
      return { key, item: { id }, attachment: { id: file } };
    });
    return selectedResult(['channel:notes', ...rows], hits, selected);
  }
  assert.equal(index(['p:b', 'q:c']), 1);
  assert.equal(index(['q:c', 'p:a', 'p:b']), 3);
  assert.equal(index(['used:p:a', 'used:p:b']), 2);
  assert.equal(index(['q:c', 'p:a']), 2);
  assert.equal(index(['q:c']), 0);
  assert.equal(index(['q:c'], null), 0);
  assert.equal(selectedResult(['channel:first', 'channel:notes'], [], { id: 'channel:notes' }), 1);
});

test('do not persist unknown libraries, queued items or empty IDs', async () => {
  rememberSearch(null, 'unknown');
  rememberOpened('', 'item');
  rememberOpened('A', '');
  rememberOpened('A', 'queued-123');
  clearRecentSearches(null);
  assert.equal(values.size, 0);
  assert.deepEqual(await recallItems(null, [], () => assert.fail('unexpected request')), { opened: [], used: [] });
});

test('opened items store only the latest attachment for each item and are bounded', () => {
  for (let i = 0; i < 15; i++) rememberOpened('lib', 'id' + i);
  rememberOpened('lib', 'id11', 'first');
  rememberOpened('lib', 'id11', 'second');
  const entries = recentlyOpened('lib');
  assert.deepEqual(entries[0], { id: 'id11', attachmentId: 'second' });
  assert.deepEqual(entries.map(entry => entry.id), [11, 14, 13, 12, 10, 9, 8, 7].map(i => 'id' + i));
});

test('recall resolves exact attachments from cache or the hub once, skips removed files and deduplicates across sections', async () => {
  const cached = { id: 'cache', attachments: [{ id: 'first' }, { id: 'second' }] };
  const fetched = { id: 'remote', attachments: [{ id: 'a' }, { id: 'b' }] };
  rememberUse('A', 'cache', 'second');
  rememberUse('A', 'remote', 'a');
  rememberUse('A', 'changed', 'gone');
  rememberOpened('A', 'cache', 'second');
  rememberOpened('A', 'remote', 'b');
  rememberOpened('A', 'changed', 'gone');
  rememberOpened('A', 'deleted');
  const requested = [];
  const { used, opened } = await recallItems('A', [cached], async id => {
    requested.push(id);
    if (id === 'deleted') throw new Error('not found');
    return id === 'remote' ? fetched : { id, attachments: [{ id: 'surviving' }] };
  });
  assert.deepEqual(requested.sort(), ['changed', 'deleted', 'remote']);
  assert.deepEqual(used.map(hit => hit.attachment.id), ['a', 'second']);
  assert.deepEqual(opened.map(hit => hit.attachment.id), ['surviving', 'b']);
  assert.equal(used[1].item, cached);
  assert.equal(opened[1].item, fetched);
  assert.equal(new Set([...used, ...opened].map(hit => hit.key)).size, 4);
});

test('malformed and blocked storage do not break Quick Find', () => {
  rememberSearch('A', 'hello');
  rememberOpened('A', 'old');
  const [queries, items] = values.keys();
  for (const bad of ['{', 'null', '{}', '42']) {
    values.set(queries, bad);
    values.set(items, bad);
    assert.deepEqual(recentSearches('A'), []);
    assert.deepEqual(recentlyOpened('A'), []);
  }
  values.set(queries, JSON.stringify([null, ' hi ', 'HI', {}, 4]));
  values.set(items, JSON.stringify([null, {}, { id: 6 }, { id: 'bad', attachmentId: true }, { id: 'a', body: 'ignored' }, { id: 'a' }]));
  assert.deepEqual(recentSearches('A'), ['hi']);
  assert.deepEqual(recentlyOpened('A'), [{ id: 'a' }]);
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get() { throw Error('blocked'); } });
  assert.deepEqual(recentSearches('A'), []);
  assert.deepEqual(recentlyOpened('A'), []);
  rememberSearch('A', 'private');
  rememberOpened('A', 'a');
  clearRecentSearches('A');
});

test('widening a search removes only channel qualifiers, including CSV forms and multiple scopes', () => {
  for (const [query, expected] of [
    ['in:#audio loop', 'loop'],
    ['blue CHANNEL:"#photo,#art" "cold  light" type:image  in:one,two', 'blue "cold  light" type:image'],
    ['"phrase in:#notes" in:#photos #sun after:7d', '"phrase in:#notes" #sun after:7d'],
    ['channel:only', ''],
    ['"in:#audio" music', null],
    ['login:first domain:example.org', null],
    ['in:', null],
    ['music', null],
    ['', null]
  ]) assert.equal(withoutChannelScope(query), expected, query);
});
