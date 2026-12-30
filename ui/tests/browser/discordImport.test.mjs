import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { closePage, startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

for (const delayed of ['poll', 'resume']) {
  test('Discord import keeps the terminal status after a stale ' + delayed + ' response', { timeout: 20000 }, async t => {
    const hub = await startHub();
    const page = await browser.newPage({ baseURL: hub.baseURL, serviceWorkers: 'block' });
    const errors = [];
    page.on('pageerror', err => errors.push(err.message));
    page.setDefaultTimeout(5000);
    const release = Promise.withResolvers();
    const action = Promise.withResolvers();
    t.after(async () => {
      release.resolve();
      action.resolve();
      try { await closePage(page); } finally { await hub.close(); }
      assert.deepEqual(errors, []);
    });
    const path = '/api/v1/imports/batches';
    const batch = {
      id: 'studio', provider: 'discord', mode: 'archive_json', label: 'Studio', status: 'paused',
      stats: { imported_items: 3 }, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:01:00Z'
    };
    const completed = { ...batch, status: 'completed', updated_at: '2026-12-01T00:02:00.000000002Z' };
    const stalePoll = delayed === 'poll';
    const operation = stalePoll ? 'cancel' : 'resume';
    const detail = path + '/' + batch.id;
    await page.route(path, route => route.fulfill({ json: [batch] }));
    await page.route(detail, async route => {
      await (stalePoll ? release : action).promise;
      await route.fulfill({ json: stalePoll ? batch : completed });
    });
    await page.route(detail + '/' + operation, async route => {
      action.resolve();
      if (!stalePoll) await release.promise;
      await route.fulfill({ json: stalePoll ? { ...completed, status: 'cancelled' } :
        { ...batch, status: 'running', updated_at: '2026-12-01T00:02:00.000000001Z' } });
    });
    await page.goto('/');
    await page.getByTitle('Discord import: Studio').click();
    const modal = page.locator('[data-wzyrm-kind="discord-import"]');
    await modal.getByRole('button', { name: stalePoll ? 'Cancel' : 'Resume', exact: true }).click();
    const heading = modal.getByRole('heading', { name: stalePoll ? 'Import cancelled' : 'Import complete', exact: true });
    await heading.waitFor();
    const finished = page.waitForEvent('requestfinished', req => new URL(req.url()).pathname === (stalePoll ? detail : detail + '/resume'));
    release.resolve();
    await finished;
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    assert.ok(await heading.isVisible(), await modal.locator('h3').first().textContent());
  });
}
