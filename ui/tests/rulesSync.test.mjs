import assert from 'node:assert/strict';
import test from 'node:test';
import { createRulesSync, rewriteRuleChannels } from '../src/lib/rulesSync.ts';

function rule(overrides = {}) {
  return {
    id: 'rule-1',
    name: 'Route1',
    enabled: true,
    priority: 0,
    match_contains: 'loop',
    action_channel_slug: 'audio',
    action_add_tags: [],
    created_at: '2026-01-01T00:00:01.000000000Z',
    ...overrides
  };
}

function makeHarness(initial = []) {
  let latest = initial;
  const sync = createRulesSync(next => { latest = next; });
  if (initial.length) {
    const token = sync.beginRead();
    sync.applyRead(token, initial, { force: true });
  }
  return { sync, rules: () => latest };
}

test('#39 Repro A: delayed PATCH response after remote re-enable never reverts rule to disabled', async () => {
  const initial = rule({ id: 'r1', name: 'Route1', enabled: true });
  const { sync, rules } = makeHarness([initial]);

  const delayedPatch = Promise.withResolvers();
  const patchPromise = sync.update('r1', { enabled: false }, () => delayedPatch.promise);

  // Server commits A's disable and broadcasts WS seq 10
  sync.observeEvent({
    type: 'rules.updated',
    seq: 10,
    timestamp: '2026-01-01T00:00:02.000000000Z',
    payload: [rule({ id: 'r1', name: 'Route1', enabled: false })]
  });
  assert.equal(rules()[0].enabled, false);

  // Client B re-enables Route1 and server broadcasts WS seq 11
  sync.observeEvent({
    type: 'rules.updated',
    seq: 11,
    timestamp: '2026-01-01T00:00:03.000000000Z',
    payload: [rule({ id: 'r1', name: 'Route1', enabled: true })]
  });
  assert.equal(rules()[0].enabled, true);

  // Client A's older PATCH response finally arrives
  delayedPatch.resolve(rule({ id: 'r1', name: 'Route1', enabled: false }));
  const result = await patchPromise;
  assert.equal(result.applied, false);
  assert.equal(rules().length, 1);
  assert.equal(rules()[0].enabled, true);
});

test('#39 Repro B: delayed POST 201 after remote delete never resurrects ghost rule', async () => {
  const { sync, rules } = makeHarness([]);
  const created = rule({ id: 'r-new', name: 'FreshRule', created_at: '2026-01-01T00:00:05.000000000Z' });

  const delayedPost = Promise.withResolvers();
  const createPromise = sync.create(() => delayedPost.promise);

  // WS delivers creation (seq 20)
  sync.observeEvent({
    type: 'rules.updated',
    seq: 20,
    timestamp: '2026-01-01T00:00:05.000000000Z',
    payload: [created]
  });
  assert.deepEqual(rules().map(r => r.id), ['r-new']);

  // Client B deletes the rule; WS delivers empty list (seq 21)
  sync.observeEvent({
    type: 'rules.updated',
    seq: 21,
    timestamp: '2026-01-01T00:00:06.000000000Z',
    payload: []
  });
  assert.deepEqual(rules(), []);

  // Client A's original POST 201 finally resolves
  delayedPost.resolve(created);
  const result = await createPromise;
  assert.equal(result.applied, false);
  assert.deepEqual(rules(), []);
});

test('#39: delayed POST 201 after missed create WS + later delete WS still refuses resurrection', async () => {
  const { sync, rules } = makeHarness([]);
  const created = rule({ id: 'r-missed', created_at: '2026-01-01T00:00:10.000000000Z' });

  const delayedPost = Promise.withResolvers();
  const createPromise = sync.create(() => delayedPost.promise);

  // Even if the create WS was missed, a strictly later snapshot without r-missed supersedes it
  sync.observeEvent({
    type: 'rules.updated',
    seq: 30,
    timestamp: '2026-01-01T00:00:11.000000000Z',
    payload: []
  });

  delayedPost.resolve(created);
  const result = await createPromise;
  assert.equal(result.applied, false);
  assert.deepEqual(rules(), []);
});

test('#39: delayed POST 201 after remote edit preserves the newer remote edit', async () => {
  const { sync, rules } = makeHarness([]);
  const created = rule({ id: 'r-edit', enabled: true, created_at: '2026-01-01T00:00:10.000000000Z' });

  const delayedPost = Promise.withResolvers();
  const createPromise = sync.create(() => delayedPost.promise);

  sync.observeEvent({
    type: 'rules.updated',
    seq: 40,
    timestamp: '2026-01-01T00:00:10.000000000Z',
    payload: [created]
  });
  sync.observeEvent({
    type: 'rules.updated',
    seq: 41,
    timestamp: '2026-01-01T00:00:11.000000000Z',
    payload: [{ ...created, enabled: false }]
  });

  delayedPost.resolve(created);
  const result = await createPromise;
  assert.equal(result.applied, false);
  assert.equal(rules().length, 1);
  assert.equal(rules()[0].enabled, false);
});

test('#39: delayed PATCH after remote delete does not resurrect or mutate deleted rule', async () => {
  const r1 = rule({ id: 'r1', enabled: true });
  const { sync, rules } = makeHarness([r1]);

  const delayedPatch = Promise.withResolvers();
  const patchPromise = sync.update('r1', { enabled: false }, () => delayedPatch.promise);

  sync.observeEvent({
    type: 'rules.updated',
    seq: 50,
    timestamp: '2026-01-01T00:00:12.000000000Z',
    payload: []
  });
  assert.deepEqual(rules(), []);

  delayedPatch.resolve({ ...r1, enabled: false });
  const result = await patchPromise;
  assert.equal(result.applied, false);
  assert.deepEqual(rules(), []);
});

test('#39: HTTP create/update/delete arriving before WS apply immediately and reconcile cleanly', async () => {
  const { sync, rules } = makeHarness([]);
  const r1 = rule({ id: 'r1', created_at: '2026-01-01T00:00:02.000000000Z' });
  const r2 = rule({ id: 'r2', name: 'Earlier', created_at: '2026-01-01T00:00:01.000000000Z' });

  // Unrelated older rule arrives via WS while r1 create is in flight
  const pendingCreate = Promise.withResolvers();
  const createPromise = sync.create(() => pendingCreate.promise);
  sync.observeEvent({
    type: 'rules.updated',
    seq: 60,
    timestamp: '2026-01-01T00:00:01.000000000Z',
    payload: [r2]
  });
  pendingCreate.resolve(r1);
  assert.equal((await createPromise).applied, true);
  assert.deepEqual(rules().map(r => r.id), ['r2', 'r1']);

  // Fast PATCH before WS
  const updated = { ...r1, enabled: false };
  assert.equal((await sync.update('r1', { enabled: false }, async () => updated)).applied, true);
  assert.equal(rules().find(r => r.id === 'r1')?.enabled, false);

  // Fast DELETE before WS
  assert.equal(await sync.remove('r1', async () => {}), true);
  assert.deepEqual(rules().map(r => r.id), ['r2']);
});

test('#39: stale snapshot reads, out-of-order WS replays, offline cache, and reset are guarded', async () => {
  const { sync, rules } = makeHarness([]);
  const r1 = rule({ id: 'r1', enabled: true });
  const r2 = rule({ id: 'r2', enabled: true });

  sync.applyOfflineCache([r1]);
  assert.deepEqual(rules().map(r => r.id), ['r1']);

  const staleRead = sync.beginRead();
  sync.observeEvent({
    type: 'rules.updated',
    seq: 100,
    timestamp: '2026-01-01T00:00:20.000000000Z',
    payload: [r1, r2]
  });
  assert.deepEqual(rules().map(r => r.id), ['r1', 'r2']);

  // Stale GET response and stale WS seq replay are ignored
  assert.equal(sync.applyRead(staleRead, [r1]), false);
  assert.equal(sync.observeEvent({ type: 'rules.updated', seq: 99, payload: [r1] }), false);
  sync.applyOfflineCache([r1]);
  assert.deepEqual(rules().map(r => r.id), ['r1', 'r2']);

  // Session reset invalidates in-flight mutations from the previous library
  const oldCreate = Promise.withResolvers();
  const createPromise = sync.create(() => oldCreate.promise);
  sync.reset();
  assert.deepEqual(rules(), []);
  oldCreate.resolve(rule({ id: 'r-old-lib' }));
  assert.equal((await createPromise).applied, false);
  assert.deepEqual(rules(), []);
});

test('#39: rewriteRuleChannels remaps renamed channels and deduplicates match_channel', () => {
  const renamed = new Map([['old', 'new'], ['dup', 'new']]);
  const mapped = rewriteRuleChannels(
    rule({ match_channel: '#old, dup, keep', action_channel_slug: 'old' }),
    renamed
  );
  assert.equal(mapped.action_channel_slug, 'new');
  assert.equal(mapped.match_channel, '#new,keep');
});
