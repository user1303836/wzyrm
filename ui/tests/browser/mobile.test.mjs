// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';
import { longPressSelect, touch } from './touch.mjs';
import { generateSyntheticPng, generateSyntheticWav } from './themeFixture.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const feed = '[data-wzyrm-part="feed"]';
const header = '[data-wzyrm-part="header"]';
const lightbox = '[data-wzyrm-part="lightbox"]';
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
  const photo = i => ['frame-' + i + '.png', 'image/png',
    generateSyntheticPng(840, 560, (x, y) => [i * 26, y >> 2, x >> 2])];
  for (const name of ['fieldwork', 'soundtrack', 'layout']) {
    const res = await fetch(hub.baseURL + '/api/v1/channels', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name })
    });
    assert.ok(res.ok);
  }
  await save('Field recordings #audio #fieldwork #layout\n\n' + 'Recording notes for tomorrow.\n\n'.repeat(30));
  const note = await save('Export\n\n~~~js\nconst source = "' + 'coastline'.repeat(20) + '";\n~~~');
  await save('Room tone', [['pier.wav', 'audio/wav', generateSyntheticWav()]]);
  const earlier = await save('Earlier frame', [photo(0)]);
  gallery = await save('Contact sheet', Array.from({ length: 7 }, (_, i) => photo(i + 1)));
  const db = new DatabaseSync(join(hub.home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    db.prepare('UPDATE items SET pinned=1 WHERE id=?').run(earlier.id);
    const url = 'https://x.com/fieldnotes/status/7';
    db.prepare('UPDATE items SET body=?, source_device=? WHERE id=?').run(url, 'studio-mac', gallery.id);
    db.prepare(`INSERT INTO link_embeds
      (id, item_id, url, domain, title, description, status, media_hydrated, created_at)
      VALUES (?, ?, ?, 'x.com', 'Field Notes (@fieldnotes)', ?, 'ready', 1, ?)`)
      .run('contact-sheet', gallery.id, url, 'Seven views of the shore after sunset. '.repeat(5), new Date().toISOString());
    db.prepare(`INSERT INTO link_embeds
      (id, item_id, url, domain, title, article_markdown, status, media_hydrated, created_at)
      VALUES ('notes', ?, 'https://field.example/notes', 'field.example', 'Locations', ?, 'ready', 1, ?)`)
      .run(note.id, '| File | Recording location |\n|---|---|\n| pier.wav | ' + 'coastline'.repeat(20) + ' |', new Date().toISOString());
  } finally {
    db.close();
  }
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function phone(t, { width = 412, height = 915, native = false, reducedMotion, insets } = {}) {
  const page = await browser.newPage({
    baseURL: hub.baseURL, viewport: { width, height }, isMobile: true, hasTouch: true, serviceWorkers: 'block',
    userAgent: 'Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/156.0 Mobile Safari/537.36' +
      (native ? ' wzyrm-android/0.4.31' : ''), reducedMotion
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  const cdp = await page.context().newCDPSession(page);
  if (insets) await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets });
  page.setDefaultTimeout(5000);
  await page.goto('/');
  const card = page.locator(`article[data-item-id="${gallery.id}"]`);
  await card.locator('.photo img').last().waitFor();
  await page.locator('main textarea').waitFor();
  await page.locator(feed).evaluate(el => el.scrollTop = el.scrollHeight);
  return { page, cdp, card };
}

for (const native of [true, false]) {
  test((native ? 'Android WebView' : 'browser') + ' applies safe areas once and keeps mobile controls and media in bounds', async t => {
    const { page, cdp, card } = await phone(t, { native });
    for (const [width, height, top, right, bottom, left] of [
      [360, 800, 32, 0, 20, 0], [390, 844, 0, 0, 0, 0], [412, 915, 35, 0, 48, 0],
      [430, 932, 36, 0, 18, 0], [915, 412, 0, 48, 0, 32]
    ]) {
      await page.setViewportSize({ width, height });
      await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: { top, right, bottom, left } });
      for (const theme of ['light', 'dark', 'charcoal', 'paper', 'mono']) {
        const result = await card.evaluate(async (article, theme) => {
          document.documentElement.dataset.theme = theme;
          await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
          const bar = document.querySelector('[data-wzyrm-part="header"]');
          const title = bar.querySelector('h1');
          const status = document.querySelector('[data-wzyrm-part="status-strip"]');
          const feed = document.querySelector('[data-wzyrm-part="feed"]');
          const grid = article.querySelector('.photo').parentElement;
          const link = article.querySelector('[data-link-embed]');
          const margins = el => {
            const rect = el.getBoundingClientRect();
            const box = feed.getBoundingClientRect();
            return [rect.left - box.left, box.right - rect.right];
          };
          return {
            title: title.innerText, clipped: title.scrollWidth > title.clientWidth,
            buttons: [...bar.querySelectorAll('button')].filter(b => b.offsetWidth)
              .every(b => b.offsetHeight >= 44 && b.offsetWidth >= 44),
            checks: article.querySelectorAll('[data-attachment-select]').length,
            visible: [...article.querySelectorAll('[data-attachment-select]')].filter(b => b.offsetWidth).length,
            grid: margins(grid), link: margins(link),
            overflow: [document.documentElement, feed, bar, status, article, grid, link].some(el => el.scrollWidth > el.clientWidth),
            insets: [bar.getBoundingClientRect().top, innerWidth - bar.getBoundingClientRect().right,
              innerHeight - status.getBoundingClientRect().bottom, bar.getBoundingClientRect().left]
          };
        }, theme);
        const info = JSON.stringify({ width, height, theme, result });
        assert.deepEqual(result.insets, native ? [0, 0, 0, 0] : [top, right, bottom, left], info);
        assert.equal(result.title, 'general', info);
        assert.ok(!result.clipped && !result.overflow && result.buttons, info);
        assert.equal(result.checks, 7);
        assert.equal(result.visible, 0);
        for (const [l, r] of [result.grid, result.link]) {
          assert.ok(Math.abs(l - r) <= 1 && (width > 500 || l <= 20), info);
        }
      }
    }
    await page.setViewportSize({ width: 360, height: 800 });
    await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: {} });
    await page.locator('main textarea').fill('Keyboard test');
    await page.setViewportSize({ width: 360, height: 400 });
    const save = await page.getByRole('button', { name: 'Save', exact: true }).boundingBox();
    const status = await page.locator('[data-wzyrm-part="status-strip"]').boundingBox();
    assert.ok(save.y + save.height <= status.y && status.y + status.height === 400);
    await page.locator(header + ' [data-view-switch]').tap();
    await page.getByRole('menuitemradio', { name: 'Grid' }).tap();
    await page.locator('[data-sheet-cell]').first().waitFor();
    assert.equal(await page.locator('[data-sheet-cell] [data-attachment-select]:visible').count(), 0);
  });
}

test('a visual-only keyboard resize constrains the composer, but pinch zoom leaves layout alone', async t => {
  const { page } = await phone(t, { width: 390, height: 844 });
  await page.locator('main textarea').fill('An unsent note');
  for (const [height, scale, expected] of [[432, 1, 432], [302, 2, 844], [414, 1, 414], [844, 1, 844]]) {
    const bounds = await page.evaluate(([height, scale]) => {
      Object.defineProperties(visualViewport, {
        height: { configurable: true, value: height }, scale: { configurable: true, value: scale }
      });
      visualViewport.dispatchEvent(new Event('resize'));
      const field = document.querySelector('main textarea');
      const status = document.querySelector('[data-wzyrm-part="status-strip"]').getBoundingClientRect();
      return [innerHeight, status.bottom, field.getBoundingClientRect().bottom <= status.top, field.value];
    }, [height, scale]);
    assert.deepEqual(bounds, [844, expected, true, 'An unsent note']);
  }
});

test('mobile composer keeps editable text, Save and destination above the keyboard with 2 files and 9 lines', async t => {
  const lines = Array.from({ length: 9 }, (_, i) => String(i + 1)).join('\n');
  for (const [width, height, visualHeight] of [[360, 640, 310], [390, 844, 320], [844, 390, 205]]) {
    const { page } = await phone(t, { width, height });
    const composer = page.locator('[data-wzyrm-part="composer"]');
    await composer.locator('input[type="file"]').setInputFiles([
      { name: 'alpha.txt', mimeType: 'text/plain', buffer: Buffer.from('alpha') },
      { name: 'beta.txt', mimeType: 'text/plain', buffer: Buffer.from('beta') }
    ]);
    await composer.locator('[data-wzyrm-part="staged-attachments"]').waitFor();
    const field = page.locator('main textarea');
    await field.tap();
    await page.evaluate(vh => {
      Object.defineProperties(visualViewport, {
        height: { configurable: true, value: vh },
        scale: { configurable: true, value: 1 }
      });
      visualViewport.dispatchEvent(new Event('resize'));
    }, visualHeight);
    await field.fill(lines);
    const metrics = await page.evaluate(async () => {
      const save = document.querySelector('[data-wzyrm-part="composer"] button.send');
      await Promise.all(save.getAnimations().map(a => a.finished));
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const box = el => el.getBoundingClientRect().toJSON();
      const head = box(document.querySelector('[data-wzyrm-part="header"]'));
      const status = box(document.querySelector('[data-wzyrm-part="status-strip"]'));
      const textarea = document.querySelector('main textarea');
      const dest = document.querySelector('[data-wzyrm-part="composer"] .destination button.pill');
      const staged = document.querySelector('[data-wzyrm-part="staged-attachments"]');
      const hit = el => {
        const r = el.getBoundingClientRect();
        const at = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
        return Boolean(at && (el === at || el.contains(at)));
      };
      return {
        innerHeight,
        head,
        status,
        textarea: { ...box(textarea), value: textarea.value, scrollHeight: textarea.scrollHeight, clientHeight: textarea.clientHeight },
        save: { ...box(save), hit: hit(save) },
        dest: { ...box(dest), hit: hit(dest) },
        staged: box(staged)
      };
    });
    const info = JSON.stringify({ width, height, visualHeight, metrics });
    assert.equal(metrics.innerHeight, height, info);
    assert.ok(metrics.status.bottom <= visualHeight + 1, info);
    assert.equal(metrics.textarea.value, lines, info);
    assert.ok(metrics.textarea.height >= 30 && metrics.textarea.top >= metrics.head.bottom - 1 &&
      metrics.textarea.bottom <= metrics.status.top + 1, info);
    assert.ok(metrics.textarea.scrollHeight > metrics.textarea.clientHeight, info);
    assert.ok(metrics.save.height >= 44 && metrics.save.top >= metrics.head.bottom - 1 &&
      metrics.save.bottom <= metrics.status.top + 1 && metrics.save.hit, info);
    assert.ok(metrics.dest.height >= 30 && metrics.dest.top >= metrics.head.bottom - 1 &&
      metrics.dest.bottom <= metrics.status.top + 1 && metrics.dest.hit, info);
    assert.ok(metrics.staged.height > 0 && metrics.staged.top >= metrics.head.bottom - 1 &&
      metrics.staged.bottom <= metrics.save.bottom + 1, info);
  }
});

test('mobile destination picker keeps search combobox and selectable channels visible when visualViewport shrinks', async t => {
  const extras = [];
  for (let i = 1; i <= 9; i++) {
    const res = await fetch(hub.baseURL + '/api/v1/channels', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name: `dest-ch-${i}` })
    });
    assert.ok(res.ok);
    extras.push(await res.json());
  }
  t.after(async () => {
    for (const ch of extras) {
      await fetch(hub.baseURL + '/api/v1/channels/' + ch.id, { method: 'DELETE' });
    }
  });

  const verifyPicker = async (page, visualHeight, label) => {
    const metrics = await page.evaluate(async () => {
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const picker = document.querySelector('[data-wzyrm-part="channel-picker"]');
      const combo = picker.querySelector('input[role="combobox"]');
      const options = picker.querySelector('[role="listbox"]');
      const trigger = document.querySelector('[data-wzyrm-part="composer"] .destination button.pill');
      const items = [...options.querySelectorAll('[role="option"]')];
      const box = el => el.getBoundingClientRect().toJSON();
      const optBox = box(options);
      const hit = el => {
        const r = el.getBoundingClientRect();
        const at = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
        return Boolean(at && (el === at || el.contains(at)));
      };
      const visibleOptions = items.filter(el => {
        const r = el.getBoundingClientRect();
        return r.height >= 28 && r.top >= optBox.top - 1 && r.bottom <= optBox.bottom + 1 && hit(el);
      });
      return {
        picker: box(picker),
        combo: { ...box(combo), focused: document.activeElement === combo, hit: hit(combo) },
        trigger: box(trigger),
        options: { ...optBox, scrollHeight: options.scrollHeight, clientHeight: options.clientHeight },
        visibleCount: visibleOptions.length
      };
    });
    const info = JSON.stringify({ label, visualHeight, metrics });
    assert.ok(metrics.picker.top >= 0 && metrics.picker.bottom <= metrics.trigger.top + 1 &&
      metrics.picker.bottom <= visualHeight + 1, info);
    assert.ok(metrics.combo.top >= 0 && metrics.combo.bottom <= metrics.picker.bottom + 1 &&
      metrics.combo.height >= 24 && metrics.combo.focused && metrics.combo.hit, info);
    assert.ok(metrics.options.scrollHeight > metrics.options.clientHeight, info);
    assert.ok(metrics.visibleCount >= 1, info);
  };

  for (const [width, height, visualHeight] of [[360, 640, 310], [844, 390, 210]]) {
    const { page } = await phone(t, { width, height });
    const pill = page.locator('[data-wzyrm-part="composer"] .destination button.pill');
    // Case 1: open picker first, then shrink visualViewport as the keyboard appears.
    await pill.tap();
    await page.locator('[data-wzyrm-part="channel-picker"] input[role="combobox"]').waitFor();
    await page.evaluate(vh => {
      Object.defineProperties(visualViewport, {
        height: { configurable: true, value: vh },
        scale: { configurable: true, value: 1 }
      });
      visualViewport.dispatchEvent(new Event('resize'));
    }, visualHeight);
    await verifyPicker(page, visualHeight, `shrink-after-open ${width}x${height}->${visualHeight}`);

    // Case 2: close and reopen while visualViewport is already shrunk.
    await page.keyboard.press('Escape');
    await page.locator('[data-wzyrm-part="channel-picker"]').waitFor({ state: 'hidden' });
    await pill.tap();
    const combo = page.locator('[data-wzyrm-part="channel-picker"] input[role="combobox"]');
    await combo.waitFor();
    await verifyPicker(page, visualHeight, `open-while-shrunk ${width}x${height}->${visualHeight}`);

    // Filter and select a channel while shrunk.
    await combo.fill('dest-ch-8');
    const option = page.locator('[data-wzyrm-part="channel-picker"] [role="option"]', { hasText: 'dest-ch-8' });
    await option.waitFor();
    await option.tap();
    await page.locator('[data-wzyrm-part="channel-picker"]').waitFor({ state: 'hidden' });
    await pill.getByText('#dest-ch-8').waitFor();
  }
});

async function searchFrames(page) {
  await page.locator(header + ' [aria-label="Quick Find"]').tap();
  const dialog = page.locator('[data-wzyrm-part="quick-find"]');
  await dialog.getByRole('combobox').fill('frame');
  await dialog.locator('#qf-results[aria-busy="false"] .matches [role="option"]').first().waitFor();
  return dialog;
}

test('Quick Find keeps a tappable matching row above the keyboard at 120% and in short landscape', async t => {
  const { page } = await phone(t, { width: 360, height: 800, native: true });
  await page.evaluate(() => document.documentElement.style.fontSize = '19.2px');
  const dialog = await searchFrames(page);
  async function check(visibleHeight) {
    const metrics = await dialog.evaluate(async el => {
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
      const box = node => node.getBoundingClientRect();
      const list = box(el.querySelector('#qf-results'));
      const first = el.querySelector('.matches [role="option"]');
      const row = box(first);
      const count = box(el.querySelector('.result-page'));
      const footer = box(el.querySelector('.footer'));
      return { height: list.height, bottom: box(el).bottom, row: row.height,
        visible: row.top >= list.top - 1 && row.bottom <= list.bottom + 1,
        hit: first.contains(document.elementFromPoint(row.x + 35, row.y + 25)),
        overlap: !!(count.height && footer.height && count.bottom > footer.top + 1) };
    });
    assert.ok(metrics.bottom <= visibleHeight + 1 && metrics.height >= 80 && metrics.row >= 44 &&
      metrics.hit && metrics.visible && !metrics.overlap, JSON.stringify(metrics));
  }
  await page.setViewportSize({ width: 360, height: 362 });
  await check(362);
  await page.evaluate(() => document.documentElement.style.fontSize = '16px');
  await page.setViewportSize({ width: 915, height: 412 });
  await page.evaluate(() => {
    Object.defineProperty(visualViewport, 'height', { configurable: true, value: 185 });
    visualViewport.dispatchEvent(new Event('resize'));
  });
  await check(185);
  await page.evaluate(() => { delete visualViewport.height; visualViewport.dispatchEvent(new Event('resize')); });
  await page.setViewportSize({ width: 915, height: 208 });
  await check(208);
  const toggle = dialog.getByRole('button', { name: 'Search filters', exact: true });
  await toggle.tap();
  await check(208);
  await toggle.tap();
  await dialog.locator('.matches [role="option"]').first().tap();
  await dialog.waitFor({ state: 'hidden' });
});

test('Quick Find input and Close stay inside browser safe areas after rotation', async t => {
  const { page, cdp } = await phone(t, { width: 390, height: 844, insets: { top: 59, bottom: 34 } });
  const dialog = await searchFrames(page);
  for (const [width, height, top, right, bottom, left] of [
    [390, 844, 59, 0, 34, 0], [430, 932, 59, 0, 34, 0], [915, 412, 0, 48, 0, 34], [915, 412, 0, 34, 0, 48]
  ]) {
    await page.setViewportSize({ width, height });
    await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: { top, right, bottom, left } });
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    for (const control of [dialog, dialog.getByRole('combobox'), dialog.getByRole('button', { name: 'Close Quick Find' })]) {
      const box = await control.boundingBox();
      assert.ok(box.x >= left && box.y >= top && box.x + box.width <= width - right + 1 &&
        box.y + box.height <= height - bottom + 1, JSON.stringify({ width, height, box }));
    }
  }
});

test('the phone drawer keeps Tags clear of the footer and scrolls longer lists into reach', async t => {
  const { page } = await phone(t, { native: true });
  await page.getByRole('button', { name: 'Open channels' }).tap();
  const drawer = page.locator(rail);
  const tags = drawer.getByRole('button', { name: /^Tags \(/ });
  const footer = drawer.locator('.sidebar-footer');
  await page.waitForFunction(rail => document.querySelector(rail).getBoundingClientRect().left === 0, rail);
  const box = await tags.boundingBox();
  assert.ok(box.height >= 44 && box.y + box.height <= (await footer.boundingBox()).y, JSON.stringify(box));
  await drawer.getByRole('button', { name: 'More channels' }).tap();
  await tags.tap();
  const last = drawer.locator('[data-sidebar-tag]').last();
  await last.scrollIntoViewIfNeeded();
  const tag = await last.boundingBox();
  assert.ok(tag.y + tag.height <= (await footer.boundingBox()).y);
  await last.tap();
  await drawer.waitFor({ state: 'hidden' });
});

test('a landscape drawer clears the cutout and keeps channels and Settings reachable', async t => {
  const { page } = await phone(t, { width: 915, height: 412, reducedMotion: 'reduce', insets: { left: 34, right: 48 } });
  await page.getByRole('button', { name: 'Open channels' }).tap();
  const drawer = page.getByRole('dialog', { name: 'Channels' });
  const channel = await drawer.locator('[data-channel-drop-slug="general"]').boundingBox();
  assert.ok(channel.x >= 34 && channel.y + channel.height <= 412, JSON.stringify(channel));
  assert.ok(await drawer.evaluate(node => node.scrollWidth === node.clientWidth));
  const settings = drawer.getByRole('button', { name: 'Settings', exact: true });
  await settings.scrollIntoViewIfNeeded();
  const box = await settings.boundingBox();
  assert.ok(box.x >= 34 && box.height >= 44 && box.y + box.height <= 412, JSON.stringify(box));
  await settings.tap();
  await drawer.waitFor({ state: 'hidden' });
});

for (const zoom of [100, 120]) {
  test('Discord import description and both Connect forms fit 360px at ' + zoom + '% text', async t => {
    const { page } = await phone(t, { width: 360, height: 800 });
    await page.evaluate(percent => document.documentElement.style.fontSize = percent + '%', zoom);
    await page.getByRole('button', { name: 'Open channels' }).tap();
    await page.getByRole('dialog', { name: 'Channels' }).getByRole('button', { name: 'Settings', exact: true }).tap();
    const settings = page.locator('[data-wzyrm-kind="settings"]');
    await settings.getByRole('button', { name: 'Import', exact: true }).tap();
    const launch = settings.getByRole('button', { name: 'Start Discord import' });
    await launch.waitFor();
    const intro = await settings.getByText(/Bring channels, threads/).boundingBox();
    assert.ok(intro.width >= 210 && intro.height < 145, JSON.stringify(intro));
    await launch.tap();
    const dialog = page.locator('[data-wzyrm-kind="discord-import"]');
    for (const name of [/Connect Your Server/, /Direct Account Session/]) {
      await dialog.getByRole('tab', { name }).tap();
      const connect = dialog.getByRole('button', { name: 'Connect', exact: true });
      await connect.scrollIntoViewIfNeeded();
      const input = await dialog.locator('input[type="password"]').boundingBox();
      const button = await connect.boundingBox();
      const panel = await dialog.boundingBox();
      assert.ok(button.y >= input.y + input.height && input.x >= panel.x && button.x >= panel.x &&
        Math.max(input.x + input.width, button.x + button.width) <= panel.x + panel.width &&
        button.y + button.height <= panel.y + panel.height, JSON.stringify({ input, button, panel }));
      assert.ok(await connect.evaluate(el => {
        for (let p = el; p && !p.hasAttribute('data-wzyrm-kind'); p = p.parentElement) {
          if (p.scrollLeft || p.scrollWidth > p.clientWidth + 1) return false;
        }
        return true;
      }));
    }
  });
}

test('a long press and Select enable the touch checkboxes without opening the preview', async t => {
  const { page, card, cdp } = await phone(t);
  const photo = card.locator('.photo').first();
  await longPressSelect(page, cdp, photo);
  assert.equal(await card.locator('[data-attachment-select]:visible').count(), 7);
  await photo.getByRole('button', { name: /^Deselect/ }).tap();
  assert.equal(await card.locator('[data-attachment-select]:visible').count(), 0);
  assert.equal(await page.locator(lightbox).count(), 0);
});

async function assertTouchTargets(controls) {
  await controls.first().waitFor();
  const targets = await controls.evaluateAll(nodes => nodes.map(node => {
    const { x, y, width, height } = node.getBoundingClientRect();
    const hit = (dx, dy) => node.contains(document.elementFromPoint(x + width / 2 + dx, y + height / 2 + dy));
    return { label: node.getAttribute('aria-label'), width, height,
      reachable: hit(20, 0) && hit(-20, 0) && hit(0, 20) && hit(0, -20) };
  }));
  for (const t of targets) assert.ok(t.width >= 44 && t.height >= 44 && t.reachable, JSON.stringify(t));
}

for (const [width, height] of [[360, 800], [412, 915]]) {
  test('touch selection and Keep on Shelf accept near-edge taps at ' + width, async t => {
    const { page, card, cdp } = await phone(t, { width, height });
    const photos = card.locator('.photo');
    await longPressSelect(page, cdp, photos.first());
    const bar = page.getByRole('region', { name: 'Selected files actions' });
    await bar.getByText('1 file selected').waitFor();
    await assertTouchTargets(bar.locator('button'));
    await assertTouchTargets(photos.first().locator('[data-attachment-select]'));
    const next = await photos.nth(1).locator('[data-attachment-select]').boundingBox();
    await page.touchscreen.tap(next.x + next.width / 2 + 20, next.y + next.height / 2);
    await bar.getByText('2 files selected').waitFor();
    assert.equal(await page.locator(lightbox).count(), 0);
    const keep = await bar.getByRole('button', { name: 'Keep on Shelf' }).boundingBox();
    await page.touchscreen.tap(keep.x + keep.width / 2 + 20, keep.y + keep.height / 2);
    await page.getByText('Added 2 to shelf', { exact: true }).first().waitFor();
    assert.equal(await page.getByRole('button', { name: 'Apply', exact: true }).count(), 0);
    await bar.waitFor({ state: 'hidden' });
  });

  test('Inspector and Grid layout controls have separate touch targets at ' + width, async t => {
    const { page, card, cdp } = await phone(t, { width, height });
    await card.getByRole('button', { name: 'More', exact: true }).tap();
    await page.getByRole('menuitem', { name: 'Inspect', exact: true }).tap();
    const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
    await assertTouchTargets(drawer.locator('.workspace-header button'));
    await drawer.getByRole('button', { name: 'Close inspector' }).tap();
    await page.locator(header + ' [data-view-switch]').tap();
    await page.getByRole('menuitemradio', { name: 'Grid' }).tap();
    const tools = page.locator('[data-wzyrm-part="contact-sheet-toolbar"]');
    await assertTouchTargets(tools.locator('button'));
    const slider = await tools.getByRole('slider').boundingBox();
    assert.ok(slider.width >= 44 && slider.x + slider.width <= width, JSON.stringify(slider));
    await tools.getByRole('button', { name: 'Justified' }).tap();
    await page.locator('[data-wzyrm-part="contact-sheet"][data-layout="justified"]').waitFor();
    const tile = page.locator('[data-sheet-cell]').filter({ has: page.locator('[data-attachment-select]') }).first();
    await longPressSelect(page, cdp, tile);
    await assertTouchTargets(tile.locator('[data-attachment-select]'));
    const bar = page.getByRole('region', { name: 'Selected files actions' });
    await bar.getByRole('button', { name: 'Tag selected files' }).tap();
    await bar.getByRole('button', { name: 'Apply' }).waitFor();
    await assertTouchTargets(bar.locator('button, input'));
    assert.ok((await bar.boundingBox()).height < 120);
    await bar.getByRole('button', { name: 'Clear selection' }).tap();
  });
}

async function openPins(page) {
  await page.locator(header + ' [aria-label="More"]').tap();
  await page.getByRole('menuitem', { name: /Pinned items/ }).tap();
  const pins = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await pins.getByText('Earlier frame').waitFor();
  return pins;
}

test('Files List offers long-press selection, hides idle checks and keeps offset taps off Preview', async t => {
  const { page, cdp } = await phone(t, { width: 360, height: 800 });
  await page.getByRole('button', { name: 'Open channels' }).tap();
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files', exact: true }).tap();
  const list = page.locator('[data-wzyrm-part="files-list"]');
  const rows = list.locator('[data-file-row]');
  await rows.nth(1).waitFor();
  await page.locator('html').evaluate(el => el.style.fontSize = '120%');
  await page.locator(rail).waitFor({ state: 'hidden' });
  const search = list.getByRole('searchbox', { name: 'Search filenames' });
  assert.ok(await search.evaluate(input => {
    const ctx = document.createElement('canvas').getContext('2d');
    ctx.font = getComputedStyle(input, '::placeholder').font;
    return input.clientWidth >= ctx.measureText(input.placeholder).width;
  }));
  await assertTouchTargets(list.locator('input[type="search"], .extensions button:first-child, th button:visible'));
  const checks = list.getByRole('checkbox');
  assert.equal(await checks.count(), 0);
  await longPressSelect(page, cdp, rows.first().locator('.filename'));
  const bar = page.getByRole('region', { name: 'Selected files actions' });
  await bar.getByText('1 file selected').waitFor();
  assert.equal(await checks.count(), (await rows.count()) + 1);
  for (const box of await checks.evaluateAll(els => els.map(el => el.getBoundingClientRect().toJSON()))) {
    assert.ok(box.width >= 44 && box.height >= 44, JSON.stringify(box));
  }
  const next = await rows.nth(1).getByRole('checkbox').boundingBox();
  await page.touchscreen.tap(next.x + next.width / 2 + 18, next.y + next.height / 2);
  await bar.getByText('2 files selected').waitFor();
  assert.equal(await list.locator('[data-file-preview]').count(), 0);
  await list.getByRole('checkbox', { name: 'Select all visible files' }).tap();
  assert.equal(await list.locator('[data-file-row][aria-selected="true"]').count(), await rows.count());
  await bar.getByRole('button', { name: 'Clear selection' }).tap();
  assert.equal(await checks.count(), 0);
  await rows.first().locator('.filename').tap();
  await list.locator('[data-file-preview]').waitFor();
});

test('Pinned reveals the highlighted post after Jump and a body tap on a phone', async t => {
  const { page } = await phone(t);
  for (const jump of [true, false]) {
    const pins = await openPins(page);
    await (jump ? pins.getByRole('button', { name: 'Jump', exact: true }) : pins.getByText('Earlier frame')).tap();
    await pins.waitFor({ state: 'hidden' });
    const hit = page.locator('main article.item-jump-highlight').getByText('Earlier frame');
    await hit.waitFor();
    await page.waitForFunction(el => {
      const r = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(r.left + 6, r.top + 6));
    }, await hit.elementHandle());
  }
});

test('Pinned keeps selection actions reachable when it covers the feed', async t => {
  const { page, cdp } = await phone(t);
  const pins = await openPins(page);
  await longPressSelect(page, cdp, pins.locator('[data-pinned-file] img').first());
  const bar = page.getByRole('region', { name: 'Selected files actions' });
  await bar.getByText('1 file selected').waitFor();
  await assertTouchTargets(pins.locator('button:visible'));
  await bar.getByRole('button', { name: 'Clear selection' }).tap();
  await bar.waitFor({ state: 'hidden' });
  assert.ok(await pins.isVisible());
});

function batchTags(page) {
  const bar = page.getByRole('region', { name: 'Selected files actions' });
  const calls = [];
  page.on('request', req => {
    if (req.method() === 'POST' && new URL(req.url()).pathname === '/api/v1/items/batch') calls.push(req.postDataJSON());
  });
  return {
    bar, calls,
    open: bar.getByRole('button', { name: 'Tag selected files' }),
    input: bar.getByLabel('Tags for selected files')
  };
}

test('batch tag survives opening and closing Pinned and applies once to the original files', async t => {
  const { page, card, cdp } = await phone(t);
  const { bar, calls, open, input } = batchTags(page);
  const ids = gallery.attachments.slice(0, 2).map(file => file.id);
  await longPressSelect(page, cdp, card.locator('.photo').first());
  await card.getByRole('button', { name: 'Select ' + gallery.attachments[1].filename, exact: true }).tap();
  await bar.getByText('2 files selected').waitFor();
  await open.tap();
  await input.pressSequentially('studio2026');
  const pins = await openPins(page);
  assert.equal(await pins.getByLabel('Tags for selected files').inputValue(), 'studio2026');
  await input.fill('studio2026, proof');
  await pins.getByRole('button', { name: 'Close pinned drawer' }).tap();
  await pins.waitFor({ state: 'hidden' });
  assert.equal(await input.inputValue(), 'studio2026, proof');
  assert.deepEqual(calls, []);

  const done = page.waitForResponse('/api/v1/items/batch');
  await bar.getByRole('button', { name: 'Apply' }).tap();
  assert.ok((await done).ok());
  await open.waitFor();
  const tags = ['studio2026', 'proof'];
  assert.deepEqual(calls, [{ action: 'tag', attachment_ids: ids, add_tags: tags }]);
  const saved = await (await page.request.get('/api/v1/items/' + gallery.id)).json();
  for (const tag of tags) {
    assert.deepEqual(saved.attachments.filter(file => file.tags?.some(t => t.name === tag)).map(file => file.id), ids);
  }
  await open.tap();
  assert.equal(await input.inputValue(), '');
  assert.ok((await page.request.post('/api/v1/items/batch', {
    data: { action: 'tag', attachment_ids: ids, remove_tags: tags }
  })).ok());
});

test('batch tag follows Pinned through rotation and resets on Cancel and Clear', async t => {
  const { page, cdp } = await phone(t, { width: 915, height: 412 });
  const { bar, calls, open, input } = batchTags(page);
  const pins = await openPins(page);
  const photo = pins.locator('[data-pinned-file] img').first();
  await longPressSelect(page, cdp, photo);
  await open.tap();
  await input.fill('studio2026, proof');
  for (const [width, height] of [[720, 412], [719, 412], [412, 915], [915, 412]]) {
    await page.setViewportSize({ width, height });
    const host = width < 720 ? pins : page.locator('main');
    assert.equal(await host.getByLabel('Tags for selected files').inputValue(), 'studio2026, proof');
    assert.ok(await pins.isVisible());
    await bar.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)));
    assert.ok((await bar.boundingBox()).height < 120);
    await assertTouchTargets(bar.locator('button, input'));
  }
  await bar.getByRole('button', { name: 'Cancel', exact: true }).tap();
  await bar.getByText('1 file selected').waitFor();
  await open.tap();
  assert.equal(await input.inputValue(), '');
  await input.fill('cancel by keyboard');
  await input.press('Escape');
  await open.tap();
  assert.equal(await input.inputValue(), '');
  await input.fill('discard');
  await bar.getByRole('button', { name: 'Clear selection' }).tap();
  await bar.waitFor({ state: 'hidden' });
  await longPressSelect(page, cdp, photo);
  await open.tap();
  assert.equal(await input.inputValue(), '');
  assert.deepEqual(calls, []);
});

test('batch tag keeps a failed draft and a late retry cannot close a new editor', { timeout: 15000 }, async t => {
  const { page, card, cdp } = await phone(t);
  const { bar, calls, open, input } = batchTags(page);
  const pending = Promise.withResolvers();
  await page.route('/api/v1/items/batch', route => pending.resolve(route), { times: 1 });
  await longPressSelect(page, cdp, card.locator('.photo').first());
  await open.tap();
  await input.fill('first');
  const apply = bar.getByRole('button', { name: 'Apply' });
  await apply.tap();
  const pins = await openPins(page);
  assert.ok(await apply.isDisabled());
  await (await pending.promise).fulfill({ status: 503, json: { error: 'Offline' } });
  await pins.getByText('Could not tag selected items').waitFor();
  await assertTouchTargets(pins.locator('[data-wzyrm-part="action-toast"] button'));
  assert.equal(await input.inputValue(), 'first');
  assert.ok(await apply.isEnabled());
  const retry = Promise.withResolvers();
  await page.route('/api/v1/items/batch', route => retry.resolve(route), { times: 1 });
  await page.getByRole('button', { name: 'Retry', exact: true }).tap();
  const delayed = await retry.promise;
  assert.equal(calls.length, 2);
  assert.deepEqual(calls[1], calls[0]);
  await bar.getByRole('button', { name: 'Clear selection' }).tap();
  await longPressSelect(page, cdp, pins.locator('[data-pinned-file] img').first());
  await open.tap();
  await input.fill('second');
  await delayed.fulfill({ json: { ok: true, affected: 1 } });
  await page.getByText('Tagged 1 file').waitFor();
  assert.equal(await input.inputValue(), 'second');
});

for (const pinned of [true, false]) {
  test('batch tag Retry stays reachable above the landscape keyboard with ' + (pinned ? 'Pinned' : 'Add to Thread'), async t => {
    if (!pinned) {
      const res = await fetch(hub.baseURL + '/api/v1/channels/layout/threads', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ title: 'Edits' })
      });
      assert.ok(res.ok);
      const thread = await res.json();
      t.after(async () => assert.ok((await fetch(hub.baseURL + '/api/v1/threads/' + thread.id, { method: 'DELETE' })).ok));
    }
    const width = pinned ? 915 : 740;
    const { page, card, cdp } = await phone(t, { width, height: 412, reducedMotion: 'reduce' });
    const { bar, calls, open, input } = batchTags(page);
    const photo = pinned ? (await openPins(page)).locator('[data-pinned-file] img').first() : card.locator('.photo').first();
    await longPressSelect(page, cdp, photo);
    if (!pinned) await bar.getByRole('button', { name: 'Add to Thread' }).waitFor();
    await open.tap();
    await input.fill('proof');
    await page.setViewportSize({ width, height: 208 });
    assert.ok((await bar.boundingBox()).height >= 96);
    await page.route('/api/v1/items/batch', route => route.fulfill({ status: 503, json: { error: 'Offline' } }), { times: 1 });
    await bar.getByRole('button', { name: 'Apply' }).tap();
    const toast = page.locator('[data-wzyrm-part="action-toast"]');
    const message = toast.getByText('Could not tag selected items');
    const retry = toast.getByRole('button', { name: 'Retry', exact: true });
    await message.waitFor();
    const check = async ({ top, right, bottom, left }) => {
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      const field = await input.boundingBox();
      assert.equal(await input.inputValue(), 'proof');
      assert.ok(await input.isEditable());
      assert.ok(field.y >= top && field.y + field.height <= 208 - bottom, JSON.stringify(field));
      assert.ok(await message.evaluate(el => el.scrollWidth <= el.clientWidth));
      for (const control of [toast, message, retry]) {
        const box = await control.boundingBox();
        assert.ok(box.y >= top + 8 && box.y + box.height <= 208 - bottom &&
          box.x >= left && box.x + box.width <= width - right, JSON.stringify(box));
        assert.ok(box.x >= field.x + field.width || box.x + box.width <= field.x ||
          box.y >= field.y + field.height || box.y + box.height <= field.y, JSON.stringify({ box, field }));
      }
      assert.ok(await retry.evaluate(button => {
        const rect = button.getBoundingClientRect();
        return button.contains(document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2));
      }));
      await assertTouchTargets(retry);
    };
    await check({ top: 0, right: 0, bottom: 0, left: 0 });
    const insets = { top: 8, right: 48, bottom: 21, left: 32 };
    await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets });
    await check(insets);
    await page.setViewportSize({ width, height: 412 });
    await page.evaluate(() => {
      Object.defineProperty(visualViewport, 'height', { configurable: true, value: 208 });
      visualViewport.dispatchEvent(new Event('resize'));
    });
    await check(insets);
    const done = page.waitForResponse('/api/v1/items/batch');
    await retry.tap();
    assert.ok((await done).ok());
    await open.waitFor();
    assert.equal(calls.length, 2);
    assert.deepEqual(calls[1], calls[0]);
    assert.deepEqual(calls[0].add_tags, ['proof']);
    assert.ok((await page.request.post('/api/v1/items/batch', {
      data: { action: 'tag', attachment_ids: calls[0].attachment_ids, remove_tags: ['proof'] }
    })).ok());
  });
}

test('batch tag starts empty when the same file is selected in a different library', async t => {
  const { page, card, cdp } = await phone(t);
  const { bar, calls, open, input } = batchTags(page);
  const photo = card.locator('.photo').first();
  await longPressSelect(page, cdp, photo);
  await open.tap();
  await input.fill('private draft');
  const boot = await (await page.request.get('/api/v1/bootstrap')).json();
  const status = await (await page.request.get('/api/v1/status')).json();
  boot.server_info.library_id = status.hub.library_id = 'second-library';
  boot.status = status;
  await page.route('/api/v1/bootstrap', route => route.fulfill({ json: boot }));
  await page.route('**/api/v1/status*', route => route.fulfill({ json: status }));
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await page.waitForFunction(() => localStorage.wzyrm_library_id === 'second-library');
  await bar.waitFor({ state: 'hidden' });
  await longPressSelect(page, cdp, photo);
  await open.tap();
  assert.equal(await input.inputValue(), '');
  assert.deepEqual(calls, []);
});

const rail = '[data-wzyrm-part="rail"]';
const opened = rail + '[role="dialog"]';

async function drag(cdp, x, y, dx, dy = 0, steps = 6) {
  await touch(cdp, 'touchStart', { x, y });
  for (let i = 1; i <= steps; i++) {
    await delay(35);
    await touch(cdp, 'touchMove', { x: x + dx * i / steps, y: y + dy * i / steps });
  }
}

async function swipe(cdp, ...path) {
  await drag(cdp, ...path);
  await touch(cdp, 'touchEnd');
}

function kotlinMethodBody(source, signature) {
  const start = source.indexOf(signature);
  assert.notEqual(start, -1, `missing ${signature}`);
  const open = source.indexOf('{', start + signature.length);
  assert.notEqual(open, -1, `missing opening brace for ${signature}`);
  let depth = 0;
  for (let i = open; i < source.length; i++) {
    if (source[i] === '{') depth++;
    else if (source[i] === '}' && --depth === 0) return source.slice(open + 1, i);
  }
  assert.fail(`unterminated ${signature}`);
}

test('Android hosts the WebView directly and only observes page theme changes', async t => {
  const android = path => readFile(new URL('../../../mobile/android/app/' + path, import.meta.url), 'utf8');
  const activity = await android('src/main/java/io/wzyrm/android/MainActivity.kt');
  const layout = await android('src/main/res/layout/activity_main.xml');
  assert.match(layout, /<FrameLayout\b[^>]*@\+id\/mainRoot[^>]*>\s*<WebView\b[^>]*@\+id\/webView/);
  assert.match(kotlinMethodBody(activity, 'override fun onPause()'), /\bwebView\.onPause\(\)/);
  assert.match(kotlinMethodBody(activity, 'override fun onResume()'), /\bwebView\.onResume\(\)/);
  assert.doesNotMatch(activity + layout + await android('build.gradle.kts'),
    /WebRefreshLayout|swipeRefresh|pullToRefresh|isPageAtTop|syncRefresh|setAtTop|webView\.reload/i);
  const script = activity.match(/private fun installPageHooks[\s\S]*?val script = """([\s\S]*?)"""/)[1];
  assert.doesNotMatch(script, /touchstart|touchend|touchcancel|scroll|selectionchange/);
  const { page } = await phone(t, { native: true });
  await page.evaluate(() => {
    window.WzyrmAndroid = { onThemeChanged(bg, dark) { window.nativeDark = dark; } };
  });
  await page.evaluate(script.replaceAll('$JS_BRIDGE_NAME', 'WzyrmAndroid'));
  assert.equal(await page.evaluate(() => window.nativeDark), false);
  await page.evaluate(() => document.documentElement.dataset.theme = 'dark');
  await page.waitForFunction(() => window.nativeDark);
});

test('pulling at the top of a long or short feed leaves the page and touch scrolling intact', async t => {
  const { page, cdp } = await phone(t);
  const scroll = page.locator(feed);
  const origin = await page.evaluate(() => performance.timeOrigin);
  assert.deepEqual(await page.evaluate(() => [document.documentElement, document.body]
    .map(el => getComputedStyle(el).overscrollBehaviorY)), ['none', 'none']);
  await scroll.evaluate(el => el.scrollTop = 0);
  await swipe(cdp, 90, 130, 3, 200);
  assert.equal(await scroll.evaluate(el => el.scrollTop), 0);
  await swipe(cdp, 90, 430, 3, -200);
  await page.waitForFunction(feed => document.querySelector(feed).scrollTop > 0, feed);
  await page.getByRole('button', { name: 'Open channels' }).tap();
  await page.locator('[data-channel-drop-slug="fieldwork"]').tap();
  await page.locator('[data-wzyrm-part="header"] h1').getByText('fieldwork').waitFor();
  assert.ok(await scroll.evaluate(el => el.scrollHeight === el.clientHeight));
  await swipe(cdp, 90, 130, 3, 200);
  await swipe(cdp, 90, 180, 180);
  await page.locator(opened).waitFor();
  assert.equal(await page.evaluate(() => performance.timeOrigin), origin);
});

test('pulling down in Inspector, Pinned, replies and the Semantic map keeps the panel open', async t => {
  const { page, card, cdp } = await phone(t, { native: true });
  const origin = await page.evaluate(() => performance.timeOrigin);
  async function pull(target) {
    const box = await target.boundingBox();
    assert.ok(box);
    await swipe(cdp, box.x + 95, box.y + 120, 3, 192);
    assert.ok(await target.isVisible());
    assert.equal(await page.evaluate(() => performance.timeOrigin), origin);
  }
  for (const [action, part] of [['Inspect', 'inspector-drawer'], ['Reply', 'thread-drawer'], ['Pinned', 'pinned-drawer']]) {
    if (action === 'Pinned') await page.keyboard.press('Control+Shift+p');
    else {
      await card.getByRole('button', { name: 'More', exact: true }).tap();
      await page.getByRole('menuitem', { name: action, exact: true }).tap();
    }
    const panel = page.locator(`[data-wzyrm-part="${part}"]`);
    await panel.waitFor();
    await pull(panel);
    await pull(panel);
    await page.keyboard.press('Escape');
    await panel.waitFor({ state: 'hidden' });
  }
  await page.locator(header + ' [data-view-switch]').tap();
  await page.getByRole('menuitemradio', { name: 'Semantic' }).tap();
  const map = page.getByRole('grid', { name: 'Semantic map canvas' });
  await map.waitFor();
  await pull(map);
});

test('channel drawer follows the finger, snaps both ways and supports cancellation', async t => {
  const { page, cdp, card } = await phone(t);
  const side = page.locator(rail);
  const shade = page.locator('[data-sidebar-backdrop]');
  const photo = await card.locator('.photo').first().boundingBox();
  const x = photo.x + photo.width / 2;
  const y = photo.y + photo.height / 2;
  assert.ok(x > 24);
  await drag(cdp, x, y, 120, 6);
  await side.locator('button').first().waitFor();
  const progress = await side.boundingBox();
  assert.ok(Math.abs(progress.x + progress.width - 120) < 2, JSON.stringify(progress));
  assert.ok(Math.abs(await shade.evaluate(el => +getComputedStyle(el).opacity) - 0.5) < 0.02);
  await touch(cdp, 'touchEnd');
  await page.locator(opened).waitFor();
  await page.waitForFunction(rail => document.querySelector(rail).getBoundingClientRect().left === 0, rail);
  assert.equal(await page.locator(lightbox).count(), 0);
  assert.ok(await page.locator('.workspace').evaluate(el => el.inert));
  const configure = side.getByRole('button', { name: 'Configure lenses' });
  assert.ok(await side.evaluate(el => document.activeElement === el && getComputedStyle(el).outlineStyle === 'none'));
  assert.equal(await side.locator('button:focus-visible').count(), 0);
  await page.keyboard.press('Tab');
  await configure.and(page.locator(':focus-visible')).waitFor();
  await swipe(cdp, 205, 285, -154, 8);
  await side.waitFor({ state: 'hidden' });
  await drag(cdp, 135, 380, 140);
  await touch(cdp, 'touchCancel');
  await side.waitFor({ state: 'hidden' });
  await drag(cdp, 135, 380, 40);
  await delay(125);
  await touch(cdp, 'touchEnd');
  await side.waitFor({ state: 'hidden' });
  const timestamp = Date.now() / 1000;
  for (const [i, type] of ['touchStart', 'touchMove', 'touchMove', 'touchEnd'].entries()) {
    await cdp.send('Input.dispatchTouchEvent', { type, timestamp: timestamp + i * 0.02,
      touchPoints: i === 3 ? [] : [{ x: 135 + 34 * i, y: 380 }] });
  }
  await page.locator(opened).waitFor();
  await swipe(cdp, 370, 320, -130);
  await side.waitFor({ state: 'hidden' });
  assert.equal(await page.locator('.workspace').evaluate(el => el.inert), false);
  const opener = page.getByRole('button', { name: 'Open channels' });
  await opener.press('Enter');
  await configure.and(page.locator(':focus-visible')).waitFor();
  assert.notEqual(await configure.evaluate(el => getComputedStyle(el).outlineStyle), 'none');
  await page.keyboard.press('Escape');
  await opener.and(page.locator(':focus')).waitFor();
});

test('vertical movement, code, controls, selections and dialogs retain their gestures', async t => {
  const { page, cdp } = await phone(t, { native: true, reducedMotion: 'reduce' });
  const closed = async () => assert.equal(await page.locator(opened).count(), 0);
  const scroll = page.locator(feed);
  const initial = await scroll.evaluate(el => el.scrollTop);
  await scroll.evaluate(el => el.addEventListener('scrollend', () => el.dataset.scrolled = 'true', { once: true }));
  await drag(cdp, 95, 240, 12, 84);
  await touch(cdp, 'touchMove', { x: 285, y: 352 });
  await touch(cdp, 'touchEnd');
  await page.locator(feed + '[data-scrolled]').waitFor();
  assert.ok(await scroll.evaluate(el => el.scrollTop) < initial);
  await closed();
  await page.locator('[data-link-embed="notes"]').getByRole('button', { name: 'Expand' }).tap();
  const table = page.locator('main [data-article-table-scroll]');
  await table.evaluate(el => el.scrollIntoView({ block: 'center' }));
  const bounds = await table.boundingBox();
  await swipe(cdp, 280, bounds.y + bounds.height / 2, -150);
  await page.waitForFunction(el => el.scrollLeft > 0, await table.elementHandle());
  await closed();
  const code = page.locator('main pre').first();
  await code.evaluate(node => { node.scrollIntoView({ block: 'center' }); node.scrollLeft = 250; });
  const box = await code.boundingBox();
  assert.equal(await code.evaluate(el => el.scrollLeft), 250);
  await swipe(cdp, 95, box.y + box.height / 2, 155);
  await closed();
  assert.ok(await code.evaluate(el => el.scrollLeft < 250));
  const input = await page.locator('main textarea').boundingBox();
  await swipe(cdp, input.x + 5, input.y + 8, 155);
  await closed();
  const wave = page.locator('main canvas').first();
  await wave.scrollIntoViewIfNeeded();
  const rect = await wave.boundingBox();
  await swipe(cdp, rect.x + 5, rect.y + rect.height / 2, 135);
  await closed();
  await page.evaluate(() => getSelection().selectAllChildren(document.querySelector('main pre')));
  await swipe(cdp, 90, 242, 140);
  await closed();
  await page.evaluate(() => getSelection().removeAllRanges());
  await page.locator(header + ' [data-view-switch]').tap();
  await swipe(cdp, 245, 115, 100);
  await closed();
  await page.keyboard.press('Escape');
  await page.locator(header + ' [aria-label="Quick Find"]').tap();
  await page.locator('[data-wzyrm-part="quick-find"]').waitFor();
  await swipe(cdp, 75, 380, 180);
  await closed();
  await page.keyboard.press('Escape');
  await page.locator('[data-wzyrm-part="quick-find"]').waitFor({ state: 'hidden' });
  await code.evaluate(node => { node.scrollIntoView({ block: 'center' }); node.scrollLeft = 0; });
  await swipe(cdp, 95, box.y + box.height / 2, 165);
  await page.locator(opened).waitFor();
  assert.equal(await page.locator(rail).evaluate(el => getComputedStyle(el).transitionDuration), '0s');
  await swipe(cdp, 194, 265, -145);
  await page.locator(rail).waitFor({ state: 'hidden' });
});

async function frame(page, i) {
  const shot = page.locator(lightbox + ' [data-pane="A"] img[alt="frame-' + i + '.png"]');
  await shot.waitFor();
  assert.equal(await page.locator(lightbox).getAttribute('aria-label'), 'frame-' + i + '.png');
  assert.equal(await page.locator(opened).count(), 0);
  return shot;
}

test('Lightbox swipes track the touch, cross posts, resist the ends and never open the drawer', async t => {
  const { page, cdp, card } = await phone(t, { native: true });
  await card.locator('.photo').first().tap();
  await frame(page, 1);
  const slide = page.locator(lightbox + ' [data-lightbox-slide]');
  await drag(cdp, 320, 415, -136);
  assert.ok(Math.abs((await slide.boundingBox()).x + 136) < 2);
  await touch(cdp, 'touchEnd');
  await frame(page, 2);
  await swipe(cdp, 70, 420, 160);
  await frame(page, 1);
  await swipe(cdp, 80, 420, 156);
  await frame(page, 0);
  await drag(cdp, 80, 420, 190);
  const x = (await slide.boundingBox()).x;
  assert.ok(x > 0 && x < 40);
  await touch(cdp, 'touchEnd');
  await frame(page, 0);
  await page.waitForFunction(() => document.querySelector('[data-lightbox-slide]').getBoundingClientRect().x === 0);
  await page.locator(lightbox).getByRole('button', { name: 'Preview frame-7.png' }).tap();
  await frame(page, 7);
  await swipe(cdp, 310, 432, -145);
  await frame(page, 7);
  await swipe(cdp, 70, 420, 12, 155);
  await frame(page, 7);
  await swipe(cdp, 85, 20, 135);
  await frame(page, 7);
  const strip = await page.locator(lightbox + ' .filmstrip').boundingBox();
  await swipe(cdp, 100, strip.y + strip.height / 2, 140);
  await frame(page, 7);
  await page.locator(lightbox + ' .close').tap();
  await page.locator(lightbox).waitFor({ state: 'hidden' });
  assert.equal(await page.locator(opened).count(), 0);
});

test('pinch and zoomed panning retain the current image until Fit', async t => {
  const { page, cdp, card } = await phone(t, { width: 360, height: 800, reducedMotion: 'reduce' });
  await card.locator('.photo').first().tap();
  const image = await frame(page, 1);
  const origin = await image.boundingBox();
  await touch(cdp, 'touchStart', { id: 0, x: 135, y: 355 }, { id: 1, x: 225, y: 355 });
  for (let dx = 10; dx <= 90; dx += 10) {
    await touch(cdp, 'touchMove', { id: 0, x: 135 - dx, y: 355 }, { id: 1, x: 225 + dx, y: 355 });
  }
  await touch(cdp, 'touchEnd');
  await frame(page, 1);
  const zoom = await image.boundingBox();
  assert.ok(zoom.width > 2 * origin.width);
  await swipe(cdp, 270, 382, -150);
  await frame(page, 1);
  assert.ok((await image.boundingBox()).x < zoom.x - 75);
  await page.locator(lightbox + ' button.fit').tap();
  await swipe(cdp, 270, 382, -150);
  await frame(page, 2);
  assert.equal(await page.locator(lightbox + ' [data-lightbox-slide]').evaluate(el => el.getAnimations().length), 0);
  await page.locator(lightbox).getByRole('button', { name: 'Zoom in' }).tap();
  await swipe(cdp, 82, 380, 150);
  await frame(page, 2);
});

test('Lightbox video seeks independently of image and video swipes', async t => {
  const path = join(hub.home, 'coast.webm');
  try {
    execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=240x160:r=12:d=5',
      '-c:v', 'libvpx', path]);
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg');
    throw err;
  }
  await save('The bay', [['coast.webm', 'video/webm', await readFile(path)]]);
  const { page, cdp } = await phone(t, { native: true });
  await page.getByRole('button', { name: 'Preview coast.webm' }).tap();
  const video = page.locator(lightbox + ' video');
  await video.waitFor();
  await page.waitForFunction(() => document.querySelector('dialog video')?.duration > 4);
  await video.evaluate(el => { el.pause(); el.currentTime = 0; });
  const seek = await page.locator(lightbox).getByRole('slider', { name: 'Seek video' }).boundingBox();
  await swipe(cdp, seek.x + 12, seek.y + seek.height / 2, seek.width * 0.6);
  assert.ok(await video.evaluate(el => el.currentTime > 2));
  assert.equal(await page.locator(opened).count(), 0);
  const box = await video.boundingBox();
  await swipe(cdp, box.x + 45, box.y + box.height / 2, 142);
  await frame(page, 7);
  await swipe(cdp, 295, 420, -155);
  await video.waitFor();
  assert.equal(await page.locator(lightbox).getAttribute('aria-label'), 'coast.webm');
  assert.equal(await page.locator(opened).count(), 0);
});
