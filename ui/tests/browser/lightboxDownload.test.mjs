// Run with Playwright on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtemp, readFile, rename, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;

before(async () => {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
});

async function openFresh(t, opts = {}) {
  const hub = await startHub();
  const context = await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  if (opts.initScript) await context.addInitScript(opts.initScript);
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  await page.goto('/');
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await page.locator('main textarea').waitFor();
  return { page, hub };
}

test('retrying an offline linked PDF refreshes its status and keeps the document range limit', async t => {
  const { page, hub } = await openFresh(t);
  const path = await mkdtemp(join(tmpdir(), 'wzyrm-pdf-'));
  t.after(() => rm(path, { recursive: true, force: true }));
  const bound = await page.request.put('/api/v1/channels/general/local-folder', { data: { path } });
  assert.ok(bound.ok(), await bound.text());
  const data = new FormData();
  for (const name of ['first.pdf', 'second.pdf']) {
    data.append('files', new Blob(['%PDF-1.4\n%%EOF'], { type: 'application/pdf' }), name);
  }
  const res = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.equal(res.status, 201);
  const post = await res.json();
  const file = post.attachments.find(a => a.filename === 'second.pdf');
  const original = join(path, file.filename);
  await rename(original, original + '.away');
  await page.reload();
  await page.getByRole('button', { name: 'Preview first.pdf' }).click();
  const dialog = page.locator('[data-wzyrm-part="lightbox"]');
  const strip = dialog.getByRole('button', { name: 'Filmstrip' });
  if (await strip.getAttribute('aria-pressed') === 'false') await strip.click();
  await dialog.getByRole('button', { name: 'Preview second.pdf' }).click();
  const retry = dialog.getByRole('button', { name: 'Try again' });
  await retry.waitFor();
  await rename(original + '.away', original);
  const request = page.waitForRequest(r => r.url().includes(file.content_url));
  await retry.click();
  assert.equal((await request).headers().range, 'bytes=0-16777215');
  const preview = name => dialog.locator(`object[aria-label="${name}.pdf"]`).waitFor();
  await preview('second');
  await dialog.getByRole('button', { name: 'Preview first.pdf' }).click();
  await preview('first');
  await dialog.getByRole('button', { name: 'Preview second.pdf' }).click();
  await preview('second');
});

async function tabTo(page, targetLocator, maxSteps = 40) {
  const targetHandle = await targetLocator.elementHandle();
  assert.ok(targetHandle, 'Expected target element to exist before tabbing');
  for (let i = 0; i < maxSteps; i++) {
    const reached = await page.evaluate((el) => document.activeElement === el, targetHandle);
    if (reached) return;
    await page.keyboard.press('Tab');
  }
  const activeDesc = await page.evaluate(() => {
    const a = document.activeElement;
    return a ? `${a.tagName}:${a.getAttribute('aria-label') || a.textContent?.trim()}` : 'null';
  });
  assert.fail(`Could not reach target button via Tab within ${maxSteps} steps (active=${activeDesc})`);
}

async function assertFocusInside(dialog, label) {
  const state = await dialog.evaluate((el) => {
    const active = document.activeElement;
    return {
      inside: el.contains(active),
      isBody: active === document.body,
      tag: active?.tagName ?? null,
      text: active?.textContent?.trim() ?? null,
      aria: active?.getAttribute?.('aria-label') ?? null
    };
  });
  assert.equal(state.isBody, false, `${label}: focus leaked to document.body`);
  assert.equal(state.inside, true, `${label}: focus left Lightbox dialog (${JSON.stringify(state)})`);
  return state;
}

async function makeVideoFixture(home, filename) {
  const path = join(home, filename);
  execFileSync('ffprobe', ['-version'], { timeout: 3000 });
  execFileSync(
    'ffmpeg',
    [
      '-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=320x180:r=30:d=4',
      '-c:v', 'libx264', '-preset', 'ultrafast', '-g', '30', path
    ],
    { timeout: 15000 }
  );
  return readFile(path);
}

test('#31 Lightbox keeps keyboard focus inside dialog across Save Clip 503 failure, retry, and success', { timeout: 30000 }, async (t) => {
  const { page, hub } = await openFresh(t);
  if (!await page.evaluate(() => document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E"'))) {
    return t.skip('This browser cannot play H.264');
  }
  let videoBytes;
  try {
    videoBytes = await makeVideoFixture(hub.home, 'clip-focus.mp4');
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg and ffprobe');
    throw err;
  }

  const upload = await page.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'clip-focus.mp4', mimeType: 'video/mp4', buffer: videoBytes } }
  });
  assert.equal(upload.status(), 201);
  const source = (await upload.json()).attachments[0];

  const opener = page.getByRole('button', { name: 'Preview clip-focus.mp4' });
  await opener.waitFor();
  await opener.focus();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'clip-focus.mp4' });
  await dialog.waitFor();
  await dialog.getByRole('button', { name: 'Save Frame', disabled: false }).waitFor();

  const trim = dialog.getByRole('button', { name: 'Trim' });
  await tabTo(page, trim);
  await page.keyboard.press('Enter');
  assert.equal(await trim.getAttribute('aria-pressed'), 'true');

  const startHandle = dialog.locator('[data-handle="start"]');
  await startHandle.focus();
  await page.keyboard.press('Shift+ArrowRight');
  const saveClip = dialog.getByRole('button', { name: 'Save Clip' });
  await dialog.getByRole('button', { name: 'Save Clip', disabled: false }).waitFor();

  await tabTo(page, saveClip);

  // Delayed 503 failure on Save Clip
  const endpoint = `/api/v1/attachments/${source.id}/clips`;
  const heldFail = Promise.withResolvers();
  await page.route(endpoint, (route) => heldFail.resolve(route), { times: 1 });
  await page.keyboard.press('Enter');
  await dialog.getByRole('button', { name: 'Saving clip…', disabled: true }).waitFor();
  await assertFocusInside(dialog, 'Save Clip busy during delayed 503');

  await (await heldFail.promise).fulfill({
    status: 503,
    json: { error: 'Temporary clip failure' }
  });
  await dialog.getByText('Temporary clip failure').waitFor();
  await dialog.getByRole('button', { name: 'Save Clip', disabled: false }).waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterFail = await assertFocusInside(dialog, 'Save Clip immediately after 503 failure');
  assert.equal(afterFail.text, 'Save Clip');
  await page.keyboard.press('Tab');
  await assertFocusInside(dialog, 'Tab after Save Clip 503 failure');
  await page.keyboard.press('Shift+Tab');
  const backOnSave = await assertFocusInside(dialog, 'Shift+Tab back to Save Clip');
  assert.equal(backOnSave.text, 'Save Clip');

  // Immediate Enter retry -> 201 success
  const heldOk = Promise.withResolvers();
  await page.route(endpoint, (route) => heldOk.resolve(route), { times: 1 });
  await page.keyboard.press('Enter');
  await dialog.getByRole('button', { name: 'Saving clip…', disabled: true }).waitFor();
  await assertFocusInside(dialog, 'Save Clip busy during retry');

  const savedResp = page.waitForResponse(endpoint);
  await (await heldOk.promise).continue();
  assert.equal((await savedResp).status(), 201);
  await dialog.getByText('Saved to #general', { exact: true }).waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterSuccess = await assertFocusInside(dialog, 'Save Clip immediately after 201 success');
  assert.equal(afterSuccess.text, 'Show');
  await page.keyboard.press('Tab');
  const afterTab = await assertFocusInside(dialog, 'Tab after Save Clip success');
  assert.equal(afterTab.text, 'Undo');

  // Escape exits Trim, second Escape closes Lightbox and returns focus to opener
  await page.keyboard.press('Escape');
  assert.equal(await trim.getAttribute('aria-pressed'), 'false');
  await assertFocusInside(dialog, 'Escape exiting Trim');
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  const restoredOpener = await opener.evaluate((el) => document.activeElement === el);
  assert.equal(restoredOpener, true, 'Escape should return focus to source post Preview button');
});

test('#31 Lightbox keeps keyboard focus inside dialog across Save Frame 503 failure and success', { timeout: 30000 }, async (t) => {
  const { page, hub } = await openFresh(t);
  if (!await page.evaluate(() => document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E"'))) {
    return t.skip('This browser cannot play H.264');
  }
  let videoBytes;
  try {
    videoBytes = await makeVideoFixture(hub.home, 'frame-focus.mp4');
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg and ffprobe');
    throw err;
  }

  const upload = await page.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'frame-focus.mp4', mimeType: 'video/mp4', buffer: videoBytes } }
  });
  assert.equal(upload.status(), 201);

  const opener = page.getByRole('button', { name: 'Preview frame-focus.mp4' });
  await opener.waitFor();
  await opener.focus();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'frame-focus.mp4' });
  await dialog.waitFor();
  const saveFrame = dialog.getByRole('button', { name: 'Save Frame', disabled: false });
  await saveFrame.waitFor();

  await tabTo(page, saveFrame);

  // Delayed 503 failure on Save Frame
  const heldFail = Promise.withResolvers();
  await page.route(/\/api\/v1\/channels\/[^/]+\/items$/, (route) => {
    if (route.request().method() === 'POST') return heldFail.resolve(route);
    return route.continue();
  }, { times: 1 });
  await page.keyboard.press('Enter');
  await dialog.getByRole('button', { name: 'Save Frame', disabled: true }).waitFor();
  await assertFocusInside(dialog, 'Save Frame busy during delayed 503');

  await (await heldFail.promise).fulfill({
    status: 503,
    json: { error: 'Frame save temporarily unavailable' }
  });
  await dialog.getByText('Frame save temporarily unavailable').waitFor();
  await saveFrame.waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterFail = await assertFocusInside(dialog, 'Save Frame immediately after 503 failure');
  assert.equal(afterFail.aria, 'Save Frame');
  await page.keyboard.press('Tab');
  await assertFocusInside(dialog, 'Tab after Save Frame 503 failure');
  await page.keyboard.press('Shift+Tab');

  // Immediate Enter retry -> 201 success
  const posted = page.waitForResponse(
    (r) => /\/api\/v1\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST'
  );
  await page.keyboard.press('Enter');
  assert.equal((await posted).status(), 201);
  await dialog.getByText('Saved to #general', { exact: true }).waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterSuccess = await assertFocusInside(dialog, 'Save Frame immediately after 201 success');
  assert.equal(afterSuccess.text, 'Show');
  await page.keyboard.press('Tab');
  await assertFocusInside(dialog, 'Tab after Save Frame success');

  // Escape closes Lightbox and returns focus to opener
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  const restoredOpener = await opener.evaluate((el) => document.activeElement === el);
  assert.equal(restoredOpener, true, 'Escape should return focus to source post Preview button');
});

test('#31 Lightbox keeps keyboard focus inside dialog across Save Crop 503 failure and success', { timeout: 25000 }, async (t) => {
  const { page } = await openFresh(t);
  const png = await (await page.request.get('/icon-512.png')).body();
  const upload = await page.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'crop-focus.png', mimeType: 'image/png', buffer: png } }
  });
  assert.equal(upload.status(), 201);
  const post = await upload.json();
  const img = post.attachments[0];

  const opener = page.locator(`main article[data-item-id="${post.id}"] button[data-preview-id="${img.id}"]`);
  await opener.waitFor();
  await opener.focus();
  await page.keyboard.press('Enter');

  const dialog = page.getByRole('dialog', { name: 'crop-focus.png' });
  await dialog.waitFor();
  const cropBtn = dialog.getByRole('button', { name: 'Crop', exact: true });
  await cropBtn.waitFor();
  await tabTo(page, cropBtn);
  await page.keyboard.press('Enter');
  const cropSurface = dialog.getByRole('button', { name: 'Crop image' });
  await cropSurface.waitFor();
  await cropSurface.press('ArrowRight');

  const saveCrop = dialog.getByRole('button', { name: 'Save Crop', disabled: false });
  await saveCrop.waitFor();
  await tabTo(page, saveCrop);

  // Delayed 503 failure on Save Crop
  const heldFail = Promise.withResolvers();
  await page.route(/\/api\/v1\/channels\/[^/]+\/items$/, (route) => {
    if (route.request().method() === 'POST') return heldFail.resolve(route);
    return route.continue();
  }, { times: 1 });
  await page.keyboard.press('Enter');
  await dialog.getByRole('button', { name: 'Save Crop', disabled: true }).waitFor();
  await assertFocusInside(dialog, 'Save Crop busy during delayed 503');

  await (await heldFail.promise).fulfill({
    status: 503,
    json: { error: 'Crop save temporarily unavailable' }
  });
  await dialog.getByText('Crop save temporarily unavailable').waitFor();
  await saveCrop.waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterFail = await assertFocusInside(dialog, 'Save Crop immediately after 503 failure');
  assert.equal(afterFail.text, 'Save Crop');
  await page.keyboard.press('Tab');
  await assertFocusInside(dialog, 'Tab after Save Crop 503 failure');
  await page.keyboard.press('Shift+Tab');

  // Immediate Enter retry -> 201 success
  const posted = page.waitForResponse(
    (r) => /\/api\/v1\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST'
  );
  await page.keyboard.press('Enter');
  assert.equal((await posted).status(), 201);
  await dialog.getByText('Saved to #general', { exact: true }).waitFor();

  // Assert immediately BEFORE pressing Tab
  const afterSuccess = await assertFocusInside(dialog, 'Save Crop immediately after 201 success');
  assert.equal(afterSuccess.text, 'Show');
  await page.keyboard.press('Tab');
  await assertFocusInside(dialog, 'Tab after Save Crop success');

  // Escape exits Crop, second Escape closes Lightbox and returns focus to opener
  await page.keyboard.press('Escape');
  await cropSurface.waitFor({ state: 'detached' });
  await assertFocusInside(dialog, 'Escape exiting Crop');
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  const restoredOpener = await opener.evaluate((el) => document.activeElement === el);
  assert.equal(restoredOpener, true, 'Escape should return focus to source post image Preview button');
});

test('#32 Desktop batch download names failed files, retries only failed files, and reports all-failed batches', { timeout: 25000 }, async (t) => {
  const { page } = await openFresh(t, {
    initScript: () => {
      window.__dlCalls = [];
      window.__dlFailNames = ['réunion.txt'];
      window.__dlFailAll = false;
      window.__revealed = [];
      window.__TAURI__ = {
        core: {
          invoke: async (cmd, args) => {
            if (cmd === 'get_hub_config') return { url: location.origin, token: null, autostart_local: false };
            if (cmd === 'prepare_drag_files') return args.items.map((f) => '/tmp/' + f.filename);
            if (cmd === 'reveal_in_finder') {
              window.__revealed.push(args.path);
              return null;
            }
            if (cmd === 'save_attachment_to_downloads') {
              const name = args.att.filename;
              window.__dlCalls.push(name);
              if (window.__dlFailAll || window.__dlFailNames.includes(name)) {
                throw 'Could not download the file (HTTP 503 Service Unavailable).';
              }
              return `/Users/tester/Downloads/${name}`;
            }
            return null;
          }
        }
      };
    }
  });

  const names = ['alpha.txt', 'beta.txt', 'réunion.txt', 'delta.txt', 'epsilon.txt', 'zeta.txt'];
  for (const name of names) {
    const res = await page.request.post('/api/v1/channels/general/items', {
      multipart: { files: { name, mimeType: 'text/plain', buffer: Buffer.from(`payload:${name}`) } }
    });
    assert.equal(res.status(), 201);
  }

  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.locator('[data-file-row]').nth(5).waitFor();
  await page.getByRole('checkbox', { name: 'Select all visible files' }).check();

  const downloadBtn = page.getByRole('button', { name: 'Download selected files' });
  await downloadBtn.waitFor();
  const toast = page.locator('[data-wzyrm-part="action-toast"]');

  // Case A: 1 of 6 fails (réunion.txt)
  await downloadBtn.click();
  await toast.waitFor();
  const partialText = await toast.innerText();
  assert.match(partialText, /Saved 5 files/);
  assert.match(partialText, /1 failed/);
  assert.match(partialText, /réunion\.txt/);
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).waitFor();
  await toast.getByRole('button', { name: 'Reveal', exact: true }).waitFor();
  assert.equal((await page.evaluate(() => window.__dlCalls.length)), 6);

  // Retry failed must retry ONLY réunion.txt
  await page.evaluate(() => {
    window.__dlCalls.length = 0;
    window.__dlFailNames = [];
  });
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).click();
  await toast.getByText('Saved 1 file to Downloads').waitFor();
  assert.deepEqual(await page.evaluate(() => window.__dlCalls), ['réunion.txt']);
  await toast.getByRole('button', { name: 'Reveal', exact: true }).waitFor();

  // Case B: 6 of 6 fail -> must show clear error feedback + Retry failed (never silent)
  await page.evaluate(() => {
    window.__dlCalls.length = 0;
    window.__dlFailAll = true;
  });
  await downloadBtn.click();
  await toast.getByText(/Could not save 6 files/).waitFor();
  const allFailText = await toast.innerText();
  assert.match(allFailText, /\+3 more/);
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).waitFor();
  assert.equal(await toast.getByRole('button', { name: 'Reveal', exact: true }).count(), 0);
  assert.equal((await page.evaluate(() => window.__dlCalls.length)), 6);

  // Retry failed when all 6 recover
  await page.evaluate(() => {
    window.__dlCalls.length = 0;
    window.__dlFailAll = false;
  });
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).click();
  await toast.getByText('Saved 6 files to Downloads').waitFor();
  assert.equal((await page.evaluate(() => window.__dlCalls.length)), 6);
  await toast.getByRole('button', { name: 'Reveal', exact: true }).waitFor();
});

test('#32 Browser batch download probes 404/503 failures honestly without claiming all succeeded', { timeout: 25000 }, async (t) => {
  const { page } = await openFresh(t);
  const names = ['b1.txt', 'b2.txt', 'b3.txt', 'b4.txt', 'b5.txt', 'b6.txt', 'b7.txt', 'b8.txt'];
  const idToName = new Map();
  for (const name of names) {
    const res = await page.request.post('/api/v1/channels/general/items', {
      multipart: { files: { name, mimeType: 'text/plain', buffer: Buffer.from(`content:${name}`) } }
    });
    assert.equal(res.status(), 201);
    const post = await res.json();
    idToName.set(post.attachments[0].id, name);
  }

  await page.evaluate(() => {
    window.__browserDownloads = [];
    const origClick = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () {
      if (this.hasAttribute('download')) {
        window.__browserDownloads.push(this.download);
        return;
      }
      return origClick.call(this);
    };
  });

  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.locator('[data-file-row]').nth(7).waitFor();
  await page.getByRole('checkbox', { name: 'Select all visible files' }).check();

  const downloadBtn = page.getByRole('button', { name: 'Download selected files' });
  await downloadBtn.waitFor();
  const toast = page.locator('[data-wzyrm-part="action-toast"]');

  // Subcase A: 4 of 8 removed (404)
  const missingNames = new Set(['b2.txt', 'b4.txt', 'b6.txt', 'b8.txt']);
  const route404 = async (route) => {
    const match = route.request().url().match(/\/attachments\/([^/]+)\/content/);
    const filename = match ? idToName.get(match[1]) : null;
    if (filename && missingNames.has(filename)) {
      return route.fulfill({ status: 404, json: { error: 'attachment content not found' } });
    }
    return route.continue();
  };
  await page.route('**/api/v1/attachments/*/content*', route404);
  await downloadBtn.click();
  await toast.getByText(/4 unavailable/).waitFor();
  const text404 = await toast.innerText();
  assert.doesNotMatch(text404, /Downloading 8|8 files/);
  assert.match(text404, /Started downloading 4 files/);
  for (const name of missingNames) assert.ok(text404.includes(name), `Toast should name missing ${name}: ${text404}`);
  assert.equal(await toast.getByRole('button', { name: 'Retry failed', exact: true }).count(), 0);
  const triggeredA = await page.evaluate(() => [...window.__browserDownloads].sort());
  assert.deepEqual(triggeredA, ['b1.txt', 'b3.txt', 'b5.txt', 'b7.txt']);
  await page.unroute('**/api/v1/attachments/*/content*', route404);

  // Subcase B: 1 of 8 returns 503, then succeeds on Retry failed
  await page.evaluate(() => { window.__browserDownloads.length = 0; });
  let failB5 = true;
  const route503 = async (route) => {
    const match = route.request().url().match(/\/attachments\/([^/]+)\/content/);
    const filename = match ? idToName.get(match[1]) : null;
    if (filename === 'b5.txt' && failB5) {
      return route.fulfill({ status: 503, json: { error: 'storage_offline' } });
    }
    return route.continue();
  };
  await page.route('**/api/v1/attachments/*/content*', route503);
  await downloadBtn.click();
  await toast.getByText(/1 failed \(b5\.txt\)/).waitFor();
  const text503 = await toast.innerText();
  assert.match(text503, /Started downloading 7 files/);
  assert.doesNotMatch(text503, /8 files/);
  const triggeredB = await page.evaluate(() => [...window.__browserDownloads].sort());
  assert.deepEqual(triggeredB, ['b1.txt', 'b2.txt', 'b3.txt', 'b4.txt', 'b6.txt', 'b7.txt', 'b8.txt']);

  await page.evaluate(() => { window.__browserDownloads.length = 0; });
  failB5 = false;
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).click();
  await toast.getByText('Started download for 1 file').waitFor();
  assert.deepEqual(await page.evaluate(() => window.__browserDownloads), ['b5.txt']);
  await page.unroute('**/api/v1/attachments/*/content*', route503);

  // Subcase C: all 8 fail with 503 -> clear error toast + Retry failed, 0 broken downloads triggered
  await page.evaluate(() => { window.__browserDownloads.length = 0; });
  const routeAll503 = (route) => route.fulfill({ status: 503, json: { error: 'hub unavailable' } });
  await page.route('**/api/v1/attachments/*/content*', routeAll503);
  await downloadBtn.click();
  await toast.getByText(/Could not download 8 files/).waitFor();
  await toast.getByRole('button', { name: 'Retry failed', exact: true }).waitFor();
  assert.deepEqual(await page.evaluate(() => window.__browserDownloads), []);
  await page.unroute('**/api/v1/attachments/*/content*', routeAll503);
});
