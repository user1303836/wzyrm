// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { crc32, deflateSync } from 'node:zlib';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, hub, attachments;

function pngChunk(type, payload) {
  const head = Buffer.from(type, 'ascii');
  const len = Buffer.alloc(4);
  len.writeUInt32BE(payload.length, 0);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([head, payload])) >>> 0, 0);
  return Buffer.concat([len, head, payload, crc]);
}

function makeSolidPng(width, height, [r, g, b]) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // RGB
  const stride = width * 3 + 1;
  const raw = Buffer.alloc(stride * height);
  for (let y = 0; y < height; y++) {
    const row = y * stride;
    raw[row] = 0; // filter None
    for (let x = 0; x < width; x++) {
      const off = row + 1 + x * 3;
      raw[off] = r;
      raw[off + 1] = g;
      raw[off + 2] = b;
    }
  }
  return Buffer.concat([
    Buffer.from('89504e470d0a1a0a', 'hex'),
    pngChunk('IHDR', ihdr),
    pngChunk('IDAT', deflateSync(raw, { level: 1 })),
    pngChunk('IEND', Buffer.alloc(0))
  ]);
}

async function uploadFixtureImages() {
  const specs = [
    { name: 'ref-1-portrait.png', width: 214, height: 480, color: [190, 70, 70] },
    { name: 'ref-2-landscape.png', width: 360, height: 190, color: [70, 140, 190] },
    { name: 'ref-3-portrait.png', width: 214, height: 480, color: [80, 170, 95] },
    { name: 'ref-4-landscape.png', width: 360, height: 190, color: [200, 150, 60] },
    { name: 'ref-5-portrait.png', width: 214, height: 480, color: [145, 90, 195] },
    { name: 'ref-6-landscape.png', width: 360, height: 190, color: [60, 165, 165] },
    { name: 'ref-7-portrait.png', width: 214, height: 480, color: [210, 100, 140] },
    { name: 'ref-8-landscape.png', width: 360, height: 190, color: [110, 130, 210] }
  ];
  const uploaded = [];
  for (const spec of specs) {
    const form = new FormData();
    const bytes = makeSolidPng(spec.width, spec.height, spec.color);
    form.set('files', new Blob([bytes], { type: 'image/png' }), spec.name);
    const res = await fetch(`${hub.baseURL}/api/v1/channels/general/items`, { method: 'POST', body: form });
    assert.equal(res.status, 201, `upload ${spec.name} failed with ${res.status}`);
    const item = await res.json();
    const att = item.attachments?.[0];
    assert.ok(att?.id, `missing attachment for ${spec.name}`);
    uploaded.push({
      id: att.id,
      filename: att.filename,
      kind: 'image',
      content_url: att.content_url,
      width: spec.width,
      height: spec.height
    });
  }
  return uploaded;
}

before(async () => {
  hub = await startHub();
  attachments = await uploadFixtureImages();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function openFloatBoard(t, { viewport, items, delayedIds = [] }) {
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport,
    serviceWorkers: 'block',
    reducedMotion: 'reduce'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  page.setDefaultTimeout(8000);

  const gates = new Map();
  for (const id of delayedIds) {
    const requested = Promise.withResolvers();
    const release = Promise.withResolvers();
    gates.set(id, { requested, release });
  }

  if (delayedIds.length > 0) {
    await page.route('**/api/v1/attachments/*/content**', async (route) => {
      const match = new URL(route.request().url()).pathname.match(/\/api\/v1\/attachments\/([^/]+)\/content$/);
      const gate = match && gates.get(match[1]);
      if (!gate) {
        await route.continue();
        return;
      }
      gate.requested.resolve();
      await gate.release.promise;
      await route.continue();
    });
  }

  await page.goto('/?mode=float&items=' + encodeURIComponent(JSON.stringify(items)));
  await page.locator('[data-wzyrm-part="float-board"]').waitFor();
  return { page, gates };
}

async function waitLoadedTiles(page, ids) {
  for (const id of ids) {
    await page.locator(`[data-float-tile-id="${id}"] img:not(.pending)`).waitFor({ state: 'visible' });
  }
}

async function readScrollerState(page, tileId) {
  return page.evaluate((id) => {
    const scroller = document.querySelector('[data-float-scroller]');
    const sr = scroller.getBoundingClientRect();
    const tile = id ? document.querySelector(`[data-float-tile-id="${id}"]`) : null;
    const tr = tile ? tile.getBoundingClientRect() : null;
    const img = tile ? tile.querySelector('img:not(.pending)') : null;
    const ir = img ? img.getBoundingClientRect() : null;
    return {
      overflowAnchor: getComputedStyle(scroller).overflowAnchor,
      scrollTop: scroller.scrollTop,
      scrollHeight: scroller.scrollHeight,
      clientHeight: scroller.clientHeight,
      remainingScroll: scroller.scrollHeight - scroller.clientHeight - scroller.scrollTop,
      tile: tr
        ? {
            top: tr.top - sr.top,
            bottom: tr.bottom - sr.top,
            height: tr.height,
            width: tr.width,
            visible: tr.bottom > sr.top + 1 && tr.top < sr.bottom - 1
          }
        : null,
      img: ir
        ? {
            height: ir.height,
            width: ir.width,
            attrWidth: img.getAttribute('width'),
            attrHeight: img.getAttribute('height')
          }
        : null
    };
  }, tileId);
}

async function scrollToTopOrOffset(page, target) {
  await page.evaluate(async (pos) => {
    const scroller = document.querySelector('[data-float-scroller]');
    scroller.scrollTop = pos === 'bottom' ? scroller.scrollHeight : pos;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, target);
}

async function settleFrames(page) {
  await page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve))));
}

for (const viewport of [
  { width: 460, height: 360 },
  { width: 240, height: 180 }
]) {
  test(`Float 1-col reserves portrait aspect-ratio and keeps image 8 pinned at ${viewport.width}x${viewport.height} (#49)`, async (t) => {
    const delayed = [attachments[0].id, attachments[2].id];
    const eager = attachments.filter((a) => !delayed.includes(a.id)).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, { viewport, items: attachments, delayedIds: delayed });

    await page.getByRole('button', { name: '1', exact: true }).click();
    await waitLoadedTiles(page, eager);
    await Promise.all(delayed.map((id) => gates.get(id).requested.promise));

    // Portrait tiles 1 & 3 must already reserve full aspect-ratio height before their PNGs arrive.
    const tile1Before = await readScrollerState(page, attachments[0].id);
    const tile8Check = await readScrollerState(page, attachments[7].id);
    const expectedMinPortrait = viewport.width >= 400 ? 900 : 450;
    assert.ok(
      tile1Before.tile.height >= expectedMinPortrait,
      `expected reserved portrait height >= ${expectedMinPortrait}px, got ${tile1Before.tile.height}px`
    );
    assert.equal(tile8Check.img.attrWidth, '360');
    assert.equal(tile8Check.img.attrHeight, '190');

    // Scroll all the way to the bottom until images 7 and 8 are visible, then stop.
    await scrollToTopOrOffset(page, 'bottom');
    const bottomBefore = await readScrollerState(page, attachments[7].id);
    assert.ok(bottomBefore.remainingScroll <= 2, `expected bottom gap <= 2px, got ${bottomBefore.remainingScroll}`);
    assert.equal(bottomBefore.tile.visible, true);

    // Release delayed image 1, then delayed image 3.
    gates.get(attachments[0].id).release.resolve();
    await waitLoadedTiles(page, [attachments[0].id]);
    await settleFrames(page);
    const afterImg1 = await readScrollerState(page, attachments[7].id);
    const tile1After = await readScrollerState(page, attachments[0].id);
    assert.ok(
      Math.abs(tile1After.tile.height - tile1Before.tile.height) <= 2,
      `reserved portrait height shifted from ${tile1Before.tile.height} to ${tile1After.tile.height}`
    );
    assert.ok(afterImg1.remainingScroll <= 2, `gap after image 1: ${afterImg1.remainingScroll}`);
    assert.equal(afterImg1.tile.visible, true);
    assert.ok(Math.abs(afterImg1.tile.top - bottomBefore.tile.top) <= 2);

    gates.get(attachments[2].id).release.resolve();
    await waitLoadedTiles(page, [attachments[2].id]);
    await settleFrames(page);
    const afterImg3 = await readScrollerState(page, attachments[7].id);
    assert.ok(afterImg3.remainingScroll <= 2, `gap after image 3: ${afterImg3.remainingScroll}`);
    assert.equal(afterImg3.tile.visible, true);
    assert.ok(Math.abs(afterImg3.tile.top - bottomBefore.tile.top) <= 2);
  });

  test(`Float 1-col JS scroll-anchoring fallback keeps image 8 pinned without dimension metadata at ${viewport.width}x${viewport.height} (#49)`, async (t) => {
    const nodims = attachments.map(({ width: _w, height: _h, ...rest }) => rest);
    const delayed = [nodims[0].id, nodims[2].id];
    const eager = nodims.filter((a) => !delayed.includes(a.id)).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, { viewport, items: nodims, delayedIds: delayed });

    await page.getByRole('button', { name: '1', exact: true }).click();
    await waitLoadedTiles(page, eager);
    await Promise.all(delayed.map((id) => gates.get(id).requested.promise));

    // Verify native overflow-anchor is disabled (matching WebKit/Firefox) and tile 1 is collapsed pre-load.
    const preLoad = await readScrollerState(page, nodims[0].id);
    assert.equal(preLoad.overflowAnchor, 'none');
    assert.ok(preLoad.tile.height <= 120, `expected collapsed unloaded tile <= 120px, got ${preLoad.tile.height}px`);

    await scrollToTopOrOffset(page, 'bottom');
    const bottomBefore = await readScrollerState(page, nodims[7].id);
    assert.ok(bottomBefore.remainingScroll <= 2, `expected bottom gap <= 2px, got ${bottomBefore.remainingScroll}`);
    assert.equal(bottomBefore.tile.visible, true);

    // Release delayed image 1: tile 1 expands drastically while image 8 stays locked at bottom.
    gates.get(nodims[0].id).release.resolve();
    await waitLoadedTiles(page, [nodims[0].id]);
    await settleFrames(page);
    const afterImg1 = await readScrollerState(page, nodims[7].id);
    const tile1Expanded = await readScrollerState(page, nodims[0].id);
    const growth1 = tile1Expanded.tile.height - preLoad.tile.height;
    assert.ok(growth1 > 350, `expected significant portrait expansion, got ${growth1}px`);
    assert.ok(
      afterImg1.scrollTop - bottomBefore.scrollTop >= growth1 - 4,
      `expected scrollTop to advance by ~${growth1}px, got ${afterImg1.scrollTop - bottomBefore.scrollTop}px`
    );
    assert.ok(afterImg1.remainingScroll <= 2, `bottom gap after image 1: ${afterImg1.remainingScroll}px`);
    assert.equal(afterImg1.tile.visible, true);
    assert.ok(Math.abs(afterImg1.tile.top - bottomBefore.tile.top) <= 2);

    // Release delayed image 3 as well: scrollTop advances again and image 8 remains fully visible.
    gates.get(nodims[2].id).release.resolve();
    await waitLoadedTiles(page, [nodims[2].id]);
    await settleFrames(page);
    const afterImg3 = await readScrollerState(page, nodims[7].id);
    assert.ok(afterImg3.scrollTop > afterImg1.scrollTop + 350);
    assert.ok(afterImg3.remainingScroll <= 2, `bottom gap after image 3: ${afterImg3.remainingScroll}px`);
    assert.equal(afterImg3.tile.visible, true);
    assert.ok(Math.abs(afterImg3.tile.top - bottomBefore.tile.top) <= 2);
  });
}

test('Float middle-scroll anchor locks visible tile and never yanks user back to bottom after scrolling up (#49)', async (t) => {
  const nodims = attachments.map(({ width: _w, height: _h, ...rest }) => rest);
  const delayed = [nodims[0].id, nodims[2].id];
  const eager = nodims.filter((a) => !delayed.includes(a.id)).map((a) => a.id);
  const { page, gates } = await openFloatBoard(t, {
    viewport: { width: 460, height: 360 },
    items: nodims,
    delayedIds: delayed
  });

  await page.getByRole('button', { name: '1', exact: true }).click();
  await waitLoadedTiles(page, eager);
  await Promise.all(delayed.map((id) => gates.get(id).requested.promise));

  // Scroll to the middle so image 6 (landscape) is framed inside the viewport, away from top and bottom.
  await page.evaluate(async (id) => {
    const scroller = document.querySelector('[data-float-scroller]');
    const tile = document.querySelector(`[data-float-tile-id="${id}"]`);
    const sr = scroller.getBoundingClientRect();
    const tr = tile.getBoundingClientRect();
    scroller.scrollTop += tr.top - sr.top - 40;
    await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  }, nodims[5].id);

  const midBefore = await readScrollerState(page, nodims[5].id);
  assert.ok(midBefore.scrollTop > 200);
  assert.ok(midBefore.remainingScroll > 400);
  assert.equal(midBefore.tile.visible, true);

  // Release image 1 above: image 6 stays locked at the exact same viewport offset.
  gates.get(nodims[0].id).release.resolve();
  await waitLoadedTiles(page, [nodims[0].id]);
  await settleFrames(page);
  const midAfter = await readScrollerState(page, nodims[5].id);
  assert.ok(midAfter.scrollTop > midBefore.scrollTop + 800);
  assert.ok(
    Math.abs(midAfter.tile.top - midBefore.tile.top) <= 2,
    `image 6 drifted from ${midBefore.tile.top} to ${midAfter.tile.top}`
  );

  // Pin to bottom, then scroll up 500px to release bottom pin, then release image 3.
  await scrollToTopOrOffset(page, 'bottom');
  const pinned = await readScrollerState(page, nodims[7].id);
  assert.ok(pinned.remainingScroll <= 2);

  await scrollToTopOrOffset(page, pinned.scrollTop - 500);
  const scrolledUp = await readScrollerState(page, nodims[6].id);
  assert.ok(scrolledUp.remainingScroll >= 490);

  gates.get(nodims[2].id).release.resolve();
  await waitLoadedTiles(page, [nodims[2].id]);
  await settleFrames(page);
  const afterScrollUpLoad = await readScrollerState(page, nodims[6].id);
  assert.ok(
    afterScrollUpLoad.remainingScroll >= 490,
    `user was yanked back to bottom (remainingScroll=${afterScrollUpLoad.remainingScroll})`
  );
  assert.ok(Math.abs(afterScrollUpLoad.tile.top - scrolledUp.tile.top) <= 2);
});

test('Float 2-col preserves row stretching, aspect-ratio reservation, scroll anchoring, and 1-image mode (#49)', async (t) => {
  // Part A: 2-col with known dimensions — Row 1 reserves portrait height & stretches landscape cover cleanly.
  {
    const delayed = [attachments[0].id];
    const eager = attachments.slice(1).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, {
      viewport: { width: 460, height: 360 },
      items: attachments,
      delayedIds: delayed
    });
    await page.getByRole('button', { name: '2', exact: true }).click();
    await waitLoadedTiles(page, eager);
    await gates.get(attachments[0].id).requested.promise;

    const tile1Before = await readScrollerState(page, attachments[0].id);
    const tile2Before = await readScrollerState(page, attachments[1].id);
    assert.ok(tile1Before.tile.height >= 450, `expected 2-col portrait >= 450px, got ${tile1Before.tile.height}`);
    assert.ok(
      Math.abs(tile2Before.tile.height - tile1Before.tile.height) <= 2,
      `landscape tile should stretch to Row 1 height (${tile1Before.tile.height} vs ${tile2Before.tile.height})`
    );
    assert.ok(
      Math.abs(tile2Before.img.height - (tile2Before.tile.height - 2)) <= 3,
      `landscape cover img should fill stretched tile (${tile2Before.img.height} vs ${tile2Before.tile.height})`
    );

    await scrollToTopOrOffset(page, 'bottom');
    const bottomBefore = await readScrollerState(page, attachments[7].id);
    gates.get(attachments[0].id).release.resolve();
    await waitLoadedTiles(page, [attachments[0].id]);
    await settleFrames(page);
    const bottomAfter = await readScrollerState(page, attachments[7].id);
    assert.ok(bottomAfter.remainingScroll <= 2);
    assert.ok(Math.abs(bottomAfter.tile.top - bottomBefore.tile.top) <= 2);
  }

  // Part B: 2-col without dimensions — JS anchoring compensates when Row 1 expands.
  {
    const nodims = attachments.map(({ width: _w, height: _h, ...rest }) => rest);
    const delayed = [nodims[0].id];
    const eager = nodims.slice(1).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, {
      viewport: { width: 460, height: 360 },
      items: nodims,
      delayedIds: delayed
    });
    await page.getByRole('button', { name: '2', exact: true }).click();
    await waitLoadedTiles(page, eager);
    await gates.get(nodims[0].id).requested.promise;

    await scrollToTopOrOffset(page, 'bottom');
    const bottomBefore = await readScrollerState(page, nodims[7].id);
    assert.ok(bottomBefore.remainingScroll <= 2);

    gates.get(nodims[0].id).release.resolve();
    await waitLoadedTiles(page, [nodims[0].id]);
    await settleFrames(page);
    const bottomAfter = await readScrollerState(page, nodims[7].id);
    assert.ok(bottomAfter.scrollTop > bottomBefore.scrollTop + 300);
    assert.ok(bottomAfter.remainingScroll <= 2);
    assert.equal(bottomAfter.tile.visible, true);
  }

  // Part C: auto (3-col) layout with delayed Row 1 portraits (missing dimensions) keeps Row 3 pinned.
  {
    const nodims = attachments.map(({ width: _w, height: _h, ...rest }) => rest);
    const delayed = [nodims[0].id, nodims[2].id];
    const eager = nodims.filter((a) => !delayed.includes(a.id)).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, {
      viewport: { width: 460, height: 360 },
      items: nodims,
      delayedIds: delayed
    });
    // Default layout for 8 images is 'auto' (3 columns).
    await waitLoadedTiles(page, eager);
    await Promise.all(delayed.map((id) => gates.get(id).requested.promise));

    // Scroll to bottom using real mouse wheel events.
    const box = await page.locator('[data-float-scroller]').boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    for (let i = 0; i < 12; i++) await page.mouse.wheel(0, 240);
    await settleFrames(page);
    const bottomBefore = await readScrollerState(page, nodims[7].id);
    assert.ok(bottomBefore.remainingScroll <= 2, `wheel scroll did not reach bottom: ${bottomBefore.remainingScroll}`);
    assert.equal(bottomBefore.tile.visible, true);

    gates.get(nodims[0].id).release.resolve();
    gates.get(nodims[2].id).release.resolve();
    await waitLoadedTiles(page, delayed);
    await settleFrames(page);
    const bottomAfter = await readScrollerState(page, nodims[7].id);
    assert.ok(bottomAfter.scrollTop > bottomBefore.scrollTop + 150);
    assert.ok(bottomAfter.remainingScroll <= 2);
    assert.equal(bottomAfter.tile.visible, true);
  }

  // Part D: Resizing the Float window while pinned to bottom preserves bottom pin across a delayed image load.
  {
    const nodims = attachments.map(({ width: _w, height: _h, ...rest }) => rest);
    const delayed = [nodims[0].id];
    const eager = nodims.slice(1).map((a) => a.id);
    const { page, gates } = await openFloatBoard(t, {
      viewport: { width: 460, height: 360 },
      items: nodims,
      delayedIds: delayed
    });
    await page.getByRole('button', { name: '1', exact: true }).click();
    await waitLoadedTiles(page, eager);
    await gates.get(nodims[0].id).requested.promise;

    await scrollToTopOrOffset(page, 'bottom');
    await page.setViewportSize({ width: 240, height: 180 });
    await settleFrames(page);
    const resizedBottom = await readScrollerState(page, nodims[7].id);
    assert.ok(resizedBottom.remainingScroll <= 2, `gap after shrink resize: ${resizedBottom.remainingScroll}`);

    gates.get(nodims[0].id).release.resolve();
    await waitLoadedTiles(page, delayed);
    await settleFrames(page);
    const afterLoad = await readScrollerState(page, nodims[7].id);
    assert.ok(afterLoad.remainingScroll <= 2, `gap after load post-resize: ${afterLoad.remainingScroll}`);
    assert.equal(afterLoad.tile.visible, true);
  }

  // Part E: Single-image mode renders fit="natural" cleanly inside the viewport without overflow.
  {
    const { page } = await openFloatBoard(t, {
      viewport: { width: 460, height: 360 },
      items: [attachments[0]]
    });
    const img = page.locator('[data-wzyrm-part="float-board"] img:not(.pending)');
    await img.waitFor({ state: 'visible' });
    const box = await img.boundingBox();
    assert.ok(box && box.height > 200 && box.height <= 330, `unexpected single-image box: ${JSON.stringify(box)}`);
    assert.ok(box.width > 80 && box.width <= 446, `unexpected single-image width: ${JSON.stringify(box)}`);
  }
});
