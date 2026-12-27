// Run with Playwright and WZYRM_TEST_DAEMON pointing at the freshly embedded UI.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { renderWav } from '../../src/lib/sampler/dsp/renderWav.ts';
import { defaultPatch } from '../../src/lib/sampler/types.ts';
import { closeContext, startHub } from './hub.mjs';

const { chromium, request } = createRequire(import.meta.url)('playwright');
const names = ['Everything', 'From devices', 'Media', 'Audio', 'Links', 'Files', 'Pinned'];
const themes = ['light', 'paper', 'mono', 'dark', 'charcoal'];
const button = (root, name) => root.getByRole('button', { name, exact: true });
let hub, browser, api, views;

async function post(data, file) {
  const response = await api.post('/api/v1/channels/general/items', file ? { multipart: { ...data, files: file } } : { data });
  assert.equal(response.status(), 201);
  return response.json();
}

before(async () => {
  hub = await startHub();
  api = await request.newContext({ baseURL: hub.baseURL });
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const note = await post({ body: 'Studio memo' });
  const phone = await post({ body: 'Field recording', source_device: 'Phone' });
  const image = await post({}, { name: 'proof.png', mimeType: 'image/png', buffer: await (await api.get('/icon-512.png')).body() });
  const audio = await post({}, {
    name: 'take.wav', mimeType: 'audio/wav',
    buffer: Buffer.from(renderWav({ left: new Float32Array(48000), sampleRate: 48000 }, defaultPatch(1)))
  });
  const link = await post({ body: hub.baseURL + '/guide' });
  const pin = await post({ body: 'Final take', pinned: true });
  views = [
    ['everything', 'article', note], ['recent', '[data-wzyrm-part="recent"] article', phone],
    ['media', '[data-sheet-cell]', image], ['audio', '[data-audio-row]', audio],
    ['link', 'article', link], ['file', '[data-file-row]', image], ['pinned', 'article', pin]
  ];
});

after(async () => {
  await browser?.close();
  await api?.dispose();
  await hub?.close();
});

async function open(t, width = 1280, height = 800, theme = 'light') {
  const mobile = width < 768;
  const page = await browser.newPage({
    baseURL: hub.baseURL, viewport: { width, height }, hasTouch: mobile, isMobile: mobile, serviceWorkers: 'block'
  });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.setDefaultTimeout(5000);
  t.after(async () => {
    await closeContext(page.context());
    assert.deepEqual(errors, []);
  });
  assert.ok((await api.put('/api/v1/prefs', { data: { theme } })).ok());
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
  const rail = page.locator('[data-wzyrm-part="rail"]');
  const nav = rail.getByRole('navigation', { name: 'Views' });
  const reveal = async () => {
    if (mobile) await button(page, 'Open channels').tap();
    await nav.waitFor();
  };
  await reveal();
  return { page, rail, nav, reveal };
}

for (const [width, height] of [[1440, 900], [390, 844]]) {
  test('each field tile opens its own feed and marks the current page at ' + width, async t => {
    const { page, rail, nav, reveal } = await open(t, width, height);
    for (const [i, [id, selector, item]] of views.entries()) {
      const tile = button(nav, names[i]);
      if (width === 390) await tile.tap();
      else await tile.click();
      await page.waitForURL('**/#lens/' + id);
      assert.equal(await page.locator('[data-wzyrm-part="header"] h1').innerText(), names[i]);
      await page.locator(`main ${selector}[data-item-id="${item.id}"]`).waitFor();
      if (width === 390) await rail.and(page.locator('[inert]')).waitFor({ state: 'attached' });
      await reveal();
      assert.equal(await nav.locator('[aria-current="page"]').getAttribute('aria-label'), names[i]);
    }
    await rail.locator('[data-channel-drop-slug="general"]').click();
    await page.waitForURL('**/#channel/general');
    await reveal();
    assert.equal(await nav.locator('[aria-current]').count(), 0);
  });
}

test('keyboard focus follows tile rows, preserves history and returns to channels', async t => {
  const { page, nav, rail } = await open(t);
  const current = async name => button(nav, name).and(page.locator('[aria-current="page"]')).waitFor();
  await button(rail, 'Quick Find').focus();
  const step = async (key, name) => {
    await page.keyboard.press(key);
    await button(nav, name).and(page.locator(':focus-visible')).waitFor();
  };
  await step('Tab', 'Everything');
  await step('ArrowDown', 'From devices');
  await step('ArrowRight', 'Media');
  await page.keyboard.press('Enter');
  await current('Media');
  await step('ArrowDown', 'Links');
  await step('ArrowDown', 'Pinned');
  await step('ArrowLeft', 'Files');
  await page.locator('[data-sheet-cell] [data-preview-id]').first().hover();
  await page.keyboard.press('Space');
  await current('Files');
  await page.keyboard.press('Alt+ArrowLeft');
  await current('Media');
  await page.keyboard.press('Alt+ArrowLeft');
  await rail.locator('[data-channel-drop-slug="general"][aria-current="page"]').waitFor();
  await page.keyboard.press('Alt+ArrowRight');
  await current('Media');
  await page.keyboard.press('Alt+ArrowRight');
  await current('Files');
  await button(nav, 'Files').press('ArrowDown');
  await rail.locator('[data-channel-drop-slug="general"]:focus-visible').waitFor();
});

test('Home and arrows reveal complete outlines in a scrolled sidebar', async t => {
  const { page, rail, nav } = await open(t, 1280, 340);
  await rail.locator('[data-channel-drop-slug="_"]').press('End');
  assert.ok(await nav.evaluate(node => node.parentElement.scrollTop > 0));
  for (const [key, name] of [
    ['Home', 'Everything'], ['ArrowDown', 'From devices'], ['ArrowDown', 'Audio'],
    ['ArrowRight', 'Links'], ['ArrowDown', 'Pinned'], ['ArrowUp', 'Links'],
    ['ArrowUp', 'Media'], ['ArrowUp', 'Everything']
  ]) {
    await page.keyboard.press(key);
    assert.ok(await button(nav, name).evaluate(focusFits), key + '/' + name);
  }
});

test('a pointer click on Media still allows Space to peek at the hovered image', async t => {
  const { page, nav } = await open(t);
  await button(nav, 'Media').click();
  await page.locator('[data-sheet-cell] [data-preview-id]').first().hover();
  await page.keyboard.down('Space');
  const preview = page.locator('[data-wzyrm-part="lightbox"]');
  await preview.getByText('Peek', { exact: true }).waitFor();
  await page.keyboard.up('Space');
  await preview.waitFor({ state: 'detached' });
});

test('only live device saves mark Devices and the mark clears on visit, Show or deletion', async t => {
  const { page, nav } = await open(t);
  const devices = button(nav, 'From devices');
  const dot = devices.locator('.arrival');
  const positions = () => nav.locator('button').evaluateAll(nodes => nodes.map(b => b.getBoundingClientRect().toJSON()));
  const before = await positions();
  const local = await post({ body: 'Local note' });
  await page.locator(`main article[data-item-id="${local.id}"]`).waitFor();
  assert.equal(await dot.count(), 0);
  const send = async body => {
    const item = await post({ body, source_device: 'Studio phone' });
    const toast = page.locator(`[data-item-id-arrived="${item.id}"]`);
    await toast.waitFor();
    return { item, toast };
  };
  const first = await send('From the field');
  await dot.waitFor();
  assert.deepEqual(await positions(), before);
  assert.equal(await devices.innerText(), 'Devices');
  await nav.getByRole('button', { name: 'From devices', description: 'New saves from another device' }).waitFor();
  await button(first.toast, 'Dismiss arrival').click();
  await first.toast.waitFor({ state: 'detached' });
  assert.ok(await dot.isVisible());
  await devices.click();
  await page.locator(`[data-wzyrm-part="recent"] article[data-item-id="${first.item.id}"]`).waitFor();
  await dot.waitFor({ state: 'detached' });
  await send('Already looking');
  await button(nav, 'Everything').click();
  assert.equal(await dot.count(), 0);
  const second = await send('Keep this one');
  const third = await send('Another take');
  await button(third.toast, 'Show').click();
  await page.waitForURL('**/#channel/general');
  assert.ok(await dot.isVisible());
  assert.ok((await api.delete('/api/v1/items/' + second.item.id)).ok());
  await dot.waitFor({ state: 'detached' });
  assert.deepEqual(await positions(), before);
});

test('live totals and the device mark follow a moved save when its channel is deleted', async t => {
  const { nav, page } = await open(t);
  const created = await api.post('/api/v1/channels', { data: { name: 'Outtakes' } });
  assert.equal(created.status(), 201);
  const channel = await created.json();
  const count = button(nav, 'Everything').locator('.lens-count');
  const start = Number(await count.innerText());
  const item = await post({ source_device: 'Studio phone', body: 'Alternate cut' });
  const article = page.locator(`main article[data-item-id="${item.id}"]`);
  await article.waitFor();
  await nav.locator('.arrival').waitFor();
  await count.getByText(String(start + 1), { exact: true }).waitFor();
  assert.ok((await api.patch('/api/v1/items/' + item.id, { data: { channel_slug: channel.slug } })).ok());
  await article.waitFor({ state: 'detached' });
  assert.ok(await nav.locator('.arrival').isVisible());
  assert.ok((await api.delete('/api/v1/channels/' + channel.id)).ok());
  await nav.locator('.arrival').waitFor({ state: 'detached' });
  await count.getByText(String(start), { exact: true }).waitFor();
});

test('a lone Devices lens spans the rail and resetting restores the default grid', async t => {
  const { page, rail, nav } = await open(t);
  await rail.getByRole('slider', { name: 'Sidebar width' }).press('Home');
  const settings = page.getByRole('dialog', { name: 'Configure lenses' });
  await button(rail, 'Configure lenses').click();
  for (const name of names.filter(name => name !== 'From devices')) {
    await settings.getByRole('checkbox', { name }).uncheck();
  }
  assert.ok(await settings.getByRole('checkbox', { name: 'From devices' }).isDisabled());
  await page.keyboard.press('Escape');
  await post({ source_device: 'Camera', body: 'First take' });
  const devices = button(nav, 'From devices');
  await devices.locator('.arrival').waitFor();
  assert.equal(await devices.innerText(), 'From devices');
  assert.deepEqual(await devices.boundingBox(), await nav.boundingBox());
  assert.ok(await devices.evaluate(node => node.scrollWidth <= node.clientWidth));
  await button(rail, 'Configure lenses').click();
  await button(settings, 'Reset lenses').click();
  await page.keyboard.press('Escape');
  assert.deepEqual(await nav.locator('button').evaluateAll(nodes => nodes.map(node => node.ariaLabel)), names);
  await devices.locator('.arrival').waitFor();
  assert.equal(await devices.innerText(), 'Devices');
  assert.deepEqual(await nav.evaluate(measureTiles), [], '196px with arrival dot');
});

function measureTiles(nav) {
  const buttons = [...nav.querySelectorAll('button')];
  const box = nav.getBoundingClientRect();
  const faults = [];
  const near = (a, b) => Math.abs(a - b) < 0.15;
  const touch = matchMedia('(pointer: coarse), (width < 48rem)').matches;
  const wideHeight = touch ? 40 : 30;
  const rowHeight = touch ? 38 : 28;
  const gap = 2;
  const width = (box.width - gap) / 2;
  for (const [index, button] of buttons.entries()) {
    const r = button.getBoundingClientRect(), css = getComputedStyle(button);
    const check = (ok, reason) => { if (!ok) faults.push(button.ariaLabel + ' ' + reason); };
    const col = index ? (index - 1) % 2 : 0;
    const row = index ? Math.floor((index - 1) / 2) : 0;
    const x = index ? col * (width + gap) : 0;
    const y = index ? wideHeight + gap + row * (rowHeight + gap) : 0;
    check(near(r.x - box.x, x) && near(r.y - box.y, y), 'position');
    check(near(r.height, index ? rowHeight : wideHeight) && near(r.width, index ? width : box.width), 'size');
    check(css.borderWidth === '1px' && css.borderRadius === '6px', 'edge');
    check(button.scrollWidth <= button.clientWidth && button.scrollHeight <= button.clientHeight, 'overflow');
    const children = [...button.children].filter(el => !el.hidden);
    const [iconEl, labelEl, tailEl] = children;
    const [icon, label, tail] = children.map(el => el.getBoundingClientRect());
    check(icon.width === (index ? 14 : 16), 'icon');
    check(labelEl.scrollWidth <= labelEl.clientWidth + 0.5, 'truncated label');
    check(near(icon.right + (index ? 5 : 10), label.left) &&
      Math.abs((icon.top + icon.height / 2) - (label.top + label.height / 2)) <= 1.5 &&
      (!tail || label.right + 4 <= tail.left), 'alignment');
    for (const child of [icon, label, tail].filter(Boolean)) {
      check(child.left >= r.left && child.right <= r.right && child.top > r.top && child.bottom < r.bottom, 'clipped child');
    }
    check(button.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2)), 'obscured');
  }
  if (nav.parentElement.scrollWidth > nav.parentElement.clientWidth || document.body.scrollWidth > innerWidth) faults.push('horizontal scroll');
  return faults;
}

function focusFits(button) {
  const css = getComputedStyle(button);
  if (!button.matches(':focus-visible') || css.outlineStyle !== 'solid' || css.outlineWidth !== '2px') return false;
  const reach = parseFloat(css.outlineWidth) + parseFloat(css.outlineOffset);
  const r = button.getBoundingClientRect();
  for (let el = button.parentElement; el; el = el.parentElement) {
    if (getComputedStyle(el).overflow === 'visible') continue;
    const b = el.getBoundingClientRect();
    if (r.left - reach < b.left || r.top - reach < b.top || r.right + reach > b.right || r.bottom + reach > b.bottom) return false;
  }
  return true;
}

for (const [width, height] of [[1440, 900], [1280, 800], [390, 844]]) {
  test('field tile geometry and focus clearance in all themes at ' + width + '×' + height, async t => {
    const { page, nav, rail, reveal } = await open(t, width, height);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await button(nav, 'Media').click();
    await page.locator('[data-wzyrm-part="contact-sheet"]').waitFor();
    await reveal();
    await page.waitForFunction(() => document.querySelector('[data-wzyrm-part="rail"]').getBoundingClientRect().x === 0);
    const handle = rail.getByRole('slider', { name: 'Sidebar width' });
    const expected = names.map(name => name === 'From devices' ? 'Devices' : name);
    assert.deepEqual(await nav.locator('button > span:first-of-type').allInnerTexts(), expected);
    for (const theme of themes) {
      assert.ok((await api.put('/api/v1/prefs', { data: { theme } })).ok());
      await page.locator(`html[data-theme="${theme}"]`).waitFor();
      for (const key of width === 390 ? [null] : ['Enter', 'Home', 'End']) {
        if (key) await handle.press(key);
        const label = [theme, width, key].join('/');
        assert.deepEqual(await nav.evaluate(measureTiles), [], label);
        await button(rail, 'Quick Find').focus();
        for (const name of names) {
          await page.keyboard.press('Tab');
          assert.ok(await button(nav, name).evaluate(focusFits), label + '/' + name);
        }
      }
    }
  });
}

function contrast(tile) {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  function luminance(...colors) {
    ctx.clearRect(0, 0, 1, 1);
    for (const color of colors) {
      ctx.fillStyle = color;
      ctx.fillRect(0, 0, 1, 1);
    }
    const [r, g, b] = Array.from(ctx.getImageData(0, 0, 1, 1).data, x => x / 255)
      .map(c => c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4);
    return .2126 * r + .7152 * g + .0722 * b;
  }
  function ratio(a, b) { return (Math.max(a, b) + .05) / (Math.min(a, b) + .05); }
  const rail = getComputedStyle(tile.closest('aside')).backgroundColor;
  const style = getComputedStyle(tile);
  const fills = [rail, style.backgroundColor];
  const bg = luminance(...fills);
  const edge = luminance(...fills, style.borderTopColor);
  const ink = selector => ratio(bg, luminance(...fills, getComputedStyle(tile.querySelector(selector)).color));
  return {
    bg,
    text: ink('span'), icon: ink('svg'), count: tile.querySelector('.lens-count') && ink('.lens-count'),
    focus: ratio(luminance(rail), luminance(rail, style.outlineColor)),
    border: Math.min(ratio(bg, edge), ratio(luminance(rail), edge)),
    dot: tile.querySelector('.arrival') && ratio(bg, luminance(...fills, getComputedStyle(tile.querySelector('.arrival')).backgroundColor))
  };
}

test('tile labels, controls, selection and focus meet contrast targets over the composited theme colors', async t => {
  const { nav, page } = await open(t);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const count = button(nav, 'Everything').locator('.lens-count');
  const start = Number(await count.innerText());
  await post({ body: 'Incoming proof', source_device: 'Camera' });
  await count.getByText(String(start + 1), { exact: true }).waitFor();
  await nav.locator('.arrival').waitFor();
  const minima = {};
  async function check(theme, name) {
    const target = button(nav, name);
    await page.mouse.move(500, 80);
    await page.keyboard.press('Tab');
    await target.focus();
    const active = await target.getAttribute('aria-current') === 'page';
    let restingBg;
    for (const hovered of [false, true]) {
      if (hovered) await target.hover();
      const { bg, ...values } = await target.evaluate(contrast);
      if (!active) {
        if (hovered) assert.notEqual(bg, restingBg, theme + ' hover should shift flat row fill');
        else restingBg = bg;
      }
      for (const [part, value] of Object.entries(values)) {
        if (value === null) continue;
        if (part === 'border' && !active) continue;
        const required = ['text', 'count'].includes(part) ? 4.5 : 3;
        assert.ok(value >= required, [theme, name, hovered, part, value].join('/'));
        minima[part] = Math.min(minima[part] ?? Infinity, value);
      }
    }
  }
  for (const theme of themes) {
    assert.ok((await api.put('/api/v1/prefs', { data: { theme } })).ok());
    await page.locator(`html[data-theme="${theme}"]`).waitFor();
    for (const selected of ['Media', 'Everything']) {
      await button(nav, selected).click();
      for (const name of ['Everything', 'From devices', 'Media']) await check(theme, name);
    }
  }
  t.diagnostic(JSON.stringify(minima));
});

test('the narrowest sidebar fits empty, single, and large totals without shifting tiles', async t => {
  const { page, rail, nav } = await open(t);
  await rail.getByRole('slider', { name: 'Sidebar width' }).press('Home');
  const anchor = button(nav, 'Everything');
  const before = await nav.boundingBox();
  let total;
  await page.route(/\/api\/v1\/(bootstrap|status)\b/, async route => {
    const response = await route.fetch();
    const json = await response.json();
    (json.status ?? json).hub.item_count = total;
    await route.fulfill({ response, json });
  });
  for (const [value, expected] of [[0, ''], [9, '9'], [148, '148'], [12846, '12.8k'], [99999, '100k']]) {
    total = value;
    await page.reload();
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
    assert.equal((await rail.boundingBox()).width, 196);
    assert.deepEqual(await nav.boundingBox(), before);
    assert.deepEqual(await nav.evaluate(measureTiles), [], String(value));
    assert.deepEqual(await anchor.locator('.lens-count').allInnerTexts(), value ? [expected] : []);
    if (value) {
      const description = value.toLocaleString() + ' items in library';
      await nav.getByRole('button', { name: 'Everything', description, exact: true }).waitFor();
    }
  }
});

test('custom theme CSS reaches the rail, individual lenses, and current page', async t => {
  const css = `[data-wzyrm-part="rail"] { --radius-control: 11px; }
    [data-wzyrm-part="rail"] [data-wzyrm-part="lenses"] [data-lens="media"][aria-current="page"] { --custom-selection: yes; }`;
  const response = await api.post('/api/v1/themes', { data: { id: 'studio', css } });
  assert.ok(response.ok());
  const { page, nav } = await open(t, 1280, 800, 'custom:studio');
  await page.locator('html[data-custom-theme="studio"]').waitFor();
  const media = button(nav, 'Media');
  await media.click();
  assert.deepEqual(await media.evaluate(node => {
    const style = getComputedStyle(node);
    return [style.borderRadius, style.getPropertyValue('--custom-selection').trim()];
  }), ['11px', 'yes']);
});

test('teardown drains an in-flight /api/v1/status route.fetch() without unhandled rejection', async t => {
  const { page } = await open(t);
  const started = Promise.withResolvers();
  let handled = 0;
  let completed = 0;
  let inFlight = 0;
  const unhandled = [];
  const onUnhandled = error => unhandled.push(error);
  process.on('unhandledRejection', onUnhandled);
  try {
    await page.route(/\/api\/v1\/status\b/, async route => {
      handled++;
      inFlight++;
      started.resolve();
      try {
        await new Promise(resolve => setTimeout(resolve, 150));
        const response = await route.fetch();
        const json = await response.json();
        await route.fulfill({ response, json });
        completed++;
      } finally {
        inFlight--;
      }
    });
    await page.evaluate(() => { void fetch('/api/v1/status').catch(() => {}); });
    await started.promise;
    await closeContext(page.context());
    assert.equal(page.isClosed(), true);
    assert.ok(handled >= 1);
    assert.equal(inFlight, 0);
    assert.equal(completed, handled);
    await new Promise(resolve => setTimeout(resolve, 50));
    assert.deepEqual(unhandled, []);
  } finally {
    process.off('unhandledRejection', onUnhandled);
  }
});
