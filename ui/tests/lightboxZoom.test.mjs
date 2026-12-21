import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  actualSize, doubleClickZoom, fitScale, maxScale, nextScale, panBy, pinchZoom, transformFor, zoomAt
} from '../src/lib/lightboxZoom.ts';
import { canPreviewWithSpace, createSpacePreview } from '../src/lib/lightboxPeek.ts';

test('Space belongs to the focused control even over a thumbnail or on a previewable video', () => {
  const target = (kind, preview = false) => ({
    closest: list => list.split(', ').includes(kind) ? {} : null,
    matches: selector => preview && selector === '[data-preview-id]'
  });
  assert.equal(canPreviewWithSpace(target('button')), false);
  assert.equal(canPreviewWithSpace(target('button', true)), true);
  assert.equal(canPreviewWithSpace(target('video[controls]', true)), false);
  assert.equal(canPreviewWithSpace(target('audio[controls]')), false);
  assert.equal(canPreviewWithSpace(target('article')), true);
});
import { pixelAt, rgbaToHex } from '../src/lib/eyedropper.ts';

const size = (width, height) => ({ width, height });
const point = (x, y) => ({ x, y });
const frame = { image: size(2400, 1600), viewport: size(900, 600) };
const origin = point(0, 0);
const near = (actual, expected) => assert.ok(Math.abs(actual - expected) < 1e-8, `${actual} != ${expected}`);

function imagePoint(frame, view, anchor) {
  const { scale, x, y } = transformFor(frame, view);
  return point((anchor.x - x) / scale + frame.image.width / 2, (anchor.y - y) / scale + frame.image.height / 2);
}

test('double-click preserves the pointed pixel at 1:1, then returns to a centered Fit', () => {
  const anchor = point(-240, 117);
  assert.equal(fitScale(frame), 0.375);
  const actual = doubleClickZoom(frame, null, anchor);
  assert.equal(transformFor(frame, actual).scale, 1);
  assert.deepEqual(imagePoint(frame, actual, anchor), imagePoint(frame, null, anchor));
  assert.equal(doubleClickZoom(frame, actual, anchor), null);
  assert.deepEqual(transformFor(frame, null), { x: 0, y: 0, scale: 0.375 });
});

test('small images stay at native size in Fit and toggle to 200%', () => {
  const small = { ...frame, image: size(400, 300) };
  assert.equal(fitScale(small), 1);
  assert.equal(actualSize(small, null).scale, 1);
  const doubled = doubleClickZoom(small, actualSize(small, null), point(118, 90));
  assert.deepEqual(transformFor(small, doubled), { scale: 2, ...origin });
  assert.equal(doubleClickZoom(small, doubled, origin), null);
});

test('comparison aligns a proof smaller than the pane to the full-size original', () => {
  const proof = { ...frame, image: size(600, 400), peer: frame.image };
  const original = { ...frame, peer: proof.image };
  const view = panBy(original, actualSize(original, null), point(-115, 230));
  const t = transformFor(proof, view);
  assert.equal(t.scale, 4);
  near(t.x, -115);
  near(t.y, 230);
  assert.equal(fitScale(proof), 1);
  assert.equal(fitScale(original), 0.25);
  const fromProof = doubleClickZoom(proof, null, point(30, 55));
  const max = zoomAt(original, null, 1000);
  for (const shared of [null, fromProof, pinchZoom(proof, null, 1.1, origin), actualSize(proof, null), max]) {
    near(transformFor(original, shared).scale * 4, transformFor(proof, shared).scale);
  }
});

test('pinch after pan scales around the cursor and clamps at Fit and the upper limit', () => {
  const view = panBy(frame, zoomAt(frame, null, 1), point(-70, 85));
  const anchor = point(96, -48);
  const before = imagePoint(frame, view, anchor);
  const after = pinchZoom(frame, view, 2.4, anchor);
  near(transformFor(frame, after).scale, 2.4);
  near(imagePoint(frame, after, anchor).x, before.x);
  near(imagePoint(frame, after, anchor).y, before.y);
  assert.equal(pinchZoom(frame, view, 0.1, anchor), null);
  assert.equal(pinchZoom(frame, view, NaN, anchor), view);
  assert.equal(transformFor(frame, pinchZoom(frame, view, 500, anchor)).scale, maxScale(frame));
  assert.equal(nextScale(frame, 1.1, 1), 1.25);
  assert.equal(nextScale(frame, 1.1, -1), 1);
  assert.equal(nextScale(frame, 0.5, -1), fitScale(frame));
});

test('pan clamps both edges, centers the shorter axis, and reclamps on resize', () => {
  const view = panBy(frame, zoomAt(frame, null, 1), point(9000, -9000));
  assert.deepEqual(transformFor(frame, view), { x: 750, y: -500, scale: 1 });
  const large = { ...frame, viewport: size(2200, 1700) };
  assert.deepEqual(transformFor(large, view), { x: 100, y: 0, scale: 1 });
  const wide = { ...frame, image: size(2400, 300) };
  const extreme = panBy(wide, zoomAt(wide, null, 1), point(-5000, 5000));
  assert.deepEqual(transformFor(wide, extreme), { x: -750, y: 0, scale: 1 });
  assert.equal(panBy(frame, null, point(5, 7)), null);
});

test('same-size comparisons stay pixel-locked, even when B drives the gesture', () => {
  const b = structuredClone(frame);
  const first = zoomAt(frame, null, 2, point(112, 41));
  const second = panBy(b, first, point(-120, -180));
  assert.deepEqual(transformFor(frame, first), transformFor(b, first));
  assert.deepEqual(transformFor(frame, second), transformFor(b, second));
  assert.equal(transformFor(frame, second).scale, 2);
});

test('a 2x render shares the same normalized location and visible area in either direction', () => {
  const b = { ...frame, image: size(4800, 3200) };
  const anchor = point(60, 125);
  const first = zoomAt(frame, null, 2, anchor);
  const second = panBy(b, first, point(77, 25));
  const third = pinchZoom(b, second, 0.8, anchor);
  for (const view of [null, first, second, third]) {
    const aPoint = imagePoint(frame, view, anchor);
    const bPoint = imagePoint(b, view, anchor);
    near(bPoint.x, aPoint.x * 2);
    near(bPoint.y, aPoint.y * 2);
    near(transformFor(frame, view).scale, transformFor(b, view).scale * 2);
  }
  const portrait = { ...frame, image: size(450, 3200) };
  assert.equal(transformFor(portrait, first).x, 0);
});

test('short Space taps open once on release without leaving a timer', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const events = [];
  const preview = createSpacePreview((target, peek) => events.push([target, peek]), () => events.push('close'));
  preview.press('a');
  t.mock.timers.tick(179);
  preview.press('repeat');
  assert.deepEqual(events, []);
  assert.equal(preview.release(), true);
  t.mock.timers.tick(500);
  assert.equal(preview.release(), false);
  assert.deepEqual(events, [['a', false]]);
});

test('holding Space peeks until release and ignores repeated keydowns', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const events = [];
  const preview = createSpacePreview((target, peek) => events.push([target, peek]), () => events.push('close'));
  preview.press('b');
  t.mock.timers.tick(180);
  preview.press('repeat');
  t.mock.timers.tick(500);
  assert.deepEqual(events, [['b', true]]);
  preview.release();
  assert.deepEqual(events, [['b', true], 'close']);
});

test('blur or Escape during either phase cancels and swallows stale releases', t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const events = [];
  const preview = createSpacePreview((target, peek) => events.push([target, peek]), () => events.push('close'));
  preview.press('early');
  assert.ok(preview.cancel());
  t.mock.timers.tick(500);
  assert.equal(preview.release(), false);
  preview.press('late');
  t.mock.timers.tick(200);
  assert.ok(preview.cancel());
  assert.equal(preview.cancel(), false);
  assert.equal(preview.release(), false);
  preview.press('next');
  preview.release();
  assert.deepEqual(events, [['late', true], 'close', ['next', false]]);
});

test('RGBA conversion preserves leading zeros, uses uppercase, and ignores alpha', () => {
  assert.equal(rgbaToHex([255, 68, 34, 255]), '#FF4422');
  assert.equal(rgbaToHex(new Uint8ClampedArray([0, 15, 175, 17])), '#000FAF');
});

test('loupe samples the exact cell under the pointer after zoom and pan, never outside the image', () => {
  const view = panBy(frame, zoomAt(frame, null, 2.4), point(-340, 78));
  const { scale, x, y } = transformFor(frame, view);
  const width = frame.image.width * scale, height = frame.image.height * scale;
  const left = 518 + x - width / 2, top = 380 + y - height / 2;
  const bounds = { left, top, width, height };
  assert.deepEqual(pixelAt(point(left + 1314.8 * scale, top + 775.91 * scale), bounds, frame.image), point(1314, 775));
  assert.deepEqual(pixelAt(point(left, top), bounds, frame.image), origin);
  assert.equal(pixelAt(point(left - 0.01, top), bounds, frame.image), null);
  assert.equal(pixelAt(point(left + width, top), bounds, frame.image), null);
  assert.equal(pixelAt(point(left, top + height), bounds, frame.image), null);
});
