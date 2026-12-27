// Run with Playwright (or playwright-core) available to Node and WZYRM_TEST_DAEMON pointing at wzyrmd.
// Optionally set WZYRM_UI_DIST to test a fresh ui/dist build without modifying internal/webui/dist.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { readFileSync } from 'node:fs';
import { readFile, stat } from 'node:fs/promises';
import http from 'node:http';
import { createRequire } from 'node:module';
import { extname, join, resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { startHub } from './hub.mjs';

const require = createRequire(import.meta.url);
const { chromium } = (() => {
  try { return require('playwright'); } catch { return require('playwright-core'); }
})();

const PNG_BYTES = readFileSync(new URL('../../public/favicon-32.png', import.meta.url));
const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2'
};

let browser, hub, uiProxy, appURL;

async function startDistProxy(distDir, apiBaseURL) {
  const root = resolve(distDir);
  const target = new URL(apiBaseURL);
  const server = http.createServer(async (req, res) => {
    const reqUrl = new URL(req.url || '/', 'http://127.0.0.1');
    if (reqUrl.pathname.startsWith('/api/') || reqUrl.pathname.startsWith('/share-target')) {
      const upstream = http.request({
        hostname: target.hostname,
        port: target.port,
        path: req.url,
        method: req.method,
        headers: { ...req.headers, host: target.host }
      }, (upRes) => {
        res.writeHead(upRes.statusCode || 502, upRes.headers);
        res.flushHeaders();
        upRes.pipe(res);
      });
      upstream.on('error', () => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
      req.pipe(upstream);
      return;
    }
    const cleanPath = reqUrl.pathname === '/' ? '/index.html' : reqUrl.pathname;
    const candidate = resolve(root, '.' + cleanPath);
    const inRoot = candidate.startsWith(root);
    let filePath = inRoot ? candidate : join(root, 'index.html');
    const exists = await stat(filePath).then(s => s.isFile()).catch(() => false);
    if (!exists) filePath = join(root, 'index.html');
    const body = await readFile(filePath);
    res.writeHead(200, { 'Content-Type': MIME[extname(filePath)] || 'application/octet-stream' });
    res.end(body);
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const { port } = server.address();
  return {
    baseURL: `http://127.0.0.1:${port}`,
    close: () => new Promise(done => server.close(done))
  };
}

async function postItem(channelSlug, body, opts = {}) {
  const data = new FormData();
  if (body) data.set('body', body);
  if (opts.threadId) data.set('thread_id', opts.threadId);
  if (opts.file) data.append('files', new Blob([opts.file.content], { type: opts.file.type || 'text/plain' }), opts.file.name);
  const headers = opts.device ? { 'X-Device-Name': opts.device } : undefined;
  const res = await fetch(`${hub.baseURL}/api/v1/channels/${encodeURIComponent(channelSlug)}/items`, {
    method: 'POST', body: data, headers
  });
  assert.ok(res.ok, `postItem failed: ${res.status}`);
  return res.json();
}

async function createChannel(name) {
  const res = await fetch(`${hub.baseURL}/api/v1/channels`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
  assert.ok(res.ok, `createChannel failed: ${res.status}`);
  return res.json();
}

async function createThread(channelSlug, title) {
  const res = await fetch(`${hub.baseURL}/api/v1/channels/${encodeURIComponent(channelSlug)}/threads`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ title })
  });
  assert.ok(res.ok, `createThread failed: ${res.status}`);
  return res.json();
}

function backdateItem(itemId, isoTimestamp) {
  const db = new DatabaseSync(join(hub.home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const stmt = db.prepare('UPDATE items SET created_at = ?, updated_at = ? WHERE id = ?');
    const info = stmt.run(isoTimestamp, isoTimestamp, itemId);
    assert.equal(info.changes, 1);
  } finally {
    db.close();
  }
}

before(async () => {
  hub = await startHub();
  if (process.env.WZYRM_UI_DIST) {
    uiProxy = await startDistProxy(process.env.WZYRM_UI_DIST, hub.baseURL);
    appURL = uiProxy.baseURL;
  } else {
    appURL = hub.baseURL;
  }
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  await uiProxy?.close();
  await hub?.close();
});

async function openDesktop(t, opts = {}) {
  const context = await browser.newContext({
    baseURL: appURL,
    viewport: { width: 1280, height: 800 },
    serviceWorkers: 'block'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, [], `Unexpected pageerrors: ${JSON.stringify(errors)}`);
  });
  page.setDefaultTimeout(8000);
  if (opts.clockTime) {
    await page.clock.install({ time: opts.clockTime });
  }
  await page.goto(opts.hash ? `/${opts.hash}` : '/');
  await page.locator('[data-wzyrm-part="header"]').waitFor();
  return { page, errors };
}

test('Issue #15: filtered named threads and From devices do not offer a silently-widened Save view button', async t => {
  const ch = await createChannel('ScopeCheck');
  const thread = await createThread(ch.slug, 'Ideas');
  await postItem(ch.slug, 'Parent channel note for #15');
  await postItem(ch.slug, 'Thread idea note for #15', { threadId: thread.id });
  await postItem(ch.slug, 'Remote phone note for #15', { device: 'Pixel Phone' });

  const { page } = await openDesktop(t, { hash: `#channel/${ch.slug}/thread/${thread.id}` });
  const header = page.locator('[data-wzyrm-part="header"]');
  const filterStrip = page.locator('[data-wzyrm-part="active-filters"]');

  // Case A: Named thread + Filter -> Note must NOT offer Save view in Filter menu or active-filter strip.
  await page.getByText('Thread idea note for #15').waitFor();
  await header.getByRole('button', { name: 'Filter', exact: true }).click();
  assert.equal(await page.getByRole('menuitem', { name: 'Save view', exact: true }).count(), 0);
  await page.getByRole('menuitemradio', { name: 'Note', exact: true }).click();
  await filterStrip.waitFor();
  await filterStrip.getByText('Notes').waitFor();
  assert.equal(await filterStrip.getByRole('button', { name: 'Save view', exact: true }).count(), 0);
  assert.equal(await filterStrip.getByRole('button', { name: 'Clear', exact: true }).count(), 1);
  // Quick Find Pin view is also hidden when empty in a named thread.
  await page.keyboard.press('ControlOrMeta+k');
  const qf = page.locator('[data-wzyrm-part="quick-find"]');
  await qf.waitFor();
  assert.equal(await qf.getByRole('button', { name: 'Pin view', exact: true }).count(), 0);
  await page.keyboard.press('Escape');
  await qf.waitFor({ state: 'hidden' });

  // Case B: From devices + Filter -> Note must NOT offer Save view in Filter menu or active-filter strip.
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'From devices', exact: true }).click();
  await page.getByText('Remote phone note for #15').waitFor();
  await header.getByRole('button', { name: 'Filter', exact: true }).click();
  assert.equal(await page.getByRole('menuitem', { name: 'Save view', exact: true }).count(), 0);
  await page.getByRole('menuitemradio', { name: 'Note', exact: true }).click();
  await filterStrip.waitFor();
  await filterStrip.getByText('Notes').waitFor();
  assert.equal(await filterStrip.getByRole('button', { name: 'Save view', exact: true }).count(), 0);
  assert.equal(await filterStrip.getByRole('button', { name: 'Clear', exact: true }).count(), 1);

  // Sanity check: top-level channel + Filter -> Note DOES offer Save view.
  await page.locator(`[data-channel-drop-slug="${ch.slug}"]`).click();
  await page.getByText('Parent channel note for #15').waitFor();
  await header.getByRole('button', { name: 'Filter', exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'Note', exact: true }).click();
  await filterStrip.getByRole('button', { name: 'Save view', exact: true }).waitFor();
});

test('Issue #16: clearing Today on Day 2 and clearing Notes in saved filter-strip views removes them cleanly', async t => {
  const ch = await createChannel('DateViewCheck');
  const now = new Date();
  const day2Noon = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 12, 0, 0);
  const day1Noon = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1, 12, 0, 0);

  // Create Day 1 note (backdated to yesterday local noon), plus a Day 2 note and a Day 2 file (non-note).
  const day1Note = await postItem(ch.slug, 'Day 1 milestone note');
  backdateItem(day1Note.id, day1Noon.toISOString());
  await postItem(ch.slug, 'Day 2 milestone note');
  await postItem(ch.slug, 'Day 2 file post', { file: { name: 'spec.bin', content: 'binary-ish', type: 'application/octet-stream' } });

  // Part A: Save Today view on Day 1 -> open on Day 2 -> verify only Day 2 shows -> Clear Today -> both Day 1 & Day 2 show!
  {
    const { page } = await openDesktop(t, { clockTime: day1Noon, hash: `#channel/${ch.slug}` });
    await page.getByText('Day 1 milestone note').waitFor();

    await page.locator('[data-utility="date"]').click();
    const popover = page.locator('[data-date-filter-popover]');
    await popover.waitFor();
    await popover.getByRole('button', { name: 'Today', exact: true }).click();

    await page.getByText('Day 1 milestone note').waitFor();
    assert.equal(await page.getByText('Day 2 milestone note').count(), 0);

    const filterStrip = page.locator('[data-wzyrm-part="active-filters"]');
    await filterStrip.getByRole('button', { name: 'Save view', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Save view' });
    assert.equal(await dialog.getByLabel('Query').inputValue(), `in:#${ch.slug}`);
    await dialog.getByLabel('Name').fill('Daily Check');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await dialog.waitFor({ state: 'hidden' });
  }

  const viewsAfterToday = await (await fetch(`${hub.baseURL}/api/v1/views`)).json();
  const dailyView = viewsAfterToday.find(v => v.name === 'Daily Check');
  assert.ok(dailyView, JSON.stringify(viewsAfterToday));
  assert.equal(dailyView.query, `in:#${ch.slug}`);
  assert.equal(dailyView.view_state?.date_filter?.preset, 'today');

  // Open on Day 2: Today resolves to Day 2, and clearing Today reveals Day 1 + Day 2 notes!
  {
    const { page } = await openDesktop(t, { clockTime: day2Noon });
    await page.getByRole('button', { name: 'Daily Check', exact: true }).click();
    await page.getByText('Day 2 milestone note').waitFor();
    assert.equal(await page.getByText('Day 1 milestone note').count(), 0);

    await page.locator('[data-date-filter-clear]').click();
    await page.getByText('Day 1 milestone note').waitFor();
    await page.getByText('Day 2 milestone note').waitFor();
  }

  // Part B: Save Notes view -> reopen -> verify no duplicate type:note -> Clear Notes -> non-note file post appears!
  {
    const { page } = await openDesktop(t, { hash: `#channel/${ch.slug}` });
    await page.getByText('Day 2 file post').waitFor();
    await page.locator('[data-wzyrm-part="header"]').getByRole('button', { name: 'Filter', exact: true }).click();
    await page.getByRole('menuitemradio', { name: 'Note', exact: true }).click();
    await page.getByText('Day 2 milestone note').waitFor();
    assert.equal(await page.getByText('Day 2 file post').count(), 0);

    const filterStrip = page.locator('[data-wzyrm-part="active-filters"]');
    await filterStrip.getByRole('button', { name: 'Save view', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Save view' });
    assert.equal(await dialog.getByLabel('Query').inputValue(), `in:#${ch.slug}`);
    await dialog.getByLabel('Name').fill('Notes Only View');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await dialog.waitFor({ state: 'hidden' });

    const views = await (await fetch(`${hub.baseURL}/api/v1/views`)).json();
    const notesView = views.find(v => v.name === 'Notes Only View');
    assert.ok(notesView);
    assert.equal(notesView.query, `in:#${ch.slug}`);
    assert.equal(notesView.view_state?.type_filter, 'note');

    const searchQueries = [];
    page.on('request', req => {
      if (req.url().includes('/api/v1/search')) {
        searchQueries.push(new URL(req.url()).searchParams.get('q'));
      }
    });

    await page.getByRole('button', { name: 'Notes Only View', exact: true }).click();
    await page.getByText('Day 2 milestone note').waitFor();
    assert.equal(await page.getByText('Day 2 file post').count(), 0);
    assert.ok(searchQueries.some(q => q === `in:#${ch.slug} type:note`), JSON.stringify(searchQueries));
    assert.ok(!searchQueries.some(q => q?.includes('type:note type:note')), JSON.stringify(searchQueries));

    await filterStrip.getByRole('button', { name: 'Clear type filter', exact: true }).click();
    await page.getByText('Day 2 file post').waitFor();
    await page.getByText('Day 2 milestone note').waitFor();
  }
});

test('Issue #19: 6 concurrent .txt files on 503 produce zero pageerrors and retry when hub recovers', async t => {
  const ch = await createChannel('IconErrors');
  for (let i = 1; i <= 6; i++) {
    await postItem(ch.slug, `Text file ${i}`, { file: { name: `note-${i}.txt`, content: `hello ${i}` } });
  }
  const chAbort = await createChannel('IconAborts');
  for (let i = 1; i <= 6; i++) {
    await postItem(chAbort.slug, `Log file ${i}`, { file: { name: `trace-${i}.log`, content: `log ${i}` } });
  }

  const { page, errors } = await openDesktop(t);
  let txtRequests = 0;
  let serveIcon = false;
  await page.route('**/api/v1/ext-icons/txt', async route => {
    txtRequests++;
    if (!serveIcon) {
      await route.fulfill({ status: 503, body: 'temporarily unavailable' });
      return;
    }
    await route.fulfill({ status: 200, contentType: 'image/png', body: PNG_BYTES });
  });

  await page.locator(`[data-channel-drop-slug="${ch.slug}"]`).click();
  await page.locator('[data-file-type-icon="txt"]').nth(5).waitFor();
  // Let all microtasks / rejected promises flush.
  await page.waitForTimeout(150);
  assert.equal(txtRequests, 1, 'Expected concurrent .txt lookups to deduplicate to a single hub request');
  assert.deepEqual(errors, [], 'Expected zero unhandled rejections / pageerrors on 503');
  assert.equal(await page.locator('[data-file-type-icon="txt"] img').count(), 0);

  // Now hub recovers: navigating away and back retries the uncached transient failure and renders the PNG icon!
  serveIcon = true;
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.locator('main textarea').waitFor();
  await page.locator(`[data-channel-drop-slug="${ch.slug}"]`).click();
  await page.locator('[data-file-type-icon="txt"] img').nth(5).waitFor();
  assert.equal(txtRequests, 2, 'Expected a retry request after transient 503 cleared');
  assert.deepEqual(errors, []);

  // Also verify concurrent network abort on 6 .log files produces zero pageerrors and retries on recovery.
  let logRequests = 0;
  let serveLogIcon = false;
  await page.route('**/api/v1/ext-icons/log', async route => {
    logRequests++;
    if (!serveLogIcon) {
      await route.abort('failed');
      return;
    }
    await route.fulfill({ status: 200, contentType: 'image/png', body: PNG_BYTES });
  });
  await page.locator(`[data-channel-drop-slug="${chAbort.slug}"]`).click();
  await page.locator('[data-file-type-icon="log"]').nth(5).waitFor();
  await page.waitForTimeout(150);
  assert.equal(logRequests, 1, 'Expected concurrent .log lookups to deduplicate to one request');
  assert.deepEqual(errors, [], 'Expected zero unhandled rejections / pageerrors on network abort');

  serveLogIcon = true;
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.locator('main textarea').waitFor();
  await page.locator(`[data-channel-drop-slug="${chAbort.slug}"]`).click();
  await page.locator('[data-file-type-icon="log"] img').nth(5).waitFor();
  assert.equal(logRequests, 2, 'Expected a retry request after transient abort cleared');
  assert.deepEqual(errors, []);
});

test('Issue #24: keyboard Restore and Delete permanently in Recently Deleted keep focus inside dialog', async t => {
  const ch = await createChannel('TrashFocus');
  const created = [];
  for (const body of ['Trash Row Alpha', 'Trash Row Beta', 'Trash Row Gamma']) {
    const item = await postItem(ch.slug, body);
    created.push(item);
    const del = await fetch(`${hub.baseURL}/api/v1/items/${item.id}`, { method: 'DELETE' });
    assert.ok(del.ok);
  }

  const { page } = await openDesktop(t, { hash: `#channel/${ch.slug}` });

  // Keyboard-open Recently Deleted.
  const trashBtn = page.getByRole('button', { name: /Recently Deleted/ }).first();
  await trashBtn.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Recently Deleted' });
  await dialog.waitFor();
  await dialog.getByRole('listitem').nth(2).waitFor();

  const rowOrder = async () => dialog.locator('li strong').allTextContents();
  const initialOrder = await rowOrder();
  assert.equal(initialOrder.length, 3);

  async function tabToRestoreFor(title) {
    const targetBtn = dialog.getByRole('listitem').filter({ hasText: title }).getByRole('button', { name: 'Restore', exact: true });
    for (let step = 0; step < 25; step++) {
      const focused = await targetBtn.evaluate(el => el === document.activeElement);
      if (focused) return;
      await page.keyboard.press('Tab');
    }
    throw new Error(`Could not Tab to Restore button for ${title}`);
  }

  async function activeFocusInfo() {
    return dialog.evaluate(el => {
      const active = document.activeElement;
      return {
        inDialog: el.contains(active),
        tag: active?.tagName ?? null,
        isBody: active === document.body,
        text: active?.textContent?.trim() ?? '',
        ariaLabel: active?.getAttribute?.('aria-label') ?? null,
        rowTitle: active?.closest?.('li')?.querySelector?.('strong')?.textContent?.trim() ?? null
      };
    });
  }

  // 1. Restore middle row via Enter -> immediately focuses next (now last) row's Restore button (before any Tab).
  await tabToRestoreFor(initialOrder[1]);
  await page.keyboard.press('Enter');
  await dialog.getByRole('listitem').filter({ hasText: initialOrder[1] }).waitFor({ state: 'detached' });
  await dialog.locator('button.close:not(:disabled)').waitFor();
  await page.waitForTimeout(20);
  const afterMiddle = await activeFocusInfo();
  assert.equal(afterMiddle.inDialog, true, JSON.stringify(afterMiddle));
  assert.equal(afterMiddle.isBody, false);
  assert.equal(afterMiddle.text, 'Restore');
  assert.equal(afterMiddle.rowTitle, initialOrder[2]);

  // 2. Restore last row via Enter (already focused!) -> immediately focuses previous (remaining first) row's Restore button.
  await page.keyboard.press('Enter');
  await dialog.getByRole('listitem').filter({ hasText: initialOrder[2] }).waitFor({ state: 'detached' });
  await dialog.locator('button.close:not(:disabled)').waitFor();
  await page.waitForTimeout(20);
  const afterLast = await activeFocusInfo();
  assert.equal(afterLast.inDialog, true, JSON.stringify(afterLast));
  assert.equal(afterLast.isBody, false);
  assert.equal(afterLast.text, 'Restore');
  assert.equal(afterLast.rowTitle, initialOrder[0]);

  // 3. Restore final remaining row via Enter -> list becomes empty -> immediately focuses Close Recently Deleted.
  await page.keyboard.press('Enter');
  await dialog.getByText('Trash is empty').waitFor();
  await dialog.locator('button.close:not(:disabled)').waitFor();
  await page.waitForTimeout(20);
  const afterEmpty = await activeFocusInfo();
  assert.equal(afterEmpty.inDialog, true, JSON.stringify(afterEmpty));
  assert.equal(afterEmpty.isBody, false);
  assert.equal(afterEmpty.ariaLabel, 'Close Recently Deleted');

  // Pressing Enter closes the dialog cleanly.
  await page.keyboard.press('Enter');
  await dialog.waitFor({ state: 'hidden' });

  // 4. Also verify keyboard permanent deletion (single row purge & Empty Trash) keeps focus inside dialog.
  for (const item of created.slice(0, 2)) {
    const del = await fetch(`${hub.baseURL}/api/v1/items/${item.id}`, { method: 'DELETE' });
    assert.ok(del.ok);
  }
  await trashBtn.focus();
  await page.keyboard.press('Enter');
  await dialog.getByRole('listitem').nth(1).waitFor();
  const purgeOrder = await rowOrder();
  const deleteBtn = dialog.getByRole('listitem').filter({ hasText: purgeOrder[0] }).getByRole('button', { name: 'Delete permanently', exact: true });
  await deleteBtn.focus();
  await page.keyboard.press('Enter');
  const confirmPurge = dialog.locator('footer').getByRole('button', { name: 'Delete permanently', exact: true });
  await confirmPurge.waitFor();
  await confirmPurge.focus();
  await page.keyboard.press('Enter');
  await dialog.getByRole('listitem').filter({ hasText: purgeOrder[0] }).waitFor({ state: 'detached' });
  await dialog.locator('button.close:not(:disabled)').waitFor();
  await page.waitForTimeout(20);
  const afterPurge = await activeFocusInfo();
  assert.equal(afterPurge.inDialog, true, JSON.stringify(afterPurge));
  assert.equal(afterPurge.text, 'Restore');
  assert.equal(afterPurge.rowTitle, purgeOrder[1]);

  // Empty Trash -> focuses Close Recently Deleted.
  const emptyTrash = dialog.getByRole('button', { name: 'Empty Trash', exact: true });
  await emptyTrash.focus();
  await page.keyboard.press('Enter');
  const confirmEmpty = dialog.locator('footer').getByRole('button', { name: 'Delete permanently', exact: true });
  await confirmEmpty.waitFor();
  await confirmEmpty.focus();
  await page.keyboard.press('Enter');
  await dialog.getByText('Trash is empty').waitFor();
  await dialog.locator('button.close:not(:disabled)').waitFor();
  await page.waitForTimeout(20);
  const afterEmptyTrash = await activeFocusInfo();
  assert.equal(afterEmptyTrash.inDialog, true, JSON.stringify(afterEmptyTrash));
  assert.equal(afterEmptyTrash.ariaLabel, 'Close Recently Deleted');
});
