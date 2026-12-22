import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const button = (root, name) => root.getByRole('button', { name, exact: true });
const sidebar = page => page.locator('[data-wzyrm-part="rail"]');
const slider = page => sidebar(page).getByRole('slider', { name: 'Sidebar width' });
const width = async page => (await sidebar(page).boundingBox()).width;
const prefs = page => page.evaluate(() => JSON.parse(localStorage['wzyrm_sidebar_v1:' + localStorage.wzyrm_library_id] ?? '{}'));
let browser;
before(async () => { browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

async function fixture(t) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL, deviceScaleFactor: 2, viewport: { width: 1280, height: 900 }
  });
  const errors = [];
  context.setDefaultTimeout(6000);
  context.on('weberror', event => errors.push(event.error().message));
  context.on('console', msg => { if (msg.type() === 'error') errors.push(msg.text()); });
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  await context.addInitScript(origin => {
    if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);
  const page = await context.newPage();
  await page.goto('/#channel/notes');
  await sidebar(page).locator('[data-channel-drop-slug="notes"]').waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function grab(page) {
  const box = await slider(page).boundingBox();
  const x = box.x + box.width / 2, y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  return (delta, steps = 1) => page.mouse.move(x + delta, y, { steps });
}

async function assertReleased(page, reason) {
  const state = await slider(page).evaluate(el => ({
    focused: el === document.activeElement, visible: el.matches(':focus-visible'),
    resizing: el.classList.contains('resizing'), captured: el.hasPointerCapture(1),
    fill: getComputedStyle(el).backgroundColor, outline: getComputedStyle(el).outlineStyle
  }));
  assert.deepEqual(state, {
    focused: false, visible: false, resizing: false, captured: false, fill: 'rgba(0, 0, 0, 0)', outline: 'none'
  }, reason);
}

test('pointer resizing never arms a keyboard focus ring, even after modifiers or a previously focused slider', async t => {
  const page = await fixture(t);
  for (const delta of [48, -32, 24]) {
    const move = await grab(page);
    await move(delta, 4);
    await page.mouse.up();
    await page.mouse.move(580, 360);
    await assertReleased(page, 'pointerup');
    for (const key of ['CapsLock', 'Shift', 'Control', 'Alt', 'Meta', 'Escape']) {
      await page.keyboard.press(key);
      await assertReleased(page, key);
    }
    await slider(page).focus();
  }
  assert.equal(await width(page), 280);
  assert.equal((await prefs(page)).width, 280);
  await slider(page).click({ button: 'right' });
  await assertReleased(page);
});

test('Tab lights one hairline, keyboard sizing remains available and Escape gives up focus', async t => {
  const page = await fixture(t);
  await button(sidebar(page), 'Configure lenses').press('Shift+Tab');
  const handle = slider(page);
  assert.ok(await handle.evaluate(el => {
    const css = getComputedStyle(el), line = getComputedStyle(el, '::before');
    return el.matches(':focus-visible') && css.outlineStyle === 'none' && css.backgroundColor === 'rgba(0, 0, 0, 0)' &&
      line.borderLeftWidth === '1px' && line.borderLeftColor === css.color;
  }));
  for (const [key, expected] of [['ArrowRight', 248], ['ArrowLeft', 240], ['Home', 196], ['End', 360], ['Enter', 240]]) {
    await page.keyboard.press(key);
    assert.equal(await width(page), expected);
    assert.equal(await handle.getAttribute('aria-valuetext'), expected + ' pixels');
  }
  await page.keyboard.press('Escape');
  await assertReleased(page);
});

test('Escape, lost capture, pointer cancellation, blur and secondary clicks roll back a drag', async t => {
  const page = await fixture(t);
  const handle = slider(page);
  await handle.press('ArrowRight');
  for (const stop of ['Escape', 'lostpointercapture', 'pointercancel', 'blur', 'contextmenu', 'secondary']) {
    const move = await grab(page);
    await move(46);
    assert.equal(await width(page), 294);
    assert.equal((await prefs(page)).width, 248);
    if (stop === 'Escape') await page.keyboard.press('Escape');
    else if (stop === 'blur') await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    else if (stop === 'secondary') await page.mouse.down({ button: 'right' });
    else if (stop === 'lostpointercapture') {
      await handle.evaluate(el => el.releasePointerCapture(1));
      await move(50);
    } else await handle.dispatchEvent(stop, { pointerId: 1 });
    await assertReleased(page, stop);
    assert.equal(await width(page), 248, stop);
    if (stop === 'secondary') await page.mouse.up({ button: 'right' });
    await move(-30);
    await page.mouse.up();
    assert.equal(await width(page), 248, stop);
    assert.equal((await prefs(page)).width, 248);
  }
});
