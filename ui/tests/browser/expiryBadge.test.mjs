// Run with Playwright (or playwright-core) on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const require = createRequire(import.meta.url);
let chromium;
try { ({ chromium } = require('playwright')); } catch { ({ chromium } = require('playwright-core')); }

let hub, browser;

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function createScratchpadNote(body) {
  const data = new FormData();
  data.set('body', body);
  data.set('source_device', 'test-client');
  const res = await fetch(`${hub.baseURL}/api/v1/channels/_/items`, { method: 'POST', body: data });
  assert.ok(res.ok, `POST scratchpad item failed: ${res.status}`);
  return res.json();
}

async function patchItem(id, patch) {
  const res = await fetch(`${hub.baseURL}/api/v1/items/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
  if (!res.ok) assert.fail(`PATCH item ${id} failed: ${res.status} ${await res.text()}`);
  return res.json();
}

async function deleteItem(id) {
  const res = await fetch(`${hub.baseURL}/api/v1/items/${encodeURIComponent(id)}`, { method: 'DELETE' });
  assert.ok(res.ok, `DELETE item ${id} failed: ${res.status}`);
}

async function listScratchpadItems() {
  const res = await fetch(`${hub.baseURL}/api/v1/channels/_/items`);
  assert.ok(res.ok, `GET scratchpad items failed: ${res.status}`);
  return res.json();
}

async function openScratchpad(t, { clockTime, initScript } = {}) {
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport: { width: 1280, height: 820 },
    serviceWorkers: 'block'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.setDefaultTimeout(8000);
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  if (initScript) await page.addInitScript(initScript);
  if (clockTime !== undefined) await page.clock.install({ time: clockTime });
  await page.goto('/#channel/_');
  await page.locator('main textarea').waitFor();
  return page;
}

const normalizeText = (text) => (text ?? '').replace(/\s+/g, ' ').trim();

test('Issue #59: ExpiryBadge flips promptly at deadline, shows honest due-for-removal state past deadline, omits pinned control, and Keep saves item', async (t) => {
  const pinnedControl = await createScratchpadNote('Pinned scratchpad control #59');
  await patchItem(pinnedControl.id, { pinned: true });

  const alreadyPast = await createScratchpadNote('Already expired 222s ago #59');
  await patchItem(alreadyPast.id, { expires_at: new Date(Date.now() - 222_000).toISOString() });

  const soonNote = await createScratchpadNote('Expires in four seconds #59');
  await patchItem(soonNote.id, { expires_at: new Date(Date.now() + 4_000).toISOString() });

  const page = await openScratchpad(t);

  const pinnedCard = page.locator(`article[data-item-id="${pinnedControl.id}"]`);
  const pastCard = page.locator(`article[data-item-id="${alreadyPast.id}"]`);
  const soonCard = page.locator(`article[data-item-id="${soonNote.id}"]`);

  await pinnedCard.waitFor();
  await pastCard.waitFor();
  await soonCard.waitFor();

  // Pinned control note never shows an ExpiryBadge.
  assert.equal(await pinnedCard.locator('[data-expiry-badge]').count(), 0);
  assert.ok(!normalizeText(await pinnedCard.textContent()).includes('Expires in'));

  // Already-past (-222s) item immediately renders honest due-for-removal state, never "Expires in 1m".
  const pastBadge = pastCard.locator('[data-expiry-badge]');
  assert.equal(await pastBadge.getAttribute('data-expiry-state'), 'due');
  const pastTime = pastBadge.locator('time');
  assert.equal(normalizeText(await pastTime.textContent()), 'Due for removal');
  const pastTitle = await pastTime.getAttribute('title');
  assert.match(pastTitle ?? '', /^Expired .+ — awaiting removal$/);
  assert.ok(!normalizeText(await pastCard.textContent()).includes('Expires in 1m'));

  // Near-deadline (+4s) item starts in imminent "<1m" state with upcoming hover title,
  // then flips promptly when the deadline passes without waiting up to 60s.
  const soonBadge = soonCard.locator('[data-expiry-badge]');
  const soonTime = soonBadge.locator('time');
  const initialState = await soonBadge.getAttribute('data-expiry-state');
  if (initialState !== 'due') {
    assert.equal(initialState, 'imminent');
    assert.equal(normalizeText(await soonTime.textContent()), 'Expires in <1m');
    assert.match((await soonTime.getAttribute('title')) ?? '', /^Expires /);
  }

  await page.waitForFunction((id) => {
    const badge = document.querySelector(`article[data-item-id="${id}"] [data-expiry-badge]`);
    return badge?.getAttribute('data-expiry-state') === 'due';
  }, soonNote.id, { timeout: 7_000 });

  assert.equal(normalizeText(await soonTime.textContent()), 'Due for removal');
  assert.match((await soonTime.getAttribute('title')) ?? '', /^Expired .+ — awaiting removal$/);
  assert.ok(!normalizeText(await soonCard.textContent()).includes('Expires in 1m'));

  // Clicking Keep on a still-present due-for-removal item clears expiry cleanly.
  await pastBadge.getByRole('button', { name: 'Keep' }).click();
  await pastBadge.waitFor({ state: 'hidden' });
  await pastCard.waitFor({ state: 'visible' });

  const items = await listScratchpadItems();
  const kept = items.find((it) => it.id === alreadyPast.id);
  assert.ok(kept, 'kept item must remain on hub');
  assert.equal(kept.expires_at ?? null, null);
});

test('Issue #59: ExpiryBadge transitions 1m -> <1m -> Due for removal across fake clock and visibilitychange/focus resume', async (t) => {
  const startMs = Date.now();
  const note = await createScratchpadNote('Clock transition note #59');
  await patchItem(note.id, { expires_at: new Date(startMs + 65_000).toISOString() });

  const page = await openScratchpad(t, { clockTime: startMs });
  const card = page.locator(`article[data-item-id="${note.id}"]`);
  const badge = card.locator('[data-expiry-badge]');
  const timeEl = badge.locator('time');

  await card.waitFor();
  assert.equal(await badge.getAttribute('data-expiry-state'), 'upcoming');
  assert.equal(normalizeText(await timeEl.textContent()), 'Expires in 1m');
  assert.match((await timeEl.getAttribute('title')) ?? '', /^Expires /);

  // 6 seconds later (59s remaining): flips immediately from 1m to <1m.
  await page.clock.fastForward('00:00:06');
  await page.waitForFunction((id) => {
    const el = document.querySelector(`article[data-item-id="${id}"] [data-expiry-badge]`);
    return el?.getAttribute('data-expiry-state') === 'imminent';
  }, note.id);
  assert.equal(normalizeText(await timeEl.textContent()), 'Expires in <1m');

  // Simulate OS sleep jumping 222 seconds past deadline, followed by tab visibility resume.
  await page.clock.setSystemTime(startMs + 65_000 + 222_000);
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));

  await page.waitForFunction((id) => {
    const el = document.querySelector(`article[data-item-id="${id}"] [data-expiry-badge]`);
    return el?.getAttribute('data-expiry-state') === 'due';
  }, note.id);
  assert.equal(normalizeText(await timeEl.textContent()), 'Due for removal');
  assert.match((await timeEl.getAttribute('title')) ?? '', /^Expired .+ — awaiting removal$/);
  assert.ok(!normalizeText(await card.textContent()).includes('Expires in 1m'));
});

test('Issue #59: clicking Keep after the hub sweep already removed an item reconciles 404 cleanly', async (t) => {
  const sweptNote = await createScratchpadNote('Swept before Keep click #59');
  await patchItem(sweptNote.id, { expires_at: new Date(Date.now() - 180_000).toISOString() });

  // Drop item.deleted WS frames so we can reproduce clicking Keep right before the client hears about the sweep.
  const page = await openScratchpad(t, {
    initScript: () => {
      const NativeWS = window.WebSocket;
      window.WebSocket = class extends NativeWS {
        addEventListener(type, listener, options) {
          if (type !== 'message') return super.addEventListener(type, listener, options);
          return super.addEventListener(type, (ev) => {
            try {
              if (JSON.parse(ev.data)?.type === 'item.deleted') return;
            } catch {}
            if (typeof listener === 'function') listener.call(this, ev);
            else listener?.handleEvent?.(ev);
          }, options);
        }
        set onmessage(fn) {
          super.onmessage = fn ? (ev) => {
            try {
              if (JSON.parse(ev.data)?.type === 'item.deleted') return;
            } catch {}
            return fn.call(this, ev);
          } : null;
        }
      };
    }
  });

  const card = page.locator(`article[data-item-id="${sweptNote.id}"]`);
  const badge = card.locator('[data-expiry-badge]');
  await card.waitFor();
  assert.equal(await badge.getAttribute('data-expiry-state'), 'due');

  // Remove the item on the real hub (simulating SweepExpired soft-deleting it).
  await deleteItem(sweptNote.id);

  // Clicking Keep hits the real hub -> 404 -> card disappears cleanly without a stuck/broken state.
  const patchResPromise = page.waitForResponse(
    (res) => res.url().includes(`/api/v1/items/${sweptNote.id}`) && res.request().method() === 'PATCH'
  );
  await badge.getByRole('button', { name: 'Keep' }).click();
  const patchRes = await patchResPromise;
  assert.equal(patchRes.status(), 404);

  await card.waitFor({ state: 'hidden' });
  await page.getByText('This post already expired. Check Recently Deleted.').waitFor();
});
