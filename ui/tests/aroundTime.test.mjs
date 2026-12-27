import { test } from 'node:test';
import assert from 'node:assert/strict';
import { applyTimelineChange, compareCaptures, includeJumpTarget, localTime, timelineRows, timeWindows, waveformPeaks } from '../src/lib/aroundTime.ts';

test('time-window labels request exact symmetric intervals in seconds', () => {
  assert.deepEqual(timeWindows.map(({ label, seconds }) => [label, seconds]), [
    ['±15m', 900], ['±1h', 3600], ['±1d', 86400], ['±1w', 604800]
  ]);
});

test('date dividers use local calendar days and keep server order on timestamp ties', () => {
  const morning = new Date(2026, 11, 13, 0, 0, 1).toISOString();
  const evening = new Date(2026, 11, 12, 23, 59, 59).toISOString();
  const rows = timelineRows([evening, morning, morning].map((created_at, id) => ({ id, created_at })));
  assert.deepEqual(rows.map(row => row.item.id), [0, 1, 2]);
  assert(rows[0].divider && rows[1].divider);
  assert.notEqual(rows[0].divider, rows[1].divider);
  assert.equal(rows[2].divider, '');
  assert.equal(rows[1].time, localTime(morning));
  assert.deepEqual(timelineRows([]), []);
});

test('compact audio badges downsample absolute peaks and handle missing or silent audio', () => {
  assert.deepEqual(waveformPeaks(), []);
  assert.deepEqual(waveformPeaks([0, 0]), [2, 2]);
  assert.deepEqual(waveformPeaks([-0.5, 1, 0]), [11, 22, 2]);
  const samples = Array(120).fill(0);
  samples[9] = -1;
  samples[119] = 0.5;
  const peaks = waveformPeaks(samples);
  assert.equal(peaks.length, 12);
  assert.equal(peaks[0], 22);
  assert.equal(peaks.at(-1), 11);
});

test('jumps insert missing results in channel order without moving local drops or replacing live rows', () => {
  const rows = [{ id: '0', _queued: true }, { id: 'C' }, { id: 'A' }];
  assert.equal(includeJumpTarget(rows, { id: 'A' }), rows);
  const ids = (id) => includeJumpTarget(rows, { id }).map((row) => row.id);
  assert.deepEqual(ids('1'), ['0', 'C', 'A', '1']);
  assert.deepEqual(ids('B'), ['0', 'C', 'B', 'A']);
  assert.deepEqual(ids('D'), ['0', 'D', 'C', 'A']);
  assert.equal(rows.length, 3);
});

test('backfilled live posts respect the loaded time window, UTC fractions and ID ties', () => {
  const row = (id, fraction = '') => ({ id, created_at: '2024-07-16T19:30:00' + fraction + 'Z' });
  const rows = [row('local'), row('A', '.000000003'), row('B', '.000000001')];
  rows[0]._queued = true;
  const change = item => applyTimelineChange(rows, item.id, item, { hasOlder: true, hasNewer: true, pinned: false });
  assert.equal(change(row('Z')), rows);
  assert.equal(change(row('0', '.001')), rows);
  assert.deepEqual(change(row('X', '.000000002')).map(r => r.id), ['local', 'A', 'X', 'B']);
  assert.deepEqual(change(row('C', '.000000001')).map(r => r.id), ['local', 'A', 'C', 'B']);
  assert.equal(compareCaptures(row('A', '.100'), row('A', '.1')), 0);
  assert.equal(compareCaptures(row('A'), row('A', '.000000000')), 0);
  const pin = { ...row('X'), pinned_at: row('', '.2').created_at };
  const earlier = { ...row('Y', '.3'), pinned_at: row('', '.1').created_at };
  const pins = { hasOlder: false, hasNewer: false, pinned: true };
  assert.deepEqual(applyTimelineChange([earlier], pin.id, pin, pins), [pin, earlier]);
});
