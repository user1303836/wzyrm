import assert from 'node:assert/strict';
import { test } from 'node:test';
import { dayHeaderHeight, intersects, marqueeSelection, sheetPreferences } from '../src/lib/contactSheet.ts';
import { selectVisible } from '../src/lib/filesView.ts';
import { duplicateStacks, imageSignatures, stackDays, layoutStacks } from '../src/lib/duplicateStacks.ts';

const square = sheetPreferences(null);
const signature = 'b17ad5ad7ad5ad7a';
const palette = ['#3264eb', '#28be5a'];

function tile(key, blob_hash, dhash, options = {}) {
  const { colors, day = 13, ...extra } = options;
  const created_at = `2026-12-${day}T12:00:00`;
  return {
    key, item: { id: 'post-' + key, created_at },
    att: {
      id: key, item_id: 'post-' + key, kind: 'image', blob_hash, created_at,
      metadata: { dhash, dominant_colors: colors }, ...extra
    }
  };
}

const keys = groups => groups.map(group => group.map(t => t.key));
const flip = bits => (BigInt('0x' + signature) ^ bits).toString(16).padStart(16, '0');

test('exact copies share the available signature without losing their original owner or order', () => {
  const originals = [
    tile('first', 'shared'), tile('other', 'different', 'ffffffffffffffff'),
    tile('second', 'shared', signature), tile('third', 'near', flip(3n))
  ];
  const before = structuredClone(originals);
  const groups = duplicateStacks(originals);
  assert.deepEqual(keys(groups), [['first', 'second', 'third'], ['other']]);
  assert.deepEqual(originals, before);
  assert.ok(originals.every(t => groups.flat().filter(member => member === t).length === 1));
  assert.deepEqual(keys(duplicateStacks(originals.toReversed())), [['third', 'second', 'first'], ['other']]);
});

test('all 64 bits count, with up to four changes on hash evidence alone', () => {
  const a = tile('a', '', signature);
  for (const hash of [signature.toUpperCase(), flip(0x8000010100000001n), flip(0x000fn)]) {
    assert.deepEqual(keys(duplicateStacks([a, tile('b', '', hash)])), [['a', 'b']]);
  }
  for (const bits of [0xfn << 60n | 1n, 0x0101010101000000n, 0x3fn]) {
    assert.deepEqual(keys(duplicateStacks([a, tile('b', '', flip(bits))])), [['a'], ['b']]);
  }
  const leading = ['0000f0a4619b837d', '0000f0a4619b837C'];
  assert.equal(duplicateStacks(leading.map(h => tile(h, null, h))).length, 1);
});

test('a small crop needs corroborating colors and proportions to admit five or six changed bits', () => {
  const source = tile('a', 'png', signature, { colors: palette, width: 720, height: 480 });
  const crop = (bits, options = {}) => tile('b', 'jpeg', flip(bits), {
    colors: ['#29be5a', '#3163ea', '#37b483'], width: 700, height: 460, ...options
  });
  for (const bits of [0n, 1n, 0x1fn, 0x0101010101010000n]) {
    assert.equal(duplicateStacks([source, crop(bits)]).length, 1);
  }
  for (const other of [crop(0x7fn), crop(0n, { width: 300 }), crop(0n, { colors: ['#c11111'] }),
    crop(0x1fn, { colors: undefined }), crop(0x1fn, { width: undefined })]) {
    assert.equal(duplicateStacks([source, other]).length, 2);
  }
});

test('flat colors and low-detail screenshots do not collide on an empty or nearly empty dHash', () => {
  const flat = (name, colors, hash = '0000000000000000') => tile(name, name, hash, { colors, width: 720, height: 480 });
  const images = [
    flat('red', ['#e6283c']), flat('blue', ['#3264eb']), flat('red-jpeg', ['#e5283c']),
    flat('no-colors', []), flat('no-colors-again'), flat('mostly red', ['#e6283c'], '0000000000000001'),
    flat('white', ['#ffffff']), flat('black', ['#000000']), flat('white gradient', ['#ffffff'], 'ffffffffffffffff')
  ];
  assert.deepEqual(keys(duplicateStacks(images)), [
    ['red', 'red-jpeg'], ['blue'], ['no-colors'], ['no-colors-again'], ['mostly red'], ['white'], ['black'], ['white gradient']
  ]);
});

test('a bridge cannot chain together dissimilar endpoints, even when it arrives first', () => {
  const a = tile('a', 'a', signature), b = tile('b', 'b', flip(0xffn)), bridge = tile('bridge', null, flip(0xfn));
  for (const order of [[a, b, bridge], [bridge, a, b], [b, bridge, a]]) {
    const groups = duplicateStacks([...order, tile('a2', 'a'), tile('b2', 'b')]);
    assert.equal(groups.length, 2);
    assert.ok(groups.every(group => group.includes(a) !== group.includes(b)));
    assert.equal(groups.flat().length, 5);
  }
});

test('an ambiguous image joins the first matching band and only one stack', () => {
  const a = tile('a', 'a', flip(0x0f00000000000000n));
  const b = tile('b', 'b', flip(0x000f000000000000n));
  const bridge = tile('bridge', 'c', signature);
  assert.deepEqual(keys(duplicateStacks([a, b, bridge])), [['a'], ['b', 'bridge']]);
});

test('cover favors available resolution then recency, keeping the first match’s sheet position', () => {
  const small = tile('small', 'a', signature, { width: 150, height: 100 });
  const old = tile('old', 'b', signature, { width: 1200, height: 800, day: 11 });
  const recent = tile('recent', 'c', signature, { width: 1200, height: 800 });
  const offline = tile('offline', 'd', signature, { width: 2400, height: 1600, source_offline: true });
  const note = { key: 'note' };
  assert.deepEqual(keys(duplicateStacks([small, note, old, recent, offline])), [['recent', 'small', 'old', 'offline'], ['note']]);
  assert.equal(duplicateStacks([offline, recent, small, old])[0][0], recent);
});

test('missing or malformed signatures, empty blobs and non-images remain independent', () => {
  const tiles = [tile('a', 'same', signature), { key: 'note' },
    ...['audio', 'video', 'file', 'document'].map(kind => tile(kind, 'same', signature, { kind })),
    ...[undefined, null, 0, '', '0', 'fffffffffffffffff', '000000000000000x'].map((hash, i) => tile(String(i), '  ', hash))];
  assert.deepEqual(duplicateStacks(tiles), tiles.map(t => [t]));
  assert.deepEqual(duplicateStacks([]), []);
});

test('days keep their own counts, collapsed days and exact/similar badges, or merge in continuous mode', () => {
  const tiles = [tile('a', 'first', signature), tile('b', 'first'), tile('c', 'third', flip(1n)),
    tile('y', 'first', signature, { day: 12 }), tile('z', 'first', null, { day: 12 })];
  const grouped = stackDays(tiles, true, true);
  assert.equal(grouped.stackCount, 2);
  const [mixed, exact] = grouped.days;
  assert.equal(mixed.tiles[0].stack.compare, tiles[2].att);
  assert.equal(mixed.tiles[1].copyOf, 0);
  assert.equal(mixed.tiles[2].copyOf, undefined);
  assert.equal(exact.tiles[0].stack.compare, tiles[4].att);
  assert.equal(exact.tiles[1].copyOf, undefined);
  assert.deepEqual(grouped.days.map(d => [d.key, d.count]), [['2026-12-13', 3], ['2026-12-12', 2]]);
  const sheet = layoutStacks(grouped, new Set(), new Set(), 800, square);
  assert.deepEqual(sheet.cells.map(c => [c.file.id, c.tile.stack.exact]), [['a', false], ['y', true]]);
  const folded = layoutStacks(grouped, new Set(['2026-12-12']), new Set(['y']), 800, square);
  assert.equal(folded.groups[1].height, dayHeaderHeight);
  assert.equal(folded.groups[1].count, 2);
  assert.deepEqual(folded.cells.map(c => c.file.id), ['a']);
  const combined = stackDays(tiles, false, true);
  assert.equal(combined.stackCount, 1);
  assert.equal(combined.days.length, 1);
  assert.equal(combined.days[0].count, tiles.length);
  const normal = layoutStacks(stackDays(tiles, true, false), new Set(), new Set(), 800, square);
  assert.deepEqual(normal.cells.map(c => c.file.id), tiles.map(t => t.key));
});

test('removing a cover keeps a known signature only while that same image is still on the sheet', () => {
  const original = tile('original', 'same', signature);
  const copy = tile('copy', 'same');
  const edited = tile('edited', 'variant', flip(1n));
  const index = imageSignatures([original, copy, edited]);
  const survivors = [copy, edited];
  const updated = imageSignatures(survivors, index);
  const grouped = stackDays(survivors, true, true, updated);
  assert.equal(grouped.stackCount, 1);
  const opened = layoutStacks(grouped, new Set(), new Set(['original', 'copy']), 680, square);
  assert.deepEqual(opened.cells.map(c => c.file.id), ['copy', 'edited']);
  assert.equal(imageSignatures([edited], updated).size, 1);
  assert.equal(imageSignatures([], updated).size, 0);
  assert.equal(copy.att.metadata.dhash, undefined);
});

test('a narrow justified stack that falls back to squares stays below the preceding panorama', () => {
  const photos = [2, 3, 1, 1].map((ratio, i) =>
    tile(String(i), i < 2 ? String(i) : 'copies', null, { width: 400 * ratio, height: 400 }));
  const grouped = stackDays(photos, true, true);
  const prefs = { ...square, layout: 'justified', size: 110, stackDuplicates: true };
  const { cells } = layoutStacks(grouped, new Set(), new Set(), 270, prefs);
  assert.equal(cells.length, 3);
  const [panorama, wide, stack] = cells;
  assert.ok(wide.y >= panorama.y + panorama.height + 4);
  assert.equal(wide.y, stack.y);
  assert.ok(stack.x >= wide.x + wide.width + 4);
  assert.deepEqual(marqueeSelection(cells, stack, []).map(file => file.id), ['2']);
});

test('square and justified frames reserve room for every member and keep the visible selection scope in order', () => {
  const tiles = [tile('first', 'first'), tile('a', 'shared'), tile('other', 'other'),
    tile('b', 'shared'), tile('c', 'shared'), tile('last', 'last', null, { day: 12 })];
  const groups = stackDays(tiles, true, true);
  for (const layout of ['square', 'justified']) {
    for (const width of [270, 711, 1200]) {
      const prefs = { ...square, layout };
      const closed = layoutStacks(groups, new Set(), new Set(), width, prefs);
      const opened = layoutStacks(groups, new Set(), new Set(['a']), width, prefs);
      assert.deepEqual(closed.cells.map(c => c.file.id), ['first', 'a', 'other', 'last']);
      assert.deepEqual(opened.cells.map(c => c.file.id), ['first', 'a', 'b', 'c', 'other', 'last']);
      assert.deepEqual(opened.groups.map(g => g.count), [5, 1]);
      assert.equal(opened.groups[1].top, opened.groups[0].height);
      const frame = opened.groups[0].frames[0];
      const selected = marqueeSelection(opened.cells, frame, []);
      assert.deepEqual(selected.map(f => f.id), ['a', 'b', 'c']);
      assert.deepEqual(selectVisible([tiles[2].att], selected, false).map(f => f.id), ['other', 'a', 'b', 'c']);
      assert.deepEqual(selectVisible([tiles[2].att, tiles[1].att], selected, true).map(f => f.id), ['other']);
      for (const cell of opened.cells) {
        assert.ok(cell.x >= 0 && cell.x + cell.width <= width + .01 && cell.height > 0);
        assert.ok(cell.y + cell.height <= opened.height);
        if (cell.tile.stack) assert.ok(cell.y >= frame.y + 32 && cell.y + cell.height <= frame.y + frame.height);
        assert.equal(opened.cells.some(other => other !== cell && intersects(cell, other)), false);
      }
    }
  }
});
