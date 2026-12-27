import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DAY_MS,
  HOUR_MS,
  MINUTE_MS,
  createExpiryScheduler,
  describeItemExpiry,
  nextExpiryDelayMs
} from '../src/lib/expiry.ts';

const BASE = Date.parse('2026-12-27T18:00:00.000Z');
const fakeExact = (iso) => `EXACT(${iso})`;

function isoAt(offsetMs) {
  return new Date(BASE + offsetMs).toISOString();
}

test('describeItemExpiry formats multi-day, multi-hour, multi-minute, <60s, exact 0ms, and past-deadline states', () => {
  const cases = [
    { offsetMs: 14 * DAY_MS, state: 'upcoming', value: '14d', label: 'Expires in 14d' },
    { offsetMs: 14 * DAY_MS - 1_000, state: 'upcoming', value: '14d', label: 'Expires in 14d' },
    { offsetMs: 2 * DAY_MS, state: 'upcoming', value: '2d', label: 'Expires in 2d' },
    { offsetMs: 23.5 * HOUR_MS, state: 'upcoming', value: '1d', label: 'Expires in 1d' },
    { offsetMs: 23 * HOUR_MS, state: 'upcoming', value: '23h', label: 'Expires in 23h' },
    { offsetMs: 3 * HOUR_MS, state: 'upcoming', value: '3h', label: 'Expires in 3h' },
    { offsetMs: 59.5 * MINUTE_MS, state: 'upcoming', value: '1h', label: 'Expires in 1h' },
    { offsetMs: 59 * MINUTE_MS, state: 'upcoming', value: '59m', label: 'Expires in 59m' },
    { offsetMs: 5 * MINUTE_MS, state: 'upcoming', value: '5m', label: 'Expires in 5m' },
    { offsetMs: 90_000, state: 'upcoming', value: '2m', label: 'Expires in 2m' },
    { offsetMs: 89_999, state: 'upcoming', value: '1m', label: 'Expires in 1m' },
    { offsetMs: 65_000, state: 'upcoming', value: '1m', label: 'Expires in 1m' },
    { offsetMs: MINUTE_MS, state: 'upcoming', value: '1m', label: 'Expires in 1m' },
    { offsetMs: MINUTE_MS - 1, state: 'imminent', value: '<1m', label: 'Expires in <1m' },
    { offsetMs: 30_000, state: 'imminent', value: '<1m', label: 'Expires in <1m' },
    { offsetMs: 3_000, state: 'imminent', value: '<1m', label: 'Expires in <1m' },
    { offsetMs: 1, state: 'imminent', value: '<1m', label: 'Expires in <1m' },
    { offsetMs: 0, state: 'due', value: '', label: 'Due for removal' },
    { offsetMs: -1_000, state: 'due', value: '', label: 'Due for removal' },
    { offsetMs: -60_000, state: 'due', value: '', label: 'Due for removal' },
    { offsetMs: -222_000, state: 'due', value: '', label: 'Due for removal' },
    { offsetMs: -HOUR_MS, state: 'due', value: '', label: 'Due for removal' }
  ];

  for (const tc of cases) {
    const iso = isoAt(tc.offsetMs);
    const result = describeItemExpiry(iso, BASE, fakeExact);
    assert.ok(result, `expected display for offset ${tc.offsetMs}`);
    assert.equal(result.state, tc.state, `state mismatch for offset ${tc.offsetMs}`);
    assert.equal(result.value, tc.value, `value mismatch for offset ${tc.offsetMs}`);
    assert.equal(result.label, tc.label, `label mismatch for offset ${tc.offsetMs}`);
    assert.equal(result.remainingMs, tc.offsetMs);

    if (tc.offsetMs <= 0) {
      assert.equal(result.prefix, '');
      assert.equal(result.title, `Expired EXACT(${iso}) — awaiting removal`);
      assert.ok(!result.label.includes('Expires in'), `past deadline must never promise countdown: ${result.label}`);
      assert.ok(!result.title.startsWith('Expires '), `past deadline title must not contradict timestamp: ${result.title}`);
    } else {
      assert.equal(result.prefix, 'Expires in');
      assert.equal(result.title, `Expires EXACT(${iso})`);
      assert.ok(!result.title.includes('Expired'), `future title must not claim expired: ${result.title}`);
    }
  }
});

test('describeItemExpiry returns null for missing or invalid timestamps', () => {
  assert.equal(describeItemExpiry(null, BASE), null);
  assert.equal(describeItemExpiry(undefined, BASE), null);
  assert.equal(describeItemExpiry('', BASE), null);
  assert.equal(describeItemExpiry('not-a-timestamp', BASE), null);
});

test('nextExpiryDelayMs schedules far-away, near-deadline, final-minute, and already-expired delays accurately', () => {
  // Multi-day far-away item caps at 1h default so it never polls wastefully.
  assert.equal(nextExpiryDelayMs(BASE + 14 * DAY_MS, BASE), HOUR_MS);
  // Multi-hour item wakes at exact 2h30m transition (30m + 1ms).
  assert.equal(nextExpiryDelayMs(BASE + 3 * HOUR_MS, BASE), 30 * MINUTE_MS + 1);
  // Multi-minute item wakes at exact 4m30s transition (30s + 1ms).
  assert.equal(nextExpiryDelayMs(BASE + 5 * MINUTE_MS, BASE), 30_001);
  // Near-deadline (65s) wakes at 5_001ms to flip from 1m -> <1m, NOT after a stale 60s interval.
  assert.equal(nextExpiryDelayMs(BASE + 65_000, BASE), 5_001);
  // Exact 60s wakes in 1ms to flip to <1m.
  assert.equal(nextExpiryDelayMs(BASE + MINUTE_MS, BASE), 1);
  // Final minute schedules exact remaining ms right at expiry boundary.
  assert.equal(nextExpiryDelayMs(BASE + 59_999, BASE), 59_999);
  assert.equal(nextExpiryDelayMs(BASE + 3_500, BASE), 3_500);
  assert.equal(nextExpiryDelayMs(BASE + 1, BASE), 1);
  // Exact 0ms and past deadlines stop scheduling completely.
  assert.equal(nextExpiryDelayMs(BASE, BASE), null);
  assert.equal(nextExpiryDelayMs(BASE - 1_000, BASE), null);
  assert.equal(nextExpiryDelayMs(BASE - 60_000, BASE), null);
  assert.equal(nextExpiryDelayMs(BASE - 222_000, BASE), null);
  assert.equal(nextExpiryDelayMs(Number.NaN, BASE), null);
});

test('stepping via nextExpiryDelayMs from 65s crosses 1m -> <1m -> Due for removal with only 2 wakeups', () => {
  const deadline = BASE + 65_000;
  const iso = new Date(deadline).toISOString();
  let now = BASE;
  const labels = [describeItemExpiry(iso, now, fakeExact).label];
  let steps = 0;

  while (steps < 10) {
    const delay = nextExpiryDelayMs(deadline, now);
    if (delay === null) break;
    now += delay;
    steps += 1;
    labels.push(describeItemExpiry(iso, now, fakeExact).label);
  }

  assert.equal(steps, 2);
  assert.equal(now, deadline);
  assert.deepEqual(labels, ['Expires in 1m', 'Expires in <1m', 'Due for removal']);
});

test('createExpiryScheduler shares one adaptive timer, reconciles on wake events, and cleans up completely', () => {
  let currentNow = BASE;
  let nextTimerId = 1;
  const timers = new Map();
  const winListeners = new Map();
  const docListeners = new Map();

  const add = (map) => (type, fn) => {
    if (!map.has(type)) map.set(type, new Set());
    map.get(type).add(fn);
  };
  const remove = (map) => (type, fn) => {
    map.get(type)?.delete(fn);
  };

  const fakeWin = {
    setTimeout(cb, ms) {
      const id = nextTimerId++;
      timers.set(id, { cb, ms, dueAt: currentNow + ms });
      return id;
    },
    clearTimeout(id) {
      timers.delete(id);
    },
    addEventListener: add(winListeners),
    removeEventListener: remove(winListeners)
  };
  const fakeDoc = {
    hidden: false,
    addEventListener: add(docListeners),
    removeEventListener: remove(docListeners)
  };

  const scheduler = createExpiryScheduler({
    now: () => currentNow,
    targetWindow: fakeWin,
    targetDocument: fakeDoc
  });

  const farTicks = [];
  const nearTicks = [];
  const unsubFar = scheduler.subscribe(BASE + 14 * DAY_MS, (t) => farTicks.push(t));
  const unsubNear = scheduler.subscribe(BASE + 3_000, (t) => nearTicks.push(t));

  assert.equal(scheduler.size, 2);
  assert.equal(timers.size, 1, 'must share a single active timer');
  const [firstTimer] = [...timers.values()];
  assert.equal(firstTimer.ms, 3_000);

  // Simulate an early wakeup 2ms before deadline: must not notify early or hot-spin.
  currentNow = BASE + 2_998;
  firstTimer.cb();
  assert.deepEqual(nearTicks, []);
  assert.deepEqual(farTicks, []);
  assert.equal(timers.size, 1);
  const [rearmedTimer] = [...timers.values()];
  assert.equal(rearmedTimer.ms, 25);

  // Advance to the actual expiry deadline: only near subscriber wakes, then timer re-arms for far subscriber's remaining wake delay.
  currentNow = BASE + 3_000;
  rearmedTimer.cb();
  assert.deepEqual(nearTicks, [BASE + 3_000]);
  assert.deepEqual(farTicks, []);
  assert.equal(timers.size, 1);
  const [farTimer] = [...timers.values()];
  assert.equal(farTimer.ms, HOUR_MS - 3_000);

  // Hidden visibilitychange must be ignored.
  fakeDoc.hidden = true;
  for (const fn of docListeners.get('visibilitychange') ?? []) fn();
  assert.equal(farTicks.length, 0);

  // Resuming tab after sleep past the 14d deadline reconciles both subscribers and stops arming timers.
  fakeDoc.hidden = false;
  currentNow = BASE + 14 * DAY_MS + 222_000;
  for (const fn of docListeners.get('visibilitychange') ?? []) fn();
  assert.deepEqual(farTicks, [currentNow]);
  assert.equal(nearTicks.at(-1), currentNow);
  assert.equal(timers.size, 0, 'all expired items must leave zero active timers');

  // Focus wake still reconciles while mounted.
  currentNow += 5_000;
  for (const fn of winListeners.get('focus') ?? []) fn();
  assert.equal(farTicks.at(-1), currentNow);

  // Unsubscribing all items detaches every listener and clears timers.
  unsubNear();
  unsubFar();
  assert.equal(scheduler.size, 0);
  assert.equal(timers.size, 0);
  for (const set of winListeners.values()) assert.equal(set.size, 0);
  for (const set of docListeners.values()) assert.equal(set.size, 0);
});

test('describeItemExpiry default exact-time hover title stays grammatical and consistent with visible state', () => {
  const futureIso = isoAt(5 * MINUTE_MS);
  const pastIso = isoAt(-222_000);
  const future = describeItemExpiry(futureIso, BASE);
  const past = describeItemExpiry(pastIso, BASE);

  assert.ok(future && past);
  assert.match(future.title, /^Expires /);
  assert.ok(!future.title.includes('Expires at '));
  assert.match(past.title, /^Expired .+ — awaiting removal$/);
  assert.ok(!past.title.includes('Expired at '));
});

test('createExpiryScheduler handles re-entrant unsubscribe inside onTick cleanly', () => {
  let currentNow = BASE;
  let nextId = 1;
  const timers = new Map();
  const fakeWin = {
    setTimeout(cb, ms) { const id = nextId++; timers.set(id, { cb, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    addEventListener() {},
    removeEventListener() {}
  };
  const scheduler = createExpiryScheduler({ now: () => currentNow, targetWindow: fakeWin, targetDocument: null });

  let unsubA = () => {};
  const ticksA = [];
  const ticksB = [];
  unsubA = scheduler.subscribe(BASE + 2_000, (t) => {
    ticksA.push(t);
    unsubA();
  });
  const unsubB = scheduler.subscribe(BASE + 10_000, (t) => ticksB.push(t));

  const [t1] = [...timers.values()];
  assert.equal(t1.ms, 2_000);
  currentNow = BASE + 2_000;
  t1.cb();

  assert.deepEqual(ticksA, [BASE + 2_000]);
  assert.deepEqual(ticksB, []);
  assert.equal(scheduler.size, 1);
  assert.equal(timers.size, 1);
  const [t2] = [...timers.values()];
  assert.equal(t2.ms, 8_000);

  currentNow = BASE + 10_000;
  t2.cb();
  assert.deepEqual(ticksB, [BASE + 10_000]);
  assert.equal(timers.size, 0);
  unsubB();
  assert.equal(scheduler.size, 0);
});
