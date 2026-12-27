import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  adjustTrim, clipRange, estimateFpsFromDelta, frameStepMs, handleBounds, markClip, parseFrameRate,
  playbackMs, resolveVideoFps, sliderKeyMs, stepVideoFrameSeconds, timelineMs, timelinePercent, videoDurationMs
} from '../src/lib/videoTimeline.ts';

const duration = 10_000;
const range = Object.freeze({ start_ms: 2400, end_ms: 7800 });

test('duration respects both the playable media and the hub export limit', () => {
  for (const seconds of [0, -1, Infinity, NaN]) assert.equal(videoDurationMs(seconds, 2000), 0);
  assert.equal(videoDurationMs(1.1249), 1125);
  assert.equal(videoDurationMs(1.1249, 1124), 1124);
  assert.equal(videoDurationMs(1.1249, 0), 1125);
  assert.equal(videoDurationMs(1.1249, 2000), 1125);
});

test('pointer coordinates map to integer milliseconds relative to the track, including captured drags past the edges', () => {
  const rect = { left: 34.5, width: 400 };
  for (const [x, expected] of [[-10, 0], [34.5, 0], [130.5, 2400], [346.5, 7800], [434.5, 10000], [900, 10000]]) {
    assert.equal(timelineMs(x, rect, duration), expected);
  }
  assert.equal(timelineMs(101.25, rect, duration), 1669);
  assert.equal(timelineMs(50, { left: 50, width: 0 }, duration), 0);
  assert.equal(timelineMs(349, rect, 0), 0);
});

test('percentage positions preserve precision on long timelines and stay inside the track', () => {
  assert.equal(timelinePercent(2400, duration), 24);
  assert.equal(timelinePercent(42, 0), 0);
  assert.equal(timelinePercent(-30, 500), 0);
  assert.equal(timelinePercent(800, 500), 100);
  for (const ms of [1, 523, 36_999, 900_012, 3_599_999]) {
    const x = 12 + timelinePercent(ms, 3_600_000) * 8;
    assert.equal(timelineMs(x, { left: 12, width: 800 }, 3_600_000), ms);
  }
});

test('a new trim uses the full duration and reopening clamps stale ranges to the source', () => {
  const full = { start_ms: 0, end_ms: duration };
  assert.deepEqual(clipRange(duration), full);
  assert.deepEqual(clipRange(duration, range), range);
  assert.deepEqual(clipRange(5000, range), { ...range, end_ms: 5000 });
  assert.deepEqual(clipRange(1000, range), { start_ms: 0, end_ms: 1000 });
  assert.deepEqual(clipRange(duration, { start_ms: 8, end_ms: 3 }), full);
  assert.deepEqual(clipRange(0, range), { start_ms: 0, end_ms: 0 });
});

test('dragging either cut seeks to an integer position without moving or crossing the opposite bracket', () => {
  assert.deepEqual(adjustTrim(range, 'start', 3012.6, duration), { ...range, start_ms: 3013 });
  assert.deepEqual(adjustTrim(range, 'end', 5203.4, duration), { ...range, end_ms: 5203 });
  assert.deepEqual(adjustTrim(range, 'start', -2, duration), { ...range, start_ms: 0 });
  assert.deepEqual(adjustTrim(range, 'end', 20000, duration), { ...range, end_ms: duration });
  assert.deepEqual(adjustTrim(range, 'start', 9000, duration), { ...range, start_ms: 7700 });
  assert.deepEqual(adjustTrim(range, 'end', 0, duration), { ...range, end_ms: 2500 });
});

test('the minimum fits very short videos and does not silently widen older saved clips', () => {
  const short = clipRange(56);
  assert.deepEqual(adjustTrim(short, 'start', 25, 56), short);
  assert.deepEqual(adjustTrim(short, 'end', 0, 56), short);
  const saved = { start_ms: 503, end_ms: 550 };
  assert.deepEqual(clipRange(duration, saved), saved);
  assert.deepEqual(adjustTrim(saved, 'end', 505, duration), saved);
  assert.deepEqual(adjustTrim(saved, 'move', 9000, duration), { start_ms: 9000, end_ms: 9047 });
});

test('dragging the top rail translates the whole window and stops flush at either edge', () => {
  assert.deepEqual(adjustTrim(range, 'move', 1270, duration), { start_ms: 1270, end_ms: 6670 });
  assert.deepEqual(adjustTrim(range, 'move', -200, duration), { start_ms: 0, end_ms: 5400 });
  assert.deepEqual(adjustTrim(range, 'move', 9000, duration), { start_ms: 4600, end_ms: duration });
  assert.deepEqual(adjustTrim(clipRange(duration), 'move', 9000, duration), clipRange(duration));
});

test('playing a trim wraps at the exclusive end, while paused inspection can land on either cut', () => {
  for (const [ms, playing, paused] of [
    [0, 2400, 2400], [2400, 2400, 2400], [5420, 5420, 5420],
    [7799, 7799, 7799], [7800, 2400, 7800], [9900, 2400, 7800]
  ]) {
    assert.equal(playbackMs(ms, range, true), playing);
    assert.equal(playbackMs(ms, range, false), paused);
  }
  assert.equal(playbackMs(duration, clipRange(duration), false), duration);
  assert.equal(playbackMs(duration, clipRange(duration), true), 0);
});

test('I and O snap to the playhead in either order and obey the same bounds as pointer edits', () => {
  const full = clipRange(duration);
  const start = markClip(full, 'i', 2400.2, duration);
  const end = markClip(full, 'o', 7799.9, duration);
  assert.deepEqual(markClip(start, 'o', 7800, duration), range);
  assert.deepEqual(markClip(end, 'i', 2400, duration), range);
  assert.equal(markClip(range, 'i', 9900, duration).start_ms, 7700);
  assert.equal(markClip(range, 'o', 10, duration).end_ms, 2500);
  assert.equal(markClip(full, 'o', 0, duration).end_ms, 100);
  assert.equal(markClip(full, 'i', duration, duration).start_ms, 9900);
});

test('slider nudges, large steps and Home/End share the advertised keyboard limits', () => {
  const left = handleBounds(range, 'start', duration);
  const right = handleBounds(range, 'end', duration);
  const rail = handleBounds(range, 'move', duration);
  assert.equal(sliderKeyMs('ArrowLeft', false, 2400, left), 2367);
  assert.equal(sliderKeyMs('ArrowUp', true, 2400, left), 3400);
  assert.equal(sliderKeyMs('ArrowRight', false, 7800, right), 7833);
  assert.equal(sliderKeyMs('ArrowDown', true, 2600, right), 2500);
  assert.equal(sliderKeyMs('ArrowRight', true, 7600, left), 7700);
  assert.equal(sliderKeyMs('Home', false, 2400, left), 0);
  assert.equal(sliderKeyMs('End', false, 7800, right), duration);
  assert.equal(sliderKeyMs('End', false, 2400, rail), 4600);
  assert.equal(sliderKeyMs('Home', false, 5000, range), 2400);
  assert.equal(sliderKeyMs('End', true, 5000, range), 7800);
  assert.equal(sliderKeyMs('Tab', false, 5000, range), null);
  assert.equal(sliderKeyMs('ArrowRight', false, 2400, left, frameStepMs(5)), 2600);
  assert.equal(sliderKeyMs('ArrowRight', false, 2400, left, frameStepMs(60)), 2417);
});

test('frame rate parsing and delta estimation recover exact integer and NTSC rates', () => {
  assert.equal(parseFrameRate('5/1'), 5);
  assert.equal(parseFrameRate('24/1'), 24);
  assert.equal(parseFrameRate('30/1'), 30);
  assert.equal(parseFrameRate('60/1'), 60);
  assert.ok(Math.abs(parseFrameRate('24000/1001') - 24000 / 1001) < 1e-12);
  assert.equal(parseFrameRate('0/0'), null);
  assert.equal(parseFrameRate('0'), null);
  assert.equal(parseFrameRate('2000/1'), null);
  assert.equal(resolveVideoFps({ frame_rate: '24000/1001', fps: 23.98 }, 30), 24000 / 1001);
  assert.equal(resolveVideoFps({ fps: 24 }, 30), 24);
  assert.equal(resolveVideoFps(undefined, 5), 5);
  assert.equal(estimateFpsFromDelta(0.2), 5);
  assert.equal(estimateFpsFromDelta(1 / 24), 24);
  assert.equal(estimateFpsFromDelta(1 / 30), 30);
  assert.equal(estimateFpsFromDelta(1 / 60), 60);
  assert.ok(Math.abs(estimateFpsFromDelta(1001 / 24000) - 24000 / 1001) < 1e-9);
});

test('paused frame stepping advances to every distinct frame without drift at 5, 24, 30, 60 and 23.976 fps', () => {
  for (const fps of [5, 24, 30, 60]) {
    const bounds = { minSec: 0, maxSec: 1, durationSec: 1 };
    let t = 0;
    const forwardFrames = [0];
    for (let i = 1; i < fps; i++) {
      t = stepVideoFrameSeconds(t, 1, fps, bounds);
      const frameStart = i / fps;
      const frameEnd = (i + 1) / fps;
      assert.ok(t >= frameStart && t < frameEnd, `fps=${fps} step=${i} t=${t} not in [${frameStart}, ${frameEnd})`);
      // Rounded millisecond saved-frame timestamps also remain inside the displayed frame's interval.
      const savedSec = Math.round(t * 1000) / 1000;
      assert.ok(savedSec >= frameStart && savedSec < frameEnd, `fps=${fps} step=${i} savedSec=${savedSec}`);
      forwardFrames.push(Math.floor((t + 0.0001) * fps));
    }
    assert.deepEqual(forwardFrames, Array.from({ length: fps }, (_, i) => i), `forward fps=${fps}`);

    // Stepping forward past the final frame stays cleanly on the final frame.
    assert.equal(stepVideoFrameSeconds(t, 1, fps, bounds), t);

    // Stepping backward traverses every distinct frame back to 0 without skipping or repeating.
    const backwardFrames = [fps - 1];
    for (let i = fps - 2; i >= 0; i--) {
      t = stepVideoFrameSeconds(t, -1, fps, bounds);
      const frameStart = i / fps;
      const frameEnd = (i + 1) / fps;
      assert.ok(t >= frameStart && t < frameEnd, `fps=${fps} back=${i} t=${t}`);
      backwardFrames.push(Math.floor((t + 0.0001) * fps));
    }
    assert.deepEqual(backwardFrames, Array.from({ length: fps }, (_, i) => fps - 1 - i), `backward fps=${fps}`);
    assert.equal(t, 0);
  }

  // Mid-frame pause at 5fps (0.350s displays Frame 1) steps forward to Frame 2 and backward to Frame 0.
  const fiveBounds = { minSec: 0, maxSec: 1, durationSec: 1 };
  const midFwd = stepVideoFrameSeconds(0.35, 1, 5, fiveBounds);
  assert.ok(midFwd >= 0.4 && midFwd < 0.6);
  const midBack = stepVideoFrameSeconds(0.35, -1, 5, fiveBounds);
  assert.equal(midBack, 0);

  // Ended at duration (1.0s displays Frame 4 at 5fps) steps backward directly to Frame 3.
  const fromEnd = stepVideoFrameSeconds(1.0, -1, 5, fiveBounds);
  assert.ok(fromEnd >= 0.6 && fromEnd < 0.8);

  // Exact rational 24000/1001 keeps alignment even 100 seconds into a clip.
  const ntsc = 24000 / 1001;
  const longBounds = { minSec: 0, maxSec: 100.1, durationSec: 100.1 };
  let ntscT = 2300 / ntsc;
  for (let i = 1; i <= 10; i++) {
    ntscT = stepVideoFrameSeconds(ntscT, 1, ntsc, longBounds);
    const k = 2300 + i;
    assert.ok(ntscT >= k / ntsc && ntscT < (k + 1) / ntsc, `ntsc step ${k}`);
  }
});
