import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { test } from 'node:test';
import {
  articleContent,
  articleImageUrls,
  articleNeedsMediaHydration,
  articleOmissions,
  cleanExternalFigureUrl,
  formatOmissionReason,
  isInlineFigureUrl,
  mediaNeedsMat,
  resolveReaderMatchBanner,
  shouldShowAltAsCaption,
  summarizeArticleOmissions
} from '../src/lib/article.ts';
import { articleContentRevision, createArticleMediaController } from '../src/lib/articleMediaController.ts';
import { parseMarkdown } from '../src/lib/markdown.ts';
import { parseTeXToMathML } from '../src/lib/math.ts';
import { parseMermaid } from '../src/lib/mermaid.ts';
import { highlightPassageChecked, verifyPassageInText } from '../src/lib/quickFind.ts';

test('GFM tables parse alignment, escaped pipes, inline code pipes, and safe in-cell <br> breaks without leaking raw HTML', () => {
  const md = [
    '| System | Cost | Notes |',
    '| :--- | ---: | :---: |',
    '| **Mem0** | $5 | `a | b` and x\\|y<br>Line two |',
    '| Raw logs | $0 | ![icon](https://cdn.example/t.png)<br/>Second |'
  ].join('\n');

  const blocks = parseMarkdown(md, 'article');
  assert.equal(blocks.length, 1);
  assert.equal(blocks[0].kind, 'table');
  assert.deepEqual(blocks[0].align, ['left', 'right', 'center']);
  assert.equal(blocks[0].rows.length, 2);

  // Escaped pipe and backtick-wrapped pipe stay inside single cell; <br> becomes safe AST break.
  const notesCell = blocks[0].rows[0][2];
  assert.equal(notesCell.some((n) => n.kind === 'code' && n.value === 'a | b'), true);
  assert.equal(notesCell.some((n) => n.kind === 'text' && n.value.includes('x|y')), true);
  assert.equal(notesCell.some((n) => n.kind === 'break'), true);

  // Images inside table cells are discovered by articleImageUrls and text is preserved in plainText.
  assert.deepEqual(articleImageUrls(blocks), ['https://cdn.example/t.png']);
  const content = articleContent({ article_markdown: md });
  assert.match(content.text, /Mem0\t\$5\ta \| b and x\|y Line two/);

  // <br> outside tables stays literal text, never parsed as HTML.
  const prose = parseMarkdown('Hello<br>world', 'article');
  assert.deepEqual(prose[0].children, [{ kind: 'text', value: 'Hello<br>world' }]);
});

test('callouts, <details>/<summary>, definition lists, and footnotes parse cleanly in article mode without raw HTML', () => {
  const md = [
    '> [!WARNING] Latency caveat',
    '> Measured on cold cache[^1].',
    '',
    '> \\[!NOTE] Escaped lookalike stays a plain blockquote.',
    '',
    '<details>',
    '<summary>Cite this article</summary>',
    '',
    '```bibtex',
    '@article{demo, year = {2026}}',
    '```',
    '',
    '</details>',
    '',
    'Throughput',
    ': Sustained tokens per second.',
    '',
    'Unresolved [^regex] stays literal.',
    '',
    '[^1]: Averaged over 5 runs.'
  ].join('\n');

  const blocks = parseMarkdown(md, 'article');
  assert.deepEqual(blocks.map((b) => b.kind), [
    'callout', 'quote', 'details', 'deflist', 'paragraph', 'footnotes'
  ]);

  assert.equal(blocks[0].tone, 'warning');
  assert.equal(blocks[0].title, 'Latency caveat');
  assert.equal(blocks[0].blocks[0].children.some((n) => n.kind === 'footnoteRef' && n.id === '1' && n.label === '1'), true);

  // Escaped callout lookalike stays a plain quote with single escape removed.
  assert.equal(blocks[1].kind, 'quote');
  assert.equal(blocks[1].blocks[0].children[0].value, '[!NOTE] Escaped lookalike stays a plain blockquote.');

  // <details> preserves nested fenced code block cleanly.
  assert.equal(blocks[2].summary[0].value, 'Cite this article');
  assert.equal(blocks[2].blocks[0].kind, 'fence');
  assert.equal(blocks[2].blocks[0].language, 'bibtex');

  // Unresolved [^regex] stays literal text.
  assert.equal(blocks[4].children.some((n) => n.kind === 'footnoteRef'), false);
  assert.equal(blocks[4].children[0].value, 'Unresolved [^regex] stays literal.');

  // Unclosed <details> never swallows the rest of the article.
  const unclosed = parseMarkdown('<details>\n<summary>Oops</summary>\n\nParagraph survives.', 'article');
  assert.ok(unclosed.some((b) => b.kind === 'paragraph' && b.children[0].value === 'Paragraph survives.'));
});

test('guarded math rejects currency values ($5, $10, $0 ingest, $4.73) while parsing real inline and display TeX soundly', () => {
  const hatcheryPrices = 'Cost runs from $5 to $10, $30, or $100 ($0 ingest, $4.73 median, between $5 and $10).';
  const priceBlocks = parseMarkdown(hatcheryPrices, 'article');
  assert.equal(priceBlocks[0].children.some((n) => n.kind === 'math'), false);
  assert.equal(priceBlocks[0].children[0].value, hatcheryPrices);

  const realMath = 'Given $E = mc^2$ and $\\alpha_i + \\beta^2 \\le 1$ with $p < 0.05$.\n\n$$\n\\sum_{i=1}^{n} \\frac{x_i}{n}\n$$';
  const mathBlocks = parseMarkdown(realMath, 'article');
  assert.deepEqual(
    mathBlocks[0].children.filter((n) => n.kind === 'math').map((n) => n.value),
    ['E = mc^2', '\\alpha_i + \\beta^2 \\le 1', 'p < 0.05']
  );
  assert.equal(mathBlocks[1].kind, 'math');
  assert.equal(mathBlocks[1].value, '\\sum_{i=1}^{n} \\frac{x_i}{n}');

  // Zero-dep MathML Core parser handles valid TeX and fails closed (null) on unknown macros.
  const sumTree = parseTeXToMathML('\\sum_{i=1}^{n} \\frac{\\alpha_i}{\\sqrt{x^2 + 1}}');
  assert.ok(sumTree && sumTree.some((n) => n.tag === 'munderover') && sumTree.some((n) => n.tag === 'mfrac'));
  const matrixTree = parseTeXToMathML('\\begin{pmatrix} a & b \\\\ c & d \\end{pmatrix}');
  assert.ok(matrixTree && matrixTree[0].tag === 'mrow');
  assert.equal(parseTeXToMathML('\\unknownMacro{x}'), null);
  assert.equal(parseTeXToMathML('\\frac{a}{b'), null);
  assert.equal(parseTeXToMathML('x'.repeat(5000)), null);
});

test('bounded Mermaid parser renders valid flowcharts and sequences and fails closed on unsupported directives', () => {
  const flow = parseMermaid([
    'flowchart LR',
    '  A[Encode] -->|writes| B[(Memory Store)]',
    '  B --> C{Retrieve?}',
    '  C -- yes --> D([Context])'
  ].join('\n'));
  assert.ok(flow);
  assert.equal(flow.kind, 'flowchart');
  assert.equal(flow.nodes.length, 4);
  assert.equal(flow.edges.length, 3);
  assert.equal(flow.edges[0].label, 'writes');
  assert.equal(flow.edges[2].label, 'yes');

  const seq = parseMermaid([
    'sequenceDiagram',
    '  participant U as User',
    '  participant A as Agent',
    '  U->>A: Query',
    '  A-->>U: Answer'
  ].join('\n'));
  assert.ok(seq);
  assert.equal(seq.kind, 'sequence');
  assert.equal(seq.nodes.length, 2);
  assert.equal(seq.edges.length, 2);
  assert.equal(seq.edges[0].style, 'solid');
  assert.equal(seq.edges[1].style, 'dotted');
  assert.equal(seq.lifelines?.length, 2);

  // Unsupported diagram kinds or directives MUST fail closed to null (never a plausible wrong diagram).
  assert.equal(parseMermaid('gantt\n  title Plan\n  section A\n  Task :a1, 2026-01-01, 3d'), null);
  assert.equal(parseMermaid('flowchart TD\n  subgraph S\n    A --> B\n  end'), null);
  assert.equal(parseMermaid('flowchart TD\n  A --> B\n  classDef red fill:#f00'), null);
});

test('inline SVG keys, explicit transparent flag, hydration skipping, and caption hygiene work cleanly', () => {
  const figUrl = 'https://hatchery.build/blog/memory#wzyrm-figure-' + 'a'.repeat(64);
  assert.equal(isInlineFigureUrl(figUrl), true);
  assert.equal(isInlineFigureUrl('https://hatchery.build/img/photo.png'), false);

  // Inline figures never trigger lazy /cache-media hydration, while uncached remote images still do.
  assert.equal(
    articleNeedsMediaHydration({
      id: 'l1',
      status: 'ready',
      media_hydrated: false,
      article_markdown: `![Cycle](${figUrl})`
    }),
    false
  );
  assert.equal(
    articleNeedsMediaHydration({
      id: 'l2',
      status: 'ready',
      media_hydrated: false,
      article_markdown: `![Cycle](${figUrl})\n\n![Photo](https://cdn.example/photo.png)`
    }),
    true
  );

  // Explicit transparent: false overrides mime_type === image/svg+xml so dark-backed/opaque SVGs avoid light-mat halo.
  assert.equal(mediaNeedsMat({ mime_type: 'image/svg+xml', transparent: false }), false);
  assert.equal(mediaNeedsMat({ mime_type: 'image/svg+xml', transparent: true }), true);
  assert.equal(mediaNeedsMat({ mime_type: 'image/svg+xml' }), true);
  assert.equal(mediaNeedsMat({ mime_type: 'image/png', transparent: false }), false);
  assert.equal(mediaNeedsMat({ mime_type: 'image/png', transparent: true }), true);

  // Verbose multi-sentence aria-label stays on <img alt>, not rendered as a duplicate visible caption.
  const longAria = 'A single ink line meanders from left to right like a river, its bends looping and leaning without crossing. Further downstream the curves tighten.';
  assert.equal(shouldShowAltAsCaption(longAria, false), false);
  assert.equal(shouldShowAltAsCaption('Architecture overview', false), true);
  assert.equal(shouldShowAltAsCaption('Architecture overview', true), false);
});

test('omissions parse strictly, ignore fences and escaped lookalikes, reject unsafe URLs, and deduplicate without double-counting', () => {
  const missingInline = 'https://example.org/post#wzyrm-figure-' + 'b'.repeat(64);
  const failedRemote = 'https://cdn.example/missing.png';
  const md = [
    '> [!OMITTED:interactive_chart id=om-1] Latency explorer ([View on source](https://example.org/post#chart))',
    '',
    '> [!OMITTED:embed id=om-2] Malicious link ([Open](javascript:alert(1)))',
    '',
    '> \\[!OMITTED:canvas id=spoof] Not a real omission',
    '',
    '```md',
    '> [!OMITTED:video id=in-fence] Code example only',
    '```',
    '',
    `![Missing diagram](${missingInline})`,
    '',
    `![Missing photo](${failedRemote})`
  ].join('\n');

  const content = articleContent({ article_markdown: md });
  const parsedOmissions = content.blocks.filter((b) => b.kind === 'omission');
  assert.equal(parsedOmissions.length, 2);
  assert.equal(parsedOmissions[0].omissionKind, 'interactive_chart');
  assert.equal(parsedOmissions[0].id, 'om-1');
  assert.equal(parsedOmissions[0].sourceUrl, 'https://example.org/post#chart');
  assert.equal(parsedOmissions[1].sourceUrl, undefined, 'javascript: URL must be rejected');

  // Synthetic omission notices must NOT leak into plainText().
  assert.equal(content.text.includes('Latency explorer'), false);
  assert.equal(content.text.includes('Not a real omission'), true);

  // Deduplication: backend link.omissions matching om-1 + failedRemote must not double-count.
  const merged = articleOmissions(
    {
      article_markdown: md,
      media_hydrated: true,
      media: [],
      omissions: [
        { id: 'om-1', kind: 'interactive_chart', label: 'Latency explorer', source_url: 'https://example.org/post#chart' },
        { id: 'om-img-backend', kind: 'image_failed', source_url: failedRemote }
      ]
    },
    content.blocks
  );
  assert.equal(merged.length, 4); // om-1, om-2, om-img-backend (deduped failedRemote), missingInline
  assert.equal(merged.filter((o) => o.source_url === failedRemote).length, 1);
  assert.equal(merged.some((o) => o.kind === 'svg_failed' && o.source_url === missingInline), true);

  // Complete article has 0 omissions and empty banner copy.
  const cleanLink = {
    article_markdown: 'Clean paragraph.\n\n![Chart](https://cdn.example/ok.svg)',
    media_hydrated: true,
    media: [{ url: 'https://cdn.example/ok.svg', blob_url: '/api/v1/blobs/ok', mime_type: 'image/svg+xml', transparent: true }]
  };
  assert.deepEqual(articleOmissions(cleanLink), []);
  assert.equal(summarizeArticleOmissions([]), '');

  // Pending hydration does not prematurely count remote images as omitted.
  const pendingLink = {
    article_markdown: '![Pending](https://cdn.example/pending.png)',
    media_hydrated: false,
    media: []
  };
  assert.deepEqual(articleOmissions(pendingLink), []);

  // Calm summary copy formatting.
  assert.equal(
    summarizeArticleOmissions([
      { id: '1', kind: 'interactive_chart' },
      { id: '2', kind: 'interactive_chart' }
    ]),
    '2 interactive charts weren’t archived offline'
  );
  assert.equal(
    summarizeArticleOmissions([{ id: '1', kind: 'truncated' }]),
    'Archived copy was truncated at the size limit'
  );
});

test('cross-layer Go/UI omission reconciliation never collapses shared page URLs or double-counts missing #wzyrm-figure blobs', () => {
  const pageUrl = 'https://example.org/post';

  // Case 1: 2 distinct [!OMITTED:svg_failed] blocks sharing the article page URL from Go MUST stay count 2.
  const multiSvgMd = [
    '> [!OMITTED:svg_failed id=om-1] Chart A',
    '',
    '> [!OMITTED:svg_failed id=om-2] Chart B'
  ].join('\n');
  const multiSvg = articleOmissions({
    url: pageUrl,
    canonical_url: pageUrl,
    status: 'ready',
    media_hydrated: true,
    article_markdown: multiSvgMd,
    omissions: [
      { id: 'om-1', kind: 'svg_failed', label: 'Chart A', source_url: pageUrl },
      { id: 'om-2', kind: 'svg_failed', label: 'Chart B', source_url: pageUrl }
    ]
  });
  assert.equal(multiSvg.length, 2);
  assert.deepEqual(multiSvg.map((o) => o.id), ['om-1', 'om-2']);
  assert.equal(summarizeArticleOmissions(multiSvg), '2 diagrams weren’t archived offline');

  // Explicit omission blocks without id= in Markdown also reconcile cleanly against Go's auto-assigned IDs.
  const noIdMd = '> [!OMITTED:svg_failed] Chart A\n\n> [!OMITTED:svg_failed] Chart B';
  const noIdReconciled = articleOmissions({
    url: pageUrl,
    status: 'ready',
    article_markdown: noIdMd,
    omissions: [
      { id: 'om-1', kind: 'svg_failed', label: 'Chart A', source_url: pageUrl },
      { id: 'om-2', kind: 'svg_failed', label: 'Chart B', source_url: pageUrl }
    ]
  });
  assert.equal(noIdReconciled.length, 2);

  // Case 2: 1 missing #wzyrm-figure-* blob + Go stripped-fragment archived_asset_missing MUST stay count 1 (not 2!).
  const fig1 = `${pageUrl}#wzyrm-figure-${'1'.repeat(64)}`;
  const fig2 = `${pageUrl}#wzyrm-figure-${'2'.repeat(64)}`;
  const singleMissing = articleOmissions({
    url: pageUrl,
    canonical_url: pageUrl,
    status: 'ready',
    media_hydrated: true,
    media: [],
    article_markdown: `![Cycle](${fig1})`,
    omissions: [
      { id: 'om-svg-1', kind: 'svg_failed', label: 'Cycle', source_url: pageUrl, reason: 'archived_asset_missing' }
    ]
  });
  assert.equal(singleMissing.length, 1);
  assert.equal(singleMissing[0].id, 'om-svg-1');
  assert.equal(singleMissing[0].reason, 'archived_asset_missing');
  assert.equal(isInlineFigureUrl(singleMissing[0].source_url), true);
  assert.equal(summarizeArticleOmissions(singleMissing), '1 diagram wasn’t archived offline');

  // 2 distinct missing #wzyrm-figure-* blobs + 2 Go archived_asset_missing records -> exact count 2.
  const doubleMissing = articleOmissions({
    url: pageUrl,
    canonical_url: pageUrl,
    status: 'ready',
    media_hydrated: true,
    media: [],
    article_markdown: `![Cycle](${fig1})\n\n![Flow](${fig2})`,
    omissions: [
      { id: 'om-svg-1', kind: 'svg_failed', label: 'Cycle', source_url: pageUrl, reason: 'archived_asset_missing' },
      { id: 'om-svg-2', kind: 'svg_failed', label: 'Flow', source_url: pageUrl, reason: 'archived_asset_missing' }
    ]
  });
  assert.equal(doubleMissing.length, 2);
  assert.deepEqual(doubleMissing.map((o) => o.id), ['om-svg-1', 'om-svg-2']);

  // Mixed: 2 explicit svg_failed + 1 missing #wzyrm-figure-* all referencing pageUrl -> exact count 3.
  const mixedSvg = articleOmissions({
    url: pageUrl,
    status: 'ready',
    media_hydrated: true,
    media: [],
    article_markdown: `${multiSvgMd}\n\n![Cycle](${fig1})`,
    omissions: [
      { id: 'om-1', kind: 'svg_failed', label: 'Chart A', source_url: pageUrl },
      { id: 'om-2', kind: 'svg_failed', label: 'Chart B', source_url: pageUrl },
      { id: 'om-svg-3', kind: 'svg_failed', label: 'Cycle', source_url: pageUrl, reason: 'archived_asset_missing' }
    ]
  });
  assert.equal(mixedSvg.length, 3);

  // Machine snake_case reason codes always render as calm English copy; external inline figure URLs strip internal fragments.
  assert.equal(formatOmissionReason('svg_failed', 'archived_asset_missing'), 'Archived diagram unavailable offline');
  assert.equal(formatOmissionReason('image_failed', 'remote_image_unavailable'), 'Image wasn’t archived offline');
  assert.equal(formatOmissionReason('embed', 'future_snake_code'), 'External embed wasn’t archived offline');
  assert.equal(formatOmissionReason('canvas', 'Custom human explanation'), 'Custom human explanation');
  assert.equal(cleanExternalFigureUrl(fig1, pageUrl), pageUrl);
  assert.equal(cleanExternalFigureUrl(`https://inline.invalid/#wzyrm-figure-${'a'.repeat(64)}`, pageUrl), pageUrl);
});

test('Repair 1 highlight auto-opens closed <details>, horizontally reveals wide table cells, and ignores [data-search-ignore] chrome', () => {
    const prevDoc = globalThis.document;
    const prevNodeFilter = globalThis.NodeFilter;
    const prevRange = globalThis.Range;
    const prevWin = globalThis.window;
    const prevCss = globalThis.CSS;
    const prevHighlight = globalThis.Highlight;
    const events = [];
    try {
      globalThis.NodeFilter = { SHOW_ELEMENT: 1, SHOW_TEXT: 4 };
      const tableScroll = {
        scrollLeft: 0,
        scrollWidth: 900,
        clientWidth: 320,
        getBoundingClientRect: () => ({ left: 100, right: 420, top: 200, bottom: 320, width: 320, height: 120 })
      };
      let detailsOpen = false;
      const closedDetails = {
        tagName: 'DETAILS',
        get open() { return detailsOpen; },
        set open(val) {
          detailsOpen = Boolean(val);
          if (detailsOpen) events.push('details:open');
        },
        parentElement: null
      };
      const makeTd = () => ({
        tagName: 'TD',
        parentElement: closedDetails,
        closest(sel) {
          if (sel === '[data-search-ignore]') return null;
          if (sel === 'pre, [data-article-table-scroll]') return tableScroll;
          return this;
        }
      });
      const td1 = makeTd();
      const td2 = makeTd();
      const ignoredEl = {
        tagName: 'ASIDE',
        parentElement: null,
        closest: (sel) => (sel === '[data-search-ignore]' ? ignoredEl : null)
      };
      const root = { contains: (el) => el === td1 || el === td2 || el === closedDetails };

      const makeText = (data, parent) => ({
        nodeType: 3,
        data,
        length: data.length,
        parentElement: parent
      });

      const nodes = [
        makeText('Interactive chart wasn’t archived offline', ignoredEl),
        makeText('DolphinBench', td1),
        makeText('0.768', td2)
      ];

      globalThis.Range = class StubRange {
        setStart(node, offset) { this.startContainer = node; this.startOffset = offset; }
        setEnd(node, offset) { this.endContainer = node; this.endOffset = offset; }
        getBoundingClientRect() {
          events.push('range:getBoundingClientRect');
          assert.equal(closedDetails.open, true, '<details> must open BEFORE getBoundingClientRect()');
          return { left: 620, right: 680, top: 240, bottom: 260, width: 60, height: 20 };
        }
      };
      globalThis.Highlight = class StubHighlight {
        constructor(...ranges) { this.ranges = ranges; }
      };
      const registered = new Map();
      globalThis.CSS = {
        highlights: {
          set(name, val) {
            events.push('highlights:set');
            assert.equal(closedDetails.open, true, '<details> must open BEFORE CSS.highlights.set() (P2-05)');
            registered.set(name, val);
          },
          delete(name) { registered.delete(name); }
        }
      };
      globalThis.window = { getSelection: () => ({ removeAllRanges() {}, addRange() {}, rangeCount: 0 }) };
      globalThis.document = {
        createTreeWalker() {
          let i = 0;
          return { nextNode: () => nodes[i++] ?? null };
        }
      };

      const res = highlightPassageChecked(
        root,
        {
          source: 'article',
          label: 'Article',
          snippet: 'DolphinBench 0.768',
          highlights: [{ start: 0, end: 12 }]
        },
        undefined,
        'search-match'
      );
      assert.equal(res.status, 'verified');
      assert.equal(closedDetails.open, true);
      assert.ok(tableScroll.scrollLeft > 0, 'wide table scroll container should reveal off-screen cell');
      assert.deepEqual(events.slice(0, 3), ['details:open', 'highlights:set', 'range:getBoundingClientRect']);
      res.clear?.();
    } finally {
      if (prevDoc === undefined) delete globalThis.document; else globalThis.document = prevDoc;
      if (prevNodeFilter === undefined) delete globalThis.NodeFilter; else globalThis.NodeFilter = prevNodeFilter;
      if (prevRange === undefined) delete globalThis.Range; else globalThis.Range = prevRange;
      if (prevWin === undefined) delete globalThis.window; else globalThis.window = prevWin;
      if (prevCss === undefined) delete globalThis.CSS; else globalThis.CSS = prevCss;
      if (prevHighlight === undefined) delete globalThis.Highlight; else globalThis.Highlight = prevHighlight;
    }
});

test('articleMediaController invalidates attempted on refresh, discards stale pre-refresh hydration & hub switches, and tracks content revision', async () => {
  let hub = 'http://hub-a.test';
  let resolveHydrate;
  let resolveRefresh;
  let hydrateCalls = 0;
  const callbacks = [];

  const ctrl = createArticleMediaController({
    getHubUrl: () => hub,
    needsHydration: (l) => !l.media_hydrated,
    cacheLinkMedia: () => {
      hydrateCalls++;
      return new Promise((r) => { resolveHydrate = r; });
    },
    refreshLinkArticle: () => new Promise((r) => { resolveRefresh = r; })
  });

  const baseLink = {
    id: 'link-1',
    item_id: 'item-1',
    url: 'https://hatchery.build/post',
    domain: 'hatchery.build',
    article_markdown: 'Old markdown',
    article_text: 'Old text',
    media_hydrated: false,
    status: 'ready',
    created_at: '2026-12-24T00:00:00Z'
  };

  // Start lazy hydration, then trigger explicit refresh before hydration returns.
  ctrl.ensureLinkMediaCached(baseLink, (item) => callbacks.push(['hydrate', item.id]));
  assert.equal(hydrateCalls, 1);

  const refreshPromise = ctrl.refreshLinkEmbed(baseLink, (item) => callbacks.push(['refresh', item.id]));

  // Late pre-refresh hydration resolves first — MUST be discarded!
  resolveHydrate({
    link: { ...baseLink, media_hydrated: true, media: [{ url: 'https://old', blob_url: '/api/v1/blobs/old' }] },
    item: { id: 'item-stale' }
  });
  await Promise.resolve();
  assert.deepEqual(callbacks, []);

  // Refresh resolves with new SVG-enriched markdown.
  const refreshedLink = {
    ...baseLink,
    article_markdown: 'Refreshed markdown with SVG',
    article_text: 'Refreshed text',
    media_hydrated: true,
    media: [{ url: 'https://hatchery.build/post#wzyrm-figure-1', blob_url: '/api/v1/blobs/new', mime_type: 'image/svg+xml', transparent: true }]
  };
  resolveRefresh({ link: refreshedLink, item: { id: 'item-1' } });
  await refreshPromise;
  assert.deepEqual(callbacks, [['refresh', 'item-1']]);
  assert.equal(ctrl.resolvedLinkEmbed(baseLink).article_markdown, 'Refreshed markdown with SVG');
  assert.notEqual(articleContentRevision(baseLink), articleContentRevision(refreshedLink));

  // Switching hub mid-flight discards late callbacks for the old hub.
  const hubSwitchLink = { ...baseLink, id: 'link-2' };
  const p2 = ctrl.refreshLinkEmbed(hubSwitchLink, () => callbacks.push(['wrong-hub', 'link-2']));
  hub = 'http://hub-b.test';
  resolveRefresh({ link: refreshedLink, item: { id: 'item-2' } });
  const r2 = await p2;
  assert.equal(r2, null);
  assert.deepEqual(callbacks, [['refresh', 'item-1']]);
});

test('P1-08: articleMediaController defers hydration during active refresh, rejects stale seq, handles failed refresh & hub switch', async () => {
  let hub = 'http://hub-a.test';
  let hydrateResolvers = [];
  let refreshResolvers = [];
  let hydrateCalls = 0;
  const seqEvents = [];

  const ctrl = createArticleMediaController({
    getHubUrl: () => hub,
    needsHydration: (l) => !l.media_hydrated,
    cacheLinkMedia: () => {
      hydrateCalls++;
      return new Promise((resolve, reject) => { hydrateResolvers.push({ resolve, reject }); });
    },
    refreshLinkArticle: () => new Promise((resolve, reject) => { refreshResolvers.push({ resolve, reject }); })
  });

  const oldLink = {
    id: 'link-race',
    item_id: 'item-race',
    url: 'https://example.org/race',
    domain: 'example.org',
    article_markdown: 'Old markdown ![pic](https://cdn.example/a.png)',
    article_text: 'Old text',
    media_hydrated: false,
    status: 'ready',
    created_at: '2026-12-24T00:00:00Z'
  };

  // Order 1 (exact qa-round-1 repro): start refresh FIRST, then call ensureLinkMediaCached while pending.
  const refreshP = ctrl.refreshLinkEmbed(oldLink, (item) => seqEvents.push(['refresh', item.seq]));
  ctrl.ensureLinkMediaCached(oldLink, (item) => seqEvents.push(['hydrate', item.seq]));
  assert.equal(hydrateCalls, 0, 'hydration MUST defer while refresh is in flight');

  const freshLink = {
    ...oldLink,
    article_markdown: 'Fresh markdown after refresh',
    article_text: 'Fresh text',
    media_hydrated: true
  };
  refreshResolvers.shift().resolve({ link: freshLink, item: { id: 'item-race', seq: 3 } });
  await refreshP;
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(hydrateCalls, 0, 'hydrated fresh link should not trigger stale deferred hydration');
  assert.deepEqual(seqEvents, [['refresh', 3]]);
  assert.equal(ctrl.resolvedLinkEmbed(oldLink).article_markdown, 'Fresh markdown after refresh');

  // Order 2: hydration starts BEFORE refresh, refresh commits seq=5, then late hydration arrives with older seq=4 -> rejected!
  const link2 = { ...oldLink, id: 'link-order2' };
  const events2 = [];
  ctrl.ensureLinkMediaCached(link2, (item) => events2.push(['hydrate', item.seq]));
  assert.equal(hydrateCalls, 1);
  const refreshP2 = ctrl.refreshLinkEmbed(link2, (item) => events2.push(['refresh', item.seq]));
  refreshResolvers.shift().resolve({
    link: { ...link2, article_markdown: 'Refreshed seq 5', media_hydrated: true },
    item: { id: 'item-2', seq: 5 }
  });
  await refreshP2;
  hydrateResolvers.shift().resolve({
    link: { ...link2, article_markdown: 'Stale seq 4', media_hydrated: true },
    item: { id: 'item-2', seq: 4 }
  });
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(events2, [['refresh', 5]]);
  assert.equal(ctrl.resolvedLinkEmbed(link2).article_markdown, 'Refreshed seq 5');

  // Order 3: refresh starts, ensureLinkMediaCached defers, refresh FAILS -> deferred hydration runs and succeeds!
  const link3 = { ...oldLink, id: 'link-fail-refresh' };
  const events3 = [];
  const failRefreshP = ctrl.refreshLinkEmbed(link3, (item) => events3.push(['refresh', item.seq]));
  ctrl.ensureLinkMediaCached(link3, (item) => events3.push(['hydrate', item.seq]));
  assert.equal(hydrateCalls, 1, 'still deferred while failing refresh is pending');
  refreshResolvers.shift().reject(new Error('502 Bad Gateway'));
  await assert.rejects(() => failRefreshP, /502/);
  assert.equal(hydrateCalls, 2, 'deferred hydration MUST run after failed refresh clears');
  hydrateResolvers.shift().resolve({
    link: { ...link3, media_hydrated: true, media: [{ url: 'https://cdn.example/a.png', blob_url: '/api/v1/blobs/a' }] },
    item: { id: 'item-3', seq: 2 }
  });
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(events3, [['hydrate', 2]]);
  assert.equal(ctrl.resolvedLinkEmbed(link3).media_hydrated, true);

  // Order 4: hub switch mid-flight discards refresh AND does NOT trigger deferred hydration on wrong hub.
  const link4 = { ...oldLink, id: 'link-hub-switch' };
  const events4 = [];
  const p4 = ctrl.refreshLinkEmbed(link4, (item) => events4.push(['refresh', item.seq]));
  ctrl.ensureLinkMediaCached(link4, (item) => events4.push(['hydrate', item.seq]));
  hub = 'http://hub-b.test';
  refreshResolvers.shift().reject(new Error('old hub aborted'));
  await assert.rejects(() => p4);
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(hydrateCalls, 2, 'deferred hydration from old hub must NOT run after hub switch');
  assert.deepEqual(events4, []);
});

test('P1-05: resolveReaderMatchBanner rechecks saved plain text and never offers stale evidence after refresh', () => {
  const match = {
    source: 'article',
    label: 'Article',
    snippet: 'OldOwlRevisionToken appears here',
    highlights: [{ start: 0, end: 19 }]
  };

  // Post-refresh: neither Markdown nor article_text contains OldOwlRevisionToken.
  const afterRefreshSaved = verifyPassageInText('Updated Hatchery article with DolphinBench results.', match).status;
  assert.equal(afterRefreshSaved, 'missing');
  const postRefreshBanner = resolveReaderMatchBanner({
    hasHighlightQuery: true,
    hasQuote: false,
    viewingSavedText: false,
    matchStatus: 'missing',
    savedTextStatus: afterRefreshSaved,
    canToggleSavedText: true
  });
  assert.equal(postRefreshBanner.visible, true);
  assert.equal(postRefreshBanner.toggleLabel, null, 'must NOT offer Show saved text that matched when saved text misses');
  assert.equal(postRefreshBanner.message, 'That passage is no longer in the updated article.');

  // Even if viewingSavedText was active and misses, NEVER claim "Showing saved plain text that matched."
  const staleSavedView = resolveReaderMatchBanner({
    hasHighlightQuery: true,
    hasQuote: false,
    viewingSavedText: true,
    matchStatus: 'missing',
    savedTextStatus: 'missing',
    canToggleSavedText: true
  });
  assert.equal(staleSavedView.dataStatus, 'missing');
  assert.equal(staleSavedView.message, 'That passage is no longer in the updated article.');
  assert.equal(staleSavedView.toggleLabel, 'Show formatted Markdown');

  // When Markdown misses (e.g. truncated) but saved plain text uniquely verifies, DO offer the fallback toggle.
  const verifiedSaved = verifyPassageInText('Intro. OldOwlRevisionToken appears here. End.', match).status;
  assert.equal(verifiedSaved, 'verified');
  const validFallback = resolveReaderMatchBanner({
    hasHighlightQuery: true,
    hasQuote: false,
    viewingSavedText: false,
    matchStatus: 'missing',
    savedTextStatus: verifiedSaved,
    canToggleSavedText: true
  });
  assert.equal(validFallback.toggleLabel, 'Show saved text that matched');

  // Ambiguous saved plain text does NOT offer a misleading "matched" toggle.
  const ambiguousSaved = verifyPassageInText(
    'OldOwlRevisionToken appears here.\n\nOldOwlRevisionToken appears here.',
    match
  ).status;
  assert.equal(ambiguousSaved, 'ambiguous');
  const ambiguousBanner = resolveReaderMatchBanner({
    hasHighlightQuery: true,
    hasQuote: false,
    viewingSavedText: false,
    matchStatus: 'missing',
    savedTextStatus: ambiguousSaved,
    canToggleSavedText: true
  });
  assert.equal(ambiguousBanner.dataStatus, 'ambiguous');
  assert.equal(ambiguousBanner.toggleLabel, null);

  // Saved quote missing after refresh shows calm missing banner.
  const missingQuoteBanner = resolveReaderMatchBanner({
    hasHighlightQuery: false,
    hasQuote: true,
    quoteMissing: true,
    viewingSavedText: false,
    matchStatus: 'idle',
    savedTextStatus: 'missing',
    canToggleSavedText: true
  });
  assert.equal(missingQuoteBanner.visible, true);
  assert.equal(missingQuoteBanner.message, 'That passage is no longer in the updated article.');
});

test('P1-06 & P1-07: nested blockquote and table-cell omissions reconcile 1:1 while escaped lookalikes stay literal without backslashes', () => {
  const pageUrl = 'https://example.org/nested';
  const md = [
    '> Author quote intro.',
    '>',
    '> > [!OMITTED:canvas id=om-1] chartInQuote',
    '',
    '>> [!omitted:video id=om-2] NestedTightArrow',
    '',
    '| Metric | Visual |',
    '| --- | --- |',
    '| Revenue | Before [!OMITTED:canvas id=om-3 chartOne] After |',
    '| Latency | [!omitted:embed id=om-4] |',
    '| Literal | \\[!OMITTED:canvas id=spoof-cell chartSpoof] stays literal |',
    '',
    '\\> \\[!OMITTED:audio id=spoof-p] LiteralAngleExample',
    '',
    '> \\[!omitted:canvas id=spoof-lower] LiteralLowerExample',
    '>',
    '> \\[!OMITTED:video id=spoof-cont] ContinuationLiteral',
    '',
    '> [!OMITTED:chart id=non-canonical] NonCanonicalAliasIgnored'
  ].join('\n');

  const content = articleContent({ url: pageUrl, article_markdown: md });
  const omissions = articleOmissions(
    {
      url: pageUrl,
      status: 'ready',
      media_hydrated: true,
      article_markdown: md,
      omissions: [
        { id: 'om-1', kind: 'canvas', label: 'chartInQuote', source_url: pageUrl },
        { id: 'om-2', kind: 'video', label: 'NestedTightArrow', source_url: pageUrl },
        { id: 'om-3', kind: 'canvas', label: 'chartOne', source_url: pageUrl },
        { id: 'om-4', kind: 'embed', label: '', source_url: pageUrl }
      ]
    },
    content.blocks
  );

  // Exact 4 real omissions (2 nested blockquotes + 2 table cells), 0 double-counts, 0 false spoofs!
  assert.deepEqual(
    omissions.map((o) => [o.id, o.kind, o.label]),
    [
      ['om-1', 'canvas', 'chartInQuote'],
      ['om-2', 'video', 'NestedTightArrow'],
      ['om-3', 'canvas', 'chartOne'],
      ['om-4', 'embed', '']
    ]
  );

  // Synthetic omission labels MUST NOT leak into plainText, while surrounding real cell/quote prose & literal lookalikes MUST stay searchable without stray backslashes.
  assert.equal(content.text.includes('chartInQuote'), false);
  assert.equal(content.text.includes('chartOne'), false);
  assert.equal(content.text.includes('Before'), true);
  assert.equal(content.text.includes('After'), true);
  assert.equal(content.text.includes('[!OMITTED:canvas id=spoof-cell chartSpoof] stays literal'), true);
  assert.equal(content.text.includes('> [!OMITTED:audio id=spoof-p] LiteralAngleExample'), true);
  assert.equal(content.text.includes('[!omitted:canvas id=spoof-lower] LiteralLowerExample'), true);
  assert.equal(content.text.includes('[!OMITTED:video id=spoof-cont] ContinuationLiteral'), true);
  assert.equal(content.text.includes('\\[!'), false, 'escaped directive backslashes must not leak into display text');
  assert.equal(content.text.includes('\\>'), false, 'escaped leading angle bracket must not leak into display text');

  // Verify table row AST has inline omission nodes alongside real surrounding text.
  const table = content.blocks.find((b) => b.kind === 'table');
  assert.ok(table);
  assert.equal(table.rows[0][1].some((n) => n.kind === 'omission' && n.id === 'om-3' && n.label === 'chartOne'), true);
  assert.equal(table.rows[1][1].some((n) => n.kind === 'omission' && n.id === 'om-4' && n.omissionKind === 'embed'), true);
  assert.equal(table.rows[2][1].some((n) => n.kind === 'omission'), false);
});

test('P2-03 & P2-04: figure spacing preserves top gap after tables and FigureZoomModal offers non-intrusive dark-mat reset hint', () => {
  const root = resolve(import.meta.dirname, '..');
  const richText = readFileSync(resolve(root, 'src/components/RichText.svelte'), 'utf8');
  const figureBlock = richText.slice(richText.indexOf('.article-figure {'), richText.indexOf('.article-figure-frame,'));
  assert.equal(/\bmargin\s*:\s*0\s*;/.test(figureBlock), false, '.article-figure must not reset margin-top to 0');
  assert.equal(figureBlock.includes('margin-inline: 0;'), true);
  assert.equal(figureBlock.includes('margin-bottom: 0;'), true);
  assert.equal(richText.includes('article-omission-inline'), true);

  const zoomModal = readFileSync(resolve(root, 'src/components/FigureZoomModal.svelte'), 'utf8');
  assert.equal(zoomModal.includes('data-figure-mat-hint'), true);
  assert.equal(zoomModal.includes('Use Light mat'), true);
});

test('anti-slop security & contract guardrails: zero {@html}, zero ad-hoc hex, zero transition-all, App.svelte untouched', () => {
  const root = resolve(import.meta.dirname, '..');
  for (const rel of [
    'src/components/RichText.svelte',
    'src/components/ReaderModal.svelte',
    'src/components/FigureZoomModal.svelte',
    'src/components/MathNode.svelte',
    'src/components/MermaidBlock.svelte'
  ]) {
    const src = readFileSync(resolve(root, rel), 'utf8');
    assert.equal(src.includes('{@html'), false, `${rel} must never use {@html}`);
    assert.equal(/transition(?:-all|\s*:\s*all)\b/.test(src), false, `${rel} must never use transition-all`);
    assert.equal(/#[0-9a-fA-F]{3,8}\b/.test(src.replace(/<script[\s\S]*?<\/script>/g, '')), false, `${rel} template/CSS must use semantic CSS tokens, not ad-hoc hex`);
  }
  const appLines = readFileSync(resolve(root, 'src/App.svelte'), 'utf8').split('\n').length - 1;
  assert.ok(appLines <= 8221, `App.svelte grew beyond 8221 LOC (${appLines})`);
});
