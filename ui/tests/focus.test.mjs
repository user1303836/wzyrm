import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  autofocus,
  captureReturnFocus,
  escape,
  focusPanel,
  isFocusable,
  nextFocusAfterRemoval,
  resolveReturnFocus,
  restoreDialogFocus,
  restoreFocus,
  showDialog
} from '../src/lib/focus.ts';
import { defaultHotkeyMap, historyDirection, isEditing, matchesHotkey } from '../src/lib/hotkeys.ts';
import { blocksWorkspaceInput } from '../src/lib/layerStack.ts';

class Control extends EventTarget {
  isConnected = true;
  tabIndex = 0;
  children = [];
  contains(el) { return el === this || this.children.includes(el); }
  focus(options) { document.activeElement = this; this.focusOptions = options; }
  scrollIntoView(options) { this.scroll = options; }
  querySelectorAll() { return this.children; }
  matches(selector) { return selector === ':disabled' && this.disabled; }
  getClientRects() { return this.hidden ? [] : [{}]; }
}
class Field extends Control {
  tagName = 'INPUT';
  value = '';
  select() { this.setSelectionRange(0, this.value.length); }
  setSelectionRange(start, end) { this.range = [start, end]; }
}

const body = new Control();
Object.assign(globalThis, {
  document: { body, activeElement: body },
  HTMLElement: Control,
  HTMLInputElement: Field,
  HTMLTextAreaElement: class extends Field { tagName = 'TEXTAREA'; }
});

function keydown(node, key, options = {}) {
  const event = Object.assign(new Event('keydown', { cancelable: true }), { key, ...options });
  node.dispatchEvent(event);
  return event;
}

test('menus and dialogs suspend background navigation and Shelf dismissal, including nested layers', t => {
  const layers = [];
  document.querySelectorAll = () => layers;
  t.after(() => delete document.querySelectorAll);
  assert.equal(blocksWorkspaceInput('history'), false);
  assert.equal(blocksWorkspaceInput('shelf'), false);
  layers.push({ hasAttribute: key => key === 'data-history-overlay' });
  assert.equal(blocksWorkspaceInput('history'), false);
  assert.equal(blocksWorkspaceInput('shelf'), true);
  layers.push({ hasAttribute: () => false });
  assert.equal(blocksWorkspaceInput('history'), true);
  assert.equal(blocksWorkspaceInput('shelf'), true);
});

test('an open mobile channel dialog blocks workspace history and Shelf input until dismissed', t => {
  let open = true;
  document.querySelectorAll = selector => open && selector.includes('[role="dialog"]')
    ? [{ hasAttribute: () => false }] : [];
  t.after(() => delete document.querySelectorAll);
  assert.ok(blocksWorkspaceInput('history'));
  assert.ok(blocksWorkspaceInput('shelf'));
  open = false;
  assert.ok(!blocksWorkspaceInput('history'));
  assert.ok(!blocksWorkspaceInput('shelf'));
});

test('autofocus waits for the bound value, selects names, and scrolls only to the nearest edge', async () => {
  const name = new Field();
  autofocus(name, 'select');
  name.value = 'notes';
  await Promise.resolve();
  assert.equal(document.activeElement, name);
  assert.deepEqual(name.focusOptions, { preventScroll: true });
  assert.deepEqual(name.scroll, { block: 'nearest', inline: 'nearest' });
  assert.deepEqual(name.range, [0, 5]);
});

test('note editing starts at the end and an unmounted input cannot steal focus', async () => {
  const note = new HTMLTextAreaElement();
  note.value = 'one\ntwo';
  autofocus(note, 'end');
  const stale = new Field();
  autofocus(stale);
  stale.isConnected = false;
  await Promise.resolve();
  assert.equal(document.activeElement, note);
  assert.deepEqual(note.range, [7, 7]);
  assert.equal(stale.scroll, undefined);
});

test('Escape consumes only an unhandled cancellation and detaches on cleanup', () => {
  const field = new Field();
  let cancelled = 0;
  field.addEventListener('keydown', e => { if (e.shiftKey) e.preventDefault(); });
  const action = escape(field, () => cancelled++);
  keydown(field, 'Escape', { isComposing: true });
  keydown(field, 'Escape', { shiftKey: true });
  keydown(field, 'Enter');
  assert.equal(cancelled, 0);
  assert.equal(keydown(field, 'Escape').defaultPrevented, true);
  action.destroy();
  assert.equal(keydown(field, 'Escape').defaultPrevented, false);
  assert.equal(cancelled, 1);
});

test('panels focus and wrap Tab around usable controls and return to their opener', () => {
  const opener = new Control(), panel = new Control(), first = new Field(), last = new Control();
  panel.children = [Object.assign(new Control(), { disabled: true }), first, last, Object.assign(new Field(), { hidden: true })];
  opener.focus();
  const action = focusPanel(panel);
  assert.equal(document.activeElement, panel);
  keydown(panel, 'Tab');
  assert.equal(document.activeElement, first);
  const article = Object.assign(new Control(), { tabIndex: -1 });
  panel.children.push(article);
  article.focus();
  keydown(panel, 'Tab', { shiftKey: true });
  assert.equal(document.activeElement, last);
  action.destroy();
  assert.equal(document.activeElement, opener);
});

test('Tab enters a focused filter group and leaves a nested native dialog in control', () => {
  const panel = new Control(), group = new Control(), search = new Field(), filter = new Control();
  const dialog = new Control();
  group.tabIndex = dialog.tabIndex = -1;
  group.children = [filter];
  panel.children = [search, group, filter, dialog];
  const action = focusPanel(panel);
  group.focus();
  keydown(panel, 'Tab');
  assert.equal(document.activeElement, filter);
  dialog.closest = () => dialog;
  dialog.focus();
  for (const shiftKey of [false, true]) {
    assert.equal(keydown(panel, 'Tab', { shiftKey }).defaultPrevented, false);
    assert.equal(document.activeElement, dialog);
  }
  action.destroy();
});

function drawerLayout(t, position) {
  const style = { position };
  globalThis.getComputedStyle = () => style;
  globalThis.ResizeObserver = class {
    constructor(callback) { style.resize = callback; }
    observe() {}
    disconnect() { delete style.resize; }
  };
  t.after(() => { delete globalThis.getComputedStyle; delete globalThis.ResizeObserver; });
  return style;
}

test('drawers wrap Tab only while the workspace container makes them cover the feed', t => {
  const pane = new Control(), first = new Control(), last = new Field();
  pane.tagName = 'ASIDE';
  const style = drawerLayout(t, 'static');
  pane.children = [first, last];
  body.focus();
  const action = focusPanel(pane, 'drawer');
  assert.equal(document.activeElement, body);
  last.focus();
  assert.equal(keydown(pane, 'Tab').defaultPrevented, false);
  body.focus();
  style.position = 'absolute';
  style.resize();
  assert.equal(document.activeElement, first);
  last.focus();
  assert.equal(keydown(pane, 'Tab').defaultPrevented, true);
  assert.equal(document.activeElement, first);
  action.destroy();
  assert.equal(style.resize, undefined);
});

test('a sidebar or covering drawer starts on a visible control and restores its opener', t => {
  drawerLayout(t, 'absolute');
  for (const mode of ['modal', 'drawer']) {
    const opener = new Control(), pane = new Control(), first = new Control(), last = new Control();
    pane.tagName = 'ASIDE';
    pane.children = [Object.assign(new Control(), { disabled: true }), Object.assign(new Control(), { hidden: true }),
      Object.assign(new Control(), { tabIndex: -1 }), first, last];
    opener.focus();
    const action = focusPanel(pane, mode);
    assert.equal(document.activeElement, first);
    assert.deepEqual(first.focusOptions, { preventScroll: true });
    keydown(pane, 'Tab', { shiftKey: true });
    assert.equal(document.activeElement, last);
    action.destroy();
    assert.equal(document.activeElement, opener);
  }
});

test('dismissing a dialog restores a live opener without undoing deliberate focus changes', () => {
  const opener = new Control(), next = new Field();
  const dialog = Object.assign(new Control(), {
    showModal() { this.open = true; },
    close() { this.open = false; }
  });
  opener.focus();
  const action = showDialog(dialog);
  assert.equal(dialog.open, true);
  assert.equal(document.activeElement, dialog);
  body.focus();
  action.destroy();
  assert.equal(dialog.open, false);
  assert.equal(document.activeElement, opener);
  const moved = restoreFocus(dialog);
  next.focus();
  moved.destroy();
  assert.equal(document.activeElement, next);
  const detached = restoreFocus(dialog);
  next.isConnected = false;
  body.focus();
  detached.destroy();
  assert.equal(document.activeElement, body);
});

test('backdrop dismissal waits for a primary click, leaving the press available for window dragging', () => {
  const dialog = Object.assign(new Control(), { showModal() {}, close() {} });
  let closed = 0;
  const action = showDialog(dialog, () => closed++);
  const press = button => dialog.dispatchEvent(Object.assign(new Event('pointerdown'), { button }));
  const click = () => dialog.dispatchEvent(new Event('click'));
  click();
  press(2);
  click();
  press(0);
  assert.equal(closed, 0);
  click();
  assert.equal(closed, 1);
  action.destroy();
  press(0);
  click();
  assert.equal(closed, 1);
});

test('global hotkeys respect editable targets, active editors, composition and local handlers', () => {
  const key = { key: 'k', metaKey: true, ctrlKey: false, altKey: false, shiftKey: false, target: body };
  body.focus();
  const editors = [new Field(), new HTMLTextAreaElement(), Object.assign(new Control(), { tagName: 'SELECT' }),
    Object.assign(new Control(), { isContentEditable: true })];
  for (const editor of editors) {
    assert.equal(isEditing({ target: editor }), true);
    editor.focus();
    assert.equal(isEditing(key), true);
    assert.equal(historyDirection({ ...key, key: '[' }, defaultHotkeyMap()), null);
    assert.equal(matchesHotkey(key, 'Mod+K'), false);
    assert.equal(matchesHotkey(key, 'Mod+K', true), true);
    assert.equal(matchesHotkey({ ...key, key: 'c' }, 'Mod+C', true), false);
    assert.equal(matchesHotkey({ ...key, key: 'ArrowUp' }, 'Mod+ArrowUp', true), false);
    assert.equal(matchesHotkey({ ...key, key: ' ', metaKey: false }, 'Space', true), false);
    body.focus();
  }
  assert.equal(matchesHotkey(key, 'Mod+K'), true);
  assert.equal(matchesHotkey({ ...key, isComposing: true }, 'Mod+K'), false);
  assert.equal(matchesHotkey({ ...key, defaultPrevented: true }, 'Mod+K'), false);
});

test('nextFocusAfterRemoval selects next, previous, unlocked or null targets for Trash focus recovery (#24)', () => {
  const row = (id, parent_deleted = false) => ({ id, parent_deleted });
  const idOf = item => item.id;
  const restorable = item => !item.parent_deleted;

  // Middle row removed -> focuses next row.
  assert.equal(nextFocusAfterRemoval([row('a'), row('b'), row('c')], [row('a'), row('c')], 'b', idOf, restorable), 'c');
  // First row removed -> focuses new first row.
  assert.equal(nextFocusAfterRemoval([row('a'), row('b'), row('c')], [row('b'), row('c')], 'a', idOf, restorable), 'b');
  // Last row removed -> focuses previous row.
  assert.equal(nextFocusAfterRemoval([row('a'), row('b'), row('c')], [row('a'), row('b')], 'c', idOf, restorable), 'b');
  // Final row removed -> null (dialog falls back to Close Recently Deleted).
  assert.equal(nextFocusAfterRemoval([row('a')], [], 'a', idOf, restorable), null);
  // Skips disabled (parent_deleted) rows instead of focusing a disabled button.
  assert.equal(
    nextFocusAfterRemoval([row('a'), row('b'), row('c', true), row('d')], [row('a'), row('c', true), row('d')], 'b', idOf, restorable),
    'd'
  );
  assert.equal(
    nextFocusAfterRemoval([row('a'), row('b'), row('c', true)], [row('a'), row('c', true)], 'b', idOf, restorable),
    'a'
  );
  assert.equal(
    nextFocusAfterRemoval([row('a'), row('b', true)], [row('b', true)], 'a', idOf, restorable),
    null
  );
  // Restoring a parent post that unlocks a child attachment focuses the newly-enabled child row.
  assert.equal(
    nextFocusAfterRemoval([row('child', true), row('parent', false)], [row('child', false)], 'parent', idOf, restorable),
    'child'
  );
  // Failed operation where entry remains keeps focus on the same entry.
  assert.equal(
    nextFocusAfterRemoval([row('a'), row('b'), row('c')], [row('a'), row('b'), row('c')], 'b', idOf, restorable),
    'b'
  );
  // Concurrent external prepend still lands on the logical next row.
  assert.equal(
    nextFocusAfterRemoval([row('a'), row('b'), row('c')], [row('z'), row('a'), row('c')], 'b', idOf, restorable),
    'c'
  );
});

test('restoreDialogFocus selects the first live enabled candidate or falls back to the open dialog', () => {
  const dialog = Object.assign(new Control(), { open: true });
  const disabled = Object.assign(new Control(), { disabled: true });
  const detached = Object.assign(new Control(), { isConnected: false });
  const hidden = Object.assign(new Control(), { hidden: true });
  const showBtn = new Control();
  const outside = new Control();
  dialog.children = [disabled, detached, hidden, showBtn];

  assert.equal(isFocusable(disabled, dialog), false);
  assert.equal(isFocusable(detached, dialog), false);
  assert.equal(isFocusable(hidden, dialog), false);
  assert.equal(isFocusable(outside, dialog), false);
  assert.equal(isFocusable(showBtn, dialog), true);

  body.focus();
  assert.equal(restoreDialogFocus(dialog, [disabled, detached, hidden, outside, showBtn]), showBtn);
  assert.equal(document.activeElement, showBtn);
  assert.deepEqual(showBtn.focusOptions, { preventScroll: true });

  body.focus();
  assert.equal(restoreDialogFocus(dialog, [disabled, detached]), dialog);
  assert.equal(document.activeElement, dialog);

  dialog.open = false;
  body.focus();
  assert.equal(restoreDialogFocus(dialog, [showBtn]), null);
  assert.equal(document.activeElement, body);
});

test('showDialog rescues focus back into an open dialog when a focused button disables', async () => {
  const opener = new Control();
  const saveBtn = new Control();
  const dialog = Object.assign(new Control(), {
    children: [saveBtn],
    showModal() { this.open = true; },
    close() { this.open = false; }
  });
  opener.focus();
  const action = showDialog(dialog);
  saveBtn.focus();
  saveBtn.disabled = true;
  body.focus();
  const focusout = Object.assign(new Event('focusout'), { relatedTarget: null });
  Object.defineProperty(focusout, 'target', { value: saveBtn });
  dialog.dispatchEvent(focusout);
  await Promise.resolve();
  assert.equal(document.activeElement, dialog);
  action.destroy();
  assert.equal(document.activeElement, opener);
});

test('showDialog wraps Tab and Shift+Tab between first and last enabled controls', () => {
  const opener = new Control();
  const first = new Control();
  const last = new Control();
  const dialog = Object.assign(new Control(), {
    children: [first, last],
    showModal() { this.open = true; },
    close() { this.open = false; }
  });
  opener.focus();
  const action = showDialog(dialog);
  last.focus();
  assert.equal(keydown(dialog, 'Tab').defaultPrevented, true);
  assert.equal(document.activeElement, first);
  assert.equal(keydown(dialog, 'Tab', { shiftKey: true }).defaultPrevented, true);
  assert.equal(document.activeElement, last);
  action.destroy();
  assert.equal(document.activeElement, opener);
});

function makeCardDom(itemId) {
  const card = Object.assign(new Control(), {
    tabIndex: -1,
    dataset: { itemId },
    refs: [],
    controls: [],
    matches(selector) { return selector === ':disabled' && this.disabled; },
    contains(el) { return el === this || this.refs.includes(el) || this.controls.includes(el); },
    querySelectorAll(selector) {
      if (selector.includes('data-reference-trigger')) return this.refs.filter((el) => el.isConnected);
      if (selector.includes('data-preview-id')) return [];
      return [...this.controls, ...this.refs].filter((el) => el.isConnected);
    }
  });
  const makeRefBtn = (id) => Object.assign(new Control(), {
    id,
    matches(selector) {
      if (selector === ':disabled') return Boolean(this.disabled);
      return selector.includes('data-reference-trigger');
    },
    closest(selector) {
      if (selector.includes('data-wzyrm-part="card"')) return card;
      if (selector.includes('data-reference-trigger')) return this;
      return null;
    }
  });
  const makeControlBtn = (id, opts = {}) => Object.assign(new Control(), {
    id,
    ...opts,
    matches(selector) { return selector === ':disabled' && Boolean(this.disabled); },
    closest(selector) { return selector.includes('data-wzyrm-part="card"') ? card : null; }
  });
  return { card, makeRefBtn, makeControlBtn };
}

test('captureReturnFocus and resolveReturnFocus recover adjacent reference triggers, clamped ends, card controls, and remounted cards (#54)', t => {
  const { card, makeRefBtn, makeControlBtn } = makeCardDom('ref-post-1');
  const r0 = makeRefBtn('r0');
  const r1 = makeRefBtn('r1');
  const r2 = makeRefBtn('r2');
  const r3 = makeRefBtn('r3');
  const copyBtn = makeControlBtn('copy', { disabled: true });
  const hiddenPin = makeControlBtn('pin-mobile', { hidden: true });
  const moreBtn = makeControlBtn('more');
  card.refs = [r0, r1, r2, r3];
  card.controls = [copyBtn, hiddenPin, moreBtn];

  // 1. Intact trigger stays priority #1 (normal Escape path).
  const snapFirst = captureReturnFocus(r0);
  assert.equal(resolveReturnFocus(snapFirst), r0);

  // 2. Active first reference removed -> resolves surviving adjacent reference #2 (index 0 of remaining 3).
  r0.isConnected = false;
  assert.equal(resolveReturnFocus(snapFirst), r1);

  // 3. Active middle reference removed after earlier sibling deletion -> still picks immediate next surviving sibling.
  r0.isConnected = true;
  const snapSecond = captureReturnFocus(r1);
  r0.isConnected = false;
  r1.isConnected = false;
  assert.equal(resolveReturnFocus(snapSecond), r2);

  // 4. Active last reference removed -> resolves previous surviving reference (clamped to surviving.length - 1).
  r0.isConnected = true;
  r1.isConnected = true;
  const snapLast = captureReturnFocus(r3);
  r3.isConnected = false;
  assert.equal(resolveReturnFocus(snapLast), r2);

  // 5. All references removed -> skips disabled/hidden card buttons and lands on an enabled interactive card control.
  r0.isConnected = r1.isConnected = r2.isConnected = false;
  assert.equal(resolveReturnFocus(snapLast), moreBtn);

  // 6. Card has no enabled interactive controls -> falls back to the focusable post article itself.
  moreBtn.isConnected = false;
  assert.equal(resolveReturnFocus(snapLast), card);

  // 7. Remounted card looked up by data-item-id clamps index onto fresh surviving triggers.
  const remounted = makeCardDom('ref-post-1');
  const freshA = remounted.makeRefBtn('fresh-a');
  const freshB = remounted.makeRefBtn('fresh-b');
  remounted.card.refs = [freshA, freshB];
  card.isConnected = false;
  document.querySelector = (selector) => selector.includes('ref-post-1') ? remounted.card : null;
  t.after(() => delete document.querySelector);
  assert.equal(resolveReturnFocus(snapLast), freshB);
  assert.equal(resolveReturnFocus(snapFirst), freshA);

  // 8. Whole card removed -> returns null cleanly.
  remounted.card.isConnected = false;
  assert.equal(resolveReturnFocus(snapFirst), null);
});

test('showDialog with afterClose recovers focus when Svelte removes the trigger after dialog unmount in the same flush (#54)', async t => {
  const { card, makeRefBtn, makeControlBtn } = makeCardDom('ref-post-2');
  const r0 = makeRefBtn('r0');
  const r1 = makeRefBtn('r1');
  const pinBtn = makeControlBtn('pin');
  card.refs = [r0, r1];
  card.controls = [pinBtn];

  let flushResolve;
  const flushDone = new Promise((resolve) => { flushResolve = resolve; });
  document.querySelector = () => null;
  t.after(() => delete document.querySelector);

  const dialog = Object.assign(new Control(), {
    showModal() { this.open = true; },
    close() { this.open = false; body.focus(); }
  });
  r0.focus();
  const action = showDialog(dialog, { afterClose: () => flushDone });
  assert.equal(document.activeElement, dialog);

  // Simulate Lightbox unmounting before ItemCard detaches r0 in the same update flush.
  action.destroy();
  assert.equal(document.activeElement, r0);
  r0.isConnected = false;
  body.focus();
  assert.equal(document.activeElement, body);

  flushResolve();
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(document.activeElement, r1);
});

test('showDialog with afterClose never steals focus if a new dialog opened or focus moved intentionally (#54)', async t => {
  const { card, makeRefBtn, makeControlBtn } = makeCardDom('ref-post-3');
  const r0 = makeRefBtn('r0');
  const r1 = makeRefBtn('r1');
  const outside = makeControlBtn('outside');
  card.refs = [r0, r1];

  let flushResolve;
  const flushDone = new Promise((resolve) => { flushResolve = resolve; });
  const modal = Object.assign(new Control(), { open: true });
  document.querySelector = (selector) => selector === 'dialog[open]' ? modal : null;
  t.after(() => delete document.querySelector);

  const dialog = Object.assign(new Control(), {
    showModal() { this.open = true; },
    close() { this.open = false; body.focus(); }
  });
  r0.focus();
  const action = showDialog(dialog, { afterClose: () => flushDone });
  action.destroy();
  r0.isConnected = false;
  body.focus();

  flushResolve();
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(document.activeElement, body);

  // Also verify deliberate focus outside body is never overridden.
  let flushResolve2;
  const flushDone2 = new Promise((resolve) => { flushResolve2 = resolve; });
  document.querySelector = () => null;
  r1.focus();
  const action2 = showDialog(dialog, { afterClose: () => flushDone2 });
  action2.destroy();
  r1.isConnected = false;
  outside.focus();
  flushResolve2();
  await Promise.resolve();
  await Promise.resolve();
  assert.equal(document.activeElement, outside);
});
