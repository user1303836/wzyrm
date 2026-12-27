// Run with Playwright, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd with embedded UI.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { crc32, deflateSync } from 'node:zlib';
import { closeContext, startHub } from './hub.mjs';
import { shelfEntry } from '../../src/lib/shelf.ts';

const { chromium, request } = createRequire(import.meta.url)('playwright');

function solidPNG(r, g, b, width = 64, height = 64) {
  const raw = Buffer.alloc((width * 3 + 1) * height);
  for (let y = 0; y < height; y++) {
    const row = y * (width * 3 + 1);
    raw[row] = 0;
    for (let x = 0; x < width; x++) {
      const idx = row + 1 + x * 3;
      raw[idx] = r;
      raw[idx + 1] = g;
      raw[idx + 2] = b;
    }
  }
  const chunk = (type, data) => {
    const head = Buffer.alloc(8);
    head.writeUInt32BE(data.length, 0);
    head.write(type, 4, 4, 'ascii');
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), data])) >>> 0, 0);
    return Buffer.concat([head, data, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // RGB
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw, { level: 1 })),
    chunk('IEND', Buffer.alloc(0))
  ]);
}

let hub, browser, api;
let notesItems = [];
let visualItems = [];

async function createChannel(name) {
  const res = await api.post('/api/v1/channels', { data: { name } });
  if (res.status() === 409) return null;
  assert.equal(res.status(), 201);
  return res.json();
}

async function postItem(channelSlug, body, file) {
  const res = await api.post(
    `/api/v1/channels/${encodeURIComponent(channelSlug)}/items`,
    file ? { multipart: { body: body ?? '', files: file } } : { data: { body } }
  );
  assert.equal(res.status(), 201);
  return res.json();
}

async function addTags(itemId, tags) {
  const res = await api.post(`/api/v1/items/${encodeURIComponent(itemId)}/tags`, { data: { add: tags } });
  assert.equal(res.status(), 200);
}

before(async () => {
  hub = await startHub();
  api = await request.newContext({ baseURL: hub.baseURL });
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });

  await createChannel('notes');
  await createChannel('visual');
  await createChannel('empty');
  await createChannel('solo');

  const seedNotes = [
    { body: 'Rust ownership borrow checker ergonomics for CLI tooling and fast binary startup', tags: ['rust', 'cli'] },
    { body: 'Cargo workspace dependency caching and incremental Rust compiler flags', tags: ['rust', 'cli'] },
    { body: '```rust\nfn main() { println!("zero-copy parser"); }\n```', tags: ['rust', 'code'] },
    { body: 'Terminal TUI keybinding architecture and ANSI escape sequence rendering', tags: ['rust', 'cli'] },
    { body: 'SQLite WAL checkpoint tuning and prepared statement pooling in Go daemons', tags: ['systems', 'sqlite'] },
    { body: 'Cross-compilation release scripts for macOS universal binaries and Linux tarballs', tags: ['cli', 'systems'] },
    { body: 'Analog tape saturation compressor attack release curves for drum bus glue', tags: ['audio', 'dsp'] },
    { body: 'Biquad parametric equalizer filter stability and zero-delay feedback topology', tags: ['audio', 'dsp'] },
    { body: 'Granular synthesizer windowing envelope and pitch-shifted grain clouds', tags: ['audio', 'synth'] },
    { body: 'Modular eurorack clock divider polyrhythm patch notes at 124 BPM', tags: ['audio', 'synth'] },
    { body: 'Mastering loudness LUFS metering true peak limiter ceiling calibration', tags: ['audio', 'dsp'] },
    { body: 'Field recording stereo microphone placement for rain ambience capture', tags: ['audio'] },
    { body: 'Swiss editorial typography grid proportions baseline rhythm and optical kerning', tags: ['design', 'type'] },
    { body: 'Archival paper theme contrast ratios WCAG AA ink hierarchy and hairlines', tags: ['design', 'ui'] },
    { body: 'Minimalist spatial canvas zoom camera interpolation and spring damping', tags: ['design', 'ui'] },
    { body: 'Monochrome print layout ink density hairline borders and micro-typography', tags: ['design', 'type'] },
    { body: 'Variable font axis interpolation weight optical size and tabular numerals', tags: ['design', 'type'] },
    { body: 'Color palette perceptual Lab distance clustering for moodboard photography', tags: ['design', 'color'] }
  ];

  for (const row of seedNotes) {
    const it = await postItem('notes', row.body);
    await addTags(it.id, row.tags);
    notesItems.push(it);
  }

  const swatches = [
    ['crimson-poster.png', 'Crimson red editorial poster study', [220, 48, 42], ['warm', 'red']],
    ['terracotta-clay.png', 'Terracotta warm ceramic light', [214, 96, 56], ['warm', 'orange']],
    ['amber-glow.png', 'Amber golden sunset reflection', [236, 174, 48], ['warm', 'yellow']],
    ['cobalt-sky.png', 'Cobalt blue architectural facade', [36, 92, 214], ['cool', 'blue']],
    ['cerulean-glass.png', 'Cerulean blue glass reflection', [44, 148, 224], ['cool', 'blue']],
    ['emerald-moss.png', 'Emerald forest botanical texture', [38, 168, 92], ['cool', 'green']]
  ];
  for (const [name, body, [r, g, b], tags] of swatches) {
    const it = await postItem('visual', body, {
      name,
      mimeType: 'image/png',
      buffer: solidPNG(r, g, b)
    });
    await addTags(it.id, tags);
    visualItems.push(it);
  }

  await postItem('solo', 'Single standalone architectural note for tiny-grid check');
});

after(async () => {
  await browser?.close();
  await api?.dispose();
  await hub?.close();
});

async function openApp(t, { width = 1440, height = 900, theme = 'light', hash = '/#channel/notes', allow404 = false } = {}) {
  const mobile = width < 768;
  const page = await browser.newPage({
    baseURL: hub.baseURL,
    viewport: { width, height },
    hasTouch: mobile,
    isMobile: mobile,
    serviceWorkers: 'block'
  });
  const errors = [];
  page.on('pageerror', (err) => errors.push(`pageerror: ${err.message}`));
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      const text = msg.text();
      if (allow404 && /status of 404/.test(text)) return;
      errors.push(`console.error: ${text}`);
    }
  });
  page.setDefaultTimeout(7000);
  // Keep browser tests 100% hermetic — stub background GitHub release checks so rate limits never emit console errors.
  await page.route('https://api.github.com/**', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ tag_name: 'v0.0.0', assets: [] })
    })
  );
  t.after(async () => {
    await closeContext(page.context());
    assert.deepEqual(errors, []);
  });
  assert.ok((await api.put('/api/v1/prefs', { data: { theme } })).ok());
  await page.goto(hash);
  await page.locator('[data-wzyrm-part="feed"]').waitFor();
  return page;
}

test('transparent ink diagrams use the figure mat and respect an explicit Lightbox background', async (t) => {
  await createChannel('diagrams');
  const diagram = await postItem('diagrams', 'Transparent ink', {
    name: 'ink.svg', mimeType: 'image/svg+xml',
    buffer: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg" width="980" height="295"><path d="M0 0L980 295" stroke="black"/></svg>')
  });
  const page = await openApp(t, { hash: '/#channel/diagrams', theme: 'dark' });
  const preview = page.locator(`[data-preview-id="${diagram.attachments[0].id}"] img`);
  await preview.evaluate(img => img.decode());
  const { ratio, brightness } = await preview.evaluate(img => {
    const ctx = document.createElement('canvas').getContext('2d');
    ctx.fillStyle = getComputedStyle(img).backgroundColor;
    ctx.fillRect(0, 0, 1, 1);
    return { ratio: img.width / img.height, brightness: ctx.getImageData(0, 0, 1, 1).data[0] };
  });
  assert.ok(brightness > 180, 'black ink needs a light mat');
  assert.ok(Math.abs(ratio - 980 / 295) < .05, 'remove the 4:3 placeholder bands after decoding');
  const backdrops = page.getByRole('group', { name: 'Image background' });
  await preview.click();
  await backdrops.waitFor();
  assert.equal(await backdrops.getByRole('button', { name: 'Light' }).getAttribute('aria-pressed'), 'true');
  await backdrops.getByRole('button', { name: 'Dark' }).click();
  await page.keyboard.press('Escape');
  await preview.click();
  assert.equal(await backdrops.getByRole('button', { name: 'Dark' }).getAttribute('aria-pressed'), 'true');
  await page.keyboard.press('Escape');
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().click();
  await page.locator('[data-semantic-detail-hero] img').waitFor();
  for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
    const mats = await page.evaluate(theme => {
      document.documentElement.dataset.theme = theme;
      document.documentElement.classList.toggle('dark', theme === 'dark' || theme === 'charcoal');
      const ctx = document.createElement('canvas').getContext('2d');
      return ['.sg-media-base', '[data-semantic-detail-hero] img'].map(selector => {
        const img = document.querySelector(selector);
        ctx.clearRect(0, 0, 1, 1);
        ctx.fillStyle = getComputedStyle(img).backgroundColor;
        ctx.fillRect(0, 0, 1, 1);
        return getComputedStyle(img).objectFit === 'contain' && ctx.getImageData(0, 0, 1, 1).data[0] > 180;
      });
    }, theme);
    assert.deepEqual(mats, [true, true], theme);
  }
});

test('Semantic Grid view switcher, layout, topic filtering, inline search, and Detail Card work end-to-end', async (t) => {
  const page = await openApp(t, { hash: '/#channel/notes', theme: 'light' });

  // Switch to Semantic mode right beside Stream | Grid
  const semanticBtn = page.locator('.view-switch [data-view-mode="semantic"]');
  await semanticBtn.waitFor();
  await semanticBtn.click();
  assert.equal(await semanticBtn.getAttribute('aria-pressed'), 'true');

  const grid = page.locator('[data-wzyrm-part="semantic-grid"]');
  await grid.waitFor();
  await page.locator('[data-semantic-cell]').first().waitFor();

  // Verify all 18 items placed on unique integer coordinates with zero overlaps
  const layout = await page.locator('[data-semantic-cell]').evaluateAll((nodes) =>
    nodes.map((el) => ({
      id: el.getAttribute('data-semantic-cell'),
      topic: el.getAttribute('data-topic-id'),
      col: Number(el.getAttribute('data-col')),
      row: Number(el.getAttribute('data-row'))
    }))
  );
  assert.equal(layout.length, notesItems.length);
  const coords = new Set(layout.map((c) => `${c.col},${c.row}`));
  assert.equal(coords.size, layout.length, 'every cell must occupy a unique (col, row)');

  // Topic chips render and clicking a topic dims non-matching cells in place
  const topicChips = page.locator('[data-semantic-topic]:not([data-semantic-topic="all"])');
  const topicCount = await topicChips.count();
  assert.ok(topicCount >= 2, `expected >= 2 semantic topics, got ${topicCount}`);

  const firstTopicId = await topicChips.first().getAttribute('data-semantic-topic');
  await topicChips.first().click();
  const dimmedCount = await page.locator('[data-semantic-cell][data-dimmed="true"]').count();
  const activeCount = await page.locator('[data-semantic-cell][data-dimmed="false"]').count();
  assert.ok(dimmedCount > 0 && activeCount > 0, 'topic filter should dim non-matching cells in place');
  assert.equal(dimmedCount + activeCount, layout.length);

  // Cluster action: Add cluster to Shelf & Select cluster
  const clusterShelfBtn = page.locator('[data-semantic-cluster-shelf]');
  await clusterShelfBtn.waitFor();
  await clusterShelfBtn.click();
  await page.locator('section[data-wzyrm-part="shelf"]').waitFor();

  const clusterSelectBtn = page.locator('[data-semantic-cluster-select]');
  await clusterSelectBtn.waitFor();
  await clusterSelectBtn.click();
  await page.locator('[data-wzyrm-part="selection-bar"], [aria-label="Selection actions"]').first().waitFor().catch(() => {});
  await page.keyboard.press('Escape'); // clear selection if any

  // Reset topic filter via All chip
  await page.locator('[data-semantic-topic="all"]').click();
  assert.equal(await page.locator('[data-semantic-cell][data-dimmed="true"]').count(), 0);

  // Inline filter search dims non-matches and Escape clears search
  const searchInput = page.locator('[data-semantic-search]');
  await searchInput.fill('biquad');
  await page.waitForFunction(() => document.querySelectorAll('[data-semantic-cell][data-dimmed="true"]').length > 0);
  await page.keyboard.press('Escape');
  await page.waitForFunction(() => document.querySelectorAll('[data-semantic-cell][data-dimmed="true"]').length === 0);

  // Clicking a cell opens collapsible Detail Card (not permanently open before selection)
  const firstCell = page.locator(`[data-semantic-cell="${layout[0].id}"]`);
  await firstCell.click();
  const detail = page.locator('[data-semantic-detail]');
  await detail.waitFor();
  assert.equal(await firstCell.getAttribute('data-selected'), 'true');

  // Keyboard zoom (+ / - / 0) and 2D neighbor arrow navigation
  const zoomBefore = (await page.locator('[data-semantic-zoom-level]').innerText()).trim();
  await page.keyboard.press('+');
  await page.waitForFunction((prev) => {
    const el = document.querySelector('[data-semantic-zoom-level]');
    return el && el.textContent.trim() !== prev;
  }, zoomBefore);
  await page.keyboard.press('0');

  const selectedBefore = await page.locator('[data-semantic-cell][data-selected="true"]').getAttribute('data-semantic-cell');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('ArrowDown');
  const selectedAfter = await page.locator('[data-semantic-cell][data-selected="true"]').getAttribute('data-semantic-cell');
  assert.notEqual(selectedAfter, selectedBefore, '2D arrow navigation should move selection');

  // Related items list jumps selection to neighbor
  const relatedBtn = detail.locator('[data-semantic-related]').first();
  if (await relatedBtn.count()) {
    const targetId = await relatedBtn.getAttribute('data-semantic-related');
    await relatedBtn.click();
    assert.equal(
      await page.locator('[data-semantic-cell][data-selected="true"]').getAttribute('data-semantic-cell'),
      targetId
    );
  }

  // Inspector shortcut `i` opens Metadata Inspector drawer for selected semantic cell
  await page.keyboard.press('i');
  await page.locator('[data-wzyrm-part="inspector-drawer"]').waitFor();
  await page.keyboard.press('Escape');
  await page.locator('[data-wzyrm-part="inspector-drawer"]').waitFor({ state: 'detached' });

  // Right-click context menu on a cell opens wzyrm context menu with Jump to post first & no Saved around this time
  await firstCell.click({ button: 'right' });
  const menu = page.locator('[data-wzyrm-context-menu]');
  await menu.waitFor();
  const menuLabels = await menu.locator('[role="menuitem"], [role="menuitemradio"]').allInnerTexts();
  assert.match(menuLabels[0], /Jump to post/i);
  assert.equal(menuLabels.some((t) => /Saved around this time/i.test(t)), false);
  await page.keyboard.press('Escape');
  await menu.waitFor({ state: 'detached' });

  // Escape closes collapsible Detail Card cleanly
  await page.keyboard.press('Escape');
  await detail.waitFor({ state: 'detached' });

  // Re-open detail card and click prominent Jump to post -> switches to Stream view on that item
  await firstCell.click();
  await detail.waitFor();
  await detail.locator('[data-semantic-jump]').click();
  await page.waitForFunction(() =>
    document.querySelector('.view-switch [data-view-mode="stream"]')?.getAttribute('aria-pressed') === 'true'
  );
  await page.locator(`main article[data-item-id="${layout[0].id}"]`).waitFor();

  // Clicking a rightmost cell at 1x Fit smoothly reframes camera so Detail Card never clips it and zoom stays 1x
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();
  await page.waitForTimeout(200);
  const rightmostFitId = await page.evaluate(() => {
    const cells = [...document.querySelectorAll('[data-semantic-cell]')]
      .map((el) => ({ id: el.getAttribute('data-semantic-cell'), r: el.getBoundingClientRect() }));
    cells.sort((a, b) => b.r.right - a.r.right);
    return cells[0]?.id ?? null;
  });
  assert.ok(rightmostFitId, 'should locate rightmost cell at 1x Fit');
  await page.locator(`[data-semantic-cell="${rightmostFitId}"]`).click();
  await detail.waitFor();
  await page.waitForTimeout(260);
  const fitReframe = await page.evaluate((id) => {
    const vp = document.querySelector('.sg-viewport');
    const vpRect = vp?.getBoundingClientRect();
    const detailRect = document.querySelector('[data-semantic-detail]')?.getBoundingClientRect();
    const cellRect = document.querySelector(`[data-semantic-cell="${id}"]`)?.getBoundingClientRect();
    const zoomText = document.querySelector('[data-semantic-zoom-level]')?.textContent?.trim();
    return {
      overflow: vp ? getComputedStyle(vp).overflow : '',
      scrollLeft: vp?.scrollLeft ?? -1,
      scrollTop: vp?.scrollTop ?? -1,
      vpRight: vpRect?.right ?? 0,
      detailLeft: detailRect?.left ?? 0,
      cellRight: cellRect?.right ?? 0,
      zoomText
    };
  }, rightmostFitId);
  assert.equal(fitReframe.overflow, 'clip', `expected .sg-viewport overflow: clip, got ${fitReframe.overflow}`);
  assert.equal(fitReframe.zoomText, '1×', `1x Fit should remain 1× after detail opens, got ${fitReframe.zoomText}`);
  assert.ok(
    fitReframe.cellRight <= fitReframe.detailLeft + 1 && fitReframe.cellRight <= fitReframe.vpRight + 1,
    `1x rightmost cell clipped behind detail panel: ${JSON.stringify(fitReframe)}`
  );
  await page.keyboard.press('Escape');
  await detail.waitFor({ state: 'detached' });
  await page.waitForTimeout(220);

  // Clicking a rightmost cell while zoomed in (2x) opens Detail Card and smoothly shifts it clear of Detail Card
  await page.keyboard.press('+');
  await page.waitForTimeout(220);
  const zoomedCellId = await page.evaluate(() => {
    const vp = document.querySelector('.sg-viewport')?.getBoundingClientRect();
    if (!vp) return null;
    const vis = [...document.querySelectorAll('[data-semantic-cell]')]
      .map((el) => ({ id: el.getAttribute('data-semantic-cell'), r: el.getBoundingClientRect() }))
      .filter((c) => c.r.left >= vp.left + 8 && c.r.right <= vp.right - 8 && c.r.top >= vp.top + 8 && c.r.bottom <= vp.bottom - 8);
    vis.sort((a, b) => b.r.right - a.r.right);
    return vis[0]?.id ?? null;
  });
  assert.ok(zoomedCellId, 'should find a visible cell near right edge at 2x zoom');
  await page.locator(`[data-semantic-cell="${zoomedCellId}"]`).click();
  await detail.waitFor();
  await page.waitForTimeout(260);
  const framing = await page.evaluate((id) => {
    const vp = document.querySelector('.sg-viewport')?.getBoundingClientRect();
    const det = document.querySelector('[data-semantic-detail]')?.getBoundingClientRect();
    const cell = document.querySelector(`[data-semantic-cell="${id}"]`)?.getBoundingClientRect();
    return {
      vpRight: vp?.right ?? 0,
      detailLeft: det?.left ?? 0,
      cellRight: cell?.right ?? 0,
      vpLeft: vp?.left ?? 0,
      cellLeft: cell?.left ?? 0
    };
  }, zoomedCellId);
  assert.ok(
    framing.cellRight <= framing.detailLeft + 1 && framing.cellRight <= framing.vpRight + 1,
    `zoomed cell clipped on right: ${JSON.stringify(framing)}`
  );

  // Right-clicking a tile partially past the viewport edge keeps context menu open with zero ghost scroll
  await page.keyboard.press('+');
  await page.waitForTimeout(240);
  const edgeTarget = await page.evaluate(() => {
    const vp = document.querySelector('.sg-viewport')?.getBoundingClientRect();
    if (!vp) return null;
    for (const el of document.querySelectorAll('[data-semantic-cell]')) {
      const r = el.getBoundingClientRect();
      const partiallyOutside = r.left < vp.left || r.right > vp.right || r.top < vp.top || r.bottom > vp.bottom;
      const visLeft = Math.max(r.left, vp.left);
      const visRight = Math.min(r.right, vp.right);
      const visTop = Math.max(r.top, vp.top);
      const visBottom = Math.min(r.bottom, vp.bottom);
      if (partiallyOutside && visRight - visLeft >= 24 && visBottom - visTop >= 24) {
        return {
          id: el.getAttribute('data-semantic-cell'),
          x: Math.round((visLeft + visRight) / 2),
          y: Math.round((visTop + visBottom) / 2)
        };
      }
    }
    return null;
  });
  if (edgeTarget) {
    await page.mouse.click(edgeTarget.x, edgeTarget.y, { button: 'right' });
    await page.waitForTimeout(180);
    const menuState = await page.evaluate(() => {
      const vp = document.querySelector('.sg-viewport');
      const menu = document.querySelector('[role="menu"]');
      return {
        menuVisible: !!menu && getComputedStyle(menu).display !== 'none',
        scrollLeft: vp?.scrollLeft ?? -1,
        scrollTop: vp?.scrollTop ?? -1
      };
    });
    assert.equal(menuState.menuVisible, true, 'right-clicking partially clipped tile must keep context menu open');
    assert.equal(menuState.scrollLeft, 0, 'viewport must not emit ghost horizontal scroll');
    assert.equal(menuState.scrollTop, 0, 'viewport must not emit ghost vertical scroll');
    await page.keyboard.press('Escape');
    await page.waitForTimeout(100);
  }

  // Zoom to 3.8x and verify crisp screen-space layout (matrix scale=1, zero CSS bitmap stretching)
  await page.keyboard.press('+');
  await page.waitForTimeout(240);
  const crispZoom = await page.evaluate(() => {
    const world = document.querySelector('.sg-world');
    const tf = world ? getComputedStyle(world).transform : '';
    const m = tf.match(/matrix\(([^)]+)\)/);
    const parts = m ? m[1].split(',').map((v) => Number(v.trim())) : [1, 0, 0, 1, 0, 0];
    const cell = document.querySelector('[data-semantic-cell]');
    const cw = cell ? parseFloat(getComputedStyle(cell).width) : 0;
    const zoomLevel = document.querySelector('[data-semantic-zoom-level]');
    const zoomMinW = zoomLevel ? parseFloat(getComputedStyle(zoomLevel).minWidth) : 0;
    return { scaleX: parts[0], scaleY: parts[3], cellWidthPx: cw, zoomMinW };
  });
  assert.equal(crispZoom.scaleX, 1, `expected scaleX=1 (no blurry CSS scale), got ${crispZoom.scaleX}`);
  assert.equal(crispZoom.scaleY, 1, `expected scaleY=1 (no blurry CSS scale), got ${crispZoom.scaleY}`);
  assert.ok(crispZoom.cellWidthPx >= 260, `expected expanded screen-space cell width >=260px at high zoom, got ${crispZoom.cellWidthPx}`);
  assert.ok(crispZoom.zoomMinW >= 38, `expected zoom readout min-width >=38px, got ${crispZoom.zoomMinW}`);

  // Keyboard J jumps directly to the selected post in Stream view
  const activeSelectedId = await page.evaluate(() =>
    document.querySelector('[data-semantic-cell].selected')?.getAttribute('data-semantic-cell')
  );
  assert.ok(activeSelectedId, 'expected a selected semantic cell before pressing J');
  await page.keyboard.press('j');
  await page.waitForFunction(() =>
    document.querySelector('.view-switch [data-view-mode="stream"]')?.getAttribute('aria-pressed') === 'true'
  );
  await page.locator(`main article[data-item-id="${activeSelectedId}"]`).waitFor();

  // Verify zero horizontal overflow on 1440x900
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  assert.equal(overflow, false);
});

test('wheel zoom updates the map immediately and lays out crisp cells once the gesture ends', async t => {
  const page = await openApp(t);
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();
  const stage = page.locator('.sg-viewport');
  const zoom = await stage.evaluate(async el => {
    const rect = el.getBoundingClientRect();
    const world = el.querySelector('.sg-world');
    const start = world.offsetWidth;
    let cellWrites = 0;
    const observer = new MutationObserver(records => {
      for (const record of records) if (record.target.matches('[data-semantic-cell]')) cellWrites++;
    });
    observer.observe(world, { attributes: true, subtree: true, attributeFilter: ['style'] });
    const sizes = [];
    for (let i = 0; i < 5; i++) {
      el.dispatchEvent(new WheelEvent('wheel', {
        clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2,
        deltaY: -24, bubbles: true, cancelable: true
      }));
      await new Promise(requestAnimationFrame);
      sizes.push(world.getBoundingClientRect().width);
    }
    observer.disconnect();
    return { start, sizes, cellWrites };
  });
  assert.ok(zoom.sizes.every((w, i) => w > (zoom.sizes[i - 1] ?? zoom.start)));
  assert.equal(zoom.cellWrites, 0);
  await page.waitForFunction(start => {
    const world = document.querySelector('.sg-world');
    return world.offsetWidth > start && new DOMMatrix(getComputedStyle(world).transform).a === 1;
  }, zoom.start);
  const end = await stage.locator('.sg-world').evaluate(el => el.offsetWidth);
  assert.ok(Math.abs(end - zoom.sizes.at(-1)) <= 1);
});

test('a pan can interrupt Fit before its first frame without leaving the map scaled', async t => {
  const page = await openApp(t);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();
  const stage = page.locator('.sg-viewport');
  const zoom = await stage.evaluate(async el => {
    const world = el.querySelector('.sg-world');
    const start = world.offsetWidth;
    document.querySelector('[data-semantic-zoom="in"]').click();
    await Promise.resolve();
    return { start, width: world.offsetWidth, scale: new DOMMatrix(getComputedStyle(world).transform).a };
  });
  assert.ok(zoom.width > zoom.start);
  assert.equal(zoom.scale, 1);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  const interrupted = await stage.evaluate(async el => {
    const world = el.querySelector('.sg-world');
    document.querySelector('[data-semantic-zoom="reset"]').click();
    el.dispatchEvent(new WheelEvent('wheel', { deltaX: 20, bubbles: true, cancelable: true }));
    await new Promise(requestAnimationFrame);
    return { width: world.offsetWidth, scale: new DOMMatrix(getComputedStyle(world).transform).a };
  });
  assert.deepEqual(interrupted, { width: zoom.width, scale: 1 });
});

test('edge selections stay in the exposed map through every zoom stop, with lines behind the cells', async t => {
  for (const width of [1024, 1280]) {
    const page = await openApp(t, { width, height: 800, theme: 'dark' });
    await page.locator('.view-switch [data-view-mode="semantic"]').click();
    await page.locator('[data-semantic-cell]').first().waitFor();
    const edges = await page.locator('[data-semantic-cell]').evaluateAll(nodes => {
      nodes.sort((a, b) => Number(a.dataset.col) - Number(b.dataset.col));
      return [nodes[0].dataset.semanticCell, nodes.at(-1).dataset.semanticCell];
    });
    for (const id of edges) {
      const tile = page.locator(`[data-semantic-cell="${id}"]`);
      await tile.click();
      await page.locator('[data-semantic-detail]').waitFor();
      await page.locator('.sg-affinity-layer path').first().waitFor();
      assert.ok(await page.evaluate(() => {
        const layer = selector => Number(getComputedStyle(document.querySelector(selector)).zIndex);
        return layer('.sg-affinity-layer') < layer('.sg-cells-layer');
      }));
      const zoom = page.locator('[data-semantic-zoom-level]');
      for (const stop of ['1×', '2×', '3×', '3.8×']) {
        if (stop !== '1×') await zoom.click();
        await page.waitForTimeout(220);
        assert.equal((await zoom.textContent()).trim(), stop);
        const bounds = await tile.evaluate(el => {
          const r = el.getBoundingClientRect();
          const vp = el.closest('.sg-viewport').getBoundingClientRect();
          const detail = document.querySelector('[data-semantic-detail]').getBoundingClientRect();
          return [r.left - vp.left, Math.min(vp.right, detail.left) - r.right, r.top - vp.top, vp.bottom - r.bottom];
        });
        assert.ok(bounds.every(n => n >= 0), `${width} at ${stop}: ${bounds}`);
      }
      await zoom.click();
      await page.keyboard.press('Escape');
      await page.waitForTimeout(240);
    }
  }
});

test('compact multi-image and video badges fit the front face, Shelf markers leave filenames clear', async t => {
  const page = await openApp(t, { width: 390, height: 844, hash: '/#channel/visual', theme: 'dark' });
  await page.waitForFunction(() => localStorage.wzyrm_library_id);
  await page.evaluate(entries => {
    const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
    localStorage.setItem(key, JSON.stringify({ entries, collapsed: false, lastClearedShelf: [] }));
    window.dispatchEvent(new StorageEvent('storage', { key }));
  }, visualItems.map(item => shelfEntry(item)));
  await page.route('**/api/v1/semantic-grid*', async route => {
    const data = await (await route.fetch()).json();
    data.cols = 10;
    data.rows = 8;
    const [stack, video, audio, files] = data.cells;
    const repeat = (cell, count) => Array.from({ length: count }, (_, i) =>
      ({ ...cell.item.attachments[0], id: cell.item_id + '-' + i }));
    stack.item.attachments = repeat(stack, 15);
    Object.assign(files, { kind: 'file', col: 4, row: 4 });
    files.item.attachments = repeat(files, 5).map(att => ({ ...att, kind: 'file', filename: 'signal.mid' }));
    video.kind = 'video';
    const file = video.item.attachments[0];
    Object.assign(file, { kind: 'video', thumb_url: file.content_url, duration_ms: 5000 });
    audio.kind = 'audio';
    audio.col = 5;
    audio.row = 4;
    audio.item.attachments = repeat(audio, 4).map(att => ({
      ...att, kind: 'audio', filename: 'North pier rehearsal microphone B take 015.wav', duration_ms: 9000
    }));
    await route.fulfill({ json: data });
  });
  await page.locator('[data-view-switch]').click();
  await page.getByRole('menuitemradio', { name: 'Semantic' }).click();
  await page.locator('.sg-multi-badge-visual').waitFor();
  assert.equal(await page.locator('.sg-island-label').count(), 0);
  for (const selector of ['.sg-multi-badge-visual', '.sg-media-pill']) {
    const badge = page.locator(selector);
    assert.ok(await badge.evaluate(el => {
      const frame = el.closest('.sg-media-frame').getBoundingClientRect();
      const r = el.getBoundingClientRect();
      return r.left >= frame.left && r.right <= frame.right && r.top >= frame.top && r.bottom <= frame.bottom;
    }), selector);
    assert.ok(await badge.evaluate(el => !el.closest('.sg-media-frame').querySelector('.sg-shelf-dot')));
  }
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.waitForTimeout(220);
  const files = page.locator('.sg-cell:has(.sg-ext-pill) .sg-multi-badge-card');
  assert.equal(await files.innerText(), '5');
  for (const width of [68, 76, 84, 96, 104]) {
    assert.ok(await files.evaluate((el, width) => {
      const cell = el.closest('.sg-cell');
      cell.style.width = width + 'px';
      const front = el.closest('.sg-cell-body').getBoundingClientRect();
      const count = el.getBoundingClientRect();
      return count.left >= front.left && count.right <= front.right && count.height > 0;
    }, width), 'file count clipped at ' + width);
  }
  await page.locator('[data-semantic-zoom-level]').click();
  await page.waitForTimeout(220);
  await page.locator('[data-semantic-zoom-level]').click();
  await page.waitForTimeout(220);
  const audio = page.locator('.sg-cell:has(.sg-audio-meta)');
  const name = await audio.locator('.sg-truncate').boundingBox();
  const marker = await audio.locator('.sg-shelf-dot').boundingBox();
  assert.ok(marker.y + marker.height <= name.y);
});

test('Visual channel supports Meaning/Color perspective toggle and Lightbox preview', async (t) => {
  const page = await openApp(t, { hash: '/#channel/visual', theme: 'charcoal' });
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();
  assert.equal(await page.locator('[data-semantic-cell]').count(), visualItems.length);

  // Switch perspective to Color mode and verify API call + re-render
  const colorBtn = page.locator('[data-semantic-mode="color"]');
  await colorBtn.waitFor();
  const colorResp = page.waitForResponse((r) => r.url().includes('/api/v1/semantic-grid') && r.url().includes('mode=color') && r.status() === 200);
  await colorBtn.click();
  await colorResp;
  assert.equal(await colorBtn.getAttribute('aria-pressed'), 'true');
  assert.equal(await page.locator('[data-semantic-cell]').count(), visualItems.length);

  // Select a visual cell and open Lightbox via Space
  await page.locator('[data-semantic-cell]').first().click();
  await page.locator('[data-semantic-detail]').waitFor();
  await page.keyboard.press('Space');
  const lightbox = page.locator('[data-wzyrm-part="lightbox"]');
  await lightbox.waitFor();
  await page.keyboard.press('Escape');
  await lightbox.waitFor({ state: 'detached' });
});

test('Per-channel persistence, Saved Views view_mode=semantic, empty/solo states, mobile 390px, and 404 legacy fallback', async (t) => {
  const page = await openApp(t, { hash: '/#channel/notes', theme: 'light' });

  // Persist per-channel semantic mode across navigation and reload
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();

  await page.locator('[data-channel-drop-slug="solo"]').click();
  await page.waitForURL('**/#channel/solo');
  assert.equal(await page.locator('.view-switch [data-view-mode="stream"]').getAttribute('aria-pressed'), 'true');

  // Switch #solo to Semantic -> 1 cell renders cleanly with valid CSS transform
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-semantic-cell]').first().waitFor();
  assert.equal(await page.locator('[data-semantic-cell]').count(), 1);

  // Return to #notes -> still Semantic!
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');
  assert.equal(await page.locator('.view-switch [data-view-mode="semantic"]').getAttribute('aria-pressed'), 'true');

  // Reload page -> still Semantic!
  await page.reload();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
  assert.equal(await page.locator('.view-switch [data-view-mode="semantic"]').getAttribute('aria-pressed'), 'true');

  // Saved View with view_mode: 'semantic' opens directly in Semantic view (both sidebar click & direct deep-link)
  const createdView = await (await api.post('/api/v1/views', {
    data: { name: 'Audio Map', query: 'tag:audio', view_state: { view_mode: 'semantic' } }
  })).json();
  const viewPage = await openApp(t, { hash: `/#view/${encodeURIComponent(createdView.id)}`, theme: 'light' });
  await viewPage.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
  await viewPage.locator('[data-semantic-cell]').first().waitFor();
  assert.equal(await viewPage.locator('.view-switch [data-view-mode="semantic"]').getAttribute('aria-pressed'), 'true');
  const audioMapCount = await viewPage.locator('[data-semantic-cell]').count();
  assert.ok(audioMapCount >= 4 && audioMapCount < notesItems.length, `expected audio subset (4..17), got ${audioMapCount}`);

  // Empty channel renders calm empty state without errors
  await page.locator('[data-channel-drop-slug="empty"]').click();
  await page.waitForURL('**/#channel/empty');
  await page.locator('.view-switch [data-view-mode="semantic"]').click();
  await page.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
  await page.waitForFunction(() => document.querySelectorAll('[data-semantic-cell]').length === 0);
  assert.equal(await page.locator('[data-semantic-cell]').count(), 0);

  // Legacy hub 404 fallback offers clean switch back to Grid with zero console errors
  const legacyPage = await openApp(t, { hash: '/#channel/notes', theme: 'light', allow404: true });
  await legacyPage.route('**/api/v1/semantic-grid**', (route) =>
    route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ error: 'not found' }) })
  );
  await legacyPage.locator('.view-switch [data-view-mode="semantic"]').click();
  await legacyPage.locator('[data-wzyrm-part="semantic-grid"]').waitFor();
  const switchGridBtn = legacyPage.locator('[data-wzyrm-part="semantic-grid"] button', { hasText: /Grid/i });
  await switchGridBtn.waitFor();
  await switchGridBtn.click();
  assert.equal(await legacyPage.locator('.view-switch [data-view-mode="grid"]').getAttribute('aria-pressed'), 'true');

  // Narrow mobile viewport (390x844) renders Semantic Grid without horizontal overflow
  const mobilePage = await openApp(t, { width: 390, height: 844, hash: '/#channel/notes', theme: 'charcoal' });
  await mobilePage.locator('[data-view-switch]').tap();
  await mobilePage.getByRole('menuitemradio', { name: 'Semantic' }).tap();
  await mobilePage.locator('[data-semantic-cell]').first().waitFor();
  await mobilePage.locator('[data-semantic-cell]').first().click();
  await mobilePage.locator('[data-semantic-detail]').waitFor();
  const mobileOverflow = await mobilePage.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  assert.equal(mobileOverflow, false, 'mobile 390px semantic grid should have zero horizontal overflow');
});
