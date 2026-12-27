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

test('browser copyAttachments distinguishes image pixels, link copies, image-denied fallback, and copy failure (#33)', async t => {
  const storage = new Map([['wzyrm_library_id', 'lib']]);
  const origLocalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  const origWindow = Object.getOwnPropertyDescriptor(globalThis, 'window');
  const origDocument = Object.getOwnPropertyDescriptor(globalThis, 'document');
  const origNavigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  const origClipboardItem = Object.getOwnPropertyDescriptor(globalThis, 'ClipboardItem');
  const origHTMLElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLElement');
  const restore = (key, desc) => {
    if (desc) Object.defineProperty(globalThis, key, desc);
    else delete globalThis[key];
  };
  t.after(() => {
    restore('localStorage', origLocalStorage);
    restore('window', origWindow);
    restore('document', origDocument);
    restore('navigator', origNavigator);
    restore('ClipboardItem', origClipboardItem);
    restore('HTMLElement', origHTMLElement);
  });

  const writtenItems = [];
  const writtenTexts = [];
  let denyImage = false;
  let denyText = false;
  let allowExecCopy = false;

  Object.defineProperty(globalThis, 'HTMLElement', { configurable: true, value: class {} });

  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: k => storage.get(k) ?? null, setItem: (k, v) => storage.set(k, v) }
  });
  Object.defineProperty(globalThis, 'window', {
    configurable: true, value: Object.assign(new EventTarget(), { location: { origin: 'http://127.0.0.1:7433' } })
  });
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      activeElement: null,
      querySelector: () => null,
      body: { appendChild: () => {} },
      createElement: () => ({ value: '', style: {}, select() {}, remove() {} }),
      execCommand: () => allowExecCopy
    }
  });
  Object.defineProperty(globalThis, 'ClipboardItem', {
    configurable: true,
    value: class FakeClipboardItem {
      constructor(items) { this.items = items; }
    }
  });
  Object.defineProperty(globalThis, 'navigator', {
    configurable: true,
    value: {
      clipboard: {
        async write(items) {
          if (denyImage) throw new Error('NotAllowedError');
          for (const item of items) {
            for (const [mime, val] of Object.entries(item.items)) {
              writtenItems.push({ mime, blob: await val });
            }
          }
        },
        async writeText(text) {
          if (denyText) throw new Error('NotAllowedError');
          writtenTexts.push(text);
        }
      }
    }
  });
  t.mock.method(globalThis, 'fetch', async (url) => {
    if (String(url).includes('/blobs/')) return new Response(new Uint8Array([137, 80, 78, 71]), { headers: { 'Content-Type': 'image/png' } });
    return Response.json({ ok: true }, { status: 201 });
  });

  const { registerHooks } = await import('node:module');
  const hooks = registerHooks({
    resolve(id, context, next) {
      if (context.parentURL?.endsWith('/assetActions.ts') && id === './native') {
        const stub = 'export const isTauri = () => false, copyNativeAttachments = async () => {}, copyNativePng = async () => {}, ' +
          'copyNativeText = async () => {}, downloadAttachments = async () => {}, exportWorkspaceFolder = async () => null, revealAttachmentInFileManager = async () => ""';
        return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
      }
      return next(id, context);
    }
  });
  const { copyAttachments, copyResultToast } = await import('../src/lib/assetActions.ts');
  hooks.deregister();
  const png = (id) => ({ id, item_id: 'i1', kind: 'image', filename: `${id}.png`, mime_type: 'image/png', size_bytes: 4, content_url: `/api/v1/blobs/${id}` });
  const txt = (id) => ({ id, item_id: 'i2', kind: 'file', filename: `${id}.txt`, mime_type: 'text/plain', size_bytes: 4, content_url: `/api/v1/blobs/${id}` });

  // 1 PNG -> binary PNG pixels written, no link toast needed
  const singlePngMsg = await copyAttachments([png('p1')]);
  assert.equal(singlePngMsg, 'Image copied');
  assert.equal(copyResultToast(singlePngMsg), null);
  assert.equal(writtenItems.length, 1);
  assert.equal(writtenItems[0].mime, 'image/png');
  assert.equal(writtenTexts.length, 0);

  // 2 PNGs -> newline-separated hub links written, link toast returned
  const twoPngMsg = await copyAttachments([png('p1'), png('p2')]);
  assert.equal(twoPngMsg, 'File links copied');
  assert.equal(copyResultToast(twoPngMsg), 'File links copied');
  assert.equal(writtenItems.length, 1);
  assert.equal(writtenTexts.at(-1), 'http://127.0.0.1:7433/api/v1/blobs/p1\nhttp://127.0.0.1:7433/api/v1/blobs/p2');

  // 6 text files -> 6 hub links written, link toast returned
  const sixTexts = Array.from({ length: 6 }, (_, i) => txt(`t${i + 1}`));
  const sixTxtMsg = await copyAttachments(sixTexts);
  assert.equal(sixTxtMsg, 'File links copied');
  assert.equal(copyResultToast(sixTxtMsg), 'File links copied');
  assert.equal(writtenTexts.at(-1).split('\n').length, 6);

  // 1 text file -> single hub link written, singular toast returned
  const oneTxtMsg = await copyAttachments([txt('t1')]);
  assert.equal(oneTxtMsg, 'File link copied');
  assert.equal(copyResultToast(oneTxtMsg), 'File link copied');
  assert.equal(writtenTexts.at(-1), 'http://127.0.0.1:7433/api/v1/blobs/t1');

  // 1 PNG with image clipboard denied -> falls back to hub link
  denyImage = true;
  const fallbackMsg = await copyAttachments([png('p1')]);
  assert.equal(fallbackMsg, 'File link copied');
  assert.equal(copyResultToast(fallbackMsg), 'File link copied');
  assert.equal(writtenTexts.at(-1), 'http://127.0.0.1:7433/api/v1/blobs/p1');

  // Both image and text clipboard denied -> Copy failed
  denyText = true;
  allowExecCopy = false;
  await assert.rejects(copyAttachments([png('p1')]), /Copy failed/);
});
