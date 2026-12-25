import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';

import {
  CAPSULE_CSP,
  CAPSULE_SRCDOC,
  capsuleAdaptCSS,
  isSafeCapsuleId,
  isTrustedHubPath,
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
  isInlineFigureUrl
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
  assert.equal(clean.includes('color-mix(in srgb, var(--ink) 14%, var(--bg))'), true);
  assert.equal(clean.includes('url(#_R_5mb_)'), true);

  const inlineDirty =
    'grid-area: root; background: url(https://evil.example/p.gif); position: fixed; min-height: 100vh; fill: url(#grad-1);';
  const inlineClean = sanitizeInlineStyleValue(inlineDirty);
  assert.equal(inlineClean.includes('grid-area: root'), true);
  assert.equal(inlineClean.includes('evil.example'), false);
  assert.equal(/position\s*:\s*fixed/i.test(inlineClean), false);
  assert.equal(/\bvh\b/i.test(inlineClean), false);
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
  assert.equal(isTrustedHubPath('https://evil.example/api/v1/blobs/deadbeef'), false);
  assert.equal(isTrustedHubPath('javascript:alert(1)'), false);
  assert.equal(isTrustedHubPath('data:text/html,<script>alert(1)</script>'), false);
  assert.equal(isTrustedHubPath('/api/v1/items'), false);
});

test('capsule adapt CSS neutralizes full-bleed negative margins and scrollbar-gutter', () => {
  const darkAdapt = capsuleAdaptCSS('dark', 'none');
  assert.equal(darkAdapt.includes('scrollbar-gutter: auto !important;'), true);
  assert.equal(darkAdapt.includes('margin-inline: auto !important;'), true);
  assert.equal(darkAdapt.includes('margin-block: 0 !important;'), true);
  assert.equal(darkAdapt.includes('display: flow-root !important;'), true);
  assert.equal(darkAdapt.includes('filter: invert'), false);

  const invertAdapt = capsuleAdaptCSS('dark', 'invert-dark');
  assert.equal(invertAdapt.includes('filter: invert(0.9) hue-rotate(180deg);'), true);
  assert.equal(invertAdapt.includes('filter: invert(1) hue-rotate(180deg);'), true);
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

  // Zoom modal exposes Auto/Light/Dark toggle for capsules while preserving legacy mat hint.
  assert.equal(zoomSrc.includes('data-capsule-theme-toggle'), true);
  assert.equal(zoomSrc.includes('data-figure-mat-hint'), true);

  // RichText integrates ArticleCapsule.
  assert.equal(richSrc.includes('<ArticleCapsule'), true);

  // App.svelte strict LOC guardrail (<= 8221).
  const appLines = readFileSync(resolve(root, 'src/App.svelte'), 'utf8').split('\n').length - 1;
  assert.ok(appLines <= 8221, `App.svelte grew beyond 8221 LOC (${appLines})`);
});
