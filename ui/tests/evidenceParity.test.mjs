import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { resolve } from 'node:path';
import { articleRepresentation } from '../src/lib/article.ts';
import {
  evidenceFieldVersion,
  hasNestedQuickFindPanel,
  highlightPassageChecked,
  isAggregatePostMatch,
  localAudioSeekTarget,
  matchingAttachments,
  resolveQuickFindEvidence,
  verifyPassageInText,
  verifyQuickFindTarget,
  youtubeAt
} from '../src/lib/quickFind.ts';
import { allQuoteOffsets, quoteOffsets, renderedText } from '../src/lib/quoteRange.ts';

const nativeHooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub = 'export const getEffectiveHubUrl = () => "", isLoopbackHub = () => false, getAuthToken = () => null, ' +
        'getStoredLibraryId = () => globalThis.localStorage?.getItem("wzyrm_library_id") ?? null, ' +
        'fileLink = f => f.content_url, getDownloadUrl = null, resolveAssetUrl = url => url, recordFiles = () => {}';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const { listenQuickFindResults, openQuickFindResult } = await import('../src/lib/native.ts');
nativeHooks.deregister();

test('#256 preview, snippet, drag, history and Enter bind to one verified child (exact filename beats stale sibling OCR)', () => {
  const item = {
    id: 'post-256',
    seq: 12,
    updated_at: '2026-12-23T10:00:00Z',
    body: 'Release assets',
    attachments: [
      { id: 'att-A', kind: 'image', filename: 'scan.png', extracted_text: 'Review atlas.png before launch.' },
      { id: 'att-B', kind: 'image', filename: 'atlas.png', extracted_text: 'Grid specimen' }
    ],
    // Even if a stale cache or older hub attributed OCR on A, Quick Find must never pair B with A's match_context.
    match_context: {
      source: 'ocr',
      label: 'Text in image',
      snippet: 'Review atlas.png before launch.',
      highlights: [{ start: 7, end: 16 }],
      attachment_id: 'att-A'
    }
  };

  for (const query of ['atlas.png', '"atlas.png"']) {
    const resolved = resolveQuickFindEvidence(item, query);
    assert.equal(resolved.attachment?.id, 'att-B');
    assert.equal(resolved.match?.attachment_id, 'att-B');
    assert.equal(resolved.match?.source, 'filename');
    assert.equal(resolved.match?.snippet, 'atlas.png');
    assert.equal(resolved.target.attachment_id, 'att-B');
    assert.equal(resolved.target.child_id, 'att-B');
    assert.ok(resolved.target.version);
    assert.equal(verifyQuickFindTarget(item, resolved.target, resolved.match), true);
  }

  // Explicit filmstrip override to sibling B clears sibling A's OCR snippet and match_context.
  const overridden = resolveQuickFindEvidence(item, 'review', 'att-B');
  assert.equal(overridden.attachment?.id, 'att-B');
  assert.equal(overridden.match, undefined);
  assert.equal(overridden.target.attachment_id, 'att-B');
  assert.equal(verifyQuickFindTarget(item, overridden.target, overridden.match), true);

  // If the target child mutates or disappears after refetch, verification fails closed.
  const renamed = {
    ...item,
    attachments: [item.attachments[0], { ...item.attachments[1], filename: 'renamed.png' }]
  };
  const resolvedB = resolveQuickFindEvidence(item, 'atlas.png');
  assert.equal(verifyQuickFindTarget(renamed, resolvedB.target, resolvedB.match), false);
  assert.equal(verifyQuickFindTarget({ ...item, attachments: [item.attachments[0]] }, resolvedB.target, resolvedB.match), false);
});

test('a matching note and the file selected for Inspector are validated independently', () => {
  const note = { id: 'saved', body: 'Field recording', attachments: [
    { id: 'one', filename: 'morning.wav' }, { id: 'two', filename: 'dusk.wav' }
  ], match_context: { source: 'body', label: 'Note', snippet: 'Field recording', highlights: [{ start: 0, end: 5 }] } };
  const { target, match } = resolveQuickFindEvidence(note, 'Field', 'two');
  assert.equal(match.source, 'body');
  assert.equal(match.attachment_id, undefined);
  assert.equal(target.attachment_id, 'two');
  assert.equal(verifyQuickFindTarget(note, target, match), true);
  assert.equal(verifyQuickFindTarget({ ...note, body: 'Another take' }, target, match), false);
  assert.equal(verifyQuickFindTarget({ ...note, attachments: [note.attachments[0]] }, target, match), false);
});

test('rendered note highlights require a unique match for the formatted line', () => {
  const match = { source: 'body', snippet: '> Keep *room tone* here', highlights: [{ start: 8, end: 17 }] };
  const text = 'Keep room tone here';
  const result = verifyPassageInText(text, match);
  assert.equal(result.status, 'verified');
  assert.equal(text.slice(result.ranges[0].start, result.ranges[0].end), 'room tone');
  assert.equal(verifyPassageInText('Just room tone', match).status, 'missing');
  assert.equal(verifyPassageInText(text + '\n' + text, match).status, 'ambiguous');
  assert.equal(verifyPassageInText(text, { ...match, source: 'article' }).status, 'missing');
});

test('#256 whole-post aggregate hits stay post-level with zero fake child attribution', () => {
  const item = {
    id: 'post-agg',
    seq: 4,
    updated_at: '2026-12-23T10:00:00Z',
    body: 'Pedalboard shots',
    attachments: [
      { id: 'att-1', kind: 'image', filename: 'a.png', extracted_text: 'delay gate' },
      { id: 'att-2', kind: 'image', filename: 'b.png', extracted_text: 'delay gate' }
    ],
    match_context: {
      source: 'body',
      label: 'Matched across post',
      snippet: '',
      highlights: []
    }
  };
  assert.equal(isAggregatePostMatch(item.match_context), true);
  assert.deepEqual(matchingAttachments(item, '"gate delay"'), []);
  const resolved = resolveQuickFindEvidence(item, '"gate delay"');
  assert.equal(resolved.aggregate, true);
  assert.equal(resolved.attachment, undefined);
  assert.equal(resolved.match?.attachment_id, undefined);
  assert.equal(resolved.match?.label, 'Matched across post');
  assert.equal(resolved.target.attachment_id, undefined);
});

test('#223 article match keeps Quick Find focused on the link even with sibling PDFs unless file-filtered', () => {
  const item = {
    id: 'post-223',
    seq: 9,
    updated_at: '2026-12-23T10:00:00Z',
    body: 'Policy bundle https://policy.example/spec',
    links: [{
      id: 'link-1',
      url: 'https://policy.example/spec',
      domain: 'policy.example',
      title: 'Retention overview',
      article_text: 'Section 4 defines retention limits for archived builds.'
    }],
    attachments: [
      { id: 'pdf-1', kind: 'document', filename: 'correction-14d.pdf', extracted_text: '14-day retention addendum' },
      { id: 'pdf-2', kind: 'document', filename: 'manual-90d.pdf', extracted_text: '90-day retention baseline' }
    ],
    match_context: {
      source: 'article',
      label: 'Article',
      snippet: 'Section 4 defines retention limits for archived builds.',
      highlights: [{ start: 18, end: 27 }],
      link_id: 'link-1'
    }
  };

  assert.deepEqual(matchingAttachments(item, 'retention'), []);
  const articleHit = resolveQuickFindEvidence(item, 'retention');
  assert.equal(articleHit.attachment, undefined);
  assert.equal(articleHit.link?.id, 'link-1');
  assert.equal(articleHit.match?.source, 'article');
  assert.equal(articleHit.match?.link_id, 'link-1');
  assert.equal(articleHit.target.link_id, 'link-1');
  assert.equal(verifyQuickFindTarget(item, articleHit.target, articleHit.match), true);

  // Changing archived article text invalidates the version witness after refetch.
  const edited = { ...item, links: [{ ...item.links[0], article_text: 'Completely rewritten text.' }] };
  assert.equal(verifyQuickFindTarget(edited, articleHit.target, articleHit.match), false);

  // Explicit document/extension filter still surfaces the PDFs without borrowing the article match_context.
  assert.deepEqual(matchingAttachments(item, 'type:document retention').map(a => a.id), ['pdf-1', 'pdf-2']);
  const pdfHit = resolveQuickFindEvidence(item, 'ext:pdf retention');
  assert.equal(pdfHit.attachment?.id, 'pdf-1');
  assert.equal(pdfHit.match, undefined);
});

test('#239/#253/#254 truncated Markdown suppresses stray fallback highlights and exposes saved plain text + honest Copy labels', () => {
  const draftParagraphs = [
    'Draft note regarding approval workflows for internal releases.',
    'Another section covering hardware testing and audio routing.',
    'Summary of equipment allocated to external labs in Q4.'
  ].join('\n\n');
  const qualification = 'Final policy grants approval only to testing labs under section 9.';
  const link = {
    id: 'link-253',
    url: 'https://policy.example/release',
    domain: 'policy.example',
    title: 'Release Policy',
    article_markdown: draftParagraphs,
    article_text: draftParagraphs + '\n\n' + qualification
  };
  const match = {
    source: 'article',
    label: 'Article',
    snippet: '…grants approval only to testing labs under section 9.',
    highlights: [
      { start: 8, end: 16 }, // approval
      { start: 33, end: 37 } // labs
    ],
    link_id: 'link-253'
  };

  // Truncated Markdown contains "approval" at offset 21 and "labs" much later, but lacks the matched passage.
  assert.deepEqual(verifyPassageInText(draftParagraphs, match), { status: 'missing' });

  // Saved plain text verifies uniquely at the exact qualification clause.
  const savedCheck = verifyPassageInText(link.article_text, match);
  assert.equal(savedCheck.status, 'verified');
  assert.equal(link.article_text.slice(savedCheck.ranges[0].start, savedCheck.ranges[0].end), 'approval');
  assert.equal(link.article_text.slice(savedCheck.ranges[1].start, savedCheck.ranges[1].end), 'labs');
  assert.ok(savedCheck.excerpt.start >= draftParagraphs.length);

  // Ambiguous repeated identical passage suppresses highlighting rather than picking an arbitrary occurrence.
  const duplicated = `${qualification}\n\n${qualification}`;
  assert.deepEqual(verifyPassageInText(duplicated, match), { status: 'ambiguous' });

  // Representation helper names exactly what Copy puts on the clipboard.
  const mdRep = articleRepresentation(link, false);
  assert.equal(mdRep.kind, 'markdown');
  assert.equal(mdRep.copyLabel, 'Copy Markdown');
  assert.equal(mdRep.canToggleSavedText, true);
  assert.equal(mdRep.copyText.includes('only to testing labs'), false);

  const savedRep = articleRepresentation(link, true);
  assert.equal(savedRep.kind, 'saved_text');
  assert.equal(savedRep.copyLabel, 'Copy Saved Text');
  assert.equal(savedRep.copyText.includes('approval only to testing labs'), true);

  const plainOnlyRep = articleRepresentation({ ...link, article_markdown: '' }, false);
  assert.equal(plainOnlyRep.kind, 'saved_text');
  assert.equal(plainOnlyRep.copyLabel, 'Copy Saved Text');
  assert.equal(plainOnlyRep.canToggleSavedText, false);
});

test('#282 quote matcher preserves word boundaries across spaces/newlines and block boundaries in DOM text', () => {
  const both = 'The files are nowhere. The files are now here.';
  const onlyNowhere = 'The files are nowhere.';
  const match = {
    source: 'article',
    label: 'Article',
    snippet: 'The files are now here.',
    highlights: [
      { start: 14, end: 17 },
      { start: 18, end: 22 }
    ]
  };

  assert.deepEqual(quoteOffsets(both, 'The files are now here.'), { start: 23, end: 46 });
  assert.equal(quoteOffsets(onlyNowhere, 'The files are now here.'), null);
  assert.equal(quoteOffsets(onlyNowhere, 'now here'), null);
  assert.equal(quoteOffsets(onlyNowhere, 'now\nhere'), null);
  assert.equal(quoteOffsets('The snow heresy.', 'now here', 0, { wordBoundary: true }), null);
  assert.deepEqual(allQuoteOffsets(both, 'now here', { wordBoundary: true }), [{ start: 37, end: 45 }]);

  const checkedBoth = verifyPassageInText(both, match);
  assert.equal(checkedBoth.status, 'verified');
  assert.equal(both.slice(checkedBoth.excerpt.start, checkedBoth.excerpt.end), 'The files are now here.');
  assert.deepEqual(verifyPassageInText(onlyNowhere, match), { status: 'missing' });

  // Stub DOM TreeWalker to verify block-boundary preservation for <p>hello</p><p>world</p> vs inline <span>now</span><span>here</span>.
  const prevDoc = globalThis.document;
  const prevNodeFilter = globalThis.NodeFilter;
  const prevRange = globalThis.Range;
  try {
    globalThis.NodeFilter = { SHOW_ELEMENT: 1, SHOW_TEXT: 4 };
    globalThis.Range = class StubRange {
      setStart(node, offset) { this.startContainer = node; this.startOffset = offset; }
      setEnd(node, offset) { this.endContainer = node; this.endOffset = offset; }
    };
    const mkBlock = () => ({ closest() { return this; } });
    const p1 = mkBlock();
    const p2 = mkBlock();
    const root = { contains: (el) => el === p1 || el === p2 };

    const makeText = (data, block) => ({
      nodeType: 3,
      data,
      length: data.length,
      parentElement: { closest: (sel) => sel === '[data-search-ignore]' ? null : block }
    });

    const nodesCrossBlock = [makeText('hello', p1), makeText('world', p2)];
    globalThis.document = {
      createTreeWalker() {
        let i = 0;
        return { nextNode: () => nodesCrossBlock[i++] ?? null };
      }
    };
    const cross = renderedText(root);
    assert.equal(cross.text, 'hello\nworld');
    const crossOffsets = quoteOffsets(cross.text, 'hello\n\nworld');
    assert.deepEqual(crossOffsets, { start: 0, end: 11 });
    const domRange = cross.range(crossOffsets.start, crossOffsets.end);
    assert.equal(domRange.startContainer, nodesCrossBlock[0]);
    assert.equal(domRange.endContainer, nodesCrossBlock[1]);
    assert.equal(domRange.endOffset, 5);

    const nodesInline = [makeText('now', p1), makeText('here', p1)];
    globalThis.document = {
      createTreeWalker() {
        let i = 0;
        return { nextNode: () => nodesInline[i++] ?? null };
      }
    };
    const inline = renderedText(root);
    assert.equal(inline.text, 'nowhere');
    assert.equal(quoteOffsets(inline.text, 'now here'), null);

    // highlightPassageChecked returns missing without throwing or creating stray ranges when absent.
    const checkedMissing = highlightPassageChecked(root, {
      source: 'article',
      label: 'Article',
      snippet: 'now here',
      highlights: [{ start: 0, end: 3 }, { start: 4, end: 8 }]
    }, undefined, 'search-match');
    assert.deepEqual(checkedMissing, { status: 'missing' });
  } finally {
    if (prevDoc === undefined) delete globalThis.document; else globalThis.document = prevDoc;
    if (prevNodeFilter === undefined) delete globalThis.NodeFilter; else globalThis.NodeFilter = prevNodeFilter;
    if (prevRange === undefined) delete globalThis.Range; else globalThis.Range = prevRange;
  }
});

test('#212/#224 local audio memo never redirects to sibling YouTube URL and resolves local seek seconds', () => {
  const item = {
    id: 'post-audio',
    links: [{ id: 'yt-1', url: 'https://www.youtube.com/watch?v=ref123', domain: 'youtube.com' }],
    attachments: [
      { id: 'memo-1', kind: 'audio', filename: 'memo.m4a', duration_ms: 240000, extracted_text: 'bridge threshold' },
      { id: 'srt-1', kind: 'file', filename: 'captions.srt', extracted_text: 'external cue' }
    ]
  };
  const memoMatch = {
    source: 'transcript',
    label: 'Transcript · 2:01',
    snippet: 'bridge threshold',
    highlights: [{ start: 0, end: 6 }],
    attachment_id: 'memo-1',
    link_id: 'yt-1', // even if stale LinkID were present, youtubeAt refuses local audio without YouTube provenance
    timestamp_ms: 121789
  };
  assert.equal(youtubeAt(item, memoMatch), undefined);
  assert.deepEqual(localAudioSeekTarget(item, memoMatch), { attachment: item.attachments[0], seconds: 121.789 });

  // Out-of-range timestamp still selects the local audio attachment without issuing an invalid seek.
  assert.deepEqual(
    localAudioSeekTarget(item, { ...memoMatch, timestamp_ms: 999999 }),
    { attachment: item.attachments[0] }
  );

  // Caption-only subtitle file linked to YouTube still resolves its timestamp URL.
  assert.equal(
    youtubeAt(item, { source: 'transcript', attachment_id: 'srt-1', link_id: 'yt-1', timestamp_ms: 52100 }),
    'https://www.youtube.com/watch?v=ref123&t=52'
  );
});

test('#257 nested Quick Find panels claim capture-phase keyboard control without blocking on background dialogs', () => {
  const root = {
    contains: (el) => el === nestedInside,
    compareDocumentPosition: (el) => el === siblingAfter ? 4 : 2
  };
  const nestedInside = { closest: () => nestedInside };
  const siblingAfter = { closest: () => siblingAfter };
  const backgroundBefore = { closest: () => backgroundBefore };

  const makeDoc = (dialogs = [], special = null) => ({
    querySelector: () => special,
    querySelectorAll: () => dialogs
  });

  // Background dialog preceding Quick Find in DOM order must NOT block Quick Find keys.
  assert.equal(hasNestedQuickFindPanel(root, null, { doc: makeDoc([backgroundBefore, root]) }), false);

  // Nested dialog inside Quick Find, sibling overlay after Quick Find, or [data-qf-nested-panel] MUST yield.
  assert.equal(hasNestedQuickFindPanel(root, null, { doc: makeDoc([root, nestedInside]) }), true);
  assert.equal(hasNestedQuickFindPanel(root, null, { doc: makeDoc([root, siblingAfter]) }), true);
  assert.equal(hasNestedQuickFindPanel(root, null, { doc: makeDoc([root], { id: 'nested' }) }), true);
  assert.equal(hasNestedQuickFindPanel(root, null, { aroundAnchor: { id: 'a' }, doc: makeDoc([root]) }), true);
  assert.equal(hasNestedQuickFindPanel(root, null, { sharing: true, doc: makeDoc([root]) }), true);
});

test('#129/#280 floating Quick Find correlation never pairs stale match B onto later result A after failed command', async () => {
  const prevWindow = globalThis.window;
  const prevStorage = globalThis.localStorage;
  const storage = new Map([['wzyrm_library_id', 'lib-1']]);
  const listeners = new Map();
  let failCommand = false;
  let dropMatchEvent = false;
  try {
    globalThis.localStorage = {
      getItem: (k) => storage.get(k) ?? null,
      setItem: (k, v) => storage.set(k, v),
      removeItem: (k) => storage.delete(k)
    };
    globalThis.window = {
      __TAURI__: {
        event: {
          listen: async (name, cb) => {
            listeners.set(name, cb);
            return () => listeners.delete(name);
          },
          emitTo: async (_target, name, payload) => {
            if (dropMatchEvent && name === 'wzyrm://quick-find-match') return;
            listeners.get(name)?.({ payload });
          }
        },
        core: {
          invoke: async (cmd, args) => {
            if (cmd !== 'open_quick_find_result') return;
            if (failCommand) throw new Error('main window busy');
            listeners.get('wzyrm://quick-find-result')?.({ payload: args.result });
          }
        }
      }
    };

    const received = [];
    const stop = await listenQuickFindResults((result, match, meta) => {
      received.push({ result, match, meta });
    });

    const matchB = {
      source: 'ocr',
      label: 'Text in image',
      snippet: 'from B',
      highlights: [{ start: 0, end: 6 }],
      attachment_id: 'att-B',
      field: 'ocr',
      version: evidenceFieldVersion({ id: 'post-1', attachments: [{ id: 'att-B', extracted_text: 'from B' }] }, { source: 'ocr', attachment_id: 'att-B' })
    };
    const matchA = {
      source: 'ocr',
      label: 'Text in image',
      snippet: 'from A',
      highlights: [{ start: 0, end: 6 }],
      attachment_id: 'att-A',
      field: 'ocr',
      version: evidenceFieldVersion({ id: 'post-1', attachments: [{ id: 'att-A', extracted_text: 'from A' }] }, { source: 'ocr', attachment_id: 'att-A' })
    };

    // 1. B's match event arrives, then open_quick_find_result fails.
    failCommand = true;
    await assert.rejects(() => openQuickFindResult({ kind: 'item', id: 'post-1' }, matchB));
    assert.equal(received.length, 0);

    // 2. A's match event is lost, then A's command arrives for the SAME post-1.
    failCommand = false;
    dropMatchEvent = true;
    await openQuickFindResult({ kind: 'item', id: 'post-1' }, matchA);
    assert.equal(received.length, 1);
    assert.equal(received[0].match, undefined);
    assert.equal(received[0].meta.correlationFailed, true);

    // 3. Normal correlated dispatch succeeds with exact target & version intact.
    dropMatchEvent = false;
    await openQuickFindResult({ kind: 'item', id: 'post-1' }, matchA);
    assert.equal(received.length, 2);
    assert.equal(received[1].meta.correlationFailed, false);
    assert.equal(received[1].match?.attachment_id, 'att-A');
    assert.equal(received[1].meta.target?.version, matchA.version);

    stop();
  } finally {
    if (prevWindow === undefined) delete globalThis.window; else globalThis.window = prevWindow;
    if (prevStorage === undefined) delete globalThis.localStorage; else globalThis.localStorage = prevStorage;
  }
});

test('#123 Lightbox crop attachment omits source spread/stem and #137 dead searchItems is removed from api.ts', () => {
  const lightbox = readFileSync(resolve(import.meta.dirname, '../src/components/Lightbox.svelte'), 'utf8');
  const cropBlock = lightbox.slice(lightbox.indexOf('capturePng(image, piece.crop)'), lightbox.indexOf('forgetGeneratedFile(file)'));
  assert.ok(cropBlock.length > 0);
  assert.equal(cropBlock.includes('...source'), false, 'crop attachment must not spread source metadata/blob_hash/linked_path');
  assert.equal(cropBlock.includes('pieceFilename(source'), false, 'dragged crop must not leak source filename stem');

  const api = readFileSync(resolve(import.meta.dirname, '../src/lib/api.ts'), 'utf8');
  assert.equal(/\bfunction\s+searchItems\b/.test(api), false, 'dead searchItems helper should be removed from ui/src/lib/api.ts');
});
