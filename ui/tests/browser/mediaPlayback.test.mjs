// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
// Optionally set WZYRM_TEST_UI_DIST to serve a freshly built ui/dist without touching internal/webui/dist.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { readFile, rm, stat } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { createServer as createHttpServer, request as httpRequest } from 'node:http';
import { createRequire } from 'node:module';
import { connect as netConnect } from 'node:net';
import { extname, join, resolve } from 'node:path';
import { closeContext, startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;

const MIME = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.ico': 'image/x-icon',
  '.json': 'application/json',
  '.webmanifest': 'application/manifest+json',
  '.woff2': 'font/woff2'
};

async function startProxy(targetBaseURL, distDir) {
  const target = new URL(targetBaseURL);
  const root = resolve(distDir);
  const server = createHttpServer(async (req, res) => {
    const urlPath = (req.url || '/').split('?')[0];
    if (urlPath.startsWith('/api/') || urlPath.startsWith('/share-target')) {
      const upstream = httpRequest({
        hostname: target.hostname,
        port: target.port,
        path: req.url,
        method: req.method,
        headers: { ...req.headers, host: target.host }
      }, upRes => {
        res.writeHead(upRes.statusCode || 502, upRes.headers);
        upRes.pipe(res);
      });
      upstream.on('error', () => {
        if (!res.headersSent) res.writeHead(502);
        res.end();
      });
      req.pipe(upstream);
      return;
    }
    const rel = urlPath === '/' ? 'index.html' : urlPath.replace(/^\/+/, '');
    const candidate = resolve(root, rel);
    let filePath = join(root, 'index.html');
    if (candidate.startsWith(root)) {
      const info = await stat(candidate).catch(() => null);
      if (info?.isFile()) filePath = candidate;
    }
    const body = await readFile(filePath);
    res.writeHead(200, { 'Content-Type': MIME[extname(filePath)] || 'application/octet-stream' });
    res.end(body);
  });
  server.on('upgrade', (req, clientSocket, head) => {
    const upstream = netConnect(Number(target.port), target.hostname, () => {
      const headers = Object.entries(req.headers)
        .map(([k, v]) => `${k}: ${Array.isArray(v) ? v.join(', ') : v}`)
        .join('\r\n');
      upstream.write(`${req.method} ${req.url} HTTP/${req.httpVersion}\r\n${headers}\r\n\r\n`);
      if (head?.length) upstream.write(head);
      upstream.pipe(clientSocket);
      clientSocket.pipe(upstream);
    });
    upstream.on('error', () => clientSocket.destroy());
    clientSocket.on('error', () => upstream.destroy());
  });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const port = server.address().port;
  return {
    baseURL: `http://127.0.0.1:${port}`,
    close: () => new Promise(done => server.close(done))
  };
}

async function freshApp(t) {
  const hub = await startHub();
  const distDir = process.env.WZYRM_TEST_UI_DIST;
  const proxy = distDir ? await startProxy(hub.baseURL, distDir) : null;
  const baseURL = proxy ? proxy.baseURL : hub.baseURL;
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(async () => {
    await closeContext(context);
    if (proxy) await proxy.close();
    await hub.close();
  });
  return { context, baseURL, apiURL: hub.baseURL };
}

async function openPage(t, context, opts = {}) {
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  if (opts.initScript) await page.addInitScript(opts.initScript);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(() => assert.deepEqual(errors, []));
  await page.goto('/');
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function ensureChannel(baseURL, name) {
  const existing = await fetch(`${baseURL}/api/v1/channels/${name}`);
  if (existing.ok) return existing.json();
  const res = await fetch(baseURL + '/api/v1/channels', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
  assert.equal(res.status, 201);
  return res.json();
}

async function uploadWav(baseURL, slug, filename) {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const sampleRate = 48000;
  const left = Float32Array.from({ length: sampleRate }, (_, i) => 0.5 * Math.sin(2 * Math.PI * 440 * i / sampleRate));
  const body = new FormData();
  body.append('files', new Blob([renderWav({ left, sampleRate }, defaultPatch(1), 16)], { type: 'audio/wav' }), filename);
  const res = await fetch(`${baseURL}/api/v1/channels/${slug}/items`, { method: 'POST', body });
  assert.equal(res.status, 201);
  return res.json();
}

// Encode frame index 0..63 into 3 macroblock-aligned 32x32 quadrants using 4 maximally separated RGB colors.
const FRAME_PALETTE = [
  [20, 20, 20],
  [240, 20, 20],
  [20, 240, 20],
  [20, 20, 240]
];

async function makeEncodedVideoMp4(fps, frameCount) {
  const w = 64, h = 64;
  const raw = Buffer.alloc(w * h * 3 * frameCount);
  for (let f = 0; f < frameCount; f++) {
    const q0 = FRAME_PALETTE[f & 3];
    const q1 = FRAME_PALETTE[(f >> 2) & 3];
    const q2 = FRAME_PALETTE[(f >> 4) & 3];
    const q3 = FRAME_PALETTE[3 - (f & 3)];
    const base = f * w * h * 3;
    for (let y = 0; y < h; y++) {
      for (let x = 0; x < w; x++) {
        const c = y < 32 ? (x < 32 ? q0 : q1) : (x < 32 ? q2 : q3);
        const idx = base + (y * w + x) * 3;
        raw[idx] = c[0];
        raw[idx + 1] = c[1];
        raw[idx + 2] = c[2];
      }
    }
  }
  const outPath = join(tmpdir(), `wzyrm-step-${fps}fps-${process.pid}-${Math.random().toString(36).slice(2)}.mp4`);
  try {
    const proc = spawnSync('ffmpeg', [
      '-y', '-v', 'error',
      '-f', 'rawvideo', '-pix_fmt', 'rgb24', '-s', `${w}x${h}`, '-r', String(fps), '-i', 'pipe:0',
      '-c:v', 'libx264', '-pix_fmt', 'yuv420p', '-crf', '10', '-movflags', '+faststart',
      outPath
    ], { input: raw, maxBuffer: 20 * 1024 * 1024 });
    assert.equal(proc.status, 0, `ffmpeg failed: ${proc.stderr?.toString()}`);
    return await readFile(outPath);
  } finally {
    await rm(outPath, { force: true });
  }
}

async function waitForAttachmentMetadata(baseURL, itemId, predicate) {
  for (let i = 0; i < 60; i++) {
    const res = await fetch(`${baseURL}/api/v1/items/${itemId}`);
    if (res.ok) {
      const item = await res.json();
      if (predicate(item)) return item;
    }
    await new Promise(r => setTimeout(r, 100));
  }
  throw new Error('Timed out waiting for attachment metadata');
}

before(async () => {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
});

test('#27: audio dock and Sample Editor follow a moved recording locally and over remote WS without 404s', { timeout: 25000 }, async t => {
  const { context, baseURL } = await freshApp(t);
  const notes = await ensureChannel(baseURL, 'notes');
  const inspo = await ensureChannel(baseURL, 'inspo');
  const source = await uploadWav(baseURL, 'general', 'moved_loop.wav');

  const page = await openPage(t, context);
  const notFounds = [];
  page.on('response', r => {
    if (r.status() === 404 && r.url().includes('/api/')) notFounds.push(r.url());
  });

  const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
  await button('Audio', page.getByRole('navigation', { name: 'Views' })).click();
  await button('Loop').click();
  await button('Play moved_loop.wav').click();
  await button('Pause moved_loop.wav').waitFor();

  await page.locator('[data-channel-drop-slug="general"]').click();
  const dock = page.locator('[data-wzyrm-part="audio-dock"]');
  await button('Pause preview', dock).waitFor();
  await dock.getByText('#general').waitFor();

  // Move post locally in the same window from #general -> #notes via context menu.
  const card = page.locator(`article[data-item-id="${source.id}"]`);
  await card.waitFor();
  await card.click({ button: 'right' });
  await page.getByRole('menuitem', { name: /Move to/i }).hover();
  await page.getByRole('menuitem', { name: 'notes', exact: true }).click();

  // Playback stays running and dock updates its live channel label to #notes.
  await dock.getByText('#notes').waitFor();
  await button('Pause preview', dock).waitFor();

  // Switch to #inspo, click Jump to source in dock -> reaches #notes with zero 404s.
  await page.locator('[data-channel-drop-slug="inspo"]').click();
  await page.waitForURL('**/#channel/inspo');
  await button('Jump to source', dock).click();
  await page.waitForURL('**/#channel/notes');
  await page.locator(`article[data-item-id="${source.id}"]`).waitFor();
  assert.deepEqual(notFounds, []);

  // Open Sample Editor from dock -> shows Save to #notes and saves audio_edit into #notes.
  await button('Open Sample Editor', dock).click();
  const editor = page.locator('[data-wzyrm-part="sample-editor"]');
  await editor.locator('canvas').waitFor();
  const saveNotes = button('Save to #notes', editor);
  await saveNotes.waitFor();
  const savedReq = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
  await saveNotes.click();
  const derived = await (await savedReq).json();
  assert.equal(derived.channel_id, notes.id);
  assert.equal(derived.channel_slug, 'notes');
  assert.equal(derived.metadata.derived_kind, 'audio_edit');

  // Remote WS move while Sample Editor is open updates destination live to #inspo.
  const remoteMove = await fetch(`${baseURL}/api/v1/items/${source.id}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ channel_slug: 'inspo', clear_thread: true })
  });
  assert.equal(remoteMove.status, 200);
  await button('Save to #inspo', editor).waitFor();
  await button('Close Sample Editor', editor).click();
  await editor.waitFor({ state: 'detached' });

  // Dock reflects #inspo after remote move and Jump to source lands in #inspo without 404.
  await dock.getByText('#inspo').waitFor();
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.waitForURL('**/#channel/general');
  await button('Jump to source', dock).click();
  await page.waitForURL('**/#channel/inspo');
  await page.locator(`article[data-item-id="${source.id}"]`).waitFor();
  assert.equal(inspo.slug, 'inspo');
  assert.deepEqual(notFounds, []);
});

test('#28: deleted and purged audio clears active dock and A/B slots so deleted audio cannot restart', { timeout: 25000 }, async t => {
  const { context, baseURL } = await freshApp(t);
  const wavItem = await uploadWav(baseURL, 'general', 'doomed_loop.wav');
  const noteRes = await fetch(`${baseURL}/api/v1/channels/general/items`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ body: 'Separate text note in general' })
  });
  assert.equal(noteRes.status, 201);

  const page = await openPage(t, context);
  const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
  const navAudio = () => button('Audio', page.getByRole('navigation', { name: 'Views' })).click();

  await navAudio();
  const browserPanel = page.locator('[data-wzyrm-part="audio-browser"]');
  await button('Pin doomed_loop.wav as A', browserPanel).click();
  await browserPanel.locator('.compare').getByText('doomed_loop.wav').waitFor();
  await button('Loop', browserPanel).click();
  await button('Play doomed_loop.wav', browserPanel).click();
  await button('Pause doomed_loop.wav', browserPanel).waitFor();

  // Navigate to #general (dock playing), delete post, empty Recently Deleted.
  await page.locator('[data-channel-drop-slug="general"]').click();
  const dock = page.locator('[data-wzyrm-part="audio-dock"]');
  await button('Pause preview', dock).waitFor();

  const card = page.locator(`article[data-item-id="${wavItem.id}"]`);
  await card.waitFor();
  await card.click({ button: 'right' });
  await page.getByRole('menuitem', { name: /^Delete/i }).click();

  // Active dock must stop and disappear immediately on delete.
  await dock.waitFor({ state: 'detached' });

  // Purge via Recently Deleted.
  await page.getByRole('button', { name: /Recently Deleted/i }).click();
  const trash = page.locator('[data-wzyrm-part="trash"]');
  await trash.waitFor();
  await trash.getByRole('button', { name: 'Empty Trash', exact: true }).click();
  await trash.locator('footer').getByRole('button', { name: 'Delete permanently', exact: true }).click();
  await trash.getByText(/Nothing in Recently Deleted|Recently Deleted is empty|Trash is empty|No deleted/i).waitFor();
  await page.keyboard.press('Escape');

  // Return to Audio: empty list, NO A/B slot button, pressing 'a' cannot restart playback.
  await navAudio();
  await browserPanel.getByText('No audio files yet', { exact: true }).waitFor();
  assert.equal(await browserPanel.locator('.compare').count(), 0);
  await page.keyboard.press('a');
  await new Promise(r => setTimeout(r, 150));
  assert.equal(await dock.count(), 0);

  // Also test remote deletion after dock was closed while slot A remained pinned.
  const wav2 = await uploadWav(baseURL, 'general', 'remote_deleted.wav');
  await button('Pin remote_deleted.wav as A', browserPanel).click();
  await browserPanel.locator('.compare').getByText('remote_deleted.wav').waitFor();
  await button('Play remote_deleted.wav', browserPanel).click();
  await button('Pause remote_deleted.wav', browserPanel).waitFor();
  await page.locator('[data-channel-drop-slug="general"]').click();
  await button('Close preview', dock).click();
  await dock.waitFor({ state: 'detached' });

  const delRes = await fetch(`${baseURL}/api/v1/items/batch`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'delete', item_ids: [wav2.id] })
  });
  assert.equal(delRes.status, 200);

  await navAudio();
  await browserPanel.getByText('No audio files yet', { exact: true }).waitFor();
  assert.equal(await browserPanel.locator('.compare').count(), 0);
  await page.keyboard.press('a');
  await new Promise(r => setTimeout(r, 150));
  assert.equal(await dock.count(), 0);

  // Removing just the audio attachment from a text+audio post clears active dock & A slot too.
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const mixedForm = new FormData();
  mixedForm.append('body', 'Keep this text note');
  mixedForm.append('files', new Blob([renderWav({ left: new Float32Array(24000), sampleRate: 48000 }, defaultPatch(0.5), 16)], { type: 'audio/wav' }), 'attached_only.wav');
  const mixedRes = await fetch(`${baseURL}/api/v1/channels/general/items`, { method: 'POST', body: mixedForm });
  assert.equal(mixedRes.status, 201);
  const mixedItem = await mixedRes.json();
  await button('Pin attached_only.wav as A', browserPanel).click();
  await browserPanel.locator('.compare').getByText('attached_only.wav').waitFor();
  const attDel = await fetch(`${baseURL}/api/v1/attachments/${mixedItem.attachments[0].id}`, { method: 'DELETE' });
  assert.equal(attDel.status, 200);
  await browserPanel.getByText('No audio files yet', { exact: true }).waitFor();
  assert.equal(await browserPanel.locator('.compare').count(), 0);

  // Deleting a channel whose audio is pinned to slot A clears slot A even when viewing another channel.
  const scratch = await ensureChannel(baseURL, 'temp-audio-chan');
  await uploadWav(baseURL, scratch.slug, 'chan_deleted.wav');
  await button('Pin chan_deleted.wav as A', browserPanel).click();
  await browserPanel.locator('.compare').getByText('chan_deleted.wav').waitFor();
  await page.locator('[data-channel-drop-slug="general"]').click();
  const chDel = await fetch(`${baseURL}/api/v1/channels/${scratch.id}`, { method: 'DELETE' });
  assert.equal(chDel.status, 200);
  await navAudio();
  await browserPanel.getByText('No audio files yet', { exact: true }).waitFor();
  assert.equal(await browserPanel.locator('.compare').count(), 0);
});

test('#29: missing AudioContext/OfflineAudioContext shows plain-English guidance, no futile Retry, and actionable original links', { timeout: 25000 }, async t => {
  const { context, baseURL } = await freshApp(t);
  await uploadWav(baseURL, 'general', 'fallback_sample.wav');

  const page = await openPage(t, context, {
    initScript: () => {
      Object.defineProperty(window, 'AudioContext', { value: undefined, configurable: true, writable: true });
      Object.defineProperty(window, 'OfflineAudioContext', { value: undefined, configurable: true, writable: true });
    }
  });
  const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
  const rawErrorRe = /AudioContext|OfflineAudioContext|Can't find variable|is not a constructor|ReferenceError|TypeError/i;

  // 1. Audio lens play attempt.
  await button('Audio', page.getByRole('navigation', { name: 'Views' })).click();
  const browserPanel = page.locator('[data-wzyrm-part="audio-browser"]');
  await button('Play fallback_sample.wav', browserPanel).click();

  const browserAlert = browserPanel.locator('.error [role="alert"]');
  await browserAlert.waitFor();
  const browserText = await browserAlert.innerText();
  assert.match(browserText, /Web Audio/i);
  assert.doesNotMatch(browserText, rawErrorRe);
  assert.equal(await browserPanel.locator('.error').getByRole('button', { name: 'Retry' }).count(), 0);
  const openHref = await browserPanel.locator('.error').getByRole('link', { name: 'Open original' }).getAttribute('href');
  const dlHref = await browserPanel.locator('.error').getByRole('link', { name: 'Download original' }).getAttribute('href');
  assert.ok(openHref && dlHref);
  assert.equal((await page.request.get(openHref)).status(), 200);

  // 2. Persistent audio dock in #general.
  await page.locator('[data-channel-drop-slug="general"]').click();
  const dock = page.locator('[data-wzyrm-part="audio-dock"]');
  const dockAlert = dock.locator('[role="alert"]');
  await dockAlert.waitFor();
  const dockText = await dockAlert.innerText();
  assert.match(dockText, /Web Audio/i);
  assert.doesNotMatch(dockText, rawErrorRe);
  assert.equal(await dock.getByRole('button', { name: 'Retry' }).count(), 0);
  assert.equal(await dock.getByRole('link', { name: 'Open original' }).count(), 1);
  assert.equal(await dock.getByRole('link', { name: 'Download' }).count(), 1);

  // 3. Sample Editor opened from dock.
  await button('Open Sample Editor', dock).click();
  const editor = page.locator('[data-wzyrm-part="sample-editor"]');
  const editorAlert = editor.locator('[role="alert"]');
  await editorAlert.waitFor();
  const editorText = await editorAlert.innerText();
  assert.match(editorText, /Web Audio/i);
  assert.doesNotMatch(editorText, rawErrorRe);
  assert.equal(await editor.getByRole('button', { name: 'Retry' }).count(), 0);
  assert.equal(await editor.getByRole('link', { name: 'Open original' }).count(), 1);
  assert.equal(await editor.getByRole('link', { name: 'Download original' }).count(), 1);
  await button('Close Sample Editor', editor).click();

  // 4. Verify missing OfflineAudioContext alone (with AudioContext present) is also handled cleanly.
  const halfPage = await openPage(t, context, {
    initScript: () => {
      Object.defineProperty(window, 'OfflineAudioContext', { value: undefined, configurable: true, writable: true });
    }
  });
  await halfPage.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Audio', exact: true }).click();
  const halfPanel = halfPage.locator('[data-wzyrm-part="audio-browser"]');
  await halfPanel.getByRole('button', { name: 'Play fallback_sample.wav', exact: true }).click();
  const halfAlert = halfPanel.locator('.error [role="alert"]');
  await halfAlert.waitFor();
  assert.doesNotMatch(await halfAlert.innerText(), rawErrorRe);
  assert.equal(await halfPanel.locator('.error').getByRole('button', { name: 'Retry' }).count(), 0);

  // 5. Verify transient network error with Web Audio available STILL offers Retry.
  const normalPage = await openPage(t, context);
  await normalPage.route('**/api/v1/attachments/*/content*', route => route.fulfill({ status: 503, body: 'unavailable' }));
  await normalPage.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Audio', exact: true }).click();
  const normalPanel = normalPage.locator('[data-wzyrm-part="audio-browser"]');
  await normalPanel.getByRole('button', { name: 'Play fallback_sample.wav', exact: true }).click();
  await normalPanel.locator('.error [role="alert"]').waitFor();
  await normalPanel.locator('.error').getByRole('button', { name: 'Retry', exact: true }).waitFor();
});

test('#30: paused video stepping (./,) advances to exact distinct frames at 5, 24, 30 and 60fps and saves matching frames', { timeout: 45000 }, async t => {
  const { context, baseURL } = await freshApp(t);
  const page = await openPage(t, context);

  async function readDisplayedFrameIndex() {
    return page.evaluate(() => {
      const video = document.querySelector('[data-wzyrm-part="video-player"] video');
      if (!video || !video.videoWidth) return -1;
      const canvas = document.createElement('canvas');
      canvas.width = video.videoWidth;
      canvas.height = video.videoHeight;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(video, 0, 0);
      const nearest = (r, g, b) => {
        const pal = [[20, 20, 20], [240, 20, 20], [20, 240, 20], [20, 20, 240]];
        let best = 0, bestD = Infinity;
        for (let i = 0; i < 4; i++) {
          const d = (r - pal[i][0]) ** 2 + (g - pal[i][1]) ** 2 + (b - pal[i][2]) ** 2;
          if (d < bestD) { bestD = d; best = i; }
        }
        return best;
      };
      const sample = (x, y) => {
        const d = ctx.getImageData(x, y, 1, 1).data;
        return nearest(d[0], d[1], d[2]);
      };
      return sample(16, 16) + sample(48, 16) * 4 + sample(16, 48) * 16;
    });
  }

  async function decodePngFrameIndex(pngBuffer) {
    return page.evaluate(async bytes => {
      const blob = new Blob([new Uint8Array(bytes)], { type: 'image/png' });
      const bmp = await createImageBitmap(blob);
      const canvas = document.createElement('canvas');
      canvas.width = bmp.width;
      canvas.height = bmp.height;
      const ctx = canvas.getContext('2d');
      ctx.drawImage(bmp, 0, 0);
      bmp.close();
      const nearest = (r, g, b) => {
        const pal = [[20, 20, 20], [240, 20, 20], [20, 240, 20], [20, 20, 240]];
        let best = 0, bestD = Infinity;
        for (let i = 0; i < 4; i++) {
          const d = (r - pal[i][0]) ** 2 + (g - pal[i][1]) ** 2 + (b - pal[i][2]) ** 2;
          if (d < bestD) { bestD = d; best = i; }
        }
        return best;
      };
      const sample = (x, y) => {
        const d = ctx.getImageData(x, y, 1, 1).data;
        return nearest(d[0], d[1], d[2]);
      };
      return sample(16, 16) + sample(48, 16) * 4 + sample(16, 48) * 16;
    }, Array.from(pngBuffer));
  }

  async function pauseAtStart() {
    await page.evaluate(async () => {
      const video = document.querySelector('[data-wzyrm-part="video-player"] video');
      video.pause();
      if (video.currentTime !== 0) {
        await new Promise(resolve => {
          video.addEventListener('seeked', resolve, { once: true });
          video.currentTime = 0;
        });
      }
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
    });
  }

  async function pressStepAndWait(key) {
    const before = await page.evaluate(() => document.querySelector('[data-wzyrm-part="video-player"] video').currentTime);
    await page.keyboard.press(key);
    await page.waitForFunction(prev => {
      const v = document.querySelector('[data-wzyrm-part="video-player"] video');
      return v && !v.seeking && Math.abs(v.currentTime - prev) > 1e-5;
    }, before);
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
  }

  for (const [fps, frameCount] of [[5, 8], [24, 16], [30, 16], [60, 24]]) {
    const mp4 = await makeEncodedVideoMp4(fps, frameCount);
    const body = new FormData();
    body.append('files', new Blob([mp4], { type: 'video/mp4' }), `step_${fps}fps.mp4`);
    const upload = await fetch(`${baseURL}/api/v1/channels/general/items`, { method: 'POST', body });
    assert.equal(upload.status, 201);
    const created = await upload.json();

    const probed = await waitForAttachmentMetadata(baseURL, created.id, item =>
      Number(item.attachments?.[0]?.metadata?.fps) === fps &&
      item.attachments?.[0]?.metadata?.frame_rate === `${fps}/1`
    );
    assert.equal(probed.attachments[0].metadata.fps, fps);

    const card = page.locator(`article[data-item-id="${created.id}"]`);
    await card.waitFor();
    await card.getByRole('button', { name: `Preview step_${fps}fps.mp4`, exact: true }).click();
    const lightbox = page.locator('[data-wzyrm-part="lightbox"]');
    await lightbox.locator('[data-wzyrm-part="video-player"] video').waitFor();
    await page.waitForFunction(() => {
      const v = document.querySelector('[data-wzyrm-part="video-player"] video');
      return v && v.readyState >= 2 && v.videoWidth > 0;
    });
    await pauseAtStart();

    assert.equal(await readDisplayedFrameIndex(), 0, `${fps}fps initial frame 0`);

    // Forward stepping '.' hits frames 1, 2, 3, 4 without repeating or skipping.
    const fwd = [0];
    for (let step = 1; step <= 4; step++) {
      await pressStepAndWait('.');
      fwd.push(await readDisplayedFrameIndex());
    }
    assert.deepEqual(fwd, [0, 1, 2, 3, 4], `${fps}fps forward stepping`);

    // Backward stepping ',' hits frames 3, 2, 1, 0 cleanly.
    const back = [];
    for (let step = 0; step < 4; step++) {
      await pressStepAndWait(',');
      back.push(await readDisplayedFrameIndex());
    }
    assert.deepEqual(back, [3, 2, 1, 0], `${fps}fps backward stepping`);

    // Step to Frame 2 and verify Save Frame persists the exact displayed Frame 2.
    await pressStepAndWait('.');
    await pressStepAndWait('.');
    assert.equal(await readDisplayedFrameIndex(), 2, `${fps}fps frame 2 before save`);
    const saveRes = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
    await lightbox.getByRole('button', { name: 'Save Frame', exact: true }).click();
    const saved = await (await saveRes).json();
    assert.equal(saved.metadata.derived_kind, 'video_frame');
    const pngBytes = await (await page.request.get(saved.attachments[0].content_url)).body();
    assert.equal(await decodePngFrameIndex(pngBytes), 2, `${fps}fps saved frame matches displayed frame 2`);

    await lightbox.getByRole('button', { name: 'Close lightbox', exact: true }).click();
    await lightbox.waitFor({ state: 'detached' });
  }

  // Also verify an unprobed 5fps video (without metadata.fps/frame_rate) still steps to distinct frames via rVFC.
  const unprobedPage = await openPage(t, context);
  const stripFps = obj => {
    if (!obj || typeof obj !== 'object') return obj;
    if (Array.isArray(obj)) return obj.map(stripFps);
    const out = { ...obj };
    if (out.metadata && typeof out.metadata === 'object' && ('fps' in out.metadata || 'frame_rate' in out.metadata)) {
      const m = { ...out.metadata };
      delete m.fps;
      delete m.frame_rate;
      out.metadata = m;
    }
    if (Array.isArray(out.attachments)) out.attachments = out.attachments.map(stripFps);
    if (Array.isArray(out.items)) out.items = out.items.map(stripFps);
    return out;
  };
  await unprobedPage.route('**/api/v1/**', async route => {
    const res = await route.fetch();
    const ct = res.headers()['content-type'] || '';
    if (ct.includes('application/json')) {
      const data = stripFps(await res.json());
      await route.fulfill({ response: res, json: data });
    } else {
      await route.fulfill({ response: res });
    }
  });
  await unprobedPage.reload();
  await unprobedPage.locator('main textarea').waitFor();
  const unprobedBtn = unprobedPage.getByRole('button', { name: 'Preview step_5fps.mp4', exact: true }).first();
  await unprobedBtn.waitFor();
  await unprobedBtn.click();
  await unprobedPage.waitForFunction(() => {
    const v = document.querySelector('[data-wzyrm-part="video-player"] video');
    return v && v.readyState >= 2 && v.videoWidth > 0;
  });
  await unprobedPage.evaluate(async () => {
    const v = document.querySelector('[data-wzyrm-part="video-player"] video');
    v.pause();
    if (v.currentTime !== 0) {
      await new Promise(resolve => { v.addEventListener('seeked', resolve, { once: true }); v.currentTime = 0; });
    }
    await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
  });
  const readUnprobed = () => unprobedPage.evaluate(() => {
    const video = document.querySelector('[data-wzyrm-part="video-player"] video');
    const canvas = document.createElement('canvas');
    canvas.width = video.videoWidth; canvas.height = video.videoHeight;
    const ctx = canvas.getContext('2d'); ctx.drawImage(video, 0, 0);
    const pal = [[20, 20, 20], [240, 20, 20], [20, 240, 20], [20, 20, 240]];
    const near = (x, y) => {
      const d = ctx.getImageData(x, y, 1, 1).data;
      let b = 0, bd = Infinity;
      for (let i = 0; i < 4; i++) { const dd = (d[0]-pal[i][0])**2+(d[1]-pal[i][1])**2+(d[2]-pal[i][2])**2; if (dd < bd) { bd = dd; b = i; } }
      return b;
    };
    return near(16, 16) + near(48, 16) * 4 + near(16, 48) * 16;
  });
  assert.equal(await readUnprobed(), 0, 'unprobed 5fps initial frame 0');
  const seen = [0];
  for (let i = 1; i <= 3; i++) {
    const prevFrame = seen[seen.length - 1];
    await unprobedPage.keyboard.press('.');
    await unprobedPage.waitForFunction(prev => {
      const video = document.querySelector('[data-wzyrm-part="video-player"] video');
      if (!video || video.seeking) return false;
      const canvas = document.createElement('canvas');
      canvas.width = video.videoWidth; canvas.height = video.videoHeight;
      const ctx = canvas.getContext('2d'); ctx.drawImage(video, 0, 0);
      const pal = [[20, 20, 20], [240, 20, 20], [20, 240, 20], [20, 20, 240]];
      const near = (x, y) => {
        const d = ctx.getImageData(x, y, 1, 1).data;
        let b = 0, bd = Infinity;
        for (let j = 0; j < 4; j++) { const dd = (d[0]-pal[j][0])**2+(d[1]-pal[j][1])**2+(d[2]-pal[j][2])**2; if (dd < bd) { bd = dd; b = j; } }
        return b;
      };
      return near(16, 16) + near(48, 16) * 4 + near(16, 48) * 16 !== prev;
    }, prevFrame);
    seen.push(await readUnprobed());
  }
  assert.deepEqual(seen, [0, 1, 2, 3], 'unprobed 5fps adaptive stepping');
});
