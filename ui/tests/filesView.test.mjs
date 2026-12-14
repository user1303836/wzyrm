import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  extensionFilters, fileRows, filesStorageKey, nextFileSort, previewBlob, previewKind, readFileSort, selectVisible, sortFileRows
} from '../src/lib/filesView.ts';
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
const rows = fileRows(items);
const sorted = (column, direction = 'asc') => sortFileRows(rows, { column, direction });

test('only Files opens in List, and List differs from Grid and Stream in history', () => {
  const activeNav = { kind: 'lens', lens: 'file' };
  const state = { ...workspaceState(activeNav), activeNav };
  assert.equal(state.viewMode, 'list');
  assert.equal(workspaceState({ kind: 'lens', lens: 'media' }).viewMode, 'grid');
  assert.equal(workspaceState({ kind: 'lens', lens: 'everything' }).viewMode, 'stream');
  for (const viewMode of ['stream', 'grid']) assert.equal(sameWorkspace(state, { ...state, viewMode }), false);
});

test('natural filename ordering ignores case, handles embedded numbers and leaves input untouched', () => {
  const names = ['Bounce.xrns', 'cover 2.psd', 'Cover 10.PSD', 'Guide.txt', 'Notes 2.pdf', 'Notes.PDF', 'Pack.zip'];
  assert.deepEqual(sorted('Name').map(row => row.file.filename), names);
  assert.deepEqual(sorted('Name', 'desc').map(row => row.file.filename), names.reverse());
  assert.equal(rows[0].file.filename, 'Cover 10.PSD');
});

test('Kind, byte size, channel and saved time sort the underlying values, preserving ties', () => {
  assert.deepEqual(sorted('Kind').map(row => row.kind), ['PDF', 'PDF', 'PSD', 'PSD', 'TXT', 'XRNS', 'ZIP']);
  assert.deepEqual(sorted('Size').map(row => row.file.size_bytes), [0, 45, 80, 900, 4096, 8400, 1024 ** 3]);
  assert.deepEqual(sorted('Channel', 'desc').map(row => row.channel),
    ['#music', '#design', '#design', '#design', '#audio', '#audio', '#audio']);
  assert.deepEqual(sorted('Saved', 'desc'), [...rows.slice(3, 6), ...rows.slice(0, 3), rows[6]]);
  assert.deepEqual(sorted('Saved').slice(1, 4), rows.slice(0, 3));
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

test('filter pill counts are based on all matched attachments and ignore extension case', () => {
  assert.deepEqual(extensionFilters(rows).map(({ label, count }) => [label, count]),
    [['All', 7], ['.pdf', 2], ['.psd', 2], ['.txt', 1], ['.xrns', 1], ['.zip', 1]]);
  assert.deepEqual(extensionFilters([]), []);
  assert.deepEqual(extensionFilters(rows.filter(row => row.extension === 'psd')), []);
  const mixed = fileRows([{ attachments: ['.gitignore', 'README', 'out.', 'archive.tar.gz', 'a.longextension'].map(n => file(n)) }]);
  assert.deepEqual(extensionFilters(mixed).map(({ label, count }) => [label, count]),
    [['All', 5], ['No extension', 3], ['.gz', 1], ['.longextension', 1]]);
});

test('mixed captures and partial tag matches keep the file IDs and the correct owner', () => {
  const item = { ...items[0], matched_attachment_ids: ['Notes.PDF'] };
  const matches = fileRows([item, { body: 'text' }]);
  assert.equal(matches.length, 1);
  assert.equal(matches[0].item, item);
  assert.equal(matches[0].file, item.attachments[2]);
  const mixed = { ...items[0], attachments: [...items[0].attachments, file('img.png', 5, 'image')] };
  assert.equal(fileRows([mixed], 'file').length, 3);
  assert.equal(fileRows([mixed], 'image')[0].file.filename, 'img.png');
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
  const kind = file => previewKind(fileRows([{ attachments: [file] }])[0]);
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
