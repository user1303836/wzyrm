// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a built wzyrmd.
// Optionally set WZYRM_TEST_UI_DIST=ui/dist to test freshly built static assets against an unembedded daemon.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { readFile } from 'node:fs/promises';
import { createServer as createHttpServer, request as httpRequest } from 'node:http';
import { createRequire } from 'node:module';
import { connect as netConnect } from 'node:net';
import { extname, join, normalize, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const require = createRequire(import.meta.url);
function loadPlaywright() {
  for (const name of ['playwright', 'playwright-core']) {
    try { return require(name); } catch {}
  }
  throw new Error('playwright or playwright-core must be available on NODE_PATH');
}

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json; charset=utf-8',
  '.woff2': 'font/woff2',
  '.ico': 'image/x-icon'
};

async function startDistProxy(distDir, targetBaseURL) {
  const root = resolve(distDir);
  const target = new URL(targetBaseURL);
  const server = createHttpServer(async (req, res) => {
    const reqUrl = req.url || '/';
    if (reqUrl.startsWith('/api/') || reqUrl.startsWith('/share-target') || reqUrl.startsWith('/health')) {
      const proxy = httpRequest({
        hostname: target.hostname,
        port: target.port,
        method: req.method,
        path: reqUrl,
        headers: { ...req.headers, host: target.host }
      }, upstream => {
        res.writeHead(upstream.statusCode || 502, upstream.headers);
        upstream.pipe(res);
      });
      proxy.on('error', () => { if (!res.headersSent) res.writeHead(502); res.end(); });
      req.pipe(proxy);
      return;
    }
    const pathname = new URL(reqUrl, 'http://localhost').pathname;
    const rel = normalize(pathname === '/' ? '/index.html' : pathname).replace(/^(\.\.(\/|\\|$))+/, '');
    const readAsset = async (p) => {
      const data = await readFile(p);
      res.writeHead(200, { 'Content-Type': MIME[extname(p)] || 'application/octet-stream' });
      res.end(data);
    };
    try {
      await readAsset(join(root, rel));
    } catch {
      try { await readAsset(join(root, 'index.html')); }
      catch { res.writeHead(404); res.end('not found'); }
    }
  });
  server.on('upgrade', (req, socket, head) => {
    const upstream = netConnect(Number(target.port), target.hostname, () => {
      let raw = `${req.method} ${req.url} HTTP/${req.httpVersion}\r\n`;
      for (let i = 0; i < req.rawHeaders.length; i += 2) {
        const k = req.rawHeaders[i];
        const v = k.toLowerCase() === 'host' ? target.host : req.rawHeaders[i + 1];
        raw += `${k}: ${v}\r\n`;
      }
      raw += '\r\n';
      upstream.write(raw);
      if (head?.length) upstream.write(head);
      upstream.pipe(socket);
      socket.pipe(upstream);
    });
    upstream.on('error', () => socket.destroy());
    socket.on('error', () => upstream.destroy());
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const addr = server.address();
  return {
    baseURL: `http://127.0.0.1:${addr.port}`,
    close: () => new Promise(done => server.close(() => done()))
  };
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

async function freshPair(t) {
  const hub = await startHub();
  const proxy = process.env.WZYRM_TEST_UI_DIST
    ? await startDistProxy(process.env.WZYRM_TEST_UI_DIST, hub.baseURL)
    : null;
  const baseURL = proxy?.baseURL ?? hub.baseURL;
  const ctxA = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  const ctxB = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  const errors = [];
  t.after(async () => {
    await ctxA.close();
    await ctxB.close();
    await proxy?.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });

  async function openClient(ctx) {
    const page = await ctx.newPage();
    page.setDefaultTimeout(8000);
    page.on('pageerror', e => errors.push(e.message));
    await page.goto('/');
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
    await page.locator('main textarea').waitFor();
    return page;
  }

  const clientA = await openClient(ctxA);
  const clientB = await openClient(ctxB);
  return { clientA, clientB, baseURL };
}

async function saveNote(page, text) {
  const box = page.locator('main textarea');
  const created = page.waitForResponse(r =>
    r.request().method() === 'POST' && /\/api\/v1\/channels\/[^/]+\/items$/.test(new URL(r.url()).pathname)
  );
  await box.fill(text);
  await box.press('Enter');
  const res = await created;
  assert.equal(res.status(), 201);
  const item = await res.json();
  await page.locator(`main article[data-item-id="${item.id}"]`).waitFor();
  return item;
}

async function deleteViaMenu(page, itemId) {
  const card = page.locator(`main article[data-item-id="${itemId}"]`);
  await card.hover();
  await card.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Delete entire post', exact: true }).click();
}

function trashButton(page) {
  return page.getByRole('button', { name: /Recently Deleted/ }).first();
}

test('#25: delayed Restore HTTP 200 after remote re-delete does not reinsert a ghost live card', { timeout: 25000 }, async t => {
  const { clientA, clientB } = await freshPair(t);
  const note = await saveNote(clientA, 'Issue 25 ghost post');
  const cardA = clientA.locator(`main article[data-item-id="${note.id}"]`);
  const cardB = clientB.locator(`main article[data-item-id="${note.id}"]`);
  await cardB.waitFor();

  // Delete the note and confirm both clients see empty feed + Recently Deleted count 1
  await deleteViaMenu(clientA, note.id);
  await cardA.waitFor({ state: 'detached' });
  await cardB.waitFor({ state: 'detached' });
  await trashButton(clientA).filter({ hasText: '1' }).waitFor();

  // Open Recently Deleted on Client A and hold the HTTP 200 response AFTER hub commits
  await trashButton(clientA).click();
  const dialogA = clientA.getByRole('dialog', { name: 'Recently Deleted' });
  const rowA = dialogA.getByRole('listitem').filter({ hasText: 'Issue 25 ghost post' });
  await rowA.waitFor();

  const restoreCommitted = Promise.withResolvers();
  const releaseRestore = Promise.withResolvers();
  await clientA.route(`**/api/v1/items/${note.id}/restore*`, async route => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    restoreCommitted.resolve();
    await releaseRestore.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await rowA.getByRole('button', { name: 'Restore', exact: true }).click();
  await restoreCommitted.promise;

  // Client B receives the restore via WS, then deletes the post again
  await cardB.waitFor();
  await deleteViaMenu(clientB, note.id);
  await cardB.waitFor({ state: 'detached' });

  // Client A observes the newer item.deleted via WS: feed is empty, Recently Deleted shows count 1
  await cardA.waitFor({ state: 'detached' });
  await rowA.waitFor();

  // Release Client A's stale delayed Restore HTTP 200
  releaseRestore.resolve();
  await dialogA.getByRole('button', { name: 'Close Recently Deleted' }).waitFor();
  await clientA.waitForFunction(() => {
    const btn = document.querySelector('[data-wzyrm-part="trash"] button[aria-label="Close Recently Deleted"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await delay(300);

  // Assert BEFORE reload: 0 live cards in feed, Trash still shows 1 entry
  assert.equal(await clientA.locator(`main article[data-item-id="${note.id}"]`).count(), 0);
  assert.equal(await clientA.locator('main article').count(), 0);
  assert.equal(await dialogA.getByRole('listitem').count(), 1);
  await dialogA.getByRole('button', { name: 'Close Recently Deleted' }).click();
  await trashButton(clientA).filter({ hasText: '1' }).waitFor();
  assert.equal(await clientA.locator('main article').count(), 0);
});

test('#26: delayed Delete HTTP 200 after remote restore keeps card live with zero stale Undo toast', { timeout: 25000 }, async t => {
  const { clientA, clientB } = await freshPair(t);
  const note = await saveNote(clientA, 'Issue 26 stale undo post');
  const cardA = clientA.locator(`main article[data-item-id="${note.id}"]`);
  const cardB = clientB.locator(`main article[data-item-id="${note.id}"]`);
  await cardB.waitFor();

  // Hold Client A's POST /api/v1/items/batch HTTP 200 AFTER hub commits
  const deleteCommitted = Promise.withResolvers();
  const releaseDelete = Promise.withResolvers();
  await clientA.route('**/api/v1/items/batch', async route => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    deleteCommitted.resolve();
    await releaseDelete.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await deleteViaMenu(clientA, note.id);
  await deleteCommitted.promise;

  // Both A and B observe deletion via WS
  await cardA.waitFor({ state: 'detached' });
  await cardB.waitFor({ state: 'detached' });
  await trashButton(clientB).filter({ hasText: '1' }).waitFor();

  // Client B opens Recently Deleted and restores the post
  await trashButton(clientB).click();
  const dialogB = clientB.getByRole('dialog', { name: 'Recently Deleted' });
  const rowB = dialogB.getByRole('listitem').filter({ hasText: 'Issue 26 stale undo post' });
  await rowB.getByRole('button', { name: 'Restore', exact: true }).click();
  await rowB.waitFor({ state: 'detached' });

  // Client A receives restore via WS: card back live, trash count 0, no toast
  await cardA.waitFor();
  await clientA.waitForFunction(async () => {
    const res = await fetch('/api/v1/trash?count_only=true');
    const data = await res.json();
    return data.total_count === 0;
  });
  await delay(200);
  assert.equal(await clientA.locator('[data-wzyrm-part="action-toast"]').count(), 0);

  // Release Client A's delayed Delete HTTP 200
  releaseDelete.resolve();
  await delay(450);

  // Assert BEFORE reload: live card STILL present, trash count 0, zero stale Deleted post / Undo toast!
  assert.equal(await cardA.count(), 1);
  assert.ok(await cardA.isVisible());
  assert.equal(await clientA.locator('[data-wzyrm-part="action-toast"]').count(), 0);
  assert.equal(await clientA.getByText('Deleted post').count(), 0);
  const trashCount = (await (await clientA.request.get('/api/v1/trash?count_only=true')).json()).total_count;
  assert.equal(trashCount, 0);
  assert.doesNotMatch((await trashButton(clientA).textContent()) || '', /\d+/);

  // Also ensure Undo shortcut does not invoke a stale delete undo
  await clientA.locator('main').click({ position: { x: 10, y: 10 } });
  await clientA.keyboard.press(process.platform === 'darwin' ? 'Meta+z' : 'Control+z');
  await delay(250);
  assert.equal(await cardA.count(), 1);
  assert.equal(await clientA.locator('[data-wzyrm-part="action-toast"]').count(), 0);
});

test('#26 batch delete: partial remote restore offers Undo only for remaining tab, full remote restore offers none', { timeout: 30000 }, async t => {
  const { clientA, clientB, baseURL } = await freshPair(t);
  const dumpRes = await clientA.request.post('/api/v1/channels/general/tab-dumps', {
    data: {
      title: 'Race Tabs',
      tabs: [
        { url: baseURL + '/tab/alpha', title: 'Alpha Tab' },
        { url: baseURL + '/tab/beta', title: 'Beta Tab' },
        { url: baseURL + '/tab/gamma', title: 'Gamma Tab' },
        { url: baseURL + '/tab/delta', title: 'Delta Tab' }
      ]
    }
  });
  assert.equal(dumpRes.status(), 201);
  const { item: dump } = await dumpRes.json();

  await clientA.locator(`main article[data-item-id="${dump.id}"]`).press('Enter');
  await clientA.locator('[data-wzyrm-part="header"] h1').filter({ hasText: 'Race Tabs' }).waitFor();

  // --- Partial restore (1 of 2 restored while batch delete HTTP 200 is delayed) ---
  await clientA.getByRole('button', { name: 'Select Alpha Tab', exact: true }).click();
  await clientA.getByRole('button', { name: 'Select Beta Tab', exact: true }).click();

  const partialCommitted = Promise.withResolvers();
  const releasePartial = Promise.withResolvers();
  await clientA.route('**/api/v1/items/batch', async route => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    partialCommitted.resolve();
    await releasePartial.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await clientA.getByRole('region', { name: 'Bulk tab actions' }).getByTitle('Delete selected tabs').click();
  await partialCommitted.promise;

  // Client B opens Recently Deleted and restores ONLY Alpha Tab
  await trashButton(clientB).filter({ hasText: '2' }).waitFor();
  await trashButton(clientB).click();
  const dialogB = clientB.getByRole('dialog', { name: 'Recently Deleted' });
  const alphaRow = dialogB.getByRole('listitem').filter({ hasText: '/tab/alpha' });
  await alphaRow.getByRole('button', { name: 'Restore', exact: true }).click();
  await alphaRow.waitFor({ state: 'detached' });

  // Wait for Client A to observe Alpha Tab restored (trash count drops to 1)
  await trashButton(clientA).filter({ hasText: '1' }).waitFor();
  releasePartial.resolve();

  // Client A should show Undo ONLY for the 1 remaining deleted tab (Beta Tab)
  const toastA = clientA.locator('[data-wzyrm-part="action-toast"]');
  await toastA.filter({ hasText: 'Deleted 1 tab' }).waitFor();
  await toastA.getByRole('button', { name: 'Undo', exact: true }).click();

  // Clicking Undo restores Beta Tab cleanly with zero "Some tabs could not be restored" error
  await clientA.getByRole('button', { name: 'Select Beta Tab', exact: true }).waitFor();
  await clientA.getByRole('button', { name: 'Select Alpha Tab', exact: true }).waitFor();
  await delay(250);
  assert.equal(await clientA.getByText(/Some tabs could not be restored/).count(), 0);
  assert.equal((await (await clientA.request.get('/api/v1/trash?count_only=true')).json()).total_count, 0);
  await dialogB.getByRole('button', { name: 'Close Recently Deleted' }).click();

  // --- Full restore (2 of 2 restored while batch delete HTTP 200 is delayed) ---
  await clientA.getByRole('button', { name: 'Select Gamma Tab', exact: true }).click();
  await clientA.getByRole('button', { name: 'Select Delta Tab', exact: true }).click();

  const fullCommitted = Promise.withResolvers();
  const releaseFull = Promise.withResolvers();
  await clientA.route('**/api/v1/items/batch', async route => {
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    fullCommitted.resolve();
    await releaseFull.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await clientA.getByRole('region', { name: 'Bulk tab actions' }).getByTitle('Delete selected tabs').click();
  await fullCommitted.promise;

  // Client B restores BOTH Gamma Tab and Delta Tab
  await trashButton(clientB).filter({ hasText: '2' }).waitFor();
  await trashButton(clientB).click();
  for (const pathPart of ['/tab/gamma', '/tab/delta']) {
    const row = dialogB.getByRole('listitem').filter({ hasText: pathPart });
    await row.getByRole('button', { name: 'Restore', exact: true }).click();
    await row.waitFor({ state: 'detached' });
  }
  await delay(250);
  releaseFull.resolve();
  await delay(400);

  // Zero stale Deleted tabs / Undo toast, and both tabs remain live
  assert.equal(await clientA.locator('[data-wzyrm-part="action-toast"]').filter({ hasText: /Deleted \d+ tab/ }).count(), 0);
  await clientA.getByRole('button', { name: 'Select Gamma Tab', exact: true }).waitFor();
  await clientA.getByRole('button', { name: 'Select Delta Tab', exact: true }).waitFor();
});

test('controls: normal delete/Undo, remote restore clearing live Undo toast, and normal Trash restore still work cleanly', { timeout: 25000 }, async t => {
  const { clientA, clientB } = await freshPair(t);
  const note = await saveNote(clientA, 'Control flow note');
  const cardA = clientA.locator(`main article[data-item-id="${note.id}"]`);
  const cardB = clientB.locator(`main article[data-item-id="${note.id}"]`);
  const toastA = clientA.locator('[data-wzyrm-part="action-toast"]');
  await cardB.waitFor();

  // 1. Normal delete -> shows Deleted post + Undo -> Undo restores it
  await deleteViaMenu(clientA, note.id);
  await cardA.waitFor({ state: 'detached' });
  await toastA.filter({ hasText: 'Deleted post' }).waitFor();
  await toastA.getByRole('button', { name: 'Undo', exact: true }).click();
  await cardA.waitFor();
  await cardB.waitFor();

  // 2. Normal delete -> Client B restores while A's Undo toast is visible -> toast clears cleanly on A
  await deleteViaMenu(clientA, note.id);
  await cardA.waitFor({ state: 'detached' });
  await toastA.filter({ hasText: 'Deleted post' }).waitFor();
  await trashButton(clientB).filter({ hasText: '1' }).waitFor();
  await trashButton(clientB).click();
  const dialogB = clientB.getByRole('dialog', { name: 'Recently Deleted' });
  const rowB = dialogB.getByRole('listitem').filter({ hasText: 'Control flow note' });
  await rowB.getByRole('button', { name: 'Restore', exact: true }).click();
  await rowB.waitFor({ state: 'detached' });
  await cardA.waitFor();
  await toastA.waitFor({ state: 'detached' });
  await dialogB.getByRole('button', { name: 'Close Recently Deleted' }).click();

  // 3. Normal delete -> restore from Recently Deleted on A -> post live, trash count 0
  await deleteViaMenu(clientA, note.id);
  await cardA.waitFor({ state: 'detached' });
  await trashButton(clientA).filter({ hasText: '1' }).waitFor();
  await trashButton(clientA).click();
  const dialogA = clientA.getByRole('dialog', { name: 'Recently Deleted' });
  const rowA = dialogA.getByRole('listitem').filter({ hasText: 'Control flow note' });
  await rowA.getByRole('button', { name: 'Restore', exact: true }).click();
  await rowA.waitFor({ state: 'detached' });
  await cardA.waitFor();
  assert.equal((await (await clientA.request.get('/api/v1/trash?count_only=true')).json()).total_count, 0);
});
