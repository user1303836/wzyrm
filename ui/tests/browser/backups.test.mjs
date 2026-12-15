// Run via WZYRM_TEST_BACKUP_BROWSER=1 go test ./internal/api -run TestGuidedBackupBrowser.
import assert from 'node:assert/strict';
import { mkdir, readFile, realpath, rename } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import test from 'node:test';

const { WZYRM_TEST_SOURCE: source, WZYRM_TEST_TARGET: target, WZYRM_TEST_ROOT: root, WZYRM_BACKUP_SHOTS: shots } = process.env;

const button = (page, name) => page.getByRole('button', { name, exact: true });

async function open(browser, baseURL) {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', viewport: { width: 1152, height: 840 } });
  await context.route('**/*', route => new URL(route.request().url()).origin === baseURL ? route.continue() : route.abort());
  const page = await context.newPage();
  page.setDefaultTimeout(5500);
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  return page;
}

async function snapshot(page, name) {
  if (!shots) return;
  const settings = page.locator('[data-wzyrm-part="modal"]');
  const { host } = await (await page.request.get('/api/v1/backups/status')).json();
  await settings.evaluate((el, { host, root, canonical }) => {
    const nodes = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    while (nodes.nextNode()) {
      const text = nodes.currentNode;
      text.data = text.data.replaceAll(host, 'Studio hub').replaceAll(canonical, '/Volumes').replaceAll(root, '/Volumes');
    }
  }, { host, root, canonical: await realpath(root) });
  await settings.screenshot({ path: join(shots, name + '.png'), animations: 'disabled' });
}

async function testDrag(page) {
  const card = page.locator('main article').filter({ hasText: 'Recovery session' });
  const download = await card.locator('[draggable="true"]').first().evaluate(el => {
    const dataTransfer = new DataTransfer();
    for (const name of ['dragstart', 'dragend']) {
      el.dispatchEvent(new DragEvent(name, { dataTransfer, bubbles: true }));
    }
    return dataTransfer.getData('DownloadURL');
  });
  assert.match(download, /:studio-take\.bin:http/);
  const url = download.slice(download.indexOf('http'));
  const file = await page.request.get(url);
  assert.equal(await file.text(), 'test-original-audio');
  const partial = await page.request.get(url, { headers: { Range: 'bytes=5-12' } });
  assert.equal(partial.status(), 206);
  assert.equal(await partial.text(), 'original');
}

async function useDisconnectedHub(page) {
  await button(page, 'Close settings').click();
  const body = 'savedafterdisconnect';
  await page.locator('main textarea').fill(body);
  await page.locator('main textarea').press('Enter');
  await page.locator('main article').filter({ hasText: body }).waitFor();
  await testDrag(page);
  const pair = async (path, data) => {
    const result = await page.request.post('/api/v1/pairing' + path, { data });
    assert.ok(result.ok(), 'pairing failed while disconnected');
    return result.json();
  };
  const { pair_token, id } = await pair('', {});
  await pair('/request', { pair_token, device_name: 'Test phone', device_kind: 'web' });
  await pair('/' + id + '/approve', {});
  const { session_token } = await pair('/claim', { id, pair_token });
  assert.ok(session_token);
  const search = await page.request.get('/api/v1/search?q=' + body, { headers: { Authorization: 'Bearer ' + session_token } });
  assert.equal(search.status(), 200);
  assert.ok((await search.text()).includes(body));
}

test('from the first reminder to a working file on a clean computer', { skip: !root, timeout: 65000 }, async t => {
  const { chromium } = createRequire(import.meta.url)('playwright');
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  t.after(() => browser.close());
  const errors = [];
  browser.on('context', context => context.on('weberror', e => errors.push(e.error().name)));
  const page = await open(browser, source);
  const folder = join(root, 'Safe copy');
  await mkdir(folder);
  await testDrag(page);
  assert.equal(await button(page, 'Set up backups').count(), 0);
  await page.locator('main textarea').fill('Cinnamon recovery test');
  await page.locator('main textarea').press('Enter');
  await button(page, 'Set up backups').waitFor();
  await button(page, 'Maybe later').click();
  await page.reload();
  await page.locator('main textarea').waitFor();
  assert.equal(await button(page, 'Set up backups').count(), 0);
  await button(page, 'Settings').click();
  await button(page, 'Backups').click();
  await page.getByText('Sign-in isn’t set up on this hub').first().waitFor();
  assert.equal(await page.getByText('Sign-in isn’t set up on this hub').count(), 3);
  await snapshot(page, 'backup-destinations');
  await page.getByRole('button', { name: /Choose a folder/ }).click();
  await page.getByLabel(/Folder on/).fill(folder);
  await page.getByLabel('A cloud service syncs this folder').check();
  await button(page, 'Review backup').click();
  await page.getByText(/100 items/).first().waitFor();
  await button(page, 'Continue').click();
  assert.ok(await button(page, 'Start first backup').isDisabled());
  const downloading = page.waitForEvent('download');
  await button(page, 'Download key file').click();
  const key = await readFile(await (await downloading).path());
  assert.ok(key.toString().startsWith('WZYRM-'));
  await page.getByLabel(/I saved this recovery key/).check();
  await button(page, 'Start first backup').click();
  const panel = page.locator('.backups');
  await panel.getByText(/Saved to synced folder · Cloud upload unconfirmed/).waitFor();
  await snapshot(page, 'backup-success');
  await page.getByLabel('Backup schedule').selectOption({ label: 'Every 12 hours' });
  await button(panel, 'Pause').click();
  await button(panel, 'Resume').waitFor();
  await button(panel, 'Resume').click();
  await button(panel, 'Pause').waitFor();
  await button(panel, 'Verify now').click();
  await page.getByText(/Last checked/).waitFor();
  await button(panel, 'View backups').click();
  await button(panel, 'Restore this backup').click();
  await page.getByLabel('Recovery key', { exact: true }).fill(key.toString().trim());
  await button(panel, 'Unlock backup').click();
  await button(panel, 'Verify and restore').waitFor();
  assert.ok(await button(panel, 'Verify and restore').isDisabled());
  await page.getByLabel(/Replace the current library/).check();
  assert.ok(await button(panel, 'Verify and restore').isEnabled());
  await button(page, 'Close settings').click();
  const retrieved = join(root, 'Retrieved');
  await rename(folder, retrieved);
  await button(page, 'Settings').click();
  await button(page, 'Backups').click();
  await button(panel, 'Back up now').click();
  await panel.getByText(/Backup failed/).waitFor();
  await panel.getByText(/Saved to synced folder · Cloud upload unconfirmed/).waitFor();
  await snapshot(page, 'backup-failure');
  await button(panel, 'Disconnect').click();
  await button(panel, 'Disconnect').click();
  await panel.getByText('Choose a backup destination').waitFor();
  await useDisconnectedHub(page);
  await page.context().close();

  const replacement = await open(browser, target);
  await button(replacement, 'Restore from backup').click();
  await replacement.getByRole('button', { name: /Choose a folder/ }).click();
  await replacement.getByLabel(/Folder on/).fill(retrieved);
  await button(replacement, 'Find backups').click();
  await replacement.getByLabel('Recovery key', { exact: true }).fill('wrong-key');
  await button(replacement, 'Unlock backup').click();
  await replacement.getByRole('alert').filter({ hasText: /check the recovery key/i }).waitFor();
  await replacement.locator('.backups input[type=file]').setInputFiles({ name: 'wzyrm-recovery-key.txt', buffer: key, mimeType: 'text/plain' });
  await button(replacement, 'Unlock backup').click();
  await button(replacement, 'Verify and restore').waitFor();
  await snapshot(replacement, 'backup-restore');
  await button(replacement, 'Verify and restore').click();
  await replacement.locator('main article').filter({ hasText: 'Cinnamon recovery test' }).waitFor();
  await testDrag(replacement);
  await button(replacement, 'Quick Find').click();
  await replacement.getByRole('combobox', { name: 'Quick Find' }).fill('Cinnamon');
  await replacement.locator('#qf-results').getByText(/Cinnamon/).first().waitFor();
  assert.deepEqual(errors, []);
});

test('upgrade leaves an older unencrypted folder readable and unchanged', { skip: !root, timeout: 30000 }, async t => {
  const { chromium } = createRequire(import.meta.url)('playwright');
  const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  t.after(() => browser.close());
  const page = await open(browser, process.env.WZYRM_TEST_LEGACY);
  const old = join(root, 'Older copy', 'wzyrm-backup');
  const manifest = join(old, 'manifest.json');
  const snapshotFile = join(old, 'snapshots', 'wzyrm-20251201-123456.db');
  const before = await readFile(manifest);
  const previous = await readFile(snapshotFile);
  await button(page, 'Settings').click();
  await button(page, 'Backups').click();
  await page.getByText(/Automatic backups are paused/).waitFor();
  await snapshot(page, 'backup-legacy');
  await button(page, 'Upgrade to encrypted backups').click();
  await page.getByText('Review your backup').waitFor();
  await button(page, 'Upgrade to encrypted backups').click();
  await page.getByLabel(/I saved this recovery key/).check();
  await button(page, 'Start first backup').click();
  await page.locator('.backups').getByText(/Saved to backup folder/).waitFor();
  await button(page, 'View older backups').click();
  await page.getByText(/This older backup is unencrypted/).waitFor();
  await page.getByLabel(/Replace the current library/).check();
  await button(page, 'Verify and restore').click();
  await page.locator('.backups').waitFor({ state: 'hidden' });
  await testDrag(page);
  assert.ok(before.equals(await readFile(manifest)));
  assert.ok(previous.equals(await readFile(snapshotFile)));
});

async function connect(page, { auth, label, id }) {
  await page.context().route(auth, async route => {
    const request = new URL(route.request().url());
    const callback = new URL(request.searchParams.get('redirect_uri'));
    assert.equal(callback.origin, new URL(page.url()).origin);
    assert.equal(callback.pathname, '/api/v1/backups/oauth/' + id + '/callback');
    assert.equal(request.searchParams.get('code_challenge_method'), 'S256');
    callback.searchParams.set('state', request.searchParams.get('state'));
    callback.searchParams.set('code', 'browser-test');
    await route.fulfill({ status: 302, headers: { location: callback.href } });
  });
  const popup = page.waitForEvent('popup');
  await button(page, label + ' Sign in').click();
  const tab = await popup;
  await tab.getByText(/Connected. Return to wzyrm/).waitFor();
  await tab.close();
}

for (const provider of [
  { id: 'gdrive', label: 'Google Drive', auth: 'https://accounts.google.com/o/oauth2/v2/auth**' },
  { id: 'dropbox', label: 'Dropbox', auth: 'https://www.dropbox.com/oauth2/authorize**' },
  { id: 'onedrive', label: 'OneDrive', auth: 'https://login.microsoftonline.com/common/oauth2/v2.0/authorize**' }
]) {
  const prefix = 'WZYRM_TEST_' + provider.id.toUpperCase();
  test(provider.label + ' authorization, cloud verification and recovery on a second hub', { skip: !root, timeout: 40000 }, async t => {
    const { chromium } = createRequire(import.meta.url)('playwright');
    const browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
    t.after(() => browser.close());
    const page = await open(browser, process.env[prefix + '_SOURCE']);
    await button(page, 'Settings').click();
    await button(page, 'Backups').click();
    await connect(page, provider);
    await page.getByText('studio@example.test').waitFor();
    await button(page, 'Continue').click();
    const key = await page.locator('.backups code').innerText();
    await page.getByLabel(/I saved this recovery key/).check();
    await button(page, 'Start first backup').click();
    await page.getByText(/Last verified cloud backup/).waitFor();
    await snapshot(page, provider.id === 'dropbox' ? 'backup-cloud' : 'backup-cloud-' + provider.id);
    const state = await (await page.request.get('/api/v1/backups/status')).text();
    assert.ok(![key, 'browser-access', 'browser-refresh', 'browser-test'].some(v => state.includes(v)));
    await button(page, 'Disconnect').click();
    await button(page, 'Disconnect').click();
    await page.getByText('Choose a backup destination').waitFor();
    await useDisconnectedHub(page);
    await page.context().close();

    const replacement = await open(browser, process.env[prefix + '_TARGET']);
    await replacement.setViewportSize({ width: 390, height: 844 });
    await button(replacement, 'Restore from backup').click();
    await connect(replacement, provider);
    await replacement.getByLabel('Recovery key', { exact: true }).fill(key);
    await button(replacement, 'Unlock backup').click();
    await button(replacement, 'Verify and restore').waitFor();
    const tab = button(replacement, 'Backups');
    assert.equal(await tab.getAttribute('aria-current'), 'page');
    assert.ok(await tab.evaluate(el => {
      const parent = el.parentElement.getBoundingClientRect();
      const box = el.getBoundingClientRect();
      return box.left >= parent.left && box.right <= parent.right + 1;
    }));
    assert.ok(await replacement.locator('.backups').evaluate(el => el.scrollWidth <= el.clientWidth));
    if (provider.id === 'dropbox') await snapshot(replacement, 'backup-restore-narrow');
    await button(replacement, 'Verify and restore').click();
    await replacement.setViewportSize({ width: 1152, height: 840 });
    await testDrag(replacement);
  });
}
