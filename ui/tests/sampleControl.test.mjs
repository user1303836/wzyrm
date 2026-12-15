import assert from 'node:assert/strict';
import { test } from 'node:test';
import { controlValue, parameterWheel } from '../src/lib/sampler/control.ts';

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
