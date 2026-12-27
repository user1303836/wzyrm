import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  computeResizeScrollDelta,
  computeWindowBounds,
  estimateStreamRowHeight,
  indexAtOffset,
  rowHeightSignature,
  shouldVirtualizeStream,
  STREAM_MIN_BUFFER_ROWS,
  streamOverscan
} from '../src/lib/streamWindow.ts';

function makeImage(id, width = 1200, height = 1600, sourceLinkId) {
  return {
    id,
    item_id: 'item',
    kind: 'image',
    storage_mode: 'managed',
    storage_backend: 'local',
    filename: `${id}.jpg`,
    mime_type: 'image/jpeg',
    size_bytes: 120_000,
    width,
    height,
    content_url: `/api/v1/attachments/${id}/content`,
    thumb_url: `/api/v1/attachments/${id}/thumb`,
    metadata: sourceLinkId ? { source_link_id: sourceLinkId } : undefined,
    created_at: '2026-06-01T12:00:00Z'
  };
}

function makeVideo(id, width = 1080, height = 1920) {
  return {
    id,
    item_id: 'item',
    kind: 'video',
    storage_mode: 'managed',
    storage_backend: 'local',
    filename: `${id}.mp4`,
    mime_type: 'video/mp4',
    size_bytes: 4_000_000,
    width,
    height,
    duration_ms: 14_000,
    content_url: `/api/v1/attachments/${id}/content`,
    thumb_url: `/api/v1/attachments/${id}/thumb`,
    created_at: '2026-06-01T12:00:00Z'
  };
}

function makeItem(overrides = {}) {
  return {
    id: '01TESTITEM0000000000000001',
    seq: 1,
    channel_id: 'ch1',
    author_kind: 'user',
    author_name: 'Desk',
    source_device: 'Desk',
    body: '',
    pinned: false,
    created_at: '2026-06-01T12:00:00Z',
    updated_at: '2026-06-01T12:00:00Z',
    attachments: [],
    links: [],
    tags: [],
    ...overrides
  };
}

test('shouldVirtualizeStream keeps single-page media feeds non-virtual and virtualizes long feeds', () => {
  const tallMediaSinglePage = Array.from({ length: 51 }, (_, i) => makeItem({
    id: `s${i}`,
    attachments: Array.from({ length: i % 5 === 0 ? 15 : 3 }, (__, j) => makeImage(`s${i}_${j}`))
  }));
  assert.equal(shouldVirtualizeStream(tallMediaSinglePage), false);

  const mediumMediaSinglePage = Array.from({ length: 84 }, (_, i) => makeItem({
    id: `v${i}`,
    attachments: [makeImage(`v${i}_0`), makeImage(`v${i}_1`)]
  }));
  assert.equal(shouldVirtualizeStream(mediumMediaSinglePage), false);

  const firstPageMixed = Array.from({ length: 100 }, (_, i) => makeItem({
    id: `m${i}`,
    attachments: i % 3 === 0 ? [makeImage(`m${i}_0`)] : []
  }));
  assert.equal(shouldVirtualizeStream(firstPageMixed), false);

  const secondPageTallMedia = Array.from({ length: 150 }, (_, i) => makeItem({
    id: `p${i}`,
    attachments: [makeImage(`p${i}_0`), makeImage(`p${i}_1`)]
  }));
  assert.equal(shouldVirtualizeStream(secondPageTallMedia), true);

  const longTextFeed = Array.from({ length: 201 }, (_, i) => makeItem({ id: `t${i}`, body: `Post ${i}` }));
  assert.equal(shouldVirtualizeStream(longTextFeed), true);
});

test('estimateStreamRowHeight tracks tall multi-photo grids, multi-video posts, longGallery collapse and compact 2-photo embeds', () => {
  const prevSameDay = makeItem({ id: 'prev', created_at: '2026-06-01T10:00:00Z' });

  const photos35 = makeItem({
    id: 'p35',
    attachments: Array.from({ length: 35 }, (_, i) => makeImage(`a${i}`))
  });
  const h35 = estimateStreamRowHeight(photos35, prevSameDay, 768);
  assert.ok(h35 >= 2150 && h35 <= 2450, `expected 35-photo grid ~2300px, got ${h35}`);

  const videos4 = makeItem({
    id: 'v4',
    attachments: Array.from({ length: 4 }, (_, i) => makeVideo(`v${i}`, 1080, 1920))
  });
  const h4v = estimateStreamRowHeight(videos4, prevSameDay, 768);
  assert.ok(h4v >= 1700 && h4v <= 1950, `expected 4 vertical videos ~1800px, got ${h4v}`);

  const twoPhotoEmbed = makeItem({
    id: 'p2',
    attachments: [makeImage('i1'), makeImage('i2')],
    links: [{
      id: 'l1',
      item_id: 'p2',
      url: 'https://example.org/post',
      domain: 'example.org',
      title: 'Reference',
      description: 'Short note',
      status: 'ready',
      created_at: '2026-06-01T12:00:00Z'
    }]
  });
  const h2 = estimateStreamRowHeight(twoPhotoEmbed, prevSameDay, 768);
  assert.ok(h2 >= 280 && h2 <= 430, `expected 2-photo + link ~340px, got ${h2}`);

  const collapsedGallery = makeItem({
    id: 'lg',
    attachments: Array.from({ length: 24 }, (_, i) => makeImage(`g${i}`, 1200, 1200, 'src-link-1'))
  });
  const hCollapsed = estimateStreamRowHeight(collapsedGallery, prevSameDay, 768);
  assert.ok(hCollapsed >= 580 && hCollapsed <= 760, `expected collapsed longGallery ~640px, got ${hCollapsed}`);

  const grouped = makeItem({
    id: 'grp',
    created_at: '2026-06-01T10:01:00Z',
    body: 'Follow-up note'
  });
  const ungrouped = makeItem({
    id: 'ungrp',
    created_at: '2026-06-02T10:01:00Z',
    body: 'Follow-up note'
  });
  assert.ok(estimateStreamRowHeight(ungrouped, prevSameDay, 768) > estimateStreamRowHeight(grouped, prevSameDay, 768) + 50);
});

test('rowHeightSignature preserves measured heights across cloned items and invalidates on layout changes', () => {
  const prev = makeItem({ id: 'p0', created_at: '2026-06-01T10:00:00Z' });
  const item = makeItem({ id: 'p1', body: 'Hello', attachments: [makeImage('a1')] });
  const cloned = { ...item, seq: 99, pinned: true };
  assert.equal(rowHeightSignature(item, prev, 768), rowHeightSignature(cloned, prev, 768));

  const grew = { ...item, attachments: [makeImage('a1'), makeImage('a2')] };
  assert.notEqual(rowHeightSignature(item, prev, 768), rowHeightSignature(grew, prev, 768));
  assert.notEqual(rowHeightSignature(item, prev, 768), rowHeightSignature(item, prev, 520));
});

test('computeWindowBounds keeps generous overscan and at least 3 neighbor rows around 2300px cards', () => {
  const heights = Array.from({ length: 60 }, (_, i) => (i >= 10 && i <= 15 ? 2300 : 800));
  const positions = [0];
  for (const h of heights) positions.push(positions[positions.length - 1] + h);

  assert.ok(streamOverscan(900) >= 2200);
  const yOnCard12 = positions[12] + 400;
  assert.equal(indexAtOffset(positions, heights.length, yOnCard12), 12);

  const bounds = computeWindowBounds(positions, heights.length, yOnCard12, 900);
  assert.ok(bounds.first <= 12 - STREAM_MIN_BUFFER_ROWS, `expected >=3 rows above tall card, got first=${bounds.first}`);
  assert.ok(bounds.last >= 12 + STREAM_MIN_BUFFER_ROWS, `expected >=3 rows below tall card, got last=${bounds.last}`);
});

test('computeResizeScrollDelta compensates only rows strictly above the viewport and never yanks visible cards', () => {
  // Reproduces live bug B: newly mounted visible 1422px card (idx 25) spans top=-752..670.
  assert.equal(
    computeResizeScrollDelta([{ index: 25, top: -752, bottom: 670, diff: 815, wasMeasured: false }]),
    0
  );

  // Newly mounted visible 2332px card filling the entire viewport must never be compensated.
  assert.equal(
    computeResizeScrollDelta([{ index: 11, top: -400, bottom: 1932, diff: 1868, wasMeasured: false }]),
    0
  );

  // Already-mounted visible card expanding downward must never be yanked.
  assert.equal(
    computeResizeScrollDelta([{ index: 14, top: -200, bottom: 1100, diff: 500, wasMeasured: true }]),
    0
  );

  // Two already-mounted rows strictly above viewport grow (+200 and +300); row 11's growth pushes its
  // post-batch bottom into the viewport (+450), while row 12 was already visible. Only rows 10+11 compensate.
  const delta = computeResizeScrollDelta([
    { index: 12, top: 460, bottom: 1100, diff: 100, wasMeasured: true },
    { index: 11, top: -300, bottom: 450, diff: 300, wasMeasured: true },
    { index: 10, top: -900, bottom: -300, diff: 200, wasMeasured: true }
  ]);
  assert.equal(delta, 500);

  // Negative shrink strictly above viewport pulls scrollTop up cleanly.
  assert.equal(
    computeResizeScrollDelta([{ index: 8, top: -600, bottom: -320, diff: -260, wasMeasured: true }]),
    -260
  );
});
