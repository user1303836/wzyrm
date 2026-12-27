import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const req = createRequire(import.meta.url);
let chromium;
try {
  ({ chromium } = req('playwright'));
} catch {
  ({ chromium } = req('playwright-core'));
}

const sidebar = (page) => page.locator('[data-wzyrm-part="rail"]');
const menuItem = (page, name) => page.getByRole('menuitem', { name, exact: true });

let browser;
before(async () => {
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.CHROMIUM_PATH || undefined
  });
});
after(() => browser?.close());

async function postJSON(api, path, data) {
  const res = await api.post('/api/v1/' + path, { data });
  assert.equal(res.status(), 201, await res.text());
  return res.json();
}

async function uploadFiles(baseURL, channelSlug, body, files) {
  const form = new FormData();
  form.append('body', body);
  form.append('source_device', 'Studio Mac');
  for (const { name, content } of files) {
    form.append('files', new Blob([content ?? 'sample'], { type: 'text/plain' }), name);
  }
  const res = await fetch(`${baseURL}/api/v1/channels/${channelSlug}/items`, {
    method: 'POST',
    body: form
  });
  if (res.status !== 201) assert.fail(`upload failed (${res.status}): ${await res.text()}`);
  return res.json();
}

async function createFixture(t, { viewport = { width: 1280, height: 800 }, seed, allowConsoleErrors = false } = {}) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport,
    serviceWorkers: 'block'
  });
  const pageErrors = [];
  const consoleErrors = [];
  context.setDefaultTimeout(8000);
  context.on('weberror', (event) => pageErrors.push(event.error().message));
  context.on('console', (msg) => {
    if (msg.type() === 'error' && !msg.text().includes('Failed to load resource: the server responded with a status of 404')) {
      consoleErrors.push(msg.text());
    }
  });
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(pageErrors, []);
    if (!allowConsoleErrors) assert.deepEqual(consoleErrors, []);
  });
  await context.addInitScript((origin) => {
    if (location.origin !== origin) return;
    localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);

  const seeded = await seed?.(context.request, hub);
  const page = await context.newPage();
  await page.goto('/#channel/general');
  await sidebar(page).locator('[data-channel-drop-slug="general"]').waitFor();
  await page.locator('main textarea').waitFor();
  return { page, hub, seeded };
}

test('Issue #42: Quick Find matches canonically equivalent NFC and NFD filenames in both directions while preserving original filenames', async (t) => {
  const scripts = [
    { label: 'Japanese', stem: 'がくせい', nfc: 'がくせい-5.txt'.normalize('NFC'), nfd: 'がくせい-6.txt'.normalize('NFD') },
    { label: 'Korean', stem: '바람', nfc: '바람-1.txt'.normalize('NFC'), nfd: '바람-2.txt'.normalize('NFD') },
    { label: 'Greek', stem: 'κόσμος', nfc: 'κόσμος-1.txt'.normalize('NFC'), nfd: 'κόσμος-2.txt'.normalize('NFD') },
    { label: 'Cyrillic-Yo', stem: 'Йога', nfc: 'Йога-1.txt'.normalize('NFC'), nfd: 'Йога-2.txt'.normalize('NFD') },
    { label: 'Cyrillic-Yi', stem: 'Їжа', nfc: 'Їжа-1.txt'.normalize('NFC'), nfd: 'Їжа-2.txt'.normalize('NFD') },
    { label: 'Latin-French', stem: 'Café', nfc: 'Café-1.txt'.normalize('NFC'), nfd: 'Café-2.txt'.normalize('NFD') },
    { label: 'Latin-Vietnamese', stem: 'biển', nfc: 'biển-1.txt'.normalize('NFC'), nfd: 'biển-2.txt'.normalize('NFD') },
    { label: 'Latin-Nordic', stem: 'Ångström', nfc: 'Ångström-1.txt'.normalize('NFC'), nfd: 'Ångström-2.txt'.normalize('NFD') }
  ];

  const { page, seeded } = await createFixture(t, {
    seed: async (_api, hub) => {
      const uploaded = [];
      for (const s of scripts) {
        assert.notEqual(s.nfc, s.nfc.normalize('NFD'), `${s.label} NFC must differ from NFD`);
        assert.notEqual(s.nfd, s.nfd.normalize('NFC'), `${s.label} NFD must differ from NFC`);
        const nfcItem = await uploadFiles(hub.baseURL, 'general', '', [{ name: s.nfc }]);
        const nfdItem = await uploadFiles(hub.baseURL, 'general', '', [{ name: s.nfd }]);
        assert.equal(nfcItem.attachments[0].filename, s.nfc, `${s.label} NFC upload altered filename`);
        assert.equal(nfdItem.attachments[0].filename, s.nfd, `${s.label} NFD upload altered filename`);
        uploaded.push({ ...s, nfcItem, nfdItem });
      }
      const mixed = await uploadFiles(hub.baseURL, 'general', 'Mixed unicode batch', [
        { name: 'かくせい-9.txt'.normalize('NFC') },
        { name: 'がくせい-9.txt'.normalize('NFD') },
        { name: '바람-9.txt'.normalize('NFC') }
      ]);
      assert.equal(mixed.attachments[1].filename, 'がくせい-9.txt'.normalize('NFD'));
      assert.equal(mixed.attachments[2].filename, '바람-9.txt'.normalize('NFC'));
      return { uploaded, mixed };
    }
  });

  await sidebar(page).getByRole('button', { name: 'Quick Find', exact: true }).click();
  const input = page.locator('[data-wzyrm-part="search-input"]');
  await input.waitFor();

  const runSearch = async (query, expectedItemId, expectedFilename, expectedAttachmentId) => {
    await input.fill(query);
    await page.locator('#qf-results[aria-busy="false"]').waitFor();
    const selector = expectedAttachmentId
      ? `[data-wzyrm-part="search-result"][data-item-id="${expectedItemId}"][data-attachment-id="${expectedAttachmentId}"]`
      : `[data-wzyrm-part="search-result"][data-item-id="${expectedItemId}"]`;
    const hit = page.locator(selector).first();
    await hit.waitFor();
    const title = await hit.locator('.result-title').textContent();
    assert.equal(title, expectedFilename, `query ${JSON.stringify(query)} should preserve exact original filename`);
    const markCount = await hit.locator('.result-title mark.qf-mark').count();
    assert.ok(markCount >= 1, `query ${JSON.stringify(query)} should highlight matching title text`);
    const emptyVisible = await page.locator('.quick-find .empty').isVisible().catch(() => false);
    assert.equal(emptyVisible, false, `query ${JSON.stringify(query)} should not show empty/No matches state`);
  };

  for (const s of seeded.uploaded) {
    // NFC saved -> NFD query (full filename)
    await runSearch(s.nfc.normalize('NFD'), s.nfcItem.id, s.nfc, s.nfcItem.attachments[0].id);
    // NFD saved -> NFC query (full filename)
    await runSearch(s.nfd.normalize('NFC'), s.nfdItem.id, s.nfd, s.nfdItem.attachments[0].id);
  }

  // Stem query across both NFC & NFD items finds all 3 Japanese matches simultaneously after hub search finishes
  await input.fill('がくせい'.normalize('NFD'));
  await page.locator('#qf-results[aria-busy="false"]').waitFor();
  await page.locator('[data-wzyrm-part="search-result"]').nth(2).waitFor();
  const jpTitles = await page.locator('[data-wzyrm-part="search-result"] .result-title').allTextContents();
  assert.ok(jpTitles.includes('がくせい-5.txt'.normalize('NFC')), `expected NFC item in ${JSON.stringify(jpTitles)}`);
  assert.ok(jpTitles.includes('がくせい-6.txt'.normalize('NFD')), `expected NFD item in ${JSON.stringify(jpTitles)}`);
  assert.ok(jpTitles.includes('がくせい-9.txt'.normalize('NFD')), `expected mixed NFD attachment in ${JSON.stringify(jpTitles)}`);

  // Mixed-attachment post targets the exact right attachment in both directions
  await runSearch('がくせい-9.txt'.normalize('NFC'), seeded.mixed.id, 'がくせい-9.txt'.normalize('NFD'), seeded.mixed.attachments[1].id);
  await runSearch('바람-9.txt'.normalize('NFD'), seeded.mixed.id, '바람-9.txt'.normalize('NFC'), seeded.mixed.attachments[2].id);
});

test('Issue #43: Sidebar inline channel and category rename preserves focus, scroll, and roving arrow navigation on commit, cancel, 503 failure, and respects pointer blur', async (t) => {
  const { page, seeded } = await createFixture(t, {
    viewport: { width: 1280, height: 620 },
    allowConsoleErrors: true,
    seed: async (api) => {
      const cat = await postJSON(api, 'categories', { name: 'Projects' });
      const topChannels = [];
      for (let i = 1; i <= 14; i++) {
        const name = `chan-${String(i).padStart(2, '0')}`;
        topChannels.push(await postJSON(api, 'channels', { name }));
      }
      const catChan1 = await postJSON(api, 'channels', { name: 'proj-alpha', category_id: cat.id });
      const catChan2 = await postJSON(api, 'channels', { name: 'proj-beta', category_id: cat.id });
      return { cat, topChannels, catChan1, catChan2 };
    }
  });

  const rail = sidebar(page);
  const scroller = rail.locator('[data-workspace-rail]');
  const activeMeta = () =>
    page.evaluate(() => {
      const el = document.activeElement;
      return {
        tag: el?.tagName ?? null,
        channelId: el instanceof HTMLElement ? el.dataset.channelDropId ?? null : null,
        channelSlug: el instanceof HTMLElement ? el.dataset.channelDropSlug ?? null : null,
        categoryId: el instanceof HTMLElement ? el.dataset.categoryId ?? null : null,
        inSidebar: Boolean(el && document.querySelector('[data-wzyrm-part="rail"]')?.contains(el)),
        inComposer: Boolean(el?.closest('main textarea'))
      };
    });

  const openChannelRename = async (ch) => {
    const btn = rail.locator(`button.destination[data-channel-drop-id="${ch.id}"]`);
    await btn.scrollIntoViewIfNeeded();
    const row = btn.locator('..');
    await row.hover();
    await row.locator('button.row-menu').click();
    await menuItem(page, 'Rename Channel').click();
    const input = rail.locator('form input');
    await input.waitFor();
    await page.waitForFunction(() => document.activeElement?.tagName === 'INPUT');
    return input;
  };

  const openCategoryRename = async (cat) => {
    const btn = rail.locator(`button[data-category-id="${cat.id}"]`);
    await btn.scrollIntoViewIfNeeded();
    const block = btn.locator('..');
    await btn.hover();
    await block.locator('button.cat-menu-btn').click();
    await menuItem(page, 'Rename Category').click();
    const input = rail.locator('form input');
    await input.waitFor();
    await page.waitForFunction(() => document.activeElement?.tagName === 'INPUT');
    return input;
  };

  // Scroll down into the channel list so scrollTop > 0 before renaming
  const ch8 = seeded.topChannels[7];
  const ch9 = seeded.topChannels[8];
  const ch10 = seeded.topChannels[9];
  const ch11 = seeded.topChannels[10];
  const ch12 = seeded.topChannels[11];

  await rail.locator(`button.destination[data-channel-drop-id="${ch8.id}"]`).scrollIntoViewIfNeeded();
  const scrollBefore = await scroller.evaluate((el) => el.scrollTop);
  assert.ok(scrollBefore > 0, `expected scrolled sidebar before rename, got scrollTop=${scrollBefore}`);

  // 1. Keyboard commit (Enter) restores focus to the same channel by stable ID & ArrowDown moves to ch9
  {
    const input = await openChannelRename(ch8);
    await input.fill('Renamed Eight');
    await input.press('Enter');
    await rail.locator(`button.destination[data-channel-drop-id="${ch8.id}"]`, { hasText: 'Renamed Eight' }).waitFor();
    const afterCommit = await activeMeta();
    assert.equal(afterCommit.tag, 'BUTTON', `expected BUTTON focus after Enter commit, got ${JSON.stringify(afterCommit)}`);
    assert.equal(afterCommit.channelId, ch8.id, `expected focus on ch8 (${ch8.id}), got ${JSON.stringify(afterCommit)}`);
    const scrollAfter = await scroller.evaluate((el) => el.scrollTop);
    assert.ok(Math.abs(scrollAfter - scrollBefore) < 40, `expected scroll retained (before=${scrollBefore}, after=${scrollAfter})`);

    await page.keyboard.press('ArrowDown');
    const afterArrow = await activeMeta();
    assert.equal(afterArrow.channelId, ch9.id, `ArrowDown after Enter commit should focus ch9 (${ch9.id}), got ${JSON.stringify(afterArrow)}`);
  }

  // 2. Keyboard cancel (Escape) restores focus to ch9 & ArrowDown moves to ch10
  {
    const input = await openChannelRename(ch9);
    await input.fill('Should Discard');
    await input.press('Escape');
    await rail.locator(`button.destination[data-channel-drop-id="${ch9.id}"]`).waitFor();
    const afterCancel = await activeMeta();
    assert.equal(afterCancel.tag, 'BUTTON');
    assert.equal(afterCancel.channelId, ch9.id, `expected focus on ch9 after Escape, got ${JSON.stringify(afterCancel)}`);
    const label = await rail.locator(`button.destination[data-channel-drop-id="${ch9.id}"]`).textContent();
    assert.ok(label?.includes('chan-09'), `Escape must not rename channel, got ${label}`);

    await page.keyboard.press('ArrowDown');
    const afterArrow = await activeMeta();
    assert.equal(afterArrow.channelId, ch10.id, `ArrowDown after Escape cancel should focus ch10 (${ch10.id}), got ${JSON.stringify(afterArrow)}`);
  }

  // 3. Simulated 503 failure keeps focus on ch10 (never document.body) & ArrowDown moves to ch11
  {
    let hit503 = false;
    const handler = async (route) => {
      if (route.request().method() === 'PATCH') {
        hit503 = true;
        await route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: 'Hub unavailable' }) });
        return;
      }
      await route.continue();
    };
    await page.route(`**/api/v1/channels/${ch10.id}`, handler);
    try {
      const input = await openChannelRename(ch10);
      await input.fill('Will Fail 503');
      await input.press('Enter');
      await page.locator('[data-wzyrm-part="action-toast"]').waitFor();
      assert.equal(hit503, true, 'expected 503 route to intercept channel PATCH');
      const after503 = await activeMeta();
      assert.notEqual(after503.tag, 'BODY', `503 failure must never drop focus to BODY: ${JSON.stringify(after503)}`);
      assert.equal(after503.channelId, ch10.id, `503 failure should keep focus on ch10 (${ch10.id}), got ${JSON.stringify(after503)}`);

      await page.keyboard.press('ArrowDown');
      const afterArrow = await activeMeta();
      assert.equal(afterArrow.channelId, ch11.id, `ArrowDown after 503 failure should focus ch11 (${ch11.id}), got ${JSON.stringify(afterArrow)}`);
    } finally {
      await page.unroute(`**/api/v1/channels/${ch10.id}`, handler);
    }
  }

  // 4. Pointer-initiated blur outside sidebar respects the user's clicked target
  {
    const input = await openChannelRename(ch11);
    await input.fill('Blur Saved');
    const composer = page.locator('main textarea');
    await composer.click();
    await rail.locator(`button.destination[data-channel-drop-id="${ch11.id}"]`, { hasText: 'Blur Saved' }).waitFor();
    const afterComposerClick = await activeMeta();
    assert.equal(afterComposerClick.tag, 'TEXTAREA', `pointer click on composer must keep focus on textarea, got ${JSON.stringify(afterComposerClick)}`);
    assert.equal(afterComposerClick.inSidebar, false);

    // Non-focusable pointer target outside sidebar must not pull focus back into sidebar
    const input2 = await openChannelRename(ch12);
    await input2.fill('Blur Main');
    const headerBox = await page.locator('[data-wzyrm-part="header"]').boundingBox();
    assert.ok(headerBox, 'expected workspace header');
    await page.mouse.click(headerBox.x + headerBox.width / 2, headerBox.y + headerBox.height / 2);
    await rail.locator(`button.destination[data-channel-drop-id="${ch12.id}"]`, { hasText: 'Blur Main' }).waitFor();
    const afterBgClick = await activeMeta();
    assert.equal(afterBgClick.inSidebar, false, `pointer blur outside sidebar must not steal focus back to sidebar: ${JSON.stringify(afterBgClick)}`);
  }

  // 5. Category inline rename: Enter commit, Escape cancel, 503 failure, and pointer blur
  {
    const { cat, catChan1 } = seeded;
    const input1 = await openCategoryRename(cat);
    await input1.fill('Projects Renamed');
    await input1.press('Enter');
    await rail.locator(`button[data-category-id="${cat.id}"]`, { hasText: 'Projects Renamed' }).waitFor();
    const afterCatCommit = await activeMeta();
    assert.equal(afterCatCommit.categoryId, cat.id, `expected category button focus after Enter, got ${JSON.stringify(afterCatCommit)}`);
    await page.keyboard.press('ArrowDown');
    const afterCatArrow = await activeMeta();
    assert.equal(afterCatArrow.channelId, catChan1.id, `ArrowDown from category should reach first child channel, got ${JSON.stringify(afterCatArrow)}`);

    const input2 = await openCategoryRename(cat);
    await input2.fill('Cancelled Cat');
    await input2.press('Escape');
    await rail.locator(`button[data-category-id="${cat.id}"]`).waitFor();
    const afterCatCancel = await activeMeta();
    assert.equal(afterCatCancel.categoryId, cat.id, `expected category button focus after Escape, got ${JSON.stringify(afterCatCancel)}`);
    await page.keyboard.press('ArrowDown');
    assert.equal((await activeMeta()).channelId, catChan1.id);

    const catHandler = async (route) => {
      if (route.request().method() === 'PATCH') {
        await route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: 'Hub unavailable' }) });
        return;
      }
      await route.continue();
    };
    await page.route(`**/api/v1/categories/${cat.id}`, catHandler);
    try {
      const input3 = await openCategoryRename(cat);
      await input3.fill('Cat Fail 503');
      await input3.press('Enter');
      await page.locator('[data-wzyrm-part="action-toast"]').waitFor();
      const afterCat503 = await activeMeta();
      assert.equal(afterCat503.categoryId, cat.id, `category 503 should keep focus on category button, got ${JSON.stringify(afterCat503)}`);
      await page.keyboard.press('ArrowDown');
      assert.equal((await activeMeta()).channelId, catChan1.id);
    } finally {
      await page.unroute(`**/api/v1/categories/${cat.id}`, catHandler);
    }

    const input4 = await openCategoryRename(cat);
    await input4.fill('Cat Blur');
    await page.locator('main textarea').click();
    await rail.locator(`button[data-category-id="${cat.id}"]`, { hasText: 'Cat Blur' }).waitFor();
    assert.equal((await activeMeta()).tag, 'TEXTAREA');
  }
});
