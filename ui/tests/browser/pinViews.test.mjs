// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, hub;

async function postItem(body, file) {
  const data = new FormData();
  if (body) data.set('body', body);
  if (file) data.append('files', new Blob([file.content], { type: 'text/plain' }), file.name);
  const res = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.ok(res.ok);
  return res.json();
}

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  // Mixed notes and files with distinct Saved-asc, Saved-desc, and Name-asc orderings:
  // Name asc:  a-middle.txt, m-oldest.txt, z-newest.txt
  // Oldest:    m-oldest.txt, a-middle.txt, z-newest.txt
  // Newest:    z-newest.txt, a-middle.txt, m-oldest.txt
  await postItem('Opening mixed note #pincheck');
  await delay(25);
  await postItem('Oldest file note #pincheck', { name: 'm-oldest.txt', content: 'oldest' });
  await delay(25);
  await postItem('Middle mixed note #pincheck');
  await delay(25);
  await postItem('Middle file note #pincheck', { name: 'a-middle.txt', content: 'middle' });
  await delay(25);
  await postItem('Newest file note #pincheck', { name: 'z-newest.txt', content: 'newest' });
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function openDesktop(t) {
  const page = await browser.newPage({
    baseURL: hub.baseURL,
    viewport: { width: 1280, height: 800 },
    serviceWorkers: 'block'
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  page.setDefaultTimeout(6000);
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  return page;
}

test('Quick Find Pin view shows Semantic layout, lets users switch away and back, and reopens Semantic', async t => {
  const page = await openDesktop(t);
  await page.locator('[data-wzyrm-part="header"] [data-view-mode="semantic"]').click();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();

  await page.keyboard.press('ControlOrMeta+k');
  const qf = page.locator('[data-wzyrm-part="quick-find"]');
  await qf.waitFor();
  await qf.getByRole('button', { name: 'Pin view', exact: true }).click();

  const layout = qf.getByLabel('View layout');
  assert.equal(await layout.inputValue(), 'semantic');
  assert.equal(await layout.evaluate(el => el.selectedOptions[0]?.textContent?.trim()), 'Semantic');

  await layout.selectOption('grid');
  assert.equal(await layout.inputValue(), 'grid');
  await layout.selectOption('semantic');
  assert.equal(await layout.inputValue(), 'semantic');

  await qf.getByLabel('View name').fill('Semantic General');
  await qf.getByRole('button', { name: 'Pin View', exact: true }).click();
  await qf.getByLabel('View name').waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');
  await qf.waitFor({ state: 'hidden' });

  const views = await (await fetch(hub.baseURL + '/api/v1/views')).json();
  const pinned = views.find(v => v.name === 'Semantic General');
  assert.ok(pinned, JSON.stringify(views));
  assert.equal(pinned.view_state?.view_mode, 'semantic');

  await page.locator('[data-wzyrm-part="header"] [data-view-mode="stream"]').click();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor({ state: 'hidden' });

  await page.getByRole('button', { name: 'Semantic General', exact: true }).click();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();

  await page.reload();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
});

test('Quick Find Pin view honors selected Oldest and Newest sort for List views over previous column sort', async t => {
  const page = await openDesktop(t);
  const table = page.getByRole('grid', { name: 'Files' });
  const filenames = () => table.locator('[data-file-row] .filename').allTextContents();

  // 1. Pin ListOld from #general (mixed notes & files) with View layout = List, Sort = Oldest.
  await page.keyboard.press('ControlOrMeta+k');
  const qf = page.locator('[data-wzyrm-part="quick-find"]');
  await qf.waitFor();
  await qf.getByRole('button', { name: 'Pin view', exact: true }).click();
  await qf.getByLabel('View layout').selectOption('list');
  await qf.getByLabel('Sort view').selectOption('oldest');
  await qf.getByLabel('View name').fill('ListOld');
  await qf.getByRole('button', { name: 'Pin View', exact: true }).click();
  await qf.getByLabel('View name').waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'ListOld', exact: true }).click();
  await table.locator('th[aria-sort="ascending"]').getByText('Saved').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['m-oldest.txt', 'a-middle.txt', 'z-newest.txt']);

  await page.reload();
  await table.locator('th[aria-sort="ascending"]').getByText('Saved').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['m-oldest.txt', 'a-middle.txt', 'z-newest.txt']);

  // 2. Sort Files by Name ascending, then pin ListNewest choosing Newest -> overrides Name sort.
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files', exact: true }).click();
  await table.locator('[data-file-row]').nth(2).waitFor();
  await table.getByRole('button', { name: 'Name', exact: true }).click();
  await table.locator('th[aria-sort="ascending"]').getByText('Name').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['a-middle.txt', 'm-oldest.txt', 'z-newest.txt']);

  await page.keyboard.press('ControlOrMeta+k');
  await qf.waitFor();
  await qf.getByRole('button', { name: 'Pin view', exact: true }).click();
  assert.equal(await qf.getByLabel('View layout').inputValue(), 'list');
  await qf.getByLabel('Sort view').selectOption('newest');
  await qf.getByLabel('View name').fill('ListNewest');
  await qf.getByRole('button', { name: 'Pin View', exact: true }).click();
  await qf.getByLabel('View name').waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'ListNewest', exact: true }).click();
  await table.locator('th[aria-sort="descending"]').getByText('Saved').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['z-newest.txt', 'a-middle.txt', 'm-oldest.txt']);

  await page.reload();
  await table.locator('th[aria-sort="descending"]').getByText('Saved').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['z-newest.txt', 'a-middle.txt', 'm-oldest.txt']);

  // 3. With localStorage still holding Name asc from Files, pinning a Stream channel as List + Newest uses Newest, not Name.
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.locator('main textarea').waitFor();
  await page.keyboard.press('ControlOrMeta+k');
  await qf.waitFor();
  await qf.getByRole('button', { name: 'Pin view', exact: true }).click();
  await qf.getByLabel('View layout').selectOption('list');
  assert.equal(await qf.getByLabel('Sort view').inputValue(), 'newest');
  await qf.getByLabel('View name').fill('GeneralListNewest');
  await qf.getByRole('button', { name: 'Pin View', exact: true }).click();
  await qf.getByLabel('View name').waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'GeneralListNewest', exact: true }).click();
  await table.locator('th[aria-sort="descending"]').getByText('Saved').waitFor();
  await table.locator('[data-file-row]').nth(2).waitFor();
  assert.deepEqual(await filenames(), ['z-newest.txt', 'a-middle.txt', 'm-oldest.txt']);
});
