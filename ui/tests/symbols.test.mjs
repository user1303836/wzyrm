import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  DEFAULT_CATEGORY_SYMBOL,
  DEFAULT_CATEGORY_SYMBOL_ID,
  DEFAULT_CHANNEL_SYMBOL,
  DEFAULT_CHANNEL_SYMBOL_ID,
  DEFAULT_RECENT_SYMBOLS,
  RECENT_SYMBOLS_LIMIT,
  ROW_TINTS,
  ROW_TINT_IDS,
  SCRATCHPAD_SYMBOL_ID,
  SYMBOLS,
  SYMBOL_CATEGORIES,
  bumpRecentSymbol,
  defaultChannelSymbolId,
  filterSymbols,
  getSymbol,
  hasCustomSymbol,
  isRowTintId,
  isSelectableSymbolId,
  loadRecentSymbols,
  normalizeRowTint,
  normalizeSymbolId,
  parseRecentSymbols,
  recentSymbolsStorageKey,
  recordRecentSymbol,
  resolveCategorySymbolId,
  resolveChannelSymbolId,
  tintLabel
} from '../src/lib/symbols.ts';

function mockStorage(t) {
  const store = new Map();
  const prev = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k) => store.get(k) ?? null,
      setItem: (k, v) => store.set(k, String(v)),
      removeItem: (k) => store.delete(k)
    }
  });
  t.after(() => {
    if (prev) Object.defineProperty(globalThis, 'localStorage', prev);
    else delete globalThis.localStorage;
  });
  return store;
}

test('symbol catalog has 40 unique bespoke 16x16 symbols across 5 balanced categories with upright bookshelf', () => {
  assert.equal(SYMBOLS.length, 40);
  assert.equal(SYMBOL_CATEGORIES.length, 5);

  const ids = new Set(SYMBOLS.map((s) => s.id));
  assert.equal(ids.size, 40);

  for (const cat of SYMBOL_CATEGORIES) {
    const inCat = SYMBOLS.filter((s) => s.category === cat);
    assert.equal(inCat.length, 8, `expected 8 symbols in ${cat}`);
    assert.equal(inCat.filter((s) => s.form === 'squared').length, 4);
    assert.equal(inCat.filter((s) => s.form === 'rounded').length, 4);
  }

  for (const sym of [...SYMBOLS, DEFAULT_CHANNEL_SYMBOL, DEFAULT_CATEGORY_SYMBOL]) {
    assert.ok(sym.id && sym.name && sym.shapes.length > 0);
    for (const shape of sym.shapes) {
      assert.ok(['path', 'rect', 'circle', 'ellipse'].includes(shape.tag));
    }
  }

  // Verify straightened 3-book vertical bookshelf (3 upright rect spines, no diagonal tilt)
  const bookshelf = getSymbol('bookshelf');
  assert.equal(bookshelf.id, 'bookshelf');
  assert.equal(bookshelf.name, 'Bookshelf');
  const rects = bookshelf.shapes.filter((s) => s.tag === 'rect');
  assert.equal(rects.length, 3);
  assert.ok(bookshelf.shapes.every((s) => !('transform' in s && s.transform)));
});

test('default channel, category, and scratchpad symbols resolve safely for empty, #, legacy, and unknown values', () => {
  assert.equal(DEFAULT_CHANNEL_SYMBOL_ID, 'chan-def-chamfer');
  assert.equal(DEFAULT_CHANNEL_SYMBOL.name, 'Chamfered Slot');
  assert.equal(DEFAULT_CATEGORY_SYMBOL_ID, 'cat-def-folder');
  assert.equal(DEFAULT_CATEGORY_SYMBOL.name, 'Arch Folder');
  assert.equal(SCRATCHPAD_SYMBOL_ID, 'tray-inbox');

  for (const legacy of ['', '  ', '#', ' # ', '🔥', '📁', 'unknown-id', DEFAULT_CHANNEL_SYMBOL_ID, DEFAULT_CATEGORY_SYMBOL_ID, null, undefined]) {
    assert.equal(normalizeSymbolId(legacy), '');
    assert.equal(hasCustomSymbol(legacy), false);
    assert.equal(isSelectableSymbolId(legacy), false);
    assert.equal(resolveChannelSymbolId({ icon: legacy, kind: 'stream', slug: 'general' }), DEFAULT_CHANNEL_SYMBOL_ID);
    assert.equal(resolveChannelSymbolId({ icon: legacy, kind: 'scratchpad', slug: '_' }), SCRATCHPAD_SYMBOL_ID);
    assert.equal(resolveCategorySymbolId({ icon: legacy }), DEFAULT_CATEGORY_SYMBOL_ID);
  }

  assert.equal(normalizeSymbolId(' matrix-pads '), 'matrix-pads');
  assert.equal(hasCustomSymbol('matrix-pads'), true);
  assert.equal(isSelectableSymbolId('bookshelf'), true);
  assert.equal(resolveChannelSymbolId({ icon: 'rotary-dial', kind: 'stream', slug: 'synth' }), 'rotary-dial');
  assert.equal(resolveChannelSymbolId({ icon: 'orbit-journal', kind: 'scratchpad', slug: '_' }), 'orbit-journal');
  assert.equal(resolveCategorySymbolId({ icon: 'vault-crate' }), 'vault-crate');

  assert.equal(defaultChannelSymbolId({ kind: 'stream', slug: 'general' }), DEFAULT_CHANNEL_SYMBOL_ID);
  assert.equal(defaultChannelSymbolId({ kind: 'scratchpad', slug: '_' }), SCRATCHPAD_SYMBOL_ID);
  assert.equal(defaultChannelSymbolId({ slug: '_' }), SCRATCHPAD_SYMBOL_ID);

  assert.equal(getSymbol('').id, DEFAULT_CHANNEL_SYMBOL_ID);
  assert.equal(getSymbol('#').id, DEFAULT_CHANNEL_SYMBOL_ID);
  assert.equal(getSymbol('nonexistent', 'category').id, DEFAULT_CATEGORY_SYMBOL_ID);
  assert.equal(getSymbol('cat-def-folder').id, DEFAULT_CATEGORY_SYMBOL_ID);
  assert.equal(getSymbol('chan-def-chamfer').id, DEFAULT_CHANNEL_SYMBOL_ID);
});

test('row-wash tints validate strictly against the 7 approved hues and fall back to Monochrome', () => {
  assert.deepEqual([...ROW_TINT_IDS], ['amber', 'coral', 'sage', 'teal', 'sky', 'violet', 'rose']);
  assert.equal(ROW_TINTS.length, 8);
  assert.equal(ROW_TINTS[0].id, null);
  assert.equal(ROW_TINTS[0].label, 'Monochrome');

  for (const hue of ROW_TINT_IDS) {
    assert.equal(isRowTintId(hue), true);
    assert.equal(normalizeRowTint(hue), hue);
    assert.equal(normalizeRowTint(` ${hue} `), hue);
    assert.notEqual(tintLabel(hue), 'Monochrome');
  }
  assert.equal(tintLabel('amber'), 'Amber');
  assert.equal(tintLabel('rose'), 'Rose');

  for (const invalid of ['', ' ', 'none', 'AMBER', 'red', 'blue', '#ff0000', null, undefined]) {
    assert.equal(isRowTintId(invalid), false);
    assert.equal(normalizeRowTint(invalid), null);
    assert.equal(tintLabel(invalid), 'Monochrome');
  }
});

test('filterSymbols matches across name, id, category, and keywords case-insensitively', () => {
  assert.equal(filterSymbols('').length, 40);
  assert.equal(filterSymbols('   ').length, 40);

  assert.ok(filterSymbols('bookshelf').some((s) => s.id === 'bookshelf'));
  assert.ok(filterSymbols('ABLETON').some((s) => s.id === 'matrix-pads'));
  assert.ok(filterSymbols('rotary-dial').some((s) => s.id === 'rotary-dial'));
  assert.equal(filterSymbols('Audio & Studio').length, 8);
  assert.deepEqual(filterSymbols('zzzz-no-such-symbol'), []);
});

test('recent symbols persist per library, deduplicate, ignore invalid entries, and pad to 5 defaults', (t) => {
  const store = mockStorage(t);

  assert.deepEqual(loadRecentSymbols('lib-a'), [...DEFAULT_RECENT_SYMBOLS]);
  assert.equal(loadRecentSymbols('lib-a').length, RECENT_SYMBOLS_LIMIT);

  const after1 = recordRecentSymbol('lib-a', 'vinyl-disc');
  assert.equal(after1[0], 'vinyl-disc');
  assert.equal(after1.length, 5);
  assert.deepEqual(loadRecentSymbols('lib-a'), after1);
  assert.deepEqual(loadRecentSymbols('lib-b'), [...DEFAULT_RECENT_SYMBOLS]);

  const after2 = recordRecentSymbol('lib-a', 'crest-star');
  assert.deepEqual(after2.slice(0, 2), ['crest-star', 'vinyl-disc']);
  // Recording an already-present symbol moves it to front without duplicating
  const after3 = recordRecentSymbol('lib-a', 'vinyl-disc');
  assert.deepEqual(after3.slice(0, 2), ['vinyl-disc', 'crest-star']);
  assert.equal(new Set(after3).size, 5);

  // Invalid / legacy / default symbols do not pollute recents
  assert.deepEqual(bumpRecentSymbol(after3, ''), after3);
  assert.deepEqual(bumpRecentSymbol(after3, '#'), after3);
  assert.deepEqual(bumpRecentSymbol(after3, DEFAULT_CHANNEL_SYMBOL_ID), after3);
  assert.deepEqual(bumpRecentSymbol(after3, 'unknown-glyph'), after3);

  // Corrupt or partial localStorage entries repair cleanly
  store.set(recentSymbolsStorageKey('lib-a'), 'not-json');
  assert.deepEqual(loadRecentSymbols('lib-a'), [...DEFAULT_RECENT_SYMBOLS]);

  store.set(recentSymbolsStorageKey('lib-a'), JSON.stringify(['#', 'orbit-journal', 'orbit-journal', 'bad', 42]));
  const repaired = parseRecentSymbols(store.get(recentSymbolsStorageKey('lib-a')));
  assert.equal(repaired.length, 5);
  assert.equal(repaired[0], 'orbit-journal');
  assert.equal(new Set(repaired).size, 5);

  // Unavailable localStorage fails safely
  globalThis.localStorage.getItem = () => { throw new Error('denied'); };
  globalThis.localStorage.setItem = () => { throw new Error('denied'); };
  assert.deepEqual(loadRecentSymbols('lib-a'), [...DEFAULT_RECENT_SYMBOLS]);
  assert.equal(recordRecentSymbol('lib-a', 'globe-net')[0], 'globe-net');
});

test('row-wash CSS tokens omit any left vertical bar token and cover all 7 tints across light and dark themes', () => {
  const css = readFileSync(new URL('../src/app.css', import.meta.url), 'utf8');
  assert.doesNotMatch(css, /--tint-[a-z]+-bar|--r-bar/);
  for (const hue of ROW_TINT_IDS) {
    assert.match(css, new RegExp(`--tint-${hue}-bg:`));
    assert.match(css, new RegExp(`--tint-${hue}-bg-hover:`));
    assert.match(css, new RegExp(`--tint-${hue}-bg-active:`));
    assert.match(css, new RegExp(`--tint-${hue}-ink:`));
    assert.match(css, new RegExp(`--tint-${hue}-swatch:`));
    assert.match(css, new RegExp(`\\[data-row-tint="${hue}"\\]`));
  }
});
