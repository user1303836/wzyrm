import assert from 'node:assert/strict';
import { test } from 'node:test';

test('Snap discards a screenshot if the visible page changes before or during capture', async t => {
  const tab = { id: 1, windowId: 3, active: true, url: 'https://example.test/photo' };
  const event = { addListener() {} };
  let listener, current, next, captures = 0, decoded = 0;
  globalThis.chrome = {
    action: { setBadgeBackgroundColor() {}, setBadgeText() {} },
    contextMenus: { onClicked: event },
    runtime: { onInstalled: event, onMessage: { addListener(fn) { listener = fn; } } },
    storage: { onChanged: event },
    tabs: {
      onActivated: event, onUpdated: event, onRemoved: event,
      get: async () => current,
      captureVisibleTab: async () => {
        captures++;
        current = next;
        return 'data:image/png;base64,AA==';
      }
    }
  };
  globalThis.createImageBitmap = async () => { decoded++; throw new Error('reached crop'); };
  t.after(() => {
    delete globalThis.chrome;
    delete globalThis.createImageBitmap;
  });
  await import('../background.js');
  async function capture(before, after) {
    current = before;
    next = after;
    return new Promise(resolve => listener({ type: 'wzyrm:snap-capture', pageUrl: tab.url }, { tab }, resolve));
  }
  assert.equal((await capture({ ...tab, active: false }, tab)).ok, false);
  assert.equal(captures, 0);
  assert.equal((await capture(tab, { ...tab, active: false })).ok, false);
  assert.equal((await capture(tab, { ...tab, url: 'https://other.test/' })).ok, false);
  assert.equal(decoded, 0);
  assert.equal((await capture(tab, tab)).error, 'reached crop');
  assert.equal(decoded, 1);
});
