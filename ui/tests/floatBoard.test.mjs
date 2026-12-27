import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  captureFloatScrollSnapshot,
  computeFloatScrollAdjustment,
  createFloatScrollAnchor,
  floatAspectRatioStyle,
  floatImageDimensions,
  pickFloatAnchor
} from '../src/lib/floatBoard.ts';

test('floatImageDimensions and floatAspectRatioStyle validate positive finite dimensions', () => {
  assert.deepEqual(floatImageDimensions({ width: 214, height: 480 }), { width: 214, height: 480 });
  assert.equal(floatAspectRatioStyle({ width: 214, height: 480 }), '214 / 480');
  assert.equal(floatAspectRatioStyle({ width: 360, height: 190 }), '360 / 190');
  assert.deepEqual(floatImageDimensions({ width: 214.4, height: 479.6 }), { width: 214, height: 480 });

  for (const invalid of [
    null,
    undefined,
    {},
    { width: 0, height: 480 },
    { width: 214, height: 0 },
    { width: -214, height: 480 },
    { width: Number.NaN, height: 480 },
    { width: Number.POSITIVE_INFINITY, height: 480 },
    { width: 0.2, height: 480 }
  ]) {
    assert.equal(floatImageDimensions(invalid), null);
    assert.equal(floatAspectRatioStyle(invalid), undefined);
  }
});

test('pickFloatAnchor selects the tile with the largest visible viewport overlap', () => {
  // Tile 7 barely peeks at the top (22px), Tile 8 fills the rest (118px) in a 150px viewport.
  assert.deepEqual(
    pickFloatAnchor([
      { id: 'img-7', top: -480, bottom: 22 },
      { id: 'img-8', top: 28, bottom: 146 }
    ], 150),
    { id: 'img-8', offset: 28 }
  );

  // Tile 4 spans the entire 330px viewport.
  assert.deepEqual(
    pickFloatAnchor([
      { id: 'img-3', top: -1200, bottom: -206 },
      { id: 'img-4', top: -200, bottom: 796 },
      { id: 'img-5', top: 802, bottom: 1036 }
    ], 330),
    { id: 'img-4', offset: -200 }
  );

  // Tile 7 fills 310px while Tile 8 only peeks 14px at the bottom.
  assert.deepEqual(
    pickFloatAnchor([
      { id: 'img-7', top: -20, bottom: 310 },
      { id: 'img-8', top: 316, bottom: 550 }
    ], 330),
    { id: 'img-7', offset: -20 }
  );

  // Fully off-screen tiles produce no anchor.
  assert.equal(pickFloatAnchor([{ id: 'img-1', top: -500, bottom: -10 }], 330), null);
});

test('captureFloatScrollSnapshot never falsely pins initial top view as bottom', () => {
  const shortBoard = captureFloatScrollSnapshot(
    { scrollTop: 0, scrollHeight: 300, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-1', top: 6, bottom: 102 }]
  );
  assert.equal(shortBoard.pinnedBottom, false);
  assert.equal(shortBoard.anchor, null);

  const slightOverflowAtTop = captureFloatScrollSnapshot(
    { scrollTop: 0, scrollHeight: 332, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-1', top: 6, bottom: 326 }]
  );
  assert.equal(slightOverflowAtTop.pinnedBottom, false);
  assert.equal(slightOverflowAtTop.anchor, null);

  const scrolledToBottom = captureFloatScrollSnapshot(
    { scrollTop: 3759, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-7', top: -900, bottom: 90 },
      { id: 'img-8', top: 96, bottom: 324 }
    ]
  );
  assert.equal(scrolledToBottom.pinnedBottom, true);
  assert.deepEqual(scrolledToBottom.anchor, { id: 'img-8', offset: 96 });
});

test('computeFloatScrollAdjustment keeps pinned bottom locked when earlier portrait expands (#49)', () => {
  const prev = captureFloatScrollSnapshot(
    { scrollTop: 3759, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-7', top: -900, bottom: 90 },
      { id: 'img-8', top: 96, bottom: 324 }
    ]
  );
  assert.equal(prev.pinnedBottom, true);

  // Delayed image 1 above grows by +900px without native overflow-anchor shifting scrollTop.
  const adjustment = computeFloatScrollAdjustment(
    prev,
    { scrollTop: 3759, scrollHeight: 4989, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-7', top: 0, bottom: 990 },
      { id: 'img-8', top: 996, bottom: 1224 }
    ]
  );
  assert.equal(adjustment.mode, 'bottom');
  assert.equal(adjustment.scrollTop, 4659);
  assert.equal(adjustment.nextSnapshot.pinnedBottom, true);
});

test('computeFloatScrollAdjustment preserves middle anchor without double-shifting', () => {
  const prev = captureFloatScrollSnapshot(
    { scrollTop: 1500, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-4', top: -200, bottom: 30 },
      { id: 'img-5', top: 36, bottom: 270 }
    ]
  );
  assert.equal(prev.pinnedBottom, false);
  assert.deepEqual(prev.anchor, { id: 'img-5', offset: 36 });

  // Earlier image 1 grows by +900px, pushing img-5 from top=36 to top=936.
  const shifted = computeFloatScrollAdjustment(
    prev,
    { scrollTop: 1500, scrollHeight: 4989, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-4', top: 700, bottom: 930 },
      { id: 'img-5', top: 936, bottom: 1170 }
    ]
  );
  assert.equal(shifted.mode, 'offset');
  assert.equal(shifted.scrollTop, 2400);

  // If another layer or callback already compensated scrollTop, measured delta is 0 -> no-op.
  const alreadyCompensated = computeFloatScrollAdjustment(
    prev,
    { scrollTop: 1500, scrollHeight: 4989, clientHeight: 330, clientWidth: 458 },
    [
      { id: 'img-4', top: -200, bottom: 30 },
      { id: 'img-5', top: 36, bottom: 270 }
    ]
  );
  assert.equal(alreadyCompensated.mode, 'none');
});

test('computeFloatScrollAdjustment handles races before scroll event and user scroll-up', () => {
  // Race A: user scrolled to bottom right before image 1 expanded, before async scroll event fired.
  const atTop = captureFloatScrollSnapshot(
    { scrollTop: 0, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-1', top: 6, bottom: 102 }]
  );
  const raceToBottom = computeFloatScrollAdjustment(
    atTop,
    { scrollTop: 3759, scrollHeight: 4989, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-8', top: 996, bottom: 1224 }]
  );
  assert.equal(raceToBottom.mode, 'bottom');
  assert.equal(raceToBottom.scrollTop, 4659);

  // Race B: user was pinned at bottom, scrolled UP before async scroll event fired while image expanded.
  const atBottom = captureFloatScrollSnapshot(
    { scrollTop: 3759, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-8', top: 96, bottom: 324 }]
  );
  const scrolledUp = computeFloatScrollAdjustment(
    atBottom,
    { scrollTop: 2500, scrollHeight: 4989, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-6', top: 40, bottom: 274 }]
  );
  assert.equal(scrolledUp.mode, 'none');
  assert.equal(scrolledUp.nextSnapshot.pinnedBottom, false);

  // Rubber-band overscroll past maxScroll on macOS must not stomp scrollTop when nothing grew.
  const rubberBand = computeFloatScrollAdjustment(
    atBottom,
    { scrollTop: 3772, scrollHeight: 4089, clientHeight: 330, clientWidth: 458 },
    [{ id: 'img-8', top: 83, bottom: 311 }]
  );
  assert.equal(rubberBand.mode, 'none');
});

test('createFloatScrollAnchor manages overflow-anchor, ResizeObserver, sequential loads and teardown', (t) => {
  const observed = new Set();
  let triggerResize = () => {};
  const OriginalResizeObserver = globalThis.ResizeObserver;
  globalThis.ResizeObserver = class MockResizeObserver {
    constructor(cb) {
      triggerResize = cb;
    }
    observe(el) {
      observed.add(el);
    }
    disconnect() {
      observed.clear();
    }
  };
  t.after(() => {
    globalThis.ResizeObserver = OriginalResizeObserver;
  });

  // 8 alternating tiles in 1-col: img-1 and img-3 start unloaded (96px); others loaded.
  const heights = [96, 234, 96, 234, 996, 234, 996, 234];
  const gap = 6;
  const padding = 6;
  const clientHeight = 330;
  const clientWidth = 458;
  let scrollTop = 0;

  const totalHeight = () =>
    padding * 2 + heights.reduce((sum, h) => sum + h, 0) + gap * (heights.length - 1);

  const tiles = heights.map((_, index) => ({
    dataset: { floatTileId: `img-${index + 1}` },
    getBoundingClientRect() {
      let y = padding;
      for (let i = 0; i < index; i++) y += heights[i] + gap;
      const top = y - scrollTop;
      return { top, bottom: top + heights[index] };
    }
  }));

  const listeners = new Map();
  const scroller = {
    style: { overflowAnchor: 'auto' },
    clientHeight,
    clientWidth,
    get scrollHeight() {
      return totalHeight();
    },
    get scrollTop() {
      return scrollTop;
    },
    set scrollTop(value) {
      const max = Math.max(0, totalHeight() - clientHeight);
      scrollTop = Math.max(0, Math.min(max, value));
    },
    getBoundingClientRect() {
      return { top: 0, bottom: clientHeight };
    },
    addEventListener(type, fn) {
      listeners.set(type, fn);
    },
    removeEventListener(type, fn) {
      if (listeners.get(type) === fn) listeners.delete(type);
    }
  };
  const grid = {
    querySelectorAll() {
      return tiles;
    }
  };

  const anchor = createFloatScrollAnchor(scroller, grid);
  assert.equal(scroller.style.overflowAnchor, 'none');
  assert.equal(observed.size, 10); // scroller + grid + 8 tiles

  // Scroll all the way to the bottom (images 7 and 8 visible).
  scroller.scrollTop = scroller.scrollHeight;
  const bottomBefore = scroller.scrollTop;
  const img8TopBefore = tiles[7].getBoundingClientRect().top;
  listeners.get('scroll')?.();

  // Delayed image 1 expands from 96px to 996px (+900px) — reconcile via onlayoutchange & ResizeObserver.
  heights[0] = 996;
  anchor.reconcile();
  triggerResize();
  assert.equal(scroller.scrollTop, bottomBefore + 900);
  assert.equal(scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop, 0);
  assert.equal(tiles[7].getBoundingClientRect().top, img8TopBefore);

  // Delayed image 3 expands from 96px to 996px (+900px) before the echoed scroll event even arrives.
  heights[2] = 996;
  listeners.get('scroll')?.(); // Stale echoed scroll event from first write must not drop pin.
  triggerResize();
  assert.equal(scroller.scrollTop, bottomBefore + 1800);
  assert.equal(scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop, 0);
  assert.equal(tiles[7].getBoundingClientRect().top, img8TopBefore);

  // User scrolls up to view image 5 in the middle, then image 1 grows further -> locks image 5, does not yank to bottom.
  scroller.scrollTop = 2100;
  listeners.get('scroll')?.();
  const img5TopBefore = tiles[4].getBoundingClientRect().top;
  heights[0] = 1100; // +104px
  triggerResize();
  assert.equal(scroller.scrollTop, 2204);
  assert.equal(tiles[4].getBoundingClientRect().top, img5TopBefore);

  // Teardown cleans up observers, listeners, and restores overflowAnchor.
  anchor.destroy();
  assert.equal(observed.size, 0);
  assert.equal(listeners.size, 0);
  assert.equal(scroller.style.overflowAnchor, 'auto');
});
