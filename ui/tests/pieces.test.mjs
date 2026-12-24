import assert from 'node:assert/strict';
import { test } from 'node:test';
import { savePiece } from '../src/lib/api.ts';
import { createClipSaver } from '../src/lib/capture.ts';
import { adjustCrop, cropPoint, mediaSource, pieceFilename, pieceLabel, provenance, regionAttachment, sampleFilename, savedRegionFile } from '../src/lib/pieces.ts';
import { quoteOffsets } from '../src/lib/quoteRange.ts';
import { itemTitle, matchingAttachments } from '../src/lib/quickFind.ts';
import { collectionEntries, itemDragFiles, shareGrants, shelfEntry, shelfFiles, shelfTargets } from '../src/lib/shelf.ts';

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

test('subsecond audio loops and video clips distinguish both source endpoints', () => {
  for (const [file, kind, start_ms, end_ms, label] of [
    [audio, 'audio_loop', 1170, 1800, '00:01.170–00:01.800'],
    [movie, 'video_clip', 2150, 2850, '00:02.150–00:02.850'],
    [movie, 'video_clip', 59999, 60000, '00:59.999–01:00.000']
  ]) {
    const item = saved(file, kind, { start_ms, end_ms });
    assert.equal(pieceLabel(item.metadata), file.filename + ' · ' + label);
    assert.equal(itemTitle(item), pieceLabel(item.metadata));
  }
});

test('audio loops use the hub slice format for voice memos and alternate extensions', () => {
  for (const [input, ext, type] of [
    ['webm', 'wav', 'audio/wav'], ['wave', 'wav', 'audio/wav'], ['AIF', 'aiff', 'audio/aiff'],
    ['m4a', 'm4a', 'audio/mp4'], ['flac', 'flac', 'audio/flac'], ['mp3', 'mp3', 'audio/mpeg'], ['ogg', 'ogg', 'audio/ogg']
  ]) {
    const file = { ...audio, filename: 'recording.' + input, mime_type: 'audio/' + input };
    const slice = regionAttachment(file, { start_ms: 100, end_ms: 610 });
    assert.equal(slice.filename, 'recording_slice.' + ext);
    assert.equal(slice.mime_type, type);
  }
});

function clipSettings(t, settings = {}) {
  const storage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: key => settings[key] } });
  t.after(() => storage ? Object.defineProperty(globalThis, 'localStorage', storage) : delete globalThis.localStorage);
}

test('saving a clip sends only the trim request to the configured hub', async t => {
  clipSettings(t, { wzyrm_hub_url: 'https://studio.example.ts.net', wzyrm_device: 'Laptop', wzyrm_token: 'paired' });
  const piece = saved(movie, 'video_clip', { start_ms: 17000, end_ms: 48000 }).metadata;
  const item = { id: 'saved', attachments: [{ id: 'cut', kind: 'video', content_url: '/api/v1/attachments/cut/content' }] };
  const request = t.mock.method(globalThis, 'fetch', async () => Response.json(item, { status: 201 }));
  assert.deepEqual(await savePiece('notes', piece, { captureId: 'one-save' }), item);
  assert.equal(request.mock.callCount(), 1);
  const [url, options] = request.mock.calls[0].arguments;
  assert.equal(url, 'https://studio.example.ts.net/api/v1/attachments/file%2F1/clips');
  assert.equal(options.method, 'POST');
  assert.equal(options.headers.Authorization, 'Bearer paired');
  assert.equal(options.headers['Content-Type'], 'application/json');
  assert.deepEqual(JSON.parse(options.body), {
    channel_id: 'notes', start_ms: 17000, end_ms: 48000, capture_id: 'one-save', source_device: 'Laptop'
  });
});

test('only missing FFmpeg requests the media tools prompt and retries preserve the selection and capture ID', async t => {
  clipSettings(t);
  const requests = [];
  const region = Object.freeze({ start_ms: 17391, end_ms: 48120 });
  const item = { id: 'cut', attachments: [{ id: 'mp4', kind: 'video', content_url: '/api/v1/attachments/mp4/content' }] };
  t.mock.method(globalThis, 'fetch', async (_, options) => {
    requests.push(JSON.parse(options.body));
    if (requests.length === 1) return Response.json({ code: 'media_tools_missing', error: 'Enable audio and video tools' }, { status: 503 });
    if (requests.length === 2) return Response.json({ error: 'The linked source is offline.' }, { status: 503 });
    if (requests.length === 3) throw new TypeError('Failed to fetch');
    return Response.json(item);
  });
  const prompt = t.mock.fn();
  const save = createClipSaver(prompt);
  assert.equal(await save('channel', movie, region), undefined);
  assert.equal(prompt.mock.callCount(), 1);
  await assert.rejects(save('channel', movie, region), /source is offline/);
  await assert.rejects(save('channel', movie, region), /reach the hub/);
  assert.equal(prompt.mock.callCount(), 1);
  assert.deepEqual(await save('channel', movie, region), item);
  assert.ok(requests[0].capture_id);
  for (const req of requests) {
    assert.deepEqual(req, requests[0]);
    assert.deepEqual([req.start_ms, req.end_ms], [17391, 48120]);
  }
  await save('channel', movie, region);
  assert.notEqual(requests.at(-1).capture_id, requests[0].capture_id);
});

test('clip saves reject old hubs, reference-only results and the source post without offering Undo', async t => {
  clipSettings(t);
  const region = { start_ms: 100, end_ms: 800 };
  const replies = [
    new Response('Method Not Allowed', { status: 405 }),
    Response.json(saved(movie, 'video_clip', region)),
    Response.json(source)
  ];
  const request = t.mock.method(globalThis, 'fetch', async () => replies.shift());
  const save = createClipSaver(() => assert.fail('unexpected media tools prompt'));
  await assert.rejects(save('channel', movie, region), /Update your hub/);
  await assert.rejects(save('channel', movie, region), /saved video/);
  await assert.rejects(save('channel', movie, { ...region, start_ms: 200 }), /saved video/);
  const ids = request.mock.calls.map(call => JSON.parse(call.arguments[1].body).capture_id);
  assert.equal(ids[0], ids[1]);
  assert.notEqual(ids[1], ids[2]);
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

test('a saved MP4 keeps its From label and uses its own file for preview, drag, Quick Find, Shelf and Share', () => {
  const item = saved(movie, 'video_clip', { start_ms: 17000, end_ms: 48000 });
  const file = {
    id: 'cut', item_id: item.id, kind: 'video', filename: 'camera.take_clip_17000-48000.mp4',
    content_url: '/api/v1/attachments/cut/content', duration_ms: 31000, thumb_url: '/thumb', sprite_url: '/sprite'
  };
  item.attachments = [file];
  for (const clip of [item, { ...item, refs: [] }]) {
    assert.equal(pieceLabel(provenance(clip)), 'camera.take.mp4 · 00:17–00:48');
    assert.equal(savedRegionFile(clip), undefined);
    assert.deepEqual(matchingAttachments(clip, 'type:video camera'), [file]);
    assert.equal(itemTitle(clip, file), file.filename);
    assert.deepEqual(itemDragFiles(clip), [file]);
    const entry = shelfEntry(clip);
    assert.equal(entry.region, undefined);
    assert.deepEqual(shelfFiles([entry]), [file]);
    assert.deepEqual(shareGrants(shelfTargets([shelfEntry(clip, file)])), {
      item_ids: [], attachment_ids: [file.id], include_post: false
    });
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

test('quote offsets survive inline nodes, block whitespace and repeated passages without erasing word boundaries', () => {
  const text = 'Past the trees.  Past\nthe  trees.';
  assert.deepEqual(quoteOffsets(text, 'Past the trees.', 17), { start: 17, end: text.length });
  assert.equal(quoteOffsets('ahelloworldb', 'hello\n\nworld'), null);
  assert.deepEqual(quoteOffsets('ahello\nworldb', 'hello\n\nworld'), { start: 1, end: 12 });
  assert.deepEqual(
    quoteOffsets('The files are nowhere. The files are now here.', 'The files are now here.'),
    { start: 23, end: 46 }
  );
  assert.equal(quoteOffsets('The files are nowhere.', 'now here'), null);
  assert.equal(quoteOffsets('The files are nowhere.', 'now\nhere'), null);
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
