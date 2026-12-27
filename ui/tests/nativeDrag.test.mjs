import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import { beginChannelMovePointerDrag, isInternalMoveDragActive, registerWorkspaceDrops, subscribeDragPreview } from '../src/lib/dragPreview.ts';

const hooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub = 'export const getEffectiveHubUrl = () => window.hub, isLoopbackHub = () => false, getAuthToken = () => window.token, ' +
        'getStoredLibraryId = () => window.library, fileLink = f => f.content_url, getDownloadUrl = null, resolveAssetUrl = url => url, recordFiles = () => {}';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const native = await import('../src/lib/native.ts');
hooks.deregister();

function desktop(t, invoke) {
  globalThis.window = Object.assign(new EventTarget(), {
    __TAURI_INTERNALS__: { invoke }, hub: 'https://hub.test', library: 'library', token: null
  });
  t.after(() => {
    native.markOutboundDragEnd();
    native.clearDragCache();
    delete globalThis.window;
  });
}

const files = ['left', 'right'].map(id => ({ id, filename: id + '.wav', content_url: '/' + id }));
const flush = () => new Promise(setImmediate);
function pointer(type, data = {}, target = window) {
  const { trusted = false, ...fields } = data;
  const event = Object.assign(new Event(type, { cancelable: true }), {
    clientX: 0, clientY: 0, pointerId: 1, isPrimary: true, button: 0, buttons: 1, ...fields
  });
  if (trusted) Object.defineProperty(event, 'isTrusted', { value: true });
  target.dispatchEvent(event);
  return event;
}

test('only a captured, trusted Mac mouse drag can defer an empty buttons mask to AppKit', async t => {
  const starts = [];
  desktop(t, async (cmd, args) => cmd === 'prepare_drag_files' ? ['/left'] : starts.push(args.paths));
  t.after(() => { delete navigator.platform; });
  let captured;
  // The tile handles the press after the window's capture phase has finished.
  const tile = new EventTarget();
  tile.setPointerCapture = id => captured = id;
  tile.hasPointerCapture = id => captured === id;
  tile.releasePointerCapture = () => captured = null;
  tile.addEventListener('pointerdown', event => native.beginNativePointerDrag(event, () => [files[0]]));
  for (const [platform, pointerType, trusted, lost] of [
    ['Win32', 'mouse', true], ['MacIntel', 'touch', true], ['MacIntel', 'mouse', false],
    ['MacIntel', 'mouse', true, true], ['MacIntel', 'mouse', true]
  ]) {
    Object.defineProperty(navigator, 'platform', { value: platform, configurable: true });
    pointer('pointerdown', { buttons: 0, pointerType, trusted }, tile);
    if (lost) captured = null;
    pointer('pointermove', { buttons: 0, clientX: 18, pointerType, trusted });
    await flush();
    const expected = platform === 'MacIntel' && pointerType === 'mouse' && trusted && !lost;
    assert.deepEqual(starts.splice(0), expected ? [['/left']] : []);
    if (expected) assert.equal(captured, null);
    pointer('pointerup');
  }
});

test('native recognition survives a transient button sample and an unrelated pointer release', async t => {
  const calls = [];
  desktop(t, async cmd => {
    calls.push(cmd);
    if (cmd === 'prepare_drag_files') return ['/left'];
  });
  const errors = [];
  native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], { onError: msg => errors.push(msg) });
  pointer('pointermove', { clientX: 12, buttons: 0 });
  pointer('pointerup', { pointerId: 2 });
  pointer('pointermove', { pointerId: 2, clientX: 10 });
  pointer('pointermove', { clientX: 5 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files']);
  pointer('pointermove', { clientX: 8 });
  pointer('pointermove', { clientX: 14 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files', 'start_native_drag']);
  assert.deepEqual(errors, []);
});

test('becoming visible between the activating press and movement preserves a drag', async t => {
  const starts = [];
  desktop(t, async (cmd, args) => cmd === 'prepare_drag_files' ? ['/left'] : starts.push(args.paths));
  globalThis.document = { hidden: false };
  t.after(() => { delete globalThis.document; });
  native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]]);
  pointer('visibilitychange');
  pointer('focus');
  pointer('pointermove', { clientX: 12 });
  await flush();
  assert.deepEqual(starts, [['/left']]);
  native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]]);
  document.hidden = true;
  pointer('visibilitychange');
  pointer('pointermove', { clientX: 12 });
  await flush();
  assert.equal(starts.length, 1);
});

test('a held drag retries a broken prewarm exactly once without waiting for another move', async t => {
  for (const eager of [true, false]) {
    const first = Promise.withResolvers();
    const attempts = [], starts = [], errors = [];
    desktop(t, async (cmd, args) => {
      if (cmd === 'start_native_drag') return starts.push(args.paths);
      attempts.push(args.eager);
      return attempts.length === 1 ? first.promise : ['/ready'];
    });
    native.clearDragCache();
    if (eager) native.prewarmDragAttachments([files[0]], { eager: true });
    native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], { onError: msg => errors.push(msg) });
    pointer('pointermove', { clientX: 9 });
    first.reject('Download interrupted: connection reset');
    await flush();
    assert.deepEqual(attempts, [eager, false]);
    assert.deepEqual(starts, [['/ready']]);
    assert.deepEqual(errors, []);
    pointer('pointerup');
  }
});

test('interrupted preparation never retries after release, removal, scope change or denial', async t => {
  let first, calls;
  desktop(t, async cmd => {
    calls.push(cmd);
    return first.promise;
  });
  const file = { ...files[0], item_id: 'item' };
  for (const cause of ['pointerup', 'pointercancel', 'blur', 'remove', 'scope', 'denied', 'repeated']) {
    native.clearDragCache();
    first = Promise.withResolvers();
    calls = [];
    const errors = [];
    native.beginNativePointerDrag(pointer('pointerdown'), () => [file], { onError: msg => errors.push(msg) });
    pointer('pointermove', { clientX: 12 });
    if (cause === 'remove') native.reconcileDragFiles(file.item_id);
    else if (cause === 'scope') window.library = 'new';
    else if (cause !== 'denied' && cause !== 'repeated') pointer(cause);
    first.reject(cause === 'denied' ? 'Could not download the file (HTTP 403 Forbidden).' : 'Download interrupted: connection reset');
    await flush();
    assert.deepEqual(calls, Array(cause === 'repeated' ? 2 : 1).fill('prepare_drag_files'), cause);
    assert.equal(errors.length, ['pointercancel', 'blur'].includes(cause) ? 0 : 1, cause);
  }
});

test('a library change before movement explains the interrupted drag and never exports old paths', async t => {
  const calls = [], errors = [];
  desktop(t, async cmd => { calls.push(cmd); return ['/old']; });
  native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], { onError: msg => errors.push(msg) });
  window.library = 'new';
  pointer('pointermove', { clientX: 12 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files']);
  assert.equal(errors.length, 1);
  assert.match(errors[0], /library changed/i);
});

test('a lost pointerup cannot start the old file or dismiss a newer preview', async t => {
  const preparations = files.map(() => Promise.withResolvers());
  const starts = [], errors = [];
  let preview;
  desktop(t, async (cmd, { items, paths }) => {
    if (cmd === 'prepare_drag_files') return preparations[files.findIndex(f => f.id === items[0].id)].promise;
    starts.push(paths);
  });
  t.after(subscribeDragPreview(state => preview = state));
  for (const file of files) {
    native.beginNativePointerDrag(pointer('pointerdown'), () => [file], { onError: msg => errors.push(msg) });
    pointer('pointermove', { clientX: 9 });
    assert.equal(preview.title, file.filename);
  }
  preparations[0].resolve(['/left']);
  await flush();
  assert.deepEqual(starts, []);
  assert.ok(preview.active);
  preparations[1].resolve(['/right']);
  await flush();
  assert.deepEqual(starts, [['/right']]);
  assert.deepEqual(errors, []);
  assert.ok(!preview.active);
});

test('Escape, a hidden window and pointer cancellation disarm pending drags', async t => {
  let pending;
  desktop(t, async cmd => {
    assert.equal(cmd, 'prepare_drag_files');
    return pending.promise;
  });
  let preview;
  t.after(subscribeDragPreview(state => preview = state));
  for (const event of ['keydown', 'pointercancel', 'blur', 'visibilitychange', 'pagehide']) {
    native.clearDragCache();
    pending = Promise.withResolvers();
    const preparing = [], errors = [];
    native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], {
      onPreparingChange: value => preparing.push(value), onError: msg => errors.push(msg)
    });
    pointer('pointermove', { clientX: 9 });
    pointer(event, { key: 'Escape' });
    assert.ok(!preview.active, event);
    assert.deepEqual(preparing, [true, false], event);
    pending.resolve(['/left']);
    await flush();
    assert.deepEqual(errors, [], event);
  }
});

test('shelf drags may cross the threshold inside the track before leaving it', async t => {
  const starts = [];
  desktop(t, async (cmd, args) => cmd === 'prepare_drag_files' ? ['/left'] : starts.push(args.paths));
  native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], { shouldStart: e => e.clientY > 30 });
  pointer('pointermove', { clientX: 20 });
  await flush();
  assert.deepEqual(starts, []);
  pointer('pointermove', { clientY: 40 });
  await flush();
  assert.deepEqual(starts, [['/left']]);
});

test('native string rejections reach the error handler and the next gesture can start', async t => {
  const messages = [];
  let starts = 0;
  desktop(t, async cmd => {
    if (cmd === 'prepare_drag_files') return ['/left'];
    if (!starts++) throw 'File staged. Drag again to export.';
  });
  for (let i = 0; i < 2; ++i) {
    native.beginNativePointerDrag(pointer('pointerdown'), () => [files[0]], { onError: msg => messages.push(msg) });
    pointer('pointermove', { clientX: 12 });
    await flush();
  }
  assert.equal(starts, 2);
  assert.deepEqual(messages, ['File staged. Drag again to export.']);
});

test('new presses recover lost end events without opening a self-drop gap', t => {
  desktop(t, async () => {});
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() + 1000 });
  const external = { dataTransfer: { types: ['Files'] } };
  for (const start of [native.markBrowserInternalDragStart, native.markOutboundDragStart]) {
    start();
    pointer('pointerdown');
    t.mock.timers.tick(749);
    assert.ok(native.shouldIgnoreFileDrop(external));
    t.mock.timers.tick(1);
    assert.ok(!native.shouldIgnoreFileDrop(external));
    t.mock.timers.setTime(Date.now() - 10_000);
    assert.ok(!native.shouldIgnoreFileDrop(external), 'a clock adjustment must not revive an old drag');
    assert.ok(native.shouldIgnoreFileDrop({ dataTransfer: { types: ['Files', 'application/x-wzyrm-attachment'] } }));
  }
});

test('late native events cannot clear a newer guard or restart its grace period', async t => {
  desktop(t, async () => {});
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() + 1000 });
  const handlers = new Map();
  window.__TAURI__ = { event: { listen: async (name, fn) => { handlers.set(name, fn); return () => handlers.delete(name); } } };
  const stop = await native.subscribeNativeOutboundDragEvents();
  const emit = (event, generation) => handlers.get('wzyrm://outbound-drag-' + event)({ payload: { generation, filenames: [] } });
  emit('start', 1);
  emit('start', 2);
  emit('end', 1);
  t.mock.timers.tick(1000);
  assert.ok(native.isOutboundDragActive());
  emit('end', 2);
  t.mock.timers.tick(750);
  emit('start', 1);
  emit('end', 2);
  assert.ok(!native.isOutboundDragActive());
  native.markOutboundDragStart();
  emit('end', 3);
  t.mock.timers.tick(750);
  emit('start', 3);
  assert.ok(!native.isOutboundDragActive(), 'an end delivered before its start retired that generation');
  stop();
  assert.equal(handlers.size, 0);
});

test('a long native drag stays protected until the OS releases it even when end is lost', async t => {
  let held = true;
  desktop(t, async cmd => {
    assert.equal(cmd, 'is_outbound_drag_active');
    return held;
  });
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() + 1000 });
  native.markOutboundDragStart();
  pointer('blur');
  t.mock.timers.tick(30_000);
  await flush();
  t.mock.timers.tick(1000);
  assert.ok(native.isOutboundDragActive());
  held = false;
  pointer('focus');
  await flush();
  t.mock.timers.tick(750);
  assert.ok(!native.isOutboundDragActive());
  globalThis.document = { hidden: false };
  t.after(() => { delete globalThis.document; });
  native.markOutboundDragStart();
  pointer('visibilitychange');
  await flush();
  t.mock.timers.tick(750);
  assert.ok(!native.isOutboundDragActive());
});

test('lost browser and native ends expire even if the desktop bridge stops responding', async t => {
  desktop(t, () => new Promise(() => {}));
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() + 1000 });
  for (const start of [native.markBrowserInternalDragStart, native.markOutboundDragStart]) {
    start();
    t.mock.timers.tick(30_000);
    t.mock.timers.tick(3000);
    t.mock.timers.tick(750);
    assert.ok(!native.isOutboundDragActive());
  }
});

test('ongoing browser drag events keep the self-drop guard alive past the idle deadline', t => {
  desktop(t, async () => {});
  t.mock.timers.enable({ apis: ['Date', 'setTimeout'], now: Date.now() + 1000 });
  native.markBrowserInternalDragStart();
  t.mock.timers.tick(20_000);
  pointer('drag');
  t.mock.timers.tick(11_000);
  t.mock.timers.tick(750);
  assert.ok(native.isOutboundDragActive());
  pointer('drop');
  t.mock.timers.tick(750);
  assert.ok(!native.isOutboundDragActive());
});

test('interrupted channel moves release selection and never drop through a later gesture', t => {
  desktop(t, async () => {});
  globalThis.document = { body: { style: { userSelect: 'text' } } };
  t.after(() => { delete globalThis.document; });
  let ended = 0;
  const down = pointer('pointerdown');
  beginChannelMovePointerDrag(down, {
    itemIds: ['one'], preview: { kind: 'item', title: 'one' },
    onDragEnd: () => ended++, onDropChannel: () => assert.fail('stale drop')
  });
  pointer('pointermove', { clientX: 12 });
  assert.ok(isInternalMoveDragActive());
  assert.equal(document.body.style.userSelect, 'none');
  pointer('pointerup', { pointerId: 2 });
  assert.equal(ended, 0);
  pointer('pointerdown');
  assert.equal(ended, 1);
  assert.equal(document.body.style.userSelect, 'text');
  pointer('pointerup');
  assert.equal(ended, 1);
});

test('dragging a selected file requires a matching selection and keeps its order', () => {
  const [left, right] = files;
  for (const selection of [[], [left]]) {
    assert.deepEqual(native.attachmentDragTargets(right, true, selection), [right]);
  }
  assert.deepEqual(native.attachmentDragTargets(right, false, files), [right]);
  assert.deepEqual(native.attachmentDragTargets(right, true, files), files);
  const stale = { ...right, source_offline: true };
  assert.deepEqual(native.attachmentDragTargets(right, true, [stale, left]), [right, left]);
});

test('a stuck hover releases the shared request and late completion cannot undo a retry', { timeout: 2000 }, async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const stalled = Promise.withResolvers();
  let calls = 0;
  desktop(t, async cmd => {
    assert.equal(cmd, 'prepare_drag_files');
    return ++calls === 1 ? stalled.promise : ['/new'];
  });
  native.prewarmDragAttachments([files[0]], { eager: true });
  const drag = native.startNativeDragForAttachments([files[0]]);
  t.mock.timers.tick(60_000);
  await assert.rejects(drag, /timed out/i);
  assert.deepEqual(await native.prepareDragFiles([files[0]]), ['/new']);
  stalled.resolve(['/old']);
  await new Promise(setImmediate);
  assert.deepEqual(await native.prepareDragFiles([files[0]]), ['/new']);
  assert.equal(calls, 2);
});

test('clearing an in-flight group cannot replace or untrack the next preparation', async t => {
  const old = Promise.withResolvers(), next = Promise.withResolvers();
  let calls = 0;
  desktop(t, async () => ++calls === 1 ? old.promise : next.promise);
  native.prewarmDragAttachments(files);
  native.clearDragCache();
  native.prewarmDragAttachments(files);
  old.resolve(['/old-left', '/old-right']);
  await new Promise(setImmediate);
  const preparing = native.prepareDragFiles(files);
  next.resolve(['/new-left', '/new-right']);
  assert.deepEqual(await preparing, ['/new-left', '/new-right']);
  assert.equal(calls, 2);
});

test('changing hubs, library or credentials invalidates both cached groups and pending paths', async t => {
  let calls = 0;
  const stalled = Promise.withResolvers();
  desktop(t, async (cmd, { items }) => {
    assert.equal(cmd, 'prepare_drag_files');
    if (++calls === 1) return stalled.promise;
    return items.map(file => '/' + calls + '/' + file.id);
  });
  const first = native.startNativeDragForAttachments(files);
  window.hub = 'https://new.test';
  stalled.resolve(['/stale-left', '/stale-right']);
  await assert.rejects(first, /library|connection/i);
  assert.deepEqual(await native.prepareDragFiles(files), ['/2/left', '/2/right']);
  window.token = 'refreshed';
  assert.deepEqual(await native.prepareDragFiles(files), ['/3/left', '/3/right']);
  window.library = 'second';
  assert.deepEqual(await native.prepareDragFiles(files), ['/4/left', '/4/right']);
  assert.equal(calls, 4);
});

test('each new press refreshes a mutable linked file and includes its library and content identity', async t => {
  const linked = { ...files[0], storage_mode: 'linked', blob_hash: 'previous' };
  const staged = [], starts = [];
  desktop(t, async (cmd, { items, paths }) => {
    if (cmd === 'start_native_drag') return starts.push(paths);
    staged.push(items[0]);
    return ['/copy-' + staged.length];
  });
  for (let i = 0; i < 2; i++) {
    native.beginNativePointerDrag(pointer('pointerdown'), () => [linked]);
    await flush();
    pointer('pointermove', { clientX: 12 });
    await flush();
    pointer('pointerup');
  }
  assert.deepEqual(starts, [['/copy-1'], ['/copy-2']]);
  assert.ok(staged.every(item => item.linked && item.library_id === window.library && item.blob_hash === linked.blob_hash));
});

test('empty, incomplete and failed preparations leave the whole selection retryable', async t => {
  let result;
  const starts = [];
  desktop(t, async (cmd, data) => {
    if (cmd === 'start_native_drag') return starts.push(data.paths);
    if (result instanceof Error) throw result;
    return result;
  });
  for (result of [[], ['/one'], ['/one', ''], ['/one', '/two', '/three'], new Error('rejected')]) {
    await assert.rejects(native.startNativeDragForAttachments(files), /prepare|rejected/i);
  }
  assert.deepEqual(starts, []);
  result = ['/new-one', '/new-two'];
  assert.ok(await native.startNativeDragForAttachments(files));
  assert.deepEqual(starts, [result]);
  await assert.rejects(native.startNativeDragForAttachments(files.map(f => ({ ...f, source_offline: true }))), /offline/i);
});

test('deleting or restoring one file invalidates its paths and pending batches without losing other files', async t => {
  const selection = files.map(file => ({ ...file, item_id: 'post' }));
  let calls = 0;
  const delayed = Promise.withResolvers();
  desktop(t, async (cmd, { items }) => {
    if (++calls === 2) return delayed.promise;
    return items.map(file => '/' + calls + '/' + file.id);
  });
  const [left, right] = selection;
  await native.prepareDragFiles(selection);
  native.reconcileDragFiles('post', { attachments: [left] });
  assert.deepEqual(await native.prepareDragFiles([left]), ['/1/left']);
  const retry = native.prepareDragFiles([right]);
  native.reconcileDragFiles('post');
  await assert.rejects(retry, /changed/);
  delayed.resolve(['/removed']);
  assert.deepEqual(await native.prepareDragFiles(selection), ['/3/left', '/3/right']);
});

test('hover skips large files while deliberate drags stage them in full', async t => {
  const large = { ...files[1], size_bytes: native.EAGER_PREWARM_MAX_BYTES + 1 };
  const batches = [];
  desktop(t, async (cmd, { items }) => {
    batches.push(items.map(file => file.id));
    return items.map(file => '/' + file.id);
  });
  await native.prepareDragFiles([files[0], large], { eager: true });
  await native.prepareDragFiles([files[0], large]);
  assert.deepEqual(batches, [['left'], ['left', 'right']]);
});

test('a large file can prepare past one minute but a missing reply still expires', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const large = { ...files[0], size_bytes: native.EAGER_PREWARM_MAX_BYTES + 1 };
  const pending = Promise.withResolvers();
  let calls = 0;
  desktop(t, async () => ++calls === 1 ? pending.promise : ['/retry']);
  const attempt = native.prepareDragFiles([large]);
  t.mock.timers.tick(60_000);
  await flush();
  const same = native.prepareDragFiles([large]);
  assert.equal(calls, 1);
  t.mock.timers.tick(14 * 60_000);
  await assert.rejects(attempt, /timed out/);
  await assert.rejects(same, /timed out/);
  assert.deepEqual(await native.prepareDragFiles([large]), ['/retry']);
});

test('Quick Capture forwards its saved ID to the main window without bringing it forward', async t => {
  const events = [];
  desktop(t, async () => assert.fail('unexpected window command'));
  window.__TAURI__ = { event: { emitTo: async (...args) => events.push(args) } };
  await native.notifyQuickCapture({ id: 'saved', channel_slug: 'notes', body: 'private' }, 'library');
  assert.equal(events[0][0], 'main');
  assert.equal(events[0][1], 'wzyrm://stashed');
  assert.equal(events[0][2].item_id, 'saved');
  assert.equal(events[0][2].library_id, 'library');
  assert.ok(!Object.hasOwn(events[0][2], 'body'));
});

test('remote linked files use a working copy and never suggest a remote path to local apps', async t => {
  const calls = [];
  desktop(t, async (cmd, data) => calls.push([cmd, data]));
  const file = { ...files[0], storage_mode: 'linked', linked_path: '/Volumes/Remote/left.wav' };
  await native.listOpenWithApps(file);
  await native.openAttachmentWith(file, null, false);
  assert.equal(calls[0][0], 'list_open_with_apps');
  assert.equal(calls[0][1].localPath, null);
  assert.equal(calls[1][0], 'open_attachment_with');
  assert.equal(calls[1][1].openOriginal, false);
  assert.equal(calls[1][1].attachment.storage_mode, 'linked');
});

test('native drag retries only missing files and never loops on repeated eviction', async t => {
  let attempts = 0;
  let failure = 'desktop drag cancelled';
  desktop(t, async command => {
    if (command === 'prepare_drag_files') return ['/left.wav'];
    attempts++;
    throw new Error(failure);
  });
  await assert.rejects(native.startNativeDragForAttachments([files[0]]), /cancelled/);
  assert.equal(attempts, 1);
  failure = 'file does not exist on disk: /left.wav';
  await assert.rejects(native.startNativeDragForAttachments([files[0]]), /does not exist/);
  assert.equal(attempts, 3);
});

test('a drag after desktop cache eviction restages the selection once in order', async t => {
  let preparations = 0;
  const starts = [];
  desktop(t, async (command, { items, paths }) => {
    if (command === 'prepare_drag_files') {
      preparations++;
      return items.map(item => '/' + preparations + '/' + item.filename);
    }
    assert.equal(command, 'start_native_drag');
    starts.push(paths);
    if (starts.length === 1) throw 'file does not exist on disk: /1/right.wav';
  });
  await native.prepareDragFiles(files);
  assert.equal(await native.startNativeDragForAttachments(files), true);
  assert.deepEqual(starts, [['/1/left.wav', '/1/right.wav'], ['/2/left.wav', '/2/right.wav']]);
});

test('restaging a stale path respects pointer release before a new native drag', async t => {
  let preparations = 0, starts = 0, ready = 0;
  desktop(t, async command => {
    if (command === 'prepare_drag_files') return ['/' + ++preparations + '/left.wav'];
    starts++;
    throw new Error('file does not exist on disk: /1/left.wav');
  });
  await native.prepareDragFiles([files[0]]);
  const started = await native.startNativeDragForAttachments([files[0]], {
    shouldCommit: () => preparations < 2, onDeferredReady: () => ready++
  });
  assert.deepEqual([started, starts, ready], [false, 1, 1]);
});

test('a remote image click, hover, selection and Lightbox prewarm wait for deliberate drag movement', async t => {
  const requests = [];
  desktop(t, async (cmd, args) => {
    if (cmd !== 'prepare_drag_files') return;
    requests.push(args);
    return args.items.map(a => '/' + a.filename);
  });
  for (const mib of [23, 38]) {
    const image = {
      id: 'proof-' + mib, kind: 'image', filename: 'proof.png', size_bytes: mib * 1024 ** 2,
      content_url: '/original/' + mib, thumb_url: '/thumb', preview_url: '/preview'
    };
    native.prewarmDragAttachments([image], { eager: true });
    native.prewarmDragAttachments([image]);
    native.beginNativePointerDrag(pointer('pointerdown'), () => [image]);
    pointer('pointerup');
    await flush();
    assert.equal(requests.length, 0);
    native.beginNativePointerDrag(pointer('pointerdown'), () => [image]);
    pointer('pointermove', { clientX: 10 });
    await flush();
    assert.equal(requests.length, 1);
    assert.equal(requests[0].items[0].content_url, image.content_url);
    assert.equal(requests[0].items[0].preview_url, undefined);
    assert.equal(requests[0].eager, false);
    requests.length = 0;
    pointer('pointerup');
  }
});

test('Float carries both the preview and the original on a remote hub', async t => {
  let call;
  desktop(t, async (cmd, args) => { call = { cmd, args }; });
  await native.openFloatWindow([{
    id: 'a', filename: 'proof.png', kind: 'image', content_url: '/content', thumb_url: '/thumb', preview_url: '/preview',
    width: 214, height: 480
  }, {
    id: 'b', filename: 'nodims.png', kind: 'image', content_url: '/content-b', width: 0, height: -10
  }]);
  assert.equal(call.cmd, 'open_float_window');
  const [image, nodims] = call.args.items;
  assert.deepEqual([image.thumb_url, image.preview_url, image.content_url], ['/thumb', '/preview', '/content']);
  assert.deepEqual([image.width, image.height], [214, 480]);
  assert.equal(nodims.width, undefined);
  assert.equal(nodims.height, undefined);
});

function workspace(t, invoke) {
  desktop(t, invoke);
  Object.assign(window, { innerWidth: 900, innerHeight: 720 });
  const drops = [];
  let reads = 0;
  const node = {
    dataset: { threadDropId: 'thread', channelDropId: 'visual', dropLabel: 'Design' },
    getBoundingClientRect() { reads++; return { left: 60, right: 180, top: 100, bottom: 135, width: 120, height: 35 }; },
    setAttribute() {}, removeAttribute() {}
  };
  globalThis.document = { body: { style: { userSelect: '' } }, querySelectorAll: () => [node] };
  t.after(() => { delete globalThis.document; });
  const unregister = registerWorkspaceDrops((source, target) => drops.push({ source, target }));
  t.after(unregister);
  const file = { ...files[0], item_id: 'album', size_bytes: 9 * 1024 * 1024, kind: 'image' };
  const { workspace } = native.workspaceSelection(file, [file]);
  function press() {
    native.beginNativePointerDrag(pointer('pointerdown', { clientX: 420, clientY: 290 }), () => [file], { workspace });
  }
  return { drops, press, unregister, node, reads: () => reads };
}

test('internal selection hover uses cached rects, revalidates on drop and never stages a large image', async t => {
  const calls = [];
  const { drops, press, reads } = workspace(t, async cmd => calls.push(cmd));
  press();
  pointer('pointermove', { clientX: 390, clientY: 255 });
  const initial = reads();
  for (let x = 170; x >= 63; x--) pointer('pointermove', { clientX: x, clientY: 125 });
  assert.equal(reads(), initial);
  pointer('pointerup', { clientX: 100, clientY: 113 });
  await flush();
  assert.equal(reads(), initial + 1);
  assert.equal(drops.length, 1);
  assert.equal(drops[0].target.threadId, 'thread');
  assert.deepEqual(drops[0].source.entries, [{ item_id: 'album', attachment_id: 'left' }]);
  assert.deepEqual(calls, []);
});

test('edge preparation can return to a thread or be cancelled without a late external export', async t => {
  const pending = Promise.withResolvers();
  const starts = [];
  const { drops, press, unregister } = workspace(t, async (cmd, args) => {
    if (cmd === 'prepare_drag_files') return pending.promise;
    starts.push(args.paths);
  });
  press();
  pointer('pointermove', { clientX: 898, clientY: 200 });
  pointer('pointermove', { clientX: 135, clientY: 120 });
  pending.resolve(['/left']);
  await flush();
  assert.deepEqual(starts, []);
  pointer('pointerup', { clientX: 135, clientY: 120 });
  assert.equal(drops.length, 1);
  press();
  pointer('pointermove', { clientX: 135, clientY: 120 });
  unregister();
  pointer('pointermove', { clientX: 901, clientY: 420 });
  pointer('pointerup', { clientX: 135, clientY: 120 });
  await flush();
  assert.deepEqual(starts, []);
  assert.equal(drops.length, 1);
});

test('desktop uses a short approach to stage large images while retaining the initiating press until the edge', async t => {
  const calls = [];
  const { drops, press } = workspace(t, async cmd => {
    calls.push(cmd);
    if (cmd === 'prepare_drag_files') return ['/left'];
  });
  press();
  pointer('pointermove', { clientX: 840, clientY: 210 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files']);
  pointer('pointermove', { clientX: 901, clientY: 210 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files', 'start_native_drag']);
  pointer('pointerup', { clientX: 100, clientY: 110 });
  assert.deepEqual(drops, []);
});

test('a recycled row with the same visible title uses its latest identity on release', t => {
  const { drops, press, node } = workspace(t, () => assert.fail('internal drag started native staging'));
  press();
  pointer('pointermove', { clientX: 100, clientY: 110 });
  node.dataset.threadDropId = 'new-thread';
  node.dataset.channelDropId = 'another-channel';
  pointer('pointerup', { clientX: 100, clientY: 110 });
  assert.equal(drops[0].target.threadId, 'new-thread');
  assert.equal(drops[0].target.channelId, 'another-channel');
});

test('a cancelled workspace cannot hand off to the OS after staging finishes', async t => {
  const pending = Promise.withResolvers();
  const calls = [];
  const { drops, press, unregister } = workspace(t, async cmd => {
    calls.push(cmd);
    return pending.promise;
  });
  press();
  pointer('pointermove', { clientX: 898, clientY: 200 });
  unregister();
  pending.resolve(['/left']);
  await flush();
  pointer('pointerup', { clientX: 898, clientY: 200 });
  assert.deepEqual(calls, ['prepare_drag_files']);
  assert.deepEqual(drops, []);
});

test('a transient export retry leaves an internal thread drop available until native commit', async t => {
  const retry = Promise.withResolvers();
  const calls = [];
  const { drops, press } = workspace(t, async cmd => {
    calls.push(cmd);
    if (calls.length === 1) throw new Error('Download interrupted: try again');
    return retry.promise;
  });
  press();
  pointer('pointermove', { clientX: 898, clientY: 200 });
  await flush();
  assert.deepEqual(calls, ['prepare_drag_files', 'prepare_drag_files']);
  pointer('pointermove', { clientX: 120, clientY: 113 });
  retry.resolve(['/left']);
  await flush();
  pointer('pointerup', { clientX: 120, clientY: 113 });
  assert.equal(drops[0].target.threadId, 'thread');
  assert.deepEqual(calls, ['prepare_drag_files', 'prepare_drag_files']);
});

test('renaming cancels stale preparations and invalidates only that file’s old drag path', async t => {
  const [left, right] = files.map(file => ({ ...file, item_id: 'post' }));
  const delayed = Promise.withResolvers();
  let calls = 0;
  desktop(t, async (cmd, { items }) => {
    if (++calls === 2) return delayed.promise;
    return items.map(file => '/' + calls + '/' + file.filename);
  });
  await native.prepareDragFiles([left, right]);
  const renamed = { ...left, filename: 'renamed.wav' };
  native.reconcileDragFiles('post', { attachments: [renamed, right] });
  assert.deepEqual(await native.prepareDragFiles([right]), ['/1/' + right.filename]);
  const attempt = native.prepareDragFiles([renamed]);
  const latest = { ...left, filename: 'latest.wav' };
  native.reconcileDragFiles('post', { attachments: [latest, right] });
  await assert.rejects(attempt, /changed/);
  delayed.resolve(['/2/renamed.wav']);
  assert.deepEqual(await native.prepareDragFiles([latest]), ['/3/latest.wav']);
  assert.deepEqual(await native.prepareDragFiles([left]), ['/4/' + left.filename]);
});
