import assert from 'node:assert/strict';
import { test } from 'node:test';
import { continuesCapture } from '../src/lib/feed.ts';
import { formatTimeExact } from '../src/lib/format.ts';
import { fromOtherDevice } from '../src/lib/transfers.ts';

const at = (minutes, seconds = 0) => new Date(2026, 11, 14, 14, minutes, seconds).toISOString();
const first = { channel_id: 'general', author_kind: 'human', source_device: 'mac', created_at: at(0) };

test('rapid captures share the previous line through five minutes, in chronological order', () => {
  assert.equal(continuesCapture(undefined, first), false);
  const next = { ...first, source_device: ' Mac ', created_at: at(5) };
  assert.equal(continuesCapture(first, next), true);
  assert.equal(continuesCapture(next, { ...first, created_at: at(10) }), true);
  assert.equal(continuesCapture(next, first), false);
  assert.equal(continuesCapture(first, { ...next, created_at: at(5, 1) }), false);
  assert.equal(continuesCapture(first, { ...next, created_at: 'invalid' }), false);
});

test('midnight, device, author, channel and conversation changes start a new line', () => {
  const midnight = new Date(2026, 11, 15).getTime();
  assert.equal(continuesCapture(
    { ...first, created_at: new Date(midnight - 1).toISOString() },
    { ...first, created_at: new Date(midnight).toISOString() }
  ), false);
  for (const change of [
    { source_device: 's25' }, { source_device: '' }, { author_kind: 'agent' }, { actor_id: 'second' },
    { author_name: 'Other' }, { thread_id: 't' }, { channel_id: 'notes' }
  ]) {
    assert.equal(continuesCapture(first, { ...first, ...change }), false, JSON.stringify(change));
  }
  const unknown = { ...first, source_device: undefined };
  assert.equal(continuesCapture(unknown, unknown), false);
});

test('pins, threads, queued captures and tab dumps break groups on both sides', () => {
  for (const props of [
    { pinned: true }, { reply_thread_id: 't' }, { reply_count: 1 }, { _queued: true },
    { metadata: { kind: 'tab_dump' } }
  ]) {
    const boundary = { ...first, ...props };
    assert.equal(continuesCapture(first, boundary), false);
    assert.equal(continuesCapture(boundary, first), false);
  }
});

test('local labels stay quiet and the exact timestamp includes date and seconds', () => {
  const local = { name: 'Mac', id: 'a' };
  assert.equal(fromOtherDevice(' mac ', undefined, local), false);
  assert.equal(fromOtherDevice('Old name', 'device:a', local), false);
  assert.equal(fromOtherDevice('s25', 'device:b', local), true);
  assert.equal(formatTimeExact(at(14, 8)), new Date(at(14, 8)).toLocaleString([], {
    dateStyle: 'long', timeStyle: 'medium'
  }));
});
