import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, hub;

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const response = await fetch(hub.baseURL + '/api/v1/channels/general/items', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ body: 'Reader fixture' })
  });
  assert.ok(response.ok);
  const item = await response.json();
  const db = new DatabaseSync(join(hub.home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout=5000');
    db.prepare(`INSERT INTO link_embeds
      (id, item_id, url, domain, title, article_markdown, status, media_hydrated, created_at)
      VALUES ('reader', ?, 'https://example.test/takes', 'example.test', 'Recording notes', ?, 'ready', 1, ?)`)
      .run(item.id, 'First take, **keep the balance**.\n\nSecond take, **keep the balance**.', item.created_at);
  } finally {
    db.close();
  }
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function selectQuote(t) {
  const page = await browser.newPage({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  page.setDefaultTimeout(6000);
  await page.goto('/');
  await page.locator('[data-link-embed="reader"]').getByRole('button', { name: 'Read', exact: true }).click();
  const selected = await page.locator('[data-wzyrm-part="reader"] p strong').last().evaluate(el => {
    getSelection().selectAllChildren(el);
    return getSelection().toString();
  });
  assert.equal(selected, 'keep the balance');
  await page.getByRole('button', { name: 'Save Highlight' }).waitFor();
  return page;
}

test('Reader reopens the selected occurrence when several paragraphs repeat the same words', async t => {
  const page = await selectQuote(t);
  await page.getByRole('button', { name: 'Save Highlight' }).click();
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await page.getByRole('button', { name: /From Recording notes/ }).click();
  await page.waitForFunction(() => CSS.highlights.has('reader-quote'));
  const paragraph = await page.evaluate(() => [...CSS.highlights.get('reader-quote')][0].startContainer.parentElement.closest('p').innerText);
  assert.equal(paragraph, 'Second take, keep the balance.');
});

test('Reader quote actions are reachable by Tab without losing the selection', async t => {
  const page = await selectQuote(t);
  const active = () => page.evaluate(() => document.activeElement.innerText.trim());
  for (let i = 0; i < 8 && await active() !== 'Copy Quote'; i++) await page.keyboard.press('Tab');
  assert.equal(await active(), 'Copy Quote');
  await page.keyboard.press('Tab');
  assert.equal(await active(), 'Save Highlight');
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'Show', exact: true }).waitFor();
});
