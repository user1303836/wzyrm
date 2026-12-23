#!/usr/bin/env node
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import { mkdtempSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { REPO_ROOT, UI_DIR } from './theme-contract.mjs';
import { validateThemeCss } from './theme-check.mjs';
import { startHub } from '../tests/browser/hub.mjs';
import { seedThemeFixture } from '../tests/browser/themeFixture.mjs';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const DEFAULT_NPX_PLAYWRIGHT_DIR = '/Users/user1303836/.npm/_npx/e41f203b7505f1fb/node_modules';
const DEFAULT_MAC_CHROMIUM = '/Users/user1303836/Library/Caches/ms-playwright/chromium_headless_shell-1255/chrome-headless-shell-mac-arm64/chrome-headless-shell';

function parseArgs(argv) {
  const opts = {
    cssFile: null,
    outDir: path.resolve(process.cwd(), 'theme-review'),
    daemon: process.env.WZYRM_TEST_DAEMON || null,
    slug: null,
    width: 1280,
    height: 820,
    json: false
  };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    if (arg === '--out' && argv[i + 1]) opts.outDir = path.resolve(argv[++i]);
    else if (arg === '--daemon' && argv[i + 1]) opts.daemon = path.resolve(argv[++i]);
    else if (arg === '--slug' && argv[i + 1]) opts.slug = argv[++i];
    else if (arg === '--json') opts.json = true;
    else if (arg === '--viewport' && argv[i + 1]) {
      const m = argv[++i].match(/^(\d+)x(\d+)$/i);
      if (m) {
        opts.width = Number(m[1]);
        opts.height = Number(m[2]);
      }
    } else if (!arg.startsWith('--') && !opts.cssFile) {
      opts.cssFile = path.resolve(arg);
    }
  }
  return opts;
}

function loadPlaywright() {
  const req = createRequire(import.meta.url);
  const candidates = [];
  if (process.env.NODE_PATH) {
    for (const dir of process.env.NODE_PATH.split(path.delimiter)) {
      if (dir) candidates.push(path.join(dir, 'playwright'));
    }
  }
  candidates.push('playwright');
  if (fs.existsSync(DEFAULT_NPX_PLAYWRIGHT_DIR)) {
    candidates.push(path.join(DEFAULT_NPX_PLAYWRIGHT_DIR, 'playwright'));
  }
  for (const mod of candidates) {
    try {
      return req(mod);
    } catch {}
  }
  throw new Error(
    'Playwright not found. Set NODE_PATH to a directory containing playwright (e.g. an npx cache) before running theme-preview.mjs.'
  );
}

function resolveChromiumPath() {
  if (process.env.CHROMIUM_PATH && fs.existsSync(process.env.CHROMIUM_PATH)) {
    return process.env.CHROMIUM_PATH;
  }
  if (fs.existsSync(DEFAULT_MAC_CHROMIUM)) {
    return DEFAULT_MAC_CHROMIUM;
  }
  return undefined;
}

function walkFiles(dir, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walkFiles(full, out);
    else out.push(full);
  }
  return out;
}

function buildTempOverlayDaemon() {
  const uiDist = path.join(UI_DIR, 'dist');
  const tempDir = mkdtempSync(path.join(tmpdir(), 'wzyrm-theme-daemon-'));
  const binPath = path.join(tempDir, 'wzyrmd');
  const goEnv = {
    ...process.env,
    GOCACHE: process.env.GOCACHE || '/tmp/wzyrm-gocache'
  };

  if (fs.existsSync(path.join(uiDist, 'index.html'))) {
    const replace = {};
    const targetDist = path.join(REPO_ROOT, 'internal/webui/dist');
    const newRelPaths = new Set();
    for (const abs of walkFiles(uiDist)) {
      const rel = path.relative(uiDist, abs);
      newRelPaths.add(rel);
      replace[path.join(targetDist, rel)] = abs;
    }
    if (fs.existsSync(targetDist)) {
      for (const existing of walkFiles(targetDist)) {
        const rel = path.relative(targetDist, existing);
        if (rel !== '.gitkeep' && !newRelPaths.has(rel)) {
          replace[existing] = '';
        }
      }
    }
    const overlayPath = path.join(tempDir, 'overlay.json');
    writeFileSync(overlayPath, JSON.stringify({ Replace: replace }, null, 2));
    execFileSync('go', ['build', `-overlay=${overlayPath}`, '-o', binPath, './cmd/wzyrmd'], {
      cwd: REPO_ROOT,
      env: goEnv,
      stdio: 'pipe'
    });
  } else {
    execFileSync('go', ['build', '-o', binPath, './cmd/wzyrmd'], {
      cwd: REPO_ROOT,
      env: goEnv,
      stdio: 'pipe'
    });
  }

  return {
    binary: binPath,
    cleanup() {
      rmSync(tempDir, { recursive: true, force: true });
    }
  };
}

async function waitForThemeApplied(page, slug) {
  await page.waitForFunction(
    (expectedSlug) => {
      const root = document.documentElement;
      const style = document.getElementById('wzyrm-custom-theme');
      return root.dataset.customTheme === expectedSlug && Boolean(style && style.textContent && style.textContent.trim().length > 0);
    },
    slug,
    { timeout: 10000 }
  );
  await page.evaluate(() => document.fonts?.ready);
  await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
}

/**
 * Evaluates live rendered DOM contrast and critical surface geometry in the active view.
 */
async function auditLiveDom(page, viewName) {
  return page.evaluate((view) => {
    const canvas = document.createElement('canvas');
    canvas.width = 1;
    canvas.height = 1;
    const ctx = canvas.getContext('2d', { willReadFrequently: true });

    function parseColor(cssColor) {
      if (!cssColor || cssColor === 'transparent' || cssColor === 'rgba(0, 0, 0, 0)') {
        return { r: 0, g: 0, b: 0, a: 0 };
      }
      ctx.clearRect(0, 0, 1, 1);
      ctx.fillStyle = 'rgba(0,0,0,0)';
      ctx.fillStyle = cssColor;
      ctx.fillRect(0, 0, 1, 1);
      const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data;
      return { r, g, b, a: a / 255 };
    }

    function composite(fg, bg) {
      const outA = fg.a + bg.a * (1 - fg.a);
      if (outA <= 0) return { r: 255, g: 255, b: 255, a: 1 };
      return {
        r: (fg.r * fg.a + bg.r * bg.a * (1 - fg.a)) / outA,
        g: (fg.g * fg.a + bg.g * bg.a * (1 - fg.a)) / outA,
        b: (fg.b * fg.a + bg.b * bg.a * (1 - fg.a)) / outA,
        a: outA
      };
    }

    function lum({ r, g, b }) {
      const lin = (v) => {
        const c = v / 255;
        return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
    }

    function ratio(c1, c2) {
      const l1 = lum(c1);
      const l2 = lum(c2);
      return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
    }

    function effectiveBackground(el) {
      const stack = [];
      let cur = el;
      while (cur && cur.nodeType === 1) {
        const bg = parseColor(getComputedStyle(cur).backgroundColor);
        if (bg.a > 0.004) {
          stack.push(bg);
          if (bg.a >= 0.996) break;
        }
        cur = cur.parentElement;
      }
      let acc = { r: 255, g: 255, b: 255, a: 1 };
      for (let i = stack.length - 1; i >= 0; i--) {
        acc = composite(stack[i], acc);
      }
      return acc;
    }

    function isVisible(el) {
      const rect = el.getBoundingClientRect();
      if (rect.width < 2 || rect.height < 2) return false;
      if (rect.bottom < 0 || rect.top > window.innerHeight || rect.right < 0 || rect.left > window.innerWidth) return false;
      let cur = el;
      while (cur && cur.nodeType === 1) {
        const st = getComputedStyle(cur);
        if (st.display === 'none' || st.visibility === 'hidden' || parseFloat(st.opacity) < 0.05) return false;
        cur = cur.parentElement;
      }
      return true;
    }

    const overlayRoot =
      document.querySelector('[data-wzyrm-part="modal"], [data-wzyrm-part="reader"], [data-wzyrm-part="quick-find"]') ||
      document;
    const candidates = overlayRoot.querySelectorAll(
      'h1, h2, h3, h4, p, button, a, label, code, kbd, th, td, [data-wzyrm-part] span, [role="option"], [role="menuitem"]'
    );
    const samples = [];
    const seen = new Set();

    for (const el of candidates) {
      if (samples.length >= 160) break;
      if (!isVisible(el)) continue;
      // Direct visible text only
      const directText = [...el.childNodes]
        .filter((n) => n.nodeType === 3)
        .map((n) => n.textContent.trim())
        .join(' ')
        .trim();
      if (!directText) continue;
      const st = getComputedStyle(el);
      if (st.color === 'rgba(0, 0, 0, 0)' || st.color === 'transparent') continue;

      const fgRaw = parseColor(st.color);
      const bg = effectiveBackground(el);
      const fg = fgRaw.a < 0.996 ? composite(fgRaw, bg) : fgRaw;
      const fontSize = parseFloat(st.fontSize) || 13;
      const fontWeight = parseInt(st.fontWeight, 10) || 400;
      const isLarge = fontSize >= 24 || (fontSize >= 18.66 && fontWeight >= 700);
      const required = isLarge ? 3.0 : 4.5;
      const actual = Number(ratio(fg, bg).toFixed(3));
      const part = el.closest('[data-wzyrm-part]')?.getAttribute('data-wzyrm-part') || 'document';
      const dedupKey = `${part}|${el.tagName}|${Math.round(fg.r)},${Math.round(fg.g)},${Math.round(fg.b)}|${Math.round(bg.r)},${Math.round(bg.g)},${Math.round(bg.b)}`;
      if (seen.has(dedupKey)) continue;
      seen.add(dedupKey);

      samples.push({
        view,
        part,
        tag: el.tagName.toLowerCase(),
        text: directText.slice(0, 40),
        fontSize: Number(fontSize.toFixed(1)),
        actual,
        required,
        pass: actual >= required
      });
    }

    const partsPresent = {};
    for (const p of ['rail', 'header', 'feed', 'composer', 'status-strip', 'modal', 'quick-find', 'reader', 'semantic-grid', 'audio-browser', 'contact-sheet']) {
      const node = document.querySelector(`[data-wzyrm-part="${p}"]`);
      if (node) {
        const r = node.getBoundingClientRect();
        const st = getComputedStyle(node);
        partsPresent[p] = {
          visible: r.width > 0 && r.height > 0 && st.display !== 'none' && st.visibility !== 'hidden' && parseFloat(st.opacity) > 0.05,
          pointerEvents: st.pointerEvents,
          width: Math.round(r.width),
          height: Math.round(r.height)
        };
      }
    }

    const failures = samples.filter((s) => !s.pass).sort((a, b) => a.actual - b.actual);
    const minRatio = samples.length > 0 ? Math.min(...samples.map((s) => s.actual)) : null;

    return {
      view,
      sampledCount: samples.length,
      failedCount: failures.length,
      minRatio,
      failures: failures.slice(0, 20),
      partsPresent,
      horizontalOverflow: document.documentElement.scrollWidth > window.innerWidth + 2
    };
  }, viewName);
}

/**
 * Stitches labeled screenshots into a single high-resolution contact-sheet.png via Chromium HTML canvas.
 */
async function renderContactSheet(browser, tiles, meta, outPath) {
  const page = await browser.newPage({ viewport: { width: 1400, height: 900 } });
  try {
    const tileData = tiles.map((t) => ({
      label: t.label,
      caption: t.caption,
      ok: t.ok,
      dataUrl: t.file && fs.existsSync(t.file)
        ? 'data:image/png;base64,' + readFileSync(t.file).toString('base64')
        : null
    }));

    const sheetBase64 = await page.evaluate(async ({ tileData, meta }) => {
      const cols = 2;
      const rows = Math.ceil(tileData.length / cols);
      const pad = 28;
      const headerH = 88;
      const tileW = 640;
      const tileH = 410;
      const labelH = 34;
      const gap = 22;

      const width = pad * 2 + cols * tileW + (cols - 1) * gap;
      const height = headerH + pad + rows * (tileH + labelH) + (rows - 1) * gap + pad;

      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext('2d');

      const dark = meta.appearance === 'dark';
      ctx.fillStyle = dark ? '#0e1014' : '#f2f3f6';
      ctx.fillRect(0, 0, width, height);

      // Header bar
      ctx.fillStyle = dark ? '#161920' : '#ffffff';
      ctx.fillRect(0, 0, width, headerH);
      ctx.fillStyle = dark ? 'rgba(255,255,255,0.09)' : '#e2e4ea';
      ctx.fillRect(0, headerH - 1, width, 1);

      // Header title & metadata
      ctx.fillStyle = dark ? '#eef0f5' : '#18181b';
      ctx.font = '600 22px -apple-system, BlinkMacSystemFont, "SF Pro Text", system-ui, sans-serif';
      ctx.fillText(`wzyrm Theme Contact Sheet — ${meta.name} (${meta.slug})`, pad, 38);

      ctx.fillStyle = dark ? '#9ea5b4' : '#52525b';
      ctx.font = '400 13px ui-monospace, "SF Mono", Menlo, monospace';
      const statusText = `appearance: ${meta.appearance}  ·  static: ${meta.staticOk ? 'PASS' : 'FAIL'} (${meta.staticErrors} err / ${meta.staticWarnings} warn)  ·  contrast: ${meta.staticContrast}  ·  live errors: ${meta.liveErrors}`;
      ctx.fillText(statusText, pad, 64);

      // Swatches on header right
      const swatches = meta.swatches || [];
      swatches.forEach((hex, idx) => {
        const sx = width - pad - (swatches.length - idx) * 28 + 6;
        ctx.fillStyle = hex;
        ctx.beginPath();
        ctx.arc(sx, 44, 9, 0, Math.PI * 2);
        ctx.fill();
        ctx.strokeStyle = dark ? 'rgba(255,255,255,0.28)' : 'rgba(0,0,0,0.18)';
        ctx.lineWidth = 1;
        ctx.stroke();
      });

      function loadImage(src) {
        return new Promise((resolve, reject) => {
          const img = new Image();
          img.onload = () => resolve(img);
          img.onerror = reject;
          img.src = src;
        });
      }

      for (let i = 0; i < tileData.length; i++) {
        const tile = tileData[i];
        const col = i % cols;
        const row = Math.floor(i / cols);
        const x = pad + col * (tileW + gap);
        const y = headerH + pad + row * (tileH + labelH + gap);

        // Tile card frame
        ctx.fillStyle = dark ? '#181b22' : '#ffffff';
        ctx.fillRect(x, y, tileW, tileH + labelH);
        ctx.strokeStyle = dark ? 'rgba(255,255,255,0.12)' : '#d8dbe3';
        ctx.lineWidth = 1;
        ctx.strokeRect(x + 0.5, y + 0.5, tileW - 1, tileH + labelH - 1);

        // Label bar
        ctx.fillStyle = dark ? '#eef0f5' : '#18181b';
        ctx.font = '600 13px -apple-system, BlinkMacSystemFont, "SF Pro Text", system-ui, sans-serif';
        ctx.fillText(tile.label, x + 12, y + 22);

        ctx.fillStyle = tile.ok ? (dark ? '#9ea5b4' : '#64646f') : '#dc2626';
        ctx.font = '400 11.5px ui-monospace, "SF Mono", Menlo, monospace';
        const capW = ctx.measureText(tile.caption).width;
        ctx.fillText(tile.caption, x + tileW - 12 - capW, y + 22);

        // Divider under label
        ctx.fillStyle = dark ? 'rgba(255,255,255,0.08)' : '#e7e9ef';
        ctx.fillRect(x + 1, y + labelH - 1, tileW - 2, 1);

        // Screenshot image fitted cleanly into tileW × tileH
        if (tile.dataUrl) {
          const img = await loadImage(tile.dataUrl);
          const scale = Math.min(tileW / img.width, tileH / img.height);
          const dw = img.width * scale;
          const dh = img.height * scale;
          const dx = x + (tileW - dw) / 2;
          const dy = y + labelH + (tileH - dh) / 2;
          ctx.drawImage(img, dx, dy, dw, dh);
        } else {
          ctx.fillStyle = '#dc2626';
          ctx.font = '500 13px ui-monospace, monospace';
          ctx.fillText('Capture failed', x + 20, y + labelH + 40);
        }
      }

      return canvas.toDataURL('image/png').split(',')[1];
    }, { tileData, meta });

    writeFileSync(outPath, Buffer.from(sheetBase64, 'base64'));
  } finally {
    await page.close();
  }
}

export async function runThemePreview(opts) {
  if (!opts.cssFile || !fs.existsSync(opts.cssFile)) {
    throw new Error(`Candidate CSS file not found: ${opts.cssFile || '(none)'}`);
  }

  const rawBuf = readFileSync(opts.cssFile);
  const cssText = rawBuf.toString('utf8');
  const staticReport = validateThemeCss(rawBuf, { file: path.basename(opts.cssFile) });

  const slugFromFile = path
    .basename(opts.cssFile, '.css')
    .toLowerCase()
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48) || 'preview-theme';
  const requestedSlug = opts.slug || slugFromFile;

  const screenshotsDir = path.join(opts.outDir, 'screenshots');
  mkdirSync(screenshotsDir, { recursive: true });

  let tempDaemon = null;
  let hub = null;
  let browser = null;

  const prevDaemonEnv = process.env.WZYRM_TEST_DAEMON;
  try {
    if (opts.daemon) {
      process.env.WZYRM_TEST_DAEMON = opts.daemon;
    } else {
      tempDaemon = buildTempOverlayDaemon();
      process.env.WZYRM_TEST_DAEMON = tempDaemon.binary;
    }

    const { chromium } = loadPlaywright();
    hub = await startHub();
    await seedThemeFixture(hub);

    // Install candidate theme through real POST /api/v1/themes API
    const installResp = await fetch(`${hub.baseURL}/api/v1/themes`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: requestedSlug, css: cssText, replace: true })
    });
    const installBody = await installResp.json().catch(() => ({}));
    if (!installResp.ok) {
      const diag = {
        ok: false,
        stage: 'install',
        status: installResp.status,
        response: installBody,
        staticValidation: staticReport
      };
      writeFileSync(path.join(opts.outDir, 'diagnostics.json'), JSON.stringify(diag, null, 2) + '\n');
      throw new Error(`Hub rejected theme install (${installResp.status}): ${JSON.stringify(installBody)}`);
    }

    const installedSlug = installBody.id || requestedSlug;
    // Activate through real PUT /api/v1/prefs
    const prefResp = await fetch(`${hub.baseURL}/api/v1/prefs`, {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ theme: `custom:${installedSlug}` })
    });
    if (!prefResp.ok) {
      throw new Error(`Hub rejected theme preference update (${prefResp.status}): ${await prefResp.text()}`);
    }

    const executablePath = resolveChromiumPath();
    browser = await chromium.launch({ executablePath });

    const context = await browser.newContext({
      baseURL: hub.baseURL,
      viewport: { width: opts.width, height: opts.height },
      deviceScaleFactor: 1,
      reducedMotion: 'reduce',
      serviceWorkers: 'block'
    });
    await context.addInitScript((origin) => {
      if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
    }, hub.baseURL);

    const consoleErrors = [];
    const pageErrors = [];
    const failedResponses = [];
    const unexpectedExternalRequests = [];

    const page = await context.newPage();
    page.setDefaultTimeout(8000);
    page.on('pageerror', (err) => pageErrors.push(err.message));
    page.on('console', (msg) => {
      if (msg.type() === 'error') consoleErrors.push(msg.text());
    });
    page.on('response', (resp) => {
      if (resp.status() >= 400) {
        failedResponses.push({ status: resp.status(), url: resp.url() });
      }
    });
    await page.route('**/*', (route) => {
      const url = route.request().url();
      if (url.startsWith(hub.baseURL) || url.startsWith('data:') || url.startsWith('blob:') || url.startsWith('about:')) {
        return route.continue();
      }
      if (url.startsWith('https://api.github.com/')) {
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ tag_name: 'v0.0.0', assets: [] })
        });
      }
      unexpectedExternalRequests.push(url);
      return route.abort();
    });

    const viewAudits = [];
    const tiles = [];

    async function captureView(id, label, filename, prepareFn) {
      const filePath = path.join(screenshotsDir, filename);
      const t0 = Date.now();
      try {
        await prepareFn();
        await waitForThemeApplied(page, installedSlug);
        await page.evaluate(async () => {
          const anims = document.getAnimations?.() ?? [];
          await Promise.allSettled(
            anims
              .filter((a) => {
                const eff = a.effect?.getComputedTiming?.();
                return eff && Number.isFinite(eff.iterations) && eff.iterations <= 1;
              })
              .map((a) => a.finished)
          );
          await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
        });
        const audit = await auditLiveDom(page, id);
        await page.screenshot({ path: filePath });
        viewAudits.push({ ...audit, durationMs: Date.now() - t0, screenshot: `screenshots/${filename}`, ok: true });
        const cap = audit.failedCount > 0
          ? `${audit.failedCount} contrast fail (min ${audit.minRatio}:1)`
          : `${audit.sampledCount} nodes OK (min ${audit.minRatio ?? '-'}:1)`;
        tiles.push({ id, label, caption: cap, file: filePath, ok: audit.failedCount === 0 });
      } catch (err) {
        viewAudits.push({ view: id, ok: false, error: err instanceof Error ? err.message : String(err), durationMs: Date.now() - t0 });
        tiles.push({ id, label, caption: 'capture error', file: null, ok: false });
      }
    }

    const rail = page.locator('[data-wzyrm-part="rail"]');

    async function clickChannel(slug) {
      const target = rail.locator(`[data-channel-drop-slug="${slug}"]`);
      await target.waitFor();
      await target.click();
      await page.locator('[data-wzyrm-part="feed"]').waitFor();
    }

    async function ensureViewMode(mode) {
      const btn = page.locator(`.view-switch [data-view-mode="${mode}"]`);
      if (await btn.isVisible().catch(() => false)) {
        const pressed = await btn.getAttribute('aria-pressed');
        if (pressed !== 'true') await btn.click();
      }
    }

    async function closeQuickFind() {
      const qf = page.locator('[data-wzyrm-part="quick-find"]');
      if (!(await qf.isVisible().catch(() => false))) return;
      const closeBtn = qf.locator('button[aria-label="Close Quick Find"]');
      if (await closeBtn.isVisible().catch(() => false)) {
        await closeBtn.click();
      } else {
        const dismiss = page.locator('button[aria-label="Dismiss Quick Find"]');
        if (await dismiss.isVisible().catch(() => false)) {
          await dismiss.click({ force: true });
        } else {
          await page.keyboard.press('Escape');
          await page.keyboard.press('Escape');
        }
      }
      await qf.waitFor({ state: 'detached', timeout: 5000 });
    }

    // 1. Stream (#general)
    await captureView('stream', '1. Stream (#general)', '01-stream.png', async () => {
      await page.goto('/#channel/general');
      await page.locator('[data-wzyrm-part="feed"]').waitFor();
      await ensureViewMode('stream');
      await page.locator('[data-wzyrm-part="card"]').first().waitFor();
    });

    // 2. Sidebar + Symbol Picker over Tinted Rows & Threads
    await captureView('sidebar', '2. Sidebar, Tints & Symbol Picker', '02-sidebar.png', async () => {
      await rail.waitFor();
      const visualRow = rail.locator('[data-channel-drop-slug="visual"]');
      await visualRow.waitFor();
      await visualRow.click({ button: 'right' });
      const symBtn = page.getByRole('menuitem', { name: /Symbol/i });
      if (await symBtn.isVisible().catch(() => false)) {
        await symBtn.click();
      }
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    });
    await page.keyboard.press('Escape').catch(() => {});

    // 3. Grid (#visual + Stack similar)
    await captureView('grid', '3. Media Grid & Stacks (#visual)', '03-grid.png', async () => {
      await clickChannel('visual');
      await ensureViewMode('grid');
      await page.locator('[data-wzyrm-part="contact-sheet"]').waitFor();
      await page.locator('[data-sheet-cell]').first().waitFor();
      const stackBtn = page.getByRole('button', { name: /Stack similar/i });
      if (await stackBtn.isVisible().catch(() => false)) {
        const pressed = await stackBtn.getAttribute('aria-pressed');
        if (pressed !== 'true') await stackBtn.click();
      }
      await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
    });

    // 4. Semantic Grid (#code + Detail Card)
    await captureView('semantic-grid', '4. Semantic Grid & Detail Card', '04-semantic-grid.png', async () => {
      await clickChannel('code');
      await ensureViewMode('semantic');
      await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
      const firstCell = page.locator('[data-semantic-cell]').first();
      await firstCell.waitFor();
      await firstCell.click();
      await page.locator('[data-wzyrm-part="semantic-grid-detail"]').waitFor({ timeout: 4000 }).catch(() => {});
    });

    // 5. Audio Browser
    await captureView('audio', '5. Audio Browser & Waveforms', '05-audio.png', async () => {
      const audioLens = rail.locator('[data-lens="audio"]');
      await audioLens.waitFor();
      await audioLens.click();
      await page.locator('[data-wzyrm-part="audio-browser"]').waitFor();
      await page.locator('[data-audio-row]').first().waitFor();
    });

    // 6. Quick Find
    await captureView('quick-find', '6. Quick Find Overlay', '06-quick-find.png', async () => {
      await clickChannel('general');
      await ensureViewMode('stream');
      await rail.getByRole('button', { name: 'Quick Find', exact: true }).click();
      await page.locator('[data-wzyrm-part="quick-find"]').waitFor();
      const qfInput = page.locator('[data-wzyrm-part="quick-find"] input[role="combobox"]');
      await qfInput.fill('studio');
      await page.locator('[data-wzyrm-part="quick-find"] [role="option"]').first().waitFor();
      await page.locator('[data-wzyrm-part="quick-find"]', { hasText: /Searching/i }).waitFor({ state: 'hidden', timeout: 2500 }).catch(() => {});
    });
    await closeQuickFind();

    // 7. Reader Modal with Inline Transparent SVG Figure
    await captureView('reader', '7. Reader Modal & Inline Figure', '07-reader.png', async () => {
      await clickChannel('general');
      await ensureViewMode('stream');
      await page.locator('[data-wzyrm-part="card"]').first().waitFor();
      const readBtn = page.locator('[data-link-embed] button', { hasText: /^Read$/i }).first();
      await readBtn.waitFor();
      await readBtn.scrollIntoViewIfNeeded().catch(() => {});
      await readBtn.click();
      await page.locator('[data-wzyrm-part="reader"]').waitFor();
    });
    await page.keyboard.press('Escape').catch(() => {});
    await page.locator('[data-wzyrm-part="reader"]').waitFor({ state: 'detached', timeout: 3000 }).catch(() => {});

    // 8. Settings Modal (Appearance)
    await captureView('settings', '8. Settings & Appearance Picker', '08-settings.png', async () => {
      await rail.getByRole('button', { name: 'Settings', exact: true }).click();
      await page.locator('[data-wzyrm-part="modal"][data-wzyrm-kind="settings"], [data-wzyrm-part="modal"]').first().waitFor();
    });

    // Stitch labeled contact-sheet.png via Chromium HTML canvas
    const contactSheetPath = path.join(opts.outDir, 'contact-sheet.png');
    await renderContactSheet(
      browser,
      tiles,
      {
        name: installBody.name || staticReport.meta.name || installedSlug,
        slug: installedSlug,
        appearance: installBody.appearance || staticReport.meta.appearance || 'light',
        swatches: installBody.swatches?.length ? installBody.swatches : staticReport.meta.swatches,
        staticOk: staticReport.ok,
        staticErrors: staticReport.summary.errors,
        staticWarnings: staticReport.summary.warnings,
        staticContrast: `${staticReport.summary.contrastPassed}/${staticReport.summary.contrastTotal}`,
        liveErrors: consoleErrors.length + pageErrors.length + unexpectedExternalRequests.length
      },
      contactSheetPath
    );

    const contrastJson = {
      theme: installedSlug,
      appearance: installBody.appearance || staticReport.meta.appearance,
      static: {
        total: staticReport.summary.contrastTotal,
        passed: staticReport.summary.contrastPassed,
        failed: staticReport.summary.contrastFailed,
        failures: staticReport.contrast.filter((c) => !c.pass),
        checks: staticReport.contrast
      },
      live: {
        views: viewAudits.map((v) => ({
          view: v.view,
          ok: v.ok,
          sampledCount: v.sampledCount ?? 0,
          failedCount: v.failedCount ?? 0,
          minRatio: v.minRatio ?? null,
          failures: v.failures ?? []
        }))
      }
    };

    const diagnosticsJson = {
      ok:
        staticReport.ok &&
        consoleErrors.length === 0 &&
        pageErrors.length === 0 &&
        failedResponses.length === 0 &&
        unexpectedExternalRequests.length === 0 &&
        viewAudits.every((v) => v.ok && (v.failedCount ?? 0) === 0),
      candidate: path.basename(opts.cssFile),
      installed: installBody,
      viewport: { width: opts.width, height: opts.height },
      contactSheet: 'contact-sheet.png',
      staticValidation: {
        ok: staticReport.ok,
        byteLength: staticReport.byteLength,
        summary: staticReport.summary,
        errors: staticReport.errors,
        warnings: staticReport.warnings
      },
      runtime: {
        consoleErrors,
        pageErrors,
        failedResponses,
        unexpectedExternalRequests,
        views: viewAudits
      }
    };

    writeFileSync(path.join(opts.outDir, 'contrast.json'), JSON.stringify(contrastJson, null, 2) + '\n');
    writeFileSync(path.join(opts.outDir, 'diagnostics.json'), JSON.stringify(diagnosticsJson, null, 2) + '\n');

    return diagnosticsJson;
  } finally {
    await browser?.close().catch(() => {});
    await hub?.close().catch(() => {});
    tempDaemon?.cleanup();
    if (prevDaemonEnv === undefined) delete process.env.WZYRM_TEST_DAEMON;
    else process.env.WZYRM_TEST_DAEMON = prevDaemonEnv;
  }
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (!opts.cssFile) {
    console.error('Usage: node ui/scripts/theme-preview.mjs <candidate.css> [--out ./theme-review] [--daemon /path/to/wzyrmd] [--slug slug] [--viewport 1280x820] [--json]');
    process.exit(2);
  }
  const result = await runThemePreview(opts);
  if (opts.json) {
    console.log(JSON.stringify(result, null, 2));
  } else {
    const captured = result.runtime.views.filter((v) => v.ok).length;
    console.log(
      `[${result.ok ? 'PASS' : 'WARN'}] Preview rendered to ${opts.outDir}\n` +
        `  contact sheet: ${path.join(opts.outDir, 'contact-sheet.png')}\n` +
        `  views captured: ${captured}/${result.runtime.views.length}\n` +
        `  static validation: ${result.staticValidation.ok ? 'PASS' : 'FAIL'} (${result.staticValidation.summary.errors} errors, ${result.staticValidation.summary.warnings} warnings)\n` +
        `  runtime errors: console=${result.runtime.consoleErrors.length}, page=${result.runtime.pageErrors.length}, externalRequests=${result.runtime.unexpectedExternalRequests.length}`
    );
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((err) => {
    console.error(err instanceof Error ? err.message : String(err));
    process.exit(1);
  });
}
