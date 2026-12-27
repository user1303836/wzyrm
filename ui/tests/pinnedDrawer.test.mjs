import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  applyPinnedItemChange,
  capturePinnedFocus,
  comparePinnedDesc,
  emptyPinnedDrawerState,
  mergePinnedPage,
  planLoadMoreFocusTarget,
  planPinnedFocusRecovery,
  removePinnedItem,
  restoreLoadMoreFocus,
  restorePinnedFocus,
  sortPinnedItems
} from '../src/lib/pinnedDrawer.ts';

class FakeEl {
  tagName = 'DIV';
  isConnected = true;
  disabled = false;
  hidden = false;
  dataset = {};
  attrs = {};
  parent = null;
  children = [];
  focusOptions = undefined;
  scrollOptions = undefined;

  constructor(tagName = 'DIV', opts = {}) {
    this.tagName = tagName;
    if (opts.dataset) this.dataset = { ...opts.dataset };
    if (opts.attrs) this.attrs = { ...opts.attrs };
    if (opts.disabled) this.disabled = opts.disabled;
    if (opts.hidden) this.hidden = opts.hidden;
  }

  append(...nodes) {
    for (const n of nodes) {
      n.parent = this;
      this.children.push(n);
    }
    return this;
  }

  contains(target) {
    if (!target) return false;
    let cur = target;
    while (cur) {
      if (cur === this) return true;
      cur = cur.parent;
    }
    return false;
  }

  matches(selector) {
    if (selector === ':disabled') return this.disabled;
    if (selector === 'article[data-pinned-id]') return this.tagName === 'ARTICLE' && Boolean(this.dataset.pinnedId);
    if (selector === '[data-pinned-action="unpin"]') return this.dataset.pinnedAction === 'unpin';
    if (selector === '[data-pinned-action="jump"]') return this.dataset.pinnedAction === 'jump';
    if (selector === 'button[data-pinned-action="unpin"]') return this.tagName === 'BUTTON' && this.dataset.pinnedAction === 'unpin';
    if (selector === 'button[data-pinned-action="jump"]') return this.tagName === 'BUTTON' && this.dataset.pinnedAction === 'jump';
    return false;
  }

  closest(selector) {
    let cur = this;
    while (cur) {
      if (cur.matches(selector)) return cur;
      cur = cur.parent;
    }
    return null;
  }

  querySelectorAll(selector) {
    const out = [];
    const walk = (node) => {
      for (const child of node.children) {
        if (child.matches(selector)) out.push(child);
        walk(child);
      }
    };
    walk(this);
    return out;
  }

  querySelector(selector) {
    return this.querySelectorAll(selector)[0] ?? null;
  }

  hasAttribute(name) {
    if (name === 'disabled') return this.disabled;
    return Object.hasOwn(this.attrs, name);
  }

  getAttribute(name) {
    return this.attrs[name] ?? null;
  }

  getClientRects() {
    return this.hidden ? [] : [{}];
  }

  focus(options) {
    document.activeElement = this;
    this.focusOptions = options;
  }

  scrollIntoView(options) {
    this.scrollOptions = options;
  }
}

function setupFakeDom(t) {
  const prevDocument = globalThis.document;
  const prevHTMLElement = globalThis.HTMLElement;
  const body = new FakeEl('BODY');
  const documentElement = new FakeEl('HTML');
  globalThis.HTMLElement = FakeEl;
  globalThis.document = { body, documentElement, activeElement: body };
  t.after(() => {
    globalThis.document = prevDocument;
    globalThis.HTMLElement = prevHTMLElement;
  });
  return { body, documentElement };
}

function buildDrawerDom(ids, { withLoadMore = false } = {}) {
  const drawer = new FakeEl('ASIDE');
  const closeBtn = new FakeEl('BUTTON');
  drawer.append(closeBtn);
  const rows = new Map();
  for (const id of ids) {
    const article = new FakeEl('ARTICLE', { dataset: { pinnedId: id } });
    const jumpBtn = new FakeEl('BUTTON', { dataset: { pinnedAction: 'jump' } });
    const unpinBtn = new FakeEl('BUTTON', { dataset: { pinnedAction: 'unpin' } });
    const link = new FakeEl('A');
    article.append(jumpBtn, unpinBtn, link);
    drawer.append(article);
    rows.set(id, { article, jumpBtn, unpinBtn, link });
  }
  const loadMoreBtn = withLoadMore ? new FakeEl('BUTTON') : null;
  if (loadMoreBtn) drawer.append(loadMoreBtn);
  return { drawer, closeBtn, loadMoreBtn, rows };
}

function pinItem(n, { channelId = 'ch-general', pinned = true, pinnedAt, body } = {}) {
  const id = `item-${String(n).padStart(4, '0')}`;
  const sec = String(n % 60).padStart(2, '0');
  const min = String(Math.floor(n / 60) % 60).padStart(2, '0');
  const hr = String(Math.floor(n / 3600)).padStart(2, '0');
  const stamp = pinnedAt ?? `2026-01-01T${hr}:${min}:${sec}.000000000Z`;
  return {
    id,
    seq: n,
    channel_id: channelId,
    channel_slug: 'general',
    author_kind: 'user',
    author_name: 'tester',
    body: body ?? `Note ${n}`,
    pinned,
    pinned_at: pinned ? stamp : null,
    created_at: stamp,
    updated_at: stamp,
    tags: [],
    attachments: [],
    links: []
  };
}

// --- Issue #57: Row removal focus capture, planning, and restoration ---

test('#57: capturePinnedFocus identifies unpin, jump, card, nested controls, and ignores outside/header focus', (t) => {
  const { body } = setupFakeDom(t);
  const { drawer, closeBtn, rows } = buildDrawerDom(['p1', 'p2']);
  const outside = new FakeEl('TEXTAREA');

  assert.deepEqual(capturePinnedFocus(rows.get('p1').unpinBtn, drawer), { rowId: 'p1', control: 'unpin' });
  assert.deepEqual(capturePinnedFocus(rows.get('p1').jumpBtn, drawer), { rowId: 'p1', control: 'jump' });
  assert.deepEqual(capturePinnedFocus(rows.get('p1').article, drawer), { rowId: 'p1', control: 'card' });
  assert.deepEqual(capturePinnedFocus(rows.get('p1').link, drawer), { rowId: 'p1', control: 'other' });
  assert.equal(capturePinnedFocus(closeBtn, drawer), null);
  assert.equal(capturePinnedFocus(drawer, drawer), null);
  assert.equal(capturePinnedFocus(outside, drawer), null);
  assert.equal(capturePinnedFocus(body, drawer), null);
});

test('#57: planPinnedFocusRecovery selects next row, previous row for last, null for empty, and keeps control kind', () => {
  // First of 4 removed -> next row (p2)
  assert.deepEqual(
    planPinnedFocusRecovery(['p1', 'p2', 'p3', 'p4'], ['p2', 'p3', 'p4'], { rowId: 'p1', control: 'unpin' }),
    { targetId: 'p2', control: 'unpin', rowRemoved: true }
  );
  // Middle (3 of 4) removed -> next row (p4)
  assert.deepEqual(
    planPinnedFocusRecovery(['p1', 'p2', 'p3', 'p4'], ['p1', 'p2', 'p4'], { rowId: 'p3', control: 'jump' }),
    { targetId: 'p4', control: 'jump', rowRemoved: true }
  );
  // Last (4 of 4) removed -> previous row (p3)
  assert.deepEqual(
    planPinnedFocusRecovery(['p1', 'p2', 'p3', 'p4'], ['p1', 'p2', 'p3'], { rowId: 'p4', control: 'card' }),
    { targetId: 'p3', control: 'card', rowRemoved: true }
  );
  // Only remaining row removed -> null (falls back to Close pinned drawer)
  assert.deepEqual(
    planPinnedFocusRecovery(['p1'], [], { rowId: 'p1', control: 'unpin' }),
    { targetId: null, control: 'unpin', rowRemoved: true }
  );
  // Multi-removal + concurrent prepend still picks logical next surviving row
  assert.deepEqual(
    planPinnedFocusRecovery(['p1', 'p2', 'p3', 'p4'], ['p0', 'p1', 'p4'], { rowId: 'p2', control: 'unpin' }),
    { targetId: 'p4', control: 'unpin', rowRemoved: true }
  );
  // Row still present -> rowRemoved: false (only rescues if browser dropped focus)
  assert.deepEqual(
    planPinnedFocusRecovery(['p1', 'p2'], ['p0', 'p1', 'p2'], { rowId: 'p1', control: 'unpin' }),
    { targetId: 'p1', control: 'unpin', rowRemoved: false }
  );
  assert.equal(planPinnedFocusRecovery(['p1'], [], null), null);
});

test('#57: restorePinnedFocus focuses matching control, falls back to Close on empty, and respects external focus', (t) => {
  const { body } = setupFakeDom(t);
  const { drawer, closeBtn, rows } = buildDrawerDom(['p2', 'p3']);

  // Unpin control -> target row unpin button
  body.focus();
  const targetUnpin = restorePinnedFocus({ targetId: 'p2', control: 'unpin', rowRemoved: true }, drawer, closeBtn);
  assert.equal(targetUnpin, rows.get('p2').unpinBtn);
  assert.equal(document.activeElement, rows.get('p2').unpinBtn);
  assert.deepEqual(rows.get('p2').unpinBtn.focusOptions, { preventScroll: true });
  assert.deepEqual(rows.get('p2').unpinBtn.scrollOptions, { block: 'nearest', inline: 'nearest' });

  // Jump control -> target row jump button
  body.focus();
  const targetJump = restorePinnedFocus({ targetId: 'p3', control: 'jump', rowRemoved: true }, drawer, closeBtn);
  assert.equal(targetJump, rows.get('p3').jumpBtn);
  assert.equal(document.activeElement, rows.get('p3').jumpBtn);

  // Card or nested ('other') control -> target row article itself
  body.focus();
  assert.equal(
    restorePinnedFocus({ targetId: 'p2', control: 'card', rowRemoved: true }, drawer, closeBtn),
    rows.get('p2').article
  );
  body.focus();
  assert.equal(
    restorePinnedFocus({ targetId: 'p3', control: 'other', rowRemoved: true }, drawer, closeBtn),
    rows.get('p3').article
  );

  // Empty state -> Close pinned drawer (and does not scroll the fixed header button)
  const emptyDom = buildDrawerDom([]);
  body.focus();
  const targetClose = restorePinnedFocus({ targetId: null, control: 'unpin', rowRemoved: true }, emptyDom.drawer, emptyDom.closeBtn);
  assert.equal(targetClose, emptyDom.closeBtn);
  assert.equal(document.activeElement, emptyDom.closeBtn);
  assert.equal(emptyDom.closeBtn.scrollOptions, undefined);

  // Deliberate focus outside drawer (e.g. composer) is never stolen
  const composer = new FakeEl('TEXTAREA');
  composer.focus();
  assert.equal(
    restorePinnedFocus({ targetId: 'p2', control: 'unpin', rowRemoved: true }, drawer, closeBtn),
    null
  );
  assert.equal(document.activeElement, composer);

  // If row was NOT removed and focus stayed on a live control, do nothing
  rows.get('p2').jumpBtn.focus();
  assert.equal(
    restorePinnedFocus({ targetId: 'p2', control: 'jump', rowRemoved: false }, drawer, closeBtn),
    null
  );
  assert.equal(document.activeElement, rows.get('p2').jumpBtn);

  // If row was NOT removed (e.g. re-sorted or child button unmounted) and focus dropped to BODY, rescue cleanly
  body.focus();
  assert.equal(
    restorePinnedFocus({ targetId: 'p2', control: 'unpin', rowRemoved: false }, drawer, closeBtn),
    rows.get('p2').unpinBtn
  );
});

// --- Issue #58: Multi-page Pinned drawer pagination, cursor, and total preservation ---

test('#58: multi-page load + unpinning older page 3 item preserves all 240 remaining pins without truncating', () => {
  const all = Array.from({ length: 241 }, (_, i) => pinItem(241 - i)); // #241 (newest) .. #1 (oldest)
  let state = emptyPinnedDrawerState();

  // Page 1 (100 items: #241..#142)
  state = mergePinnedPage(
    state,
    { items: all.slice(0, 100), has_older: true, has_newer: false, total_count: 241 },
    {},
    new Map()
  );
  assert.equal(state.items.length, 100);
  assert.equal(state.page.before, pinItem(142).id);
  assert.equal(state.total, 241);

  // Page 2 (100 items: #141..#42)
  state = mergePinnedPage(
    state,
    { items: all.slice(100, 200), has_older: true, has_newer: true, total_count: 241 },
    { before: state.page.before },
    new Map()
  );
  assert.equal(state.items.length, 200);
  assert.equal(state.page.before, pinItem(42).id);
  assert.equal(state.total, 241);

  // Page 3 (41 items: #41..#1)
  state = mergePinnedPage(
    state,
    { items: all.slice(200, 241), has_older: false, has_newer: true, total_count: 241 },
    { before: state.page.before },
    new Map()
  );
  assert.equal(state.items.length, 241);
  assert.equal(state.page.before, undefined);
  assert.equal(state.total, 241);

  // Unpin #22 on page 3 via applyPinnedItemChange -> 240 items remain, no cursor regression
  const unpinned22 = { ...pinItem(22), pinned: false, pinned_at: null };
  const afterUnpin = applyPinnedItemChange(state, unpinned22, 'ch-general');
  assert.equal(afterUnpin.changed, true);
  assert.equal(afterUnpin.needsReload, false);
  assert.equal(afterUnpin.state.items.length, 240);
  assert.equal(afterUnpin.state.page.before, undefined);
  assert.equal(afterUnpin.state.total, 240);
  assert.equal(afterUnpin.state.items.some((x) => x.id === unpinned22.id), false);
  assert.equal(afterUnpin.state.items.some((x) => x.id === pinItem(23).id), true);
  assert.equal(afterUnpin.state.items.some((x) => x.id === pinItem(21).id), true);

  // Duplicate WS/HTTP unpin notification is idempotent (no double decrement)
  const dup = applyPinnedItemChange(afterUnpin.state, unpinned22, 'ch-general');
  assert.equal(dup.changed, false);
  assert.equal(dup.state.items.length, 240);
  assert.equal(dup.state.total, 240);
});

test('#58: unpinning the cursor boundary item on page 1 or 2 advances page.before cleanly with zero gaps or duplicates', () => {
  const all = Array.from({ length: 241 }, (_, i) => pinItem(241 - i));
  let state = mergePinnedPage(
    emptyPinnedDrawerState(),
    { items: all.slice(0, 100), has_older: true, has_newer: false, total_count: 241 },
    {},
    new Map()
  );
  assert.equal(state.page.before, pinItem(142).id);

  // Unpin #142 (the exact tail cursor item of page 1!)
  const res = removePinnedItem(state, pinItem(142).id);
  assert.equal(res.changed, true);
  assert.equal(res.needsReload, false);
  assert.equal(res.state.items.length, 99);
  assert.equal(res.state.total, 240);
  // Cursor moves cleanly to #143 so the next Load More request fetches #141..#42 without 404!
  assert.equal(res.state.page.before, pinItem(143).id);

  // Next Load More returns #141..#42 (100 items, total 240)
  state = mergePinnedPage(
    res.state,
    { items: all.slice(100, 200), has_older: true, has_newer: true, total_count: 240 },
    { before: res.state.page.before },
    new Map()
  );
  assert.equal(state.items.length, 199);
  assert.equal(new Set(state.items.map((x) => x.id)).size, 199);
  assert.equal(state.items.some((x) => x.id === pinItem(143).id), true);
  assert.equal(state.items.some((x) => x.id === pinItem(142).id), false);
  assert.equal(state.items.some((x) => x.id === pinItem(141).id), true);
  assert.equal(state.page.before, pinItem(42).id);
});

test('#58: re-pinning inserts at top without truncating, while editing an unloaded older pin stays past the cursor', () => {
  const all = Array.from({ length: 241 }, (_, i) => pinItem(241 - i));
  let state = mergePinnedPage(
    emptyPinnedDrawerState(),
    { items: all.slice(0, 100), has_older: true, has_newer: false, total_count: 241 },
    {},
    new Map()
  );

  // Editing an already-pinned item (#20) on unloaded page 3 must NOT pull it out-of-order onto page 1
  const editedOld = { ...pinItem(20), body: 'Edited on page 3' };
  const ignored = applyPinnedItemChange(state, editedOld, 'ch-general');
  assert.equal(ignored.changed, false);
  assert.equal(ignored.state.items.length, 100);
  assert.equal(ignored.state.page.before, pinItem(142).id);

  // Re-pinning an older item gives it a fresh pinned_at newer than #241 -> inserts at index 0
  const repinned = pinItem(20, { pinnedAt: '2026-01-02T00:00:00.000000000Z' });
  const inserted = applyPinnedItemChange(state, repinned, 'ch-general');
  assert.equal(inserted.changed, true);
  assert.equal(inserted.state.items.length, 101);
  assert.equal(inserted.state.items[0].id, repinned.id);
  assert.equal(inserted.state.page.before, pinItem(142).id);
  assert.equal(inserted.state.total, 242);
});

test('#58: mergePinnedPage reconciles in-flight live edits, unpins, and additions accurately', () => {
  const kept = pinItem(1);
  const removed = pinItem(2);
  const editedOld = pinItem(3, { body: 'Old title' });
  const editedNew = pinItem(3, { body: 'New title' });
  const added = pinItem(4, { body: 'Pinned during load' });

  const changes = new Map([
    [removed.id, null],
    [editedOld.id, editedNew],
    [added.id, added]
  ]);
  const state = mergePinnedPage(
    emptyPinnedDrawerState(),
    { items: [editedOld, removed, kept], has_older: false, has_newer: false, total_count: 3 },
    {},
    changes
  );
  assert.deepEqual(
    state.items.map((x) => `${x.id}:${x.body}`),
    [`${added.id}:Pinned during load`, `${editedNew.id}:New title`, `${kept.id}:Note 1`]
  );
  assert.equal(state.total, 3);
  assert.equal(state.page.before, undefined);

  // Removing every loaded pin while has_older was true requests a reload to reveal remaining older pins
  const oneLoaded = mergePinnedPage(
    emptyPinnedDrawerState(),
    { items: [pinItem(10)], has_older: true, has_newer: false, total_count: 2 },
    {},
    new Map()
  );
  const emptied = removePinnedItem(oneLoaded, pinItem(10).id);
  assert.equal(emptied.changed, true);
  assert.equal(emptied.needsReload, true);
  assert.equal(emptied.state.items.length, 0);
  assert.equal(emptied.state.page.before, undefined);
  assert.equal(emptied.state.total, 1);

  // Sub-second RFC3339Nano pinned_at sorting matches SQLite pinned_at DESC, id DESC
  const a = pinItem(1, { pinnedAt: '2026-01-01T00:00:01Z' });
  const b = pinItem(2, { pinnedAt: '2026-01-01T00:00:01.5Z' });
  const c = pinItem(3, { pinnedAt: '2026-01-01T00:00:01.05Z' });
  assert.ok(comparePinnedDesc(b, c) < 0);
  assert.ok(comparePinnedDesc(c, a) < 0);
  assert.deepEqual(sortPinnedItems([a, c, b]).map((x) => x.id), [b.id, c.id, a.id]);
});

// --- Issue #60: Load more pins focus transfer ---

test('#60: planLoadMoreFocusTarget picks first newly loaded pin after tail anchor across page boundaries and concurrent updates', () => {
  const page1 = Array.from({ length: 100 }, (_, i) => `p${241 - i}`);
  const page2 = Array.from({ length: 100 }, (_, i) => `p${141 - i}`);
  const page3 = Array.from({ length: 41 }, (_, i) => `p${41 - i}`);

  // Intermediate boundary: 100 -> 200 (Load more button stays)
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(page1), 'p142', [...page1, ...page2], true),
    { kind: 'row', id: 'p141' }
  );
  // Final boundary: 200 -> 241 (Load more button disappears)
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set([...page1, ...page2]), 'p42', [...page1, ...page2, ...page3], false),
    { kind: 'row', id: 'p41' }
  );
  // Concurrent prepend at top does NOT yank focus to top
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(page1), 'p142', ['p242', ...page1, ...page2], true),
    { kind: 'row', id: 'p141' }
  );
  // Anchor itself unpinned during load -> still lands on first newly loaded item after last surviving previous item
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(page1), 'p142', [...page1.slice(0, 99), ...page2], true),
    { kind: 'row', id: 'p141' }
  );
  // 0 new items + Load more button still present (e.g. error) -> back to Load more button
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(page1), 'p142', page1, true),
    { kind: 'load-more' }
  );
  // 0 new items + Load more button gone -> last pin
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(page1), 'p142', page1, false),
    { kind: 'row', id: 'p142' }
  );
  // 0 new items + empty drawer -> Close button
  assert.deepEqual(
    planLoadMoreFocusTarget(new Set(['p1']), 'p1', [], false),
    { kind: 'close' }
  );
});

test('#60: restoreLoadMoreFocus moves focus from parked drawer/body to first new pin and respects mid-load user focus changes', (t) => {
  const { body } = setupFakeDom(t);
  const { drawer, closeBtn, loadMoreBtn, rows } = buildDrawerDom(['p142', 'p141', 'p140'], { withLoadMore: true });

  // Focus parked on drawer -> moves to first newly loaded pin (#141)
  drawer.focus();
  const focused = restoreLoadMoreFocus({ kind: 'row', id: 'p141' }, drawer, loadMoreBtn, closeBtn);
  assert.equal(focused, rows.get('p141').article);
  assert.equal(document.activeElement, rows.get('p141').article);
  assert.deepEqual(rows.get('p141').article.focusOptions, { preventScroll: true });
  assert.deepEqual(rows.get('p141').article.scrollOptions, { block: 'nearest', inline: 'nearest' });

  // Focus dropped to BODY -> still restores to Load more button on 0 new items
  body.focus();
  assert.equal(
    restoreLoadMoreFocus({ kind: 'load-more' }, drawer, loadMoreBtn, closeBtn),
    loadMoreBtn
  );
  assert.equal(document.activeElement, loadMoreBtn);

  // User deliberately moved focus to an article or external composer during load -> DO NOT steal focus
  rows.get('p142').article.focus();
  assert.equal(
    restoreLoadMoreFocus({ kind: 'row', id: 'p141' }, drawer, loadMoreBtn, closeBtn),
    null
  );
  assert.equal(document.activeElement, rows.get('p142').article);

  const composer = new FakeEl('TEXTAREA');
  composer.focus();
  assert.equal(
    restoreLoadMoreFocus({ kind: 'row', id: 'p141' }, drawer, loadMoreBtn, closeBtn),
    null
  );
  assert.equal(document.activeElement, composer);

  // Empty fallback -> Close pinned drawer
  const emptyDom = buildDrawerDom([]);
  emptyDom.drawer.focus();
  assert.equal(
    restoreLoadMoreFocus({ kind: 'close' }, emptyDom.drawer, null, emptyDom.closeBtn),
    emptyDom.closeBtn
  );
  assert.equal(document.activeElement, emptyDom.closeBtn);
});
