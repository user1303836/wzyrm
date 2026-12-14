import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  buildDateFilter, buildPresetDateFilter, localDayEndISO, localDayStartISO, localYMDFromISO,
  monthGrid, orderedRange, parseDateInput, resolveDateFilterParams, shiftDays, shiftMonths, toLocalYMD
} from '../src/lib/dateFilter.ts';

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
    assert.equal(resolveDateFilterParams(value).label, label);
  }
});
