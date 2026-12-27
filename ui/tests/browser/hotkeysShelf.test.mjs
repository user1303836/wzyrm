// Run with Playwright (or playwright-core) on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';
import { shelfEntry } from '../../src/lib/shelf.ts';

const require = createRequire(import.meta.url);
function loadPlaywright() {
  const paths = process.env.NODE_PATH ? process.env.NODE_PATH.split(':').filter(Boolean) : [];
  for (const name of ['playwright', 'playwright-core']) {
    try { return require(paths.length ? require.resolve(name, { paths }) : name); } catch {}
    try { return require(name); } catch {}
  }
  throw new Error('playwright or playwright-core must be available on NODE_PATH');
}

const { chromium } = loadPlaywright();
let browser;

before(async () => {
  browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH || undefined,
    headless: true
  });
});

after(async () => {
  await browser?.close();
});

async function setup(t, contextsCount = 1) {
  const hub = await startHub();
  const contexts = [];
  const errors = [];
  for (let i = 0; i < contextsCount; i++) {
    const ctx = await browser.newContext({
      baseURL: hub.baseURL,
      serviceWorkers: 'block',
      viewport: { width: 1280, height: 816 }
    });
    await ctx.addInitScript(origin => {
      if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
    }, hub.baseURL);
    ctx.on('page', page => {
      page.setDefaultTimeout(8000);
      page.on('pageerror', err => errors.push(err.message));
      page.on('console', msg => {
        if (msg.type() === 'error') errors.push(msg.location().url + ' ' + msg.text());
      });
    });
    contexts.push(ctx);
  }
  t.after(async () => {
    for (const ctx of contexts) await ctx.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });

  async function openPage(ctx = contexts[0]) {
    const page = await ctx.newPage();
    await page.goto('/');
    await page.locator('main textarea').waitFor();
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
    await page.waitForFunction(() => Boolean(localStorage.wzyrm_library_id));
    return page;
  }

  async function post(path, data) {
    const res = await fetch(hub.baseURL + '/api/v1/' + path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(data)
    });
    assert.equal(res.status, 201, await res.clone().text());
    return res.json();
  }

  async function getPrefs() {
    const res = await fetch(hub.baseURL + '/api/v1/prefs');
    assert.equal(res.status, 200);
    return res.json();
  }

  return { hub, contexts, openPage, post, getPrefs };
}

function shortcutButton(page, label) {
  return page
    .locator('[data-wzyrm-kind="settings"] div.flex.items-center.justify-between')
    .filter({ has: page.getByText(label, { exact: true }) })
    .locator('button.shortcut-recorder');
}

async function openHotkeysTab(page) {
  await page.locator('main textarea').evaluate(el => el.blur());
  await page.keyboard.press('Shift+?');
  await page.locator('[data-wzyrm-kind="settings"]').waitFor();
  await shortcutButton(page, 'Quick Find (All Channels)').waitFor();
}

async function recordAction(page, label, keyPress, waitForPut = true) {
  const btn = shortcutButton(page, label);
  const putPromise = waitForPut
    ? page.waitForResponse(r => r.request().method() === 'PUT' && new URL(r.url()).pathname === '/api/v1/prefs' && r.status() === 200)
    : null;
  await btn.click();
  await page.waitForFunction(el => el.textContent?.includes('Press keys'), await btn.elementHandle());
  await page.keyboard.press(keyPress);
  if (putPromise) await putPromise;
  return btn;
}

test('#36: shifted symbol shortcuts (!, @, _) trigger before and after reload while preserving composer text entry', { timeout: 30000 }, async t => {
  const { openPage, getPrefs } = await setup(t, 1);
  const page = await openPage();

  await openHotkeysTab(page);
  await recordAction(page, 'Quick Find (All Channels)', 'Shift+Digit1');
  await recordAction(page, 'Toggle Pinned Drawer', 'Shift+Digit2');
  await recordAction(page, 'Find in Current Channel', 'Shift+Minus');

  assert.equal((await shortcutButton(page, 'Quick Find (All Channels)').textContent())?.trim(), '!');
  assert.equal((await shortcutButton(page, 'Toggle Pinned Drawer').textContent())?.trim(), '@');
  assert.equal((await shortcutButton(page, 'Find in Current Channel').textContent())?.trim(), '_');

  const savedPrefs = await getPrefs();
  assert.equal(savedPrefs.hotkeys.quick_find, '!');
  assert.equal(savedPrefs.hotkeys.toggle_pinned, '@');
  assert.equal(savedPrefs.hotkeys.channel_find, '_');

  // Close Settings
  await page.keyboard.press('Escape');
  await page.locator('[data-wzyrm-kind="settings"]').waitFor({ state: 'detached' });

  const verifyActions = async () => {
    await page.locator('main textarea').evaluate(el => el.blur());

    // Shift+1 (!) -> Quick Find
    await page.keyboard.press('Shift+Digit1');
    const qf = page.getByRole('dialog', { name: 'Quick Find' });
    await qf.waitFor();
    await page.keyboard.press('Escape');
    await qf.waitFor({ state: 'detached' });

    // Shift+2 (@) -> Toggle Pinned Drawer
    await page.keyboard.press('Shift+Digit2');
    const pinned = page.locator('[data-wzyrm-part="pinned-drawer"]');
    await pinned.waitFor();
    await page.keyboard.press('Escape');
    await pinned.waitFor({ state: 'detached' });

    // Shift+Minus (_) -> Find in Current Channel
    await page.keyboard.press('Shift+Minus');
    await qf.waitFor();
    await page.keyboard.press('Escape');
    await qf.waitFor({ state: 'detached' });
  };

  await verifyActions();

  // Typing !, @, _ inside the composer must still insert literal text without firing shortcuts.
  const composer = page.locator('main textarea');
  await composer.focus();
  await page.keyboard.press('Shift+Digit1');
  await page.keyboard.press('Shift+Digit2');
  await page.keyboard.press('Shift+Minus');
  assert.equal(await composer.inputValue(), '!@_');
  assert.equal(await page.getByRole('dialog', { name: 'Quick Find' }).count(), 0);
  assert.equal(await page.locator('[data-wzyrm-part="pinned-drawer"]').count(), 0);
  await composer.fill('');

  // Reload and verify all three shifted symbol bindings still trigger.
  await page.reload();
  await page.locator('main textarea').waitFor();
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await verifyActions();
});

test('#37: rapid Ctrl+Z after removing Shelf entries never falls through to undo an unrelated deleted post (20 iterations)', { timeout: 60000 }, async t => {
  const { hub, openPage, post } = await setup(t, 1);
  const unrelated = await post('channels/general/items', { body: 'Unrelated note that must stay deleted #37' });
  const shelfItems = [];
  for (let i = 1; i <= 8; i++) {
    shelfItems.push(await post('channels/general/items', { body: `Shelf note ${i}` }));
  }

  const page = await openPage();
  const entries = shelfItems.map(item => shelfEntry(item));
  await page.evaluate(rows => {
    const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
    const prev = JSON.parse(localStorage.getItem(key) || '{}');
    localStorage.setItem(key, JSON.stringify({ ...prev, entries: rows, collapsed: false, history: [], lastClearedShelf: [] }));
    window.dispatchEvent(new StorageEvent('storage', { key }));
  }, entries);

  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  const tiles = shelf.locator('button.tile');
  await tiles.first().waitFor();

  // Delete the unrelated note through the UI so App.svelte pushes a post-deletion Undo onto UndoStack.
  const unrelatedCard = page.locator(`main article[data-item-id="${unrelated.id}"]`);
  await unrelatedCard.waitFor();
  await unrelatedCard.hover();
  await unrelatedCard.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Delete entire post', exact: true }).click();
  await unrelatedCard.waitFor({ state: 'detached' });
  assert.equal((await fetch(`${hub.baseURL}/api/v1/items/${unrelated.id}`)).status, 404);

  // Open Browse shelf (8 items).
  await shelf.getByRole('button', { name: 'Browse shelf', exact: true }).click();
  await shelf.getByRole('button', { name: 'Shelf grid', exact: true }).waitFor();

  const waitCount = n => page.waitForFunction(
    expected => JSON.parse(localStorage['wzyrm_shelf:' + localStorage.wzyrm_library_id] || '{}').entries?.length === expected,
    n
  );

  await page.evaluate(() => {
    window.__shelfWrites = 0;
    const orig = Storage.prototype.setItem;
    Storage.prototype.setItem = function (k, v) {
      if (typeof k === 'string' && k.startsWith('wzyrm_shelf:')) window.__shelfWrites++;
      return orig.call(this, k, v);
    };
  });

  // Run 20 iterations: 10 back-to-back (0ms gap) + 10 right when persisted localStorage count hits 6.
  for (let iter = 0; iter < 20; iter++) {
    await tiles.first().focus();
    await page.keyboard.press('Shift+ArrowRight');
    assert.equal(await shelf.getByRole('checkbox', { checked: true }).count(), 2, `iter ${iter} selection count`);
    const beforeWrites = await page.evaluate(() => window.__shelfWrites);

    if (iter % 2 === 0) {
      // Back-to-back Delete + Ctrl+Z (before lock / write settles).
      await page.keyboard.press('Delete');
      await page.keyboard.press('Control+z');
    } else {
      // Press Ctrl+Z right as persisted count hits 6 (during 4ms navigator.locks hold).
      await page.keyboard.press('Delete');
      await waitCount(6);
      await page.keyboard.press('Control+z');
    }

    await page.waitForFunction(expected => window.__shelfWrites >= expected, beforeWrites + 2);
    await waitCount(8);
    assert.equal(await unrelatedCard.count(), 0, `iter ${iter}: unrelated note resurrected in UI`);
    assert.equal(
      (await fetch(`${hub.baseURL}/api/v1/items/${unrelated.id}`)).status,
      404,
      `iter ${iter}: unrelated note resurrected on hub`
    );
  }

  // Close Browse shelf, focus outside Shelf, and verify the original post-delete Undo is still intact!
  await shelf.getByRole('button', { name: 'Close shelf browser', exact: true }).click();
  await page.locator('main textarea').evaluate(el => el.blur());
  await page.evaluate(() => document.body.focus());
  await page.keyboard.press('Control+z');
  await unrelatedCard.waitFor();
  assert.equal((await fetch(`${hub.baseURL}/api/v1/items/${unrelated.id}`)).status, 200);
});

test('#38a: delayed PUT /api/v1/prefs response adopts concurrent edits from another window without overwriting them', { timeout: 30000 }, async t => {
  const { contexts, openPage, getPrefs } = await setup(t, 2);
  const pageA = await openPage(contexts[0]);
  const pageB = await openPage(contexts[1]);

  await openHotkeysTab(pageA);
  await openHotkeysTab(pageB);

  // Delay A's first PUT /api/v1/prefs HTTP response AFTER forwarding it to the hub.
  const holdResponse = Promise.withResolvers();
  const committedOnHub = Promise.withResolvers();
  let intercepted = false;
  await pageA.route('**/api/v1/prefs', async route => {
    if (!intercepted && route.request().method() === 'PUT') {
      intercepted = true;
      const response = await route.fetch();
      committedOnHub.resolve();
      await holdResponse.promise;
      await route.fulfill({ response });
      return;
    }
    await route.continue();
  });

  // A edits Quick Find -> Shift+D (response delayed after hub commits).
  await recordAction(pageA, 'Quick Find (All Channels)', 'Shift+KeyD', false);
  await committedOnHub.promise;

  // B receives Shift+D over WS, then edits Find in Current Channel -> Shift+L and saves.
  await pageB.waitForFunction(
    el => /D$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageB, 'Quick Find (All Channels)').elementHandle()
  );
  await recordAction(pageB, 'Find in Current Channel', 'Shift+KeyL', true);

  // Wait until A adopts B's Shift+L (or right after releasing A's delayed PUT response).
  holdResponse.resolve();
  await pageA.waitForFunction(
    el => /L$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageA, 'Find in Current Channel').elementHandle()
  );
  assert.match((await shortcutButton(pageA, 'Quick Find (All Channels)').textContent())?.trim() || '', /D$/);

  // A edits unrelated Toggle Sidebar -> Shift+H.
  await recordAction(pageA, 'Toggle Sidebar', 'Shift+KeyH', true);

  // All three bindings must be preserved on A, B, and Hub.
  await pageB.waitForFunction(
    el => /H$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageB, 'Toggle Sidebar').elementHandle()
  );
  for (const page of [pageA, pageB]) {
    assert.match((await shortcutButton(page, 'Quick Find (All Channels)').textContent())?.trim() || '', /D$/);
    assert.match((await shortcutButton(page, 'Find in Current Channel').textContent())?.trim() || '', /L$/);
    assert.match((await shortcutButton(page, 'Toggle Sidebar').textContent())?.trim() || '', /H$/);
  }
  const prefs = await getPrefs();
  assert.equal(prefs.hotkeys.quick_find, 'Shift+D');
  assert.equal(prefs.hotkeys.channel_find, 'Shift+L');
  assert.equal(prefs.hotkeys.toggle_sidebar, 'Shift+H');
});

test('#38b: delayed outbound PUT /api/v1/prefs request reconciles and repairs clobbered remote bindings on hub', { timeout: 30000 }, async t => {
  const { contexts, openPage, getPrefs } = await setup(t, 2);
  const pageA = await openPage(contexts[0]);
  const pageB = await openPage(contexts[1]);

  await openHotkeysTab(pageA);
  await openHotkeysTab(pageB);

  // Hold A's first outbound PUT /api/v1/prefs BEFORE it reaches the hub.
  const holdOutbound = Promise.withResolvers();
  const capturedOutbound = Promise.withResolvers();
  let intercepted = false;
  await pageA.route('**/api/v1/prefs', async route => {
    if (!intercepted && route.request().method() === 'PUT') {
      intercepted = true;
      capturedOutbound.resolve();
      await holdOutbound.promise;
      await route.continue();
      return;
    }
    await route.continue();
  });

  // A edits Quick Find -> Shift+D; outbound PUT is held before reaching hub.
  await recordAction(pageA, 'Quick Find (All Channels)', 'Shift+KeyD', false);
  await capturedOutbound.promise;

  // B edits Find in Current Channel -> Shift+L and commits on hub FIRST.
  await recordAction(pageB, 'Find in Current Channel', 'Shift+KeyL', true);

  // A adopts B's Shift+L live via WS while preserving A's still-pending Shift+D.
  await pageA.waitForFunction(
    el => /L$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageA, 'Find in Current Channel').elementHandle()
  );
  assert.match((await shortcutButton(pageA, 'Quick Find (All Channels)').textContent())?.trim() || '', /D$/);

  // Release A's delayed outbound PUT; A detects hub clobber and replays merged bindings.
  holdOutbound.resolve();
  await pageB.waitForFunction(
    el => /D$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageB, 'Quick Find (All Channels)').elementHandle()
  );
  // Wait for hub to converge with both Shift+D and Shift+L.
  const deadline = Date.now() + 8000;
  let midPrefs;
  while (Date.now() < deadline) {
    midPrefs = await getPrefs();
    if (midPrefs.hotkeys?.quick_find === 'Shift+D' && midPrefs.hotkeys?.channel_find === 'Shift+L') break;
    await new Promise(r => setTimeout(r, 50));
  }
  assert.equal(midPrefs.hotkeys.quick_find, 'Shift+D');
  assert.equal(midPrefs.hotkeys.channel_find, 'Shift+L');

  // A edits unrelated Toggle Sidebar -> Shift+H; all three bindings survive on A, B, and hub.
  await recordAction(pageA, 'Toggle Sidebar', 'Shift+KeyH', true);
  await pageB.waitForFunction(
    el => /H$/.test(el.textContent?.trim() || ''),
    await shortcutButton(pageB, 'Toggle Sidebar').elementHandle()
  );
  for (const page of [pageA, pageB]) {
    assert.match((await shortcutButton(page, 'Quick Find (All Channels)').textContent())?.trim() || '', /D$/);
    assert.match((await shortcutButton(page, 'Find in Current Channel').textContent())?.trim() || '', /L$/);
    assert.match((await shortcutButton(page, 'Toggle Sidebar').textContent())?.trim() || '', /H$/);
  }
  const finalPrefs = await getPrefs();
  assert.equal(finalPrefs.hotkeys.quick_find, 'Shift+D');
  assert.equal(finalPrefs.hotkeys.channel_find, 'Shift+L');
  assert.equal(finalPrefs.hotkeys.toggle_sidebar, 'Shift+H');
});
