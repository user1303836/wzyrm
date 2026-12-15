import { test } from 'node:test';
import assert from 'node:assert/strict';
import { hubLocation, hubPinControl, storageLocation } from '../src/lib/hubPins.ts';

const channel = { id: 'c', name: 'Live audio', slug: 'audio' };
const file = { id: 'a', storage_mode: 'managed' };
const post = { id: 'p', attachments: [file] };
const channelPin = { target_kind: 'channel', target_id: channel.id };
const postPin = { target_kind: 'item', target_id: post.id };
const filePin = { target_kind: 'attachment', target_id: file.id };

test('the cache is on the hub even if the library lives on an external drive', () => {
  assert.equal(hubLocation(' Studio ', false), 'Studio');
  assert.equal(hubLocation('Studio', true), 'this Mac');
  assert.equal(hubLocation('   ', false), 'hub');
  assert.equal(hubLocation(undefined, false), 'hub');
  assert.equal(storageLocation({ volume_label: 'RAID' }, 'Studio', true), 'RAID (offline copies on Studio)');
  assert.equal(storageLocation({ volume_label: 'This computer' }, 'Studio', false), 'Studio');
  assert.equal(storageLocation({ volume_label: 'This Mac' }, 'Studio', true), 'Studio (including offline copies)');
  assert.equal(storageLocation({}, 'this Mac', true), 'this Mac (including offline copies)');
  assert.equal(storageLocation({ backend: 's3' }, 'Studio', true), 'S3 (offline copies on Studio)');
});

test('the file action never silently removes a channel pin or a post pin', () => {
  for (const [pin, name] of [[channelPin, '#Live audio'], [postPin, 'entire post']]) {
    const changes = [];
    const control = hubPinControl('Studio', [pin], channel, (...args) => changes.push(args), post, file);
    assert.equal(control.status, 'Kept on Studio');
    assert.equal(control.entry.label, 'Managed by ' + name);
    assert.equal(control.entry.kind, 'submenu');
    assert.equal(control.entry.onSelect, undefined);
    assert.deepEqual(changes, []);
    const [action] = control.entry.items;
    assert.equal(action.label, 'Stop keeping ' + name + ' on Studio');
    action.onSelect();
    assert.deepEqual(changes, [[pin.target_kind, pin.target_id, false]]);
  }
});

test('overlapping pins offer separate, explicitly scoped actions', () => {
  const changes = [];
  const control = hubPinControl('Studio', [filePin, postPin, channelPin], channel, (...args) => changes.push(args), post, file);
  assert.equal(control.entry.label, 'Managed by #Live audio');
  assert.deepEqual(control.entry.items.map(a => a.label), [
    'Remove this file’s pin on Studio', 'Stop keeping entire post on Studio', 'Stop keeping #Live audio on Studio'
  ]);
  control.entry.items[0].onSelect();
  assert.deepEqual(changes, [['attachment', 'a', false]]);
});

test('direct pin actions name the hub and never offer to cache linked originals', () => {
  const changes = [];
  const change = (...args) => changes.push(args);
  const keep = hubPinControl('this Mac', [], channel, change, post, file);
  assert.equal(keep.entry.label, 'Keep on this Mac');
  keep.entry.onSelect();
  const stop = hubPinControl('hub', [channelPin], channel, change);
  assert.equal(stop.entry.label, 'Stop keeping on hub');
  stop.entry.onSelect();
  assert.deepEqual(changes, [['attachment', 'a', true], ['channel', 'c', false]]);
  const linked = { ...file, storage_mode: 'linked' };
  assert.equal(hubPinControl('Studio', [channelPin], channel, change, post, linked), null);
  assert.equal(hubPinControl('Studio', [], channel, change, { attachments: [linked] }), null);
  const mixed = { ...post, attachments: [file, linked] };
  assert.equal(hubPinControl('Studio', [], channel, change, mixed).entry.label, 'Keep managed files on Studio');
});
