import assert from 'node:assert/strict';
import { writeFileSync } from 'node:fs';
import { gzipSync } from 'node:zlib';

export function distribution(samples) {
  const sorted = [...samples].sort((a, b) => a - b);
  const at = p => sorted[Math.ceil(p * sorted.length) - 1];
  return { p50: at(.5), p95: at(.95), p99: at(.99), max: at(1) };
}

const end = e => e.ts + e.dur;
const sum = events => events.reduce((s, e) => s + e.dur, 0) / 1000;

// Use the renderer's outermost task spans, not a sum of nested JS/layout/paint events.
// An overrun stays in its original rAF interval, even if it misses multiple refreshes.
export function analyze(events) {
  const marks = events.filter(e => e.name === 'bench:frame').sort((a,b) => a.ts - b.ts);
  assert.ok(marks.length >= 2, 'No frame markers');
  const start = marks[0].ts, stop = marks.at(-1).ts;
  const renderer = events.filter(e => e.pid === marks[0].pid && e.ts < stop && (e.ts + (e.dur || 0)) >= start);
  const main = renderer.filter(e => e.tid === marks[0].tid).sort((a,b) => a.ts - b.ts);
  const spans = main.filter(e => e.ph === 'X' && e.dur);
  const tasks = spans.filter(e => e.name === 'RunTask');
  assert.ok(tasks.length, 'Missing renderer tasks');
  function busy(begin, finish) {
    let until = begin, duration = 0;
    for (const task of tasks) {
      if (task.ts >= finish) break;
      if (end(task) <= until) continue;
      duration += Math.min(end(task), finish) - Math.max(until, task.ts);
      until = end(task);
    }
    return duration / 1000;
  }
  const frames = marks.slice(1).map((m, i) => busy(marks[i].ts, m.ts));
  const intervals = marks.slice(1).map((m, i) => (m.ts - marks[i].ts) / 1000);
  const calls = spans.filter(e => e.name === 'FunctionCall');
  const layouts = spans.filter(e => e.name === 'Layout');
  const paints = spans.filter(e => e.name === 'Paint');
  const inputs = main.filter(e => e.name === 'bench:input');
  const ready = main.filter(e => e.name === 'bench:ready');
  const inputPaint = [], block = [];
  for (const [i, mark] of inputs.entries()) {
    const paint = paints.find(e => e.ts >= (ready[i] ?? mark).ts && e.ts < (inputs[i+1]?.ts ?? stop));
    assert.ok(paint, 'Missing paint for input ' + i);
    inputPaint.push((end(paint) - mark.ts) / 1000);
    block.push(busy(mark.ts, end(paint)));
  }
  const decodes = renderer.filter(e => e.ph === 'X' && e.name === 'Decode Image');
  const within = ms => 100 * frames.filter(n => n <= ms).length / frames.length;
  return {
    frames: frames.length, ...distribution(frames), within240: within(4.16), within120: within(8.33),
    over120: frames.filter(n => n > 8.33).length, long: tasks.filter(e => e.dur > 16000).length,
    forced: layouts.filter(l => calls.some(c => c.ts <= l.ts && end(c) >= end(l))).length,
    taskMs: busy(start, stop), paintMs: sum(paints), paints: paints.length,
    decode: decodes.length, decodeMs: sum(decodes), mainDecodeMs: sum(decodes.filter(e => e.tid === marks[0].tid)),
    interval: distribution(intervals), inputPaint, block, work: frames
  };
}

export async function trace(page, name, workload) {
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable');
  const metrics = async () => Object.fromEntries((await cdp.send('Performance.getMetrics')).metrics.map(m => [m.name, m.value]));
  const events = [];
  cdp.on('Tracing.dataCollected', ({ value }) => events.push(...value));
  const finished = new Promise(resolve => cdp.once('Tracing.tracingComplete', resolve));
  await page.evaluate(() => {
    performance.clearResourceTimings();
    performance.setResourceTimingBufferSize(5000);
    window.mutations = 0;
    window.changes = new MutationObserver(entries => { window.mutations += entries.length; });
    window.changes.observe(document.querySelector('[data-wzyrm-part="feed"]'), {
      subtree: true, childList: true, attributes: true, characterData: true
    });
  });
  await cdp.send('Tracing.start', { categories: 'toplevel,blink.user_timing,devtools.timeline,disabled-by-default-devtools.timeline' });
  const before = await metrics();
  await page.evaluate(() => new Promise(resolve => {
    function frame() {
      performance.mark('bench:frame');
      window.pulse = requestAnimationFrame(frame);
      resolve();
    }
    requestAnimationFrame(frame);
  }));
  await workload();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => {
    cancelAnimationFrame(window.pulse);
    window.changes.disconnect();
    resolve();
  }))));
  const after = await metrics();
  await cdp.send('Tracing.end');
  await finished;
  await cdp.detach();
  if (process.env.PERF_TRACE) writeFileSync(process.env.PERF_TRACE + '-' + name + '.json.gz', gzipSync(JSON.stringify({traceEvents: events})));
  const info = await page.evaluate(() => {
    const resources = performance.getEntriesByType('resource');
    const searches = resources.filter(r => new URL(r.name).pathname === '/api/v1/search').map(r => r.duration);
    const walker = document.createTreeWalker(document, NodeFilter.SHOW_ALL);
    let nodes = 1;
    while (walker.nextNode()) nodes++;
    const mounted = document.querySelectorAll('[data-wzyrm-part="feed"] [data-item-id]').length;
    const mutations = window.mutations;
    performance.clearMarks();
    return { nodes, mounted, mutations, requests: resources.length, searches };
  });
  return {
    ...analyze(events), ...info,
    layout: after.LayoutCount - before.LayoutCount, recalc: after.RecalcStyleCount - before.RecalcStyleCount,
    layoutMs: 1000 * (after.LayoutDuration - before.LayoutDuration),
    recalcMs: 1000 * (after.RecalcStyleDuration - before.RecalcStyleDuration),
    scriptMs: 1000 * (after.ScriptDuration - before.ScriptDuration)
  };
}
