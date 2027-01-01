import { test } from 'node:test';
import assert from 'node:assert/strict';
import { editRecent, isEditRecentKey } from '../src/lib/editRecent.ts';
import { registerFeedWindow } from '../src/lib/feedScroll.ts';

globalThis.CSS = { escape: id => id };

test('only a fresh plain Up in a completely empty composer edits a message', () => {
  const up = { key: 'ArrowUp' };
  assert.equal(isEditRecentKey(up, '', false), true);
  for (const body of [' ', '\n', 'one\ntwo']) assert.equal(isEditRecentKey(up, body, false), false);
  assert.equal(isEditRecentKey(up, '', true), false);
  for (const flag of ['defaultPrevented', 'repeat', 'isComposing', 'altKey', 'ctrlKey', 'metaKey', 'shiftKey']) {
    assert.equal(isEditRecentKey({ ...up, [flag]: true }, '', false), false);
  }
  assert.equal(isEditRecentKey({ ...up, keyCode: 229 }, '', false), false);
  assert.equal(isEditRecentKey({ key: 'ArrowDown' }, '', false), false);
});

const item = (id, seconds, extra) => ({ id, created_at: `2026-11-10T10:00:0${seconds}Z`, ...extra });

test('Up chooses the most recent editable card regardless of sort and skips unavailable posts', () => {
  const rows = [
    item('old', 0),
    item('latest', 1, { body: '', attachments: [{ id: 'image' }] }),
    item('queued', 2, { _queued: true }),
    item('tabs', 3, { metadata: { kind: 'tab_dump' } }),
    item('deleted', 4, { deleted_at: '2026-11-10T10:01:00Z' })
  ];
  let clicks = 0;
  const viewport = {
    querySelector(selector) {
      assert.equal(selector, 'article[data-item-id="latest"]');
      return { querySelector: child => child.startsWith('button') ? { click: () => clicks++ } : null };
    }
  };
  assert.equal(editRecent(viewport, rows), true);
  assert.equal(editRecent(viewport, [...rows].reverse()), true);
  assert.equal(editRecent(viewport, rows.slice(2)), false);
  assert.equal(editRecent(undefined, rows), false);
  assert.equal(clicks, 2);
});

test('Up mounts a virtual row and returns to its existing inline editor without reopening it', () => {
  let mounted = false, focused = false;
  const card = {
    getBoundingClientRect: () => ({ top: 80, height: 24 }),
    querySelector: selector => selector.includes('textarea') ? { focus: () => focused = true } : null
  };
  const viewport = {
    scrollTop: 0,
    getBoundingClientRect: () => ({ top: 10 }),
    querySelector: () => mounted ? card : null
  };
  const unregister = registerFeedWindow(viewport, id => { mounted = id === 'reply'; });
  assert.equal(editRecent(viewport, [item('parent', 1), item('reply', 2)]), true);
  assert.equal(focused, true);
  unregister();
});
