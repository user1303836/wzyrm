import assert from 'node:assert/strict';
import { test } from 'node:test';
import { controlPosition, controlValue, dialArc, dragPosition, parameterWheel, positionValue } from '../src/lib/sampler/control.ts';
import { curvePoints, envelopePoints } from '../src/lib/sampler/controlGraphics.ts';
import { envelope } from '../src/lib/sampler/dsp/envelope.ts';
import { compilePatch, defaultPatch } from '../src/lib/sampler/types.ts';

test('reset uses the exact default inside the current range, including frame boundaries', () => {
  assert.equal(controlValue(0, 5, 260), 5);
  assert.equal(controlValue(100, 0, 80), 80);
  assert.equal(controlValue(25, 0, 100), 25);
  assert.equal(controlValue(47777 / 48000, 1 / 48000, 1), 47777 / 48000);
  assert.equal(controlValue(undefined, 0, 1), undefined);
  assert.equal(controlValue(NaN, 0, 1), undefined);
  assert.equal(controlValue(33.141, 0, 260, 0.1), 33.1);
});

test('mouse notches move once, Shift uses the fine step and horizontal scroll is ignored', () => {
  const wheel = parameterWheel();
  const move = (deltaY, deltaMode = 0, shiftKey = false, deltaX = 0) =>
    wheel({ deltaY, deltaMode, shiftKey, deltaX, timeStamp: 0 }, 0.1, 0.5);
  assert.equal(move(-120), 0.5);
  assert.equal(move(100), -0.5);
  assert.equal(move(-3, 1), 0.5);
  assert.equal(move(1, 1), -0.5);
  assert.equal(move(1, 2), -0.5);
  assert.equal(move(-100, 0, true), 0.1);
  assert.equal(move(0, 0, true, 100), -0.1);
  assert.equal(move(0, 0, false, 100), 0);
});

test('trackpad pixels accumulate only within one gesture, direction and precision', () => {
  const wheel = parameterWheel();
  const move = (deltaY, timeStamp, shiftKey = false) =>
    wheel({ deltaY, deltaX: 0, deltaMode: 0, shiftKey, timeStamp }, 1, 5);
  assert.equal(move(-12, 10), 0);
  assert.equal(move(-12, 20), 0);
  assert.equal(move(-8, 30), 5);
  assert.equal(move(20, 40), 0);
  assert.equal(move(-10, 50), 0);
  assert.equal(move(-20, 60), 5);
  assert.equal(move(20, 70), 0);
  assert.equal(move(10, 500), 0);
  assert.equal(move(20, 510, true), 0);
  assert.equal(move(10, 520, true), -1);
});

test('the 270 degree dial reads clockwise from the left or from noon', () => {
  assert.deepEqual(dialArc(-1, false), { start: -135, angle: -135, sweep: 0 });
  assert.deepEqual(dialArc(1.1, false), { start: -135, angle: 135, sweep: 270 });
  assert.deepEqual(dialArc(0.5, true), { start: 0, angle: 0, sweep: 0 });
  assert.deepEqual(dialArc(0.25, true), { start: 0, angle: -67.5, sweep: -67.5 });
  assert.deepEqual(dialArc(0.75, true), { start: 0, angle: 67.5, sweep: 67.5 });
});

test('gain, pitch, curves and stretch have musical centers, and drags invert each scale', () => {
  for (const [min, max, scale, unity] of [
    [-48, 12, 'bipolar', 0], [-24, 24, 'bipolar', 0], [-1, 1, 'bipolar', 0],
    [25, 400, 'ratio', 100], [0, 3000, 'time', 750], [5, 260, 'linear', 132.5]
  ]) {
    assert.equal(controlPosition(unity, min, max, scale), 0.5);
    for (let i = 0; i <= 100; i++) {
      const value = positionValue(i / 100, min, max, scale);
      assert.ok(Math.abs(controlPosition(value, min, max, scale) - i / 100) < 1e-12);
    }
    assert.equal(positionValue(-1, min, max, scale), min);
    assert.equal(positionValue(2, min, max, scale), max);
  }
  assert.equal(controlPosition(50, 25, 400, 'ratio'), 0.25);
  assert.equal(controlPosition(200, 25, 400, 'ratio'), 0.75);
  assert.equal(controlPosition(0, 0, 0, 'time'), 0);
});

test('dragging up raises a parameter, Shift slows by ten and the ends do not accumulate overshoot', () => {
  assert.equal(dragPosition(0.25, -45, false), 0.5);
  assert.equal(dragPosition(0.25, -45, true), 0.275);
  assert.equal(dragPosition(0.5, 90, true), 0.45);
  assert.equal(dragPosition(0.1, 90, false), 0);
  assert.equal(dragPosition(0.9, -90, false), 1);
});

test('rise and fall pads trace the audible curve, including its midpoint and both endpoints', () => {
  for (const tension of [-1, -0.3, 0.25, 1]) {
    for (const rise of [16, -16]) {
      const y = rise > 0 ? 20 : 4;
      const points = curvePoints(tension, 3, y, 32, rise).split(' ').map(pair => pair.split(',').map(Number));
      assert.deepEqual(points[0], [3, y]);
      assert.deepEqual(points.at(-1), [35, y - rise]);
      assert.ok(points.some(([x]) => x === 19));
      for (const [x, height] of points) {
        assert.ok(Math.abs(height - (y - rise * envelope.curve((x - 3) / 32, tension))) < 0.0051);
      }
    }
  }
});

test('the envelope overview follows output time and draws zero-length stages vertically', () => {
  const patch = defaultPatch(2);
  const p = compilePatch({
    ...patch, adsr: { ...patch.adsr, attackSec: 0.4, decaySec: 0.8, sustain: 0.75, releaseSec: 1 },
    timestretch: { ...patch.timestretch, enabled: true, stretchRatio: 2 }
  }, 96000, 48000);
  assert.equal(envelopePoints(p), '0.00,16.00 10.00,0.00 10.00,0.00 30.00,4.00 75.00,4.00 100.00,16.00');
  assert.equal(curvePoints(1, 0, 16, 0, 16), '0.00,16.00 0.00,0.00');
});
