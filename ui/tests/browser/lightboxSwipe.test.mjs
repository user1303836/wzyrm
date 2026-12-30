// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';
import { touch } from './touch.mjs';
import { generateSyntheticPng } from './themeFixture.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const lightbox = '[data-wzyrm-part="lightbox"]';
const trackSel = lightbox + ' [data-lightbox-track]';
const slideSel = lightbox + ' [data-lightbox-slide]';

let browser, hub, gallery;

async function save(body, files = []) {
  const data = new FormData();
  data.set('body', body);
  for (const [name, type, bytes] of files) data.append('files', new Blob([bytes], { type }), name);
  const res = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.ok(res.ok);
  return res.json();
}

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const photo = (i) => [
    `frame-${i}.png`,
    'image/png',
    generateSyntheticPng(840, 560, (x, y) => [(i * 31) % 255, (y >> 2) % 255, (x >> 2) % 255])
  ];
  gallery = await save('Carousel gallery', Array.from({ length: 8 }, (_, i) => photo(i)));
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function phone(t, { width = 412, height = 915, reducedMotion } = {}) {
  const page = await browser.newPage({
    baseURL: hub.baseURL,
    viewport: { width, height },
    isMobile: true,
    hasTouch: true,
    serviceWorkers: 'block',
    userAgent: 'Mozilla/5.0 (Linux; Android 15; SM-S938U) AppleWebKit/537.36 Chrome/156.0 Mobile Safari/537.36',
    reducedMotion
  });
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  const cdp = await page.context().newCDPSession(page);
  page.setDefaultTimeout(6000);
  await page.goto('/');
  const card = page.locator(`article[data-item-id="${gallery.id}"]`);
  await card.locator('.photo img').last().waitFor();
  return { page, cdp, card };
}

async function openFrame(page, card, i = 1) {
  await card.locator('.photo').nth(i).tap();
  await expectFrame(page, i);
}

async function expectFrame(page, i) {
  const shot = page.locator(`${lightbox} [data-pane="A"] img[alt="frame-${i}.png"]`);
  await shot.waitFor();
  assert.equal(await page.locator(lightbox).getAttribute('aria-label'), `frame-${i}.png`);
  return shot;
}

async function drag(cdp, x, y, dx, dy = 0, steps = 6, stepDelayMs = 20) {
  await touch(cdp, 'touchStart', { id: 0, x, y });
  for (let i = 1; i <= steps; i++) {
    await delay(stepDelayMs);
    await touch(cdp, 'touchMove', { id: 0, x: x + (dx * i) / steps, y: y + (dy * i) / steps });
  }
}

async function swipe(cdp, x, y, dx, dy = 0, steps = 6, stepDelayMs = 20) {
  await drag(cdp, x, y, dx, dy, steps, stepDelayMs);
  await touch(cdp, 'touchEnd');
}

async function waitTrackRest(page) {
  await page.waitForFunction((sel) => {
    const el = document.querySelector(sel);
    if (!el) return false;
    const x = el.getBoundingClientRect().x;
    return Math.abs(x) < 0.5 && el.getAnimations().length === 0;
  }, trackSel);
}

test('3-slot carousel tracks 1:1 with preloaded neighbor at stageWidth + 16px gap and zero snap-back flash', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 1);

  const stage = page.locator(lightbox + ' .stage');
  const stageBox = await stage.boundingBox();
  const nextNeighbor = page.locator(lightbox + ' [data-lightbox-neighbor="next"]');
  const prevNeighbor = page.locator(lightbox + ' [data-lightbox-neighbor="prev"]');
  await nextNeighbor.waitFor({ state: 'attached' });
  await prevNeighbor.waitFor({ state: 'attached' });

  // Neighbor images are preloaded and decoded before touch begins
  await page.waitForFunction(() => {
    const imgs = [...document.querySelectorAll('[data-lightbox-neighbor] img')];
    return imgs.length === 2 && imgs.every((img) => img.complete && img.naturalWidth > 0);
  });

  // Drag left by -140px: active slide at -140, next neighbor visible at stageWidth + 16 - 140
  await drag(cdp, 340, 420, -140, 0, 6, 18);
  const activeBox = await page.locator(slideSel).boundingBox();
  const nextBox = await nextNeighbor.boundingBox();
  assert.ok(Math.abs(activeBox.x - (-140)) < 2, `active x=${activeBox.x}`);
  assert.ok(Math.abs(nextBox.x - (stageBox.width + 16 - 140)) < 2, `next x=${nextBox.x}, stageW=${stageBox.width}`);

  // Record every animation frame of the track x after touchend while still on frame-1 to prove ZERO snap-back to 0
  await page.evaluate(() => {
    window.__settleTrace = [];
    const dialog = document.querySelector('[data-wzyrm-part="lightbox"]');
    const track = document.querySelector('[data-lightbox-track]');
    let frames = 0;
    function sample() {
      if (!dialog || !track || frames++ > 45) return;
      window.__settleTrace.push({
        label: dialog.getAttribute('aria-label'),
        x: Math.round(track.getBoundingClientRect().x)
      });
      if (dialog.getAttribute('aria-label') === 'frame-1.png' || Math.abs(track.getBoundingClientRect().x) > 1) {
        requestAnimationFrame(sample);
      }
    }
    requestAnimationFrame(sample);
  });

  await touch(cdp, 'touchEnd');
  await expectFrame(page, 2);
  await waitTrackRest(page);

  const trace = await page.evaluate(() => window.__settleTrace);
  const preCommit = trace.filter((s) => s.label === 'frame-1.png');
  assert.ok(preCommit.length > 0, 'Expected smooth settle animation frames before frame-2 commit');
  // Every pre-commit frame must keep moving left (never snap back to 0!)
  for (const s of preCommit) {
    assert.ok(s.x <= -135, `Snap-back flash detected during commit settle: ${JSON.stringify(trace)}`);
  }
  const minX = Math.min(...preCommit.map((s) => s.x));
  assert.ok(minX < -240, `Expected track to glide across stage toward -${stageBox.width + 16}, got minX=${minX}`);
});

test('a failed neighbor preview does not hide subsequent images in that carousel slot', async (t) => {
  const { page, cdp, card } = await phone(t);
  const failedId = gallery.attachments[2].id;
  await page.route(url => url.pathname.includes(failedId), route => route.fulfill({ status: 503 }));
  await openFrame(page, card, 1);
  const next = page.locator(lightbox + ' [data-lightbox-neighbor="next"] img');
  await page.waitForFunction(img => img.complete && !img.naturalWidth, await next.elementHandle());

  await page.locator(lightbox).getByRole('button', { name: 'Preview frame-3.png' }).tap();
  await expectFrame(page, 3);
  await next.evaluate(img => img.decode());
  assert.ok((await next.getAttribute('src')).includes(gallery.attachments[4].id));
  await drag(cdp, 330, 420, -150);
  assert.equal(await next.isVisible(), true, 'newly decoded neighbor should be visible during the drag');
  await touch(cdp, 'touchEnd');
  await expectFrame(page, 4);
});

test('rapid 3x back-to-back flicks and mid-bounce re-grab advance cleanly and never get stuck', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 1);

  // Fire 3 consecutive flicks with only ~45ms gaps (interrupting each 160-260ms settle mid-flight!)
  for (let n = 0; n < 3; n++) {
    await swipe(cdp, 340, 420, -155, 0, 4, 10);
    await delay(45);
  }
  await expectFrame(page, 4);
  await waitTrackRest(page);

  // Mid-cancel-bounce re-grab: drag short (-45px), hold to kill velocity, release into bounce,
  // grab 40ms later mid-bounce and drag through to commit!
  await drag(cdp, 330, 420, -45, 0, 4, 15);
  await delay(110);
  await touch(cdp, 'touchEnd');
  await delay(40);
  await swipe(cdp, 320, 420, -150, 0, 5, 16);
  await expectFrame(page, 5);
  await waitTrackRest(page);

  // Quick back-and-forth flicks settle cleanly at rest
  await swipe(cdp, 70, 420, 160, 0, 4, 10);
  await delay(40);
  await swipe(cdp, 70, 420, 160, 0, 4, 10);
  await expectFrame(page, 3);
  await waitTrackRest(page);
});

test('coalesced same-frame touchStart + touchMove mid-commit keeps dragged x across rAF without snapping to 0', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 1);

  // Start commit animation from frame-1 -> frame-2
  await drag(cdp, 340, 420, -130, 0, 5, 16);
  await touch(cdp, 'touchEnd');
  await delay(30);

  // Confirm commit animation is still mid-flight on frame-1
  const midFlight = await page.evaluate(() => ({
    label: document.querySelector('[data-wzyrm-part="lightbox"]')?.getAttribute('aria-label'),
    anims: document.querySelector('[data-lightbox-track]')?.getAnimations().length ?? 0
  }));
  assert.equal(midFlight.label, 'frame-1.png');
  assert.ok(midFlight.anims > 0, `expected mid-flight commit animation, got ${JSON.stringify(midFlight)}`);

  // Dispatch immediate back-to-back touchStart + touchMove (coalesced before Svelte $effect flush)
  const ts = Date.now() / 1000;
  await cdp.send('Input.dispatchTouchEvent', {
    type: 'touchStart',
    timestamp: ts,
    touchPoints: [{ id: 0, x: 340, y: 420 }]
  });
  await cdp.send('Input.dispatchTouchEvent', {
    type: 'touchMove',
    timestamp: ts + 0.004,
    touchPoints: [{ id: 0, x: 220, y: 420 }]
  });

  // Across multiple animation frames while finger stays held down, track must stay at -120px (never snap back to 0!)
  const held = await page.evaluate(async () => {
    const samples = [];
    for (let i = 0; i < 4; i++) {
      await new Promise((r) => requestAnimationFrame(r));
      samples.push({
        label: document.querySelector('[data-wzyrm-part="lightbox"]')?.getAttribute('aria-label'),
        x: Math.round(document.querySelector('[data-lightbox-track]')?.getBoundingClientRect().x ?? 999)
      });
    }
    return samples;
  });
  for (const s of held) {
    assert.equal(s.label, 'frame-2.png', `expected pending commit finalized to frame-2: ${JSON.stringify(held)}`);
    assert.ok(Math.abs(s.x - (-120)) < 3, `dragged track snapped back instead of staying at -120px: ${JSON.stringify(held)}`);
  }

  // Release advances smoothly to frame-3 and rests at 0px
  await touch(cdp, 'touchEnd');
  await expectFrame(page, 3);
  await waitTrackRest(page);
});

test('diagonal one-handed thumb arcs and curved starts advance cleanly without pull-to-refresh', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 2);
  const origin = await page.evaluate(() => performance.timeOrigin);

  // Diagonal right-thumb left sweep: dx=-130, dy=+95
  await swipe(cdp, 330, 380, -130, 95, 6, 18);
  await expectFrame(page, 3);
  await waitTrackRest(page);

  // Diagonal right sweep: dx=+130, dy=+90
  await swipe(cdp, 80, 380, 130, 90, 6, 18);
  await expectFrame(page, 2);
  await waitTrackRest(page);

  // Curved arc starting steep (-5, +12) then sweeping horizontally (-135, +95)
  await touch(cdp, 'touchStart', { id: 0, x: 335, y: 380 });
  await delay(16);
  await touch(cdp, 'touchMove', { id: 0, x: 330, y: 392 });
  await delay(16);
  await touch(cdp, 'touchMove', { id: 0, x: 300, y: 418 });
  await delay(16);
  await touch(cdp, 'touchMove', { id: 0, x: 255, y: 445 });
  await delay(16);
  await touch(cdp, 'touchMove', { id: 0, x: 200, y: 475 });
  await touch(cdp, 'touchEnd');
  await expectFrame(page, 3);
  await waitTrackRest(page);

  assert.equal(await page.evaluate(() => performance.timeOrigin), origin);
});

test('Android zero-delta capacitive lift jitter still commits a brisk flick', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 1);

  // Total dx = -58px (well below distance threshold ~91px), fast velocity, with a 0px / +2px lift jitter at end
  const base = Date.now() / 1000;
  const events = [
    { type: 'touchStart', dt: 0.0, x: 300, y: 420 },
    { type: 'touchMove', dt: 0.016, x: 274, y: 420 },
    { type: 'touchMove', dt: 0.032, x: 240, y: 420 },
    { type: 'touchMove', dt: 0.044, x: 242, y: 420 }, // +2px capacitive lift rollback
    { type: 'touchEnd', dt: 0.050, x: 242, y: 420 }
  ];
  for (const ev of events) {
    await cdp.send('Input.dispatchTouchEvent', {
      type: ev.type,
      timestamp: base + ev.dt,
      touchPoints: ev.type === 'touchEnd' ? [] : [{ id: 0, x: ev.x, y: ev.y }]
    });
  }
  await expectFrame(page, 2);
  await waitTrackRest(page);
});

test('edge rubber-band, short-drag cancel, opposite flick-back, and touchcancel never leave track stuck', async (t) => {
  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 0);

  // First image edge rubber-band right
  await drag(cdp, 60, 420, 190, 0, 6, 18);
  const firstEdgeX = (await page.locator(slideSel).boundingBox()).x;
  assert.ok(firstEdgeX > 0 && firstEdgeX < 40, `first edge x=${firstEdgeX}`);
  await touch(cdp, 'touchEnd');
  await waitTrackRest(page);
  await expectFrame(page, 0);

  // Jump to last image (frame-7) and test edge rubber-band left
  await page.locator(lightbox).getByRole('button', { name: 'Preview frame-7.png' }).tap();
  await expectFrame(page, 7);
  await drag(cdp, 350, 420, -190, 0, 6, 18);
  const lastEdgeX = (await page.locator(slideSel).boundingBox()).x;
  assert.ok(lastEdgeX < 0 && lastEdgeX > -40, `last edge x=${lastEdgeX}`);
  await touch(cdp, 'touchEnd');
  await waitTrackRest(page);
  await expectFrame(page, 7);

  // Navigate to middle frame (frame-3)
  await page.locator(lightbox).getByRole('button', { name: 'Preview frame-3.png' }).tap();
  await expectFrame(page, 3);

  // Short-drag cancel with pause -> springs cleanly back to 0px
  await drag(cdp, 320, 420, -48, 0, 5, 18);
  await delay(110);
  await touch(cdp, 'touchEnd');
  await waitTrackRest(page);
  await expectFrame(page, 3);

  // Opposite-direction flick-back cancels even after passing distance threshold
  const base = Date.now() / 1000;
  for (const [dt, x] of [[0, 340], [0.02, 270], [0.04, 210], [0.06, 232], [0.08, 258]]) {
    await cdp.send('Input.dispatchTouchEvent', {
      type: dt === 0 ? 'touchStart' : 'touchMove',
      timestamp: base + dt,
      touchPoints: [{ id: 0, x, y: 420 }]
    });
  }
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', timestamp: base + 0.088, touchPoints: [] });
  await waitTrackRest(page);
  await expectFrame(page, 3);

  // touchcancel mid-drag resets transform immediately to 0px and next swipe still works!
  await drag(cdp, 340, 420, -145, 0, 5, 18);
  assert.ok((await page.locator(slideSel).boundingBox()).x < -130);
  await touch(cdp, 'touchCancel');
  const afterCancel = await page.locator(trackSel).evaluate((el) => ({
    x: el.getBoundingClientRect().x,
    transform: getComputedStyle(el).transform
  }));
  assert.equal(Math.round(afterCancel.x), 0);
  assert.equal(afterCancel.transform, 'none');
  await expectFrame(page, 3);

  // Immediately swipe right after touchcancel -> advances cleanly!
  await swipe(cdp, 340, 420, -155, 0, 5, 16);
  await expectFrame(page, 4);
  await waitTrackRest(page);
});

test('pinch-zoom in -> pan -> pinch back out to Fit -> horizontal swipe immediately resumes', async (t) => {
  const { page, cdp, card } = await phone(t, { width: 360, height: 800 });
  await openFrame(page, card, 2);
  const image = await expectFrame(page, 2);
  const origin = await image.boundingBox();
  const zoomReadout = page.locator(lightbox + ' .zoom output');
  assert.equal(await zoomReadout.textContent(), 'Fit');

  // 2-finger pinch in (spread fingers 90px -> 270px)
  await touch(cdp, 'touchStart', { id: 0, x: 135, y: 360 }, { id: 1, x: 225, y: 360 });
  for (let dx = 10; dx <= 90; dx += 10) {
    await touch(cdp, 'touchMove', { id: 0, x: 135 - dx, y: 360 }, { id: 1, x: 225 + dx, y: 360 });
  }
  await touch(cdp, 'touchEnd');
  const zoomed = await image.boundingBox();
  assert.ok(zoomed.width > 2 * origin.width);
  assert.notEqual(await zoomReadout.textContent(), 'Fit');

  // 1-finger pan while zoomed stays on frame-2 and moves image
  await swipe(cdp, 260, 380, -130, 0, 6, 16);
  await expectFrame(page, 2);
  assert.ok((await image.boundingBox()).x < zoomed.x - 50);

  // 2-finger pinch back out to ~1.005x fit (tests fit-snap tolerance!) with staggered 2 -> 1 -> 0 lift
  await touch(cdp, 'touchStart', { id: 0, x: 45, y: 360 }, { id: 1, x: 315, y: 360 });
  // Initial span 270px; scale is ~3x fit -> shrink span to 90.4px (~1.004x fit)
  for (let i = 1; i <= 8; i++) {
    const half = 135 - ((135 - 45.2) * i) / 8;
    await touch(cdp, 'touchMove', { id: 0, x: 180 - half, y: 360 }, { id: 1, x: 180 + half, y: 360 });
  }
  // Lift finger 1 first, keep finger 0 down briefly, then lift finger 0
  await touch(cdp, 'touchEnd', { id: 0, x: 134.8, y: 360 });
  await delay(20);
  await touch(cdp, 'touchMove', { id: 0, x: 110, y: 360 });
  await touch(cdp, 'touchEnd');

  // Must snap cleanly back to Fit and stay on frame-2
  assert.equal(await zoomReadout.textContent(), 'Fit');
  await expectFrame(page, 2);

  // Immediately swipe left -> must advance to frame-3!
  await swipe(cdp, 300, 380, -155, 0, 6, 16);
  await expectFrame(page, 3);
  await waitTrackRest(page);
});

test('prefers-reduced-motion: reduce keeps zero Web Animations on both track and slide', async (t) => {
  const { page, cdp, card } = await phone(t, { reducedMotion: 'reduce' });
  await openFrame(page, card, 1);

  await swipe(cdp, 330, 420, -150, 0, 5, 16);
  await expectFrame(page, 2);
  const commitAnims = await page.evaluate(() => ({
    track: document.querySelector('[data-lightbox-track]')?.getAnimations().length ?? -1,
    slide: document.querySelector('[data-lightbox-slide]')?.getAnimations().length ?? -1
  }));
  assert.deepEqual(commitAnims, { track: 0, slide: 0 });

  // Short-drag cancel also uses zero animations and resets immediately to 0px
  await drag(cdp, 330, 420, -45, 0, 4, 15);
  await delay(110);
  await touch(cdp, 'touchEnd');
  const cancelState = await page.evaluate(() => ({
    track: document.querySelector('[data-lightbox-track]')?.getAnimations().length ?? -1,
    slide: document.querySelector('[data-lightbox-slide]')?.getAnimations().length ?? -1,
    x: document.querySelector('[data-lightbox-track]')?.getBoundingClientRect().x ?? -1
  }));
  assert.deepEqual(cancelState, { track: 0, slide: 0, x: 0 });
});

test('pull-down gestures across image, dark backdrop, header, footer, and video never trigger pull-to-refresh or close', async (t) => {
  const videoPath = join(hub.home, 'pull-guard.webm');
  let hasVideo = true;
  try {
    execFileSync('ffmpeg', [
      '-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=240x160:r=12:d=3',
      '-c:v', 'libvpx', videoPath
    ]);
    await save('Video item', [['pull-guard.webm', 'video/webm', await readFile(videoPath)]]);
  } catch (err) {
    if (err.code === 'ENOENT') hasVideo = false;
    else throw err;
  }

  const { page, cdp, card } = await phone(t);
  await openFrame(page, card, 2);
  const origin = await page.evaluate(() => performance.timeOrigin);

  // Verify CSS overscroll-behavior and touch-action protections
  const styles = await page.evaluate(() => {
    const pick = (sel) => {
      const el = document.querySelector(sel);
      if (!el) return null;
      const cs = getComputedStyle(el);
      return { overscrollY: cs.overscrollBehaviorY, overscrollX: cs.overscrollBehaviorX, touchAction: cs.touchAction };
    };
    return {
      dialog: pick('[data-wzyrm-part="lightbox"]'),
      body: pick('[data-wzyrm-part="lightbox"] .body'),
      stage: pick('[data-wzyrm-part="lightbox"] .stage'),
      surface: pick('[data-wzyrm-part="lightbox"] .surface'),
      header: pick('[data-wzyrm-part="lightbox"] > header'),
      footer: pick('[data-wzyrm-part="lightbox"] > footer'),
      filmstrip: pick('[data-wzyrm-part="lightbox"] .filmstrip')
    };
  });
  assert.equal(styles.dialog.overscrollY, 'none');
  assert.equal(styles.body.overscrollY, 'none');
  assert.equal(styles.stage.overscrollY, 'none');
  assert.equal(styles.stage.touchAction, 'none');
  assert.equal(styles.surface.overscrollY, 'none');
  assert.equal(styles.surface.touchAction, 'none');
  assert.equal(styles.header.overscrollY, 'none');
  assert.equal(styles.header.touchAction, 'none');
  assert.equal(styles.footer.overscrollY, 'none');
  assert.equal(styles.filmstrip.touchAction, 'pan-x');

  // Install bubble-phase listener on window to verify every pull-down touchmove is defaultPrevented
  await page.evaluate(() => {
    window.__pullStats = { total: 0, prevented: 0 };
    window.addEventListener('touchmove', (e) => {
      window.__pullStats.total++;
      if (e.defaultPrevented) window.__pullStats.prevented++;
    }, { capture: false });
  });

  async function assertPullBlocked(label, x, y) {
    await page.evaluate(() => { window.__pullStats = { total: 0, prevented: 0 }; });
    await swipe(cdp, x, y, 4, 190, 6, 18);
    const stats = await page.evaluate(() => window.__pullStats);
    assert.ok(stats.total > 0 && stats.prevented === stats.total,
      `${label}: expected all touchmoves prevented, got ${JSON.stringify(stats)}`);
    assert.equal(await page.locator(lightbox).isVisible(), true, `${label}: lightbox must stay open`);
    assert.equal(await page.evaluate(() => performance.timeOrigin), origin, `${label}: page must not reload`);
  }

  const imgBox = await page.locator(`${lightbox} [data-pane="A"] img[alt="frame-2.png"]`).boundingBox();
  const stageBox = await page.locator(lightbox + ' .stage').boundingBox();
  const headerBox = await page.locator(lightbox + ' > header').boundingBox();
  const footerBox = await page.locator(lightbox + ' > footer .zoom').boundingBox();

  await assertPullBlocked('image top', imgBox.x + imgBox.width / 2, imgBox.y + 12);
  await assertPullBlocked('image middle', imgBox.x + imgBox.width / 2, imgBox.y + imgBox.height / 2);
  await assertPullBlocked('dark backdrop above image', stageBox.x + stageBox.width / 2, stageBox.y + 24);
  await assertPullBlocked('header', headerBox.x + headerBox.width / 2, headerBox.y + headerBox.height / 2);
  await assertPullBlocked('footer zoom area', footerBox.x + footerBox.width / 2, footerBox.y + footerBox.height / 2);

  await expectFrame(page, 2);
  await waitTrackRest(page);

  if (hasVideo) {
    await page.locator(lightbox + ' .close').tap();
    await page.locator(lightbox).waitFor({ state: 'hidden' });
    await page.getByRole('button', { name: 'Preview pull-guard.webm' }).tap();
    const video = page.locator(lightbox + ' video');
    await video.waitFor();
    const vBox = await video.boundingBox();
    await assertPullBlocked('video stage', vBox.x + vBox.width / 2, vBox.y + vBox.height / 2);
    assert.equal(await page.locator(lightbox).getAttribute('aria-label'), 'pull-guard.webm');
    await waitTrackRest(page);
  }
});
