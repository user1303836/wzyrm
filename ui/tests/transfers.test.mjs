import { test } from 'node:test';
import assert from 'node:assert/strict';
import { acceptsHandoffs, addArrival, fromOtherDevice, handoffSetting, liveArrival, transfer } from '../src/lib/transfers.ts';
import { itemDragFiles, shelfEntry } from '../src/lib/shelf.ts';

const local = { name: 'Studio', id: 'desktop' };
const remote = { name: 'Galaxy S25', id: 'phone' };
const files = [
  { id: 'a', filename: 'private.wav', kind: 'audio', item_id: 'p' },
  { id: 'b', filename: 'poster.png', kind: 'image', item_id: 'p' }
];
const post = { id: 'p', source_device: remote.name, body: 'Private notes', attachments: files };
const event = { item_id: post.id, client_id: 'phone-tab', actor_id: 'device:phone', payload: post };

test('arrival requires a live, named, remote source and suppresses local echoes', () => {
  assert.equal(liveArrival(event, local, 'main'), true);
  assert.equal(liveArrival(event, remote, 'second-phone-tab'), false);
  assert.equal(liveArrival(event, local, 'phone-tab'), false);
  assert.equal(liveArrival({ ...event, replayed: true }, local, 'main'), false);
  assert.equal(liveArrival({ ...event, payload: {} }, local, 'main'), false);
  assert.equal(fromOtherDevice('   ', 'local-owner', local), false);
  assert.equal(fromOtherDevice('  STUDIO ', 'local-owner', local), false);
  assert.equal(fromOtherDevice('old name', 'device:desktop', local), false);
  assert.equal(fromOtherDevice('Studio Mac', 'local-owner', local), true);
});

test('a handoff addresses only the requested content even after sibling edits', () => {
  const request = { source_device: remote.name, item_id: 'p', attachment_id: 'b', kind: 'image' };
  const entry = transfer(post, remote.name, request);
  assert.deepEqual(entry.files, [files[1]]);
  assert.equal(entry.label, 'poster.png');
  assert.equal(entry.text, '');
  assert.equal(transfer({ ...post, id: 'other' }, remote.name, request), null);
  assert.equal(transfer({ ...post, attachments: [files[0]] }, remote.name, request), null);
  assert.equal(transfer(post, remote.name, { ...request, attachment_id: null }), null);
  assert.equal(transfer({ ...post, attachments: [{ ...files[1], item_id: 'wrong' }] }, remote.name, request), null);
  const batch = { item_id: 'p', kind: 'file', attachment_ids: ['b', 'a', 'b'] };
  assert.deepEqual(transfer(post, remote.name, batch).files, [files[1], files[0]]);
  assert.equal(transfer(post, remote.name, { ...batch, attachment_ids: ['a', 'gone'] }), null);
});

test('text and link transfers do not pick up files added later', () => {
  const request = { item_id: 'p', kind: 'text', source_device: local.name };
  const text = transfer(post, local.name, request);
  assert.equal(text.text, post.body);
  assert.deepEqual(text.files, []);
  assert.deepEqual(itemDragFiles(text.item).map((file) => file.content_url.split('?')[0]), ['/api/v1/items/p/text']);
  assert.deepEqual(shelfEntry(text.item).item.attachments, []);
  assert.equal(post.attachments.length, 2);
  assert.equal(text.source, 'Studio');
  const link = { id: 'p', body: '', links: [{ url: 'https://example.com' }] };
  assert.equal(transfer(link, remote.name, { ...request, kind: 'link' }).text, 'https://example.com');
  assert.equal(transfer({ id: 'p', body: '' }, remote.name, request), null);
});

test('bursts update one card, keep the hovered capture stable and deduplicate handoffs', () => {
  const first = transfer(post, remote.name);
  let queue = [first];
  for (let i = 0; i < 16; i++) queue = addArrival(queue, { item: { id: String(i) } }, true);
  assert.equal(queue.length, 10);
  assert.equal(queue[0], first);
  assert.equal(queue[1].item.id, '15');
  queue = addArrival(queue, { ...first, copied: true }, false);
  assert.equal(queue[0].copied, true);
  assert.equal(queue.filter((entry) => entry.item.id === 'p').length, 1);
});

test('clipboard preference defaults to accepting and respects a saved opt-out', () => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  const values = new Map();
  try {
    Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (k) => values.get(k) } });
    assert.equal(acceptsHandoffs(), true);
    values.set(handoffSetting, 'false');
    assert.equal(acceptsHandoffs(), false);
    values.set(handoffSetting, 'true');
    assert.equal(acceptsHandoffs(), true);
  } finally {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous);
    else delete globalThis.localStorage;
  }
});
