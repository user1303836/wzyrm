import assert from 'node:assert/strict';
import { test } from 'node:test';
import { applyChannelMove, dropChannel, stepChannel } from '../src/lib/channelOrder.ts';

const [scratch, a, hidden, b, c, d] = ['_', 'a', 'hidden', 'b', 'c', 'd'].map((id, position) => ({
  id, slug: id, kind: id === '_' ? 'scratchpad' : 'stream', position,
  category_id: position >= 4 ? 'studio' : null
}));
const channels = [scratch, a, hidden, b, c, d];
const root = { id: null, channels: [a, b] };
const studio = { id: 'studio', channels: [c, d] };
const empty = { id: 'empty', channels: [] };

test('dropping before or after a row keeps hidden channels and excludes Scratchpad', () => {
  const up = dropChannel(b.id, root, 0);
  const down = dropChannel(a.id, root, 2);
  assert.deepEqual(up, { channel_id: 'b', category_id: null, before_id: 'a' });
  assert.deepEqual(applyChannelMove(channels, up).map(ch => ch.id), ['_', 'b', 'a', 'hidden', 'c', 'd']);
  const moved = applyChannelMove(channels, down);
  assert.deepEqual(moved.map(ch => ch.id), ['_', 'hidden', 'b', 'a', 'c', 'd']);
  assert.deepEqual(moved.map(ch => ch.position), [0, 1, 2, 3, 4, 5]);
  assert.equal(moved[0], scratch);
  assert.equal(applyChannelMove(channels, { ...up, channel_id: scratch.id }), channels);
  assert.equal(applyChannelMove(channels, { ...up, before_id: 'gone' }), channels);
  assert.equal(applyChannelMove(channels, { ...up, category_id: 'studio' }), channels);
  assert.equal(dropChannel(a.id, root, 1), undefined);
  assert.equal(dropChannel(b.id, root, 1), undefined);
  assert.equal(channels[1], a);
  assert.equal(a.position, 1);
});

test('Alt arrows move one visible step and cross group boundaries, including empty groups', () => {
  const groups = [root, studio, empty];
  assert.equal(stepChannel(a.id, groups, -1), undefined);
  assert.equal(stepChannel(hidden.id, groups, 1), undefined);
  assert.deepEqual(stepChannel(c.id, groups, 1), dropChannel(c.id, studio, 2));
  assert.deepEqual(stepChannel(d.id, groups, -1), dropChannel(d.id, studio, 0));
  const enter = stepChannel(b.id, groups, 1);
  assert.deepEqual(enter, { channel_id: b.id, category_id: 'studio', before_id: c.id });
  const moved = applyChannelMove(channels, enter);
  assert.deepEqual(moved.filter(ch => ch.category_id === 'studio').map(ch => ch.id), ['b', 'c', 'd']);
  assert.equal(b.category_id, null);
  const leave = stepChannel(c.id, groups, -1);
  assert.equal(applyChannelMove(channels, leave).find(ch => ch.id === 'c').category_id, null);
  assert.deepEqual(stepChannel(d.id, groups, 1), dropChannel(d.id, empty, 0));
  assert.equal(stepChannel(d.id, [root, studio], 1), undefined);
});
