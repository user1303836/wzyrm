import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  atWindowEdge, dropAction, dropLabel, hitTarget, selectionEntries, selectionFiles
} from '../src/lib/dragTargets.ts';

test('a notes-only selection supplies all Shelf targets without attachment IDs', () => {
  const notes = ['first', 'second', 'third'].map(id => ({ id, body: id }));
  assert.deepEqual(selectionEntries([], notes), [
    { item_id: 'first' }, { item_id: 'second' }, { item_id: 'third' }
  ]);
});

test('mixed selections keep note and attachment identity separate from native text exports', () => {
  const files = [{ id: 'one', item_id: 'album' }, { id: 'two', item_id: 'album' }];
  const note = { id: 'idea', body: 'Website redesign', updated_at: 'now' };
  assert.deepEqual(selectionEntries(files, [note]), [
    { item_id: 'album', attachment_id: 'one' },
    { item_id: 'album', attachment_id: 'two' },
    { item_id: 'idea' }
  ]);
  const exported = selectionFiles(files, [note]);
  assert.deepEqual(exported.slice(0, 2), files);
  assert.equal(exported[2].filename, 'Website redesign.txt');
  assert.match(exported[2].content_url, /^\/api\/v1\/items\/idea\/text/);
  assert.equal(selectionFiles(files, []), files);
});

test('a clipped rail cannot claim hidden rows, adjacent targets never overlap and the drawer works outside it', () => {
  const rail = { left: 0, right: 200, top: 100, bottom: 180 };
  const targets = [
    { id: 'parent', inRail: true, rect: { ...rail, top: 85, bottom: 115 } },
    { id: 'child', inRail: true, rect: { ...rail, top: 115, bottom: 145, left: 18 } },
    { id: 'next', inRail: true, rect: { ...rail, top: 145, bottom: 195 } },
    { id: 'drawer', inRail: false, rect: { left: 810, right: 1240, top: 0, bottom: 800 } }
  ];
  const hit = (x, y) => hitTarget(targets, rail, x, y)?.id;
  assert.equal(hit(20, 99), undefined);
  assert.equal(hit(20, 100), 'parent');
  assert.equal(hit(20, 114.99), 'parent');
  assert.equal(hit(20, 115), 'child');
  assert.equal(hit(17, 135), undefined);
  assert.equal(hit(18, 135), 'child');
  assert.equal(hit(55, 145), 'next');
  assert.equal(hit(55, 180), undefined);
  assert.equal(hit(200, 145), undefined);
  assert.equal(hit(820, 710), 'drawer');
  assert.equal(hitTarget(targets, undefined, 20, 115), undefined);
  assert.equal(hitTarget(targets, rail, 20, 110, 15)?.id, 'child');
  assert.equal(hitTarget(targets, rail, 20, 120, -10)?.id, 'parent');
  assert.equal(hitTarget(targets, rail, 20, 99, 30), undefined);
  assert.equal(hitTarget(targets, rail, 820, 710, 250)?.id, 'drawer');
});

test('only whole post grips move channels, thread and shelf drops always protect originals', () => {
  const entries = selectionEntries([{ id: 'pic', item_id: 'album' }], [{ id: 'idea' }]);
  const files = { kind: 'selection', entries };
  const shelf = { kind: 'shelf', entries };
  const whole = { kind: 'posts', entries: [{ item_id: 'album' }], channelSlug: 'visual' };
  const thread = { kind: 'thread', threadId: 't', label: 'Website-redesign' };
  const drawer = { kind: 'drawer', parentId: 'review', label: 'this thread' };
  const channel = { kind: 'channel', slug: 'audio', label: '#audio' };
  for (const source of [files, shelf, whole]) {
    assert.equal(dropAction(source, thread), 'add');
    assert.equal(dropAction(source, drawer), 'add');
    assert.equal(dropAction(source, { ...drawer, parentId: 'album' }), undefined);
  }
  assert.equal(dropAction({ ...files, threadId: 't' }, thread), undefined);
  assert.equal(dropAction(whole, { kind: 'shelf' }), 'keep');
  assert.equal(dropAction(files, { kind: 'shelf' }), 'keep');
  assert.equal(dropAction(shelf, { kind: 'shelf' }), undefined);
  assert.equal(dropAction(whole, { ...channel, slug: 'visual' }), undefined);
  assert.equal(dropAction(whole, channel), 'move');
  assert.equal(dropAction(files, channel), 'add');
  assert.equal(dropLabel(whole, channel), 'Move to #audio');
  assert.equal(dropLabel(shelf, channel), 'Add 2 items to #audio');
  assert.equal(dropLabel(files, thread), 'Add 2 items to Website-redesign');
  assert.equal(dropLabel(whole, thread), 'Add 1 item to Website-redesign');
});

test('native handoff handles all edges including a jump past the frame', () => {
  for (const [x, y] of [[-2, 35], [3, 220], [1700, 2], [44, 742], [20, 0], [1279, 190]]) {
    assert.ok(atWindowEdge(x, y, 1280, 740));
  }
  assert.equal(atWindowEdge(4, 4, 1280, 740), false);
  assert.equal(atWindowEdge(1276, 736, 1280, 740), false);
});
