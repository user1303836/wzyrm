import assert from 'node:assert/strict';
import { test } from 'node:test';
import { analyze } from './browser/perfTrace.mjs';

test('frame work includes missed refreshes without double counting nested events or raster work', () => {
  const event = (name, ts, dur, tid = 1) => ({ name, ts, dur, tid, pid: 42, ph: dur ? 'X' : 'I' });
  const row = analyze([
    event('bench:frame', 1000), event('bench:frame', 35000), event('bench:frame', 51000),
    event('RunTask', 900, 1000), event('RunTask', 2000, 18000), event('FunctionCall', 2050, 4000),
    event('Layout', 3000, 500), event('Layout', 7100, 200), event('RunTask', 19000, 1000),
    event('RunTask', 22000, 5000, 2), event('Decode Image', 22200, 4000, 2),
    event('RunTask', 34600, 900), event('RunTask', 49000, 3000),
    event('bench:input', 2200), event('Paint', 6000, 100), event('bench:ready', 6700), event('Paint', 7500, 350)
  ]);
  assert.deepEqual(row.work, [19.3, 2.5]);
  assert.deepEqual(row.inputPaint, [5.65]);
  assert.equal(row.forced, 1);
  assert.equal(row.long, 1);
  assert.equal(row.within240, 50);
  assert.equal(row.over120, 1);
  assert.equal(row.decodeMs, 4);
  assert.equal(row.mainDecodeMs, 0);
});
