import assert from 'node:assert/strict';
import test from 'node:test';
import {
  CONNECT_RETRY_DELAYS_MS,
  isRetryableConnectError,
  retryTransient,
  waitWithSignal
} from '../src/lib/retry.ts';

test('isRetryableConnectError retries transient network/5xx/408/429 and skips 4xx/AbortError', () => {
  assert.equal(isRetryableConnectError(new TypeError('Load failed')), true);
  assert.equal(isRetryableConnectError(new Error('Failed to fetch')), true);
  assert.equal(isRetryableConnectError({ status: 408 }), true);
  assert.equal(isRetryableConnectError({ status: 429 }), true);
  assert.equal(isRetryableConnectError({ status: 502 }), true);
  assert.equal(isRetryableConnectError({ status: 503 }), true);

  assert.equal(isRetryableConnectError({ status: 400 }), false);
  assert.equal(isRetryableConnectError({ status: 401 }), false);
  assert.equal(isRetryableConnectError({ status: 403 }), false);
  assert.equal(isRetryableConnectError({ status: 404 }), false);
  assert.equal(isRetryableConnectError(Object.assign(new Error('Aborted'), { name: 'AbortError' })), false);
});

test('retryTransient recovers with exponential backoff after transient connect failures', async () => {
  const seenDelays = [];
  let calls = 0;
  const result = await retryTransient(
    async () => {
      calls++;
      if (calls <= 2) throw new TypeError('Load failed');
      return 'connected';
    },
    {
      delaysMs: CONNECT_RETRY_DELAYS_MS,
      wait: async (ms) => {
        seenDelays.push(ms);
      }
    }
  );

  assert.equal(result, 'connected');
  assert.equal(calls, 3);
  assert.deepEqual(seenDelays, [250, 600]);
});

test('retryTransient stops immediately on non-retryable HTTP errors like 401', async () => {
  let calls = 0;
  const authErr = Object.assign(new Error('pairing_required'), { status: 401 });
  await assert.rejects(
    retryTransient(
      async () => {
        calls++;
        throw authErr;
      },
      {
        delaysMs: CONNECT_RETRY_DELAYS_MS,
        wait: async () => {
          throw new Error('wait should not run');
        }
      }
    ),
    (err) => err === authErr
  );
  assert.equal(calls, 1);
});

test('retryTransient stops cleanly if signal aborts or shouldContinue turns false', async () => {
  let active = true;
  let calls = 0;
  await assert.rejects(
    retryTransient(
      async () => {
        calls++;
        throw new TypeError('network reset');
      },
      {
        delaysMs: [100, 200],
        shouldContinue: () => active,
        wait: async () => {
          active = false;
        }
      }
    ),
    /network reset/
  );
  assert.equal(calls, 1);

  const ctrl = new AbortController();
  const pending = waitWithSignal(5000, ctrl.signal);
  ctrl.abort();
  await assert.rejects(pending, (err) => err?.name === 'AbortError');
});
