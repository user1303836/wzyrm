import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  altArrowStep, createHotkeySync, comboFromKeyboardEvent, defaultHotkeyMap, findHotkeyConflict, focusedDrawerRow, focusedThreadItem, formatComboDisplay, normalizeComboString, hasAssignedShortcut, historyDirection, isEditableTarget,
  isEditing, selectsCollection, isPlainEnter, isPlainKey, matchesHotkey, mergeHotkeys, preventRepeatedEnter, consumeCaptureEnter
} from '../src/lib/hotkeys.ts';
import { isUndoShortcut } from '../src/lib/undo.ts';
import { dismissLayer } from '../src/lib/layerStack.ts';
import { isTagDelimiter } from '../src/lib/tags.ts';

const editor = { tagName: 'TEXTAREA' };
const button = { tagName: 'BUTTON' };
const key = (key, options = {}) => ({
  key, target: editor, altKey: false, shiftKey: false, metaKey: false, ctrlKey: false,
  preventDefault() { this.defaultPrevented = true; }, ...options
});

test('thread shortcuts resolve the article containing focus, including a reply descendant', () => {
  const parent = { id: 'root' }, reply = { id: 'response' };
  const target = itemId => ({ closest: selector => selector.includes('thread-drawer') ? { dataset: { itemId } } : null });
  assert.equal(focusedThreadItem(target(reply.id), parent, [reply]), reply);
  assert.equal(focusedThreadItem(target(parent.id), parent, [reply]), parent);
  assert.equal(focusedThreadItem(target('other'), parent, [reply]), undefined);
  assert.equal(focusedThreadItem(button, parent, [reply]), undefined);
});

test('Shelf destination search sends only on a fresh unmodified Enter', () => {
  assert.ok(isPlainEnter(key('Enter')));
  assert.ok(!isPlainEnter(key('Tab')));
  for (const flag of ['shiftKey', 'altKey', 'metaKey', 'ctrlKey', 'isComposing', 'repeat', 'defaultPrevented']) {
    assert.equal(isPlainEnter(key('Enter', { [flag]: true })), false);
  }
  assert.equal(isPlainEnter(key('Enter', { keyCode: 229 })), false);
});

test('a held picker Enter cannot send a newly focused draft or insert a newline', () => {
  const held = key('Enter', { repeat: true });
  assert.equal(consumeCaptureEnter(held), false);
  assert.equal(held.defaultPrevented, true);
  const fresh = key('Enter');
  assert.equal(consumeCaptureEnter(fresh), true);
  assert.equal(fresh.defaultPrevented, true);
  const line = key('Enter', { repeat: true, shiftKey: true });
  assert.equal(consumeCaptureEnter(line), false);
  assert.ok(!line.defaultPrevented);
});

test('holding Enter cannot advance through two confirmation steps', () => {
  for (const [name, repeat, expected] of [['Enter', true, true], ['Enter', false, false], [' ', true, false]]) {
    let prevented = false;
    preventRepeatedEnter(key(name, { repeat, preventDefault: () => { prevented = true; } }));
    assert.equal(prevented, expected);
  }
});

test('rebound Enter and Space preserve activation on buttons, links and nested controls', () => {
  for (const [name, combo] of [['Enter', 'Enter'], [' ', 'Space']]) {
    for (const selector of ['button', 'summary', 'a', '[role="button"]', '[role="menuitem"]']) {
      const target = { closest: list => list.split(', ').includes(selector) ? button : null };
      const event = key(name, { target });
      assert.equal(matchesHotkey(event, combo, true), false);
      assert.equal(historyDirection(event, mergeHotkeys({ history_back: combo })), null);
      assert.equal(matchesHotkey(key(name, { target: {}, composedPath: () => [target] }), combo), false);
      assert.equal(matchesHotkey(key(name, { target, shiftKey: true }), 'Shift+' + combo), true);
    }
    assert.equal(matchesHotkey(key(name, { target: { tagName: 'ARTICLE' } }), combo), true);
  }
});

test('reassignment survives preference round trips without restoring the old owner', () => {
  const saved = { ...defaultHotkeyMap(), quick_find: '', channel_find: 'Cmd+K', quick_capture_channel: '' };
  const keys = mergeHotkeys(JSON.parse(JSON.stringify(saved)));
  const chord = key('k', { target: button, metaKey: true });
  assert.equal(matchesHotkey(chord, keys.quick_find), false);
  assert.equal(matchesHotkey(chord, keys.channel_find), true);
  assert.equal(keys.quick_capture_channel, '');
  assert.equal(mergeHotkeys({ quick_find: '   ' }).quick_find, 'Mod+K');
  assert.equal(mergeHotkeys({ quick_find: null }).quick_find, 'Mod+K');
  assert.equal(mergeHotkeys({}).quick_find, 'Mod+K');
});

test('IME confirmation and cancellation never submit, dismiss, record or navigate', () => {
  for (const stage of [{ isComposing: true }, { isComposing: false, keyCode: 229 }]) {
    const enter = key('Enter', stage);
    assert.equal(consumeCaptureEnter(enter), false);
    assert.equal(isTagDelimiter(enter), false);
    assert.equal(comboFromKeyboardEvent(enter), null);
    assert.equal(dismissLayer(key('Escape', stage), [() => assert.fail('dismissed')]), false);
    assert.equal(matchesHotkey(key('Escape', stage), 'Escape', true), false);
    assert.equal(isUndoShortcut(key('z', { ...stage, ctrlKey: true }), false), false);
    const back = key('ArrowLeft', { ...stage, altKey: true, target: button });
    assert.equal(historyDirection(back, defaultHotkeyMap()), null);
  }
  assert.equal(consumeCaptureEnter(key('Enter', { keyCode: 13 })), true);
  assert.equal(consumeCaptureEnter(key('Enter', { shiftKey: true })), false);
  assert.equal(consumeCaptureEnter(key('Enter', { defaultPrevented: true })), false);
});

test('search fields only hand plain navigation keys to their result lists', () => {
  for (const name of ['ArrowUp', 'ArrowDown', 'Enter']) {
    assert.equal(isPlainKey(key(name)), true);
    for (const state of ['altKey', 'ctrlKey', 'metaKey', 'shiftKey', 'isComposing', 'defaultPrevented']) {
      assert.equal(isPlainKey(key(name, { [state]: true })), false);
    }
    assert.equal(isPlainKey(key(name, { keyCode: 229 })), false);
    assert.equal(isPlainKey(key(name, { metaKey: true, shiftKey: true })), false);
  }
});

test('Quick Capture keeps the destination during paragraph movement and selection', () => {
  for (const [name, step] of [['ArrowUp', -1], ['ArrowDown', 1]]) {
    const event = key(name, { altKey: true, target: button });
    assert.equal(altArrowStep(event, 'vertical'), step);
    assert.equal(altArrowStep(event, 'horizontal'), null);
    for (const target of [editor, { tagName: 'INPUT' }, { isContentEditable: true }]) {
      for (const shiftKey of [true, false]) {
        assert.equal(altArrowStep({ ...event, target, shiftKey }, 'vertical'), null);
      }
    }
    for (const flag of ['shiftKey', 'ctrlKey', 'metaKey', 'isComposing', 'defaultPrevented']) {
      assert.equal(altArrowStep({ ...event, [flag]: true }, 'vertical'), null);
    }
    assert.equal(altArrowStep({ ...event, altKey: false }, 'vertical'), null);
  }
});

test('history aliases and remapped actions never run in an editor, even in capture phase', () => {
  const defaults = defaultHotkeyMap();
  const custom = mergeHotkeys({ history_back: 'Mod+Q', history_forward: 'Escape' });
  for (const [event, map, direction] of [
    [key('ArrowLeft', { altKey: true }), defaults, -1],
    [key('ArrowRight', { altKey: true }), defaults, 1],
    [key('[', { metaKey: true }), defaults, -1],
    [key(']', { ctrlKey: true }), defaults, 1],
    [key('q', { metaKey: true }), custom, -1],
    [key('Escape'), custom, 1]
  ]) {
    assert.equal(historyDirection({ ...event, target: button }, map), direction);
    for (const target of [editor, { tagName: 'INPUT' }, { tagName: 'SELECT' }, { isContentEditable: true }]) {
      assert.equal(historyDirection({ ...event, target }, map), null);
    }
  }
});

test('rich text descendants, text nodes, ARIA textboxes and shadow editors own their keys', () => {
  for (const selector of ['[contenteditable=""]', '[contenteditable="true"]', '[contenteditable="plaintext-only"]', '[role="textbox"]']) {
    const child = { tagName: 'SPAN', closest: query => query.includes(selector) ? {} : null };
    assert.ok(isEditableTarget(child));
    assert.ok(isEditableTarget({ nodeType: 3, parentElement: child }));
  }
  const host = { tagName: 'CUSTOM-EDITOR', shadowRoot: { activeElement: editor } };
  assert.ok(isEditableTarget(host));
  const event = key('ArrowLeft', { target: button, altKey: true, composedPath: () => [editor, button] });
  assert.equal(historyDirection(event, defaultHotkeyMap()), null);
  const undo = { ...event, key: 'z', metaKey: true, altKey: false };
  assert.equal(isUndoShortcut(undo, isEditing(undo)), false);
  assert.equal(isEditableTarget(button), false);
});

test('input-enabled shortcuts leave selection, navigation, clipboard and deletion to the editor', () => {
  for (const name of ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Backspace', 'Delete', 'Home', 'End',
    'PageUp', 'PageDown', 'Insert', 'Tab', 'Enter', ' ', 'a', 'c', 'x', 'v', 'y', 'z', '[', ']']) {
    for (const mod of ['metaKey', 'ctrlKey', 'altKey']) {
      for (const shiftKey of [false, true]) {
        const event = key(name, { [mod]: true, shiftKey });
        const combo = comboFromKeyboardEvent(event);
        assert.equal(matchesHotkey(event, combo, true), false, combo);
      }
    }
  }
  assert.ok(matchesHotkey(key('Escape'), 'Escape', true));
  assert.ok(matchesHotkey(key('k', { metaKey: true }), 'Mod+K', true));
});

test('macOS Control editing commands stay native while Windows Ctrl+K and Ctrl+F still search', async t => {
  const navigator = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  t.after(() => navigator ? Object.defineProperty(globalThis, 'navigator', navigator) : delete globalThis.navigator);
  for (const platform of ['MacIntel', 'Win32']) {
    Object.defineProperty(globalThis, 'navigator', { configurable: true, value: { platform } });
    const { matchesHotkey } = await import('../src/lib/hotkeys.ts?' + platform);
    for (const letter of platform === 'MacIntel' ? 'aekwufbdhnp' : 'kf') {
      const event = key(letter, { ctrlKey: true });
      const combo = comboFromKeyboardEvent(event);
      assert.equal(matchesHotkey(event, combo, true), platform === 'Win32', platform + ' ' + combo);
      assert.ok(matchesHotkey({ ...event, target: button }, combo, true));
    }
  }
});

test('an explicit shortcut takes precedence over Inspector and hidden Back or Forward aliases', () => {
  const defaults = defaultHotkeyMap();
  for (const shiftKey of [false, true]) {
    const event = key('i', { target: button, shiftKey });
    const map = mergeHotkeys({ quick_find: shiftKey ? 'Shift+I' : 'I' });
    assert.equal(hasAssignedShortcut(event, defaults), false);
    assert.equal(hasAssignedShortcut(event, map), true);
    assert.equal(matchesHotkey(event, map.quick_find), true);
  }
  for (const [direction, alt, mod] of [[-1, 'ArrowLeft', '['], [1, 'ArrowRight', ']']]) {
    const event = defaults.history_back.startsWith('Mod')
      ? key(alt, { target: button, altKey: true }) : key(mod, { target: button, metaKey: true });
    const map = mergeHotkeys({ quick_find: comboFromKeyboardEvent(event) });
    assert.equal(historyDirection(event, defaults), direction);
    assert.equal(historyDirection(event, map), null);
    assert.equal(matchesHotkey(event, map.quick_find), true);
  }
});

test('literal plus survives recording, normalization, display, and saved shortcut dispatch', () => {
  for (const metaKey of [false, true]) {
    const event = key('+', { target: button, code: 'Equal', shiftKey: true, metaKey });
    const combo = comboFromKeyboardEvent(event);
    assert.equal(combo, metaKey ? 'Mod+Plus' : 'Plus');
    assert.equal(normalizeComboString(metaKey ? 'Mod++' : '+'), combo);
    const map = mergeHotkeys({ focus_composer: combo });
    assert.ok(formatComboDisplay(map.focus_composer).endsWith('+'));
    assert.ok(matchesHotkey(event, map.focus_composer));
    assert.ok(matchesHotkey({ ...event, shiftKey: false, code: 'NumpadAdd' }, combo));
    assert.ok(!matchesHotkey({ ...event, key: '=' }, combo));
  }
});

test('Shift+Space remains distinct from unmodified Space in the recorder and dispatcher', () => {
  const event = key(' ', { target: { tagName: 'ARTICLE' }, shiftKey: true });
  const combo = comboFromKeyboardEvent(event);
  assert.equal(combo, 'Shift+Space');
  assert.ok(matchesHotkey(event, combo));
  assert.ok(!matchesHotkey(event, 'Space'));
  assert.ok(!matchesHotkey({ ...event, shiftKey: false }, combo));
});

test('drawer shortcuts identify the focused pinned file, timeline item or empty toolbar', () => {
  const control = (row, file) => ({ closest: selector => {
    if (selector.includes('pinned-drawer')) return {};
    if (selector.includes('data-pinned-file')) return file && { dataset: { pinnedFile: file } };
    return row && { dataset: row };
  } });
  assert.equal(focusedDrawerRow(button), undefined);
  const pin = focusedDrawerRow(control({ pinnedId: 'wildlife' }, 'photo'));
  assert.equal(pin.pinned, 'wildlife');
  assert.equal(pin.attachment, 'photo');
  assert.equal(focusedDrawerRow(control({ aroundId: 'studio' })).around, 'studio');
  assert.deepEqual(focusedDrawerRow(control()), { pinned: undefined, around: undefined, attachment: undefined });
});

test('shortcut maps persist in order, ignore late snapshots and roll back to the last confirmed binding', async () => {
  const calls = [], published = [];
  const sync = createHotkeySync('9', (map, failed) => published.push([map, !!failed]));
  const snapshot = sync.revision;
  const held = Promise.withResolvers();
  const write = async map => {
    calls.push(map);
    if (map === '8') await held.promise;
    if (map === '6') throw new Error('503');
  };
  const first = sync.save('8', write);
  const second = sync.save('7', write);
  await Promise.resolve();
  sync.receive('9');
  assert.deepEqual(calls, ['8']);
  held.resolve();
  await Promise.all([first, second]);
  sync.receive('9', snapshot);
  assert.deepEqual(published, [['8', false], ['7', false]]);
  await sync.save('6', write);
  assert.deepEqual(calls, ['8', '7', '6']);
  assert.deepEqual(published.at(-1), ['7', true]);
});

test('a hub switch cancels queued shortcut writes and ignores late failures', async () => {
  const published = [];
  const sync = createHotkeySync('old', value => published.push(value));
  const pending = Promise.withResolvers();
  const writes = [];
  sync.save('first', () => pending.promise);
  const last = sync.save('second', async value => writes.push(value));
  await Promise.resolve();
  sync.reset();
  sync.receive('new hub');
  pending.reject(new Error('offline'));
  await last;
  assert.deepEqual(writes, []);
  assert.equal(published.at(-1), 'new hub');
});

test('Select All stays in a focused collection and leaves filename editors alone', () => {
  for (const mod of ['ctrlKey', 'metaKey']) {
    const row = { closest: selector => selector.includes('data-file-row') ? {} : null };
    const event = key('a', { [mod]: true, target: row });
    assert.ok(selectsCollection(event));
    for (const flag of ['altKey', 'shiftKey', 'isComposing', 'defaultPrevented']) {
      assert.ok(!selectsCollection({ ...event, [flag]: true }));
    }
    assert.ok(!selectsCollection({ ...event, target: { ...row, tagName: 'INPUT' } }));
    assert.ok(!selectsCollection({ ...event, target: button }));
  }
});

test('all 18 shifted symbol keys plus +, >, ?, and Shift+D round-trip cleanly and preserve text input (#36)', () => {
  const shiftedSymbols = [
    ['!', '1', 'Digit1'],
    ['@', '2', 'Digit2'],
    ['#', '3', 'Digit3'],
    ['$', '4', 'Digit4'],
    ['%', '5', 'Digit5'],
    ['^', '6', 'Digit6'],
    ['&', '7', 'Digit7'],
    ['*', '8', 'Digit8'],
    ['(', '9', 'Digit9'],
    [')', '0', 'Digit0'],
    ['_', '-', 'Minus'],
    ['~', '`', 'Backquote'],
    [':', ';', 'Semicolon'],
    ['{', '[', 'BracketLeft'],
    ['}', ']', 'BracketRight'],
    ['<', ',', 'Comma'],
    ['"', "'", 'Quote'],
    ['|', '\\', 'Backslash']
  ];

  for (const [shifted, unshifted, code] of shiftedSymbols) {
    for (const mods of [{}, { ctrlKey: true }, { metaKey: true }, { altKey: true }]) {
      const event = key(shifted, { target: button, code, shiftKey: true, ...mods });
      const combo = comboFromKeyboardEvent(event);
      assert.ok(combo, `expected combo for Shift+${code}`);
      const persisted = mergeHotkeys(JSON.parse(JSON.stringify({ quick_find: combo })));
      assert.equal(persisted.quick_find, normalizeComboString(combo));
      assert.ok(formatComboDisplay(persisted.quick_find).endsWith(shifted));
      assert.equal(matchesHotkey(event, persisted.quick_find, true), true, `matchesHotkey failed for ${combo}`);
      assert.equal(hasAssignedShortcut(event, persisted), true, `hasAssignedShortcut failed for ${combo}`);

      // Unshifted sibling on the same physical key must not trigger the shifted symbol binding.
      const plain = key(unshifted, { target: button, code, shiftKey: false, ...mods });
      assert.equal(matchesHotkey(plain, persisted.quick_find, true), false, `unshifted ${unshifted} matched ${combo}`);

      // Legacy saved Shift+<symbol> still matches and reports conflicts against the recorded binding.
      const legacy = `Shift+${combo}`;
      assert.equal(matchesHotkey(event, legacy, true), true, `legacy ${legacy} failed`);
      assert.equal(findHotkeyConflict(persisted, 'channel_find', legacy)?.id, 'quick_find');
    }

    // Typing shifted symbols inside an editor must insert text even when bound to allowInInput actions.
    const inEditor = key(shifted, { target: editor, code, shiftKey: true });
    assert.equal(matchesHotkey(inEditor, comboFromKeyboardEvent(inEditor), true), false, `editor blocked for ${shifted}`);
  }

  // Shift+Equal (+), Shift+Period (>), Shift+Slash (?), and Shift+D round-trip cleanly too.
  for (const [shiftedKey, unshiftedKey, code, expected] of [
    ['+', '=', 'Equal', 'Plus'],
    ['>', '.', 'Period', 'Shift+.'],
    ['?', '/', 'Slash', 'Shift+?'],
    ['D', 'd', 'KeyD', 'Shift+D']
  ]) {
    const event = key(shiftedKey, { target: button, code, shiftKey: true });
    const combo = comboFromKeyboardEvent(event);
    assert.equal(combo, expected);
    const persisted = mergeHotkeys(JSON.parse(JSON.stringify({ quick_find: combo })));
    assert.equal(matchesHotkey(event, persisted.quick_find, true), true, expected);
    assert.equal(hasAssignedShortcut(event, persisted), true, expected);
    const unshifted = key(unshiftedKey, { target: button, code, shiftKey: false });
    assert.equal(matchesHotkey(unshifted, persisted.quick_find, true), false, `unshifted ${unshiftedKey} matched ${expected}`);
    const inEditor = key(shiftedKey, { target: editor, code, shiftKey: true });
    assert.equal(matchesHotkey(inEditor, persisted.quick_find, true), false, `editor blocked for ${expected}`);
  }

  // Conflict detection catches unshifted '?' against default 'Shift+?' and ignores unbound '' entries.
  const defaults = defaultHotkeyMap();
  assert.equal(findHotkeyConflict(defaults, 'quick_find', '?')?.id, 'open_hotkeys');
  const unbound = { ...defaults, quick_find: '', channel_find: '' };
  assert.equal(findHotkeyConflict(unbound, 'quick_find', ''), null);
});

test('createHotkeySync adopts remote updates received during a delayed HTTP response without overwriting them (#38)', async () => {
  const base = defaultHotkeyMap();
  let hubState = { ...base };
  const writes = [];
  const published = [];
  const sync = createHotkeySync(
    base,
    (map, failed) => published.push([{ ...map }, !!failed]),
    async () => ({ ...hubState })
  );

  // Window A edits quick_find -> Shift+D; hub commits immediately, but HTTP response to A is delayed.
  const delayedResponse = Promise.withResolvers();
  const editA1 = { ...base, quick_find: 'Shift+D' };
  const saveA1 = sync.save(editA1, async (map) => {
    writes.push({ ...map });
    hubState = { ...map };
    await delayedResponse.promise;
  });
  await Promise.resolve();

  // A receives its own WS echo first, then B edits channel_find -> Shift+L and A receives B's WS update while saveA1 is pending.
  sync.receive({ ...hubState });
  hubState = { ...hubState, channel_find: 'Shift+L' };
  sync.receive({ ...hubState });
  assert.equal(published.at(-1)[0].quick_find, 'Shift+D');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');

  // Deliver A's delayed HTTP response. A must keep Shift+L and issue no extra clobbering write.
  delayedResponse.resolve();
  await saveA1;
  assert.equal(writes.length, 1);
  assert.equal(published.at(-1)[0].quick_find, 'Shift+D');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');

  // A edits unrelated toggle_sidebar -> Shift+H; all three bindings must survive on A and hub.
  const editA2 = { ...published.at(-1)[0], toggle_sidebar: 'Shift+H' };
  await sync.save(editA2, async (map) => {
    writes.push({ ...map });
    hubState = { ...map };
  });
  assert.equal(hubState.quick_find, 'Shift+D');
  assert.equal(hubState.channel_find, 'Shift+L');
  assert.equal(hubState.toggle_sidebar, 'Shift+H');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');
});

test('createHotkeySync repairs hub clobbering when an outbound PUT is delayed behind another window (#38)', async () => {
  const base = defaultHotkeyMap();
  let hubState = { ...base };
  const writes = [];
  const published = [];
  const sync = createHotkeySync(
    base,
    (map, failed) => published.push([{ ...map }, !!failed]),
    async () => ({ ...hubState })
  );

  // Window A edits quick_find -> Shift+D, but its outbound PUT is held BEFORE reaching the hub.
  const delayedOutbound = Promise.withResolvers();
  const editA1 = { ...base, quick_find: 'Shift+D' };
  let firstWrite = true;
  const saveA1 = sync.save(editA1, async (map) => {
    if (firstWrite) {
      firstWrite = false;
      await delayedOutbound.promise;
    }
    writes.push({ ...map });
    hubState = { ...map };
  });
  await Promise.resolve();

  // Window B saves channel_find -> Shift+L on the hub FIRST; A receives WS update while outbound PUT is still held.
  hubState = { ...base, channel_find: 'Shift+L' };
  sync.receive({ ...hubState });
  assert.equal(published.at(-1)[0].quick_find, 'Shift+D');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');

  // Release A's delayed outbound PUT: it hits hub and clobbers channel_find back to Mod+F, then A repairs hub.
  delayedOutbound.resolve();
  await saveA1;
  assert.equal(writes.length, 2);
  assert.equal(hubState.quick_find, 'Shift+D');
  assert.equal(hubState.channel_find, 'Shift+L');
  assert.equal(published.at(-1)[0].quick_find, 'Shift+D');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');

  // Subsequent edit on A preserves all three bindings.
  const editA2 = { ...published.at(-1)[0], toggle_sidebar: 'Shift+H' };
  await sync.save(editA2, async (map) => {
    writes.push({ ...map });
    hubState = { ...map };
  });
  assert.equal(hubState.quick_find, 'Shift+D');
  assert.equal(hubState.channel_find, 'Shift+L');
  assert.equal(hubState.toggle_sidebar, 'Shift+H');
});

test('createHotkeySync handles same-key remote override, queued edits, and failed saves without losing remote changes (#38)', async () => {
  const base = defaultHotkeyMap();
  let hubState = { ...base };
  const published = [];
  const sync = createHotkeySync(
    base,
    (map, failed) => published.push([{ ...map }, !!failed]),
    async () => ({ ...hubState })
  );

  // Same-key newer remote edit after A commits: A adopts B's newer value on settle instead of clobbering it.
  const gate1 = Promise.withResolvers();
  const p1 = sync.save({ ...base, quick_find: 'Shift+D' }, async (map) => {
    hubState = { ...map };
    await gate1.promise;
  });
  await Promise.resolve();
  hubState = { ...hubState, quick_find: 'Shift+X' };
  sync.receive({ ...hubState });
  gate1.resolve();
  await p1;
  assert.equal(hubState.quick_find, 'Shift+X');
  assert.equal(published.at(-1)[0].quick_find, 'Shift+X');

  // Failed local save rolls back the failed local key while preserving a remote edit received during the failure.
  const gate2 = Promise.withResolvers();
  const p2 = sync.save({ ...published.at(-1)[0], toggle_sidebar: 'Shift+H' }, async () => {
    await gate2.promise;
    throw new Error('503');
  });
  await Promise.resolve();
  hubState = { ...hubState, channel_find: 'Shift+L' };
  sync.receive({ ...hubState });
  gate2.reject(new Error('503'));
  await p2;
  assert.equal(published.at(-1)[1], true);
  assert.equal(published.at(-1)[0].toggle_sidebar, base.toggle_sidebar);
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');

  // Stale snapshot (older revision) is still ignored.
  const staleRev = sync.revision;
  await sync.save({ ...published.at(-1)[0], toggle_sidebar: 'Shift+H' }, async (map) => {
    hubState = { ...map };
  });
  sync.receive({ ...base }, staleRev);
  assert.equal(published.at(-1)[0].toggle_sidebar, 'Shift+H');
  assert.equal(published.at(-1)[0].channel_find, 'Shift+L');
});
