import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const button = (root, name) => root.getByRole('button', { name, exact: true });
const menuItem = (page, name) => page.getByRole('menuitem', { name, exact: true });
const sidebar = page => page.locator('[data-wzyrm-part="rail"]');
const channel = (page, slug) => sidebar(page).locator(`[data-channel-drop-slug="${slug}"]`);
const list = page => sidebar(page).locator('[data-workspace-rail]');
const mod = process.platform === 'darwin' ? 'Meta' : 'Control';
const slider = page => sidebar(page).getByRole('slider', { name: 'Sidebar width' });
const width = async page => (await sidebar(page).boundingBox()).width;
const prefs = page => page.evaluate(() => JSON.parse(localStorage['wzyrm_sidebar_v1:' + localStorage.wzyrm_library_id] ?? '{}'));
let browser;
before(async () => { browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

async function post(api, path, data) {
  const result = await api.post('/api/v1/' + path, { data });
  assert.equal(result.status(), 201, await result.text());
  return result.json();
}

async function fixture(t, { height = 900, seed, mac = false } = {}) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL, deviceScaleFactor: 2, viewport: { width: 1280, height }, serviceWorkers: 'block'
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
  await context.addInitScript(({ origin, mac }) => {
    if (location.origin !== origin) return;
    localStorage.wzyrm_updates_auto = 'false';
    if (!mac) return;
    Object.defineProperty(navigator, 'platform', { value: 'MacIntel' });
    window.__TAURI__ = {
      event: { listen: async () => () => {} },
      core: { invoke: async command => {
        if (command === 'get_hub_config') return { url: location.origin, autostart_local: false };
        if (command === 'get_ui_zoom') return 1;
        return null;
      } }
    };
  }, { origin: hub.baseURL, mac });
  await seed?.(context.request, hub);
  const page = await context.newPage();
  await page.goto('/#channel/notes');
  await sidebar(page).locator('[data-channel-drop-slug="notes"]').waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function compact(page) {
  await button(sidebar(page), 'Configure lenses').click();
  await button(page.getByRole('dialog', { name: 'Configure lenses' }), 'Compact icon rail').click();
  await button(sidebar(page), 'Expand sidebar').waitFor();
  assert.equal(await width(page), 42);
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

test('the detent resists jitter, previews without writes and restores the exact expanded width', async t => {
  const page = await fixture(t);
  const handle = slider(page);
  await (await grab(page))(48);
  await page.mouse.up();
  assert.equal(await width(page), 288);
  const before = await prefs(page);
  const move = await grab(page);
  for (const [edge, expected] of [[196, 196], [137, 196], [136, 42], [139, 42], [150, 42], [153, 288], [120, 42]]) {
    await move(edge - 288);
    assert.equal(await width(page), expected, 'drag to ' + edge);
    assert.deepEqual(await prefs(page), before);
    assert.ok(await handle.evaluate(el => el.hasPointerCapture(1) && el.classList.contains('resizing')));
  }
  await page.keyboard.press('Escape');
  await page.mouse.up();
  await assertReleased(page);
  assert.equal(await width(page), 288);
  await (await grab(page))(-180, 6);
  await page.mouse.up();
  assert.deepEqual(await prefs(page), { ...before, compact: true });
  assert.equal(await handle.getAttribute('aria-valuetext'), 'Compact icon rail');
  await page.reload();
  await button(sidebar(page), 'Expand sidebar').waitFor();
  const open = await grab(page);
  await open(62);
  assert.equal(await width(page), 42);
  await open(76);
  assert.equal(await width(page), 288);
  await open(66);
  assert.equal(await width(page), 288);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  await assertReleased(page);
  assert.equal(await width(page), 42);
  await (await grab(page))(82, 6);
  await page.mouse.up();
  await assertReleased(page);
  assert.equal(await width(page), 288);
  assert.deepEqual(await prefs(page), before);
});

test('the slider, double-click, configure menu and expand button work independently of hide and Quiet Mode', async t => {
  const page = await fixture(t);
  const handle = slider(page);
  await handle.press('Home');
  await page.keyboard.press('ArrowLeft');
  assert.equal(await width(page), 42);
  assert.equal(await handle.getAttribute('aria-valuetext'), 'Compact icon rail');
  assert.ok(await handle.evaluate(el => el.matches(':focus-visible')));
  await page.keyboard.press('ArrowLeft');
  assert.equal(await width(page), 42);
  await page.keyboard.press('ArrowRight');
  assert.equal(await width(page), 196);
  await page.keyboard.press('End');
  await compact(page);
  await handle.dblclick();
  assert.equal(await width(page), 360);
  await handle.dblclick();
  assert.equal(await width(page), 240);
  await handle.press('ArrowRight');
  await compact(page);
  const saved = await prefs(page);
  await page.keyboard.press(mod + '+Backslash');
  await sidebar(page).waitFor({ state: 'hidden' });
  await button(page, 'Toggle sidebar').click();
  await button(sidebar(page), 'Expand sidebar').waitFor();
  assert.equal(await width(page), 42);
  await page.keyboard.press(mod + '+Shift+Period');
  await button(page, 'Exit Quiet Mode').waitFor();
  await sidebar(page).waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');
  await sidebar(page).waitFor();
  assert.deepEqual(await prefs(page), saved);
  await button(sidebar(page), 'Expand sidebar').press('Enter');
  await button(sidebar(page), 'Configure lenses').and(page.locator(':focus')).waitFor();
  assert.equal(await width(page), 248);
  await page.keyboard.press('Enter');
  await button(page, 'Compact icon rail').press('Enter');
  await button(sidebar(page), 'Expand sidebar').and(page.locator(':focus')).waitFor();
  await handle.press('Enter');
  assert.equal(await width(page), 240);
  await handle.press('Escape');
  await assertReleased(page);
});

test('compact state syncs between tabs, while a narrow drawer always shows the full 240px sidebar', async t => {
  const page = await fixture(t);
  const other = await page.context().newPage();
  await other.goto('/#channel/notes');
  await channel(other, 'notes').waitFor();
  await slider(page).press('End');
  await compact(page);
  await button(sidebar(other), 'Expand sidebar').waitFor();
  assert.equal(await width(other), 42);
  await page.setViewportSize({ width: 767, height: 700 });
  await button(page, 'Open channels').click();
  await button(sidebar(page), 'Configure lenses').waitFor();
  await page.waitForFunction(() => document.querySelector('[data-wzyrm-part="rail"]').getBoundingClientRect().left === 0);
  assert.equal(await width(page), 240);
  assert.equal(await slider(page).count(), 0);
  assert.equal(await button(sidebar(page), 'Expand sidebar').count(), 0);
  await button(sidebar(page), 'Configure lenses').click();
  assert.equal(await button(page, 'Compact icon rail').count(), 0);
  await page.keyboard.press('Escape');
  await channel(page, 'general').click();
  await sidebar(page).waitFor({ state: 'hidden' });
  await page.setViewportSize({ width: 768, height: 700 });
  await button(sidebar(page), 'Expand sidebar').waitFor();
  assert.equal(await width(page), 42);
  const notes = channel(page, 'notes');
  await notes.hover();
  await assertTip(page, notes, 'notes');
  await button(sidebar(other), 'Expand sidebar').click();
  await button(sidebar(page), 'Configure lenses').waitFor();
  assert.equal(await width(page), 360);
  assert.equal(await sidebar(page).getByRole('tooltip').count(), 0);
  const move = await grab(page);
  await move(-240);
  assert.equal(await width(page), 42);
  await slider(other).press('Home');
  await page.locator('.resize:not(.resizing)').waitFor();
  await page.mouse.up();
  assert.equal(await width(page), 196);
  assert.equal((await prefs(page)).compact, false);
});

test('the Mac overlay spans full width, keeps traffic-light inset invariant, and aligns both rails below it', async t => {
  const page = await fixture(t, { mac: true });
  const header = page.locator('[data-wzyrm-part="header"]');
  const rightRail = page.locator('[data-wzyrm-part="utility-rail"]');
  const toggle = button(page, 'Toggle sidebar');
  const headerBox = await header.boundingBox();
  assert.equal(headerBox.x, 0);
  assert.equal(headerBox.width, page.viewportSize().width);
  assert.ok(Math.abs(headerBox.height - 44) < 0.1);
  assert.ok(Math.abs((await toggle.boundingBox()).x - 88) < 0.1);
  assert.ok((await sidebar(page).boundingBox()).y >= headerBox.y + headerBox.height - 0.5);
  assert.ok((await rightRail.boundingBox()).y >= headerBox.y + headerBox.height - 0.5);
  await compact(page);
  for (const zoom of [0.7, 0.8, 1, 1.25, 1.5]) {
    await page.locator('.mac').first().evaluate((el, value) => el.style.setProperty('--window-zoom', value), zoom);
    const bar = await header.boundingBox();
    assert.ok(await header.evaluate(el => el.hasAttribute('data-tauri-drag-region')));
    assert.ok(Math.abs(bar.height * zoom - 44) < 0.1);
    assert.ok((await slider(page).boundingBox()).y * zoom >= 43.9);
    const expandBox = await button(sidebar(page), 'Expand sidebar').boundingBox();
    const pinnedBox = await rightRail.locator('button').first().boundingBox();
    assert.ok(expandBox.y * zoom >= 44);
    assert.ok(Math.abs(expandBox.y - pinnedBox.y) < 0.5, `left/right rail top alignment mismatch at zoom ${zoom}: ${expandBox.y} vs ${pinnedBox.y}`);
    assert.ok(Math.abs((await toggle.boundingBox()).x * zoom - 88) < 0.1);
    await toggle.click();
    await sidebar(page).waitFor({ state: 'hidden' });
    assert.ok(Math.abs((await toggle.boundingBox()).x * zoom - 88) < 0.1);
    await toggle.click();
    await sidebar(page).waitFor();
  }
});

async function assertTip(page, trigger, text) {
  const tip = sidebar(page).getByRole('tooltip').filter({ hasText: text });
  await tip.waitFor();
  const box = await tip.boundingBox();
  const target = await trigger.boundingBox();
  assert.ok(box.x >= await width(page) + 4 && box.x + box.width < page.viewportSize().width);
  assert.ok(Math.abs(box.y + box.height / 2 - target.y - target.height / 2) <= 1);
  assert.ok(await tip.evaluate(el => el.matches(':popover-open') && !el.closest('[data-workspace-rail]') &&
    el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight));
}

for (const height of [600, 900]) {
  test('at ' + height + 'px the middle scrolls through 50 channels and keeps tooltips and pinned actions reachable', async t => {
    const page = await fixture(t, { height, seed: async api => {
      for (let i = 1; i <= 50; i++) await post(api, 'channels', { name: 'take-' + i, icon: 'tape-reel', tint: 'teal' });
      await post(api, 'channels/take-10/items', { body: 'Field recording' });
    } });
    await compact(page);
    const side = sidebar(page);
    const scroller = list(page);
    const pinned = ['Expand sidebar', 'Quick Find', 'Recently Deleted', 'Add a device', 'Settings'];
    const geometry = () => Promise.all(pinned.map(label => button(side, label).boundingBox()));
    const start = await geometry();
    assert.ok(await scroller.locator('[data-channel-drop-slug]').count() > 50);
    assert.ok(await scroller.evaluate(el => el.scrollHeight > el.clientHeight * 2 &&
      getComputedStyle(el).overflowY === 'auto' && getComputedStyle(el).scrollbarWidth === 'none' &&
      el.scrollWidth === el.clientWidth));
    await scroller.hover();
    await page.mouse.wheel(0, 550);
    await page.waitForFunction(() => document.querySelector('[data-workspace-rail]').scrollTop >= 500);
    const take = channel(page, 'take-10');
    await take.hover();
    await assertTip(page, take, 'take-10 (1)');
    // Leave the pointer over the scroller while the keyboard moves the list underneath it.
    await take.press('ArrowDown');
    for (let i = 12; i <= 37; i++) await page.keyboard.press('ArrowDown');
    const focused = channel(page, 'take-37');
    await focused.and(page.locator(':focus-visible')).waitFor();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    const viewport = await scroller.boundingBox();
    const target = await focused.boundingBox();
    assert.ok(target.y >= viewport.y + 4 && target.y + target.height <= viewport.y + viewport.height - 4,
      'the 2px keyboard focus outline and its offset must both fit in the scroller');
    await assertTip(page, focused, 'take-37');
    const previous = channel(page, 'take-36');
    await previous.hover();
    await assertTip(page, previous, 'take-36');
    assert.ok(await focused.evaluate(el => el === document.activeElement));
    await page.keyboard.press('ArrowUp');
    await previous.and(page.locator(':focus')).waitFor();
    await page.keyboard.press('End');
    const scratch = button(side, 'Scratchpad');
    await scratch.and(page.locator(':focus')).waitFor();
    await assertTip(page, scratch, 'Scratchpad');
    assert.deepEqual(await geometry(), start);
    await page.keyboard.press('Home');
    await button(side, 'Everything').and(page.locator(':focus')).waitFor();
    await scroller.hover();
    await page.mouse.wheel(0, 4000);
    await page.waitForFunction(() => {
      const list = document.querySelector('[data-workspace-rail]');
      return list.scrollTop + list.clientHeight >= list.scrollHeight - 1;
    });
    assert.deepEqual(await geometry(), start);
    for (const label of pinned.slice(1)) {
      const action = button(side, label);
      await action.hover();
      await assertTip(page, action, label);
      if (label === 'Settings' || label === 'Quick Find') assert.ok(await side.getByRole('tooltip').locator('kbd').innerText());
      await action.click();
      const panel = label === 'Quick Find' ? page.getByRole('combobox', { name: 'Quick Find' })
        : page.getByRole('dialog', { name: label });
      await panel.waitFor();
      await page.keyboard.press('Escape');
      await panel.waitFor({ state: 'hidden' });
    }
  });
}

test('compact controls mirror the right rail across themes and retain the configured lenses and device indicator', async t => {
  const page = await fixture(t, { seed: async api => {
    const cat = await post(api, 'categories', { name: 'Studio', icon: 'arch-folder', tint: 'sage' });
    await post(api, 'channels', { name: 'visual', icon: 'crest-star', tint: 'sky', category_id: cat.id });
    await post(api, 'channels/visual/threads', { title: 'Drafts' });
  } });
  const side = sidebar(page);
  await button(side, 'Configure lenses').click();
  await button(page, 'Move From devices up').click();
  await page.getByRole('checkbox', { name: 'Audio' }).uncheck();
  await button(page, 'Compact icon rail').click();
  const lenses = side.locator('[data-lens]');
  const order = await lenses.evaluateAll(els => els.map(el => el.dataset.lens));
  assert.deepEqual(order, ['recent', 'everything', 'media', 'link', 'file', 'pinned']);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
    assert.ok((await page.request.put('/api/v1/prefs', { data: { theme } })).ok());
    await page.locator('html[data-theme="' + theme + '"]').waitFor();
    const faults = await side.evaluate(rail => {
      const right = document.querySelector('[data-wzyrm-part="utility-rail"]');
      const faults = [];
      if (rail.offsetWidth !== right.offsetWidth || getComputedStyle(rail).backgroundColor !== getComputedStyle(right).backgroundColor ||
        getComputedStyle(rail).borderRight !== getComputedStyle(right).borderLeft) faults.push('surface');
      const radius = getComputedStyle(right.querySelector('button')).borderRadius;
      for (const node of rail.querySelectorAll('button')) {
        const box = node.getBoundingClientRect();
        const icon = node.querySelector('svg[width="16"]')?.getBoundingClientRect();
        if (!node.ariaLabel || box.width !== 32 || box.height !== 32 || getComputedStyle(node).borderRadius !== radius ||
            icon?.width !== 16 || icon.height !== 16 || icon.x + 8 !== rail.offsetWidth / 2 || icon.y !== box.y + 8 ||
            getComputedStyle(node).transitionDuration !== '0s') faults.push(node.ariaLabel);
      }
      return faults;
    });
    assert.deepEqual(faults, [], theme);
  }
  await post(page.request, 'channels/general/items', { body: 'Incoming', source_device: 'Camera' });
  const devices = button(side, 'From devices');
  await devices.locator('.indicator').waitFor();
  await devices.hover();
  await assertTip(page, devices, 'New saves from another device');
  await devices.click();
  await devices.locator('.indicator').waitFor({ state: 'detached' });
  assert.equal(await devices.getAttribute('aria-current'), 'page');
  assert.deepEqual(await lenses.evaluateAll(els => els.map(el => el.dataset.lens)), order);
});

test('channel and thread states, category folds, symbol picker and editing survive in the compact rail', async t => {
  const page = await fixture(t, { seed: async api => {
    const cat = await post(api, 'categories', { name: 'Studio', icon: 'arch-folder', tint: 'sage' });
    await post(api, 'channels', { name: 'visual', icon: 'crest-star', tint: 'sky', category_id: cat.id });
    await post(api, 'channels/visual/threads', { title: 'Sketches' });
  } });
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await compact(page);
  const side = sidebar(page);
  const category = button(side, 'Studio');
  const visual = channel(page, 'visual');
  const thread = button(side, 'Sketches');
  const row = visual.locator('..');
  await category.click();
  await visual.waitFor({ state: 'detached' });
  assert.equal(await category.getAttribute('aria-expanded'), 'false');
  await category.click();
  await visual.locator('[data-symbol="crest-star"]').waitFor();
  assert.equal(await row.getAttribute('data-row-tint'), 'sky');
  const wash = () => row.evaluate(el => getComputedStyle(el).backgroundColor);
  const idle = await wash();
  await visual.hover();
  const hovered = await wash();
  await visual.click();
  await page.waitForURL('**/#channel/visual');
  assert.equal(await visual.getAttribute('aria-current'), 'page');
  assert.equal(new Set([idle, hovered, await wash()]).size, 3);
  await thread.click();
  await page.waitForURL('**/#channel/visual/thread/*');
  assert.equal(await thread.getAttribute('aria-current'), 'page');
  assert.ok(await row.evaluate(el => el.classList.contains('thread-parent') && !el.classList.contains('active')));
  await visual.hover();
  await assertTip(page, visual, 'Sketches');
  await visual.click({ button: 'right' });
  await menuItem(page, 'Delete Channel').waitFor();
  await menuItem(page, 'Collapse threads').click();
  await thread.waitFor({ state: 'detached' });
  assert.equal(await visual.getAttribute('aria-current'), 'location');
  await visual.press('ArrowRight');
  await thread.waitFor();
  const other = await page.context().newPage();
  await other.goto(page.url());
  await button(sidebar(other), 'Sketches').focus();
  await visual.press('ArrowLeft');
  await channel(other, 'visual').and(other.locator(':focus')).waitFor();
  await other.close();
  await visual.click({ button: 'right' });
  await menuItem(page, 'Expand threads').click();
  await thread.waitFor();
  await visual.click({ button: 'right' });
  await page.locator('[data-cm-action="open-symbol-picker"]').click();
  const picker = page.locator('[data-symbol-menu-mode="picker"]');
  await button(picker, 'Row tint: Amber').click();
  await picker.locator('[data-grid-idx] [data-symbol="swatch-grid"]').click();
  await visual.locator('[data-symbol="swatch-grid"]').waitFor();
  assert.equal(await row.getAttribute('data-row-tint'), 'amber');
  await visual.click({ button: 'right' });
  await menuItem(page, 'Rename Channel').click();
  const input = page.getByLabel('Rename #visual', { exact: true });
  assert.ok((await input.boundingBox()).width > 196);
  await input.fill('storyboard');
  await input.press('Enter');
  await channel(page, 'storyboard').waitFor();
  assert.equal(await width(page), 42);
  await category.click({ button: 'right' });
  await menuItem(page, 'New Channel Here').click();
  const name = page.getByLabel('Channel name', { exact: true });
  await name.fill('palette');
  await name.press('Enter');
  await channel(page, 'palette').waitFor();
  await page.reload();
  await channel(page, 'storyboard').locator('[data-symbol="swatch-grid"]').waitFor();
  assert.equal(await channel(page, 'storyboard').locator('..').getAttribute('data-row-tint'), 'amber');
  await category.click();
  await channel(page, 'palette').waitFor({ state: 'detached' });
});

test('favorites, saved views, channel reordering and multi-select keep the same keyboard order', async t => {
  const page = await fixture(t, { seed: async api => {
    await post(api, 'views', { name: 'Proofs', query: 'type:image' });
    for (const name of ['design', 'textures', 'motion']) await post(api, 'channels', { name });
  } });
  await compact(page);
  const side = sidebar(page);
  const favorite = side.getByRole('region', { name: 'Favorites' });
  for (const entry of [channel(page, 'notes'), button(side, 'Proofs')]) {
    await entry.click({ button: 'right' });
    await menuItem(page, 'Add to Favorites').click();
  }
  await button(favorite, 'notes').waitFor();
  await button(favorite, 'Proofs').waitFor();
  assert.equal(await channel(page, 'notes').count(), 1);
  await button(favorite, 'Proofs').click({ button: 'right' });
  await menuItem(page, 'Edit saved view').click();
  const input = page.getByLabel('View name', { exact: true });
  await input.fill('Image proofs');
  await input.press('Enter');
  await button(favorite, 'Image proofs').waitFor();
  const design = channel(page, 'design');
  const textures = channel(page, 'textures');
  const motion = channel(page, 'motion');
  await design.click({ modifiers: [mod] });
  await motion.click({ modifiers: ['Shift'] });
  const selected = side.locator('[data-channel-selected]');
  assert.equal(await selected.count(), 3);
  await textures.dispatchEvent('click', { ctrlKey: true });
  assert.equal(await selected.count(), 2);
  await motion.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Merge 2 channels' }).click();
  await page.getByRole('dialog', { name: 'Merge 2 channels' }).waitFor();
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  assert.equal(await selected.count(), 0);
  const order = () => side.locator('[data-channel-drop-slug]').evaluateAll(nodes => nodes.map(el => el.dataset.channelDropSlug));
  const before = await order();
  for (const key of ['ArrowDown', 'ArrowUp']) {
    const moved = page.waitForResponse('**/api/v1/channels/reorder');
    await design.press('Alt+' + key);
    assert.ok((await moved).ok());
    await design.and(page.locator(':focus')).waitFor();
    assert.equal((await order()).indexOf('design'), before.indexOf('design') + Number(key === 'ArrowDown'));
  }
  assert.deepEqual(await order(), before);
  assert.equal(before.at(-1), '_');
});

test('external drops target the compact channel or its visible thread, leaving the current draft untouched', async t => {
  let destination, thread, file;
  const page = await fixture(t, { seed: async (api, hub) => {
    destination = await post(api, 'channels', { name: 'print' });
    thread = await post(api, 'channels/print/threads', { title: 'Proofs' });
    file = join(hub.home, 'type.txt');
    await writeFile(file, 'Margins');
  } });
  await compact(page);
  const input = page.locator('main textarea');
  const target = channel(page, 'print');
  await input.fill('Current draft');
  await target.focus();
  // Shrinking the sidebar can dispatch pointerleave after focus has already moved.
  await sidebar(page).evaluate(el => el.dispatchEvent(new PointerEvent('pointerleave', {
    pointerType: 'mouse', relatedTarget: document.querySelector('main')
  })));
  assert.ok(await target.evaluate(el => el === document.activeElement));
  await page.keyboard.press('ArrowLeft');
  await page.locator('[data-sidebar-thread]').waitFor({ state: 'detached' });
  const session = await page.context().newCDPSession(page);
  const footer = button(sidebar(page), 'Settings');
  const pinned = await footer.boundingBox();
  async function drop(on, threadId) {
    await on.scrollIntoViewIfNeeded();
    const box = await on.boundingBox();
    const drag = type => session.send('Input.dispatchDragEvent', {
      type, x: box.x + box.width / 2, y: box.y + box.height / 2,
      data: { items: [], files: [file], dragOperationsMask: 1 }
    });
    await drag('dragEnter');
    await drag('dragOver');
    if (!threadId) {
      assert.equal(await on.getAttribute('data-channel-drop-active'), 'true');
      assert.ok(await on.evaluate(el => getComputedStyle(el.parentElement).outlineStyle === 'solid'));
    }
    assert.deepEqual(await footer.boundingBox(), pinned);
    const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
    await drag('drop');
    const item = await (await saved).json();
    assert.equal(item.channel_id, destination.id);
    assert.equal(item.thread_id ?? null, threadId);
    assert.equal(item.attachments[0].filename, 'type.txt');
    assert.equal(await input.inputValue(), 'Current draft');
    assert.equal(await on.getAttribute('data-channel-drop-active'), null);
  }
  await drop(target, null);
  assert.deepEqual((await prefs(page)).collapsedChannels, [destination.id]);
  await target.press('ArrowRight');
  await drop(button(sidebar(page), 'Proofs'), thread.id);
});

test('Shelf copies and workspace moves highlight the folded channel and never land in its thread', async t => {
  let target, item;
  const page = await fixture(t, { seed: async api => {
    const cat = await post(api, 'categories', { name: 'Projects' });
    target = await post(api, 'channels', { name: 'visual', category_id: cat.id, icon: 'crest-star', tint: 'amber' });
    await post(api, 'channels/visual/threads', { title: 'Thumbnails' });
    item = await post(api, 'channels/notes/items', { body: 'Look book' });
  } });
  await compact(page);
  const row = channel(page, 'visual');
  await row.press('ArrowLeft');
  const category = button(sidebar(page), 'Projects');
  await category.click();
  await row.waitFor({ state: 'detached' });
  const article = page.locator('article[data-item-id="' + item.id + '"]');
  await article.hover();
  await button(article, 'More').click();
  await menuItem(page, 'Add to Shelf').click();
  async function drag(source) {
    const from = await source.boundingBox();
    const over = await category.boundingBox();
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(from.x + 12, from.y - 42, { steps: 4 });
    await page.mouse.move(over.x + over.width / 2, over.y + over.height / 2, { steps: 8 });
    await row.waitFor();
    const to = await row.boundingBox();
    await page.mouse.move(to.x + to.width / 2, to.y + to.height / 2, { steps: 8 });
    await row.and(page.locator('[data-channel-drop-active]')).waitFor();
    assert.ok(await row.evaluate(el => el.parentElement.classList.contains('drop')));
  }
  await drag(page.locator('[data-wzyrm-part="shelf"] button.grip'));
  const copied = page.waitForResponse(r => r.url().endsWith('/items/copy'));
  await page.mouse.up();
  const [copy] = await (await copied).json();
  assert.equal(copy.channel_id, target.id);
  assert.ok(!copy.thread_id);
  await row.waitFor({ state: 'detached' });
  await article.hover();
  await drag(article.locator('[data-move-item-grip]'));
  await page.mouse.up();
  await article.waitFor({ state: 'detached' });
  const entries = await (await page.request.get('/api/v1/channels/visual/items')).json();
  assert.ok(entries.some(entry => entry.id === item.id && !entry.thread_id));
  await row.waitFor({ state: 'detached' });
  assert.equal(await category.getAttribute('aria-expanded'), 'false');
  assert.deepEqual((await prefs(page)).collapsedChannels, [target.id]);
});

test('Space peeks after a rail click, and reversals through the notch keep the mounted Media grid decoded', async t => {
  const page = await fixture(t, { seed: async api => {
    const icon = await (await api.get('/icon-192.png')).body();
    for (let i = 0; i < 12; i++) {
      const res = await api.post('/api/v1/channels/notes/items', {
        multipart: { files: { name: 'proof-' + i + '.png', mimeType: 'image/png', buffer: icon } }
      });
      assert.ok(res.ok());
    }
  } });
  await compact(page);
  await button(sidebar(page), 'Media').click();
  const tiles = page.locator('[data-sheet-cell]');
  const first = tiles.first().locator('[data-preview-id]');
  await first.hover();
  await page.keyboard.down('Space');
  const peek = page.locator('[data-wzyrm-part="lightbox"][data-peek]');
  await peek.waitFor();
  await page.keyboard.up('Space');
  await peek.waitFor({ state: 'detached' });
  await page.waitForFunction(() => {
    const images = [...document.querySelectorAll('[data-sheet-cell] img')];
    return images.length === 12 && images.every(img => img.complete && img.naturalWidth);
  });
  await page.evaluate(() => {
    const images = [...document.querySelectorAll('[data-sheet-cell] img')];
    let blankFrames = 0, frames = 0, frame;
    function sample() {
      frames++;
      if (images.some(img => !img.isConnected || !img.complete || !img.naturalWidth)) blankFrames++;
      frame = requestAnimationFrame(sample);
    }
    window.stopSampling = () => {
      cancelAnimationFrame(frame);
      return { frames, blankFrames };
    };
    sample();
  });
  const move = await grab(page);
  for (const delta of [200, 260, 15, 288, 5]) await move(delta, 6);
  await page.mouse.up();
  await assertReleased(page);
  assert.equal(await width(page), 42);
  const { frames, blankFrames } = await page.evaluate(() => window.stopSampling());
  assert.ok(frames >= 5);
  assert.equal(blankFrames, 0);
  assert.equal(await tiles.count(), 12);
});
