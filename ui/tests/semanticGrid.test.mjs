import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  cellRect,
  clampCamera,
  classifyRelatedItems,
  computeAffinityArcs,
  computeGridMetrics,
  computeIslandLabels,
  computeTerritoryGeometry,
  contrastRatio,
  filterSemanticCells,
  findNeighborCell,
  fitCamera,
  fitTopicCamera,
  focusCellCamera,
  formatZoomMultiplier,
  generateMiniWaveform,
  generateTextSkeleton,
  getTopicColorToken,
  isEditableTarget,
  isGenericMediaLabel,
  islandLabelOpacity,
  lodTierForZoom,
  panCamera,
  parseCssColor,
  parseHexColor,
  reframeCameraOnResize,
  relativeLuminance,
  resolveSemanticGridPalette,
  resolveTileCopy,
  scaledCellRect,
  scaleMetrics,
  stepZoomMultiplier,
  summarizePostItems,
  visibleCellsForViewport,
  zoomAroundPoint,
  zoomBounds,
  zoomMultiplier
} from '../src/lib/semanticGrid.ts';

function makeCell(overrides) {
  const id = overrides.item_id ?? 'item-1';
  return {
    item_id: id,
    col: 0,
    row: 0,
    topic_id: 'topic-a',
    title: 'Note',
    full_title: 'Sample Note',
    excerpt: 'Sample excerpt body',
    kind: 'note',
    related: [],
    item: {
      id,
      seq: 1,
      channel_id: 'ch-1',
      channel_slug: 'general',
      author_kind: 'user',
      author_name: 'alex',
      body: 'Sample excerpt body',
      pinned: false,
      created_at: '2026-01-01T12:00:00Z',
      updated_at: '2026-01-01T12:00:00Z',
      tags: [],
      attachments: [],
      links: []
    },
    ...overrides
  };
}

function makeTopic(overrides) {
  return {
    id: 'topic-a',
    label: 'Systems',
    summary: 'Notes about systems design.',
    terms: ['architecture', 'cache'],
    color_slot: 0,
    count: 2,
    centroid: { col: 0.5, row: 0.5 },
    anchor: { col: 0, row: 0 },
    bounds: { min_col: 0, max_col: 1, min_row: 0, max_row: 1 },
    ...overrides
  };
}

test('palette tokens meet WCAG AA/AAA contrast across all 5 built-in themes, 10 slots, and resting/hovered/selected states', () => {
  const themes = ['light', 'paper', 'mono', 'dark', 'charcoal'];
  for (const theme of themes) {
    for (let slot = 0; slot < 10; slot++) {
      const tok = getTopicColorToken(slot, theme);
      assert.ok(
        contrastRatio(tok.surface, tok.ink) >= 7.0,
        `${theme}[${slot}] resting primary ink contrast too low (${contrastRatio(tok.surface, tok.ink).toFixed(2)})`
      );
      assert.ok(
        contrastRatio(tok.surface, tok.inkMuted) >= 4.5,
        `${theme}[${slot}] resting muted ink contrast too low (${contrastRatio(tok.surface, tok.inkMuted).toFixed(2)})`
      );
      assert.ok(
        contrastRatio(tok.surfaceHover, tok.ink) >= 7.0,
        `${theme}[${slot}] hovered primary ink contrast too low (${contrastRatio(tok.surfaceHover, tok.ink).toFixed(2)})`
      );
      assert.ok(
        contrastRatio(tok.surfaceHover, tok.inkMuted) >= 4.5,
        `${theme}[${slot}] hovered muted ink contrast too low (${contrastRatio(tok.surfaceHover, tok.inkMuted).toFixed(2)})`
      );
      assert.ok(
        contrastRatio(tok.selectedBg, tok.selectedInk) >= 7.0,
        `${theme}[${slot}] selected ink contrast too low (${contrastRatio(tok.selectedBg, tok.selectedInk).toFixed(2)})`
      );
      assert.ok(
        contrastRatio(tok.selectedBg, tok.selectedMuted) >= 4.5,
        `${theme}[${slot}] selected muted ink contrast too low (${contrastRatio(tok.selectedBg, tok.selectedMuted).toFixed(2)})`
      );
      if (theme === 'dark' || theme === 'charcoal') {
        assert.ok(
          relativeLuminance(tok.selectedBg) < 0.14,
          `${theme}[${slot}] selectedBg (${tok.selectedBg}) must stay dark, not blinding white`
        );
      } else {
        assert.ok(
          relativeLuminance(tok.selectedBg) > 0.65,
          `${theme}[${slot}] selectedBg (${tok.selectedBg}) must stay calm light surface, not inverted black`
        );
      }
      if (theme === 'mono') {
        for (const hex of [tok.swatch, tok.surface, tok.surfaceHover, tok.contour, tok.ink, tok.inkMuted, tok.selectedBg, tok.selectedInk, tok.selectedMuted, tok.selectedBorder]) {
          const rgb = parseHexColor(hex);
          assert.ok(rgb, `mono token ${hex} should be valid hex`);
          assert.equal(rgb[0], rgb[1]);
          assert.equal(rgb[1], rgb[2]);
        }
      }
    }
  }
});

test('color perspective mode adopts valid dominant hex while keeping >=7:1 primary and >=4.5:1 muted contrast across rest/hover/selected extremes', () => {
  const themes = ['light', 'paper', 'mono', 'dark', 'charcoal'];
  for (const hex of ['#ffffff', '#000000', '#ffff00', '#e4572e', '#1c6ea4']) {
    for (const theme of themes) {
      const tok = getTopicColorToken(2, theme, hex, true);
      assert.equal(tok.swatch.toLowerCase(), hex);
      assert.ok(
        contrastRatio(tok.surface, tok.ink) >= 7.0,
        `resting primary contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.surface, tok.ink).toFixed(2)}`
      );
      assert.ok(
        contrastRatio(tok.surfaceHover, tok.ink) >= 7.0,
        `hovered primary contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.surfaceHover, tok.ink).toFixed(2)}`
      );
      assert.ok(
        contrastRatio(tok.surface, tok.inkMuted) >= 4.5,
        `resting muted contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.surface, tok.inkMuted).toFixed(2)}`
      );
      assert.ok(
        contrastRatio(tok.surfaceHover, tok.inkMuted) >= 4.5,
        `hovered muted contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.surfaceHover, tok.inkMuted).toFixed(2)}`
      );
      assert.ok(
        contrastRatio(tok.selectedBg, tok.selectedInk) >= 7.0,
        `selected primary contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.selectedBg, tok.selectedInk).toFixed(2)}`
      );
      assert.ok(
        contrastRatio(tok.selectedBg, tok.selectedMuted) >= 4.5,
        `selected muted contrast failed for ${hex} on ${theme}: ${contrastRatio(tok.selectedBg, tok.selectedMuted).toFixed(2)}`
      );
    }
  }
  const fallback = getTopicColorToken(-3, 'dark', 'not-a-color', true);
  assert.equal(fallback.slot, 7);
  assert.ok(parseHexColor(fallback.swatch));
});

test('CSS-driven Semantic Grid palette resolves custom themes, parses CSS color formats, guards contrast, and caches slots', () => {
  const makeStyle = (map) => ({
    getPropertyValue: (prop) => map[prop] ?? ''
  });

  // CSS color parsing covers hex, 8-digit hex, rgb/rgba legacy and space-slash syntax, and rejects keywords/garbage.
  assert.equal(parseCssColor('#abc'), '#aabbcc');
  assert.equal(parseCssColor('rgb(16, 32, 48)'), '#102030');
  assert.equal(parseCssColor('rgba(255, 255, 255, 0.5)', '#000000'), '#808080');
  assert.equal(parseCssColor('rgb(100% 0% 0% / 50%)', '#000000'), '#800000');
  assert.equal(parseCssColor('currentColor'), null);
  assert.equal(parseCssColor('auto'), null);
  assert.equal(parseCssColor('not-a-color'), null);

  // Custom dark terminal green theme under data-theme="dark".
  const terminalPalette = resolveSemanticGridPalette('dark', makeStyle({
    '--sg-canvas': '#08160e',
    '--sg-ink': '#d8ffe6',
    '--sg-muted': '#6ea884',
    '--sg-selected-bg': '#102b1c',
    '--sg-selected-ink': '#e6fff0',
    '--sg-selected-muted': '#8acba0',
    '--sg-hue-0': '#00e676',
    '--sg-hue-1': 'rgb(56, 217, 169)',
    '--sg-wash-strength': '0.1',
    '--sg-hover-strength': '0.18',
    '--sg-territory-strength': '0.05',
    '--sg-contour-strength': '0.6',
    '--sg-affinity': '#33ff88'
  }), { isCustomTheme: true });

  assert.equal(terminalPalette.dark, true);
  assert.equal(terminalPalette.mono, false);
  assert.equal(terminalPalette.canvas, '#08160e');
  assert.equal(terminalPalette.affinity, '#33ff88');

  const slot0 = getTopicColorToken(0, terminalPalette);
  const slot0Cached = getTopicColorToken(0, terminalPalette);
  assert.equal(slot0, slot0Cached, 'repeated lookup on same palette revision must hit slot cache');
  assert.equal(slot0.swatch, '#00e676');
  assert.equal(slot0.affinityStroke, '#33ff88');
  assert.ok(contrastRatio(slot0.surface, slot0.ink) >= 7.0);
  assert.ok(contrastRatio(slot0.surfaceHover, slot0.ink) >= 7.0);
  assert.ok(contrastRatio(slot0.surface, slot0.inkMuted) >= 4.5);
  assert.ok(contrastRatio(slot0.surfaceHover, slot0.inkMuted) >= 4.5);
  assert.ok(contrastRatio(slot0.selectedBg, slot0.selectedInk) >= 7.0);
  assert.ok(contrastRatio(slot0.selectedBg, slot0.selectedMuted) >= 4.5);

  // Custom monochrome theme under base light appearance stays purely achromatic.
  const customMono = resolveSemanticGridPalette('light', makeStyle({
    '--sg-canvas': '#f4f4f4',
    '--sg-ink': '#141414',
    '--sg-muted': '#4d4d4d',
    '--sg-selected-bg': '#e0e0e0',
    '--sg-selected-ink': '#111111',
    '--sg-selected-muted': '#444444',
    '--sg-hue-0': '#222222',
    '--sg-hue-1': '#555555',
    '--sg-affinity': '#333333'
  }), { isCustomTheme: true });

  const monoSlot0 = getTopicColorToken(0, customMono);
  for (const hex of [monoSlot0.swatch, monoSlot0.surface, monoSlot0.surfaceHover, monoSlot0.contour, monoSlot0.territoryFill, monoSlot0.ink, monoSlot0.inkMuted, monoSlot0.selectedBg, monoSlot0.affinityStroke]) {
    const rgb = parseHexColor(hex);
    assert.ok(rgb, `custom mono hex ${hex} should parse`);
    assert.equal(rgb[0], rgb[1]);
    assert.equal(rgb[1], rgb[2]);
  }
  assert.ok(contrastRatio(monoSlot0.surfaceHover, monoSlot0.ink) >= 7.0);
  assert.ok(contrastRatio(monoSlot0.surfaceHover, monoSlot0.inkMuted) >= 4.5);
});

test('camera fit handles 0, 1, 2, and zero-viewport grids without NaN or Infinity', () => {
  const empty = computeGridMetrics(0, 0, 0);
  const fitEmpty = fitCamera(empty, { width: 1200, height: 800 });
  assert.deepEqual(fitEmpty, { camera: { tx: 0, ty: 0, scale: 1 }, baseScale: 1 });

  const one = computeGridMetrics(1, 1, 1);
  const fitZeroVp = fitCamera(one, { width: 0, height: 0 });
  assert.ok(Number.isFinite(fitZeroVp.camera.tx) && Number.isFinite(fitZeroVp.camera.scale));

  const fitOne = fitCamera(one, { width: 1200, height: 800 });
  assert.ok(fitOne.baseScale > 0 && fitOne.baseScale <= 1.45);
  assert.ok(Number.isFinite(fitOne.camera.tx) && Number.isFinite(fitOne.camera.ty));

  const two = computeGridMetrics(2, 1, 2);
  const fitTwo = fitCamera(two, { width: 1000, height: 700 });
  assert.ok(fitTwo.baseScale > 0 && fitTwo.baseScale <= 1.45);
});

test('zoomAroundPoint preserves world coordinate under anchor and clamps to zoom bounds', () => {
  const metrics = computeGridMetrics(8, 7, 56);
  const viewport = { width: 1100, height: 720 };
  const { camera, baseScale } = fitCamera(metrics, viewport);
  const anchor = { x: 420, y: 310 };

  const worldBeforeX = (anchor.x - camera.tx) / camera.scale;
  const worldBeforeY = (anchor.y - camera.ty) / camera.scale;

  const zoomed = zoomAroundPoint(camera, baseScale * 2.2, anchor.x, anchor.y, metrics, viewport, baseScale);
  const worldAfterX = (anchor.x - zoomed.tx) / zoomed.scale;
  const worldAfterY = (anchor.y - zoomed.ty) / zoomed.scale;

  assert.ok(Math.abs(zoomed.scale - baseScale * 2.2) < 1e-6);
  assert.ok(Math.abs(worldAfterX - worldBeforeX) < 1e-3);
  assert.ok(Math.abs(worldAfterY - worldBeforeY) < 1e-3);

  const bounds = zoomBounds(baseScale);
  const tooHigh = zoomAroundPoint(camera, 999, anchor.x, anchor.y, metrics, viewport, baseScale);
  assert.equal(tooHigh.scale, bounds.maxScale);
  const tooLow = zoomAroundPoint(camera, 0.001, anchor.x, anchor.y, metrics, viewport, baseScale);
  assert.equal(tooLow.scale, bounds.minScale);
});

test('fitTopicCamera centers topic bounds comfortably inside viewport', () => {
  const metrics = computeGridMetrics(8, 7, 56);
  const viewport = { width: 1000, height: 700 };
  const { baseScale } = fitCamera(metrics, viewport);
  const topicBounds = { min_col: 4, max_col: 6, min_row: 3, max_row: 5 };
  const cam = fitTopicCamera(topicBounds, metrics, viewport, baseScale);

  assert.ok(cam.scale >= baseScale);
  const tl = cellRect(topicBounds.min_col, topicBounds.min_row, metrics);
  const br = cellRect(topicBounds.max_col, topicBounds.max_row, metrics);
  const left = tl.x * cam.scale + cam.tx;
  const top = tl.y * cam.scale + cam.ty;
  const right = (br.x + br.width) * cam.scale + cam.tx;
  const bottom = (br.y + br.height) * cam.scale + cam.ty;

  assert.ok(left >= 0 && top >= 0);
  assert.ok(right <= viewport.width + 1 && bottom <= viewport.height + 1);
});

test('focusCellCamera stays steady inside safe zone and glides minimally when offscreen', () => {
  const metrics = computeGridMetrics(8, 7, 56);
  const viewport = { width: 900, height: 600 };
  const { camera, baseScale } = fitCamera(metrics, viewport);
  const zoomed = zoomAroundPoint(camera, baseScale * 2.5, 100, 100, metrics, viewport, baseScale);

  // Far corner cell (7, 6) should be off-screen at top-left zoom.
  const focused = focusCellCamera({ col: 7, row: 6 }, zoomed, metrics, viewport, false);
  const box = cellRect(7, 6, metrics);
  const screenRight = (box.x + box.width) * focused.scale + focused.tx;
  const screenBottom = (box.y + box.height) * focused.scale + focused.ty;
  assert.ok(screenRight <= viewport.width);
  assert.ok(screenBottom <= viewport.height);

  // Calling again when cell is already comfortably visible should be a no-op.
  const steady = focusCellCamera({ col: 7, row: 6 }, focused, metrics, viewport, false);
  assert.deepEqual(steady, focused);

  // Panning extreme distances clamps cleanly without NaN.
  const clamped = panCamera(zoomed, 99999, -99999, metrics, viewport);
  assert.deepEqual(clamped, clampCamera(clamped, metrics, viewport));
});

test('LOD tiers, zoom stepping, formatting, and island label opacity behave cleanly', () => {
  assert.equal(lodTierForZoom(1.0, 120, 56), 1);
  assert.equal(lodTierForZoom(1.5, 180, 56), 2);
  assert.equal(lodTierForZoom(2.5, 300, 56), 3);
  // Tiny 2-item grid promotes LOD when cards are spacious.
  assert.equal(lodTierForZoom(1.0, 220, 2), 2);
  assert.equal(lodTierForZoom(1.0, 280, 1), 3);

  assert.equal(stepZoomMultiplier(1, 1), 2);
  assert.equal(stepZoomMultiplier(2, 1), 3);
  assert.equal(stepZoomMultiplier(3, 1), 3);
  assert.equal(stepZoomMultiplier(3, -1), 2);
  assert.equal(stepZoomMultiplier(2, -1), 1);
  assert.equal(stepZoomMultiplier(1, -1), 1);

  assert.equal(formatZoomMultiplier(1.02), '1×');
  assert.equal(formatZoomMultiplier(2.0), '2×');
  assert.equal(formatZoomMultiplier(1.54), '1.5×');
  assert.equal(zoomMultiplier(2, 1), 2);

  assert.equal(islandLabelOpacity(1.0), 1);
  assert.ok(islandLabelOpacity(1.28) > 0 && islandLabelOpacity(1.28) < 1);
  assert.equal(islandLabelOpacity(1.45), 0);
  assert.equal(islandLabelOpacity(2.0), 0);
});

test('territory contours produce inter-cluster edges only between distinct clusters and handle pinch vertices', () => {
  const metrics = computeGridMetrics(2, 2, 4);
  // Checkerboard pinch: topic A at (0,0) and (1,1); topic B at (1,0) and (0,1).
  const cells = [
    { col: 0, row: 0, topic_id: 'a' },
    { col: 1, row: 1, topic_id: 'a' },
    { col: 1, row: 0, topic_id: 'b' },
    { col: 0, row: 1, topic_id: 'b' }
  ];
  const { contours, boundaries } = computeTerritoryGeometry(cells, metrics);

  // All 4 interior edges are inter-cluster boundaries.
  assert.equal(boundaries.length, 4);
  // Topic A has 2 separate non-crossing loops despite touching at center pinch vertex.
  assert.equal(contours.get('a')?.paths.length, 2);
  assert.equal(contours.get('b')?.paths.length, 2);

  // Single uniform 2x2 block has 0 inter-cluster boundaries and 1 outer contour loop.
  const uniform = cells.map((c) => ({ ...c, topic_id: 'a' }));
  const uniGeom = computeTerritoryGeometry(uniform, metrics);
  assert.equal(uniGeom.boundaries.length, 0);
  assert.equal(uniGeom.contours.get('a')?.paths.length, 1);
});

test('2D keyboard neighbor navigation walks cardinal cells, skips holes, and prioritizes active filter', () => {
  const c00 = makeCell({ item_id: 'c00', col: 0, row: 0, topic_id: 'a' });
  const c20 = makeCell({ item_id: 'c20', col: 2, row: 0, topic_id: 'a' }); // hole at (1,0)
  const c01 = makeCell({ item_id: 'c01', col: 0, row: 1, topic_id: 'b' });
  const c11 = makeCell({ item_id: 'c11', col: 1, row: 1, topic_id: 'b' });
  const c21 = makeCell({ item_id: 'c21', col: 2, row: 1, topic_id: 'a' });
  const all = [c00, c20, c01, c11, c21];

  // Skips empty slot (1,0) cleanly to reach (2,0).
  assert.equal(findNeighborCell(c00, 'right', all)?.item_id, 'c20');
  assert.equal(findNeighborCell(c20, 'left', all)?.item_id, 'c00');
  assert.equal(findNeighborCell(c00, 'down', all)?.item_id, 'c01');
  assert.equal(findNeighborCell(c01, 'up', all)?.item_id, 'c00');

  // With filter active on topic 'a', pressing down from (0,0) prefers matching cell (2,1) over dimmed (0,1).
  const matching = new Set(['c00', 'c20', 'c21']);
  assert.equal(findNeighborCell(c00, 'down', all, matching)?.item_id, 'c21');

  // Null current picks first matching cell.
  assert.equal(findNeighborCell(null, 'right', all, new Set(['c11']))?.item_id, 'c11');
});

test('search & topic filtering and related-item outside-filter detection work together', () => {
  const tA = makeTopic({ id: 'a', label: 'Audio', terms: ['synth', 'drum'] });
  const tB = makeTopic({ id: 'b', label: 'Design', terms: ['figma', 'grid'], anchor: { col: 0, row: 1 } });
  const c1 = makeCell({
    item_id: 'i1',
    col: 0,
    row: 0,
    topic_id: 'a',
    title: 'Kick loop',
    full_title: 'Analog kick drum loop',
    excerpt: '124 bpm warm sub',
    related: [
      { item_id: 'i2', title: 'Hihat groove', topic_id: 'a', score: 0.91 },
      { item_id: 'i3', title: 'Typography grid', topic_id: 'b', score: 0.64 }
    ]
  });
  const c2 = makeCell({
    item_id: 'i2',
    col: 1,
    row: 0,
    topic_id: 'a',
    title: 'Hihat',
    full_title: 'Hihat groove',
    excerpt: 'Crisp percussion sample'
  });
  const c3 = makeCell({
    item_id: 'i3',
    col: 0,
    row: 1,
    topic_id: 'b',
    title: 'Type grid',
    full_title: 'Typography grid',
    excerpt: 'Swiss editorial layout'
  });

  const cells = [c1, c2, c3];
  const topics = [tA, tB];
  const byId = new Map(cells.map((c) => [c.item_id, c]));
  const topicById = new Map(topics.map((t) => [t.id, t]));

  // Topic filter 'a' hides i3 -> related i3 must be marked outsideFilter & crossCluster.
  const filteredTopic = filterSemanticCells(cells, topics, { topicId: 'a', query: '' });
  assert.equal(filteredTopic.matchCount, 2);
  assert.equal(filteredTopic.hasFilter, true);

  const relTopic = classifyRelatedItems(c1, byId, topicById, filteredTopic.matchingIds, filteredTopic.hasFilter);
  assert.equal(relTopic.length, 2);
  assert.equal(relTopic[0].outsideFilter, false);
  assert.equal(relTopic[0].crossCluster, false);
  assert.equal(relTopic[1].outsideFilter, true);
  assert.equal(relTopic[1].crossCluster, true);

  // Multi-token search query matches across fields and marks unmatched related items as outsideFilter.
  const filteredQuery = filterSemanticCells(cells, topics, { topicId: null, query: 'analog 124' });
  assert.deepEqual([...filteredQuery.matchingIds], ['i1']);
  assert.equal(filteredQuery.topicMatchCounts.get('a'), 1);
  assert.equal(filteredQuery.topicMatchCounts.get('b'), 0);

  const relQuery = classifyRelatedItems(c1, byId, topicById, filteredQuery.matchingIds, filteredQuery.hasFilter);
  assert.equal(relQuery[0].outsideFilter, true);
  assert.equal(relQuery[1].outsideFilter, true);

  // Spatial affinity arcs dock cleanly on cell borders (never over body text) and reflect outsideFilter/crossCluster.
  const metrics = computeGridMetrics(2, 2, 3);
  const arcs = computeAffinityArcs(c1, byId, metrics, filteredTopic.matchingIds, filteredTopic.hasFilter);
  assert.equal(arcs.length, 2);
  assert.match(arcs[0].path, /^M .* Q .* /);
  assert.equal(arcs[0].outsideFilter, false);
  assert.equal(arcs[1].outsideFilter, true);
  assert.equal(arcs[1].crossCluster, true);

  const onBorder = (px, py, box) => {
    const eps = 1e-4;
    const onVertical = (Math.abs(px - box.x) < eps || Math.abs(px - (box.x + box.width)) < eps) &&
      py >= box.y - eps && py <= box.y + box.height + eps;
    const onHorizontal = (Math.abs(py - box.y) < eps || Math.abs(py - (box.y + box.height)) < eps) &&
      px >= box.x - eps && px <= box.x + box.width + eps;
    return onVertical || onHorizontal;
  };
  const srcBox = cellRect(c1.col, c1.row, metrics);
  const dst0Box = cellRect(c2.col, c2.row, metrics);
  const dst1Box = cellRect(c3.col, c3.row, metrics);
  assert.equal(onBorder(arcs[0].x1, arcs[0].y1, srcBox), true, 'arc 0 start must dock on source cell border');
  assert.equal(onBorder(arcs[0].x2, arcs[0].y2, dst0Box), true, 'arc 0 end must dock on target cell border');
  assert.equal(onBorder(arcs[1].x1, arcs[1].y1, srcBox), true, 'arc 1 start must dock on source cell border');
  assert.equal(onBorder(arcs[1].x2, arcs[1].y2, dst1Box), true, 'arc 1 end must dock on target cell border');

  // Island labels place without overlapping and omit single-topic clutter.
  const labels = computeIslandLabels(topics, metrics);
  assert.equal(labels.length, 2);
  assert.equal(computeIslandLabels([tA], metrics).length, 0);
  const dense = computeGridMetrics(6, 4, 23);
  const phone = fitCamera(dense, { width: 390, height: 510 }, 22);
  assert.deepEqual(computeIslandLabels(topics, dense, phone.baseScale), []);
  const desktop = computeIslandLabels(topics, dense, .7);
  assert.equal(desktop.length, 2);
  for (const label of desktop) {
    assert.ok(label.x - label.maxWidth / 2 >= 0);
    assert.ok(label.x + label.maxWidth / 2 <= dense.worldWidth * .7);
    assert.ok(label.maxWidth <= dense.cellWidth * .7 - 7);
  }
});

test('skeleton lines, mini waveforms, and editable-target guards are deterministic and safe', () => {
  const s1 = generateTextSkeleton('abc', 'code');
  const s2 = generateTextSkeleton('abc', 'code');
  assert.deepEqual(s1, s2);
  assert.ok(s1.some((line) => line.indent > 0));

  const w1 = generateMiniWaveform('track-1', undefined, 20);
  const w2 = generateMiniWaveform('track-1', undefined, 20);
  assert.deepEqual(w1, w2);
  assert.equal(w1.length, 20);
  assert.ok(w1.every((v) => v >= 0.14 && v <= 1));

  assert.equal(isEditableTarget({ tagName: 'INPUT' }), true);
  assert.equal(isEditableTarget({ tagName: 'TEXTAREA' }), true);
  assert.equal(isEditableTarget({ tagName: 'DIV', isContentEditable: true }), true);
  assert.equal(isEditableTarget({ tagName: 'BUTTON', isContentEditable: false }), false);
  assert.equal(isEditableTarget(null), false);
});

test('reframeCameraOnResize smoothly refits at 1x and keeps zoomed selected cells unobstructed when inspector opens', () => {
  const metrics = computeGridMetrics(6, 5, 30);
  const fullVp = { width: 1120, height: 760 };
  const narrowedVp = { width: 784, height: 760 }; // 336px Detail panel opened
  const initial = fitCamera(metrics, fullVp, 22);

  // At 1x Fit, opening inspector refits the entire map smoothly without clipping the right edge.
  const refit = reframeCameraOnResize(initial.camera, fullVp, narrowedVp, metrics, initial.baseScale, {
    userMovedCamera: false,
    selectedCell: { col: 5, row: 2 }
  });
  assert.equal(refit.shouldAnimate, true);
  const rightMost = cellRect(5, 2, metrics);
  assert.ok((rightMost.x + rightMost.width) * refit.camera.scale + refit.camera.tx <= narrowedVp.width);

  // When zoomed in and selecting a right-edge cell, opening inspector glides it inside narrowedVp cleanly.
  const zoomed = zoomAroundPoint(initial.camera, initial.baseScale * 1.8, 950, 380, metrics, fullVp, initial.baseScale);
  const reframed = reframeCameraOnResize(zoomed, fullVp, narrowedVp, metrics, initial.baseScale, {
    userMovedCamera: true,
    selectedCell: { col: 5, row: 2 }
  });
  assert.equal(reframed.shouldAnimate, true);
  const selLeft = rightMost.x * reframed.camera.scale + reframed.camera.tx;
  const selRight = (rightMost.x + rightMost.width) * reframed.camera.scale + reframed.camera.tx;
  assert.ok(selLeft >= 0 && selRight <= narrowedVp.width + 1);
});

test('summarizePostItems classifies multi-image, multi-audio, mixed, multi-link, and single posts cleanly', () => {
  const mkAtt = (id, kind) => ({ id, kind, filename: `${id}.${kind}` });

  const fourImages = summarizePostItems({
    attachments: [mkAtt('1', 'image'), mkAtt('2', 'image'), mkAtt('3', 'image'), mkAtt('4', 'image')],
    links: []
  });
  assert.equal(fourImages.isMulti, true);
  assert.equal(fourImages.count, 4);
  assert.equal(fourImages.icon, 'image');
  assert.equal(fourImages.label, '4 images');

  const threeAudio = summarizePostItems({
    attachments: [mkAtt('1', 'audio'), mkAtt('2', 'audio'), mkAtt('3', 'audio')],
    links: []
  });
  assert.equal(threeAudio.isMulti, true);
  assert.equal(threeAudio.count, 3);
  assert.equal(threeAudio.icon, 'waveform');
  assert.equal(threeAudio.label, '3 audio files');

  const mixed = summarizePostItems({
    attachments: [mkAtt('1', 'image'), mkAtt('2', 'document')],
    links: []
  });
  assert.equal(mixed.isMulti, true);
  assert.equal(mixed.count, 2);
  assert.equal(mixed.icon, 'layers');
  assert.equal(mixed.detailLabel, '1 image, 1 file');

  const multiLinks = summarizePostItems({
    attachments: [],
    links: [{ url: 'https://a.example' }, { url: 'https://b.example' }]
  });
  assert.equal(multiLinks.isMulti, true);
  assert.equal(multiLinks.count, 2);
  assert.equal(multiLinks.icon, 'link');

  const single = summarizePostItems({
    attachments: [mkAtt('1', 'image')],
    links: []
  });
  assert.equal(single.isMulti, false);
  assert.equal(single.count, 1);
});

test('tile copy hygiene strips generic image.png labels and suppresses duplicate titles/excerpts', () => {
  assert.equal(isGenericMediaLabel('image.png'), true);
  assert.equal(isGenericMediaLabel('Screenshot 2026-04-12 at 10.22.14.png'), true);
  assert.equal(isGenericMediaLabel('crimson-poster.png'), false);

  const genericImg = makeCell({
    kind: 'image',
    title: 'image.png',
    full_title: 'image.png',
    excerpt: 'image.png',
    item: {
      ...makeCell({}).item,
      body: '',
      tags: [],
      attachments: [{ id: 'a1', kind: 'image', filename: 'image.png' }]
    }
  });
  const copyLod2 = resolveTileCopy(genericImg, 2);
  assert.equal(copyLod2.genericMedia, true);
  assert.equal(copyLod2.title, '');
  assert.equal(copyLod2.showMediaCaption, false);

  const dupNote = makeCell({
    kind: 'note',
    title: 'Muh_keys',
    full_title: 'Muh_keys',
    excerpt: 'Muh_keys',
    item: { ...makeCell({}).item, body: 'Muh_keys' }
  });
  assert.equal(resolveTileCopy(dupNote, 2).excerpt, '');

  const genericLink = makeCell({
    kind: 'link',
    title: 'Link',
    full_title: 'Link',
    excerpt: '',
    item: {
      ...makeCell({}).item,
      body: '',
      links: [{ domain: 'www.deepseek.com', url: 'https://www.deepseek.com/en/harness/' }]
    }
  });
  const linkCopy = resolveTileCopy(genericLink, 2);
  assert.equal(linkCopy.title, 'deepseek.com');
  assert.equal(linkCopy.excerpt, '/en/harness');
});

test('inset territory contours maintain clean negative space with zero overlap across zoom levels 0.5x..3.8x', () => {
  const metrics = computeGridMetrics(2, 2, 4);
  // Left column topic A, right column topic B -> shared vertical boundary at col=1.
  const cells = [
    { col: 0, row: 0, topic_id: 'a' },
    { col: 0, row: 1, topic_id: 'a' },
    { col: 1, row: 0, topic_id: 'b' },
    { col: 1, row: 1, topic_id: 'b' }
  ];
  const extractXs = (d) => {
    const nums = d.match(/-?\d+(?:\.\d+)?/g)?.map(Number) ?? [];
    const xs = [];
    for (let i = 0; i < nums.length; i += 2) xs.push(nums[i]);
    return xs;
  };
  for (const scale of [0.5, 1.0, 2.0, 3.8]) {
    const { contours } = computeTerritoryGeometry(cells, metrics, scale);
    const sm = scaleMetrics(metrics, scale);
    const sharedCenterX = sm.padX + sm.stepX - sm.gap / 2;
    const maxAx = Math.max(...extractXs(contours.get('a').paths[0]));
    const minBx = Math.min(...extractXs(contours.get('b').paths[0]));
    assert.ok(
      maxAx < sharedCenterX - 0.5,
      `scale=${scale}: topic A right edge (${maxAx}) should sit strictly left of gutter center (${sharedCenterX})`
    );
    assert.ok(
      minBx > sharedCenterX + 0.5,
      `scale=${scale}: topic B left edge (${minBx}) should sit strictly right of gutter center (${sharedCenterX})`
    );
    assert.ok(
      minBx - maxAx >= 1.5,
      `scale=${scale}: adjacent territory contours must keep >=1.5px negative space (got ${minBx - maxAx})`
    );
  }
});

test('screen-space scaledCellRect, scaled affinity arcs, and viewport virtualization work cleanly at 3.8x zoom', () => {
  const metrics = computeGridMetrics(10, 10, 100);
  const cells = [];
  for (let r = 0; r < 10; r++) {
    for (let c = 0; c < 10; c++) {
      cells.push(makeCell({
        item_id: `c-${c}-${r}`,
        col: c,
        row: r,
        topic_id: c < 5 ? 'a' : 'b',
        related: c === 0 && r === 0 ? [{ item_id: 'c-1-0', title: 'Neighbor', topic_id: 'a', score: 0.9 }] : []
      }));
    }
  }
  const viewport = { width: 1100, height: 760 };
  const { camera, baseScale } = fitCamera(metrics, viewport);
  const zoomed = zoomAroundPoint(camera, baseScale * 3.8, 200, 200, metrics, viewport, baseScale);

  // Integer pixel coordinates prevent blurry sub-pixel rasterization.
  const b0 = scaledCellRect(0, 0, metrics, zoomed.scale);
  assert.equal(b0.x, Math.round(b0.x));
  assert.equal(b0.y, Math.round(b0.y));
  assert.equal(b0.width, Math.round(b0.width));
  assert.equal(b0.height, Math.round(b0.height));

  // Virtualization culls offscreen cells at 3.8x while keeping pinned IDs mounted.
  const visible = visibleCellsForViewport(cells, metrics, zoomed, viewport, {
    overscanPx: 200,
    pinnedIds: new Set(['c-9-9'])
  });
  assert.ok(visible.length < 40, `expected strong culling of 100-cell map at 3.8x, got ${visible.length}`);
  assert.ok(visible.some((c) => c.item_id === 'c-9-9'), 'pinned cell must stay mounted even offscreen');

  // Scaled affinity arcs dock cleanly on scaled cell borders.
  const byId = new Map(cells.map((c) => [c.item_id, c]));
  const arcs = computeAffinityArcs(cells[0], byId, metrics, new Set(), false, zoomed.scale);
  assert.equal(arcs.length, 1);
  const b1 = scaledCellRect(1, 0, metrics, zoomed.scale);
  assert.ok(Math.abs(arcs[0].x1 - (b0.x + b0.width)) < 1e-3 || Math.abs(arcs[0].y1 - b0.y) < 1e-3 || Math.abs(arcs[0].y1 - (b0.y + b0.height)) < 1e-3);
  assert.ok(Math.abs(arcs[0].x2 - b1.x) < 1e-3 || Math.abs(arcs[0].y2 - b1.y) < 1e-3 || Math.abs(arcs[0].y2 - (b1.y + b1.height)) < 1e-3);
});

test('resolveTileCopy deduplicates truncated titles against matching excerpts', () => {
  const shortSentence = makeCell({
    item_id: 'dup-1',
    kind: 'note',
    title: 'Swiss international typographic grid baseline rhythm optical …',
    full_title: 'Swiss international typographic grid baseline rhythm optical …',
    excerpt: 'Swiss international typographic grid baseline rhythm optical kerning rules'
  });
  const copy1 = resolveTileCopy(shortSentence, 3);
  assert.equal(copy1.title, 'Swiss international typographic grid baseline rhythm optical kerning rules');
  assert.equal(copy1.excerpt, '');

  const multiLine = makeCell({
    item_id: 'dup-2',
    kind: 'note',
    title: 'Design system rules',
    full_title: 'Design system rules',
    excerpt: 'Design system rules: never use ad-hoc hex colors in component CSS'
  });
  const copy2 = resolveTileCopy(multiLine, 3);
  assert.equal(copy2.title, 'Design system rules');
  assert.equal(copy2.excerpt, 'never use ad-hoc hex colors in component CSS');
});
