import assert from 'node:assert/strict';
import { test } from 'node:test';
import { closeContext, closePage } from './browser/hub.mjs';

test('closePage drains routes with behavior: wait before closing the page', async () => {
  const events = [];
  const finishDrain = Promise.withResolvers();
  let closed = false;
  const page = {
    isClosed: () => closed,
    async unrouteAll(opts) {
      events.push(['unrouteAll', opts]);
      await finishDrain.promise;
      events.push(['unrouteAll:done']);
    },
    async close() {
      events.push(['close']);
      closed = true;
    }
  };

  const closing = closePage(page);
  await Promise.resolve();
  assert.deepEqual(events, [['unrouteAll', { behavior: 'wait' }]]);
  assert.equal(closed, false);

  finishDrain.resolve();
  await closing;
  assert.deepEqual(events, [
    ['unrouteAll', { behavior: 'wait' }],
    ['unrouteAll:done'],
    ['close']
  ]);
  assert.equal(closed, true);

  // Subsequent close on an already-closed page is a clean no-op.
  await closePage(page);
  await closePage(null);
  assert.equal(events.length, 3);
});

test('closeContext drains all open pages and context routes before closing context', async () => {
  const events = [];
  let ctxClosed = false;
  const openPage = {
    isClosed: () => false,
    async unrouteAll(opts) {
      events.push(['page1:unrouteAll', opts]);
    }
  };
  const alreadyClosedPage = {
    isClosed: () => true,
    async unrouteAll() {
      events.push(['page2:unexpected']);
    }
  };
  const context = {
    isClosed: () => ctxClosed,
    pages: () => [openPage, alreadyClosedPage],
    async unrouteAll(opts) {
      events.push(['context:unrouteAll', opts]);
    },
    async close() {
      events.push(['context:close']);
      ctxClosed = true;
    }
  };

  await closeContext(context);
  assert.deepEqual(events, [
    ['page1:unrouteAll', { behavior: 'wait' }],
    ['context:unrouteAll', { behavior: 'wait' }],
    ['context:close']
  ]);
  assert.equal(ctxClosed, true);

  // Already-closed context is a clean no-op.
  await closeContext(context);
  await closeContext(undefined);
  assert.equal(events.length, 3);
});

test('closePage and closeContext propagate genuine errors without swallowing them', async () => {
  const failingPage = {
    isClosed: () => false,
    async unrouteAll() {
      throw new Error('route drain failure');
    },
    async close() {}
  };
  await assert.rejects(() => closePage(failingPage), /route drain failure/);

  const failingContext = {
    isClosed: () => false,
    pages: () => [],
    async unrouteAll() {
      throw new Error('context drain failure');
    },
    async close() {}
  };
  await assert.rejects(() => closeContext(failingContext), /context drain failure/);
});
