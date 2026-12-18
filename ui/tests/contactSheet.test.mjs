import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  dayHeaderHeight, intersects, layoutDays, marqueeInCanvas, marqueeMode, marqueeRect, marqueeSelection, moveInSheet, packSheet, sheetAnchor,
  sheetPreferences, sheetStorageKey, spriteCover, timelineIndex
} from '../src/lib/contactSheet.ts';

import { marqueeVelocity, scrollStep } from '../src/lib/edgeScroll.ts';

const square = sheetPreferences(null);
const justified = { ...square, layout: 'justified' };
const photos = [3 / 2, 2 / 3, 1, 2, 4 / 3, 3 / 4, 5 / 2, 1, 3, 1 / 2, 1, 2, 1]
  .map(width => ({ width, height: 1 }));
const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-6, `${a} != ${b}`);

test('scrub frames cover square and justified tiles at their natural aspect and center the chosen frame', () => {
  const frames = [[320, 180], [180, 320], [320, 320], [420, 180], [320, 138]];
  for (const tileRatio of [1, 16 / 9, 9 / 16, 4 / 3, 21 / 9, 2.39, 0.5, 0.25, 4]) {
    const height = 183.75, width = height * tileRatio;
    for (const [w, h] of frames) {
      for (const cols of [1, 8, 10, 12, 20]) {
        for (let i = 0; i < cols; i++) {
          const cover = spriteCover({ w: cols * w, h }, cols, i, tileRatio);
          const stripWidth = width * cover.widthPct / 100;
          const frameWidth = stripWidth / cols;
          const frameHeight = height * cover.heightPct / 100;
          const left = width / 2 - stripWidth * cover.centerPct / 100 + i * frameWidth;
          near(frameWidth / frameHeight, w / h);
          near(Math.min(frameWidth / width, frameHeight / height), 1);
          near(left + frameWidth / 2, width / 2);
        }
      }
    }
  }
});

test('a missing or unmeasured sprite leaves the poster visible', () => {
  for (const dims of [undefined, { w: 0, h: 180 }, { w: 320, h: 0 }]) {
    assert.equal(spriteCover(dims, 10, 0, 1).widthPct, 0);
  }
});

test('square columns follow available width and target size, including a 660px drawer layout', () => {
  for (const [width, size, columns] of [[660, 200, 3], [1100, 200, 5], [660, 340, 2], [86, 110, 1]]) {
    const cells = packSheet(photos, width, { ...square, size });
    assert.equal(cells.filter(c => c.y === 0).length, columns);
    for (const cell of cells) near(cell.width, cell.height);
    near(cells[columns - 1].x + cells[columns - 1].width, width);
    near(cells[columns].y, cells[0].height + 4);
  }
});

test('justified rows preserve aspect, source order, spacing and both edges including the final row', () => {
  for (const width of [82, 290, 660.75, 1060, 1640, 3200]) {
    for (const [spacing, gap] of [['tight', 4], ['comfortable', 12]]) {
      for (const size of [110, 200, 340]) {
        const cells = packSheet(photos, width, { ...justified, spacing, size });
        assert.equal(cells.length, photos.length);
        for (const [i, cell] of cells.entries()) {
          assert.ok(cell.width > 0 && cell.height > 0);
          near(cell.width / cell.height, photos[i].width);
          const prev = cells[i - 1];
          if (prev?.y === cell.y) {
            near(cell.x, prev.x + prev.width + gap);
            near(cell.height, prev.height);
          } else {
            near(cell.x, 0);
            near(cell.y, prev ? prev.y + prev.height + gap : 0);
          }
          if (cells[i + 1]?.y !== cell.y) near(cell.x + cell.width, width);
        }
      }
    }
  }
});

test('row packing balances the last day row instead of making a huge orphan', () => {
  const cells = packSheet(Array(9).fill(undefined), 808, justified);
  assert.equal(new Set(cells.map(cell => cell.y)).size, 2);
  assert.ok(cells.every(cell => cell.height > 150 && cell.height < 210));
});

test('empty, hidden, panoramic, unknown and unusable dimensions stay deterministic', () => {
  assert.deepEqual(packSheet([], 400, justified), []);
  for (const width of [0, -1, NaN, Infinity]) assert.deepEqual(packSheet(photos, width, justified), []);
  assert.deepEqual(packSheet([{ width: 4000, height: 500 }], 800, justified),
    [{ x: 0, y: 0, width: 800, height: 100 }]);
  const missing = [undefined, {}, { width: 12 }, { width: 0, height: 1 }, { width: 10, height: -1 },
    { width: NaN, height: 2 }, { width: Infinity, height: 1 }];
  const fallback = packSheet(missing, 620, justified);
  assert.ok(fallback.every(({ width, height }) => Math.abs(width - height) < 1e-6));
  assert.deepEqual(packSheet(missing, 620, justified), fallback);
});

test('square navigation handles a partial last row, day boundaries and sheet endpoints', () => {
  const cells = packSheet(photos.slice(0, 8), 660, square);
  for (const [from, key, to] of [
    [0, 'ArrowLeft', 0], [0, 'ArrowUp', 0], [0, 'ArrowRight', 1], [1, 'ArrowDown', 4],
    [5, 'ArrowDown', 7], [7, 'ArrowUp', 4], [7, 'ArrowRight', 7], [7, 'ArrowDown', 7],
    [3, 'ArrowLeft', 2], [4, 'Home', 0], [4, 'End', 7]
  ]) assert.equal(moveInSheet(cells, from, key), to);
  assert.equal(moveInSheet([], -1, 'Home'), -1);
  const nextDay = { x: 0, width: 660, y: 1000, height: 200 };
  assert.equal(moveInSheet([...cells, nextDay], 7, 'ArrowDown'), 8);
});

test('justified navigation uses visual overlap then closest center, never a fixed column count', () => {
  const cells = [
    [0, 146, 0], [150, 450, 0],
    [0, 330, 160], [334, 90, 160], [428, 172, 160],
    [0, 600, 320]
  ].map(([x, width, y]) => ({ x, width, y, height: 156 }));
  assert.equal(moveInSheet(cells, 1, 'ArrowDown'), 2);
  assert.equal(moveInSheet(cells, 2, 'ArrowRight'), 3);
  assert.equal(moveInSheet(cells, 3, 'ArrowUp'), 1);
  assert.equal(moveInSheet(cells, 3, 'ArrowLeft'), 2);
  assert.equal(moveInSheet(cells, 5, 'ArrowUp'), 2);
  const equal = packSheet(Array(3).fill(undefined), 608, square);
  assert.equal(moveInSheet([...equal, cells[5]], 3, 'ArrowUp'), 1);
});

test('anchor prefers visible focus, falling back to a tile near the viewport center', () => {
  const cells = packSheet(photos, 608, square);
  const viewport = { x: 0, y: 200, width: 608, height: 218 };
  assert.equal(sheetAnchor(cells, cells[5], viewport), cells[5]);
  assert.equal(sheetAnchor(cells, cells[1], viewport), cells[4]);
  assert.equal(sheetAnchor(cells, undefined, viewport), cells[4]);
  assert.equal(sheetAnchor([], undefined, viewport), undefined);
  assert.equal(sheetAnchor(cells, undefined, { ...viewport, y: 0 }), undefined);
  assert.equal(sheetAnchor(cells, cells[1], { ...viewport, y: 0 }), cells[1]);
});

test('marquee intersection works in either direction, ignoring edges, gutters and non-attachments', () => {
  const files = [{ id: 'a' }, { id: 'b' }, { id: 'c' }, { id: 'd' }];
  const cells = packSheet(photos.slice(0, 6), 608, square).map((cell, i) => ({ ...cell, file: files[i] }));
  const drag = marqueeRect(250, 285, 180, 110);
  assert.deepEqual(drag, marqueeRect(180, 110, 250, 285));
  assert.equal(intersects(cells[0], marqueeRect(200, 0, 204, 200)), false);
  assert.deepEqual(marqueeSelection(cells, drag, []), [files[0], files[1], files[3]]);
  assert.deepEqual(marqueeSelection(cells, marqueeRect(200, 0, 204, 600), []), []);
  const base = [files[2], files[1]];
  assert.deepEqual(marqueeSelection(cells, drag, base), [files[2], files[1], files[0], files[3]]);
  assert.deepEqual(marqueeSelection(cells, marqueeRect(225, 12, 260, 68), base), base);
  assert.deepEqual(base, [files[2], files[1]]);
});

test('timeline ticks follow actual group positions, including collapsed days', () => {
  const tops = [0, 600, 638, 1200];
  assert.equal(timelineIndex(tops, -1), 0);
  assert.equal(timelineIndex(tops, .49), 1);
  assert.equal(timelineIndex(tops, .54), 2);
  assert.equal(timelineIndex(tops, 1.2), 3);
});

test('marquee modifiers recompute from the original selection and toggle a repeated post only once', () => {
  const [a, b, c] = ['a', 'b', 'c'].map(id => ({ id }));
  const cells = [a, b, a, c].map((file, x) => ({ x, y: 0, width: 1, height: 1, file }));
  const rect = marqueeRect(0, 0, 3, 1);
  const base = [c, a];
  assert.deepEqual(marqueeSelection(cells, rect, base, marqueeMode({ altKey: true })), [a, b]);
  assert.deepEqual(marqueeSelection(cells, rect, base, marqueeMode({ shiftKey: true })), [c, a, b]);
  for (const keys of [{ metaKey: true }, { ctrlKey: true }, { shiftKey: true, ctrlKey: true }]) {
    assert.deepEqual(marqueeSelection(cells, rect, base, marqueeMode(keys)), [c, b]);
    assert.deepEqual(marqueeSelection(cells, marqueeRect(1, 0, 2, 1), base, marqueeMode(keys)), [c, a, b]);
  }
  assert.deepEqual(base, [c, a]);
});

test('scrolling a stationary pointer expands the marquee in content coordinates in both directions', () => {
  const canvas = { x: 100, y: 80, width: 600, height: 1300 };
  const start = { startX: 50, startY: 540 };
  assert.deepEqual(marqueeInCanvas(start, 180, 320, canvas, 600), marqueeRect(50, 540, 80, 840));
  assert.deepEqual(marqueeInCanvas(start, 60, 60, canvas, 0), marqueeRect(50, 540, 0, 0));
  assert.deepEqual(marqueeInCanvas(start, 850, 800, canvas, 900), marqueeRect(50, 540, 600, 1300));
  assert.equal(marqueeVelocity(200, 50, 500), 0);
  assert.equal(marqueeVelocity(22, 50, 500), -1200);
  assert.equal(marqueeVelocity(472, 50, 500), 600);
  assert.equal(marqueeVelocity(78, 50, 500), -600);
  for (const hz of [60, 120, 240]) near(scrollStep(1200, 100 + 1000 / hz, 100) * hz, 1200);
  assert.equal(scrollStep(1200, 500, 100), 48);
});

test('collapsed days keep their header and count but leave keyboard and marquee scope', () => {
  const days = ['today', 'yesterday', 'monday'].map((key, day) => ({
    key, label: key, tiles: photos.slice(day, day + 3).map((att, i) => ({
      key: key + i, att: { ...att, id: key + i }
    }))
  }));
  const { groups, cells, height } = layoutDays(days, new Set(['yesterday']), 660, square);
  assert.equal(groups[1].height, dayHeaderHeight);
  assert.equal(groups[1].tiles.length, 3);
  assert.equal(groups[1].cells.length, 0);
  near(groups[2].top, groups[0].height + dayHeaderHeight);
  assert.equal(cells[moveInSheet(cells, 1, 'ArrowDown')].tile.key, 'monday1');
  const files = marqueeSelection(cells, marqueeRect(0, 0, 660, height), []);
  assert.equal(files.length, 6);
  assert.ok(files.every(file => !file.id.startsWith('yesterday')));
});

test('library preferences validate values, respect saved density defaults and clamp size', () => {
  assert.notEqual(sheetStorageKey('first'), sheetStorageKey('second'));
  for (const raw of ['null', '{', '{"size":"200","layout":"masonry","spacing":1,"groupByDate":0,"stackDuplicates":"true"}']) {
    assert.deepEqual(sheetPreferences(raw), square);
  }
  assert.ok(sheetPreferences(null, 'compact').size < square.size);
  assert.ok(sheetPreferences(null, 'large').size > square.size);
  assert.equal(sheetPreferences('{"size":-1}').size, 110);
  assert.deepEqual(sheetPreferences('{"size":1000,"spacing":"comfortable","layout":"justified"}'),
    { size: 340, layout: 'justified', spacing: 'comfortable', groupByDate: true, stackDuplicates: false });
});

test('a continuous sheet reserves no header or collapsed day and saved flags override local choices', () => {
  const prefs = sheetPreferences('{"groupByDate":true,"stackDuplicates":true,"size":312}', 'compact',
    { group_by_date: false, stack_duplicates: false, tile_size: 240 });
  assert.deepEqual(prefs, { ...square, size: 240, groupByDate: false, stackDuplicates: false });
  const tiles = photos.map((att, id) => ({ key: String(id), att }));
  const sheet = layoutDays([{ key: 'all', label: '', tiles }], new Set(['all']), 740, prefs);
  assert.equal(sheet.cells[0].y, 0);
  assert.deepEqual(sheet.cells.map(cell => cell.tile), tiles);
  assert.equal(sheet.cells[3].y, sheet.cells[0].height + 4);
});

test('text notes and imageless links stay compact in justified and square day grids', () => {
  const longQuote = '"i want you to get out of distribution and hallucinate as much as you possibly can. ' +
    'force yourself to reject all your assumptions about what you think you should do and intentionally ' +
    'do things that you think are bad ideas. break every standard practice you know. if what you\'ve done makes any sense to you, try again"';
  const days = [
    { key: '2026-12-16', label: 'Today', tiles: [{ key: 'n1', kind: 'note', item: { body: longQuote } }] },
    { key: '2026-12-15', label: 'Yesterday', tiles: [{ key: 'l1', kind: 'link', title: 'zoomer (@zoomerfied)' }] },
    {
      key: '2026-12-14',
      label: 'Dec 14',
      tiles: [
        { key: 'img1', kind: 'attachment', att: { id: 'img1', width: 410, height: 425 } },
        { key: 'l2', kind: 'link', title: 'Trezor (@Trezor)' },
        ...['sdfg', 'dfg', 'sdfg', 'dfgs', 'asl;dkfj;lfgjhsdfjkl', 'lkj;lakfjsd;lfkjasl;kdfj'].map((body, i) => ({
          key: `short-${i}`, kind: 'note', item: { body }
        }))
      ]
    }
  ];

  const j = layoutDays(days, new Set(), 1000, justified);
  const [todayJ] = j.groups[0].cells;
  const [yestJ] = j.groups[1].cells;
  assert.ok(todayJ.width <= 425 && todayJ.height <= 160, `justified lone note blew up: ${todayJ.width}x${todayJ.height}`);
  assert.ok(yestJ.width <= 260 && yestJ.height <= 90, `justified lone link blew up: ${yestJ.width}x${yestJ.height}`);
  const dec14RowsJ = [...new Set(j.groups[2].cells.map(c => c.y))];
  assert.ok(dec14RowsJ.length >= 2);
  const pureNoteRowJ = j.groups[2].cells.filter(c => c.y === dec14RowsJ.at(-1));
  assert.ok(pureNoteRowJ.every(c => c.height <= 90), 'pure short-note row in justified mode should be compact');

  const s = layoutDays(days, new Set(), 1000, square);
  const [todayS] = s.groups[0].cells;
  const [yestS] = s.groups[1].cells;
  assert.ok(todayS.height < todayS.width, `square lone note should shrink vertically: ${todayS.width}x${todayS.height}`);
  assert.ok(yestS.height <= 90, `square lone link should shrink vertically: ${yestS.width}x${yestS.height}`);
  // Mixed first row of Dec 14 keeps full square height for the photo; pure-note second row shrinks.
  const dec14MixedS = s.groups[2].cells[0];
  const dec14NotesRowS = s.groups[2].cells.at(-1);
  near(dec14MixedS.height, dec14MixedS.width);
  assert.ok(dec14NotesRowS.height <= 90 && dec14NotesRowS.width === dec14MixedS.width);
  // Keyboard navigation still traverses from Today -> Yesterday -> Dec 14 cleanly.
  assert.equal(s.cells[moveInSheet(s.cells, 0, 'ArrowDown')].tile.key, 'l1');
  assert.equal(s.cells[moveInSheet(s.cells, 1, 'ArrowDown')].tile.key, 'img1');
});

test('a lone photo in justified mode is capped instead of stretching to full container height', () => {
  const days = [{
    key: '2026-12-16',
    label: 'Today',
    tiles: [{ key: 'p1', kind: 'attachment', att: { id: 'p1', width: 1000, height: 1000 } }]
  }];
  const sheet = layoutDays(days, new Set(), 1000, justified);
  assert.equal(sheet.cells.length, 1);
  near(sheet.cells[0].height, justified.size * 1.5);
  near(sheet.cells[0].width, justified.size * 1.5);
});
