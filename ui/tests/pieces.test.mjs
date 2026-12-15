import assert from 'node:assert/strict';
import { test } from 'node:test';
import { adjustCrop, cropPoint, mediaSource, pieceFilename, pieceLabel, provenance, regionAttachment, sampleFilename, savedRegionFile } from '../src/lib/pieces.ts';
import { quoteOffsets } from '../src/lib/quoteRange.ts';
import { itemTitle } from '../src/lib/quickFind.ts';
import { collectionEntries, itemDragFiles, shelfEntry, shelfFiles } from '../src/lib/shelf.ts';

const movie = { id: 'file/1', item_id: 'original', filename: 'camera.take.mp4', kind: 'video' };
const audio = { ...movie, id: 'bass', filename: 'bass.wav', kind: 'audio' };
const source = { id: 'original', body: 'Private notes', attachments: [audio, movie] };

function saved(file, kind, props) {
  return {
    id: 'derived', body: '',
    metadata: { ...mediaSource(file), derived_kind: kind, ...props },
    refs: [{ relation: 'derived', target_item_id: 'original', target: source }]
  };
}

test('scaled display coordinates yield a full-resolution crop in either direction', () => {
  const bounds = { left: 100, top: 30, width: 480, height: 270 };
  const a = cropPoint({ x: 180, y: 80 }, bounds, 1920, 1080);
  const b = cropPoint({ x: 340, y: 200 }, bounds, 1920, 1080);
  const rect = { x: 320, y: 200, w: 640, h: 480 };
  assert.deepEqual(adjustCrop(null, 'draw', b, a, 1920, 1080), rect);
  assert.deepEqual(adjustCrop(rect, 'move', a, { x: 1920, y: 1080 }, 1920, 1080), { ...rect, x: 1280, y: 600 });
  assert.deepEqual(adjustCrop(rect, 'nw', a, { x: 0, y: 0 }, 1920, 1080), { x: 0, y: 0, w: 960, h: 680 });
  assert.deepEqual(cropPoint({ x: -1, y: 900 }, bounds, 1920, 1080), { x: 0, y: 1080 });
});

test('frame and clip names preserve the basename and use precise source positions', () => {
  const frame = saved(movie, 'video_frame', { timestamp_ms: 102342 });
  assert.equal(pieceFilename(movie, provenance(frame)), 'camera.take_frame_01m42s.png');
  assert.equal(pieceLabel(frame.metadata), 'camera.take.mp4 · 01:42');
  assert.equal(pieceFilename({ filename: '..\\folder/name?.png' }, { derived_kind: 'image_crop' }), 'name__crop.png');
  const clip = regionAttachment(movie, { start_ms: 250, end_ms: 1701 });
  assert.equal(clip.filename, 'camera.take_clip_250-1701.mp4');
  assert.equal(clip.content_url, '/api/v1/attachments/file%2F1/video-slice?start_ms=250&end_ms=1701');
});

test('sample names keep one WAV suffix and a safe, portable stem for every export', () => {
  const file = { ...audio, filename: 'folder/Glass Harbor 96 BPM Am.aiff' };
  const fallback = pieceFilename(file, { derived_kind: 'audio_edit' });
  assert.equal(fallback, 'Glass Harbor 96 BPM Am_edit.wav');
  for (const name of ['', '...  ', '.wav', ' /<>:"\\|?*\0 ', ' .WaV. ']) {
    assert.equal(sampleFilename(file, name), fallback);
  }
  assert.equal(sampleFilename(file, ' . Warm Pad Grain.WAV.wav... '), 'Warm Pad Grain.wav');
  assert.equal(sampleFilename(file, '../P/\\ad:\u0003 1?*"\u007f'), 'Pad 1.wav');
  assert.equal(sampleFilename(file, 'Étude.02'), 'Étude.02.wav');
  assert.equal(sampleFilename(file, 'con'), '_con.wav');
  assert.equal(sampleFilename(file, '...  LPT1 .wav'), '_LPT1.wav');
  assert.equal(sampleFilename(file, ' . Lead .wav.WAV '), 'Lead.wav');
  assert.equal(sampleFilename(file, '琴'.repeat(120)), '琴'.repeat(65) + '.wav');
  assert.equal(sampleFilename(file, 'a'.repeat(192) + '.wav take two'), 'a'.repeat(192) + '.wav');
  assert.equal(sampleFilename({ filename: 'loop_edit.wav' }), 'loop_edit_2.wav');
  assert.equal(sampleFilename({ filename: 'loop_edit_2.wav' }), 'loop_edit_3.wav');
});

test('Quick Find and Shelf export only the referenced audio or video region', () => {
  for (const [file, kind, route] of [[movie, 'video_clip', 'video-slice'], [audio, 'audio_loop', 'slice']]) {
    const piece = saved(file, kind, { start_ms: 8230, end_ms: 16000 });
    const attachment = savedRegionFile(piece);
    assert.equal(itemTitle(piece), file.filename + ' · 00:08–00:16');
    assert.equal(attachment.content_url, '/api/v1/attachments/' + encodeURIComponent(file.id) + '/' + route + '?start_ms=8230&end_ms=16000');
    assert.deepEqual(itemDragFiles(piece), [attachment]);
    const entry = shelfEntry(piece);
    assert(!JSON.stringify(entry).includes('Private notes'));
    assert.deepEqual(shelfFiles([entry]), [attachment]);
    assert.equal(savedRegionFile({ ...piece, refs: [] }), undefined);
    assert.equal(savedRegionFile({ ...piece, metadata: { ...piece.metadata, source_attachment_id: 'gone' } }), undefined);
  }
});

test('invalid provenance cannot draw a crop or seek outside a valid range', () => {
  for (const [kind, props] of [
    ['image_crop', { crop: { x: 0, y: 0, w: 20, h: 0 } }],
    ['audio_loop', { start_ms: 1, end_ms: 1 }],
    ['video_clip', { start_ms: -1, end_ms: 2 }],
    ['video_frame', { timestamp_ms: 0.5 }],
    ['unknown', {}]
  ]) assert.equal(provenance(saved(movie, kind, props)), null);
});

test('quote offsets survive inline nodes, block whitespace and repeated passages', () => {
  const text = 'Past the trees.  Past\nthe  trees.';
  assert.deepEqual(quoteOffsets(text, 'Past the trees.', 17), { start: 17, end: text.length });
  assert.deepEqual(quoteOffsets('ahelloworldb', 'hello\n\nworld'), { start: 1, end: 11 });
  assert.equal(quoteOffsets(text, 'absent'), null);
  assert.equal(quoteOffsets(text, '\n'), null);
});

test('a tab collection retains its chosen order and skips unavailable targets', () => {
  const tabs = ['one', 'two', 'three'].map(id => ({ id, body: 'https://example.org/' + id }));
  const collection = {
    metadata: { derived_kind: 'tab_collection', source_item_id: 'dump', tab_ids: ['three', 'gone', 'one'] },
    refs: tabs.map(target => ({ relation: 'derived', target, target_item_id: target.id }))
  };
  assert.equal(pieceLabel(provenance(collection)), 'Tab Dump · 3 tabs');
  assert.deepEqual(collectionEntries(collection).map(entry => entry.item.id), ['three', 'one']);
});
