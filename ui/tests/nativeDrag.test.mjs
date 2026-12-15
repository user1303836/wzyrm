import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';

const hooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub = 'export const getEffectiveHubUrl = () => "https://hub.test", isLoopbackHub = () => false, getAuthToken = () => null, ' +
        'getStoredLibraryId = () => "library", fileLink = null, getDownloadUrl = null, resolveAssetUrl = null, recordFiles = () => {}';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const native = await import('../src/lib/native.ts');
hooks.deregister();

function desktop(t, invoke) {
  globalThis.window = { __TAURI_INTERNALS__: { invoke } };
  t.after(() => {
    native.markOutboundDragEnd();
    native.clearDragCache();
    delete globalThis.window;
  });
}

const files = ['left', 'right'].map(id => ({ id, filename: id + '.wav', content_url: '/' + id }));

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
