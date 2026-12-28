import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  LIGHTBOX_SWIPE_GAP,
  appendVelocitySample,
  beginCancelTransition,
  beginCommitTransition,
  beginTouchTransition,
  classifyLightboxAxis,
  commitThresholdForWidth,
  completeTransition,
  computeSwipeVelocity,
  createCarouselState,
  neighborPreviewPlan,
  resetCarouselState,
  resolveLightboxSwipe,
  rubberBandOffset,
  settleDurationMs,
  shouldGuardPullToRefresh,
  trackOffsetForDrag
} from '../src/lib/lightboxSwipe.ts';
import { fitScale, pinchZoom, snapViewToFit, transformFor, zoomAt } from '../src/lib/lightboxZoom.ts';

test('computeSwipeVelocity handles normal flicks, Android zero-delta lift jitter, and tiny rollback jitter', () => {
  const clean = [
    { x: 320, time: 0 },
    { x: 270, time: 16 },
    { x: 210, time: 32 },
    { x: 160, time: 48 }
  ];
  assert.ok(computeSwipeVelocity(clean, 52) < -3.0);

  // Android capacitive lift: trailing zero-delta sample 12ms before touchend
  const zeroDeltaLift = [
    { x: 320, time: 0 },
    { x: 265, time: 16 },
    { x: 205, time: 32 },
    { x: 205, time: 46 }
  ];
  assert.ok(computeSwipeVelocity(zeroDeltaLift, 54) < -3.0);

  // Android capacitive lift: +2px rollback right as finger lifts
  const rollbackLift = [
    { x: 320, time: 0 },
    { x: 260, time: 16 },
    { x: 196, time: 32 },
    { x: 198, time: 44 }
  ];
  assert.ok(computeSwipeVelocity(rollbackLift, 48) < -3.0);
});

test('computeSwipeVelocity decays to zero on deliberate pause and tracks deliberate reversal', () => {
  const paused = [
    { x: 135, time: 0 },
    { x: 155, time: 35 },
    { x: 175, time: 70 }
  ];
  // 125ms hold after last movement
  assert.equal(computeSwipeVelocity(paused, 195), 0);

  // Trailing stall samples spanning > 65ms
  const stalled = [
    { x: 300, time: 0 },
    { x: 220, time: 20 },
    { x: 220, time: 60 },
    { x: 220, time: 90 }
  ];
  assert.equal(computeSwipeVelocity(stalled, 95), 0);

  // Deliberate reversal (> 12px opposite move) yields positive velocity
  const reversed = [
    { x: 300, time: 0 },
    { x: 200, time: 20 },
    { x: 218, time: 40 },
    { x: 252, time: 60 }
  ];
  assert.ok(computeSwipeVelocity(reversed, 64) > 1.0);
});

test('appendVelocitySample trims stale history and ignores non-finite values', () => {
  const samples = [];
  appendVelocitySample(samples, 100, 0);
  appendVelocitySample(samples, 140, 50);
  appendVelocitySample(samples, 200, 140);
  assert.equal(samples.length, 2);
  assert.equal(samples[0].x, 140);
  appendVelocitySample(samples, Number.NaN, 150);
  assert.equal(samples.length, 2);
});

test('classifyLightboxAxis accepts diagonal one-handed thumb arcs without prematurely killing curved starts', () => {
  assert.equal(classifyLightboxAxis(-4, 3, 'undecided'), 'undecided');
  // Straight diagonal sweeps like Galaxy S25 Ultra one-handed arcs
  assert.equal(classifyLightboxAxis(-22, 16, 'undecided'), 'horizontal');
  assert.equal(classifyLightboxAxis(22, 15, 'undecided'), 'horizontal');
  assert.equal(classifyLightboxAxis(-130, 95, 'undecided'), 'horizontal');
  assert.equal(classifyLightboxAxis(130, 90, 'undecided'), 'horizontal');
  // Steep ~50 degree thumb sweep
  assert.equal(classifyLightboxAxis(-16, 20, 'undecided'), 'horizontal');

  // Curved arc starting steep for first 12px must remain undecided, then acquire horizontal
  let axis = classifyLightboxAxis(-5, 12, 'undecided');
  assert.equal(axis, 'undecided');
  axis = classifyLightboxAxis(-30, 28, axis);
  assert.equal(axis, 'horizontal');
  // Once locked horizontal, vertical drift never unlocks it
  assert.equal(classifyLightboxAxis(-35, 140, axis), 'horizontal');

  // Unmistakable near-vertical pull-down (dx=12, dy=155 in steps) locks vertical
  let pull = classifyLightboxAxis(2, 26, 'undecided');
  assert.equal(pull, 'undecided');
  pull = classifyLightboxAxis(4, 52, pull);
  assert.equal(pull, 'vertical');
  // Once locked vertical, stays vertical
  assert.equal(classifyLightboxAxis(120, 155, pull), 'vertical');
});

test('rubberBandOffset and trackOffsetForDrag give 1:1 tracking with smooth edge resistance', () => {
  assert.equal(rubberBandOffset(0), 0);
  const edge190 = rubberBandOffset(190);
  assert.ok(edge190 > 0 && edge190 < 40, `expected 0 < ${edge190} < 40`);
  const edge2000 = rubberBandOffset(2000);
  assert.ok(edge2000 > edge190 && edge2000 < 38);
  assert.equal(rubberBandOffset(-190), -edge190);

  assert.equal(trackOffsetForDrag(-136, true, true, 412), -136);
  assert.equal(trackOffsetForDrag(136, true, true, 412), 136);
  assert.equal(trackOffsetForDrag(-900, true, true, 412), -(412 + LIGHTBOX_SWIPE_GAP));
  assert.equal(trackOffsetForDrag(900, true, true, 412), 412 + LIGHTBOX_SWIPE_GAP);
  // Missing prev resists right drag; missing next resists left drag
  const resistRight = trackOffsetForDrag(190, false, true, 412);
  assert.ok(resistRight > 0 && resistRight < 40);
  const resistLeft = trackOffsetForDrag(-190, true, false, 412);
  assert.ok(resistLeft < 0 && resistLeft > -40);
});

test('resolveLightboxSwipe and settleDurationMs compute commit/cancel targets and velocity-matched durations', () => {
  assert.equal(commitThresholdForWidth(412), 412 * 0.22);
  assert.equal(commitThresholdForWidth(1200), 110);

  // Fast flick commits even on shorter distance (>= 24px)
  const flick = resolveLightboxSwipe({ offset: -48, velocity: -1.6, stageWidth: 412, hasPrev: true, hasNext: true });
  assert.equal(flick.action, 'commit');
  assert.equal(flick.direction, 1);
  assert.equal(flick.targetOffset, -(412 + LIGHTBOX_SWIPE_GAP));
  assert.ok(flick.durationMs >= 160 && flick.durationMs <= 260);

  // Micro-drag (< 24px) never commits even with huge velocity
  const micro = resolveLightboxSwipe({ offset: -18, velocity: -3.0, stageWidth: 412, hasPrev: true, hasNext: true });
  assert.equal(micro.action, 'cancel');
  assert.equal(micro.targetOffset, 0);

  // Slow drag past threshold commits with smooth duration
  const slowCommit = resolveLightboxSwipe({ offset: -136, velocity: -0.05, stageWidth: 412, hasPrev: true, hasNext: true });
  assert.equal(slowCommit.action, 'commit');
  assert.equal(slowCommit.direction, 1);
  assert.ok(slowCommit.durationMs >= 180 && slowCommit.durationMs <= 260);

  // Faster flick settles quicker than slow drag from similar distance
  assert.ok(settleDurationMs(280, 2.2, 'commit') < settleDurationMs(280, 0.1, 'commit'));
  assert.equal(settleDurationMs(0.4, 1.0, 'commit'), 0);

  // Opposite flick cancels even past threshold
  const reverseCancel = resolveLightboxSwipe({ offset: -130, velocity: 0.9, stageWidth: 412, hasPrev: true, hasNext: true });
  assert.equal(reverseCancel.action, 'cancel');
  assert.ok(reverseCancel.durationMs >= 180 && reverseCancel.durationMs <= 220);

  // Missing neighbor always cancels (edge rubber-band bounce)
  const edge = resolveLightboxSwipe({ offset: 25, velocity: 1.5, stageWidth: 412, hasPrev: false, hasNext: true });
  assert.equal(edge.action, 'cancel');
  assert.equal(edge.targetOffset, 0);

  // Reduced motion always yields 0ms duration
  const reduced = resolveLightboxSwipe({
    offset: -136, velocity: -1.2, stageWidth: 412, hasPrev: true, hasNext: true, reducedMotion: true
  });
  assert.equal(reduced.action, 'commit');
  assert.equal(reduced.durationMs, 0);
});

test('carousel state machine handles rapid mid-commit interruption, bounce catch, and stale animation callbacks', () => {
  let state = createCarouselState();
  let start = beginTouchTransition(state);
  assert.equal(start.finalizeCommit, null);
  assert.equal(start.catchBounce, false);
  state = start.state;

  // Release into commit animation for item-2
  state = beginCommitTransition(state, { direction: 1, targetId: 'item-2', targetOffset: -428 });
  const commitToken = state.generation;
  assert.equal(state.phase, 'committing');

  // User touches down mid-commit animation for rapid 2nd flick!
  const rapid = beginTouchTransition(state);
  assert.deepEqual(rapid.finalizeCommit, { direction: 1, targetId: 'item-2', targetOffset: -428 });
  assert.equal(rapid.catchBounce, false);
  state = rapid.state;
  assert.equal(state.phase, 'dragging');

  // Old animation's late onfinish callback must be a no-op
  const stale = completeTransition(state, commitToken);
  assert.equal(stale.applied, false);
  assert.equal(stale.commit, null);

  // Release into cancel bounce animation, then re-grab mid-bounce
  state = beginCancelTransition(state);
  const cancelToken = state.generation;
  const caught = beginTouchTransition(state);
  assert.equal(caught.catchBounce, true);
  assert.equal(caught.finalizeCommit, null);
  state = caught.state;
  assert.equal(completeTransition(state, cancelToken).applied, false);

  // Normal commit completes cleanly with matching token
  state = beginCommitTransition(state, { direction: -1, targetId: 'item-1', targetOffset: 428 });
  const ok = completeTransition(state, state.generation);
  assert.equal(ok.applied, true);
  assert.equal(ok.commit?.targetId, 'item-1');
  assert.equal(ok.state.phase, 'idle');

  // Reset while committing surfaces abortedCommit and advances generation
  const mid = beginCommitTransition(ok.state, { direction: 1, targetId: 'item-3', targetOffset: -428 });
  const reset = resetCarouselState(mid);
  assert.equal(reset.abortedCommit?.targetId, 'item-3');
  assert.equal(reset.state.phase, 'idle');
  assert.equal(completeTransition(reset.state, mid.generation).applied, false);
});

test('neighborPreviewPlan never requests originals for large images and handles videos, offline, and documents', () => {
  const largeWithPreview = {
    kind: 'image', content_url: '/a/orig.png', preview_url: '/a/prev.webp', thumb_url: '/a/thumb.webp',
    size_bytes: 30 * 1024 * 1024, width: 4096, height: 4096
  };
  assert.deepEqual(neighborPreviewPlan(largeWithPreview), { kind: 'image', path: '/a/prev.webp', cors: true });

  const largeWithoutPreview = {
    kind: 'image', content_url: '/a/orig.png', preview_url: '', thumb_url: '/a/thumb.webp',
    size_bytes: 30 * 1024 * 1024, width: 4096, height: 4096
  };
  assert.deepEqual(neighborPreviewPlan(largeWithoutPreview), { kind: 'image', path: '/a/thumb.webp', cors: false });

  const normalImage = {
    kind: 'image', content_url: '/a/small.png', preview_url: '', thumb_url: '/a/thumb.png',
    size_bytes: 120_000, width: 840, height: 560
  };
  assert.deepEqual(neighborPreviewPlan(normalImage), { kind: 'image', path: '/a/small.png', cors: true });

  const video = {
    kind: 'video', content_url: '/a/v.mp4', thumb_url: '/a/poster.jpg', size_bytes: 5_000_000
  };
  assert.deepEqual(neighborPreviewPlan(video), { kind: 'video', path: '/a/poster.jpg', cors: false });

  const offline = {
    kind: 'image', content_url: '/a/off.png', preview_url: '/a/prev.webp', source_offline: true, size_bytes: 1000
  };
  assert.deepEqual(neighborPreviewPlan(offline), { kind: 'offline', path: '', cors: false });

  const pdf = { kind: 'file', content_url: '/a/doc.pdf', size_bytes: 5000 };
  assert.deepEqual(neighborPreviewPlan(pdf), { kind: 'document', path: '', cors: false });
});

test('shouldGuardPullToRefresh guards stage/header/footer while allowing scrollable panels and sliders', () => {
  const root = { contains: (el) => el !== outside };
  const outside = { closest: () => null };
  const stageTarget = { closest: () => null };
  const ocrTarget = { closest: (sel) => sel.includes('.recognized') ? {} : null };
  const filmstripTarget = { closest: (sel) => sel.includes('.filmstrip') ? {} : null };
  const sliderTarget = { closest: (sel) => sel.includes('[role="slider"]') ? {} : null };

  assert.equal(shouldGuardPullToRefresh(stageTarget, root), true);
  assert.equal(shouldGuardPullToRefresh(outside, root), false);
  assert.equal(shouldGuardPullToRefresh(ocrTarget, root), false);
  assert.equal(shouldGuardPullToRefresh(filmstripTarget, root), false);
  assert.equal(shouldGuardPullToRefresh(sliderTarget, root), false);
});

test('pinchZoom and snapViewToFit snap near-fit scale cleanly back to null so swiping resumes', () => {
  const frame = { image: { width: 840, height: 560 }, viewport: { width: 412, height: 800 } };
  const fit = fitScale(frame);
  const zoomed = zoomAt(frame, null, fit * 2.5);
  assert.ok(zoomed !== null);

  // Pinching back out to 1.008x fit (<= 1.01x) snaps directly to null
  const nearFit = pinchZoom(frame, zoomed, (fit * 1.008) / transformFor(frame, zoomed).scale, { x: 0, y: 0 });
  assert.equal(nearFit, null);

  // Pinching to 1.05x fit stays zoomed
  const stillZoomed = pinchZoom(frame, zoomed, (fit * 1.05) / transformFor(frame, zoomed).scale, { x: 0, y: 0 });
  assert.ok(stillZoomed !== null);

  // snapViewToFit cleans up sub-1% residual zoom while preserving real zoom
  const ghostZoom = zoomAt(frame, null, fit * 1.006);
  assert.ok(ghostZoom !== null);
  assert.equal(snapViewToFit(frame, ghostZoom), null);
  assert.equal(snapViewToFit(frame, stillZoomed), stillZoomed);
});
