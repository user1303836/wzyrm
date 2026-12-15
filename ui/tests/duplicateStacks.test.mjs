import assert from 'node:assert/strict';
import { test } from 'node:test';
import { duplicateStacks } from '../src/lib/duplicateStacks.ts';

function tile(key, blob_hash, dhash, kind = 'image') {
  return { key, att: { id: key, kind, blob_hash, metadata: { dhash } } };
}

const keys = groups => groups.map(group => group.map(t => t.key));

test('an exact copy without a dHash joins a near duplicate, preserving every tile and its original owner', () => {
  const originals = [
    tile('first', 'shared'), tile('other', 'different', 'ffffffffffffffff'),
    tile('second', 'shared', '0000000000000000'), tile('third', 'near', '000000000000003f')
  ];
  const before = structuredClone(originals);
  const groups = duplicateStacks(originals);
  assert.deepEqual(keys(groups), [['first', 'second', 'third'], ['other']]);
  assert.deepEqual(originals, before);
  assert.ok(originals.every(t => groups.flat().filter(member => member === t).length === 1));
  assert.deepEqual(keys(duplicateStacks(originals.toReversed())), [['third', 'second', 'first'], ['other']]);
});

test('all 64 bits count, including leading zeroes, mixed case and the sixth bit but never a seventh', () => {
  const a = tile('a', '', '0000000000000000');
  for (const hash of ['0000000000000000', 'F800000000000001', '0101010101010000', '000000000000003F']) {
    assert.deepEqual(keys(duplicateStacks([a, tile('b', '', hash)])), [['a', 'b']]);
  }
  for (const hash of ['fe00000000000000', '0101010101010100', '000000000000007F']) {
    assert.deepEqual(keys(duplicateStacks([a, tile('b', '', hash)])), [['a'], ['b']]);
  }
});

test('a late bridge unions both components without changing the lead or order', () => {
  const tiles = [
    tile('a', 'one', '0000000000000000'), tile('b', 'two', '0000000000000fff'),
    tile('c', 'two'), tile('d', 'one'), tile('bridge', null, '000000000000003f')
  ];
  assert.deepEqual(keys(duplicateStacks(tiles.slice(0, 4))), [['a', 'd'], ['b', 'c']]);
  assert.deepEqual(keys(duplicateStacks(tiles)), [['a', 'b', 'c', 'd', 'bridge']]);
});

test('missing or malformed signatures and non-images remain independent, even with matching hashes', () => {
  const tiles = [tile('a', 'same', '0000000000000000'), { key: 'note' },
    ...['audio', 'video', 'file', 'document'].map(kind => tile(kind, 'same', '0000000000000000', kind)),
    ...[undefined, null, 0, '', '0', 'fffffffffffffffff', '000000000000000x'].map((hash, i) => tile(String(i), '', hash))];
  assert.deepEqual(duplicateStacks(tiles), tiles.map(t => [t]));
  assert.deepEqual(duplicateStacks([]), []);
});
