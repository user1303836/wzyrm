import assert from 'node:assert/strict';
import { test } from 'node:test';
import { createFirstRun, globalFindKeys, welcomeTitle } from '../src/lib/firstRun.ts';

function device() {
  const values = new Map();
  return () => createFirstRun({
    getItem: key => values.get(key) ?? null,
    setItem: (key, value) => values.set(key, value),
    removeItem: key => values.delete(key)
  });
}

const saved = { id: 'note', body: 'A real note' };

test('only a confirmed first save to an empty library claims the recall hint, once per device', () => {
  const open = device();
  const hints = open();
  assert.equal(hints.capture(true, { ...saved, _queued: true }), false);
  assert.equal(hints.capture(true, { id: '' }), false);
  assert.equal(hints.capture(true, saved), true);
  assert.equal(hints.capture(true, { id: 'split' }), false);
  assert.equal(open().capture(true, saved), false);
  const existing = device();
  assert.equal(existing().capture(false, saved), false);
  assert.equal(existing().capture(true, saved), false);
  assert.equal(device()().capture(true, saved), true);
});

test('reuse waits for an actual saved result and only appears in one Quick Find session', () => {
  const open = device();
  const main = open(), detached = open();
  assert.equal(main.reuse([]), false);
  assert.equal(main.reuse([{ item: { ...saved, _queued: true } }, { item: { ...saved, deleted_at: 'yesterday' } }]), false);
  assert.equal(main.reuse([{ item: saved, attachment: { source_offline: true } }]), false);
  assert.equal(detached.reuse([{ item: saved }]), true);
  assert.equal(main.capture(true, saved), false);
  assert.equal(main.reuse([{ item: saved }]), false);
  assert.equal(open().reuse([{ item: saved }]), false);
});

test('only the current Quick Capture window can claim a remote confirmation until the first save', () => {
  const open = device();
  const main = open();
  open().identifyQuickCapture('first');
  open().identifyQuickCapture('second');
  assert.equal(main.fromQuickCapture('first'), false);
  assert.equal(main.fromQuickCapture('different-device'), false);
  assert.equal(main.fromQuickCapture(undefined), false);
  assert.equal(main.fromQuickCapture('second'), true);
  assert.equal(main.capture(true, saved), true);
  assert.equal(main.fromQuickCapture('second'), false);
  open().identifyQuickCapture('third');
  assert.equal(main.fromQuickCapture('third'), false);
});

test('completion and dismissal are permanent even if a copy or drag wins the race with the first hint', () => {
  for (const beforeShow of [true, false]) {
    const open = device();
    const hints = open();
    if (!beforeShow) assert.equal(hints.reuse([{ item: saved }]), true);
    hints.finish();
    assert.equal(open().finished(), true);
    assert.equal(open().reuse([{ item: saved }]), false);
    assert.equal(hints.capture(true, saved), false);
  }
});

test('denied storage falls back to one in-memory session', () => {
  const denied = () => { throw new Error('denied'); };
  const hints = createFirstRun({ getItem: denied, setItem: denied });
  assert.equal(hints.capture(true, saved), true);
  assert.equal(hints.capture(true, saved), false);
  assert.equal(hints.reuse([{ item: saved }]), true);
  hints.finish();
  assert.equal(hints.finished(), true);
});

test('a read-only preference store cannot roll the session back to an earlier hint', () => {
  const hints = createFirstRun({
    getItem: () => 'captured',
    setItem: () => { throw new Error('quota exceeded'); }
  });
  assert.equal(hints.reuse([{ item: saved }]), true);
  assert.equal(hints.reuse([{ item: saved }]), false);
  hints.finish();
  assert.equal(hints.finished(), true);
  assert.equal(hints.reuse([{ item: saved }]), false);
});

test('only positively registered desktop shortcuts can be advertised, using their actual modifiers', () => {
  const shortcut = 'CommandOrControl+Shift+K';
  for (const value of [null, undefined, shortcut, { shortcut }, { shortcut, registered: false },
    { shortcut: '  ', registered: true }, { shortcut, registered: 'false' }]) {
    assert.equal(globalFindKeys(value, true), '');
  }
  const keys = (shortcut, mac) => globalFindKeys({ shortcut, registered: true }, mac);
  assert.equal(keys(shortcut, true), '⌘ Shift K');
  assert.equal(keys(shortcut, false), 'Ctrl+Shift+K');
  assert.equal(keys('CmdOrCtrl+Alt+Y', true), '⌘ Option Y');
  assert.equal(keys('Ctrl+Shift+K', true), 'Ctrl Shift K');
  assert.equal(keys('Alt+Space', false), 'Alt+Space');
});

test('local computer copy is reserved for desktop loopback connections', () => {
  for (const [platform, host] of [['MacIntel', 'Mac'], ['Win32', 'PC'], ['Linux x86_64', 'computer']]) {
    assert.equal(welcomeTitle(true, platform), 'Your library is ready on this ' + host + '.');
    assert.equal(welcomeTitle(false, platform), 'Your library is ready.');
  }
});
