import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';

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
