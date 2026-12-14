// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, rm } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, daemon, home, baseURL;

before(async () => {
  const binary = resolve(process.env.WZYRM_TEST_DAEMON);
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const listen = '127.0.0.1:' + socket.address().port;
  await new Promise(done => socket.close(done));
  baseURL = 'http://' + listen;
  home = await mkdtemp(join(tmpdir(), 'wzyrm-bughunt-'));
  daemon = spawn(binary, ['--data-dir', home, '--listen', listen, '--ts-mode', 'none'], {
    env: { HOME: home, WZYRM_DATA_DIR: home, WZYRM_LAN_DISCOVERY: 'false', WZYRM_AUTO_DOWNLOAD_MEDIA: 'false' },
    stdio: 'inherit'
  });
  await once(daemon, 'spawn');
  for (let i = 0; i < 100; ++i) {
    if (daemon.exitCode !== null) throw new Error('Test hub exited');
    if (await fetch(baseURL).then(r => r.ok).catch(() => false)) break;
    await delay(50);
  }
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  if (daemon?.pid && daemon.exitCode === null) {
    const exited = once(daemon, 'exit');
    daemon.kill();
    await exited;
  }
  if (home) await rm(home, { recursive: true, force: true });
});

async function openPage(t) {
  const page = await browser.newPage({ baseURL, serviceWorkers: 'block' });
  t.after(() => page.close());
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(() => assert.deepEqual(errors, []));
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  return page;
}

test('a rejected save keeps the draft and staged file until a successful retry', async t => {
  const page = await openPage(t);
  const composer = page.locator('main textarea');
  const draft = 'Keep my unsent work';
  await composer.fill(draft);
  await page.locator('main input[type=file]').setInputFiles({
    name: 'keep.txt', mimeType: 'text/plain', buffer: Buffer.from('work')
  });
  const preview = page.getByRole('button', { name: 'Remove keep.txt' });
  await preview.waitFor();
  const path = '/api/v1/channels/general/items';
  await page.route(path, route => route.fulfill({ status: 503, json: { error: 'storage_offline' } }), { times: 1 });
  await composer.press('Enter');
  await page.getByText('storage_offline', { exact: true }).waitFor();
  assert.equal(await composer.inputValue(), draft);
  assert.equal(await preview.count(), 1);
  await composer.press('Enter');
  await page.locator('article').getByText(draft, { exact: true }).waitFor();
  assert.equal(await composer.inputValue(), '');
  assert.equal(await preview.count(), 0);
  await page.locator('article').getByText('keep.txt', { exact: true }).first().waitFor();
});

test('rejected replies preserve both the original draft and text typed while sending', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const post = await page.request.post('/api/v1/channels/general/items', { data: { body: 'Thread parent' } });
  const parent = page.locator(`article[data-item-id="${(await post.json()).id}"]`);
  await parent.hover();
  await parent.getByRole('button', { name: 'Open reply thread' }).click();
  const reply = page.getByPlaceholder('Reply in thread...');
  const { promise, resolve } = Promise.withResolvers();
  await page.route('/api/v1/channels/general/items', route => resolve(route), { times: 1 });
  await reply.fill('First draft');
  await reply.press('Enter');
  const request = await promise;
  await reply.fill('Next thought');
  await request.fulfill({ status: 503, json: { error: 'storage_offline' } });
  await page.getByText(/Failed to send reply/).waitFor();
  assert.equal(await reply.inputValue(), 'First draft\nNext thought');
});
