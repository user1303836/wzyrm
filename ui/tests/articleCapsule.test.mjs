import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

import {
  CAPSULE_CSP,
  CAPSULE_SRCDOC,
  capsuleAdaptCSS,
  capsuleBaseCSS,
  isSafeCapsuleId,
  isTrustedHubPath,
  measureCapsuleLayout,
  parseColorLuminance,
  rewritePrefersColorSchemeMedia,
  sanitizeCapsuleCSS,
  sanitizeInlineStyleValue,
  syncPrefersColorSchemeRules
} from '../src/lib/articleCapsule.ts';
import {
  articleContent,
  articleNeedsMediaHydration,
  articleOmissions,
  capsuleIdFromUrl,
  cleanExternalFigureUrl,
  isInlineFigureUrl,
  quoteExistsInSavedText,
  resolveReaderMatchBanner
} from '../src/lib/article.ts';
import { articleContentRevision } from '../src/lib/articleMediaController.ts';

test('capsule CSP and static srcdoc skeleton enforce strict zero-script zero-network isolation', () => {
  for (const required of [
    "default-src 'none'",
    "script-src 'none'",
    "style-src 'unsafe-inline'",
    'img-src data: blob:',
    "font-src 'none'",
    "connect-src 'none'",
    "object-src 'none'",
    "frame-src 'none'",
    "worker-src 'none'",
    "media-src 'none'",
    "base-uri 'none'",
    "form-action 'none'"
  ]) {
    assert.equal(CAPSULE_CSP.includes(required), true, `CSP missing ${required}`);
  }
  assert.equal(CAPSULE_CSP.includes("'self'"), false, 'CSP must not allow self');
  assert.equal(/https?:/i.test(CAPSULE_CSP), false, 'CSP must not allow http/https');
  assert.equal(/\bsandbox\b/i.test(CAPSULE_CSP), false, '<meta> CSP must not include sandbox');
  assert.equal(/\bframe-ancestors\b/i.test(CAPSULE_CSP), false, '<meta> CSP must not include frame-ancestors');

  const metaIdx = CAPSULE_SRCDOC.indexOf('http-equiv="Content-Security-Policy"');
  const styleIdx = CAPSULE_SRCDOC.indexOf('<style id="wzyrm-base">');
  const mountIdx = CAPSULE_SRCDOC.indexOf('<div id="wzyrm-mount">');
  assert.ok(metaIdx > 0 && styleIdx > metaIdx && mountIdx > styleIdx);
});

test('CSS and inline-style sanitizers strip exfiltration, imports, fonts, and neutralize fixed/vh traps while keeping modern CSS', () => {
  const dirtyCss = `/* wzyrm-article-css-v1 */
@import url("https://evil.example/a.css");
@font-face { font-family: "Leak"; src: url("https://evil.example/f.woff2"); }
.site { background: url("https://evil.example/bg.png"); mask-image: image-set(url("/api/v1/items") 1x); }
.modal { position: fixed; min-height: 100dvh; height: 50vh; behavior: url(x.htc); -moz-binding: url(x.xml); width: expression(alert(1)); }
.sparse-bit-noise { fill: color-mix(in srgb, var(--ink) 14%, var(--bg)); marker-end: url(#_R_5mb_); }
.breakout { content: "</style><script>alert(1)</script>"; }
`;
  const clean = sanitizeCapsuleCSS(dirtyCss);
  assert.equal(clean.includes('evil.example'), false);
  assert.equal(clean.includes('/api/v1/items'), false);
  assert.equal(clean.includes('@import'), false);
  assert.equal(clean.includes('@font-face'), false);
  assert.equal(clean.includes('expression('), false);
  assert.equal(clean.includes('-moz-binding'), false);
  assert.equal(clean.includes('behavior:'), false);
  assert.equal(clean.includes('</style'), false);
  assert.equal(/position\s*:\s*fixed/i.test(clean), false);
  assert.equal(/\b(?:dvh|svh|lvh|vh)\b/i.test(clean), false);
  assert.equal(clean.includes('min-height: 0;'), true, 'min-height: 100dvh must collapse to 0, not 600px void');
  assert.equal(clean.includes('height: auto;'), true, 'height: 50vh must collapse to auto');
  assert.equal(clean.includes('color-mix(in srgb, var(--ink) 14%, var(--bg))'), true);
  assert.equal(clean.includes('url(#_R_5mb_)'), true);

  const inlineDirty =
    'grid-area: root; background: url(https://evil.example/p.gif); position: fixed; min-height: 100vh; fill: url(#grad-1);';
  const inlineClean = sanitizeInlineStyleValue(inlineDirty);
  assert.equal(inlineClean.includes('grid-area: root'), true);
  assert.equal(inlineClean.includes('evil.example'), false);
  assert.equal(/position\s*:\s*fixed/i.test(inlineClean), false);
  assert.equal(/\bvh\b/i.test(inlineClean), false);
  assert.equal(inlineClean.includes('min-height: 0'), true);
  assert.equal(inlineClean.includes('url(#grad-1)'), true);
});

test('CSSOM prefers-color-scheme rewrite uses zero-width-safe (min-width: 999999px) and recurses into @layer/@supports/CSSStyleRule', () => {
  assert.equal(rewritePrefersColorSchemeMedia('(prefers-color-scheme: dark)', 'dark'), '(min-width: 0px)');
  assert.equal(rewritePrefersColorSchemeMedia('(prefers-color-scheme: dark)', 'light'), '(min-width: 999999px)');
  assert.equal(rewritePrefersColorSchemeMedia('(prefers-color-scheme: light)', 'light'), '(min-width: 0px)');
  assert.equal(rewritePrefersColorSchemeMedia('(prefers-color-scheme: light)', 'dark'), '(min-width: 999999px)');
  assert.equal(
    rewritePrefersColorSchemeMedia('screen and (prefers-color-scheme: dark) and (min-width: 600px)', 'dark'),
    'screen and (min-width: 0px) and (min-width: 600px)'
  );
  assert.equal(
    rewritePrefersColorSchemeMedia('screen and (prefers-color-scheme: dark) and (min-width: 600px)', 'light'),
    'screen and (min-width: 999999px) and (min-width: 600px)'
  );

  // Synthetic CSSOM tree covering top-level @media, @layer -> @media, and nested CSSStyleRule -> @media.
  const topMedia = { media: { mediaText: '(prefers-color-scheme: dark)' }, cssRules: [] };
  const nestedInLayer = { media: { mediaText: '(prefers-color-scheme: light)' }, cssRules: [] };
  const nestedInStyleRule = { media: { mediaText: 'screen and (prefers-color-scheme: dark)' }, cssRules: [] };
  const layerRule = { cssRules: [nestedInLayer] };
  const styleRule = { selectorText: '.rlm-setup', cssRules: [nestedInStyleRule] };
  const disabledWrites = [];
  const fakeStyleEl = {
    _disabled: false,
    get disabled() {
      return this._disabled;
    },
    set disabled(v) {
      this._disabled = v;
      disabledWrites.push(v);
    },
    sheet: { cssRules: [topMedia, layerRule, styleRule] }
  };

  const snapshots = new WeakMap();
  const changed1 = syncPrefersColorSchemeRules(fakeStyleEl, 'dark', snapshots);
  assert.equal(changed1, true);
  assert.equal(topMedia.media.mediaText, '(min-width: 0px)');
  assert.equal(nestedInLayer.media.mediaText, '(min-width: 999999px)');
  assert.equal(nestedInStyleRule.media.mediaText, 'screen and (min-width: 0px)');
  assert.deepEqual(disabledWrites, [true, false]);

  // Flip back to light using snapshotted originals.
  const changed2 = syncPrefersColorSchemeRules(fakeStyleEl, 'light', snapshots);
  assert.equal(changed2, true);
  assert.equal(topMedia.media.mediaText, '(min-width: 999999px)');
  assert.equal(nestedInLayer.media.mediaText, '(min-width: 0px)');
  assert.equal(nestedInStyleRule.media.mediaText, 'screen and (min-width: 999999px)');
  assert.deepEqual(disabledWrites, [true, false, true, false]);
});

test('DOM clobbering ID guard and trusted hub path validator reject dangerous values', () => {
  for (const bad of ['wzyrm-mount', 'WZYRM-site', 'head', 'body', 'querySelector', 'documentElement', 'createElementNS', '']) {
    assert.equal(isSafeCapsuleId(bad), false, `expected ${bad} to be rejected`);
  }
  for (const good of ['_R_5mb_', 'arrow-head', 'grad-1', 'fig_diagram']) {
    assert.equal(isSafeCapsuleId(good), true, `expected ${good} to be allowed`);
  }

  assert.equal(isTrustedHubPath('/api/v1/blobs/deadbeef'), true);
  assert.equal(isTrustedHubPath('/api/v1/blobs/../../items'), false);
  assert.equal(isTrustedHubPath('/api/v1/blobs/%2e%2e/items'), false);
  assert.equal(isTrustedHubPath('//evil.example/api/v1/blobs/deadbeef'), false);
  assert.equal(isTrustedHubPath('https://evil.example/api/v1/blobs/deadbeef'), false);
  assert.equal(isTrustedHubPath('javascript:alert(1)'), false);
  assert.equal(isTrustedHubPath('data:text/html,<script>alert(1)</script>'), false);
  assert.equal(isTrustedHubPath('/api/v1/items'), false);
});

test('parseColorLuminance supports CSS Color 4 oklch, oklab, color(srgb/display-p3), lab, lch, hsl & rgb', () => {
  const darkOklch = parseColorLuminance('oklch(0.17 0.01 250)');
  assert.ok(darkOklch && darkOklch.lum < 0.02 && darkOklch.alpha === 1);

  const lightOklch = parseColorLuminance('oklch(0.90 0.01 250)');
  assert.ok(lightOklch && lightOklch.lum > 0.65);

  const hitOklch = parseColorLuminance('oklch(0.74 0.16 260)');
  assert.ok(hitOklch && hitOklch.lum > 0.3 && hitOklch.lum < 0.65);

  const darkSrgb = parseColorLuminance('color(srgb 0.172 0.171 0.164)');
  assert.ok(darkSrgb && darkSrgb.lum < 0.05);

  const lightSrgb = parseColorLuminance('color(srgb 0.873 0.869 0.86)');
  assert.ok(lightSrgb && lightSrgb.lum > 0.65);

  const p3White = parseColorLuminance('color(display-p3 1 1 1)');
  assert.ok(p3White && p3White.lum > 0.98);

  const oklabDark = parseColorLuminance('oklab(20% 0.01 -0.02)');
  assert.ok(oklabDark && oklabDark.lum < 0.03);

  const labLight = parseColorLuminance('lab(88 0 0)');
  assert.ok(labLight && labLight.lum > 0.68);

  const hslDark = parseColorLuminance('hsl(220 20% 10%)');
  assert.ok(hslDark && hslDark.lum < 0.04);

  assert.equal(parseColorLuminance('rgba(255, 255, 255, 0)'), null);
  assert.equal(parseColorLuminance('oklch(0.9 0.01 250 / 0)'), null);
  assert.equal(parseColorLuminance('transparent'), null);
});

test('capsule base & adapt CSS ensure readable inert links, single-owner zoom width, and full-bleed reset', () => {
  const baseDark = capsuleBaseCSS('dark');
  assert.equal(baseDark.includes('color: CanvasText;'), true);
  assert.equal(baseDark.includes('a:not([href])'), true);

  const darkAdapt = capsuleAdaptCSS('dark', 'none');
  assert.equal(darkAdapt.includes('scrollbar-gutter: auto !important;'), true);
  assert.equal(darkAdapt.includes('margin-inline: auto !important;'), true);
  assert.equal(darkAdapt.includes('margin-block: 0 !important;'), true);
  assert.equal(darkAdapt.includes('display: flow-root !important;'), true);
  assert.equal(darkAdapt.includes('min-height: 0 !important;'), true);
  // #wzyrm-mount must NOT force width: 100% !important so zoom scaling has a single owner,
  // and body must keep overflow: visible !important so 1.5x transforms never clip at unscaled body height.
  assert.match(darkAdapt, /html\s*\{[^}]*overflow:\s*hidden\s*!important;/);
  assert.match(darkAdapt, /body\s*\{[^}]*overflow:\s*visible\s*!important;/);
  const mountRule = darkAdapt.slice(darkAdapt.indexOf('#wzyrm-mount {'), darkAdapt.indexOf('[data-wzyrm-ancestor'));
  assert.equal(mountRule.includes('width: 100% !important'), false);
  assert.equal(darkAdapt.includes('filter: invert'), false);

  const invertAdapt = capsuleAdaptCSS('dark', 'invert-dark');
  assert.equal(invertAdapt.includes('filter: invert(0.9) hue-rotate(180deg);'), true);
  assert.equal(invertAdapt.includes('filter: invert(1) hue-rotate(180deg);'), true);
});

test('measureCapsuleLayout fits wide fixed layouts (1140px in 252px) without right-edge crop and scales 1.5x cleanly', () => {
  const makeFixture = (w, h) => {
    const mountEl = { style: { transform: '', width: '', maxWidth: '' } };
    const innerEl = {
      scrollWidth: w,
      scrollHeight: h,
      getBoundingClientRect: () => ({ left: 0, top: 0, right: w, bottom: h, width: w, height: h })
    };
    const rootEl = {
      localName: 'figure',
      children: [],
      getBoundingClientRect: () => ({ left: 0, top: 0, right: w, bottom: h, width: w, height: h })
    };
    return { skeleton: { mountEl }, innerEl, rootEl };
  };

  // Fixed 1140x680 layout in a 252px (360px viewport) Fit frame: shrinks smoothly below 0.25 with zero crop.
  const f1 = makeFixture(1140, 680);
  const fitNarrow = measureCapsuleLayout(f1.skeleton, f1.innerEl, f1.rootEl, 252, 4800, 1);
  assert.equal(fitNarrow.empty, false);
  assert.ok(fitNarrow.scale < 0.25, `expected scale < 0.25, got ${fitNarrow.scale}`);
  assert.ok(1140 * fitNarrow.scale <= 252, `scaled width ${1140 * fitNarrow.scale} must fit inside 252px`);
  assert.equal(fitNarrow.width, 252);
  assert.equal(f1.skeleton.mountEl.style.width, '1140px');
  assert.equal(f1.skeleton.mountEl.style.maxWidth, 'none');

  // Same 1140x680 layout in Zoom 1.5x -> full 1712x1022 unclipped dimensions.
  const f2 = makeFixture(1140, 680);
  const zoomed = measureCapsuleLayout(f2.skeleton, f2.innerEl, f2.rootEl, 252, 4800, 1.5);
  assert.equal(zoomed.scale, 1.5);
  assert.equal(zoomed.width, 1712);
  assert.equal(zoomed.height, 1022);

  // Extreme 10000x400 mural hitting the 0.05 floor exposes horizontal scroll width (> 252) rather than cropping.
  const f3 = makeFixture(10000, 400);
  const extreme = measureCapsuleLayout(f3.skeleton, f3.innerEl, f3.rootEl, 252, 4800, 1);
  assert.equal(extreme.scale, 0.05);
  assert.equal(extreme.width, 502);
});

test('Reader saved-quote fallback locates figure-text highlights in saved plain text both initially and after refresh', () => {
  const savedText = 'Intro paragraph.\n\nA blue ink thread weaves through two interlocking lobes and curls back underneath.\n\nBody continues.';
  assert.equal(quoteExistsInSavedText(savedText, 'weaves through two interlocking lobes', 138), true);
  assert.equal(quoteExistsInSavedText(savedText, 'weaves through two interlocking lobes', 0), true);
  assert.equal(quoteExistsInSavedText(savedText, 'nonexistent removed sentence', 20), false);

  // When reopened in saved plain text, banner explains view and allows switching back to formatted Markdown.
  const inSaved = resolveReaderMatchBanner({
    hasHighlightQuery: false,
    hasQuote: true,
    quoteMissing: false,
    quoteInSavedText: true,
    viewingSavedText: true,
    matchStatus: 'idle',
    savedTextStatus: 'missing',
    canToggleSavedText: true
  });
  assert.equal(inSaved.visible, true);
  assert.equal(inSaved.dataStatus, 'saved-text');
  assert.equal(inSaved.toggleLabel, 'Show formatted Markdown');

  // If user manually switches back to Markdown where figure quote isn't shown, offer saved-text toggle instead of claiming removed.
  const toggledBack = resolveReaderMatchBanner({
    hasHighlightQuery: false,
    hasQuote: true,
    quoteMissing: true,
    quoteInSavedText: true,
    viewingSavedText: false,
    matchStatus: 'idle',
    savedTextStatus: 'missing',
    canToggleSavedText: true
  });
  assert.equal(toggledBack.visible, true);
  assert.equal(toggledBack.toggleLabel, 'Show saved text that matched');

  // When genuinely removed from both Markdown and saved text, report missing with no toggle.
  const trulyGone = resolveReaderMatchBanner({
    hasHighlightQuery: false,
    hasQuote: true,
    quoteMissing: true,
    quoteInSavedText: false,
    viewingSavedText: false,
    matchStatus: 'idle',
    savedTextStatus: 'missing',
    canToggleSavedText: true
  });
  assert.equal(trulyGone.visible, true);
  assert.equal(trulyGone.dataStatus, 'missing');
  assert.equal(trulyGone.toggleLabel, null);
});

test('article.ts and articleMediaController reconcile #wzyrm-capsule-* slots and bundle/style revisions', () => {
  const pageUrl = 'https://hatchery.build/blog/generating-retrieval-algorithms-at-test-time';
  const capUrl = `${pageUrl}#wzyrm-capsule-cap-1`;
  assert.equal(isInlineFigureUrl(capUrl), true);
  assert.equal(capsuleIdFromUrl(capUrl), 'cap-1');
  assert.equal(cleanExternalFigureUrl(capUrl), pageUrl);

  const md = `Intro paragraph.\n\n![Non-RLM setup](${capUrl})\n\n*Non-RLM: direct tools return raw rows.*\n`;
  const blocks = articleContent({ url: pageUrl, article_markdown: md }).blocks;

  // Satisfied by visual_bundle_url -> 0 omissions and does not request remote media hydration.
  const satisfiedLink = {
    id: 'lk-1',
    url: pageUrl,
    status: 'ready',
    media_hydrated: false,
    article_markdown: md,
    visual_bundle_url: '/api/v1/blobs/bundle1',
    visual_style_url: '/api/v1/blobs/style1',
    archive_version: 2,
    capture_mode: 'static'
  };
  assert.equal(articleNeedsMediaHydration(satisfiedLink), false);
  assert.deepEqual(articleOmissions(satisfiedLink, blocks), []);

  // Missing bundle -> honest svg_failed omission.
  const missingBundle = articleOmissions({ ...satisfiedLink, visual_bundle_url: '' }, blocks);
  assert.equal(missingBundle.length, 1);
  assert.equal(missingBundle[0].kind, 'svg_failed');
  assert.equal(missingBundle[0].reason, 'archived_asset_missing');

  // Runtime capsule failure -> honest svg_failed omission.
  const failedCap = articleOmissions(satisfiedLink, blocks, undefined, new Set(['cap-1']));
  assert.equal(failedCap.length, 1);
  assert.equal(failedCap[0].kind, 'svg_failed');

  // CSS-only refresh changes articleContentRevision immediately.
  const rev1 = articleContentRevision(satisfiedLink);
  const rev2 = articleContentRevision({ ...satisfiedLink, visual_style_url: '/api/v1/blobs/style2' });
  const rev3 = articleContentRevision({ ...satisfiedLink, visual_bundle_url: '/api/v1/blobs/bundle2' });
  assert.notEqual(rev1, rev2);
  assert.notEqual(rev1, rev3);
});

test('ArticleCapsule, ReaderModal, ItemCard, FigureZoomModal & App.svelte obey locked security, parity & LOC guardrails', () => {
  const root = resolve(import.meta.dirname, '..');
  const capsuleSrc = readFileSync(resolve(root, 'src/components/ArticleCapsule.svelte'), 'utf8');
  const readerSrc = readFileSync(resolve(root, 'src/components/ReaderModal.svelte'), 'utf8');
  const itemCardSrc = readFileSync(resolve(root, 'src/components/ItemCard.svelte'), 'utf8');
  const zoomSrc = readFileSync(resolve(root, 'src/components/FigureZoomModal.svelte'), 'utf8');
  const richSrc = readFileSync(resolve(root, 'src/components/RichText.svelte'), 'utf8');

  // Anti-slop + zero-{@html} checks on ArticleCapsule.
  assert.equal(capsuleSrc.includes('{@html'), false);
  assert.equal(/transition(?:-all|\s*:\s*all)\b/.test(capsuleSrc), false);
  assert.equal(/#[0-9a-fA-F]{3,8}\b/.test(capsuleSrc.replace(/<script[\s\S]*?<\/script>/g, '')), false);

  // Strict sandbox attribute: allow-same-origin ONLY, never allow-scripts.
  assert.equal(capsuleSrc.includes('sandbox="allow-same-origin"'), true);
  assert.equal(capsuleSrc.includes('allow-scripts'), false);
  assert.equal(capsuleSrc.includes('referrerpolicy="no-referrer"'), true);
  assert.equal(capsuleSrc.includes('style:color-scheme={effectiveAppearance}'), true);
  assert.equal(capsuleSrc.includes('data-search-ignore'), true);

  // Labeled Refresh in BOTH ReaderModal and inline expanded ItemCard.
  assert.equal(readerSrc.includes('data-reader-refresh'), true);
  assert.equal(readerSrc.includes("'Refresh'"), true);
  assert.equal(readerSrc.includes('visualBundleUrl={activeLink.visual_bundle_url}'), true);

  assert.equal(itemCardSrc.includes('data-inline-refresh'), true);
  assert.equal(itemCardSrc.includes("'Refresh'"), true);
  assert.equal(itemCardSrc.includes('visualBundleUrl={lk.visual_bundle_url}'), true);
  assert.equal(itemCardSrc.includes('onRefreshArticle='), true);

  // Zoom modal exposes Auto/Light/Dark toggle with pure light/dark surface tokens while preserving legacy mat hint.
  assert.equal(zoomSrc.includes('data-capsule-theme-toggle'), true);
  assert.equal(zoomSrc.includes('data-capsule-stage-surface'), true);
  assert.equal(zoomSrc.includes('var(--media-light)'), true);
  assert.equal(zoomSrc.includes('var(--bg-media)'), true);
  assert.equal(zoomSrc.includes('data-figure-mat-hint'), true);

  // RichText integrates ArticleCapsule and wraps long inline <code> tokens without overflowing narrow viewports.
  assert.equal(richSrc.includes('<ArticleCapsule'), true);
  assert.match(richSrc, /code\s*\{[^}]*overflow-wrap:\s*anywhere;/);

  // ReaderModal keeps Refresh labeled and Close reachable on narrow mobile viewports (hides secondary copy/source labels below sm:).
  assert.equal(readerSrc.includes('<span class="hidden sm:inline">{representation?.copyLabel'), true);
  assert.equal(readerSrc.includes('<span class="hidden sm:inline">Source</span>'), true);
  assert.equal(readerSrc.includes('aria-label="Close reader"'), true);

  // FigureZoomModal wraps/compacts toolbar actions cleanly on narrow mobile viewports.
  assert.match(zoomSrc, /@media\s*\(max-width:\s*480px\)/);
  assert.equal(zoomSrc.includes('action-label-desktop'), true);

  // App.svelte strict LOC guardrail (<= 8221).
  const appLines = readFileSync(resolve(root, 'src/App.svelte'), 'utf8').split('\n').length - 1;
  assert.ok(appLines <= 8221, `App.svelte grew beyond 8221 LOC (${appLines})`);
});
