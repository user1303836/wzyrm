import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  extensionFilters, fileOrder, fileRows, filesStorageKey, nextFileSort, previewBlob, previewKind, readFileSort, selectVisible
} from '../src/lib/filesView.ts';
import { libraryParams } from '../src/lib/library.ts';
import { sameWorkspace, workspaceState } from '../src/lib/navHistory.ts';

function file(filename, size_bytes = 10, kind = 'file') {
  return { id: filename, filename, kind, size_bytes, mime_type: 'application/octet-stream' };
}

const items = [
  { channel_slug: 'design', created_at: '2026-10-01T01:00:00+02:00', attachments: [
    file('Cover 10.PSD', 1024 ** 3), file('cover 2.psd', 900), file('Notes.PDF', 0, 'document')
  ] },
  { channel_slug: 'audio', created_at: '2026-10-01T00:00:00Z', attachments: [
    file('Bounce.xrns', 4096), file('Pack.zip', 80), file('Notes 2.pdf', 8400, 'document')
  ] },
  { channel_slug: 'music', created_at: '2026-09-30T12:10:00Z', attachments: [file('Guide.txt', 45)] }
];
function page(items, files = items.flatMap(item => item.attachments)) {
  return { items, rows: files.map(file => ({ attachment_id: file.id })) };
}
const rows = fileRows(page(items));

test('only Files opens in List, and List differs from Grid and Stream in history', () => {
  const activeNav = { kind: 'lens', lens: 'file' };
  const state = { ...workspaceState(activeNav), activeNav };
  assert.equal(state.viewMode, 'list');
  assert.equal(workspaceState({ kind: 'lens', lens: 'media' }).viewMode, 'grid');
  assert.equal(workspaceState({ kind: 'lens', lens: 'everything' }).viewMode, 'stream');
  for (const viewMode of ['stream', 'grid']) assert.equal(sameWorkspace(state, { ...state, viewMode }), false);
});

test('every sort column and direction selects the corresponding library order', () => {
  for (const [column, key] of Object.entries({ Name: 'name', Kind: 'type', Size: 'size', Channel: 'channel', Saved: 'date' })) {
    for (const direction of ['asc', 'desc']) assert.equal(fileOrder({ column, direction }), key + '_' + direction);
  }
});

test('Files queries apply the saved search, kind, dates, name and even an empty extension before paging', () => {
  const scope = { kind: 'document', after: '2026-01-01', before: '2026-03-01', search: 'in:#design tag:work' };
  const query = { lens: 'files', scope, filename: '  Memo  ', extension: '', sort: 'size_desc' };
  assert.deepEqual(Object.fromEntries(libraryParams(query, 100, 50)), {
    sort: 'size_desc', limit: '50', offset: '100', kind: 'document', after: scope.after, before: scope.before,
    q: scope.search, filename: 'Memo', ext: ''
  });
  assert.equal(libraryParams({ ...query, extension: null }, 0, 100).has('ext'), false);
});

test('sort direction toggles, invalid storage falls back and libraries do not share state', () => {
  assert.notEqual(filesStorageKey('one'), filesStorageKey('two'));
  for (const value of [null, '{', 'null', '{"column":"Size","direction":"reverse"}', '{"column":"Tags","direction":"asc"}']) {
    assert.deepEqual(readFileSort(value), { column: 'Saved', direction: 'desc' });
  }
  const name = nextFileSort(readFileSort(null), 'Name');
  assert.deepEqual(name, { column: 'Name', direction: 'asc' });
  assert.deepEqual(readFileSort(JSON.stringify(name)), name);
  assert.equal(nextFileSort(name, 'Name').direction, 'desc');
  assert.equal(nextFileSort(name, 'Size').direction, 'desc');
  assert.equal(nextFileSort(name, 'Channel').direction, 'asc');
  assert.equal(nextFileSort(readFileSort(null), 'Saved').direction, 'asc');
});

test('extension counts include off-page files and a selected zero-count filter can be cleared', () => {
  const first = { ...page([items[0]]), total_files: 105, extensions: { pdf: 42, psd: 59, zip: 1, '': 3 } };
  assert.deepEqual(extensionFilters(first, null).map(({ label, count }) => [label, count]),
    [['All', 105], ['No extension', 3], ['.pdf', 42], ['.psd', 59], ['.zip', 1]]);
  assert.deepEqual(extensionFilters(null, null), []);
  assert.deepEqual(extensionFilters({ extensions: { psd: 1 } }, null), []);
  assert.deepEqual(extensionFilters({ total_files: 0 }, 'zip').map(({ label, count }) => [label, count]),
    [['All', 0], ['.zip', 0]]);
  const mixed = fileRows(page([{ attachments: ['.gitignore', 'README', 'out.', 'archive.tar.gz', 'a.longextension'].map(n => file(n)) }]));
  assert.deepEqual(mixed.map(row => row.extension), ['', '', '', 'gz', 'longextension']);
});

test('rows preserve result order and exact owners without leaking unmatched siblings', () => {
  const files = [items[1].attachments[1], items[0].attachments[2], items[1].attachments[0]];
  const matches = fileRows(page(items, files));
  assert.deepEqual(matches.map(row => row.file), files);
  assert.deepEqual(matches.map(row => row.kind), ['ZIP', 'PDF', 'XRNS']);
  assert.deepEqual(matches.map(row => row.channel), ['#audio', '#design', '#audio']);
  assert.equal(matches[1].item, items[0]);
  assert.equal(matches[1].file, items[0].attachments[2]);
  assert.equal(matches[1].saved, items[0].created_at);
  assert.deepEqual(fileRows(null), []);
});

test('selecting or clearing filtered rows preserves other selections without duplicates', () => {
  const selected = [rows[1].file, rows[2].file];
  const pdfs = rows.filter(row => row.extension === 'pdf').map(row => row.file);
  const all = selectVisible(selected, pdfs, false);
  assert.deepEqual(all, [rows[1].file, ...pdfs]);
  assert.deepEqual(selectVisible(all, pdfs, true), [rows[1].file]);
  assert.equal(selected.length, 2);
});

test('preview routing handles code, PDFs, media, linked files and unsupported binaries', () => {
  const kind = file => previewKind(fileRows(page([{ attachments: [file] }]))[0]);
  assert.equal(kind(file('a.ts')), 'text');
  assert.equal(kind({ ...file('README'), mime_type: 'text/plain; charset=utf-8' }), 'text');
  assert.equal(kind(file('plan.PDF')), 'pdf');
  assert.equal(kind(file('layer.psd')), 'file');
  assert.equal(kind(file('bounce.wav', 42, 'audio')), 'media');
  assert.equal(kind(file('image.png', 42, 'image')), 'media');
  assert.equal(kind({ ...file('a.txt'), source_offline: true }), 'offline');
});

test('previews cap streaming responses even without a range or content length', async () => {
  let cancelled = false;
  const response = new Response(new ReadableStream({
    pull(controller) { controller.enqueue(new TextEncoder().encode('abc')); },
    cancel() { cancelled = true; }
  }));
  assert.equal(await (await previewBlob(response, 5)).text(), 'abcab');
  assert.equal(cancelled, true);
  assert.equal((await previewBlob(new Response(''), 5)).size, 0);
  assert.equal(await (await previewBlob(new Response('text', { status: 206 }), 10)).text(), 'text');
  await assert.rejects(previewBlob(new Response('offline', { status: 503 }), 10));
});
