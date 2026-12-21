import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setImmediate } from 'node:timers/promises';
import { clearLibrarySearch, createLibraryPager } from '../src/lib/library.ts';

const files = { lens: 'files', sort: 'size_desc', scope: { source: 'hub', kind: 'all' } };
const audio = { ...files, lens: 'audio', sort: 'name_asc' };

function page(total, start, limit) {
  const rows = Array.from({ length: Math.min(limit, total - start) }, (_, i) => ({ attachment_id: 'id' + (i + start) }));
  return { rows, items: [{ id: 'post' }], total_count: total, total_files: total, has_more: start + limit < total };
}

function library(t, read) {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  let state, published;
  const pager = createLibraryPager(read, value => { published = value; });
  t.after(pager.subscribe(value => { state = value; }));
  return {
    pager, state: () => state, published: () => published,
    async open(query) {
      t.after(pager.open(query));
      t.mock.timers.tick(100);
      await setImmediate();
    }
  };
}

test('load more keeps attachment order, reuses owners, and a live refresh preserves the loaded prefix', async t => {
  const calls = [];
  const { pager, state, published, open } = library(t, async (_, offset, limit) => {
    calls.push([offset, limit]);
    return page(215, offset, limit);
  });
  await open(files);
  assert.equal(published().rows.length, 100);
  await Promise.all([pager.more(), pager.more()]);
  assert.equal(state().page.rows.length, 200);
  await pager.more();
  await pager.more();
  assert.equal(published().items.length, 1);
  assert.deepEqual(published().rows, page(215, 0, 215).rows);
  assert.equal(published().has_more, false);
  await open({ ...files, scope: { ...files.scope, revision: 1 } });
  assert.equal(state().page.rows.length, 215);
  assert.deepEqual(calls, [[0, 100], [100, 100], [200, 100], [0, 200], [200, 15]]);
});

test('Back restores the previously loaded rows without inflating subsequent searches', async t => {
  const { published, open } = library(t, async (_, offset, limit) => page(580, offset, limit));
  const restored = { ...files, scope: { ...files.scope, restore: { rows: 300 } } };
  await open(restored);
  assert.equal(published().rows.length, 300);
  await open({ ...restored, filename: 'another' });
  assert.equal(published().rows.length, 100);
});

test('changing audio filters cancels stale requests and distinguishes loading, failure and empty results', async t => {
  const stale = Promise.withResolvers();
  let signal, failure = true;
  const { pager, state, published, open } = library(t, async (query, offset, limit, abort) => {
    if (query.text === 'mar') {
      signal = abort;
      return stale.promise;
    }
    if (failure) throw new Error('offline');
    return page(0, offset, limit);
  });
  await open({ ...audio, text: 'mar' });
  assert.deepEqual(state(), { loading: true, error: false, page: null });
  await open({ ...audio, text: 'marimba' });
  assert.equal(signal.aborted, true);
  assert.deepEqual(state(), { loading: false, error: true, page: null });
  failure = false;
  await pager.retry();
  stale.resolve(page(10, 0, 100));
  await setImmediate();
  assert.equal(state().loading, false);
  assert.equal(state().error, false);
  assert.equal(published().total_count, 0);
});

test('a failed append is retryable and a moved boundary reloads the visible range once', async t => {
  const calls = [];
  const { pager, state, published, open } = library(t, async (_, offset, limit) => {
    calls.push([offset, limit]);
    if (calls.length === 2) throw new Error('offline');
    if (calls.length === 3) return page(105, offset - 1, limit);
    return page(105, offset, limit);
  });
  await open(audio);
  await pager.more();
  assert.equal(state().error, true);
  assert.equal(published().rows.length, 100);
  await pager.retry();
  assert.deepEqual(calls, [[0, 100], [100, 100], [100, 100], [0, 200]]);
  assert.deepEqual(published().rows, page(105, 0, 105).rows);
  assert.equal(state().error, false);
});

test('an early arrow command waits for matching rows and cannot audition a superseded query', async t => {
  const first = Promise.withResolvers(), second = Promise.withResolvers();
  const { pager, published, open } = library(t, query => query.text === 'cat' ? first.promise : second.promise);
  const played = [];
  await open({ ...audio, text: 'cat' });
  pager.whenReady(() => played.push('stale'));
  await open({ ...audio, text: 'catch' });
  pager.whenReady(() => played.push(published().rows[0].attachment_id));
  first.reject(new Error('aborted'));
  await setImmediate();
  assert.deepEqual(played, []);
  second.resolve(page(1, 0, 100));
  await setImmediate();
  assert.deepEqual(played, ['id0']);
  pager.whenReady(() => played.push('now'));
  assert.deepEqual(played, ['id0', 'now']);
});

test('Escape clears a nonempty library search before workspace selection or focus', () => {
  const event = { key: 'Escape', preventDefault() { this.defaultPrevented = true; }, stopPropagation() { this.stopped = true; } };
  for (const key of ['Tab', 'ArrowDown', 'a', 'b']) assert.equal(clearLibrarySearch({ ...event, key }, 'sample'), false);
  assert.equal(clearLibrarySearch(event, ''), false);
  assert.equal(clearLibrarySearch({ ...event, isComposing: true }, 'sample'), false);
  assert.equal(clearLibrarySearch(event, 'sample'), true);
  assert.ok(event.defaultPrevented && event.stopped);
});
