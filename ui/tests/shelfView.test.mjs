import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addedMessage, shelfEntry } from '../src/lib/shelf.ts';
import { canWarmShelf, duplicateFileKeys, waveformPath, shelfDetails, shelfKind, shelfRange, shelfView } from '../src/lib/shelfView.ts';

const a = { id: 'a', filename: 'Drawing 12.jpg', kind: 'image', item_id: 'art', size_bytes: 2048, content_url: '/a' };
const b = { ...a, id: 'b', filename: 'Drawing 2.jpg' };
const c = { ...a, id: 'c', filename: 'Свет 1.wav', kind: 'audio', duration_ms: 23000 };
const post = { id: 'art', channel_slug: 'visual', attachments: [a, b, c], body: 'Projects', tags: [{ name: 'spring' }] };
const note = { id: 'note', body: 'Café sketches', channel_slug: 'draft' };
const rows = [shelfEntry(post, a), shelfEntry(note), shelfEntry(post, c), shelfEntry(post, b),
  shelfEntry({ ...note, id: 'link', body: 'https://example.org/art' })];

test('type, natural filename and channel sorting leave the manually ordered shelf intact', () => {
  assert.deepEqual(rows.map(shelfKind), ['image', 'note', 'audio', 'image', 'link']);
  assert.deepEqual(shelfView(rows, 'image', '', 'name'), [rows[3], rows[0]]);
  assert.deepEqual(shelfView(rows, 'all', '', 'type').map(shelfKind), ['audio', 'image', 'image', 'link', 'note']);
  assert.deepEqual(shelfView(rows, 'all', '', 'channel'), [rows[1], rows[4], rows[0], rows[2], rows[3]]);
  assert.equal(shelfView(rows, 'all', '', 'added'), rows);
  assert.equal(shelfDetails(rows[4]).detail, 'example.org');
  assert.equal(shelfDetails(rows[2]).detail, 'WAV · 0:23 · 2.0 KB');
  assert.match(shelfDetails(shelfEntry(post)).detail, /3 files · 6.0 KB/);
});

test('search ignores case and accents, finds source metadata and avoids unselected siblings', () => {
  assert.deepEqual(shelfView(rows, 'note', 'cafe', 'added'), [rows[1]]);
  assert.deepEqual(shelfView(rows, 'image', '#visual 2.jpg spring', 'added'), [rows[0], rows[3]]);
  assert.deepEqual(shelfView(rows, 'all', 'СВЕТ', 'added'), [rows[2]]);
  assert.deepEqual(shelfView(rows, 'link', 'visual', 'name'), []);
  assert.equal(addedMessage(0, 2), 'Already on shelf');
  assert.equal(addedMessage(2, 3), 'Added 2 · 1 already on shelf');
});

test('windowing covers the visible rows including partial rows and clamps after filtering', () => {
  for (const columns of [1, 2, 5]) {
    for (const offset of [0, 32, 57, 96, 999, 1200, 5000]) {
      const { start, end } = shelfRange(200, offset, 330, 52, columns);
      assert.equal(start % columns, 0);
      assert.ok(end <= 200 && end - start <= 12 * columns);
      assert.ok(start <= Math.floor(offset / 52) * columns);
      assert.ok(end >= Math.min(200, Math.ceil((offset + 330) / 52) * columns));
    }
  }
  assert.deepEqual(shelfRange(4, 8000, 350, 120, 3), { start: 0, end: 4 });
});

test('hover staging never prepares a group, an offline source, generated region, display original or large file', () => {
  assert.equal(canWarmShelf([a]), true);
  for (const files of [[], [a, b], [{ ...a, storage_backend: 's3' }], [{ ...a, storage_mode: 'linked' }],
    [{ ...c, source_offline: true }], [{ ...a, preview_url: '/preview' }],
    [{ ...a, width: 3000, height: 3000 }], [{ ...c, size_bytes: 1024 ** 2 + 1 }], [{ ...c, id: 'region-loop' }]]) {
    assert.equal(canWarmShelf(files), false);
  }
});

test('optional deduplication keeps whole posts, regions, linked files and original selection order intact', () => {
  const file = (id, extra = {}) => shelfEntry(post, { ...a, id, blob_hash: 'one', ...extra });
  const entries = [shelfEntry(post), file('first'), file('second'), file('linked', { storage_mode: 'linked' }),
    file('unknown', { blob_hash: '' }), file('third'), file('other', { blob_hash: 'two' }), rows[1]];
  assert.deepEqual(duplicateFileKeys(entries), ['attachment:second', 'attachment:third']);
  assert.deepEqual(duplicateFileKeys(entries.slice(1, 3).reverse()), ['attachment:first']);
});

test('audio tiles use bounded real peaks from the selected file', () => {
  const waveform = Array.from({ length: 3600 }, (_, i) => i === 100 ? 1 : .1);
  const entry = shelfEntry(post, { ...c, waveform });
  assert.equal(entry.peaks.length, 36);
  assert.equal(entry.peaks[1], 100);
  assert.equal(entry.attachment.waveform, undefined);
  assert.equal(waveformPath(entry.peaks).split('M').length, 37);
  assert.equal(shelfEntry(post, a).peaks, undefined);
});
