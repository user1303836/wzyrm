import { test } from 'node:test';
import assert from 'node:assert/strict';
import { highlightTitleParts, itemTitle, matchParts, matchingAttachments, queryOwnsKey, quickFindJump, quickFindResults, rememberUse, resolveQuickFindEvidence, resultSwatches, searchTerms, splitByDevice, usedTargets, youtubeAt } from '../src/lib/quickFind.ts';
import { legacyLibrary } from '../src/lib/legacyLibrary.ts';
import { mergeUsage } from '../src/lib/exploreMemory.ts';
import { blockMatches } from '../src/lib/arena.ts';
import { hasTag } from '../src/lib/tags.ts';
import { altArrowStep } from '../src/lib/hotkeys.ts';

test('Quick Find never changes the preview or removes filters on text navigation commands', () => {
  for (const [key, step] of [['ArrowLeft', -1], ['ArrowRight', 1]]) {
    const event = { key, altKey: true, target: { tagName: 'INPUT' } };
    assert.equal(altArrowStep(event, 'horizontal'), null);
    assert.equal(altArrowStep({ ...event, target: { tagName: 'BUTTON' } }, 'horizontal'), step);
  }
  for (const key of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End', 'Backspace', 'Delete']) {
    for (const modifier of ['altKey', 'metaKey', 'ctrlKey', 'shiftKey']) {
      assert.ok(queryOwnsKey({ key, [modifier]: true }, false));
    }
  }
  for (const key of ['ArrowUp', 'ArrowDown', 'Backspace', 'Enter']) {
    assert.ok(!queryOwnsKey({ key }, true));
  }
});

test('Control+D/J edit on macOS while Command and Windows Control still run Quick Find actions', () => {
  for (const key of ['d', 'j', 'f', 'k']) {
    assert.ok(queryOwnsKey({ key, ctrlKey: true }, true));
    assert.ok(!queryOwnsKey({ key, ctrlKey: true }, false));
    assert.ok(!queryOwnsKey({ key, metaKey: true }, true));
  }
});

test('Show more uses the next offset, keeps the original selection and stops at 60 distinct results', async () => {
  const items = Array.from({ length: 60 }, (_, i) => ({ id: 'post-' + i }));
  const calls = [];
  const read = async (offset, limit) => {
    calls.push([offset, limit]);
    return { results: items.slice(offset, offset + limit), total_count: items.length, has_older: offset + limit < items.length };
  };
  const { signal } = new AbortController();
  const first = await quickFindResults(read, signal, 40);
  assert.deepEqual([first.results.length, first.total, first.more], [40, 60, true]);
  const next = await quickFindResults(read, signal, 80, first.results, first.total);
  assert.deepEqual(calls, [[0, 40], [40, 40]]);
  assert.equal(next.results[39], first.results[39]);
  assert.deepEqual(next.results, items);
  assert.equal(next.more, false);
  assert.equal(first.results.length, 40);
});

test('Quick Find restores long searches in bounded pages and preserves visual hits from the same post', async () => {
  const items = Array.from({ length: 241 }, (_, i) => ({ id: 'album', similarity: { attachment_id: 'image-' + i } }));
  const calls = [];
  const restored = await quickFindResults(async (offset, limit) => {
    calls.push([offset, limit]);
    return { results: items.slice(offset, offset + limit), total_count: 241, has_more: offset + limit < 241 };
  }, new AbortController().signal, 240);
  assert.deepEqual(calls, [[0, 200], [200, 40]]);
  assert.deepEqual(restored.results, items.slice(0, 240));
  assert.equal(restored.more, true);
});

test('Quick Find repairs a shifted page boundary and discards aborted results', async () => {
  const a = { id: 'a' }, b = { id: 'b' }, c = { id: 'c' };
  const controller = new AbortController();
  const read = async offset => ({ results: [c, a, b].slice(offset), total_count: 3, has_more: false });
  const next = await quickFindResults(read, controller.signal, 3, [a, b], 3);
  assert.deepEqual(next.results, [c, a, b]);
  controller.abort();
  await assert.rejects(quickFindResults(read, controller.signal, 40), { name: 'AbortError' });
});

const item = { attachments: [
  { id: 'a', kind: 'image', filename: 'cover.png' },
  { id: 'b', kind: 'audio', filename: 'Bass Loop.wav' },
  { id: 'c', kind: 'image', filename: 'final-study.jpg', extracted_text: 'Marble room' }
] };

test('targets filenames, extension, OCR, kind aliases and quoted matches independently of attachment order', () => {
  for (const [query, expected] of [
    ['loop', ['b']], ['"Bass Loop" in:#ideas', ['b']], ['type:music', ['b']], ['type:media', ['a', 'c']],
    ['ext:.jpg', ['c']], ['extension:wav', ['b']], ['has:photo marble', ['c']],
    ['"final study"', ['c']], ['type:image ext:png', ['a']], ['#work pinned:true', ['a', 'b', 'c']], ['', ['a', 'b', 'c']]
  ]) assert.deepEqual(matchingAttachments(item, query).map((file) => file.id), expected, query);
  assert.deepEqual(searchTerms('in:#audio tag:mix "bass loop" #work drum'), ['bass loop', 'drum']);
  assert.deepEqual(matchingAttachments({}, 'anything'), []);
});

test('explicit file filters constrain Quick Find actions even when a sibling provided the text hit', () => {
  const mixed = { ...item, match_context: { source: 'filename', attachment_id: 'b' } };
  for (const [query, ids] of [
    ['type:image loop', ['a', 'c']], ['ext:jpg loop', ['c']], ['type:image "Bass Loop.wav"', ['a', 'c']],
    ['type:audio cover.png', ['b']], ['type:media ext:png loop', ['a']]
  ]) assert.deepEqual(matchingAttachments(mixed, query).map(f => f.id), ids, query);
});

test('an exact third filename wins over partial sibling matches and stale search evidence', () => {
  const post = { match_context: { source: 'filename', attachment_id: 'a' }, attachments: [
    { id: 'a', filename: 'old-final-study.jpg' }, { id: 'b', filename: 'final-study.jpg.png' }, item.attachments[2]
  ] };
  for (const q of ['final-study.jpg', '"FINAL-STUDY.JPG"', 'in:#general final-study.jpg']) {
    assert.deepEqual(matchingAttachments(post, q).map(f => f.id), ['c']);
  }
});

test('from other devices is case-insensitive, preserves recency and never duplicates results', () => {
  const items = [' Phone ', 'MAC', 'mac', 'phone', undefined, '', 'laptop', 's25', 's25'].map((source_device, id) => ({ source_device, id }));
  const { other, recent } = splitByDevice(items, ' mac ');
  assert.deepEqual(other.map((it) => it.id), [0, 3, 6, 7]);
  assert.deepEqual(recent.map((it) => it.id), [1, 2, 4, 5, 8]);
});

test('search evidence and matching file ids take precedence over filenames', () => {
  const match = { source: 'ocr', attachment_id: 'c' };
  const textHit = { ...item, match_context: match };
  assert.equal(matchingAttachments(textHit, 'cover')[0].id, 'c');
  assert.deepEqual(matchingAttachments({ ...textHit, matched_attachment_ids: ['a'] }, 'color:blue').map(f => f.id), ['a']);
  assert.equal(matchingAttachments({ ...item, similarity: { attachment_id: 'c' } }, '')[0].id, 'c');
  assert.deepEqual(searchTerms('device:"Studio Mac" orient:portrait color:#f00 "deep field"'), ['deep field']);
  assert.equal(itemTitle({ ...item, links: [{ id: 'a', title: 'First' }, { id: 'b', title: 'Second' }], match_context: { link_id: 'b' } }), 'Second');
  assert.equal(itemTitle({ body: 'Mixing notes\nA lengthy session diary' }), 'Mixing notes');
});

test('swatches rank frequent colors and ignore duplicates, invalid colors and non-images', () => {
  const photo = (id, ...dominant_colors) => ({ id, kind: 'image', metadata: { dominant_colors } });
  const a = photo('a', '#FF0000', '#f8040a', 'url(foo)');
  assert.deepEqual(resultSwatches([a, a, photo('b', '#4444cc', '#ff0000'), photo('c', '#4444CC'),
    { ...photo('d', '#eeeeee'), kind: 'video' }]), ['#4444cc', '#ff0000']);
});

test('Unicode highlight offsets produce plain text and exact marked terms', () => {
  assert.deepEqual(matchParts({ snippet: '🎧 <mix> & bass', highlights: [{ start: 3, end: 6 }, { start: 10, end: 14 }] }),
    ['🎧 <', 'mix', '> & ', 'bass', '']);
});

test('timed YouTube navigation preserves parameters, handles zero and rejects lookalike domains', () => {
  const item = { links: [{ id: 'x', url: 'https://www.youtube.com/watch?v=id&t=5', canonical_url: 'https://youtube.com.fake/watch?v=id' }] };
  const match = { source: 'transcript', link_id: 'x', timestamp_ms: 872999 };
  assert.equal(youtubeAt(item, match), 'https://www.youtube.com/watch?v=id&t=872');
  assert.equal(youtubeAt(item, { ...match, timestamp_ms: 0 }), 'https://www.youtube.com/watch?v=id&t=0');
  assert.equal(youtubeAt(item, { ...match, timestamp_ms: undefined }), undefined);
  assert.equal(youtubeAt({ links: [{ id: 'x', url: 'https://notyoutube.com/watch?v=id' }] }, match), undefined);
});

test('usage history stores only identifiers, is bounded, deduplicated, and scoped per library', () => {
  const values = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true, value: { getItem: (key) => values.get(key), setItem: (key, value) => values.set(key, value) }
  });
  try {
    rememberUse(null, 'unknown');
    assert.equal(values.size, 0);
    for (let i = 0; i < 12; i++) rememberUse('A', String(i));
    rememberUse('A', '9', 'b');
    rememberUse('B', '9', 'a');
    assert.equal(usedTargets('A').length, 8);
    assert.deepEqual(usedTargets('A')[0], { id: '9', attachmentId: 'b' });
    assert.deepEqual(usedTargets('B'), [{ id: '9', attachmentId: 'a' }]);
    assert.equal(usedTargets('A').filter((entry) => entry.id === '9').length, 1);
    for (const key of values.keys()) values.set(key, '{invalid');
    assert.deepEqual(usedTargets('A'), []);
  } finally {
    delete globalThis.localStorage;
  }
});

test('file tag matches keep the entire subset in Quick Find, including cached results', () => {
  const post = { tags: [{ name: 'album' }], attachments: item.attachments.map(file => ({
    ...file, tags: file.id === 'a' ? [{ name: 'other' }] : [{ name: 'Pick' }]
  })) };
  const files = (target, query) => matchingAttachments(target, query).map(file => file.id);
  assert.deepEqual(files(post, '#pick'), ['b', 'c']);
  assert.deepEqual(files(post, 'tag:pick #Album'), ['b', 'c']);
  assert.deepEqual(files(post, '#pick #other'), []);
  assert.deepEqual(files(post, '#pick type:image'), ['c']);
  assert.deepEqual(files(post, '#pick type:video'), []);
  assert.deepEqual(files(post, '#pick type:image ext:wav'), []);
  assert.deepEqual(files(post, '#other ext:jpg'), []);
  assert.deepEqual(files(post, '#album'), ['a', 'b', 'c']);
  assert.deepEqual(files(post, 'pick'), ['b', 'c']);
  const hit = { ...post, matched_attachment_ids: ['b', 'c'], match_context: { source: 'tag', attachment_id: 'b' } };
  assert.deepEqual(files(hit, '#pick'), ['b', 'c']);
  assert.deepEqual(files({ ...hit, matched_attachment_ids: ['c'] }, '#pick'), ['c']);
  assert.deepEqual(files({ ...hit, match_context: { source: 'ocr', attachment_id: 'c' } }, '#pick marble'), ['c']);
});

test('editing a filter cancels a queued Enter before search results arrive', () => {
  const jump = quickFindJump();
  jump.queue();
  jump.cancel();
  assert.equal(jump.take(), false);
  jump.queue();
  assert.equal(jump.take(), true);
  assert.equal(jump.take(), false);
});

test('editing the next query cancels a thread lookup that could focus the reply composer', () => {
  const jump = quickFindJump();
  const lookup = jump.start();
  jump.cancel();
  assert.equal(lookup.signal.aborted, true);
  const next = jump.start();
  const latest = jump.start();
  assert.equal(next.signal.aborted, true);
  assert.equal(latest.signal.aborted, false);
});

test('only plain Home and End transfer from the query to the open Actions menu', () => {
  for (const key of ['Home', 'End']) for (const mac of [true, false]) {
    assert.ok(queryOwnsKey({ key }, mac));
    assert.ok(!queryOwnsKey({ key }, mac, true));
    for (const modifier of ['shiftKey', 'metaKey', 'ctrlKey', 'altKey']) {
      assert.ok(queryOwnsKey({ key, [modifier]: true }, mac, true));
    }
  }
});

test('Quick Find client matching, title highlighting, and library filters handle NFC and NFD canonically across scripts', () => {
  const names = [
    { stem: 'がくせい', filename: 'がくせい-5.txt' },
    { stem: '바람', filename: '바람.txt' },
    { stem: 'κόσμος', filename: 'κόσμος.txt' },
    { stem: 'Йога', filename: 'Йога.txt' },
    { stem: 'Їжа', filename: 'Їжа.txt' },
    { stem: 'Café', filename: 'Café.txt' },
    { stem: 'biển', filename: 'biển.txt' },
    { stem: 'Ångström', filename: 'Ångström.txt' },
    { stem: 'mañana', filename: 'mañana.txt' },
    { stem: 'Français', filename: 'Français.txt' }
  ];

  for (const { stem, filename } of names) {
    const nfcName = filename.normalize('NFC');
    const nfdName = filename.normalize('NFD');
    const nfcStem = stem.normalize('NFC');
    const nfdStem = stem.normalize('NFD');
    assert.notEqual(nfcName, nfdName, `fixture ${filename} must differ between NFC and NFD`);

    for (const [savedName, queryFull, queryStem] of [
      [nfcName, nfdName, nfdStem],
      [nfdName, nfcName, nfcStem]
    ]) {
      const mixed = {
        id: 'post-1',
        created_at: '2026-01-01T00:00:00Z',
        channel_slug: 'general',
        body: '',
        attachments: [
          { id: 'distractor', kind: 'file', filename: 'notes.txt', created_at: '2026-01-01T00:00:00Z' },
          { id: 'target', kind: 'file', filename: savedName, created_at: '2026-01-01T00:00:00Z' }
        ]
      };

      assert.deepEqual(matchingAttachments(mixed, queryFull).map(f => f.id), ['target'], `${savedName} <- ${queryFull}`);
      assert.deepEqual(matchingAttachments(mixed, queryStem).map(f => f.id), ['target'], `${savedName} <- ${queryStem}`);

      const evidence = resolveQuickFindEvidence(mixed, queryFull);
      assert.equal(evidence.attachment?.id, 'target');
      assert.equal(evidence.attachment?.filename, savedName);
      assert.equal(evidence.match?.snippet, savedName);

      const parts = highlightTitleParts(savedName, searchTerms(queryStem));
      assert.equal(parts.join(''), savedName, 'highlighting must preserve exact original codepoints');
      assert.ok(parts.length >= 3 && parts[1].normalize('NFC').toLowerCase() === nfcStem.toLowerCase(),
        `expected highlight for ${savedName} with ${queryStem}, got ${JSON.stringify(parts)}`);

      const page = legacyLibrary([mixed], {
        lens: 'file',
        scope: { kind: 'all' },
        filename: queryStem,
        sort: 'date_desc'
      })(0, 20);
      assert.deepEqual(page.rows.map(r => r.attachment_id), ['target']);
      assert.equal(page.items[0].attachments[1].filename, savedName);

      assert.ok(blockMatches({ ...mixed, attachments: [mixed.attachments[1]] }, 'All', queryStem));
    }
  }

  // Japanese dakuten distractor vs canonically matched attachment
  const kanaPost = {
    attachments: [
      { id: 'plain', kind: 'file', filename: 'かくせい-5.txt' },
      { id: 'voiced', kind: 'file', filename: 'がくせい-5.txt'.normalize('NFD') }
    ]
  };
  assert.deepEqual(matchingAttachments(kanaPost, 'がくせい'.normalize('NFC')).map(f => f.id), ['voiced']);

  // Canonical tag & local usage matching across NFC/NFD
  const nfdTag = 'がくせい'.normalize('NFD');
  const nfcTag = 'がくせい'.normalize('NFC');
  assert.ok(hasTag([{ name: nfdTag }], nfcTag));
  assert.ok(hasTag([{ name: nfcTag }], nfdTag));
  const now = Date.parse('2026-01-02T00:00:00Z');
  const usageItem = {
    id: 'u1',
    created_at: '2026-01-01T00:00:00Z',
    body: '',
    tags: [{ name: nfdTag }],
    attachments: [{ id: 'a1', kind: 'file', filename: 'がくせい-5.txt'.normalize('NFD') }]
  };
  const merged = mergeUsage([], [{ id: 'u1', attachmentId: 'a1', lastUsed: { action: 'copy', used_at: '2026-01-02T00:00:00Z', source_device: 'Mac' } }], [usageItem], nfcTag, now);
  assert.equal(merged.length, 1);
  assert.equal(merged[0].attachments[0].filename, 'がくせい-5.txt'.normalize('NFD'));
});
