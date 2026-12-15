import { test } from 'node:test';
import assert from 'node:assert/strict';
import { clipboardSearch } from '../src/lib/quickFind.ts';
import { normalizePageUrl, parseSearchFilters } from '../src/lib/searchFilters.ts';

test('a pasted page ignores tracking, keeps meaningful query parameters and exposes the original for literal search', () => {
  const raw = 'http://WWW.YouTube.com/watch/?v=AbC&UTM_medium=post&fbclid=1&gclid=2&ref=3&s=4&t=15&list=MyMix#intro';
  assert.equal(normalizePageUrl(raw), 'youtube.com/watch?list=MyMix&v=AbC');
  assert.equal(normalizePageUrl('https://example.com///?utm_source=hn'), 'example.com');
  assert.equal(normalizePageUrl('https://example.com:8080/Synth?a=2&a=1'), 'example.com:8080/Synth?a=2&a=1');
  assert.notEqual(normalizePageUrl(raw), normalizePageUrl('https://youtube.com/watch?v=abc&list=MyMix'));
  const paste = clipboardSearch({ getData: () => ' ' + raw + '\n' }, true);
  assert.deepEqual(paste, { kind: 'url', url: raw });
  const parsed = parseSearchFilters('url:' + raw);
  assert.equal(parsed.filters[0].label, 'youtube.com/watch?list=MyMix&v=AbC');
  assert.equal(parsed.filters[0].value, raw);
  assert.equal(parseSearchFilters('url:example.com/synth-guide?utm_source=hn').filters[0].label, 'example.com/synth-guide');
  assert.equal(parsed.text, '');
  assert.equal(parseSearchFilters(raw, undefined, true).query, raw);
});

test('clipboard images win over accompanying URLs, ordinary paste stays native, and URL mode needs an empty box', () => {
  const image = new File(['image'], 'Clipboard.png', { type: 'image/png' });
  const text = new File(['text'], 'notes.txt', { type: 'text/plain' });
  const url = 'https://example.com/synth-guide';
  for (const data of [
    { files: [text, image] },
    { items: [{ kind: 'string' }, { kind: 'file', type: image.type, getAsFile: () => image }], getData: () => url }
  ]) {
    const search = clipboardSearch(data, false);
    assert.equal(search.kind, 'image');
    assert.equal(search.file, image);
  }
  assert.equal(clipboardSearch(null, true), null);
  assert.equal(clipboardSearch({ getData: () => url }, false), null);
  assert.deepEqual(clipboardSearch({ getData: t => t === 'text/uri-list' ? url : '' }, true), { kind: 'url', url });
  for (const value of ['file:///tmp/a', 'javascript:alert(1)', 'https://', 'http:///missing', 'https://u:p@example.com',
    'example.com', 'notes ' + url, url + '\nanother line', url + ' more', url + '\n' + url]) {
    assert.equal(clipboardSearch({ getData: () => value }, true), null, value);
  }
});

test('the pasted page takes priority over a different first embed or attachment', async () => {
  const { itemTitle, matchedLink, matchingAttachments } = await import('../src/lib/quickFind.ts');
  const url = 'https://example.com/wiki/Filter_(signal)';
  const item = { body: 'See also ' + url, attachments: [{ id: 'cover', filename: 'Cover.png' }],
    links: [{ id: 'other', url: 'https://another.test', title: 'Another page' }, { id: 'page', url, title: 'Filters' }],
    match_context: { source: 'link', link_id: 'page' } };
  assert.equal(matchedLink(item).url, url);
  assert.equal(itemTitle(item), 'Filters');
  assert.deepEqual(matchingAttachments(item, 'url:' + url), []);
  item.match_context = { source: 'link', url };
  assert.equal(matchedLink(item).domain, 'example.com');
  assert.equal(itemTitle(item), url);
});

test('usage chips compose with channel, file, tag and time filters and leave unknown values intact', () => {
  const search = parseSearchFilters('used:7d action:drag type:image in:#inspo #mix');
  assert.deepEqual(search.filters.map(f => f.label), ['Used in last 7 days', 'Dragged', 'Images', 'In #inspo', 'Tag mix']);
  assert.equal(parseSearchFilters('used:30d').filters[0].label, 'Used in last 30 days');
  assert.equal(parseSearchFilters('used:true').filters[0].label, 'Recently used');
  assert.equal(parseSearchFilters('used:drag #audio').filters[0].label, 'Dragged');
  assert.equal(parseSearchFilters('action:download').filters[0].label, 'Saved');
  assert.equal(parseSearchFilters('used:no action:missing "used:true"').text, 'used:no action:missing "used:true"');
});

test('library history keeps multiple files and actions, retries offline and ages out old events', async (t) => {
  const { rememberUse, usageHistory } = await import('../src/lib/quickFind.ts');
  const data = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: key => data.get(key), setItem: (k, v) => data.set(k, v) }
  });
  t.after(() => delete globalThis.localStorage);
  for (let i = 0; i < 12; i++) rememberUse('lib', 'post', String(i), 'drag');
  rememberUse('lib', 'post', '1', 'copy');
  rememberUse('lib', 'queued-1', undefined, 'copy');
  assert.equal(usageHistory('lib').length, 13);
  assert.equal(usageHistory('lib')[0].lastUsed.action, 'copy');
  assert.equal(usageHistory('lib')[0].pending, true);
  assert.deepEqual(usageHistory('other'), []);
  const key = [...data.keys()][0];
  data.set(key, JSON.stringify([{ id: 'old', lastUsed: { used_at: '2000-01-01T00:00:00Z', action: 'drag' } },
    { id: 'bad', lastUsed: { used_at: 'invalid', action: 'share' } }, null, { id: 'legacy', attachmentId: 'a' }]));
  assert.deepEqual(usageHistory('lib'), [{ id: 'legacy', attachmentId: 'a' }]);
});

test('merge recent activity by exact target and matching action without selecting a sibling for a text copy', async () => {
  const { formatUsage, mergeUsage } = await import('../src/lib/exploreMemory.ts');
  const { matchingAttachments } = await import('../src/lib/quickFind.ts');
  const now = Date.parse('2026-12-15T12:05:00Z');
  const item = { id: 'p', channel_slug: 'music', body: 'Filter sweep',
    attachments: [{ id: 'cover', kind: 'image', filename: 'cover.png' }, { id: 'loop', kind: 'audio', filename: 'loop.wav' }] };
  const use = (action, used_at, attachment_id) => ({ action, used_at, attachment_id, source_device: 'Laptop' });
  const hub = [{ ...item, last_used: use('drag', '2026-12-12T12:00:00Z', 'loop') },
    { ...item, last_used: use('copy', '2026-12-01T12:00:00Z', 'cover') }];
  const local = [
    { id: 'p', lastUsed: use('copy', '2026-12-15T10:00:00Z') },
    { id: 'p', attachmentId: 'cover', lastUsed: use('download', '2026-12-10T12:00:00Z') },
    { id: 'p', attachmentId: 'loop', lastUsed: use('drag', '2026-12-05T12:00:00Z') },
    { id: 'p', attachmentId: 'gone', lastUsed: use('share', '2026-12-15T12:00:00Z') }
  ];
  const merged = mergeUsage(hub, local, [item], 'used:true', now);
  assert.deepEqual(merged.map(it => formatUsage(it.last_used, now)), ['Copied 2h ago', 'Dragged 3d ago', 'Saved 5d ago']);
  assert.deepEqual(merged.map(it => matchingAttachments(it, 'used:true').map(a => a.id)), [[], ['loop'], ['cover']]);
  assert.equal(mergeUsage([], local, [item], 'used:7d type:image', now).length, 1);
  assert.equal(mergeUsage([], local, [item], 'used:drag in:#audio', now).length, 0);
  assert.equal(mergeUsage([], local, [item], 'used:7d action:drag', now).length, 0);
});

test('a failed usage write retries with its original time and library, and a removed file stays removed', async (t) => {
  const data = new Map([['wzyrm_library_id', 'A'], ['wzyrm_device', 'Studio Mac']]);
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: key => data.get(key), setItem: (k, v) => data.set(k, v) }
  });
  t.after(() => delete globalThis.localStorage);
  const attempts = [];
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    attempts.push(JSON.parse(options.body));
    if (attempts.length === 1) throw Error('offline');
    return Response.json({ ok: true }, { status: attempts.length === 2 ? 201 : 404 });
  });
  const { recordUsage, syncUsage } = await import('../src/lib/usage.ts');
  const { usageHistory } = await import('../src/lib/quickFind.ts');
  recordUsage('drag', 'item', 'file');
  assert.equal(usageHistory('A')[0].pending, true);
  await syncUsage('A');
  assert.equal(attempts.length, 1);
  data.set('wzyrm_library_id', 'B');
  await syncUsage('A');
  assert.equal(attempts.length, 1);
  data.set('wzyrm_library_id', 'A');
  await syncUsage('A');
  assert.deepEqual(attempts[1], attempts[0]);
  assert.deepEqual(attempts[1], { library_id: 'A', item_id: 'item', attachment_id: 'file', source_device: 'Studio Mac',
    action: 'drag', used_at: usageHistory('A')[0].lastUsed.used_at });
  assert.ok(!usageHistory('A')[0].pending);
  recordUsage('copy', 'item', 'gone');
  await syncUsage('A');
  assert.equal(usageHistory('A').length, 1);
  assert.equal(attempts.length, 3);
});

test('an idle sync and a multi-file drag in the same tick keep every pending use', async t => {
  const data = new Map([['wzyrm_library_id', 'lib']]);
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: key => data.get(key), setItem: (k, v) => data.set(k, v) }
  });
  t.after(() => delete globalThis.localStorage);
  const { recordFiles, syncUsage } = await import('../src/lib/usage.ts');
  const { usageHistory } = await import('../src/lib/quickFind.ts');
  const events = [];
  t.mock.method(globalThis, 'fetch', async (_, options) => {
    events.push(JSON.parse(options.body));
    return Response.json({ ok: true }, { status: 201 });
  });
  void syncUsage('lib');
  recordFiles('drag', [{ item_id: 'p', id: 'a' }, { item_id: 'p', id: 'b' }, { item_id: 'n', id: 'note-n' }]);
  assert.equal(usageHistory('lib').filter(row => row.pending).length, 3);
  await syncUsage('lib');
  assert.deepEqual(events.map(e => [e.item_id, e.attachment_id, e.action]),
    [['p', 'a', 'drag'], ['p', 'b', 'drag'], ['n', undefined, 'drag']]);
  assert.ok(usageHistory('lib').every(row => !row.pending));
});

test('a successful refresh drops stale synced rows while offline replay keeps pending actions', async t => {
  const data = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: key => data.get(key), setItem: (k, v) => data.set(k, v) }
  });
  t.after(() => delete globalThis.localStorage);
  const { loadUsage } = await import('../src/lib/usage.ts');
  const { saveUsageHistory } = await import('../src/lib/quickFind.ts');
  const use = { action: 'drag', used_at: new Date().toISOString(), source_device: 'Laptop' };
  const cached = [{ id: 'stale' }, { id: 'pending' }];
  saveUsageHistory('lib', [
    { id: 'pending', lastUsed: use, pending: true }, { id: 'stale', lastUsed: use, pending: false }
  ]);
  const load = () => loadUsage('lib', 'used:7d', cached, new AbortController().signal);
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json([]));
  assert.deepEqual((await load()).map(item => item.id), ['pending']);
  fetch.mock.mockImplementation(async () => Response.json({ error: 'denied' }, { status: 403 }));
  await assert.rejects(load(), { status: 403 });
  fetch.mock.mockImplementation(async () => { throw Error('offline'); });
  assert.deepEqual((await load()).map(item => item.id), ['pending', 'stale']);
});
