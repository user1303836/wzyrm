import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setImmediate } from 'node:timers/promises';
import { get } from 'svelte/store';
import { clientId, fetchBootstrap, fetchLibraryPage, HttpError, testHubConnection, updateItem } from '../src/lib/api.ts';
import { createLibraryPager } from '../src/lib/library.ts';
import { audioRows } from '../src/lib/audioMetadata.ts';
import { fileRows } from '../src/lib/filesView.ts';

const request = (lens, kind = 'all') => ({ lens, sort: 'date_desc', scope: { kind, source: 'one', revision: 1 } });
const read = (query, offset = 0, limit = 100, signal = new AbortController().signal) =>
  fetchLibraryPage(query, offset, limit, signal);

function file(id, kind, filename, size = 16) {
  return { id, kind, filename, size_bytes: size, content_url: '/api/v1/attachments/' + id + '/content' };
}

const mix = {
  id: 'mix', channel_slug: 'studio', channel_id: 's', created_at: '2026-01-03T00:00:00Z',
  body: 'Piano', tags: [{ name: 'clean' }], metadata: { derived_kind: 'audio_edit' },
  attachments: [file('a', 'audio', 'Loop_128_Am.wav'), file('b', 'audio', 'mix.m4a'), file('c', 'document', 'Take10.PDF')]
};
const score = {
  id: 'score', channel_slug: 'scores', created_at: '2026-01-01T00:00:00Z',
  attachments: [file('d', 'document', 'take2.pdf', 128), file('e', 'file', 'README')]
};
const bass = {
  id: 'bass', channel_slug: 'bass', created_at: '2026-01-02T00:00:00Z',
  metadata: { audio_regions: { f: { one: { name: 'Intro', start_ms: 0, end_ms: 2000 } } } },
  attachments: [{ ...file('f', 'audio', 'bass.flac'), metadata: { TBPM: '92', TKEY: 'F minor' } }]
};

function mockHub(t, respond) {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    const { pathname, searchParams } = new URL(url, 'https://test.invalid');
    const call = { endpoint: pathname.split('/').pop(), params: Object.fromEntries(searchParams), ...init };
    calls.push(call);
    return respond(call) ?? Response.json({ error: 'not found' }, { status: 404 });
  });
  return calls;
}

test('v0.2 preflights allow connection, reads and edits, while modern writes keep the originating tab', async t => {
  let version = '0.2.0';
  const calls = mockHub(t, ({ endpoint }) => {
    if (endpoint === 'status') return Response.json({ hub: { version } });
    if (endpoint === 'bootstrap') return Response.json({ server_info: { version } });
    if (endpoint === 'items') return Response.json([mix]);
    if (endpoint === mix.id) return Response.json(mix);
  });
  assert.ok((await testHubConnection('https://test.invalid', 'test-token')).ok);
  assert.equal(calls[0].headers.Authorization, 'Bearer test-token');
  await fetchBootstrap();
  await read({ ...request('audio'), estimates: { b: { bpm: 90 } } });
  await updateItem(mix.id, { body: 'Revised' });
  for (const call of calls) {
    assert.ok(Object.keys(call.headers).every(header => ['Authorization', 'Content-Type', 'X-Device-Name'].includes(header)), call.endpoint);
  }
  version = '0.4.4';
  await fetchBootstrap();
  await updateItem(mix.id, { body: 'Revised again' });
  assert.equal(calls.at(-1).headers['X-Wzyrm-Client'], clientId);
});

test('legacy audio uses item cursors, resolves edits and multiple files, filters globally and pages the sorted rows', async t => {
  const query = request('audio');
  query.scope.after = '2026-01-01T00:00:00Z';
  const calls = mockHub(t, ({ endpoint, params }) => {
    if (endpoint !== 'items') return;
    assert.equal(params.type, 'audio');
    assert.equal(params.after, query.scope.after);
    if (params.before_id) {
      assert.equal(params.before_id, 'mix');
      return Response.json({ items: [bass], has_older: false });
    }
    return Response.json({ items: [mix], has_older: true });
  });
  const first = await read(query, 0, 2);
  assert.equal(first.total_count, 3);
  assert.equal(first.has_more, true);
  assert.deepEqual(first.items.map(i => i.id), ['mix']);
  assert.deepEqual(audioRows(first).map(r => r.file.id), ['a', 'b']);
  assert.equal(audioRows(first)[0].item.metadata.derived_kind, 'audio_edit');
  const second = await read(query, 2, 2);
  assert.equal(second.has_more, false);
  assert.deepEqual(audioRows(second).map(r => r.file.id), ['f']);
  const sorted = await read({ ...query, sort: 'bpm_asc' });
  assert.deepEqual(sorted.rows.map(r => r.attachment_id), ['f', 'a', 'b']);
  assert.deepEqual(sorted.keys, { Fm: 1, Am: 1 });
  assert.deepEqual(sorted.channels, { studio: 2, bass: 1 });
  const selected = await read({ ...query, text: 'clean #studio piano', minimum: 100, maximum: 130, key: 'Am', channel: 's' });
  assert.deepEqual(selected.rows, [{ attachment_id: 'a', bpm: 128, key: 'Am' }]);
  assert.equal((await read({ ...query, text: 'intro' })).rows[0].attachment_id, 'f');
  assert.deepEqual(calls.map(c => c.endpoint), ['audio', 'items', 'items']);
});

test('legacy audio handles a full bare-array page and a 404 on session estimates', async t => {
  const query = { ...request('audio'), estimates: { b: { bpm: 70, key: 'Cm' } }, key: 'Cm' };
  const calls = mockHub(t, ({ endpoint, params }) => {
    if (endpoint !== 'items') return;
    if (params.before_id) return Response.json([mix]);
    return Response.json(Array.from({ length: +params.limit }, (_, i) => ({
      id: 'post' + i, attachments: [file('song' + i, 'audio', i + '.mp3')]
    })));
  });
  const page = await read(query);
  assert.equal(calls[0].method, 'POST');
  assert.equal(calls[2].params.before_id, 'post' + (+calls[1].params.limit - 1));
  assert.deepEqual(page.rows, [{ attachment_id: 'b', bpm: 70, key: 'Cm' }]);
  assert.equal(page.total_files, +calls[1].params.limit + 2);
});

test('legacy Files includes documents, generic files and media-only posts once with natural sorting and extension counts', async t => {
  const query = request('files');
  const calls = mockHub(t, ({ endpoint, params }) => {
    if (endpoint === 'items') return Response.json({ file: [mix, score], media: [], audio: [mix, bass] }[params.type]);
  });
  const all = await read(query);
  assert.equal(all.total_count, 6);
  assert.equal(all.items.length, 3);
  assert.equal(all.extensions[''], 1);
  assert.equal(all.extensions.pdf, 2);
  const pdf = await read({ ...query, sort: 'name_asc', filename: '  TaKe ', extension: 'pdf' });
  assert.deepEqual(fileRows(pdf).map(r => r.file.filename), ['take2.pdf', 'Take10.PDF']);
  assert.equal((await read({ ...query, sort: 'size_desc' })).rows[0].attachment_id, 'd');
  assert.deepEqual((await read({ ...query, extension: '' })).rows, [{ attachment_id: 'e' }]);
  assert.ok(calls.some(c => c.params.type === 'file'));
  assert.equal(calls.filter(c => c.endpoint === 'files').length, 1);
  assert.deepEqual((await read(request('files', 'other'))).rows, [{ attachment_id: 'e' }]);
});

test('legacy saved Files views keep search scope, dates and matched attachments', async t => {
  const query = request('files');
  query.scope.search = 'in:studio type:audio';
  query.scope.after = '2026-01-02T00:00:00Z';
  mockHub(t, ({ endpoint, params }) => {
    if (endpoint !== 'search') return;
    assert.equal(params.q, query.scope.search);
    return Response.json({ results: [score, { ...mix, matched_attachment_ids: ['b'] }] });
  });
  assert.deepEqual((await read(query)).rows, [{ attachment_id: 'b' }]);
});

test('item-only saved searches narrow mixed posts to the matching files', async t => {
  const query = request('files');
  query.scope.search = 'type:audio ext:wav';
  mockHub(t, ({ endpoint }) => endpoint === 'search' ? Response.json({ results: [mix] }) : undefined);
  const page = await read(query);
  assert.deepEqual(page.rows, [{ attachment_id: 'a' }]);
  assert.equal(page.items[0].attachments.length, 3);
});

test('file tags win over post tags and filename hints unless the hub provided music metadata', async t => {
  const item = { ...mix, tags: [{ name: 'bpm:88' }, { name: 'key:Fm' }], attachments: [
    { ...mix.attachments[0], tags: [{ name: '108bpm' }, { name: 'key-D' }] },
    { ...mix.attachments[1], metadata: { BPM: 96, 'initial key': 'C major' } },
    file('g', 'audio', 'bounce_120_Am.mp3')
  ] };
  mockHub(t, ({ endpoint }) => endpoint === 'items' ? Response.json([item]) : undefined);
  const page = await read({ ...request('audio'), sort: 'bpm_desc' });
  assert.deepEqual(page.rows, [
    { attachment_id: 'a', bpm: 108, key: 'D' },
    { attachment_id: 'b', bpm: 96, key: 'C' },
    { attachment_id: 'g', bpm: 88, key: 'Fm' }
  ]);
});

test('401, 403, server errors and offline reads stay visible and never trigger an items scan', async t => {
  let status;
  const calls = mockHub(t, () => {
    if (!status) throw new TypeError('offline');
    return Response.json({ error: 'failed' }, { status });
  });
  for (status of [401, 403, 500, 503, 0]) {
    await assert.rejects(read(request('audio')), err => status ? err instanceof HttpError && err.status === status : err.message === 'offline');
  }
  assert.deepEqual(calls.map(c => c.endpoint), Array(5).fill('audio'));
});

test('a failed fallback can be retried and the next library revision rechecks the indexed endpoint', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  let transient = true, upgraded = false;
  const calls = mockHub(t, ({ endpoint }) => {
    if (upgraded) return Response.json({ rows: [{ attachment_id: 'b' }], items: [mix], total_count: 1, has_more: false });
    if (endpoint === 'items') return transient ? Response.json({}, { status: 503 }) : Response.json([mix]);
  });
  const pager = createLibraryPager(fetchLibraryPage, () => {});
  const query = request('audio');
  t.after(pager.open(query));
  t.mock.timers.tick(100);
  await setImmediate();
  assert.equal(get(pager).error, true);
  transient = false;
  await pager.retry();
  assert.equal(get(pager).error, false);
  assert.equal(get(pager).page.total_count, 2);
  upgraded = true;
  t.after(pager.open({ ...query, scope: { ...query.scope, revision: 2 } }));
  t.mock.timers.tick(100);
  await setImmediate();
  assert.equal(get(pager).page.total_count, 1);
  assert.equal(calls.at(-1).endpoint, 'audio');
});

test('abort and non-advancing item cursors stop legacy reads without caching partial results', async t => {
  const controller = new AbortController(), query = request('audio');
  let abort = true;
  const calls = mockHub(t, ({ endpoint, signal }) => {
    if (endpoint !== 'items') return;
    if (abort) {
      assert.equal(signal, controller.signal);
      controller.abort();
    }
    if (calls.length > 8) throw new Error('loop');
    return Response.json({ items: [mix], has_older: true });
  });
  await assert.rejects(read(query, 0, 100, controller.signal), { name: 'AbortError' });
  abort = false;
  await assert.rejects(read(query), /cursor/i);
  assert.equal(calls.filter(c => c.endpoint === 'items').length, 3);
});

test('unresolved indexed row IDs cannot crash the audio or file views', () => {
  const page = { items: [mix], rows: [{ attachment_id: 'missing' }, { attachment_id: 'a' }] };
  assert.deepEqual(audioRows(page).map(r => r.file.id), ['a']);
  assert.deepEqual(fileRows(page).map(r => r.file.id), ['a']);
});
