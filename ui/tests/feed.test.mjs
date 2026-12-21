import assert from 'node:assert/strict';
import { test } from 'node:test';
import { continuesCapture, selectAttachmentClick, streamGroups } from '../src/lib/feed.ts';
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

test('mixed galleries keep their original order while uploads retain the existing media layout', () => {
  const files = ['image', 'image', 'video', 'image', 'document', 'audio'].map((kind, i) =>
    ({ id: i + 1, kind, metadata: { source_position: i + 1, source_link_id: 'gallery' } }));
  const display = rows => streamGroups(rows).map(group => group.files.map(f => f.id));
  assert.deepEqual(display(files), [[1, 2], [3], [4], [5], [6]]);
  assert.deepEqual(display(files.filter(f => f.id % 2)), [[1], [3], [5]]);
  assert.deepEqual(display(files.map(({ id, kind }) => ({ id, kind }))), [[1, 2, 4], [3], [6], [5]]);
  assert.deepEqual(display([]), []);
});

test('Shift-click and Shift-check select the displayed attachment range without a preview', () => {
  const files = ['document', 'image', 'audio', 'video'].map(kind => ({ id: kind, kind }));
  const scope = streamGroups(files).flatMap(group => group.files);
  const clicks = [];
  const toggle = file => clicks.push(file.id);
  const range = (file, rows) => clicks.push(rows.slice(0, rows.indexOf(file) + 1).map(row => row.id));
  const event = { preventDefault() { this.prevented = true; }, stopPropagation() { this.stopped = true; } };
  for (const checkbox of [false, true]) {
    const shift = { ...event, shiftKey: true };
    assert.equal(selectAttachmentClick(shift, files[0], scope, toggle, range, checkbox), true);
    assert.ok(shift.prevented && shift.stopped);
    assert.deepEqual(clicks.pop(), ['image', 'video', 'audio', 'document']);
  }
  assert.equal(selectAttachmentClick(event, files[1], scope, toggle, range), false);
  assert.equal(selectAttachmentClick({ ...event, metaKey: true }, files[1], scope, toggle, range), true);
  assert.deepEqual(clicks, ['image']);
});
