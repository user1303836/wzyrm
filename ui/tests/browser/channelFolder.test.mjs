// Run with Playwright, CHROMIUM_PATH and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { mkdir, mkdtemp, readFile, readdir, realpath, rename, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const button = (scope, name) => scope.getByRole('button', { name, exact: true });

test('bind a channel, upload files, import in place, purge and unlink without touching originals', async t => {
  const hub = await startHub();
  t.after(() => hub.close());
  const root = await realpath(await mkdtemp(join(tmpdir(), 'wzyrm-folder-')));
  t.after(() => rm(root, { recursive: true, force: true }));
  const folder = join(root, 'Session files');
  await mkdir(folder);
  await writeFile(join(folder, 'older.txt'), 'from disk');
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  t.after(() => browser.close());
  const page = await browser.newPage({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  const rail = page.locator('[data-wzyrm-part="rail"]');
  const row = rail.locator('[data-channel-drop-slug="general"]');
  const menu = page.getByRole('menuitem', { name: 'Local folder…' });
  const dialog = page.locator('dialog[data-wzyrm-kind="channel-folder"]');
  const input = dialog.getByLabel('Folder path on the hub computer');
  const composer = page.locator('main [data-wzyrm-part="composer"]');
  const files = async () => (await readdir(folder)).sort();
  const shot = async name => {
    if (process.env.FOLDER_SCREENSHOT_DIR) await page.screenshot({ path: join(process.env.FOLDER_SCREENSHOT_DIR, name) });
  };
  async function openFolder() {
    await row.click({ button: 'right' });
    await menu.click();
    await input.waitFor();
  }
  async function upload(caption, name) {
    const text = composer.locator('textarea');
    await text.fill(caption);
    await composer.locator('input[type="file"]').setInputFiles({
      name: 'note.txt', mimeType: 'text/plain', buffer: Buffer.from(caption)
    });
    await button(composer, 'Remove note.txt').waitFor();
    const created = page.waitForResponse(r => r.url().endsWith('/items') && r.request().method() === 'POST');
    await text.press('Enter');
    const response = await created;
    assert.equal(response.status(), 201);
    const post = await response.json();
    assert.equal(post.attachments[0].storage_mode, 'linked');
    assert.equal(post.attachments[0].filename, name);
    assert.equal(await readFile(join(folder, name), 'utf8'), caption);
    const card = page.locator(`main article[data-item-id="${post.id}"]`);
    await card.getByText(name, { exact: true }).waitFor();
    return card;
  }
  await page.goto('/');
  await composer.locator('textarea').waitFor();
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
  await rail.locator('[data-channel-drop-slug="_"]').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Copy Channel Name' }).waitFor();
  assert.equal(await menu.count(), 0);
  await page.keyboard.press('Escape');
  await row.click();
  await openFolder();
  assert.equal(await button(dialog, 'Browse…').count(), 0);
  await input.fill('relative/folder');
  await input.press('Enter');
  await dialog.getByRole('alert').waitFor();
  await input.fill(folder);
  await button(dialog, 'Bind folder').click();
  const scan = button(dialog, 'Import existing files');
  await scan.waitFor();
  assert.equal(await input.inputValue(), folder);
  assert.ok(await input.evaluate(el => el.scrollLeft + el.clientWidth >= el.scrollWidth - 2));
  await shot('linked.png');
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  await row.and(page.locator(':focus')).waitFor();

  const first = await upload('First upload', 'note.txt');
  await upload('Second upload', 'note (2).txt');
  assert.deepEqual(await files(), ['note (2).txt', 'note.txt', 'older.txt']);
  await openFolder();
  await scan.click();
  await dialog.getByText('Imported 1 file. Skipped 2.').waitFor();
  await scan.click();
  await dialog.getByText('Imported 0 files. Skipped 3.').waitFor();
  await button(dialog, 'Done').click();
  await page.locator('main article').getByText('older.txt', { exact: true }).waitFor();
  const items = await (await page.request.get('/api/v1/channels/general/items')).json();
  const imported = items.filter(i => i.attachments?.some(a => a.filename === 'older.txt'));
  assert.equal(imported.length, 1);
  assert.deepEqual(await readdir(join(hub.home, 'blobs')), []);
  await shot('feed.png');
  await button(page, 'Quick Find').click();
  await page.getByRole('combobox', { name: 'Quick Find' }).fill('older.txt');
  await page.locator(`#qf-results [role="option"][data-item-id="${imported[0].id}"]`).waitFor();
  await page.keyboard.press('Escape');
  const dragURL = await first.locator('[draggable="true"]').first().evaluate(el => {
    const dataTransfer = new DataTransfer();
    for (const name of ['dragstart', 'dragend']) el.dispatchEvent(new DragEvent(name, { bubbles: true, dataTransfer }));
    return dataTransfer.getData('DownloadURL');
  });
  assert.match(dragURL, /:note\.txt:http/);
  assert.equal(await (await page.request.get(dragURL.split(':').slice(2).join(':'))).text(), 'First upload');

  await first.getByText('First upload', { exact: true }).click({ button: 'right' });
  await page.getByRole('menuitem', { name: /^Delete entire post/ }).click();
  await first.waitFor({ state: 'detached' });
  assert.equal(await readFile(join(folder, 'note.txt'), 'utf8'), 'First upload');
  await rail.getByRole('button', { name: /Recently Deleted/ }).click();
  const trash = page.locator('[data-wzyrm-part="trash"]');
  await button(trash.locator('li'), 'Delete permanently').click();
  await button(trash.locator('footer'), 'Delete permanently').click();
  await trash.getByText('Trash is empty').waitFor();
  await page.keyboard.press('Escape');
  assert.equal(await readFile(join(folder, 'note.txt'), 'utf8'), 'First upload');

  await rename(folder, folder + '-away');
  await composer.locator('input[type="file"]').setInputFiles({
    name: 'retry.txt', mimeType: 'text/plain', buffer: Buffer.from('reconnected')
  });
  await button(composer, 'Remove retry.txt').waitFor();
  await composer.locator('textarea').press('Enter');
  const transfers = page.locator('[data-outbox-trigger]');
  await transfers.getByText('1 needs attention').click();
  const panel = page.locator('[data-outbox-popover]');
  await panel.getByText(/Reconnect the drive/).waitFor();
  assert.deepEqual(await readdir(join(hub.home, 'blobs')), []);
  await button(panel, 'Close transfers').click();
  await openFolder();
  await dialog.getByText(/Folder unavailable/).waitFor();
  await rename(folder + '-away', folder);
  await button(dialog, 'Check again').click();
  await scan.waitFor();
  await button(dialog, 'Done').click();
  await transfers.click();
  await button(panel, 'Retry').click();
  await transfers.waitFor({ state: 'detached' });
  assert.equal(await readFile(join(folder, 'retry.txt'), 'utf8'), 'reconnected');
  await openFolder();
  await button(dialog, 'Unlink folder').click();
  await button(dialog, 'Bind folder').waitFor();
  assert.equal(await input.inputValue(), '');
  await page.keyboard.press('Escape');
  assert.deepEqual(await files(), ['note (2).txt', 'note.txt', 'older.txt', 'retry.txt']);
  assert.equal(await readFile(join(folder, 'older.txt'), 'utf8'), 'from disk');

  assert.ok((await page.request.put('/api/v1/prefs', { data: { theme: 'dark' } })).ok());
  await page.addInitScript(folder => {
    localStorage.wzyrm_hub_url = location.origin;
    localStorage.wzyrm_updates_auto = 'false';
    window.__TAURI__ = { core: { invoke: async (name, args) => {
      if (name === 'get_hub_config') return { url: location.origin };
      if (name === 'pick_folder' && args.title.includes('#general')) return folder;
      return null;
    } } };
  }, folder);
  await page.reload();
  await composer.locator('textarea').waitFor();
  await row.click({ button: 'right' });
  await menu.click();
  await button(dialog, 'Browse…').click();
  const local = dialog.getByLabel('Folder on this computer');
  assert.equal(await local.inputValue(), folder);
  await button(dialog, 'Bind folder').click();
  await scan.waitFor();
  await shot('desktop-dark.png');
  await page.setViewportSize({ width: 365, height: 680 });
  assert.ok(await dialog.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
  await shot('narrow.png');
  await button(dialog, 'Unlink folder').click();
  await button(dialog, 'Bind folder').waitFor();
  assert.deepEqual(errors, []);
});
