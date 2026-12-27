import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildDateFilter, buildPresetDateFilter, createLocalDayRollover, localDayDate, localDayKey,
  localDayEndISO, localDayStartISO, localYMDFromISO, matchesDateFilter, monthGrid,
  msUntilNextLocalDay, orderedRange, parseDateInput, refreshDateFilter, resolveDateFilterParams,
  shiftDays, shiftMonths, toLocalYMD, watchLocalDay
} from '../src/lib/dateFilter.ts';
import { formatDateDivider } from '../src/lib/format.ts';
import { stackDays } from '../src/lib/duplicateStacks.ts';
import { matchFeedItem } from '../src/lib/feed.ts';

const now = new Date(2026, 11, 14, 0, 15);

test('month grids always show six full Sunday-first weeks, even for a four-week February', () => {
  for (let month = 1; month <= 12; month++) {
    const prefix = `2026-${String(month).padStart(2, '0')}`;
    const weeks = monthGrid(`${prefix}-14`);
    assert.equal(weeks.length, 6);
    for (const week of weeks) {
      assert.equal(week.length, 7);
      week.forEach((day, i) => assert.equal(new Date(day).getUTCDay(), i));
    }
    const days = weeks.flat();
    assert.equal(new Set(days).size, 42);
    assert.equal(days.filter((day) => day.startsWith(prefix)).length, new Date(2026, month, 0).getDate());
    assert.equal(days.indexOf(prefix + '-01'), new Date(2026, month - 1, 1).getDay());
    assert.equal(Date.parse(days.at(-1)) - Date.parse(days[0]), 41 * 86400000);
  }
  assert.equal(monthGrid('2026-02-01')[0][0], '2026-02-01');
  assert.equal(monthGrid('2026-02-01')[5][6], '2026-03-14');
});

test('leap days, Saturday starts, and adjacent months line up across year boundaries', () => {
  const leap = monthGrid('2024-02-29');
  assert.equal(leap[0][0], '2024-01-28');
  assert.equal(leap[4][4], '2024-02-29');
  assert.equal(leap[4][5], '2024-03-01');
  assert.equal(monthGrid('2022-01-12')[0][0], '2021-12-26');
  assert.equal(monthGrid('2022-01-12')[5][1], '2022-01-31');
  assert.equal(monthGrid('2026-12-01')[5][6], '2027-01-09');
  assert(!monthGrid('2100-02-01').flat().includes('2100-02-29'));
});

test('navigation crosses daylight saving and year changes, clamping long months', () => {
  assert.equal(shiftDays('2026-03-07', 2), '2026-03-09');
  assert.equal(shiftDays('2026-11-02', -2), '2026-10-31');
  assert.equal(shiftDays('2027-01-01', -1), '2026-12-31');
  assert.equal(shiftMonths('2024-01-31', 1), '2024-02-29');
  assert.equal(shiftMonths('2024-02-29', -12), '2023-02-28');
  assert.equal(shiftMonths('2026-12-31', 1), '2027-01-31');
  assert.equal(shiftMonths('2026-03-31', -1), '2026-02-28');
});

test('natural input parses explicitly in the local calendar year', () => {
  for (const text of ['2026-12-14', '12/14/2026', 'Dec 14', 'Dec 14 2026', 'December 14, 2026', ' DEC.  14 ', 'today']) {
    assert.equal(parseDateInput(text, now), '2026-12-14', text);
  }
  assert.equal(parseDateInput('Dec 14, 2025', now), '2025-12-14');
  assert.equal(parseDateInput('Sept. 9,2024', now), '2024-09-09');
  assert.equal(parseDateInput('2/9/2026', now), '2026-02-09');
  assert.equal(parseDateInput('feb 29, 2024', now), '2024-02-29');
  assert.equal(parseDateInput('Yesterday', now), '2026-12-13');
  assert.equal(parseDateInput('yesterday', new Date(2026, 0, 1)), '2025-12-31');
  assert.equal(toLocalYMD(now), '2026-12-14');
});

test('invalid or incomplete dates do not roll over into a different month or broaden a query', () => {
  for (const text of [
    '', ' ', 'tomorrowish', 'Jan', 'Oct 0', 'April 31', 'Feb 29', '2/29/2025', '14/12/2026',
    '2026-12', '2026-02-30', '2026-00-01', '2026-12-32', '0000-01-01', '2026-01-01T00:00:00Z',
    '12/14/26', 'Dec 14, 20', 'Dec 14 nope', 'Janua 1'
  ]) {
    assert.equal(parseDateInput(text, now), null, text);
  }
  assert.equal(localDayStartISO('2026-02-30'), undefined);
  assert.equal(localDayEndISO('2026-13-01'), undefined);
  assert.equal(buildDateFilter('range', '2026-12-01', null), null);
  assert.equal(buildDateFilter('exact', '2026-02-30'), null);
  assert.equal(buildDateFilter('before', '2026-11-31'), null);
  assert.equal(buildDateFilter('after', null), null);
  assert.equal(resolveDateFilterParams({ mode: 'range', from: '2026-12-01', to: '2026-12-32' }), null);
});

test('two-click ranges are ordered in either direction and allow the same day twice', () => {
  const first = '2026-12-08';
  const last = '2026-12-14';
  const filter = { mode: 'range', from: first, to: last };
  assert.deepEqual(orderedRange(last, first), [first, last]);
  assert.deepEqual(buildDateFilter('range', last, first), filter);
  assert.deepEqual(buildDateFilter('range', first, last), filter);
  assert.deepEqual(buildDateFilter('range', first, first), { mode: 'range', from: first, to: first });
  const params = resolveDateFilterParams({ mode: 'range', from: last, to: first });
  assert.deepEqual(params, resolveDateFilterParams(filter));
  assert.equal(params.cacheKey, 'range:2026-12-08..2026-12-14');
  assert.equal(params.after, new Date(2026, 11, 8).toISOString());
  assert.equal(params.before, new Date(2026, 11, 14, 23, 59, 59, 999).toISOString());
  assert.equal(params.searchExpr, `after:${params.after} before:${params.before}`);
});

test('Exact, After and Before preserve inclusive local bounds, cache keys and search syntax', () => {
  for (const [month, day] of [[2, 8], [10, 1], [11, 14]]) {
    const start = new Date(2026, month, day);
    const ymd = toLocalYMD(start);
    const after = start.toISOString();
    const before = new Date(2026, month, day, 23, 59, 59, 999).toISOString();
    assert.equal(localYMDFromISO(after), ymd);
    assert.equal(localYMDFromISO(before), ymd);
    for (const mode of ['after', 'before', 'exact']) {
      const value = buildDateFilter(mode, ymd);
      assert.deepEqual(value, mode === 'before' ? { mode, to: ymd } : { mode, from: ymd });
      const params = resolveDateFilterParams(value);
      assert.equal(params.cacheKey, `${mode}:${ymd}`);
      assert.equal(params.after, mode === 'before' ? undefined : after);
      assert.equal(params.before, mode === 'after' ? undefined : before);
      assert.equal(params.searchExpr, mode === 'exact' ? `after:${after} before:${before}`
        : mode === 'after' ? `after:${after}` : `before:${before}`);
    }
  }
  assert.equal(resolveDateFilterParams(null), null);
  assert.equal(resolveDateFilterParams({ mode: 'range' }), null);
  assert.equal(resolveDateFilterParams({ mode: 'range', to: '2026-01-01' }).after, undefined);
  assert.equal(resolveDateFilterParams({ mode: 'range', from: '2026-01-01' }).before, undefined);
});

test('presets cover the requested number of local calendar days including today', () => {
  const date = new Date(2026, 0, 3);
  assert.deepEqual(buildPresetDateFilter('today', date), { mode: 'exact', from: '2026-01-03', preset: 'today' });
  for (const [preset, from, label] of [
    ['7d', '2025-12-28', 'Last 7d'], ['30d', '2025-12-05', 'Last 30d'], ['month', '2026-01-01', 'This month']
  ]) {
    const value = buildPresetDateFilter(preset, date);
    assert.deepEqual(value, { mode: 'range', from, to: '2026-01-03', preset });
    assert.equal(resolveDateFilterParams(value, date).label, label);
  }
});

test('localDayKey and msUntilNextLocalDay compute exact local midnight boundaries', () => {
  const beforeMidnight = new Date(2026, 11, 27, 23, 59, 39, 0);
  assert.equal(localDayKey(beforeMidnight), '2026-12-27');
  assert.equal(msUntilNextLocalDay(beforeMidnight), 21_000);

  const exactMidnight = new Date(2026, 11, 28, 0, 0, 0, 0);
  assert.equal(localDayKey(exactMidnight), '2026-12-28');
  assert.equal(msUntilNextLocalDay(exactMidnight), 86_400_000);

  const nyeHalfSec = new Date(2026, 11, 31, 23, 59, 59, 500);
  assert.equal(localDayKey(nyeHalfSec), '2026-12-31');
  assert.equal(msUntilNextLocalDay(nyeHalfSec), 500);

  const leapEve = new Date(2024, 1, 28, 23, 59, 0, 0);
  assert.equal(localDayKey(leapEve), '2024-02-28');
  assert.equal(msUntilNextLocalDay(leapEve), 60_000);
  assert.equal(toLocalYMD(localDayDate('2024-02-29')), '2024-02-29');
});

function createFakeHost(initialDate) {
  let current = initialDate;
  let nextId = 1;
  const timers = new Map();
  const winListeners = new Map();
  const docListeners = new Map();
  const add = (map, type, fn) => {
    if (!map.has(type)) map.set(type, new Set());
    map.get(type).add(fn);
  };
  const remove = (map, type, fn) => {
    map.get(type)?.delete(fn);
  };
  const emit = (map, type) => {
    for (const fn of [...(map.get(type) ?? [])]) fn();
  };
  const targetWindow = {
    addEventListener: (type, fn) => add(winListeners, type, fn),
    removeEventListener: (type, fn) => remove(winListeners, type, fn),
    setTimeout: (cb, ms) => {
      const id = nextId++;
      timers.set(id, { cb, ms });
      return id;
    },
    clearTimeout: (id) => { timers.delete(id); }
  };
  const targetDocument = {
    hidden: false,
    addEventListener: (type, fn) => add(docListeners, type, fn),
    removeEventListener: (type, fn) => remove(docListeners, type, fn)
  };
  return {
    now: () => current,
    setNow: (d) => { current = d; },
    targetWindow,
    targetDocument,
    timers,
    winListeners,
    docListeners,
    emitWin: (type) => emit(winListeners, type),
    emitDoc: (type) => emit(docListeners, type),
    fireTimer: () => {
      const [id, entry] = [...timers.entries()][0] ?? [];
      assert.ok(entry, 'expected an armed timer');
      timers.delete(id);
      entry.cb();
    },
    activeTimerDelay: () => [...timers.values()][0]?.ms,
    listenerCount: () =>
      [...winListeners.values(), ...docListeners.values()].reduce((sum, set) => sum + set.size, 0)
  };
}

test('watchLocalDay rolls over at midnight, handles early wake without spinning, and cleans up completely', () => {
  const host = createFakeHost(new Date(2026, 11, 27, 23, 59, 39, 0));
  const seen = [];
  const stop = watchLocalDay((day, at) => seen.push([day, at.getTime()]), {
    now: host.now,
    targetWindow: host.targetWindow,
    targetDocument: host.targetDocument,
    maxTimerMs: 3_600_000
  });

  assert.equal(host.timers.size, 1);
  assert.equal(host.activeTimerDelay(), 21_000);
  assert.equal(host.listenerCount(), 4);

  // Early timer wakeup 2ms before midnight does not trigger rollover and applies early-wake floor.
  host.setNow(new Date(2026, 11, 27, 23, 59, 59, 998));
  host.fireTimer();
  assert.deepEqual(seen, []);
  assert.equal(host.activeTimerDelay(), 50);

  // Crossing local midnight triggers rollover and arms bounded timer for the new day.
  const midnight = new Date(2026, 11, 28, 0, 0, 0, 40);
  host.setNow(midnight);
  host.fireTimer();
  assert.deepEqual(seen, [['2026-12-28', midnight.getTime()]]);
  assert.equal(host.activeTimerDelay(), 3_600_000);

  // Teardown cancels timer and removes every listener.
  stop();
  stop();
  assert.equal(host.timers.size, 0);
  assert.equal(host.listenerCount(), 0);
});

test('watchLocalDay detects rollover on visibilitychange, focus, pageshow, and online resume', () => {
  for (const trigger of ['visibilitychange', 'focus', 'pageshow', 'online']) {
    const host = createFakeHost(new Date(2026, 11, 27, 22, 0, 0));
    const seen = [];
    const stop = watchLocalDay((day) => seen.push(day), {
      now: host.now,
      targetWindow: host.targetWindow,
      targetDocument: host.targetDocument
    });

    // Hidden tab visibilitychange does not fire rollover yet.
    host.setNow(new Date(2026, 11, 28, 8, 15, 0));
    if (trigger === 'visibilitychange') {
      host.targetDocument.hidden = true;
      host.emitDoc('visibilitychange');
      assert.deepEqual(seen, []);
      host.targetDocument.hidden = false;
      host.emitDoc('visibilitychange');
    } else {
      host.emitWin(trigger);
    }
    assert.deepEqual(seen, ['2026-12-28'], trigger);

    // Repeated wake events on the same day do not duplicate rollover.
    host.emitWin('focus');
    host.emitWin('online');
    host.emitDoc('visibilitychange');
    assert.deepEqual(seen, ['2026-12-28'], trigger);

    stop();
    assert.equal(host.timers.size, 0);
    assert.equal(host.listenerCount(), 0);
  }
});

test('watchLocalDay supports stopping inside onRollover without leaking a follow-up timer', () => {
  const host = createFakeHost(new Date(2026, 11, 27, 23, 59, 50));
  let stop;
  let calls = 0;
  stop = watchLocalDay(() => {
    calls++;
    stop();
  }, {
    now: host.now,
    targetWindow: host.targetWindow,
    targetDocument: host.targetDocument
  });

  host.setNow(new Date(2026, 11, 28, 0, 0, 1));
  host.fireTimer();
  assert.equal(calls, 1);
  assert.equal(host.timers.size, 0);
  assert.equal(host.listenerCount(), 0);
});

test('relative presets roll over cleanly while explicit fixed dates and custom ranges stay pinned', () => {
  const day1 = new Date(2026, 11, 31, 23, 59, 39);
  const day2 = new Date(2027, 0, 1, 0, 0, 5);

  // All relative presets advance bounds across midnight & year/month boundary.
  for (const [preset, expectedFrom, expectedTo, label] of [
    ['today', '2027-01-01', undefined, 'Today'],
    ['7d', '2026-12-26', '2027-01-01', 'Last 7d'],
    ['30d', '2026-12-03', '2027-01-01', 'Last 30d'],
    ['month', '2027-01-01', '2027-01-01', 'This month']
  ]) {
    const before = buildPresetDateFilter(preset, day1);
    assert.equal(refreshDateFilter(before, day1), before);
    const after = refreshDateFilter(before, day2);
    assert.notEqual(after, before);
    assert.equal(after.preset, preset);
    assert.equal(after.from, expectedFrom);
    assert.equal(after.to, expectedTo);
    const resolved = resolveDateFilterParams(before, day2);
    assert.equal(resolved.label, label);
    assert.equal(resolved.after, localDayStartISO(expectedFrom));
    assert.equal(resolved.before, localDayEndISO(expectedTo ?? expectedFrom));
  }

  // Fixed exact date stays pinned to Dec 31, 2026 across midnight while its label stops claiming Today.
  const fixedExact = buildDateFilter('exact', '2026-12-31');
  assert.equal(refreshDateFilter(fixedExact, day2), fixedExact);
  const fixedDay1 = resolveDateFilterParams(fixedExact, day1);
  const fixedDay2 = resolveDateFilterParams(fixedExact, day2);
  assert.equal(fixedDay1.label, 'Today');
  assert.notEqual(fixedDay2.label, 'Today');
  assert.equal(fixedDay2.after, fixedDay1.after);
  assert.equal(fixedDay2.before, fixedDay1.before);
  assert.equal(fixedDay2.cacheKey, 'exact:2026-12-31');

  // Fixed custom range, after, and before remain completely pinned.
  for (const fixed of [
    buildDateFilter('range', '2026-12-25', '2026-12-31'),
    buildDateFilter('after', '2026-12-20'),
    buildDateFilter('before', '2026-12-31')
  ]) {
    assert.equal(refreshDateFilter(fixed, day2), fixed);
    assert.equal(resolveDateFilterParams(fixed, day2).after, resolveDateFilterParams(fixed, day1).after);
    assert.equal(resolveDateFilterParams(fixed, day2).before, resolveDateFilterParams(fixed, day1).before);
    assert.equal(resolveDateFilterParams(fixed, day2).cacheKey, resolveDateFilterParams(fixed, day1).cacheKey);
  }
});

test('createLocalDayRollover refreshes active relative filters, preserves fixed dates, and matches live items', () => {
  const day1 = new Date(2026, 11, 27, 23, 59, 39);
  const day2 = new Date(2026, 11, 28, 0, 0, 5);
  const host = createFakeHost(day1);

  let localDay = localDayKey(day1);
  let dateFilter = buildPresetDateFilter('today', day1);
  const dayEvents = [];
  const filterEvents = [];

  const controller = createLocalDayRollover({
    getDay: () => localDay,
    setDay: (day) => { localDay = day; },
    getDateFilter: () => dateFilter,
    onDayRollover: (day) => dayEvents.push(day),
    onDateFilterRollover: (next, resolved) => {
      dateFilter = next;
      filterEvents.push({ next, resolved });
    }
  }, {
    now: host.now,
    targetWindow: host.targetWindow,
    targetDocument: host.targetDocument
  });

  const stop = controller.start();
  assert.equal(controller.sync(day1), false);

  const nav = { kind: 'channel', slug: 'general', threadId: null };
  const preMidnightNote = {
    id: 'pre', channel_id: 'ch1', channel_slug: 'general', thread_id: null,
    body: 'before midnight', created_at: new Date(2026, 11, 27, 23, 59, 35).toISOString()
  };
  const remotePostMidnight = {
    id: 'remote', channel_id: 'ch1', channel_slug: 'general', thread_id: null,
    body: 'remote after midnight', created_at: new Date(2026, 11, 28, 0, 0, 2).toISOString()
  };
  const localPostMidnight = {
    id: 'local', channel_id: 'ch1', channel_slug: 'general', thread_id: null,
    body: 'local after midnight', created_at: new Date(2026, 11, 28, 0, 0, 4).toISOString()
  };

  // Before midnight, pre-midnight note matches Today.
  const day1Params = resolveDateFilterParams(dateFilter, localDay);
  assert.ok(matchFeedItem(preMidnightNote, nav, { typeFilter: 'all', dateFilter: day1Params, activeChannelId: 'ch1', device: { name: 'mac' } }));

  // Cross midnight: timer triggers rollover to Dec 28.
  host.setNow(day2);
  host.fireTimer();
  assert.equal(localDay, '2026-12-28');
  assert.deepEqual(dayEvents, ['2026-12-28']);
  assert.equal(filterEvents.length, 1);
  assert.deepEqual(dateFilter, { mode: 'exact', from: '2026-12-28', preset: 'today' });

  const day2Params = resolveDateFilterParams(dateFilter, localDay);
  assert.equal(matchesDateFilter(preMidnightNote.created_at, day2Params), false);
  assert.equal(matchFeedItem(preMidnightNote, nav, { typeFilter: 'all', dateFilter: day2Params, activeChannelId: 'ch1', device: { name: 'mac' } }), null);
  assert.ok(matchFeedItem(remotePostMidnight, nav, { typeFilter: 'all', dateFilter: day2Params, activeChannelId: 'ch1', device: { name: 'mac' } }));
  assert.ok(matchFeedItem(localPostMidnight, nav, { typeFilter: 'all', dateFilter: day2Params, activeChannelId: 'ch1', device: { name: 'mac' } }));

  // Switch to a fixed date and cross another midnight: day updates, filter does NOT roll over.
  dateFilter = buildDateFilter('exact', '2026-12-28');
  const day3 = new Date(2026, 11, 29, 0, 0, 5);
  host.setNow(day3);
  host.emitWin('focus');
  assert.equal(localDay, '2026-12-29');
  assert.deepEqual(dayEvents, ['2026-12-28', '2026-12-29']);
  assert.equal(filterEvents.length, 1);
  assert.deepEqual(dateFilter, { mode: 'exact', from: '2026-12-28' });
  const pinnedParams = resolveDateFilterParams(dateFilter, localDay);
  assert.equal(pinnedParams.cacheKey, 'exact:2026-12-28');
  assert.equal(matchesDateFilter(localPostMidnight.created_at, pinnedParams), true);
  assert.equal(matchesDateFilter(new Date(2026, 11, 29, 0, 0, 2).toISOString(), pinnedParams), false);

  stop();
});

test('date dividers and grid day groups update reactively across local midnight', () => {
  const preMidnightISO = new Date(2026, 11, 27, 23, 59, 35).toISOString();
  assert.equal(formatDateDivider(preMidnightISO, '2026-12-27'), 'Today');
  assert.equal(formatDateDivider(preMidnightISO, '2026-12-28'), 'Yesterday');
  assert.notEqual(formatDateDivider(preMidnightISO, '2026-12-29'), 'Yesterday');

  const tile = { kind: 'note', key: 'n1', item: { id: 'n1', created_at: preMidnightISO, body: 'hi' } };
  assert.equal(stackDays([tile], true, false, undefined, '2026-12-27').days[0].label, 'Today');
  assert.equal(stackDays([tile], true, false, undefined, '2026-12-28').days[0].label, 'Yesterday');
});
