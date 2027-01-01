// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { once } from 'node:events';
import { readFile, writeFile } from 'node:fs/promises';
import { createServer as createHttpServer } from 'node:http';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { Readable } from 'node:stream';
import { setTimeout as delay } from 'node:timers/promises';
import { crc32, deflateSync } from 'node:zlib';
import { closeContext, startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, closeHub, home, baseURL, generalItems;

before(async () => {
  ({ home, baseURL, close: closeHub } = await startHub());
  const general = await (await fetch(baseURL + '/api/v1/channels/general')).json();
  generalItems = new RegExp(`/api/v1/channels/(?:general|${general.id})/items$`);
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  await closeHub?.();
});

// Existing posts can change map detail, history pagination and the position of a new audio clip.
async function freshLibrary(t) {
  const hub = await startHub();
  const context = await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  t.after(async () => { await context.close(); await hub.close(); });
  return context;
}

async function openPage(t, sharedContext) {
  const context = sharedContext ?? await browser.newContext({ baseURL, serviceWorkers: 'block' });
  if (!sharedContext) t.after(() => context.close());
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(() => assert.deepEqual(errors, []));
  await page.goto('/');
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function cardAction(page, card, name) {
  await card.hover();
  await card.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name, exact: true }).click();
}

test('Add a device keeps keyboard focus when a pairing retry replaces the focused button', async t => {
  const page = await openPage(t);
  const opener = page.locator('[data-sidebar-add-device]');
  const panel = page.locator('[data-add-device-modal]');
  const copy = panel.locator('[data-copy-pair-link]');
  const session = {
    id: 'fixture', method: 'tailscale', state: 'waiting', status: 'waiting', verify_code: '123456',
    pair_url: baseURL + '/pair?token=fixture', expires_at: new Date(Date.now() + 60_000).toISOString()
  };
  let retry = false;
  await page.route('**/api/v1/pairing**', route => {
    if (retry) return route.fulfill({ json: session });
    retry = true;
    return route.fulfill({ status: 409, json: { message: 'Device unavailable' } });
  });
  await opener.press('Enter');
  await panel.locator('[data-pair-mode-tailscale]').press('Enter');
  await panel.getByRole('button', { name: 'Try again' }).press('Enter');
  await copy.waitFor();
  for (const key of [null, 'Tab', 'Shift+Tab']) {
    if (key) await page.keyboard.press(key);
    assert.ok(await panel.evaluate(el => el.contains(document.activeElement)), key ?? 'After retry');
  }
  await page.keyboard.press('Escape');
  await panel.waitFor({ state: 'detached' });
  assert.ok(await opener.evaluate(el => el === document.activeElement));
});

test('Add a device shows DNS settings then retries provisioning until the hub returns an Anywhere QR', async t => {
  const page = await openPage(t);
  const panel = page.locator('[data-add-device-modal]');
  const attempts = [];
  await page.route('**/api/v1/pairing', route => {
    attempts.push(route.request().postDataJSON().method);
    if (attempts.length === 1) return route.fulfill({ status: 409, json: {
      action: 'enable_https', error: 'tailscale_https_disabled', message: 'Turn on MagicDNS and HTTPS Certificates.'
    } });
    if (attempts.length === 2) return route.fulfill({ status: 409, json: {
      action: 'wait', error: 'tailscale_cert_pending', message: 'Tailscale is getting a certificate.'
    } });
    return route.fulfill({ status: 201, json: {
      method: 'tailscale', id: 'ready', verify_code: '123456', expires_at: new Date(Date.now() + 60_000).toISOString(),
      pair_url: 'https://studio.example.ts.net/pair?p=fresh'
    } });
  });
  await page.locator('[data-sidebar-add-device]').click();
  await panel.locator('[data-pair-mode-tailscale]').click();
  const link = panel.getByRole('link', { name: /Tailscale DNS/ });
  assert.equal(await link.getAttribute('href'), 'https://login.tailscale.com/admin/dns');
  assert.equal(await panel.locator('[data-pair-qr]').count(), 0);
  await panel.getByRole('button', { name: 'Try again' }).click();
  await panel.getByText(/getting a certificate/).waitFor();
  await panel.locator('[data-pair-qr]').waitFor({ timeout: 7000 });
  await panel.locator('[data-copy-pair-link]').waitFor();
  assert.deepEqual(attempts, ['tailscale', 'tailscale', 'tailscale']);
});

test('Add a device accepts a working Serve route even when the setup command failed', async t => {
  const page = await openPage(t);
  const panel = page.locator('[data-add-device-modal]');
  let enabled = false;
  await page.route('**/api/v1/tailscale/enable-serve', route => {
    enabled = true;
    return route.fulfill({ json: { ok: false, status: { connected: true, serve_active: true } } });
  });
  await page.route('**/api/v1/pairing', route => enabled
    ? route.fulfill({ status: 201, json: {
      method: 'tailscale', id: 'ready', verify_code: '123456', expires_at: new Date(Date.now() + 60_000).toISOString(),
      pair_url: 'https://studio.example.ts.net/pair?p=fresh'
    } })
    : route.fulfill({ status: 409, json: { action: 'enable_serve', message: 'Enable private access.' } }));
  await page.locator('[data-sidebar-add-device]').click();
  await panel.locator('[data-pair-mode-tailscale]').click();
  await panel.locator('[data-enable-private-access]').click();
  await panel.locator('[data-pair-qr]').waitFor();
  assert.equal(await panel.getByRole('alert').count(), 0);
});

test('Add a device shows a direct request while an Anywhere check has failed', { timeout: 12000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const socket = Promise.withResolvers();
  await context.routeWebSocket(/.*/, ws => socket.resolve(ws));
  const page = await openPage(t, context);
  const panel = page.locator('[data-add-device-modal]');
  await page.route('**/api/v1/pairing', route => route.fulfill({ status: 409, json: {
    error: 'tailscale_network', action: 'retry', message: 'Check your network or VPN.'
  } }));
  await page.locator('[data-sidebar-add-device]').click();
  await panel.locator('[data-pair-mode-tailscale]').click();
  await panel.getByText(/network or VPN/).waitFor();
  (await socket.promise).send(JSON.stringify({ type: 'pairing.requested', payload: {
    id: 'direct', transport: 'tailscale', device_name: 'iPhone', verify_code: '123456'
  } }));
  await panel.getByText('Allow iPhone to open your library?').waitFor();
  await panel.locator('[data-pairing-allow]').waitFor();
  assert.equal(await panel.getByRole('alert').count(), 0);
});

test('a rename between the first empty bootstrap and socket connection is replayed', async t => {
  const general = await renameableGeneral(t);
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.route('/api/v1/bootstrap', async route => {
    const response = await route.fetch();
    const boot = await response.json();
    assert.equal(boot.latest_seq, 0);
    await general.update('kpop');
    await route.fulfill({ response });
  }, { times: 1 });
  const page = await openPage(t, context);
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  await page.waitForURL('**/#channel/kpop');
});

test('a fresh hub opens persistent general and keeps Scratchpad distinct', async t => {
  const page = await openPage(t);
  const { channels } = await (await page.request.get('/api/v1/bootstrap')).json();
  assert.ok(!channels.find(ch => ch.slug === 'general').default_ttl_sec);
  assert.ok(channels.find(ch => ch.slug === '_').default_ttl_sec > 0);
  const header = page.locator('[data-wzyrm-part="header"]');
  assert.equal(await header.locator('h1').textContent(), 'general');
  assert.doesNotMatch(await header.innerText(), /\b0\b/);
  assert.equal(await page.getByRole('region', { name: 'Favorites' }).count(), 0);
  const scratch = page.locator('[data-channel-drop-slug="_"]');
  assert.match(await scratch.innerText(), /Scratchpad/);
  const composer = page.locator('main textarea');
  await composer.fill('First note with a #_ mention');
  await composer.press('Enter');
  const card = page.locator('main article').filter({ hasText: 'First note' });
  await card.waitFor();
  const [saved] = await (await page.request.get('/api/v1/channels/general/items')).json();
  assert.equal(saved.body, 'First note with a #_ mention');
  assert.ok(!saved.expires_at);
  await card.getByRole('button', { name: '#_', exact: true }).click();
  await page.waitForURL('**/#channel/_');
  assert.equal(await header.locator('h1').textContent(), 'Scratchpad');
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const find = page.getByRole('combobox', { name: 'Quick Find' });
  for (const query of ['Scratchpad', '#_']) {
    await find.fill(query);
    await page.locator('#qf-results').getByRole('option', { name: 'Scratchpad', exact: true }).waitFor();
  }
});

test('window-edge panels keep the focus ring on controls across all themes', async t => {
  const page = await openPage(t);
  const rail = page.locator('[data-wzyrm-part="rail"]');
  const outline = el => [el === document.activeElement, el.matches(':focus-visible'), getComputedStyle(el).outlineStyle];
  await page.keyboard.press('Tab');
  await rail.focus();
  for (const theme of ['light', 'dark', 'paper', 'mono', 'charcoal']) {
    await page.evaluate(theme => document.documentElement.dataset.theme = theme, theme);
    assert.deepEqual(await rail.evaluate(outline), [true, true, 'none'], theme);
  }
  const find = rail.getByRole('button', { name: 'Quick Find', exact: true });
  await find.focus();
  assert.deepEqual(await find.evaluate(outline), [true, true, 'solid']);
  await page.setViewportSize({ width: 420, height: 720 });
  const opener = page.getByRole('button', { name: 'Open channels' });
  await opener.press('Enter');
  await rail.locator('button:focus-visible').waitFor();
  await page.keyboard.press('Escape');
  await opener.and(page.locator(':focus')).waitFor();
});

test('crossing the sidebar breakpoint never slides desktop channels into place', async t => {
  const page = await openPage(t);
  const rail = page.locator('[data-wzyrm-part="rail"]');
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.setViewportSize({ width: 740, height: 720 });
  await page.getByRole('button', { name: 'Open channels' }).waitFor();
  assert.equal(await rail.evaluate(el => el.getAnimations().length), 0);
  await page.setViewportSize({ width: 800, height: 720 });
  await page.getByRole('slider', { name: 'Sidebar width' }).waitFor();
  assert.deepEqual(await rail.evaluate(el => [el.getBoundingClientRect().left, el.getAnimations().length]), [0, 0]);

  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.setViewportSize({ width: 740, height: 720 });
  await page.getByRole('button', { name: 'Open channels' }).press('Enter');
  await rail.locator('button:focus').waitFor();
  assert.deepEqual(await rail.evaluate(el => [el.getBoundingClientRect().left, el.getAnimations().length]), [0, 0]);
});

const androidPhone = {
  userAgent: 'Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/136.0 Mobile Safari/537.36',
  serviceWorkers: 'block', isMobile: true, hasTouch: true, viewport: { width: 320, height: 568 }
};

async function androidPairingPage(t) {
  const page = await browser.newPage({ ...androidPhone, baseURL });
  t.after(async () => {
    await page.unrouteAll({ behavior: 'wait' });
    await page.close();
  });
  return page;
}

test('an open Android shortcut notices pairing completed in another tab on unlock', async t => {
  const page = await androidPairingPage(t);
  page.setDefaultTimeout(4000);
  let paired = false;
  await page.route('**/api/v1/bootstrap', async route => {
    if (!paired) return route.fulfill({ status: 401, json: { error: 'pairing_required' } });
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...await response.json(), device_id: 'phone' } });
  });
  await page.goto('/');
  await page.locator('[data-pair-code-form]').waitFor();
  paired = true;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await page.locator('main textarea').waitFor();
  assert.equal(await page.locator('[data-pair-landing]').count(), 0);
});

test('restored Android pairing routes wait through an outage and never replay the invite', async t => {
  const page = await androidPairingPage(t);
  page.setDefaultTimeout(5000);
  let outage = true, attempts = 0;
  page.on('request', request => { if (request.url().includes('/pairing/request')) attempts++; });
  await page.route('**/api/v1/bootstrap', async route => {
    if (outage) return route.fulfill({ status: 503, json: { error: 'auth_unavailable' } });
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...await response.json(), device_id: 'android' } });
  });
  await page.goto('/pair?p=used');
  await page.getByText(/Reconnecting/).waitFor();
  assert.equal(page.url(), baseURL + '/pair');
  assert.equal(await page.locator('[data-pair-code-form], [data-pair-android]').count(), 0);
  outage = false;
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await page.locator('main textarea').waitFor();
  for (const path of ['/#pair=used', '/pair/', '/pair?p=used']) {
    const checked = page.waitForResponse('**/api/v1/bootstrap');
    await page.goto(path);
    await checked;
    await page.waitForURL(url => url.pathname === '/' && !url.hash.includes('pair'));
    await page.locator('main textarea').waitFor();
  }
  assert.equal(attempts, 0);

  let rejected = false;
  await page.route('**/api/v1/status', route => route.fulfill({
    status: 401, json: { error: rejected ? 'invalid_device_session' : 'proxy_unavailable' }
  }));
  const resume = async () => {
    const status = page.waitForResponse('**/api/v1/status');
    await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await (await status).finished();
  };
  await resume();
  await page.evaluate(() => new Promise(requestAnimationFrame));
  assert.equal(await page.locator('[data-pair-landing]').count(), 0);
  rejected = true;
  await resume();
  await page.locator('[data-pair-code-form]').waitFor();

  await page.unroute('**/api/v1/status');
  await page.route('**/api/v1/pairing/nearby-request', route => route.fulfill({
    json: { id: 'new', status: 'approved', verify_code: '123456', pair_token: 'new-invite' }
  }));
  await page.route('**/api/v1/pairing/claim', route => route.fulfill({
    json: { session_token: 'replacement', device: { id: 'android' } }
  }));
  // Keep HTTP down until the new session starts its socket, past all initial bootstrap retries.
  outage = true;
  page.once('websocket', () => { outage = false; });
  const recovered = page.waitForResponse(r => r.url().endsWith('/api/v1/bootstrap') && r.ok(), { timeout: 9000 });
  await page.locator('[data-pair-request-access]').tap();
  await recovered;
  await page.locator('main textarea').waitFor();
  assert.equal(await page.locator('[data-pair-landing]').count(), 0);
});

test('Android QR opens the app before consumption or pairs the selected browser exactly once', async t => {
  for (const native of [false, true]) {
    const context = await browser.newContext({ ...androidPhone, baseURL,
      userAgent: androidPhone.userAgent + (native ? ' wzyrm-android/test' : '') });
    t.after(() => context.close());
    const page = await context.newPage();
    page.setDefaultTimeout(5000);
    if (native) await page.addInitScript(() => {
      window.WzyrmSession = {
        postMessage(value) { (window.notifications ??= []).push(value); }
      };
    });
    let starts = 0, claims = 0;
    await page.route('**/api/v1/pairing/request', route => {
      starts++;
      return route.fulfill({ json: { id: 'qr', status: 'approved', verify_code: '123456', library_id: 'desk' } });
    });
    await page.route('**/api/v1/pairing/claim', route => {
      claims++;
      return route.fulfill({ json: { session_token: 'private', device: { id: 'phone' }, library_id: 'desk' } });
    });
    await page.goto('/pair?p=invite');
    if (native) {
      await page.waitForFunction(() => window.notifications?.length === 1);
      assert.deepEqual(await page.evaluate(() => window.notifications), ['desk']);
      assert.equal(page.url(), baseURL + '/pair');
      await page.evaluate(() => window.WzyrmSession.onmessage({ data: 'failed' }));
      await page.getByRole('button', { name: 'Try again' }).tap();
      await page.waitForFunction(() => window.notifications.length === 2);
      await page.evaluate(() => window.WzyrmSession.onmessage({ data: 'saved' }));
    } else {
      const open = page.locator('[data-pair-android]');
      const intent = new URL(await open.getAttribute('href'));
      assert.equal(intent.searchParams.get('url'), baseURL);
      assert.equal(intent.searchParams.get('p'), 'invite');
      assert.equal(starts, 0);
      assert.ok(await open.evaluate(el => el.getBoundingClientRect().right <= innerWidth));
      await page.locator('[data-pair-browser]').tap();
    }
    await page.locator('main textarea').waitFor();
    assert.equal(new URL(page.url()).pathname, '/');
    assert.deepEqual([starts, claims], [1, 1]);
    assert.equal(await page.evaluate(() => localStorage.getItem('wzyrm_token')), null);
  }
});

test('phone pairing fits narrow screens and keeps the composer above the home indicator', async t => {
  const context = await browser.newContext({
    baseURL, serviceWorkers: 'block', isMobile: true, hasTouch: true, viewport: { width: 320, height: 568 }
  });
  t.after(() => context.close());
  const page = await openPage(t, context);
  const cdp = await context.newCDPSession(page);
  await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: { top: 44, bottom: 34 } });
  const status = page.locator('[data-wzyrm-part="status-strip"]');
  assert.ok(await status.evaluate(el => el.getBoundingClientRect().bottom <= innerHeight - 34));
  await page.getByRole('button', { name: 'Attach files' }).tap();
  const choosing = page.waitForEvent('filechooser');
  await page.getByRole('button', { name: 'Videos', exact: true }).tap();
  const picker = await choosing;
  assert.ok(picker.isMultiple());
  assert.equal(await picker.element().getAttribute('accept'), 'video/*');
  await picker.setFiles({ name: 'IMG_0042.MOV', mimeType: 'video/quicktime', buffer: Buffer.from('test') });
  const remove = page.getByRole('button', { name: 'Remove IMG_0042.MOV' });
  assert.ok(await remove.evaluate(el => el.offsetWidth >= 24 && el.offsetHeight >= 24));
  await remove.tap();

  await page.goto('/pair');
  await page.locator('[data-pair-token-toggle]').tap();
  await page.locator('[data-pair-token-input]').waitFor();
  const landing = page.locator('[data-pair-landing]');
  assert.ok(await landing.evaluate(el => el.scrollWidth <= el.clientWidth));
  assert.ok(await landing.locator('input').evaluateAll(els => els.every(el => parseFloat(getComputedStyle(el).fontSize) >= 16)));
  assert.ok(await landing.locator('button').evaluateAll(els => els.every(el => el.getBoundingClientRect().height >= 44)));
});

test('mobile channel sidebar shields composer shortcuts and paste at touch and desktop widths', async t => {
  for (const width of [390, 720]) {
    const context = await browser.newContext({ baseURL, serviceWorkers: 'block', hasTouch: width === 390 });
    t.after(() => context.close());
    const page = await openPage(t, context);
    await page.setViewportSize({ width, height: 800 });
    const opener = page.getByRole('button', { name: 'Open channels' });
    await opener.press('Enter');
    const rail = page.getByRole('dialog', { name: 'Channels', exact: true });
    await rail.locator('button:focus').waitFor();
    await page.keyboard.press('/');
    await page.keyboard.type('findchannel' + width);
    assert.ok(await rail.evaluate(el => el.contains(document.activeElement)));
    await rail.getByRole('button', { name: 'New channel', exact: true }).focus();
    await page.evaluate(() => {
      const clipboardData = new DataTransfer();
      clipboardData.items.add(new File(['private'], 'private.txt'));
      document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
    });
    assert.ok(await rail.evaluate(el => el.contains(document.activeElement)));
    await page.keyboard.press('Escape');
    await opener.and(page.locator(':focus')).waitFor();
    assert.equal(await page.locator('main textarea').inputValue(), '');
    assert.equal(await page.locator('[data-staged-file]').count(), 0);
    await page.keyboard.press('/');
    await page.locator('main textarea:focus').waitFor();
  }
});

test('New channel Add and Enter both select the new mobile posting destination', async t => {
  for (const width of [390, 715]) {
    const context = await browser.newContext({ baseURL, serviceWorkers: 'block', hasTouch: width === 390 });
    t.after(() => context.close());
    const page = await openPage(t, context);
    await page.setViewportSize({ width, height: 800 });
    const button = name => page.getByRole('button', { name, exact: true });
    for (const method of ['add', 'enter']) {
      const slug = 'test-' + width + '-' + method;
      await button('Open channels').click();
      await button('New channel').click();
      const name = page.getByPlaceholder('channel-name');
      await name.fill(slug);
      if (method === 'enter') await name.press('Enter');
      else if (width === 390) await button('Add').tap();
      else await button('Add').click();
      await page.waitForURL('**/#channel/' + slug);
      await page.getByRole('button', { name: 'Destination #' + slug }).waitFor();
    }
  }
});

test('keyboard-opened Settings shows focus on its controls and restores the opener on Escape', async t => {
  const page = await openPage(t);
  const opener = page.getByRole('button', { name: 'Settings', exact: true });
  await opener.press('Enter');
  const panel = page.getByRole('dialog', { name: 'Settings' }).locator('[data-wzyrm-part="modal"]');
  await panel.waitFor();
  assert.deepEqual(await panel.evaluate(el => [el === document.activeElement, getComputedStyle(el).outlineStyle]), [true, 'none']);
  await page.keyboard.press('Tab');
  assert.ok(await panel.evaluate(el => el.contains(document.activeElement) && getComputedStyle(document.activeElement).outlineStyle === 'solid'));
  await page.keyboard.press('Escape');
  await panel.waitFor({ state: 'detached' });
  assert.ok(await opener.evaluate(el => el === document.activeElement));
});

test('status, tag and syntax labels clear 4.97:1 on their composited fills in all five themes', async t => {
  const page = await openPage(t);
  const ratios = await page.evaluate(() => {
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext('2d', { willReadFrequently: true });
    const root = document.documentElement;
    const style = getComputedStyle(root);
    function luminance(...tokens) {
      ctx.clearRect(0, 0, 1, 1);
      for (const token of tokens) {
        const value = style.getPropertyValue('--' + token).trim();
        if (!CSS.supports('color', value)) throw new Error('Invalid color ' + token);
        ctx.fillStyle = value;
        ctx.fillRect(0, 0, 1, 1);
      }
      const [r, g, b, alpha] = ctx.getImageData(0, 0, 1, 1).data;
      if (alpha !== 255) throw new Error('Unexpected transparency in ' + tokens);
      function linear(value) {
        const v = value / 255;
        return v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4;
      }
      return .2126 * linear(r) + .7152 * linear(g) + .0722 * linear(b);
    }
    const results = {};
    for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
      root.dataset.theme = theme;
      for (const surface of ['canvas', 'subtle', 'hover', 'selected', 'sidebar']) {
        const ink = luminance('ink-secondary');
        const bg = luminance('bg-' + surface);
        results[[theme, 'tag', surface].join('/')] = (Math.max(ink, bg) + .05) / (Math.min(ink, bg) + .05);
      }
      for (const type of ['keyword', 'name', 'string', 'number', 'comment']) {
        const ink = luminance('syntax-' + type), bg = luminance('bg-subtle');
        results[[theme, 'syntax', type].join('/')] = (Math.max(ink, bg) + .05) / (Math.min(ink, bg) + .05);
      }
      for (const status of ['status-ok', 'status-warn', 'status-danger']) {
        const ink = luminance(status + '-ink');
        for (const surface of ['frame', 'sidebar', 'canvas', 'subtle', 'hover', 'selected', 'elevated']) {
          const bg = luminance('bg-' + surface, status + '-soft');
          results[[theme, status, surface].join('/')] = (Math.max(ink, bg) + .05) / (Math.min(ink, bg) + .05);
        }
      }
    }
    return results;
  });
  assert.equal(Object.keys(ratios).length, 155);
  for (const [name, ratio] of Object.entries(ratios)) assert.ok(ratio >= 4.97, name + ' measured ' + ratio);
});

test('desktop rail tooltips and the narrow More menu expose the same tools', async t => {
  const page = await openPage(t);
  const rail = page.locator('[data-wzyrm-part="utility-rail"]');
  const actions = await rail.locator('button').all();
  assert.equal(actions.length, 6);
  const labels = [];
  for (const action of actions) {
    const icon = await action.locator('svg').boundingBox();
    assert.equal(icon.x + icon.width / 2 - (await rail.boundingBox()).x, 21);
    const label = await action.getAttribute('aria-label');
    labels.push(label);
    await action.hover();
    const tip = rail.getByRole('tooltip');
    await tip.waitFor({ timeout: 250 });
    assert.ok((await tip.innerText()).includes(label));
    const box = await tip.boundingBox();
    assert.ok(box.x >= 0 && box.y >= 0 && box.x + box.width <= (await rail.boundingBox()).x);
  }
  assert.equal(await rail.getByRole('tooltip').locator('kbd').textContent(), 'I');
  await rail.locator('[data-utility=date]').click();
  const calendar = page.locator('[data-date-filter-popover]');
  const popover = await calendar.boundingBox();
  assert.ok(popover.x + popover.width <= (await rail.boundingBox()).x);
  await calendar.getByRole('button', { name: '7d', exact: true }).click();
  const row = page.locator('[data-wzyrm-part="active-filters"]');
  await row.getByRole('button', { name: 'Save view' }).waitFor();
  await page.setViewportSize({ width: 760, height: 720 });
  await rail.waitFor({ state: 'hidden' });
  const header = page.locator('[data-wzyrm-part="header"]');
  await header.getByRole('button', { name: 'Quick Find' }).waitFor();
  await header.getByRole('button', { name: 'More' }).click();
  for (const name of labels) await page.getByRole('menuitem', { name, exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await header.getByRole('button', { name: 'Filter' }).click();
  assert.equal(await page.getByRole('menuitemradio').count(), 8);
  await page.getByRole('menuitemradio', { name: 'Note' }).waitFor();
  await page.getByRole('menuitemradio', { name: 'Image' }).click();
  await row.getByText('Images').waitFor();
  await row.getByRole('button', { name: 'Clear', exact: true }).click();
  await row.waitFor({ state: 'detached' });
});

test('lens preferences and favorites survive a cached startup followed by a fresh view list', async t => {
  const page = await openPage(t);
  const side = page.locator('[data-wzyrm-part="rail"]');
  const favorites = side.getByRole('region', { name: 'Favorites' });
  const button = (name, root = page) => root.getByRole('button', { name, exact: true });
  const favorite = () => page.getByRole('menuitem', { name: 'Add to Favorites' }).click();
  await button('Configure lenses').click();
  await button('Move From devices up').click();
  await page.getByRole('checkbox', { name: 'Links' }).uncheck();
  await page.keyboard.press('Escape');
  await side.locator('[data-channel-drop-slug="notes"]').click({ button: 'right' });
  await favorite();
  await favorites.waitFor();
  await button('Filter').click();
  await page.getByRole('menuitemradio', { name: 'Image' }).click();
  await button('Save view').click();
  const dialog = page.getByRole('dialog', { name: 'Save view' });
  assert.equal(await dialog.getByLabel('Query').inputValue(), 'in:#general');
  await dialog.getByLabel('Name').fill('Image proofs');
  await button('Save', dialog).click();
  await button('Image proofs', side).hover();
  await button('Actions for Image proofs').click();
  await favorite();
  await button('Image proofs', favorites).waitFor();
  const handle = side.getByRole('slider', { name: 'Sidebar width' });
  await handle.press('End');
  assert.equal((await side.boundingBox()).width, 360);
  const pending = Promise.withResolvers();
  await page.route('/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  await page.reload();
  const snapshot = await pending.promise;
  await favorites.locator('[data-channel-drop-slug="notes"]').waitFor();
  await snapshot.continue();
  await button('Image proofs', favorites).waitFor();
  const lenses = await side.getByRole('navigation', { name: 'Views' }).innerText();
  assert.match(lenses, /^From devices\s+Everything/);
  assert.doesNotMatch(lenses, /Links/);
  assert.equal((await side.boundingBox()).width, 360);
  await handle.dblclick();
  assert.equal((await side.boundingBox()).width, 240);
});

test('an undecodable staged Photoshop image falls back to a removable file tile', async t => {
  const page = await openPage(t);
  const psd = Buffer.alloc(43);
  psd.write('8BPS');
  psd.writeUInt16BE(1, 4);
  psd.writeUInt16BE(3, 12);
  psd.writeUInt32BE(1, 14);
  psd.writeUInt32BE(1, 18);
  psd.writeUInt16BE(8, 22);
  psd.writeUInt16BE(3, 24);
  await page.locator('main input[type=file]').setInputFiles({
    name: 'Cyan proof.psd', mimeType: 'image/vnd.adobe.photoshop', buffer: psd
  });
  const tile = page.locator('[data-staged-file="Cyan proof.psd"]');
  await tile.getByText(/PSD ·/i).waitFor();
  assert.equal(await tile.locator('img').count(), 0);
  await tile.getByRole('button', { name: 'Remove Cyan proof.psd' }).click();
  await tile.waitFor({ state: 'detached' });
});

test('a rejected save keeps the draft and staged file until a successful retry', async t => {
  const page = await openPage(t);
  const composer = page.locator('main textarea');
  const draft = 'Keep my unsent work';
  await composer.fill(draft);
  await page.locator('main input[type=file]').setInputFiles({
    name: 'keep.txt', mimeType: 'text/plain', buffer: Buffer.from('work')
  });
  const preview = page.getByRole('button', { name: 'Remove keep.txt' });
  await preview.waitFor();
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'storage_offline' } }), { times: 1 });
  await composer.press('Enter');
  await page.getByText(/Couldn't save/).waitFor();
  assert.equal(await composer.inputValue(), draft);
  assert.equal(await preview.count(), 1);
  await composer.press('Enter');
  await page.locator('article').getByText(draft, { exact: true }).waitFor();
  assert.equal(await composer.inputValue(), '');
  assert.equal(await preview.count(), 0);
  await page.locator('article').getByText('keep.txt', { exact: true }).first().waitFor();
});

test('Transfers previews and reloads the edited caption with its original file', async t => {
  const page = await openPage(t);
  const input = page.locator('main textarea');
  const transfers = page.locator('[data-outbox-trigger]');
  const row = page.locator('[data-outbox-item]').filter({ hasText: 'needed.txt' });
  await input.fill('Original caption');
  await page.locator('main input[type=file]').setInputFiles({
    name: 'needed.txt', mimeType: 'text/plain', buffer: Buffer.from('file')
  });
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
  await input.press('Enter');
  await page.getByText(/Couldn't save/).waitFor();
  await input.fill('Edited caption');
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await transfers.click();
  await row.getByText('Edited caption', { exact: true }).waitFor();
  await page.reload();
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.getByRole('button', { name: 'Destination #general' }).waitFor();
  assert.equal(await input.inputValue(), '');
  await transfers.click();
  await row.getByText('Edited caption', { exact: true }).waitFor();
  const sent = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await row.getByRole('button', { name: 'Retry' }).click();
  const post = await (await sent).json();
  assert.equal(post.body, 'Edited caption');
  assert.equal(post.attachments[0].filename, 'needed.txt');
  await transfers.waitFor({ state: 'detached' });
});

test('corrected retries keep the caption with its file and leave no stale text transfer', async t => {
  const page = await openPage(t);
  const input = page.locator('main textarea');
  const transfers = page.locator('[data-outbox-trigger]');
  for (const kind of ['document', 'text']) {
    await input.fill('old ' + kind);
    if (kind === 'document') {
      await page.locator('main input[type=file]').setInputFiles({
        name: 'document.txt', mimeType: 'text/plain', buffer: Buffer.from('document')
      });
    }
    await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
    await input.press('Enter');
    const retry = page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Retry' });
    await retry.waitFor();
    await transfers.waitFor();
    await input.fill('corrected ' + kind);
    const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
    if (kind === 'document') await retry.click();
    else await input.press('Enter');
    const item = await (await saved).json();
    assert.equal(item.body, 'corrected ' + kind);
    if (kind === 'document') assert.equal(item.attachments[0].filename, 'document.txt');
    await transfers.waitFor({ state: 'detached' });
    assert.equal(await input.inputValue(), '');
  }
});

test('reordering, splitting and recombining a rejected capture leave no duplicate transfers', async t => {
  const page = await openPage(t);
  const input = page.locator('main textarea');
  const transfers = page.locator('[data-outbox-trigger]');
  const staged = page.locator('[data-staged-file]');
  const names = ['retry-first.txt', 'retry-second.txt'];
  await input.fill('Revised running order');
  await page.locator('main input[type=file]').setInputFiles(names.map(name =>
    ({ name, mimeType: 'text/plain', buffer: Buffer.from(name) })));
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 3 });
  const reject = async count => {
    await input.press('Enter');
    await staged.nth(1).waitFor();
    await transfers.getByText(count === 1 ? '1 needs attention' : '2 need attention', { exact: true }).waitFor();
  };
  await reject(1);
  await staged.first().press('Alt+ArrowRight');
  assert.equal(await staged.first().getAttribute('data-staged-file'), names[1]);
  await reject(1);
  await page.getByRole('button', { name: 'Split (2 posts)' }).click();
  await reject(2);
  await page.getByRole('button', { name: 'One post' }).click();
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await input.press('Enter');
  const post = await (await saved).json();
  assert.deepEqual(post.attachments.map(file => file.filename), names.toReversed());
  await transfers.waitFor({ state: 'detached' });
  await page.reload();
  await page.locator(`article[data-item-id="${post.id}"]`).waitFor();
  assert.equal(await transfers.count(), 0);
});

test('Transfers clears the rest of a partly removed batch without touching new composer files', async t => {
  const page = await openPage(t);
  const input = page.locator('main textarea');
  const add = (...names) => page.locator('main input[type=file]').setInputFiles(names.map(name =>
    ({ name, mimeType: 'text/plain', buffer: Buffer.from(name) })));
  const transfers = page.locator('[data-outbox-trigger]');
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
  await input.fill('Print run');
  await add('original.txt', 'proof.txt');
  await input.press('Enter');
  await transfers.getByText('1 needs attention').waitFor();
  await page.getByRole('button', { name: 'Remove original.txt' }).click();
  await add('new.txt');
  await input.fill('Next run');
  await transfers.click();
  await page.locator('[data-outbox-retry]').click();
  await transfers.waitFor({ state: 'detached' });
  assert.deepEqual(await page.locator('[data-staged-file]').evaluateAll(els => els.map(el => el.dataset.stagedFile)), ['new.txt']);
  assert.equal(await input.inputValue(), 'Next run');
});

test('rejected replies preserve both the original draft and text typed while sending', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const post = await page.request.post('/api/v1/channels/general/items', { data: { body: 'Thread parent' } });
  const parent = page.locator(`article[data-item-id="${(await post.json()).id}"]`);
  await cardAction(page, parent, 'Reply');
  const reply = page.getByPlaceholder('Write a reply...');
  const { promise, resolve } = Promise.withResolvers();
  await page.route(generalItems, route => resolve(route), { times: 1 });
  await reply.fill('First draft');
  await reply.press('Enter');
  const request = await promise;
  await reply.fill('Next thought');
  await request.fulfill({ status: 503, json: { error: 'storage_offline' } });
  await page.getByText(/Couldn't save/).waitFor();
  assert.equal(await reply.inputValue(), 'First draft\nNext thought');
});

async function abortOutboxTransaction(page, operation) {
  await page.evaluate(operation => {
    const original = IDBObjectStore.prototype[operation];
    IDBObjectStore.prototype[operation] = function (...args) {
      const request = original.apply(this, args);
      if (this.name === 'outbox') {
        IDBObjectStore.prototype[operation] = original;
        request.addEventListener('success', () => this.transaction.abort());
      }
      return request;
    };
  }, operation);
}

test('a rolled back Outbox write does not claim a save or lose the draft', async t => {
  const page = await openPage(t);
  await abortOutboxTransaction(page, 'put');
  const composer = page.locator('main textarea');
  await page.route(generalItems, route => route.abort(), { times: 1 });
  await composer.fill('Local only');
  await composer.press('Enter');
  await page.getByText(/Keep this window open until saved/).waitFor();
  await page.locator('[data-outbox-trigger]').getByText('1 needs attention').waitFor();
  assert.equal(await composer.inputValue(), 'Local only');
  assert.equal(await page.locator('[data-item-id^="queued-"]').count(), 0);
});

test('memory-only attachment warnings keep the entire instruction visible on phones and tablets', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.addInitScript(() => Object.defineProperty(window, 'indexedDB', { value: undefined }));
  const page = await openPage(t, context);
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'offline' } }), { times: 1 });
  await dropImage(page);
  const composer = page.locator('main textarea');
  await composer.fill('Retain my attachment');
  await composer.press('Enter');
  const warning = page.locator('[data-wzyrm-part="action-toast"] > span').filter({ hasText: 'Keep this window open until saved.' });
  await warning.waitFor();
  for (const width of [390, 1024]) {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 700 });
    assert.ok(await warning.evaluate(el => {
      const rect = el.getBoundingClientRect();
      return el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight &&
        rect.left >= 0 && rect.right <= innerWidth && rect.top >= 0 && rect.bottom <= innerHeight;
    }), 'full keep-open warning at ' + width);
  }
});

test('an aborted discard keeps the Outbox item available for retry', async t => {
  const page = await openPage(t);
  await page.route(generalItems, route => route.abort(), { times: 1 });
  const composer = page.locator('main textarea');
  await composer.fill('Discard after sync');
  await composer.press('Enter');
  await page.locator('[data-outbox-trigger]').click();
  await abortOutboxTransaction(page, 'delete');
  const discard = page.locator('[data-outbox-discard]');
  await discard.click();
  await page.getByText(/discard.*queued item/i).first().waitFor();
  assert.equal(await page.getByText('Discarded queued item').count(), 0);
  await discard.click();
  await page.getByText('Discarded queued item').waitFor();
  assert.equal(await page.locator('[data-outbox-trigger]').count(), 0);
});

test('retrying after local cleanup failed does not post the same save twice', async t => {
  const page = await openPage(t);
  const composer = page.locator('main textarea');
  await page.route(generalItems, route => route.abort(), { times: 1 });
  await composer.fill('Once only');
  await composer.press('Enter');
  await page.locator('[data-outbox-trigger]').click();
  const retry = page.locator('[data-outbox-retry]');
  await abortOutboxTransaction(page, 'delete');
  await retry.click();
  await page.locator('article:not([data-item-id^="queued-"])').getByText('Once only', { exact: true }).waitFor();
  await retry.click();
  await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  assert.equal(rows.filter(item => item.body === 'Once only').length, 1);
});

test('two tabs reconnecting together flush each pending save once', async t => {
  const first = await openPage(t);
  const second = await openPage(t, first.context());
  await first.route(generalItems, route => route.abort(), { times: 1 });
  const composer = first.locator('main textarea');
  await composer.fill('Two windows');
  await composer.press('Enter');
  await first.locator('[data-outbox-trigger]').waitFor();
  await first.context().route(generalItems, async route => {
    if (route.request().method() === 'POST') await delay(150);
    await route.continue();
  });
  await Promise.all([first, second].map(page => page.evaluate(() => dispatchEvent(new Event('online')))));
  for (const page of [first, second]) {
    await page.locator('article:not([data-item-id^="queued-"])').getByText('Two windows').first().waitFor();
    await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
    assert.equal(await page.locator('[data-item-id^="queued-"]').count(), 0);
  }
  const saves = await (await first.request.get('/api/v1/channels/general/items')).json();
  assert.equal(saves.filter(item => item.body === 'Two windows').length, 1);
});

test('a reload during upload reuses the committed capture ID after the hub response was lost', async t => {
  const page = await openPage(t);
  const text = 'The network lost my receipt';
  const posted = Promise.withResolvers();
  const ids = [];
  await page.context().route(generalItems, async route => {
    if (route.request().method() !== 'POST') return route.continue();
    ids.push(/name="capture_id"\r\n\r\n([^\r]+)/.exec(route.request().postDataBuffer().toString())[1]);
    if (ids.length > 1) return route.continue();
    const response = await route.fetch();
    posted.resolve(await response.json());
  });
  await page.locator('main textarea').fill(text);
  await dropImage(page);
  await page.locator('main textarea').press('Enter');
  const original = await posted.promise;
  await page.locator('[data-outbox-trigger]').click();
  await page.locator('[data-outbox-popover]').getByText('Uploading…').waitFor();
  assert.equal(await page.locator('[data-outbox-retry]').count(), 0);
  assert.equal(await page.evaluate(() => dispatchEvent(new Event('beforeunload', { cancelable: true }))), false);
  const other = await openPage(t, page.context());
  await other.locator('[data-outbox-trigger]').getByText('1 uploading').waitFor();
  assert.equal(ids.length, 1);
  await other.close();
  await page.reload();
  await page.locator(`article[data-item-id="${original.id}"]`).waitFor();
  await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  assert.equal(await page.getByText('Saved to #general').count(), 0);
  assert.equal(await page.locator('main textarea').inputValue(), '');
  assert.deepEqual(ids, [ids[0], ids[0]]);
  const saved = await (await page.request.get('/api/v1/channels/general/items')).json();
  assert.equal(saved.filter(item => item.body === text).length, 1);
  assert.equal(original.attachments[0].filename, 'cover.png');
});

test('a surviving tab resumes an interrupted upload after its owner disappears', async t => {
  const first = await openPage(t);
  await first.context().clock.install();
  const other = await openPage(t, first.context());
  const text = 'The first window closed';
  const started = Promise.withResolvers();
  await first.route(generalItems, route => started.resolve(route), { times: 1 });
  await first.locator('main textarea').fill(text);
  await first.locator('main textarea').press('Enter');
  await started.promise;
  const trigger = other.locator('[data-outbox-trigger]');
  await trigger.getByText('1 uploading').waitFor();
  await first.close();
  await other.clock.fastForward(31000);
  await trigger.waitFor({ state: 'detached' });
  await other.locator('article').getByText(text, { exact: true }).waitFor();
});

test('real IndexedDB keeps a large file across an interrupted chunk upload', async t => {
  const page = await openPage(t);
  const size = 26 * 1024 * 1024;
  await page.locator('main textarea').evaluate((input, size) => {
    const dataTransfer = new DataTransfer();
    dataTransfer.items.add(new File([new Uint8Array(size)], 'large.bin'));
    input.dispatchEvent(new DragEvent('drop', { dataTransfer, bubbles: true, cancelable: true }));
  }, size);
  await page.getByRole('button', { name: 'Remove large.bin' }).waitFor();
  const started = Promise.withResolvers();
  await page.route('/api/v1/uploads', route => started.resolve(route), { times: 1 });
  await page.locator('main textarea').press('Enter');
  const session = await started.promise;
  const bytes = await page.evaluate(async () => new Promise((resolve, reject) => {
    const open = indexedDB.open('wzyrm_cache_v1');
    open.onsuccess = () => {
      const db = open.result;
      const get = db.transaction('outbox').objectStore('outbox').getAll();
      get.onsuccess = () => resolve(get.result[0]?.files[0]?.blob.size);
      get.onerror = () => reject(get.error);
      db.close();
    };
    open.onerror = () => reject(open.error);
  }));
  assert.equal(bytes, size);
  await session.abort();
  await page.locator('[data-outbox-trigger]').getByText('1 waiting').click();
  const panel = page.locator('[data-outbox-popover]');
  await panel.getByText('Waiting to sync').waitFor();
  await panel.getByRole('button', { name: 'Restore to composer' }).click();
  await page.locator('[data-outbox-trigger]').getByText('1 editing').waitFor();
  await page.reload();
  await page.getByRole('button', { name: 'Remove large.bin' }).waitFor();
});

test('restoring a rejected memo and image survives reload, stays paused and saves once after editing', async t => {
  const page = await openPage(t);
  const trigger = page.locator('[data-outbox-trigger]');
  const panel = page.locator('[data-outbox-popover]');
  const composer = page.locator('main textarea');
  let attempts = 0;
  await page.route(generalItems, route => route.request().method() === 'POST' && ++attempts === 1
    ? route.fulfill({ status: 503, json: { error: 'Busy' } }) : route.continue());
  await page.locator('main input[type=file]').setInputFiles({
    name: 'voice-memo.webm', mimeType: 'audio/webm', buffer: Buffer.from('voice')
  });
  await dropImage(page);
  await composer.press('Enter');
  await trigger.getByText('1 needs attention').click();
  await panel.getByText("Couldn't save").waitFor();
  await panel.getByRole('button', { name: 'Restore to composer' }).click();
  await trigger.getByText('1 editing').waitFor();
  await page.reload();
  await trigger.getByText('1 editing').click();
  await panel.getByText('Editing in composer').waitFor();
  assert.equal(await panel.getByRole('button', { name: /Retry/ }).count(), 0);
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await panel.getByRole('button', { name: 'Open in composer' }).click();
  await page.getByRole('button', { name: 'Remove voice-memo.webm' }).waitFor();
  await page.getByRole('button', { name: 'Remove cover.png' }).waitFor();
  assert.equal(attempts, 1);
  const text = 'Caption added after restoring';
  await composer.fill(text);
  await composer.press('Enter');
  await page.locator('article').getByText(text).waitFor();
  await trigger.waitFor({ state: 'detached' });
  assert.equal(attempts, 2);
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  const post = rows.find(item => item.body === text);
  assert.deepEqual(post.attachments.map(file => file.filename), ['voice-memo.webm', 'cover.png']);
  assert.equal(await (await page.request.get(post.attachments[0].content_url)).text(), 'voice');
});

async function useGeneratedMicrophone(page) {
  await page.evaluate(() => {
    window.memoTracks = [];
    Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia: async () => {
      const audio = new AudioContext();
      const source = audio.createOscillator();
      const target = audio.createMediaStreamDestination();
      source.connect(target);
      source.start();
      window.memoTracks.push(...target.stream.getTracks());
      return target.stream;
    } } });
  });
}

test('Escape in a reply discards only the focused memo and leaves the channel recording intact', async t => {
  const page = await openPage(t);
  await useGeneratedMicrophone(page);
  const post = await save(page, 'Recording in two composers');
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  const thread = page.locator('[data-wzyrm-part="thread-drawer"]');
  const tracks = () => page.evaluate(() => window.memoTracks.map(track => track.readyState));
  async function start(scope) {
    await scope.getByRole('button', { name: 'Attach files' }).click();
    await scope.getByRole('menuitem', { name: 'Record Voice Memo' }).click();
    await scope.getByRole('button', { name: 'Pause recording' }).waitFor();
  }
  await start(page.locator('main'));
  await cardAction(page, card, 'Reply');
  await start(thread);
  assert.deepEqual(await tracks(), ['live', 'live']);
  await thread.getByRole('button', { name: 'Discard recording' }).press('Escape');
  assert.deepEqual(await tracks(), ['live', 'ended']);
  await thread.locator('textarea').press('Escape');
  await thread.waitFor({ state: 'detached' });
  assert.deepEqual(await tracks(), ['live', 'ended']);
  await page.getByRole('button', { name: 'Discard recording' }).press('Escape');
  assert.deepEqual(await tracks(), ['ended', 'ended']);
});

test('Escape restores keyboard focus to the mobile voice memo button', async t => {
  const page = await openPage(t);
  await useGeneratedMicrophone(page);
  await page.setViewportSize({ width: 390, height: 844 });
  const mic = page.getByRole('button', { name: 'Hold to record a voice memo' });
  await mic.press('Enter');
  await page.getByRole('button', { name: 'Pause recording' }).waitFor();
  await page.keyboard.press('Escape');
  await mic.waitFor();
  assert.ok(await mic.evaluate(el => el === document.activeElement));
});

for (const interruption of ['hidden tab', 'channel switch']) {
  test(`recording interruption on ${interruption} restores real audio to the original draft`, async t => {
    const page = await openPage(t);
    await useGeneratedMicrophone(page);
    await page.getByRole('button', { name: 'Attach files' }).click();
    await page.getByRole('menuitem', { name: 'Record Voice Memo' }).click();
    await page.getByRole('button', { name: 'Pause recording' }).waitFor();
    await delay(500);
    if (interruption === 'hidden tab') {
      await page.evaluate(() => {
        Object.defineProperty(document, 'hidden', { configurable: true, value: true });
        document.dispatchEvent(new Event('visibilitychange'));
        delete document.hidden;
      });
    } else {
      await page.locator('[data-channel-drop-slug="notes"]').click();
    }
    await page.getByText(/Voice memo kept in your #general draft/).waitFor();
    const memo = page.locator('[data-staged-file^="voice-memo-"]');
    assert.equal(await memo.count(), interruption === 'hidden tab' ? 1 : 0);
    await page.reload();
    await page.locator('[data-channel-drop-slug="general"]').click();
    await memo.waitFor();
    await page.locator('[data-outbox-trigger]').getByText('1 editing').waitFor();
    const saved = page.waitForResponse(r => r.request().method() === 'POST' && generalItems.test(r.url()));
    await page.locator('main textarea').press('Enter');
    const post = await (await saved).json();
    assert.ok(post.attachments[0].size_bytes > 0);
    assert.match(post.attachments[0].mime_type, /^audio\//);
    const duration = await page.evaluate(async url => {
      const context = new AudioContext();
      const audio = await context.decodeAudioData(await (await fetch(url)).arrayBuffer());
      await context.close();
      return audio.duration;
    }, post.attachments[0].content_url);
    assert.ok(duration > 0);
    await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  });
}

async function save(page, body, extra = {}) {
  const response = await page.request.post('/api/v1/channels/general/items', { data: { body, ...extra } });
  assert.equal(response.status(), 201);
  return response.json();
}

test('a delayed Pinned page preserves live edits, additions and deletions', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const pin = body => save(page, body, { pinned: true });
  const kept = await pin('Pinned unchanged');
  const removed = await pin('Pinned to remove');
  const edited = await pin('Pinned old title');
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await feed.getByText(removed.body, { exact: true }).waitFor();
  await feed.getByText(edited.body, { exact: true }).waitFor();
  const held = Promise.withResolvers();
  await page.route(url => url.searchParams.get('lens') === 'pinned', r => held.resolve(r), { times: 1 });
  await page.getByRole('button', { name: 'Pinned items', exact: true }).click();
  const route = await held.promise;
  const snapshot = await route.fetch();
  assert.equal((await page.request.delete('/api/v1/items/' + removed.id)).status(), 200);
  const title = 'Pinned new title';
  assert.equal((await page.request.patch('/api/v1/items/' + edited.id, { data: { body: title } })).status(), 200);
  const added = await pin('Pinned during load');
  await feed.getByText(removed.body, { exact: true }).waitFor({ state: 'detached' });
  await feed.getByText(title, { exact: true }).waitFor();
  await feed.getByText(added.body, { exact: true }).waitFor();
  await route.fulfill({ response: snapshot });
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await drawer.getByText(kept.body, { exact: true }).waitFor();
  for (const name of [removed.body, edited.body]) assert.equal(await drawer.getByText(name, { exact: true }).count(), 0);
  for (const name of [title, added.body]) assert.equal(await drawer.getByText(name, { exact: true }).count(), 1);
});

test('a late Pinned response cannot show the previous channel while the next feed loads', { timeout: 12000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const old = await save(context, 'Only pinned in general', { pinned: true });
  const next = await context.request.post('/api/v1/channels/notes/items', { data: { body: 'Only pinned in notes', pinned: true } });
  const note = await next.json();
  const page = await openPage(t, context);
  const pins = Promise.withResolvers(), feed = Promise.withResolvers();
  await page.route(url => url.searchParams.get('lens') === 'pinned', r => pins.resolve(r), { times: 1 });
  await page.getByRole('button', { name: 'Pinned items', exact: true }).click();
  const route = await pins.promise;
  const snapshot = await route.fetch();
  await page.route(url => url.pathname.includes(note.channel_id) && url.searchParams.has('page'), async route => {
    await feed.promise;
    await route.continue();
  });
  await page.locator('[data-channel-drop-slug="notes"]').click();
  const drawer = page.getByLabel('Pinned items in #notes', { exact: true });
  await drawer.getByText('Loading pinned items…').waitFor();
  const loaded = page.waitForResponse(r => r.request() === route.request());
  await route.fulfill({ response: snapshot });
  await (await loaded).finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await drawer.getByText(old.body, { exact: true }).count(), 0);
  feed.resolve();
  await drawer.getByText(note.body, { exact: true }).waitFor();
});

test('a move from another client removes a pinned post from both source views', async t => {
  const page = await openPage(t);
  const post = await save(page, 'Pinned move', { pinned: true });
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  await card.waitFor();
  await page.getByRole('button', { name: 'Pinned items', exact: true }).click();
  const pinned = page.locator('[data-wzyrm-part="pinned-drawer"]').getByText(post.body, { exact: true });
  await pinned.waitFor();
  const response = await page.request.patch('/api/v1/items/' + post.id, { data: { channel_slug: 'notes' } });
  assert.equal(response.status(), 200);
  await Promise.all([card, pinned].map(row => row.waitFor({ state: 'detached' })));
  await page.getByRole('button', { name: 'Close pinned drawer' }).click();
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await card.waitFor();
});

test('file lens gains new files and drops a post when its last file is removed', async t => {
  const page = await openPage(t);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.waitForURL('**/#lens/file');
  const response = await page.request.post('/api/v1/channels/general/items', {
    multipart: { body: 'Has accompanying text', files: { name: 'design.txt', mimeType: 'text/plain', buffer: Buffer.from('file') } }
  });
  assert.equal(response.status(), 201);
  const post = await response.json();
  const row = page.locator(`[data-file-row="${post.attachments[0].id}"]`);
  await row.waitFor();
  assert.equal(await page.getByRole('button', { name: 'List', exact: true }).getAttribute('aria-pressed'), 'true');
  await row.press('Space');
  await page.locator('[data-file-preview] pre').filter({ hasText: /^file$/ }).waitFor();
  assert.equal((await page.request.delete('/api/v1/attachments/' + post.attachments[0].id)).status(), 200);
  await row.waitFor({ state: 'detached' });
  assert.equal(await page.locator('[data-file-preview]').count(), 0);
  await page.locator('[data-channel-drop-slug="general"]').click();
  await page.locator(`article[data-item-id="${post.id}"]`).getByText(post.body, { exact: true }).waitFor();
});

test('Files filters include standalone media and separate documents from other files', async t => {
  const page = await openPage(t);
  const samples = [
    ['Images', 'frame.png', 'image/png'], ['Video', 'clip.mp4', 'video/mp4'],
    ['Audio', 'tune.wav', 'audio/wav'], ['Documents', 'paper.pdf', 'application/pdf'],
    ['Other', 'session.project', 'application/octet-stream']
  ];
  const ids = [];
  t.after(async () => {
    for (const id of ids) await fetch(baseURL + '/api/v1/attachments/' + id, { method: 'DELETE' });
  });
  for (const [, name, mimeType] of samples) {
    const response = await page.request.post('/api/v1/channels/general/items', {
      multipart: { files: { name, mimeType, buffer: Buffer.from([0, 1, 2, ids.length]) } }
    });
    assert.equal(response.status(), 201);
    ids.push((await response.json()).attachments[0].id);
  }
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  const table = page.getByRole('grid', { name: 'Files' });
  const row = id => table.locator('[data-file-row="' + id + '"]');
  const names = samples.map(([label]) => label);
  await Promise.all(ids.map(id => row(id).waitFor()));
  for (const label of [...names, 'All']) {
    await page.locator('[data-filter-trigger]').click();
    assert.deepEqual(await page.getByRole('menuitemradio').allTextContents().then(v => v.map(s => s.trim())), ['All', ...names]);
    await page.getByRole('menuitemradio', { name: label, exact: true }).click();
    await Promise.all(ids.map((id, i) => row(id).waitFor({ state: label === 'All' || names[i] === label ? 'visible' : 'detached' })));
  }
});

test('tag results drop a post when another client removes the tag', async t => {
  const page = await openPage(t);
  const post = await save(page, 'Tagged #trackme');
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  const loaded = page.waitForResponse(r => r.url().includes('/api/v1/search?'));
  await card.getByRole('button', { name: 'Tag trackme', exact: true }).click();
  await loaded;
  await card.waitFor();
  await page.getByRole('button', { name: 'Remove tag trackme filter' }).waitFor();
  assert.equal(await page.locator('[data-wzyrm-part="header"] h1').textContent(), 'Everything');
  const response = await page.request.post('/api/v1/items/' + post.id + '/tags', { data: { remove: ['trackme'] } });
  assert.equal(response.status(), 200);
  await card.waitFor({ state: 'detached' });
});

async function uploadImages(page, names) {
  const buffer = await (await page.request.get('/icon-512.png')).body();
  const files = names.map(name => ({ name, mimeType: 'image/png', buffer }));
  await page.locator('main input[type=file]').setInputFiles(files);
  const created = page.waitForResponse(r => /\/api\/v1\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST');
  await page.locator('main textarea').press('Enter');
  const post = await (await created).json();
  assert.equal(post.channel_slug, 'general');
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  await card.waitFor();
  return { card, post };
}

test('Inspector opened from Pinned keeps the file through a repeated I and Space', async t => {
  const page = await openPage(t);
  const { post } = await uploadImages(page, ['wildlife.png']);
  await page.request.patch('/api/v1/items/' + post.id, { data: { pinned: true } });
  const { card } = await uploadImages(page, ['studio.png']);
  await card.focus();
  await page.keyboard.press('Control+Shift+p');
  const preview = page.locator('[data-pinned-id="' + post.id + '"]').getByRole('button', { name: 'Preview wildlife.png' });
  await preview.focus();
  await page.keyboard.down('i');
  const inspector = page.locator('[data-wzyrm-part="inspector-drawer"]');
  await inspector.and(page.locator(':focus')).waitFor();
  await page.keyboard.down('i');
  await page.keyboard.up('i');
  await page.keyboard.press('Space');
  await page.locator('[data-wzyrm-part="lightbox"][aria-label="wildlife.png"]').waitFor();
});

test('touch selectors in Stream and Pinned appear only while selecting files', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', hasTouch: true });
  t.after(() => context.close());
  const page = await openPage(t, context);
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const wav = renderWav({ left: new Float32Array(2400), sampleRate: 24000 }, defaultPatch(0.1), 16);
  const form = new FormData();
  form.append('files', new Blob(['Text'], { type: 'text/plain' }), 'touch.txt');
  form.append('files', new Blob([wav], { type: 'audio/wav' }), 'touch.wav');
  form.append('files', await (await fetch(baseURL + '/icon-512.png')).blob(), 'touch.png');
  const item = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).json();
  await page.request.patch('/api/v1/items/' + item.id, { data: { pinned: true } });
  await page.setViewportSize({ width: 390, height: 835 });
  const check = async (root, selecting) => {
    for (const file of item.attachments) {
      const button = root.locator(`[data-attachment-select][aria-label$="${file.filename}"]`);
      await button.waitFor({ state: 'attached' });
      assert.equal(await button.evaluate(el => el.checkVisibility({ opacityProperty: true })), selecting, file.filename);
    }
  };
  const card = page.locator('article[data-item-id="' + item.id + '"]');
  await check(card, false);
  // The menu dismisses if the pending pin or viewport resize moves its anchor.
  await card.locator('button[aria-label="Unpin entire post"]').waitFor({ state: 'attached' });
  await scrollState(page.locator('[data-wzyrm-part="feed"]'));
  await cardAction(page, card, 'Select files');
  await check(card, true);
  await page.keyboard.press('Control+Shift+p');
  const pinned = page.locator('[data-pinned-id="' + item.id + '"]');
  await check(pinned, true);
  for (const file of item.attachments) {
    await pinned.getByRole('button', { name: 'Deselect ' + file.filename, exact: true }).tap();
  }
  await check(pinned, false);
});

test('one Semantic Grid drag adds a grouped post once to a populated Shelf', async t => {
  const page = await openPage(t, await freshLibrary(t));
  const seed = await save(page, 'Existing reference');
  const origin = page.locator('article[data-item-id="' + seed.id + '"]');
  await origin.focus();
  await page.keyboard.press('Shift+s');
  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  await shelf.locator('[data-key="item:' + seed.id + '"]').waitFor();
  const { post } = await uploadImages(page, ['book1.png', 'book2.png']);
  await page.locator('[data-view-mode="semantic"]').click();
  const cell = page.locator('[data-semantic-cell="' + post.id + '"]');
  await cell.hover();
  await cell.locator('[data-semantic-drag-handle]').dragTo(shelf);
  await shelf.locator('[data-key="item:' + post.id + '"]').waitFor();
  assert.equal(await shelf.locator('[data-key]').count(), 2);
});

test('Space activates the focused Semantic Grid Jump button without opening a preview', async t => {
  const page = await openPage(t, await freshLibrary(t));
  const { post, card } = await uploadImages(page, ['semantic-space.png']);
  await page.locator('[data-view-mode="semantic"]').click();
  const cell = page.locator('[data-semantic-cell="' + post.id + '"]');
  await cell.click();
  const jump = cell.getByRole('button', { name: 'Jump to post' });
  await jump.focus();
  await jump.press('Space');
  await card.waitFor();
  assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
  assert.equal(await page.locator('[data-view-mode="stream"]').getAttribute('aria-pressed'), 'true');
});

test('a clipped preview keeps the extension and the full filename through a resize', async t => {
  const page = await openPage(t);
  const name = 'winter-edition-'.repeat(7) + 'proof.png';
  const { card, post } = await uploadImages(page, [name]);
  await page.setViewportSize({ width: 786, height: 680 });
  await card.locator('[data-preview-id="' + post.attachments[0].id + '"]').click();
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  const title = box.locator('header strong[title]');
  const suffix = box.locator('[data-file-suffix=".png"]');
  await suffix.waitFor();
  assert.equal(await title.textContent(), name);
  assert.equal(await box.getAttribute('aria-label'), name);
  assert.match(await title.evaluate(n => getComputedStyle(n, '::before').content), /\.png/);
  await page.setViewportSize({ width: 1640, height: 680 });
  await suffix.waitFor({ state: 'detached' });
  assert.equal(await title.textContent(), name);
  assert.equal(await title.evaluate(n => n.scrollWidth <= n.clientWidth), true);
});

test('Lightbox peeks without navigation and keeps filmstrip picks after comparison', async t => {
  const page = await openPage(t);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const { card, post } = await uploadImages(page, ['proof-a.png', 'proof-b.png', 'proof-c.png']);
  const [a, b, c] = post.attachments;
  const tile = card.locator('[data-preview-id="' + b.id + '"]');
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  const strip = box.getByRole('group', { name: 'Filmstrip' });
  const length = await page.evaluate(() => history.length);
  await tile.focus();
  await page.keyboard.down('Space');
  await box.getByText('Peek', { exact: true }).waitFor();
  assert.equal(await box.getAttribute('aria-label'), b.filename);
  await page.keyboard.up('Space');
  await box.waitFor({ state: 'detached' });
  assert.equal(await page.evaluate(() => history.length), length);

  await tile.press('Space');
  await strip.waitFor();
  await page.keyboard.press('x');
  await strip.getByRole('button', { name: 'Deselect ' + b.filename }).waitFor();
  await page.keyboard.press('ArrowLeft');
  assert.equal(await box.getAttribute('aria-label'), a.filename);
  await box.getByRole('checkbox', { name: 'Select current file' }).click();
  await strip.getByRole('button', { name: 'Preview ' + c.filename }).click({ modifiers: ['Shift'] });
  const imageA = box.getByRole('img', { name: a.filename });
  const imageB = box.getByRole('img', { name: c.filename });
  await imageB.dblclick();
  await box.getByLabel('Zoom level').filter({ hasText: '200%' }).waitFor();
  assert.equal((await imageA.boundingBox()).width, (await imageB.boundingBox()).width);
  await page.keyboard.down('Backslash');
  await imageA.waitFor({ state: 'hidden' });
  await page.keyboard.up('Backslash');
  await imageA.waitFor();
  await page.keyboard.press('Escape');
  await imageB.waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');
  await box.waitFor({ state: 'detached' });
  await page.getByRole('region', { name: 'Selected files actions' }).getByText('2 files selected').waitFor();
});

test('selection tags stay on three of nine images in Stream, Grid and Quick Find', async t => {
  const page = await openPage(t);
  const { card, post } = await uploadImages(page, Array.from({ length: 9 }, (_, n) => `frame-${n}.png`));
  const picks = post.attachments.filter((_, i) => [1, 4, 7].includes(i));
  for (const file of picks) {
    await card.getByRole('button', { name: 'Select ' + file.filename }).click();
  }
  await page.getByRole('button', { name: 'Tag selected files' }).click();
  const input = page.getByRole('textbox', { name: 'Tags for selected files' });
  await input.fill('#pick');
  await input.press('Enter');
  await card.locator('[data-file-tags]').nth(2).waitFor();
  const ids = picks.map(file => file.id);
  const updated = await (await page.request.get('/api/v1/items/' + post.id)).json();
  assert.ok(!updated.tags?.some(t => t.name === 'pick'));
  assert.deepEqual(updated.attachments.filter(file => file.tags?.some(t => t.name === 'pick')).map(f => f.id), ids);
  assert.equal(await card.getByText('pick', { exact: true }).count(), 3);
  await page.getByRole('button', { name: 'Clear selection', exact: true }).click();
  await card.getByText('pick', { exact: true }).first().click();
  const expand = card.getByRole('button', { name: /Showing 3 of 9 files/ });
  await expand.waitFor();
  assert.equal(await card.locator('img').count(), 3);
  await expand.click();
  assert.equal(await card.locator('img').count(), 9);
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const grid = page.locator('[data-grid-date-group] img');
  await grid.nth(2).waitFor();
  assert.deepEqual(await grid.evaluateAll(images => images.map(img => img.alt)), picks.map(file => file.filename));
  await find(page, '#pick');
  const strip = page.getByRole('group', { name: 'Attachments' }).getByRole('button');
  assert.deepEqual(await strip.evaluateAll(buttons => buttons.map(b => b.title)), picks.map(file => file.filename));
  await page.getByRole('button', { name: 'Grid view' }).click();
  assert.deepEqual(await page.locator('#qf-results [data-attachment-id]').evaluateAll(rows =>
    rows.map(row => row.dataset.attachmentId)), ids);
});

test('Pin and tag failures can retry the exact action without clearing newer input', async t => {
  const page = await openPage(t);
  const post = await save(page, 'Filing retry #category');
  const card = page.locator('article[data-item-id="' + post.id + '"]');
  const retry = page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Retry' });
  const endpoint = '/api/v1/items/' + post.id;
  const fail = route => route.fulfill({ status: 503, json: { error: 'No connection' } });
  await card.waitFor();
  await page.route(endpoint, fail, { times: 1 });
  await cardAction(page, card, 'Pin');
  await retry.click();
  await card.getByRole('button', { name: 'Unpin', exact: true }).waitFor({ state: 'attached' });
  await page.route(endpoint + '/tags', fail, { times: 1 });
  await cardAction(page, card, 'Edit tags');
  const input = card.getByRole('textbox', { name: 'Tag name' });
  await input.fill('atlas,journey');
  await input.press('Enter');
  await retry.waitFor();
  await input.fill('new draft');
  await retry.click();
  await card.getByRole('button', { name: 'Tag atlas', exact: true }).waitFor();
  await card.getByRole('button', { name: 'Tag journey', exact: true }).waitFor();
  assert.equal(await input.inputValue(), 'new draft');
});

test('Inspector edits one file, post tags cover siblings and a saved search follows changes', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const view = await context.request.post('/api/v1/views', { data: { name: 'Proofs', query: '#series #proof ext:png' } });
  assert.equal(view.status(), 201);
  const page = await openPage(t, context);
  const { card, post } = await uploadImages(page, ['left.png', 'right.png']);
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const group = name => drawer.getByRole('group', { name, exact: true });
  const tag = async (where, name) => {
    const input = where.getByRole('textbox', { name: 'Tag name' });
    await input.fill(name);
    await input.press('Enter');
    await where.getByText(name, { exact: true }).waitFor();
    await input.press('Escape');
  };
  await card.hover();
  await card.getByRole('button', { name: 'Tag entire post' }).click();
  await tag(card, 'series');
  await card.getByAltText('right.png').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Tag this file', exact: true }).click();
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Tag name');
  await tag(group('This file'), 'proof');
  await group('Post').getByText('series', { exact: true }).waitFor();
  await drawer.getByRole('button', { name: 'left.png' }).click();
  assert.equal(await drawer.getByText('proof', { exact: true }).count(), 0);
  assert.equal(await group('Post').getByText('series', { exact: true }).count(), 1);
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await page.getByRole('button', { name: 'Proofs', exact: true }).click();
  await card.getByRole('button', { name: /Showing 1 of 2 files/ }).waitFor();
  assert.deepEqual(await card.locator('img').evaluateAll(files => files.map(f => f.alt)), ['right.png']);
  const left = '/api/v1/attachments/' + post.attachments[0].id + '/tags';
  assert.ok((await page.request.post(left, { data: { add: ['proof'] } })).ok());
  await card.getByAltText('left.png').waitFor();
  const right = card.locator('[data-file-tags="' + post.attachments[1].id + '"]');
  await right.getByText('proof', { exact: true }).hover();
  await right.getByRole('button', { name: 'Remove tag proof from right.png' }).click();
  await card.getByAltText('right.png').waitFor({ state: 'detached' });
  assert.ok(await card.getByAltText('left.png').isVisible());
  assert.ok((await page.request.post(left, { data: { remove: ['proof'] } })).ok());
  await card.waitFor({ state: 'detached' });
});

test('a single file keeps shared tags removable at either scope without duplicate pills', async t => {
  const page = await openPage(t);
  const { card, post } = await uploadImages(page, ['print.png']);
  const add = async (target, tags) => {
    const response = await page.request.post('/api/v1/' + target + '/tags', { data: { add: tags } });
    assert.ok(response.ok());
  };
  await add('items/' + post.id, ['shared']);
  await add('attachments/' + post.attachments[0].id, ['shared', 'poster', 'studio', 'rough mix']);
  await card.getByRole('button', { name: 'Show all 3 tags for print.png' }).click();
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const remove = scope => drawer.getByRole('button', { name: 'Remove tag shared from ' + scope });
  await drawer.getByText('rough mix', { exact: true }).waitFor();
  assert.equal(await drawer.getByText('shared', { exact: true }).count(), 1);
  await remove('post').click();
  await remove('post').waitFor({ state: 'detached' });
  assert.ok(await remove('this file').isVisible());
  await add('items/' + post.id, ['shared']);
  await remove('post').waitFor();
  await remove('this file').click();
  await remove('this file').waitFor({ state: 'detached' });
  assert.ok(await remove('post').isVisible());
});

test('out-of-order item reads keep the stream in channel order', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const { promise, resolve } = Promise.withResolvers();
  await page.route('**/api/v1/items/*', route => resolve(route), { times: 1 });
  const first = await save(page, 'First in burst');
  const delayed = await promise;
  const second = await save(page, 'Second in burst');
  await page.locator(`[data-item-id="${second.id}"]`).waitFor();
  await delayed.continue();
  await page.locator(`[data-item-id="${first.id}"]`).waitFor();
  const order = await page.locator('main article').evaluateAll(cards => cards.map(card => card.dataset.itemId));
  assert.ok(order.indexOf(first.id) < order.indexOf(second.id));
});

test('opening a nested reply count switches the drawer, draft and outgoing thread', async t => {
  const page = await openPage(t);
  const startThread = async parent => {
    const res = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: parent.id } });
    assert.equal(res.status(), 201);
    return (await res.json()).id;
  };
  const root = await save(page, 'Production notes');
  const outer = await startThread(root);
  const revision = await save(page, 'Revision one', { thread_id: outer });
  const inner = await startThread(revision);
  const nested = await save(page, 'Second pass is clean', { thread_id: inner });
  const rootCount = page.locator('main article[data-item-id="' + root.id + '"]').getByText('1 reply');
  await rootCount.click();
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  const composer = drawer.locator('textarea');
  await composer.fill('Unsent outer draft');
  await drawer.locator('article[data-item-id="' + revision.id + '"]').getByText('1 reply').click();
  await drawer.getByText(nested.body, { exact: true }).waitFor();
  assert.equal(await drawer.getAttribute('data-drawer-thread'), inner);
  assert.equal(await composer.inputValue(), '');
  await composer.fill('Follow up in the child');
  const posted = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await composer.press('Enter');
  assert.equal((await (await posted).json()).thread_id, inner);
  await drawer.getByText('Follow up in the child', { exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'detached' });
  await rootCount.click();
  assert.equal(await composer.inputValue(), 'Unsent outer draft');
});

test('a live reply arriving before its POST response renders once', async t => {
  const page = await openPage(t);
  const post = await save(page, 'Slow response parent');
  const parent = page.locator(`main article[data-item-id="${post.id}"]`);
  await cardAction(page, parent, 'Reply');
  const thread = page.locator('[data-wzyrm-part="thread-drawer"]');
  const reply = thread.getByText('Early reply', { exact: true });
  await page.route(generalItems, async route => {
    const response = await route.fetch();
    await reply.waitFor();
    await route.fulfill({ response });
  }, { times: 1 });
  await thread.locator('textarea').fill('Early reply');
  const posted = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await thread.locator('textarea').press('Enter');
  await (await posted).finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await reply.count(), 1);
  assert.equal(await thread.getByText('Replying...').count(), 0);
});

test('a deleted reply stays gone when the initial thread page arrives late', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const parent = await save(page, 'Delayed thread parent');
  const response = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: parent.id } });
  const thread_id = (await response.json()).id;
  const removed = await save(page, 'Reply removed during load', { thread_id });
  const kept = await save(page, 'Reply still here', { thread_id });
  const card = page.locator(`main article[data-item-id="${parent.id}"]`);
  await card.getByText('2 replies').waitFor();
  const held = Promise.withResolvers();
  await page.route(url => url.searchParams.has('replies_only'), r => held.resolve(r), { times: 1 });
  await cardAction(page, card, 'Reply');
  const route = await held.promise;
  const snapshot = await route.fetch();
  assert.equal((await page.request.delete('/api/v1/items/' + removed.id)).status(), 200);
  await card.getByText('1 reply').waitFor();
  await route.fulfill({ response: snapshot });
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  await drawer.getByText(kept.body, { exact: true }).waitFor();
  assert.equal(await drawer.getByText(removed.body, { exact: true }).count(), 0);
});

test('the first remote reply and its deletion update the open thread and parent count', async t => {
  const page = await openPage(t);
  const post = await save(page, 'Remote parent');
  const parent = page.locator(`main article[data-item-id="${post.id}"]`);
  await cardAction(page, parent, 'Reply');
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  await drawer.getByText(/No replies yet/).waitFor();
  const response = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: post.id } });
  assert.equal(response.status(), 201);
  const reply = await save(page, 'Remote reply', { thread_id: (await response.json()).id });
  const row = drawer.getByText(reply.body, { exact: true });
  await row.waitFor();
  await parent.getByText('1 reply').waitFor();
  assert.equal((await page.request.delete('/api/v1/items/' + reply.id)).status(), 200);
  await row.waitFor({ state: 'detached' });
  await parent.getByText('1 reply').waitFor({ state: 'detached' });
});

async function find(page, query) {
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const input = page.getByRole('combobox', { name: 'Quick Find' });
  const loaded = page.waitForResponse(r => r.url().includes('/api/v1/search?'));
  await input.fill(query);
  await loaded;
  await page.locator('#qf-results[aria-busy="false"]').waitFor();
  return input;
}

test('Quick Find retries the same first page and its menu owns plain Home and End', async t => {
  const page = await openPage(t);
  await save(page, 'porcelainstudy');
  await page.route('**/api/v1/search?*', r => r.fulfill({ status: 503 }), { times: 1 });
  await page.keyboard.press('Control+k');
  const input = page.getByRole('combobox', { name: 'Quick Find' });
  await input.fill('in:#general porcelainstudy');
  await page.getByRole('button', { name: 'Retry', exact: true }).waitFor();
  const query = await input.inputValue();
  await input.press('Enter');
  await page.getByRole('option').filter({ hasText: 'porcelainstudy' }).first().waitFor();
  assert.equal(await input.inputValue(), query);
  await input.press('Meta+j');
  const actions = page.locator('[data-action][role=menuitem]');
  await actions.first().waitFor();
  await input.press('End');
  assert.equal(await input.getAttribute('aria-activedescendant'), await actions.last().getAttribute('id'));
  await input.press('Home');
  assert.equal(await input.getAttribute('aria-activedescendant'), 'qf-action-0');
  await input.press('Escape');
  await input.press('Home');
  assert.equal(await input.evaluate(el => el.selectionStart), 0);
});

test('Quick Find keeps Pin view typing out of a delayed reply jump', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const parent = await save(page, 'A conversation about invoices');
  const response = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: parent.id } });
  const thread_id = (await response.json()).id;
  const reply = await save(page, 'invoicejumpcheck', { thread_id });
  const input = await find(page, reply.body);
  const held = Promise.withResolvers();
  await page.route(url => url.pathname.endsWith('/threads') && url.searchParams.has('archived'), r => held.resolve(r), { times: 1 });
  await input.press('Enter');
  const route = await held.promise;
  const snapshot = await route.fetch();
  await page.getByRole('button', { name: 'Pin view', exact: true }).click();
  const name = page.getByLabel('View name', { exact: true });
  await name.fill('Invoices');
  await route.fulfill({ response: snapshot });
  await page.locator('form.pin button[type=submit]:enabled').waitFor();
  await page.keyboard.type(' for review', { delay: 20 });
  assert.equal(await name.inputValue(), 'Invoices for review');
  assert.equal(await name.evaluate(el => el === document.activeElement), true);
  await page.keyboard.press('Enter');
  await page.getByText('Saved view "Invoices for review"', { exact: true }).waitFor();
  assert.equal(await page.locator('[data-drawer-thread]').count(), 0);
});

test('Quick Find opens direct and nested replies with their parent and keeps channel saves separate', async t => {
  const page = await openPage(t);
  let parent = await save(page, 'Review the recordings');
  for (const query of ['outermicrophone', 'innerrecording']) {
    const res = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: parent.id } });
    const thread_id = (await res.json()).id;
    const reply = await save(page, query, { thread_id });
    const input = await find(page, query);
    await input.press('Enter');
    const drawer = page.locator('[data-drawer-thread="' + thread_id + '"]');
    await drawer.locator('article[data-item-id="' + reply.id + '"]').waitFor();
    assert.equal(await drawer.getAttribute('data-drawer-parent'), parent.id);
    assert.ok(!page.url().includes('/thread/'));
    await page.keyboard.press('Escape');
    await drawer.waitFor({ state: 'detached' });
    parent = reply;
  }
  const main = page.locator('main textarea').first();
  await main.fill('This belongs in the main channel');
  const posted = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await main.press('Enter');
  assert.ok(!(await (await posted).json()).thread_id);
});

test('Quick Find stops offering edited and deleted hits while the query stays open', async t => {
  const page = await openPage(t);
  const post = await save(page, 'canaryfind original');
  const input = await find(page, 'canaryfind');
  const results = page.locator('#qf-results');
  await results.getByRole('option', { name: post.body }).waitFor();
  const path = '/api/v1/items/' + post.id;
  assert.equal((await page.request.patch(path, { data: { body: 'canaryfind updated' } })).status(), 200);
  await results.getByRole('option', { name: 'canaryfind updated' }).waitFor();
  assert.equal((await page.request.delete(path)).status(), 200);
  await results.getByText(/No matches/).waitFor();
  assert.equal(await results.getByRole('option').count(), 0);
  assert.equal(await input.inputValue(), 'canaryfind');
});

test('hovering a recent Quick Find note preserves its position but not stale text or deleted items', async t => {
  const page = await openPage(t);
  const note = await save(page, 'Stationary pointer original');
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const results = page.locator('#qf-results');
  const row = results.locator(`[data-item-id="${note.id}"]`).first();
  await row.hover();
  const top = (await row.boundingBox()).y;
  await save(page, 'Later arrival under the pointer');
  const path = '/api/v1/items/' + note.id;
  await page.request.patch(path, { data: { body: 'Stationary pointer updated' } });
  await results.getByRole('option', { name: 'Stationary pointer updated' }).waitFor();
  assert.equal((await row.boundingBox()).y, top);
  await page.request.delete(path);
  await row.waitFor({ state: 'detached' });
});

test('a hovered Quick Find list result switches to its surviving file when the first is deleted', async t => {
  const page = await openPage(t);
  const form = new FormData();
  form.append('body', 'pointerfilecheck');
  for (const name of ['first-hit.txt', 'next-hit.txt']) form.append('files', new Blob([name]), name);
  const post = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).json();
  const [first, next] = post.attachments;
  await find(page, post.body);
  const active = page.locator('#qf-results [aria-selected="true"]');
  await active.hover();
  assert.equal(await active.getAttribute('data-attachment-id'), first.id);
  await page.request.delete('/api/v1/attachments/' + first.id);
  await page.locator(`#qf-results [aria-selected="true"][data-attachment-id="${next.id}"]`).waitFor();
});

test('a deleted channel vanishes from Quick Find even while pointed at', async t => {
  const page = await openPage(t);
  const name = 'pointerchannelcheck';
  const created = await page.request.post('/api/v1/channels', { data: { name } });
  const channel = await created.json();
  await find(page, name);
  const hit = page.locator('#qf-results').getByRole('option', { name });
  await hit.hover();
  await page.request.delete('/api/v1/channels/' + channel.id);
  await hit.waitFor({ state: 'detached' });
});

test('a deleted filmstrip selection cannot remain the active Quick Find file', async t => {
  const page = await openPage(t);
  const form = new FormData();
  form.append('body', 'filmstripcheck');
  for (const name of ['retained.txt', 'removed.txt']) form.append('files', new Blob([name], { type: 'text/plain' }), name);
  const post = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).json();
  await find(page, 'filmstripcheck');
  const [first, second] = post.attachments;
  await page.getByRole('group', { name: 'Attachments' }).getByRole('button', { name: 'Select retained.txt' }).press('Alt+ArrowRight');
  const selected = id => page.locator(`#qf-results [aria-selected="true"][data-attachment-id="${id}"]`);
  await selected(second.id).waitFor();
  assert.equal((await page.request.delete('/api/v1/attachments/' + second.id)).status(), 200);
  await selected(first.id).waitFor();
});

test('Saved around this time tracks edits and cannot jump to a deleted anchor', async t => {
  const page = await openPage(t);
  const anchor = await save(page, 'aroundpivot');
  const other = await save(page, 'Nearby note');
  const input = await find(page, 'aroundpivot');
  await input.press('ControlOrMeta+j');
  await page.getByRole('menuitem', { name: 'Saved around this time' }).click();
  const drawer = page.locator('[data-wzyrm-part="around-time"]');
  await drawer.locator(`[data-around-id="${other.id}"]`).waitFor();
  const updated = await page.request.patch('/api/v1/items/' + other.id, { data: { body: 'Updated nearby' } });
  assert.equal(updated.status(), 200);
  await drawer.getByText('Updated nearby').waitFor();
  assert.equal((await page.request.delete('/api/v1/items/' + anchor.id)).status(), 200);
  await drawer.getByText(/no longer available/).waitFor();
  assert.equal(await drawer.locator('[data-anchor="true"]').count(), 0);
  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'detached' });
  assert.equal(await input.inputValue(), 'aroundpivot');
});

async function openForArrivals(t, context) {
  const page = await openPage(t, context);
  // Replayed events during socket startup intentionally skip arrival notifications.
  const ready = await save(page, 'Waiting for the shelf');
  await page.locator(`main article[data-item-id="${ready.id}"]`).waitFor();
  return page;
}

test('restoring a remote post syncs to both windows without announcing a new transfer', async t => {
  const first = await openPage(t);
  const post = await save(first, 'Recovered recording', { source_device: 'Studio laptop' });
  const path = '/api/v1/items/' + post.id;
  assert.ok((await first.request.delete(path)).ok());
  await first.close();
  const owner = await openForArrivals(t);
  const peer = await openForArrivals(t);
  assert.ok((await owner.request.post(path + '/restore')).ok());
  for (const page of [owner, peer]) {
    await page.locator('main article[data-item-id="' + post.id + '"]').waitFor();
    assert.equal(await page.locator('[data-wzyrm-part="incoming"]').count(), 0);
  }
  await save(owner, 'New recording', { source_device: 'Studio laptop' });
  await peer.locator('[data-wzyrm-part="incoming"]').getByText(/New recording/).waitFor();
});

test('arrivals keep the composer and expanded or collapsed Shelf usable at both widths', async t => {
  const page = await openForArrivals(t);
  const part = name => page.locator(`[data-wzyrm-part="${name}"]`);
  const arrival = part('incoming');
  await save(page, 'Transfer for the Shelf', { source_device: 'Phone' });
  await arrival.getByRole('button', { name: 'Add to Shelf' }).click();
  await part('shelf').waitFor();
  for (const width of [1280, 375]) {
    await page.setViewportSize({ width, height: 780 });
    for (const name of ['Collapse shelf', 'Expand shelf']) {
      const button = part('shelf').getByRole('button', { name });
      await button.waitFor();
      await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
      const [toast, shelf, composer] = await Promise.all([arrival, part('shelf'), part('composer')].map(node => node.boundingBox()));
      assert.ok(toast.y + toast.height <= Math.min(shelf.y, composer.y), `${name} is covered at width ${width}`);
      await button.click();
    }
  }
});

test('remote channel deletion clears the open inspector, Shelf, search and destination', async t => {
  const page = await openPage(t);
  const channel = '/api/v1/channels/travel';
  const created = await page.request.post('/api/v1/channels', { data: { name: 'Travel', slug: 'travel' } });
  assert.equal(created.status(), 201);
  await page.locator('[data-channel-drop-slug="travel"]').click();
  const result = await page.request.post(channel + '/items', { data: { body: 'travelcanary', source_device: 'Phone' } });
  assert.equal(result.status(), 201);
  const post = await result.json();
  const part = name => page.locator(`[data-wzyrm-part="${name}"]`);
  const arrival = part('incoming');
  await arrival.getByRole('button', { name: 'Add to Shelf' }).click();
  await part('shelf').waitFor();
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  await cardAction(page, card, 'Inspect');
  await part('inspector-drawer').waitFor();
  await find(page, post.body);
  await page.locator('#qf-results').getByRole('option', { name: post.body }).waitFor();
  assert.equal((await page.request.delete(channel)).status(), 200);
  await page.locator('[data-channel-drop-slug="travel"]').waitFor({ state: 'detached' });
  await page.locator('#qf-results').getByText(/No matches/).waitFor();
  await page.keyboard.press('Escape');
  await page.waitForURL('**/#channel/general');
  for (const row of [card, arrival, part('shelf'), part('inspector-drawer')]) await row.waitFor({ state: 'detached' });
  await page.locator('main textarea').fill('Back to general');
  await page.locator('main textarea').press('Enter');
  await page.locator('main article').getByText('Back to general', { exact: true }).waitFor();
});

test('a first reply overtaking its parent read appears once and deleting the thread resets the parent', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const held = Promise.withResolvers();
  await page.route('**/api/v1/items/*', route => held.resolve(route), { times: 1 });
  const post = await save(page, 'Delete replies parent');
  const pending = await held.promise;
  const snapshot = await pending.fetch();
  const created = await page.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: post.id } });
  const thread = await created.json();
  const arrival = page.waitForRequest(r => r.url().includes('/api/v1/items/') && !r.url().endsWith(post.id));
  const reply = await save(page, 'Remove all replies', { thread_id: thread.id });
  await arrival;
  await pending.fulfill({ response: snapshot });
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  await card.getByText('1 reply').waitFor();
  await cardAction(page, card, 'Reply');
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  await drawer.getByText(reply.body, { exact: true }).waitFor();
  assert.equal((await page.request.delete('/api/v1/threads/' + thread.id)).status(), 200);
  await drawer.waitFor({ state: 'detached' });
  await card.getByText('1 reply').waitFor({ state: 'detached' });
  await cardAction(page, card, 'Reply');
  await drawer.getByText(/No replies yet/).waitFor();
});

test('Quick Find closes the action menu if its selected file vanishes', async t => {
  const page = await openPage(t);
  const form = new FormData();
  form.append('body', 'targetlost');
  form.append('files', new Blob(['document']), 'lost.txt');
  const post = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).json();
  const input = await find(page, post.body);
  await input.press('ControlOrMeta+j');
  const menu = page.getByRole('menu', { name: 'Item actions' });
  await menu.getByText('Share 24h Link to File').waitFor();
  await input.press('End');
  assert.equal((await page.request.delete('/api/v1/attachments/' + post.attachments[0].id)).status(), 200);
  await page.locator('#qf-results [aria-selected="true"][data-attachment-id]').waitFor({ state: 'detached' });
  if (await menu.isVisible()) await input.press('Enter');
  await menu.waitFor({ state: 'detached' });
  assert.equal(await page.getByRole('dialog').count(), 1);
  await input.press('ControlOrMeta+j');
  await menu.getByText('Share 24h Link to Item').waitFor();
});

test('category creation, collapse, rename and deletion sync across open sidebars', async t => {
  const page = await openPage(t);
  const other = await openPage(t);
  const category = win => win.getByRole('button', { name: 'Boardwalk', exact: true });
  const notes = page.locator('[data-channel-drop-slug="notes"]');
  await other.getByRole('button', { name: 'New category', exact: true }).click();
  const input = other.getByPlaceholder(/Category name/);
  await input.fill('Boardwalk');
  await input.press('Enter');
  await category(other).waitFor();
  await category(page).waitFor();
  const categories = await (await page.request.get('/api/v1/categories')).json();
  const { id } = categories.find(c => c.name === 'Boardwalk');
  const url = '/api/v1/categories/' + id;
  assert.equal((await other.request.patch('/api/v1/channels/notes', { data: { category_id: id } })).status(), 200);
  await category(other).locator('..').locator('[data-channel-drop-slug="notes"]').waitFor();
  await category(other).click();
  await notes.waitFor({ state: 'hidden' });
  assert.equal((await other.request.patch(url, { data: { name: 'Marina' } })).status(), 200);
  const renamed = page.getByRole('button', { name: 'Marina', exact: true });
  await renamed.waitFor();
  assert.equal((await other.request.delete(url)).status(), 200);
  await renamed.waitFor({ state: 'detached' });
  await notes.waitFor();
});

test('sidebar channel drags and Alt arrows persist across devices and roll back failed moves', async t => {
  const page = await openPage(t);
  const other = await openPage(t);
  const group = await (await page.request.post('/api/v1/categories', { data: { name: 'Reorder studio' } })).json();
  t.after(async () => {
    for (const name of ['reorder-a', 'reorder-b']) await fetch(baseURL + '/api/v1/channels/' + name, { method: 'DELETE' });
    await fetch(baseURL + '/api/v1/categories/' + group.id, { method: 'DELETE' });
  });
  for (const name of ['reorder-a', 'reorder-b']) {
    assert.equal((await page.request.post('/api/v1/channels', { data: { name } })).status(), 201);
  }
  const row = (win, name) => win.locator(`[data-channel-drop-slug="${name}"]`);
  const category = win => win.getByRole('button', { name: 'Reorder studio', exact: true });
  const grouped = win => category(win).locator('..').locator('[data-channel-drop-slug]');
  const a = row(page, 'reorder-a'), b = row(page, 'reorder-b');
  await b.waitFor();
  assert.equal(await row(page, '_').getAttribute('draggable'), 'false');
  await category(page).scrollIntoViewIfNeeded();
  await a.dragTo(category(page));
  await grouped(other).getByText('reorder-a', { exact: true }).waitFor();
  await b.dragTo(a, { targetPosition: { x: 36, y: 3 } });
  await grouped(other).first().getByText('reorder-b', { exact: true }).waitFor();
  await a.press('Alt+ArrowUp');
  await grouped(other).first().getByText('reorder-a', { exact: true }).waitFor();
  assert.ok(await a.evaluate(el => el === document.activeElement));
  await a.press('Alt+ArrowUp');
  await grouped(other).getByText('reorder-a', { exact: true }).waitFor({ state: 'detached' });
  assert.ok(await a.evaluate(el => el === document.activeElement));
  await page.reload();
  await grouped(page).getByText('reorder-b', { exact: true }).waitFor();
  let fail;
  await page.route('**/api/v1/channels/reorder', route => {
    fail = () => route.fulfill({ status: 409, json: { error: 'target moved' } });
  }, { times: 2 });
  for (const input of ['mouse', 'keyboard']) {
    const request = page.waitForRequest('**/api/v1/channels/reorder');
    await category(page).scrollIntoViewIfNeeded();
    if (input === 'mouse') await a.dragTo(category(page));
    else await a.press('Alt+ArrowDown');
    await request;
    await grouped(page).getByText('reorder-a', { exact: true }).waitFor();
    await fail();
    await page.getByText(/Could not save the channel order/).waitFor();
    await grouped(page).getByText('reorder-a', { exact: true }).waitFor({ state: 'detached' });
    await a.waitFor();
  }
  assert.ok(await a.evaluate(el => el === document.activeElement));
});

test('a library relocation during a chunk shows the handoff and retains the staged file', async t => {
  const page = await openPage(t);
  await page.route('**/api/v1/uploads/*', route => route.fulfill({
    status: 409, json: { error: 'library_relocated', relocated_to: baseURL + '/new-library' }
  }), { times: 1 });
  const composer = page.locator('main textarea');
  await composer.fill('Move with my file');
  await page.locator('main input[type=file]').setInputFiles({
    name: 'recording.bin', mimeType: 'application/octet-stream', buffer: Buffer.alloc(8 * 1024 * 1024)
  });
  await composer.press('Enter');
  await page.locator('[data-relocation-banner]').getByText(baseURL + '/new-library').waitFor();
  assert.equal(await composer.inputValue(), 'Move with my file');
  await page.getByRole('button', { name: 'Remove recording.bin' }).waitFor();
  await page.locator('[data-outbox-trigger]').getByText('1 needs attention').waitFor();
  await page.locator('[data-outbox-trigger]').click();
  await page.locator('[data-outbox-popover]').getByText('recording.bin').waitFor();
});

test('a new window prunes Shelf saves deleted while the app was closed', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const page = await openForArrivals(t, context);
  const note = await save(page, 'Removed while away', { source_device: 'Phone' });
  const incoming = page.locator('[data-wzyrm-part="incoming"]');
  await incoming.getByRole('button', { name: 'Add to Shelf' }).click();
  const shelf = '[data-wzyrm-part="shelf"]';
  await page.locator(shelf).waitFor();
  const key = await page.evaluate(() => 'wzyrm_shelf:' + localStorage.wzyrm_library_id);
  await page.close();
  assert.equal((await context.request.delete('/api/v1/items/' + note.id)).status(), 200);
  const next = await openPage(t, context);
  await next.waitForFunction(key => !JSON.parse(localStorage.getItem(key)).entries.length, key);
  assert.equal(await next.locator(shelf).count(), 0);
});

test('switching libraries retires the previous inspector and ignores late status responses', { timeout: 15000 }, async t => {
  const page = await openPage(t);
  const post = await save(page, 'From the previous library');
  const card = page.locator(`main article[data-item-id="${post.id}"]`);
  await cardAction(page, card, 'Inspect');
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  await drawer.waitFor();
  const composer = page.locator('main textarea');
  await page.route(generalItems, route => route.fulfill({
    status: 409, json: { error: 'library_relocated', relocated_to: baseURL }
  }), { times: 1 });
  const delayed = Promise.withResolvers();
  await page.route('/api/v1/status?refresh=1', route => delayed.resolve(route), { times: 1 });
  await composer.fill('Check connection');
  await composer.press('Enter');
  await page.locator('[data-relocation-switch-btn]').waitFor();
  const previous = await delayed.promise;
  const previousStatus = await previous.fetch();
  const boot = await (await page.request.get('/api/v1/bootstrap')).json();
  const status = await (await page.request.get('/api/v1/status')).json();
  boot.server_info.library_id = status.hub.library_id = 'second-library';
  const destination = boot.channels.find(channel => channel.slug === 'general');
  destination.slug = destination.name = 'kpop';
  boot.status = status;
  await page.route('/api/v1/bootstrap', route => route.fulfill({ json: boot }));
  await page.route('**/api/v1/status*', route => route.fulfill({ json: status }));
  await page.route(url => generalItems.test(url.pathname), route => route.fulfill({ json: [] }));
  await page.locator('[data-relocation-switch-btn]').click();
  await page.getByText(/1 unsent item/).waitFor();
  await page.locator('[data-relocation-confirm-switch]').click();
  await page.waitForFunction(() => localStorage.wzyrm_library_id === 'second-library');
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  await page.waitForURL('**/#channel/kpop');
  assert.equal(await composer.inputValue(), '');
  await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  await card.waitFor({ state: 'detached' });
  await drawer.waitFor({ state: 'detached' });
  const oldResponse = page.waitForResponse(response => response.request() === previous.request());
  await previous.fulfill({ response: previousStatus });
  await (await oldResponse).finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  assert.equal(await page.evaluate(() => localStorage.wzyrm_library_id), 'second-library');
});

test('Shelf destination search cannot implicitly submit the other channel form', async t => {
  const page = await openForArrivals(t);
  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  const arrival = page.locator('[data-wzyrm-part="incoming"]');
  await save(page, 'Reference to send', { source_device: 'Office Phone' });
  await arrival.getByRole('button', { name: 'Add to Shelf' }).click();
  await shelf.getByRole('button', { name: /Save as Reference/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Save as Reference' });
  const search = dialog.getByRole('searchbox');
  const posts = [];
  page.on('request', req => {
    if (req.method() === 'POST' && /\/channels\/[^/]+\/items$/.test(req.url())) posts.push(req.url());
  });
  for (const query of ['notes', 'unmatched-destination', 'notes']) {
    await search.fill(query);
    await search.press('Shift+Enter');
    assert.equal(await search.evaluate(input => input.form), null);
    assert.ok(await dialog.isVisible());
  }
  const posted = page.waitForResponse(r => posts.includes(r.url()) && r.request().method() === 'POST');
  await search.press('Enter');
  const result = await (await posted).json();
  assert.equal(result.channel_slug, 'notes');
  assert.equal(posts.length, 1);
});

test('browser Shelf drag reorders the saved references even after pointer cancellation', async t => {
  const page = await openForArrivals(t);
  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  const arrival = page.locator('[data-wzyrm-part="incoming"]');
  const entries = [];
  for (const name of ['First drag', 'Second drag', 'Third drag']) {
    const post = await save(page, name, { source_device: 'Office Phone' });
    entries.push(post.id);
    await arrival.getByText(new RegExp(name)).waitFor();
    await arrival.getByRole('button', { name: 'Add to Shelf' }).click();
    await shelf.locator(`[data-key="item:${post.id}"]`).waitFor();
    await arrival.getByRole('button', { name: 'Dismiss arrival' }).click();
    await arrival.waitFor({ state: 'detached' });
  }
  const tiles = shelf.locator('button.tile');
  await tiles.first().dragTo(tiles.last());
  await page.waitForFunction(id =>
    document.querySelector('[data-wzyrm-part="shelf"] [data-key]')?.dataset.key === 'item:' + id, entries[1]);
  await shelf.getByRole('button', { name: 'Save as Reference' }).click();
  const form = page.getByRole('dialog', { name: 'Save as Reference' });
  const channelId = await form.getByLabel('Destination channel').inputValue();
  const posted = page.waitForResponse(r => r.url().endsWith('/api/v1/channels/' + channelId + '/items') && r.request().method() === 'POST');
  await form.getByRole('button', { name: 'Save', exact: true }).click();
  const result = await (await posted).json();
  assert.equal(result.channel_id, channelId);
  assert.deepEqual(result.metadata.shelf_entries.map(e => e.item_id), [entries[1], entries[2], entries[0]]);
});

async function scrollState(viewport) {
  return viewport.evaluate(async el => {
    await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
    const cards = el.querySelectorAll('article[data-item-id]');
    const last = cards[cards.length - 1];
    return {
      top: el.scrollTop, height: el.scrollHeight, gap: el.scrollHeight - el.clientHeight - el.scrollTop,
      lastVisible: last && last.getBoundingClientRect().bottom <= el.getBoundingClientRect().bottom + 1
    };
  });
}

async function assertLatest(viewport, body) {
  await viewport.locator('article').last().getByText(body, { exact: true }).waitFor();
  const state = await scrollState(viewport);
  assert.ok(state.top > 0 && state.gap <= 2 && state.lastVisible, JSON.stringify(state));
  return state;
}

test('streams follow delayed media and live drops until the reader scrolls away or jumps', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const channel = await context.request.post('/api/v1/channels', { data: { name: 'History', slug: 'history' } });
  assert.equal(channel.status(), 201);
  const path = '/api/v1/channels/history/items';
  const post = (body, pinned = false) => context.request.post(path, { data: { body, pinned } });
  for (let i = 1; i <= 30; i++) {
    await save(context, 'Stream post ' + i, { source_device: 'Other computer' });
    await post('Note ' + i, i === 1);
  }
  const png = await (await context.request.get('/icon-512.png')).body();
  const image = await context.request.post(path, {
    multipart: { body: 'Delayed image', files: { name: 'late.png', mimeType: 'image/png', buffer: png } }
  });
  const attachment = (await image.json()).attachments[0];
  const page = await openPage(t, context);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await assertLatest(feed, 'Stream post 30');

  const gate = Promise.withResolvers();
  await page.route('**/attachments/' + attachment.id + '/*', async route => {
    await gate.promise;
    await route.continue();
  });
  await page.locator('[data-channel-drop-slug="history"]').click();
  const before = await assertLatest(feed, 'Delayed image');
  gate.resolve();
  await feed.locator('img[alt="late.png"]').evaluate(img => img.decode());
  assert.equal((await assertLatest(feed, 'Delayed image')).height, before.height);

  await post('Live at bottom');
  await assertLatest(feed, 'Live at bottom');
  await feed.evaluate(el => el.scrollTop = 240);
  await post('Live while reading');
  await feed.getByText('Live while reading').waitFor();
  const arrivals = page.getByRole('button', { name: '1 new item', exact: true });
  await arrivals.waitFor();
  assert.equal((await scrollState(feed)).top, 240);
  const composer = page.locator('main textarea');
  await composer.fill('My new note');
  await composer.press('Enter');
  await assertLatest(feed, 'My new note');
  await arrivals.waitFor({ state: 'hidden' });

  const pinned = page.getByRole('button', { name: 'Pinned items', exact: true });
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await pinned.click();
  await drawer.locator('article').click({ button: 'right' });
  const menu = page.locator('[data-wzyrm-context-menu][role="menu"]');
  await menu.waitFor();
  await page.keyboard.press('Escape');
  await menu.waitFor({ state: 'hidden' });
  assert.ok(await drawer.isVisible());
  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'hidden' });
  await pinned.click();
  await page.getByTitle('Jump to item in channel').click();
  await feed.locator('.item-jump-highlight').getByText('Note 1', { exact: true }).waitFor();
  await post('After jump');
  await feed.getByText('After jump').waitFor();
  assert.equal((await scrollState(feed)).top, 0);
  await page.getByRole('button', { name: 'Close pinned drawer' }).click();

  await feed.evaluate(el => el.scrollTop = el.scrollHeight);
  const switcher = page.getByRole('group', { name: 'View mode' });
  await switcher.getByRole('button', { name: 'Grid' }).click();
  assert.equal((await scrollState(feed)).top, 0);
  await switcher.getByRole('button', { name: 'Stream' }).click();
  await assertLatest(feed, 'After jump');
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'From devices' }).click();
  await feed.locator('[data-wzyrm-part="recent"]').waitFor();
  assert.equal((await scrollState(feed)).top, 0);
});

test('a saved search opens at its newest match even when it ranks lower', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  for (let i = 0; i < 16; i++) await save(context, 'logentry');
  const latest = 'A longer note with logentry mentioned just once';
  await save(context, latest);
  const view = await context.request.post('/api/v1/views', { data: { name: 'My log', query: 'logentry' } });
  assert.equal(view.status(), 201);
  const page = await openPage(t, context);
  await page.getByRole('button', { name: 'My log', exact: true }).click();
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await assertLatest(feed, latest);
  assert.equal(await feed.locator('article').count(), 17);
});

test('cached jumps and prepended history respect a reader who has moved on', { timeout: 15000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const older = await save(context, 'Outside the page');
  for (let i = 1; i <= 100; i++) await save(context, i === 20 ? 'jumpmarker' : 'Page row ' + i);
  const page = await openPage(t, context);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await assertLatest(feed, 'Page row 100');
  assert.equal(await feed.locator('article').count(), 100);
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');

  const held = Promise.withResolvers();
  await page.route(url => generalItems.test(url.pathname) && url.search.length > 0, route => held.resolve(route), { times: 1 });
  await (await find(page, 'jumpmarker')).press('Enter');
  const request = await held.promise;
  const target = feed.locator('.item-jump-highlight').getByText('jumpmarker');
  await target.waitFor();
  await scrollState(feed);
  const error = await target.evaluate(el => {
    const row = el.closest('article').getBoundingClientRect();
    const view = el.closest('[data-wzyrm-part="feed"]').getBoundingClientRect();
    return (row.top + row.bottom - view.top - view.bottom) / 2;
  });
  assert.ok(Math.abs(error) <= 2);
  await feed.evaluate(el => el.scrollTop = 0);
  await scrollState(feed);
  const first = feed.getByText('Page row 1', { exact: true });
  const top = (await first.boundingBox()).y;
  await save(page, 'Fresh while reading');
  const live = page.waitForResponse(response => response.request() === request.request());
  await request.continue();
  await (await live).finished();
  await feed.getByText('Fresh while reading').waitFor();
  await feed.getByText('Outside the page', { exact: true }).waitFor();
  const before = await scrollState(feed);
  assert.ok(before.top > 0);
  assert.ok(Math.abs((await first.boundingBox()).y - top) <= 1);

  await page.request.patch('/api/v1/items/' + older.id, { data: { body: 'Earlier history' } });
  await feed.getByText('Earlier history').waitFor();
  const after = await scrollState(feed);
  assert.ok(Math.abs(after.top - before.top - (after.height - before.height)) <= 1);
});

test('a long thread opens at its latest reply and follows sends but respects reading history', { timeout: 15000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const parent = await save(context, 'Long thread');
  const thread = await context.request.post('/api/v1/channels/general/threads', { data: { parent_item_id: parent.id } });
  const thread_id = (await thread.json()).id;
  for (let i = 1; i <= 30; i++) await save(context, 'Long reply ' + i, { thread_id });
  const page = await openPage(t, context);
  const card = page.locator('main article[data-item-id="' + parent.id + '"]');
  await cardAction(page, card, 'Reply');
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  const replies = drawer.locator('.overflow-y-auto');
  await assertLatest(replies, 'Long reply 30');
  await replies.evaluate(el => el.scrollTop = 175);
  await save(page, 'Remote follow-up', { thread_id });
  await drawer.getByText('Remote follow-up').waitFor();
  assert.equal((await scrollState(replies)).top, 175);
  await drawer.locator('textarea').fill('My follow-up');
  await drawer.locator('textarea').press('Enter');
  await assertLatest(replies, 'My follow-up');

  await drawer.getByRole('button', { name: 'Close thread' }).click();
  const held = Promise.withResolvers();
  await page.route(url => generalItems.test(url.pathname) && url.searchParams.get('thread_id') === thread_id,
    route => held.resolve(route), { times: 1 });
  await cardAction(page, card, 'Reply');
  const request = await held.promise;
  const snapshot = await request.fetch();
  await drawer.locator('textarea').fill('Sent while loading');
  await drawer.locator('textarea').press('Enter');
  await drawer.getByText('Sent while loading').waitFor();
  await request.fulfill({ response: snapshot });
  await drawer.getByText('My follow-up').waitFor();
  await assertLatest(replies, 'Sent while loading');
  assert.equal(await drawer.getByText('Sent while loading').count(), 1);
});

test('Lightbox drags both cuts, previews the clip and restores the saved millisecond bounds', { timeout: 30000 }, async t => {
  const page = await openPage(t);
  if (!await page.evaluate(() => document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E"'))) {
    return t.skip('This browser cannot play H.264');
  }
  const path = join(home, 'timeline.mp4');
  try {
    execFileSync('ffprobe', ['-version'], { timeout: 3000 });
    execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'testsrc2=s=320x180:r=30:d=6',
      '-c:v', 'libx264', '-preset', 'ultrafast', '-g', '30', path], { timeout: 10000 });
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg and ffprobe');
    throw err;
  }
  const upload = await page.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'timeline.mp4', mimeType: 'video/mp4', buffer: await readFile(path) } }
  });
  assert.equal(upload.status(), 201);
  const source = (await upload.json()).attachments[0];
  assert.ok(await page.locator(`video[data-preview-id="${source.id}"]`).evaluate(el => el.playsInline));
  await page.getByRole('button', { name: 'Preview timeline.mp4' }).click();
  const dialog = page.getByRole('dialog', { name: 'timeline.mp4' });
  const video = dialog.locator('video');
  const playhead = () => video.evaluate(el => Math.round(el.currentTime * 1000));
  const trim = dialog.getByRole('button', { name: 'Trim' });
  const timeline = dialog.getByRole('group', { name: 'Video timeline' });
  const handle = kind => timeline.locator(`[data-handle="${kind}"]`);
  const position = kind => handle(kind).evaluate(el => Number(el.getAttribute('aria-valuenow')));
  await timeline.locator('img').first().evaluate(img => img.decode(), undefined, { timeout: 10000 });
  assert.equal(await video.evaluate(el => el.controls), false);
  await trim.press('Space');
  assert.equal(await trim.getAttribute('aria-pressed'), 'true');
  const track = await timeline.boundingBox();
  async function drag(kind, delta) {
    const grip = await handle(kind).boundingBox();
    const x = grip.x + grip.width / 2;
    const y = grip.y + grip.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x + delta * track.width, y - 70, { steps: 5 });
    const ms = await position(kind);
    assert.equal(await playhead(), ms);
    await page.mouse.up();
    return ms;
  }
  const start = await drag('start', 0.23);
  const end = await drag('end', -0.31);
  assert.ok(Math.abs(start - 1380) < 10 && Math.abs(end - 4140) < 10);
  await page.keyboard.press(',');
  const prevFrame = Math.floor((end + 0.5) * 30 / 1000) - 1;
  const stepped = await playhead();
  assert.ok(stepped >= Math.floor(prevFrame * 1000 / 30) && stepped < Math.ceil((prevFrame + 1) * 1000 / 30),
    `expected previous 30fps frame ${prevFrame}, got ${stepped}ms from ${end}ms`);
  await page.keyboard.press('Space');
  await page.waitForFunction(start => {
    const v = document.querySelector('dialog video');
    return !v.paused && v.currentTime * 1000 >= start && v.currentTime * 1000 < start + 1000;
  }, start);
  await page.keyboard.press('Space');
  assert.ok(await dialog.getByRole('button', { name: 'Drag Clip' }).isEnabled());
  const endpoint = `/api/v1/attachments/${source.id}/clips`;
  const saveClip = dialog.getByRole('button', { name: 'Save Clip' });
  const prompt = dialog.locator('[data-wzyrm-part="media-tools"]');
  await page.route(endpoint, route => route.fulfill({
    status: 503, json: { error: 'The linked source is offline. Reconnect it and try again.' }
  }), { times: 1 });
  await saveClip.click();
  await dialog.getByText(/source is offline/).waitFor();
  assert.equal(await prompt.isVisible(), false);
  assert.deepEqual([await position('start'), await position('end')], [start, end]);
  await page.route(endpoint, route => route.fulfill({
    status: 503, json: { code: 'media_tools_missing', error: 'Enable audio and video tools in Settings to save this clip.' }
  }), { times: 1 });
  await page.route('/api/v1/tools/ffmpeg/install', route => route.fulfill({ json: { installed: true, managed: true } }));
  await saveClip.click();
  await prompt.getByText('Enable audio and video tools').waitFor();
  await prompt.getByRole('button', { name: 'Later' }).click();
  await saveClip.click();
  await prompt.getByRole('button', { name: 'Enable' }).click();
  await prompt.waitFor({ state: 'hidden' });
  assert.deepEqual([await position('start'), await position('end')], [start, end]);

  const held = Promise.withResolvers();
  await page.route(endpoint, route => held.resolve(route), { times: 1 });
  await saveClip.click();
  await dialog.getByRole('button', { name: 'Saving clip…', disabled: true }).waitFor();
  const request = await held.promise;
  assert.equal(request.request().method(), 'POST');
  const posted = page.waitForResponse(endpoint);
  await request.continue();
  const result = await posted;
  assert.equal(result.status(), 201);
  const saved = await result.json();
  assert.equal(saved.metadata.derived_kind, 'video_clip');
  assert.deepEqual([saved.metadata.start_ms, saved.metadata.end_ms], [start, end]);
  const [clip] = saved.attachments;
  assert.equal(clip.kind, 'video');
  assert.notEqual(clip.id, source.id);
  assert.ok(Math.abs(clip.duration_ms - (end - start)) < 100);
  assert.ok(clip.thumb_url && clip.sprite_url);
  const slicePath = `/api/v1/attachments/${source.id}/video-slice?start_ms=${start}&end_ms=${end}`;
  const slice = await page.request.get(slicePath);
  assert.equal(slice.status(), 200);
  assert.equal((await slice.body()).toString('ascii', 4, 8), 'ftyp');
  await page.keyboard.press('Escape');
  assert.equal(await trim.getAttribute('aria-pressed'), 'false');
  assert.ok(await dialog.evaluate(el => el === document.activeElement));
  await page.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });
  const card = page.locator(`article[data-item-id="${saved.id}"]`);
  const from = card.getByRole('button', { name: /^From timeline\.mp4/ });
  const dragURL = target => target.evaluate(el => {
    const dataTransfer = new DataTransfer();
    el.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
    el.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    return dataTransfer.getData('DownloadURL');
  });
  await from.waitFor();
  assert.equal(await card.getByRole('button', { name: 'Drag Clip' }).count(), 0);
  assert.equal(await card.locator('video').getAttribute('src'), clip.content_url);
  assert.equal(await card.locator('video').getAttribute('poster'), clip.thumb_url);
  const download = `video/mp4:${clip.filename}:${baseURL}${clip.content_url}`;
  assert.equal(await dragURL(card.getByRole('button', { name: `Drag ${clip.filename} to export` })), download);
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.copiedClip = text; } } });
  });
  await card.hover();
  await card.getByRole('button', { name: 'Copy content' }).click();
  assert.equal(await page.evaluate(() => window.copiedClip), baseURL + clip.content_url);
  await cardAction(page, card, 'Add to Shelf');
  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  assert.equal(await dragURL(shelf.getByRole('button', { name: 'Preview ' + clip.filename })), download);
  await card.getByRole('button', { name: 'Preview ' + clip.filename }).click();
  const preview = page.getByRole('dialog', { name: clip.filename });
  await preview.getByRole('button', { name: 'Save Frame', disabled: false }).waitFor();
  assert.equal(await preview.getByRole('button', { name: 'Trim' }).getAttribute('aria-pressed'), 'false');
  assert.equal(await preview.locator('video').evaluate(node => new URL(node.currentSrc).pathname), clip.content_url);
  assert.ok(Math.abs(await preview.locator('video').evaluate(node => node.duration * 1000) - clip.duration_ms) < 100);
  await page.keyboard.press('Escape');
  await from.click();
  await dialog.getByRole('button', { name: 'Save Frame', disabled: false }).waitFor();
  assert.equal(await trim.getAttribute('aria-pressed'), 'true');
  assert.deepEqual([await position('start'), await position('end')], [start, end]);
  assert.equal(await playhead(), start);
  await page.keyboard.press('Escape');
  await page.keyboard.press('.');
  const nextFrame = Math.floor((start + 0.5) * 30 / 1000) + 1;
  const nextStart = await playhead();
  assert.ok(nextStart >= Math.floor(nextFrame * 1000 / 30) && nextStart < Math.ceil((nextFrame + 1) * 1000 / 30),
    `expected next 30fps frame ${nextFrame}, got ${nextStart}ms from ${start}ms`);
  await page.keyboard.press('i');
  assert.equal(await trim.getAttribute('aria-pressed'), 'true');
  await page.keyboard.press('Shift+ArrowRight');
  await page.keyboard.press('o');
  assert.deepEqual([await position('start'), await position('end')], [nextStart, nextStart + 1000]);
  const next = page.waitForResponse(endpoint);
  await saveClip.click();
  const second = await (await next).json();
  assert.notEqual(second.id, saved.id);
  await dialog.getByRole('button', { name: 'Undo', exact: true }).click();
  await dialog.getByText('Clip moved to Recently Deleted').waitFor();
  assert.equal((await page.request.get(`/api/v1/items/${second.id}`)).status(), 404);
  for (const id of [source.item_id, saved.id]) {
    assert.equal((await page.request.get(`/api/v1/items/${id}`)).status(), 200);
  }
  assert.deepEqual([await position('start'), await position('end')], [nextStart, nextStart + 1000]);
  await dialog.getByRole('button', { name: 'Close lightbox' }).click();
  const legacy = await (await page.request.post('/api/v1/channels/general/items', { data: {
    metadata: saved.metadata, ref_item_ids: [source.item_id], ref_relation: 'derived'
  } })).json();
  const old = page.locator(`article[data-item-id="${legacy.id}"]`);
  assert.equal(await dragURL(old.getByRole('button', { name: 'Drag Clip' })), `video/mp4:${clip.filename}:${baseURL}${slicePath}`);
  assert.equal(await old.locator('video').count(), 0);
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const tile = page.locator(`[data-sheet-cell] [data-attachment-id="${clip.id}"]`);
  await tile.hover();
  await tile.locator(`[data-scrub-sprite="${clip.id}"]`).evaluate(img => img.decode());
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.locator(`[data-file-row="${clip.id}"]`).getByText(clip.filename, { exact: true }).waitFor();
  await find(page, clip.filename);
  await page.locator(`#qf-results [data-attachment-id="${clip.id}"]`).waitFor();
});

test('grouped captures retain exact times, keyboard tag editing and a reversible Archive', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.addInitScript(() => localStorage.setItem('wzyrm_device', 'Studio'));
  await save(context, 'Boundary', { pinned: true, source_device: 'Studio' });
  const first = await save(context, 'First proof', { source_device: 'Studio' });
  const next = await save(context, 'Next proof', { source_device: 'Studio', tags: ['prints'] });
  const other = await save(context, 'Another device', { source_device: 'Phone' });
  const page = await openPage(t, context);
  const card = item => page.locator(`main article[data-item-id="${item.id}"]`);
  await card(next).waitFor();
  assert.doesNotMatch(await card(first).locator('[data-capture-meta]').innerText(), /studio/i);
  assert.match(await card(other).locator('[data-capture-meta]').innerText(), /phone/i);
  const grouped = card(next);
  assert.equal(await grouped.locator('[data-capture-meta]').count(), 0);
  await grouped.hover();
  assert.equal(await grouped.locator('.card-actions button').count(), 5);
  assert.ok(await grouped.getByRole('button', { name: 'Edit message', exact: true }).isVisible());
  assert.ok(await grouped.locator('time').getAttribute('title'));
  const remove = grouped.getByRole('button', { name: 'Remove tag prints' });
  assert.equal(await remove.count(), 0);
  await cardAction(page, grouped, 'Edit tags');
  await grouped.getByRole('textbox', { name: 'Tag name' }).press('Shift+Tab');
  assert.ok(await remove.evaluate(el => el === document.activeElement));
  await page.keyboard.press('Enter');
  await remove.waitFor({ state: 'detached' });
  await page.keyboard.press('Escape');
  await cardAction(page, grouped, 'Archive');
  await grouped.waitFor({ state: 'detached' });
  const archived = await (await page.request.get('/api/v1/items/' + next.id)).json();
  assert.equal(archived.channel_slug, 'archive');
  assert.ok(!archived.expires_at);
  await page.getByRole('button', { name: 'Undo', exact: true }).click();
  await grouped.waitFor();
});

test('type filters find captures older than the current channel page', { timeout: 12000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const result = await context.request.post('/api/v1/channels/general/items', {
    multipart: { body: 'Older proof', files: { name: 'proof.txt', mimeType: 'text/plain', buffer: Buffer.from('spec') } }
  });
  assert.equal(result.status(), 201);
  const proof = await result.json();
  for (let i = 1; i <= 101; ++i) await save(context, 'Later note ' + i);
  const page = await openPage(t, context);
  await page.locator('article').getByText('Later note 101', { exact: true }).waitFor();
  const card = page.locator(`article[data-item-id="${proof.id}"]`);
  assert.equal(await card.count(), 0);
  await page.locator('[data-filter-trigger]').click();
  await page.getByRole('menuitemradio', { name: 'File' }).click();
  await card.waitFor();
  await page.getByRole('button', { name: 'Clear type filter' }).click();
  await page.locator('article').getByText('Later note 101', { exact: true }).waitFor();
});

async function renameableGeneral(t) {
  const { id } = await (await fetch(baseURL + '/api/v1/channels/general')).json();
  const update = async (name, slug) => {
    const response = await fetch(baseURL + '/api/v1/channels/' + id, {
      method: 'PATCH', body: JSON.stringify({ name, slug })
    });
    assert.equal(response.status, 200);
    return response.json();
  };
  t.after(() => update('general'));
  return { id, update };
}

async function dropImage(page, target = 'main textarea', options = {}) {
  await page.locator(target).evaluate(async (element, { type = 'drop', altKey = false }) => {
    const dataTransfer = new DataTransfer();
    const blob = await (await fetch('/icon-512.png')).blob();
    dataTransfer.items.add(new File([blob], 'cover.png', { type: 'image/png' }));
    element.dispatchEvent(new DragEvent(type, { dataTransfer, bubbles: true, cancelable: true, altKey }));
  }, options);
}

async function submitImage(page, id) {
  const saving = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
  await page.locator('main textarea').press('Enter');
  const response = await saving;
  assert.equal(new URL(response.url()).pathname, '/api/v1/channels/' + id + '/items');
  assert.equal(response.status(), 201);
  const post = await response.json();
  assert.equal(post.channel_id, id);
  assert.deepEqual(post.attachments.map(file => file.filename), ['cover.png']);
  return post;
}

test('renamed general keeps staged captures on the local, live and fresh clients', async t => {
  const general = await renameableGeneral(t);
  const local = await openPage(t);
  const remote = await openPage(t);
  for (const page of [local, remote]) {
    await page.locator('main textarea').fill('Before rename');
    await dropImage(page);
  }
  await local.locator('[data-channel-drop-slug="general"]').click({ button: 'right' });
  await local.getByRole('menuitem', { name: 'Rename Channel' }).click();
  const rename = local.getByLabel('Rename #general');
  await rename.fill('kpop');
  await rename.press('Enter');
  await remote.waitForURL('**/#channel/kpop');
  const fresh = await openPage(t);
  await dropImage(fresh);
  for (const page of [local, remote, fresh]) {
    await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
    assert.equal(await page.locator('[data-wzyrm-part="header"] h1').textContent(), 'kpop');
    const post = await submitImage(page, general.id);
    assert.equal(post.body, page === fresh ? '' : 'Before rename');
    assert.equal(post.channel_slug, 'kpop');
    await page.locator(`main article[data-item-id="${post.id}"]`).waitFor();
  }
});

test('a legacy display-only rename shows the same destination as the sidebar and posts by ID', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop', 'general');
  const page = await openPage(t);
  assert.equal(await page.locator('[data-wzyrm-part="header"] h1').textContent(), 'kpop');
  await dropImage(page);
  assert.equal(await page.locator('main [aria-label^="Destination "]').innerText(), '#kpop');
  await submitImage(page, general.id);
});

test('a reopened draft and a global paste from Everything follow the same renamed channel', async t => {
  const general = await renameableGeneral(t);
  const first = await openPage(t);
  await first.locator('main textarea').fill('Draft saved before rename');
  await first.waitForFunction(() => localStorage['wzyrm_drafts_v1:' + localStorage.wzyrm_library_id]?.includes('Draft saved before rename'));
  const context = first.context();
  await first.close();
  await general.update('kpop');
  const next = await openPage(t, context);
  await next.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  assert.equal(await next.locator('main textarea').inputValue(), 'Draft saved before rename');
  await next.getByRole('button', { name: 'Everything', exact: true }).click();
  await next.evaluate(async () => {
    const clipboardData = new DataTransfer();
    const blob = await (await fetch('/icon-512.png')).blob();
    clipboardData.items.add(new File([blob], 'cover.png', { type: 'image/png' }));
    window.dispatchEvent(new ClipboardEvent('paste', { clipboardData, cancelable: true }));
  });
  await general.update('live-shows');
  await next.getByRole('button', { name: 'Destination #live-shows' }).waitFor();
  const post = await submitImage(next, general.id);
  assert.equal(post.body, 'Draft saved before rename');
  assert.equal(post.channel_slug, 'live-shows');
  assert.ok(next.url().endsWith('#lens/everything'));
});

test('a queued image for a deleted channel never follows its reused slug on reconnect', async t => {
  const page = await openPage(t);
  const context = page.context();
  const create = async () => (await context.request.post('/api/v1/channels', { data: { name: 'reused' } })).json();
  const first = await create();
  await page.locator('[data-channel-drop-slug="reused"]').click();
  await page.route('/api/v1/channels/' + first.id + '/items', route => route.abort(), { times: 1 });
  await page.locator('main textarea').fill('Offline photo');
  await dropImage(page);
  await page.locator('main textarea').press('Enter');
  await page.locator('[data-wzyrm-part="action-toast"]').getByText('Waiting to sync').waitFor();
  await page.close();
  assert.equal((await context.request.delete('/api/v1/channels/' + first.id)).status(), 200);
  const replacement = await create();
  assert.notEqual(first.id, replacement.id);
  const next = await openPage(t, context);
  const trigger = next.locator('[data-outbox-trigger]');
  await trigger.getByText('1 needs attention').waitFor();
  await trigger.click();
  const panel = next.locator('[data-outbox-popover]');
  await panel.getByText(/unavailable.*choose/i).waitFor();
  assert.deepEqual(await (await context.request.get('/api/v1/channels/reused/items')).json(), []);
  await panel.getByLabel('Change destination').selectOption(replacement.id);
  await panel.getByText(/Destination changed/).waitFor();
  await panel.getByRole('button', { name: 'Retry', exact: true }).click();
  await trigger.waitFor({ state: 'detached' });
  const saved = await (await context.request.get('/api/v1/channels/reused/items')).json();
  assert.equal(saved.length, 1);
  assert.equal(saved[0].body, 'Offline photo');
  assert.equal(saved[0].attachments[0].filename, 'cover.png');
  await context.request.delete('/api/v1/channels/' + replacement.id);
});

test('switching to a library without general completes bootstrap and receives subsequent renames', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.addInitScript(() => {
    localStorage.wzyrm_library_id = 'previous-library';
    localStorage['wzyrm_drafts_v1:previous-library'] = JSON.stringify([['pending:general', 'Other library']]);
  });
  const page = await openPage(t, context);
  await page.waitForURL('**/#channel/kpop');
  assert.equal(await page.locator('main textarea').inputValue(), '');
  await general.update('pop');
  await page.getByRole('button', { name: 'Destination #pop', exact: true }).waitFor();
  await dropImage(page);
  await submitImage(page, general.id);
});

test('connecting two libraries copies complete items to the renamed channel and reports unavailable files', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const local = await startHub();
  t.after(local.close);
  const context = await browser.newContext({ baseURL: local.baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.route('**/api/v1/discovery/**', route => route.fulfill({ json: { hubs: [] } }));
  await context.request.post('/api/v1/channels/general/items', { data: { body: 'Bring this note' } });
  const image = await (await context.request.get('/icon-512.png')).body();
  const source = await context.request.post('/api/v1/channels/general/items', { multipart: {
    body: 'Keep this with the image', files: { name: 'important.png', mimeType: 'image/png', buffer: image }
  } });
  const original = await source.json();
  await context.route(original.attachments[0].content_url, route => route.fulfill({ status: 503 }));
  const page = await openPage(t, context);
  const posts = [];
  page.on('response', r => {
    if (r.request().method() === 'POST' && r.url().endsWith('/items')) posts.push(r);
  });
  await page.getByTitle('Hub connection & Tailscale setup').click();
  await page.getByText('Connect Existing Hub', { exact: true }).click();
  await page.getByRole('textbox', { name: 'Hub Address' }).fill(baseURL);
  await page.locator('[data-bring-local-items]').check();
  await page.getByRole('button', { name: 'Connect', exact: true }).click();
  await page.getByText(/Copied 1 item\. 1 could not be copied/).waitFor();
  assert.equal(posts.length, 1);
  assert.equal(posts[0].url(), baseURL + '/api/v1/channels/' + general.id + '/items');
  assert.equal((await posts[0].json()).body, 'Bring this note');
  assert.equal((await context.request.get('/api/v1/items/' + original.id)).status(), 200);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  await general.update('albums');
  await page.getByRole('button', { name: 'Destination #albums' }).waitFor();
  await dropImage(page);
  await submitImage(page, general.id);
});

test('a pending v0.3.0 draft reopens under the renamed default in the same library', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const boot = await (await fetch(baseURL + '/api/v1/bootstrap')).json();
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.addInitScript(library => {
    localStorage.wzyrm_library_id = library;
    localStorage['wzyrm_drafts_v1:' + library] = JSON.stringify([['pending:general', 'Note from before the rename']]);
  }, boot.server_info.library_id);
  const page = await openPage(t, context);
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  assert.equal(await page.locator('main textarea').inputValue(), 'Note from before the rename');
  await dropImage(page);
  const post = await submitImage(page, general.id);
  assert.equal(post.body, 'Note from before the rename');
});

test('with no permanent channel an early drop waits for an explicit destination', async t => {
  const page = await browser.newPage({ baseURL, serviceWorkers: 'block' });
  t.after(() => page.close());
  page.setDefaultTimeout(4000);
  const pending = Promise.withResolvers();
  await page.route('/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  await page.goto('/');
  const route = await pending.promise;
  const boot = await (await route.fetch()).json();
  const scratch = boot.channels.find(channel => channel.slug === '_');
  await dropImage(page);
  await route.fulfill({ json: { ...boot, channels: [scratch] } });
  await page.locator('[data-channel-drop-slug="_"]').waitFor();
  await page.locator('main textarea').press('Enter');
  await page.getByText('Choose an available channel', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'Destination Choose channel' }).click();
  await page.getByRole('option', { name: 'Scratchpad' }).click();
  const post = await submitImage(page, scratch.id);
  assert.ok(post.expires_at);
});

test('a cached desktop window waits for its hub configuration before sending', async t => {
  const general = await renameableGeneral(t);
  const first = await openPage(t);
  await first.waitForFunction(() => Object.keys(localStorage).some(key => key.startsWith('wzyrm_start_v1:')));
  const context = first.context();
  await first.close();
  await general.update('kpop');
  await context.addInitScript(() => {
    localStorage.wzyrm_hub_url = location.origin;
    const config = Promise.withResolvers();
    window.finishConfig = () => config.resolve({ url: location.origin, library_id: localStorage.wzyrm_library_id });
    window.__TAURI__ = { core: { invoke: async name => name === 'get_hub_config' ? config.promise : null } };
  });
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  const posts = [];
  page.on('request', r => {
    if (r.method() === 'POST' && r.url().endsWith('/items')) posts.push(r.url());
  });
  await page.goto('/');
  await page.getByRole('button', { name: 'Destination #general' }).waitFor();
  await dropImage(page);
  await page.locator('main textarea').press('Enter');
  await page.getByText(/Checking your hub connection/).waitFor();
  assert.deepEqual(posts, []);
  await page.evaluate(() => window.finishConfig());
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  await submitImage(page, general.id);
});

test('a hub URL change cannot send an old draft before the destination is verified', async t => {
  const page = await openPage(t);
  const text = page.locator('main textarea');
  await text.fill('Stay in this library');
  await dropImage(page);
  let posts = 0;
  await page.route('**/unverified-hub/**', route => {
    if (route.request().method() === 'POST') posts++;
    return route.abort();
  });
  await page.evaluate(() => { localStorage.wzyrm_hub_url = location.origin + '/unverified-hub'; });
  await text.press('Enter');
  await page.getByText(/Reconnect.*before saving/i).waitFor();
  assert.equal(posts, 0);
  assert.equal(await text.inputValue(), 'Stay in this library');
  assert.equal(await page.locator('[data-staged-file]').count(), 1);
});

test('an early drop survives a delayed bootstrap without general and Enter gives feedback', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  const pending = Promise.withResolvers();
  await page.route('/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  await page.goto('/#channel/general');
  const bootstrap = await pending.promise;
  await page.keyboard.press('Control+f');
  await page.getByRole('button', { name: 'Edit channel #kpop' }).waitFor();
  await page.keyboard.press('Escape');
  await page.locator('[data-wzyrm-part="quick-find"]').waitFor({ state: 'detached' });
  const text = page.locator('main textarea');
  await text.fill('While connecting');
  await dropImage(page);
  await text.press('Enter');
  await page.getByText('Choose an available channel', { exact: true }).waitFor();
  await bootstrap.continue();
  await page.getByRole('button', { name: 'Destination #kpop' }).waitFor();
  assert.equal(await text.inputValue(), 'While connecting');
  const post = await submitImage(page, general.id);
  assert.equal(post.body, 'While connecting');
});

test('a chosen destination survives both renames and a deleted target requires an explicit choice', async t => {
  const general = await renameableGeneral(t);
  const page = await openPage(t);
  const result = await page.request.post('/api/v1/channels', { data: { name: 'concerts' } });
  const target = await result.json();
  await page.locator('[data-channel-drop-slug="concerts"]').waitFor();
  const text = page.locator('main textarea');
  const choose = async name => {
    await page.locator('main [aria-label^="Destination "]').click();
    const search = page.getByRole('combobox', { name: 'Find a channel' });
    await search.fill(name);
    await search.press('Enter');
  };
  await text.fill('My photo');
  await dropImage(page);
  await choose('concerts');
  await page.request.patch('/api/v1/channels/' + target.id, { data: { name: 'live' } });
  await page.getByRole('button', { name: 'Destination #live' }).waitFor();
  await general.update('kpop');
  await page.waitForURL('**/#channel/kpop');
  assert.equal(await text.inputValue(), 'My photo');
  assert.equal(await page.locator('main [aria-label^="Destination "]').innerText(), '#live');
  assert.equal((await page.request.delete('/api/v1/channels/' + target.id)).status(), 200);
  await page.getByRole('button', { name: 'Destination Choose channel' }).waitFor();
  await text.press('Enter');
  await page.getByText('Choose an available channel', { exact: true }).waitFor();
  await choose('kpop');
  const post = await submitImage(page, general.id);
  assert.equal(post.body, 'My photo');
});

test('a one-time destination ends on submit even while the request is pending', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const text = page.locator('main textarea');
  const home = page.getByRole('button', { name: 'Destination #general' });
  const notes = await (await page.request.get('/api/v1/channels/notes')).json();
  await text.fill('Redirect this once');
  await home.click();
  const search = page.getByRole('combobox', { name: 'Find a channel' });
  await search.fill('notes');
  await search.press('Enter');
  const held = Promise.withResolvers();
  await page.route('**/api/v1/channels/' + notes.id + '/items', route => held.resolve(route), { times: 1 });
  await text.press('Enter');
  const request = await held.promise;
  await home.waitFor();
  await text.fill('Back to general');
  await request.continue();
  await request.request().response();
  const next = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await text.press('Enter');
  assert.equal((await (await next).json()).body, 'Back to general');
});

test('a rejected destination keeps the file and note for a single retry in another channel', async t => {
  const page = await openPage(t);
  const notes = await (await page.request.get('/api/v1/channels/notes')).json();
  const text = page.locator('main textarea');
  await text.fill('Retry this capture');
  await dropImage(page);
  await page.route(generalItems, route => route.fulfill({ status: 404, json: { error: 'not found' } }), { times: 1 });
  await text.press('Enter');
  await page.getByText(/channel.*unavailable.*choose/i).waitFor();
  const transfers = page.locator('[data-outbox-trigger]');
  await transfers.waitFor();
  assert.equal(await text.inputValue(), 'Retry this capture');
  await page.getByRole('button', { name: 'Destination #general' }).click();
  const search = page.getByRole('combobox', { name: 'Find a channel' });
  await search.fill('notes');
  await search.press('Enter');
  const post = await submitImage(page, notes.id);
  assert.equal(post.body, 'Retry this capture');
  await transfers.waitFor({ state: 'detached' });
  await page.getByRole('button', { name: 'Destination #general' }).waitFor();
});

test('Quick Capture accepts external files but ignores browser and native drags from the workspace', async t => {
  const page = await browser.newPage({ baseURL, serviceWorkers: 'block', viewport: { width: 560, height: 210 } });
  t.after(() => page.close());
  await page.addInitScript(() => {
    window.listeners = new Map();
    window.__TAURI__ = {
      core: { invoke: async name => name === 'get_hub_config' ? { url: location.origin } : null },
      event: { listen: async (name, fn) => {
        window.listeners.set(name, fn);
        return () => window.listeners.delete(name);
      } }
    };
  });
  await page.goto('/?mode=quick-capture');
  await dropImage(page, 'textarea');
  const staged = page.getByRole('button', { name: 'Remove cover.png' });
  await staged.waitFor();
  await page.locator('textarea').evaluate(el => {
    const dataTransfer = new DataTransfer();
    dataTransfer.setData('application/x-wzyrm-attachment', 'internal');
    dataTransfer.items.add(new File(['internal'], 'cover.png'));
    el.dispatchEvent(new DragEvent('drop', { dataTransfer, bubbles: true, cancelable: true }));
  });
  assert.equal(await staged.count(), 1);
  const signal = phase => page.evaluate(phase => {
    window.listeners.get('wzyrm://outbound-drag-' + phase)?.({ payload: { generation: 1, filenames: ['cover.png'] } });
  }, phase);
  await signal('start');
  await dropImage(page, 'textarea');
  await signal('end');
  assert.equal(await staged.count(), 1);
});

for (const retryIn of ['Quick Capture', 'Transfers']) {
  test(`retrying in ${retryIn} reconciles rejected Quick Capture files without losing newer edits`, async t => {
    const main = await openPage(t);
    const quick = await main.context().newPage();
    quick.setDefaultTimeout(4000);
    await quick.setViewportSize({ width: 560, height: 210 });
    await quick.goto('/?mode=quick-capture');
    const input = quick.locator('textarea');
    const add = (...names) => quick.locator('input[type=file]').setInputFiles(names.map(name =>
      ({ name, mimeType: 'text/plain', buffer: Buffer.from(name) })));
    const transfers = main.locator('[data-outbox-trigger]');
    await quick.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
    await input.fill('Original caption');
    await add('draft.txt', 'print.txt');
    await input.press('Enter');
    await quick.getByRole('button', { name: 'Retry' }).waitFor();
    await transfers.getByText('1 needs attention').waitFor();
    await input.fill('Newer caption');
    await add('extra.txt');
    if (retryIn === 'Quick Capture') {
      await quick.getByRole('button', { name: 'Remove draft.txt' }).click();
    } else {
      await transfers.click();
      await main.locator('[data-outbox-retry]').click();
      await quick.getByRole('button', { name: 'Remove print.txt' }).waitFor({ state: 'detached' });
      assert.equal(await quick.locator('[data-staged-strip] button').count(), 1);
      assert.equal(await input.inputValue(), 'Newer caption');
    }
    const saving = quick.waitForResponse(r => r.request().method() === 'POST' && generalItems.test(r.url()));
    await input.press('Enter');
    const saved = await (await saving).json();
    assert.equal(saved.body, 'Newer caption');
    assert.deepEqual(saved.attachments.map(file => file.filename),
      retryIn === 'Quick Capture' ? ['print.txt', 'extra.txt'] : ['extra.txt']);
    await quick.getByText('Saved to #general', { exact: true }).waitFor();
    await transfers.waitFor({ state: 'detached' });
  });
}

test('Quick Capture can retry a failed initial channel lookup without losing a staged image', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const page = await browser.newPage({ baseURL, serviceWorkers: 'block' });
  t.after(() => page.close());
  page.setDefaultTimeout(4000);
  await page.route('/api/v1/bootstrap', route => route.abort(), { times: 1 });
  await page.goto('/?mode=quick-capture');
  await page.getByText(/Reconnect to load channels/).waitFor();
  await dropImage(page, 'textarea');
  const saving = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
  await page.locator('textarea').press('Enter');
  const response = await saving;
  assert.equal(response.status(), 201);
  const post = await response.json();
  assert.equal(post.channel_id, general.id);
  assert.equal(post.attachments[0].filename, 'cover.png');
});

test('Quick Capture waits for a real destination and follows live renames and deletions', async t => {
  const general = await renameableGeneral(t);
  await general.update('kpop');
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const page = await context.newPage();
  page.setDefaultTimeout(4000);
  const pending = Promise.withResolvers();
  await page.route('/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  await page.goto('/?mode=quick-capture');
  const bootstrap = await pending.promise;
  const text = page.locator('textarea');
  const picker = page.getByRole('button', { name: 'Switch target channel' });
  await text.fill('Quick capture');
  await dropImage(page, 'textarea');
  const saving = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
  await text.press('Enter');
  await bootstrap.continue();
  const response = await saving;
  assert.equal(new URL(response.url()).pathname, '/api/v1/channels/' + general.id + '/items');
  assert.equal(response.status(), 201);
  assert.equal((await response.json()).attachments[0].filename, 'cover.png');
  await general.update('pop');
  await picker.getByText('#pop', { exact: true }).waitFor();
  const created = await page.request.post('/api/v1/channels', { data: { name: 'temporary-room' } });
  const target = await created.json();
  await picker.click();
  await page.getByRole('option', { name: '#temporary-room' }).click();
  await text.fill('Still here');
  await page.request.delete('/api/v1/channels/' + target.id);
  await picker.getByText('Choose channel').waitFor();
  await text.press('Enter');
  await page.getByText(/choose an available channel/i).waitFor();
  assert.equal(await text.inputValue(), 'Still here');
});

test('Quick Capture scrolls the last channel fully into its 560 by 210 window', async t => {
  const page = await openPage(t);
  await page.setViewportSize({ width: 560, height: 210 });
  await page.goto('/?mode=quick-capture');
  const picker = page.getByRole('button', { name: 'Switch target channel' });
  await picker.getByText('#general', { exact: true }).waitFor();
  const header = page.locator('.detached-title');
  const top = (await header.boundingBox()).y;
  const options = page.getByRole('option');
  const last = options.last();
  await picker.click();
  await last.evaluate(el => el.parentElement.scrollTop = el.parentElement.scrollHeight);
  const visible = async () => {
    const box = await last.boundingBox();
    assert.ok(box.y > top && box.y + box.height <= 210, JSON.stringify(box));
    assert.equal((await header.boundingBox()).y, top);
  };
  await visible();
  await page.keyboard.press('Escape');
  await picker.click();
  const selected = await options.evaluateAll(rows => rows.findIndex(row => row.getAttribute('aria-selected') === 'true'));
  for (let i = 0; i <= selected; i++) await page.keyboard.press('ArrowUp');
  await visible();
  await page.keyboard.press('Enter');
  await page.getByRole('listbox').waitFor({ state: 'detached' });
  assert.equal((await header.boundingBox()).y, top);
});

test('Quick Capture keeps a long destination clear of the save confirmation at phone widths', async t => {
  const page = await openPage(t);
  const name = '資料 日本語 Café — Field recordings from the North Atlantic and photography references';
  const created = await page.request.post('/api/v1/channels', { data: { name } });
  assert.equal(created.status(), 201);
  const channel = await created.json();
  t.after(() => fetch(baseURL + '/api/v1/channels/' + channel.id, { method: 'DELETE' }));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto('/?mode=quick-capture');
  const picker = page.getByRole('button', { name: 'Switch target channel' });
  await picker.click();
  await page.getByRole('option', { name: /Field recordings/ }).click();
  await page.locator('textarea').fill('Ocean capture');
  await page.locator('textarea').press('Enter');
  const notice = page.getByText(/^Saved to #資料/);
  await notice.waitFor();
  for (const width of [390, 320, 540]) {
    await page.setViewportSize({ width, height: 844 });
    const destination = await picker.boundingBox();
    const saved = await notice.boundingBox();
    const show = await page.getByRole('button', { name: 'Show', exact: true }).boundingBox();
    assert.ok(destination.x + destination.width < saved.x, 'destination obscures confirmation at ' + width);
    assert.ok(saved.width >= 66 && saved.x + saved.width < show.x && show.x + show.width <= width);
  }
});

test('Quick Capture can show its exact save in the workspace and return with Back', async t => {
  const page = await openPage(t);
  await page.goto('/?mode=quick-capture');
  const input = page.locator('textarea');
  await input.fill('Saved from the quick window');
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await input.press('Enter');
  const item = await (await saved).json();
  await page.getByText('Saved to #general', { exact: true }).waitFor();
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await page.locator('main article.item-jump-highlight[data-item-id="' + item.id + '"]').waitFor();
  await page.goBack();
  await page.getByRole('button', { name: 'Switch target channel' }).waitFor();
});

test('composer restores each draft and redirects one capture without switching views', async t => {
  const page = await openPage(t);
  const composer = page.locator('main [data-wzyrm-part="composer"]');
  const text = composer.getByPlaceholder('Drop anything...');
  const pill = name => composer.getByRole('button', { name: 'Destination ' + name, exact: true });
  const select = slug => page.locator(`[data-channel-drop-slug="${slug}"]`).click();
  const file = composer.getByRole('button', { name: 'Remove draft.txt' });
  await text.fill('Saved for general');
  await pill('#general').waitFor();
  await composer.locator('input[type=file]').setInputFiles({
    name: 'draft.txt', mimeType: 'text/plain', buffer: Buffer.from('document')
  });
  await select('notes');
  assert.equal(await text.inputValue(), '');
  assert.equal(await file.count(), 0);
  await text.fill('Notes draft');
  await select('general');
  await file.waitFor();
  assert.equal(await text.inputValue(), 'Saved for general');
  await page.reload();
  await pill('#general').waitFor();
  assert.equal(await text.inputValue(), 'Saved for general');
  assert.equal(await file.count(), 0);
  await select('notes');
  assert.equal(await text.inputValue(), 'Notes draft');
  await pill('#notes').click();
  const search = composer.getByRole('combobox');
  await search.press('Escape');
  assert.ok(await pill('#notes').evaluate(el => el === document.activeElement));
  await pill('#notes').click();
  await search.fill('inspo');
  await search.press('ArrowDown');
  await search.press('ArrowUp');
  await search.fill('#general');
  await search.press('Enter');
  await pill('#general').waitFor();
  assert.equal(await text.inputValue(), 'Notes draft');
  assert.ok(await text.evaluate(el => el === document.activeElement));
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await composer.getByRole('button', { name: 'Save', exact: true }).click();
  const item = await (await saved).json();
  assert.equal(item.body, 'Notes draft');
  await pill('#notes').waitFor();
  assert.ok(page.url().endsWith('#channel/notes'));
  assert.equal(await text.inputValue(), '');
  await select('general');
  assert.equal(await text.inputValue(), 'Saved for general');
  const parent = page.locator(`article[data-item-id="${item.id}"]`);
  await cardAction(page, parent, 'Reply');
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  const reply = drawer.getByPlaceholder('Write a reply...');
  assert.equal(await drawer.getByRole('button', { name: /Destination/ }).count(), 0);
  await reply.fill('Pending reply');
  await drawer.getByRole('button', { name: 'Close thread' }).click();
  await cardAction(page, parent, 'Reply');
  assert.equal(await reply.inputValue(), 'Pending reply');
  await drawer.getByRole('button', { name: 'Reply', exact: true }).click();
  await drawer.getByText('Pending reply', { exact: true }).waitFor();
  assert.equal(await text.inputValue(), 'Saved for general');
  await reply.fill('Follow up later');
  await drawer.locator('input[type=file]').setInputFiles({
    name: 'thread.txt', mimeType: 'text/plain', buffer: Buffer.from('thread')
  });
  await drawer.getByRole('button', { name: 'Close thread' }).click();
  await cardAction(page, parent, 'Reply');
  await drawer.getByRole('button', { name: 'Remove thread.txt' }).waitFor();
  await page.reload();
  await cardAction(page, parent, 'Reply');
  assert.equal(await reply.inputValue(), 'Follow up later');
  assert.equal(await drawer.locator('[data-staged-file]').count(), 0);
  assert.equal(await text.inputValue(), 'Saved for general');
});

test('Show goes to the hidden save and Back restores the lens and its filters', async t => {
  const page = await openPage(t);
  const composer = page.locator('main textarea');
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  const views = page.getByRole('navigation', { name: 'Views' });
  for (const [name, lens, search] of [
    ['Media', 'media'], ['Files', 'file', 'Search filenames'], ['Audio', 'audio', 'Search audio'], ['Links', 'link']
  ]) {
    await views.getByRole('button', { name, exact: true }).click();
    if (search) await page.getByLabel(search).fill('field recording');
    await composer.fill('Text from ' + name);
    const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
    await composer.press('Enter');
    const item = await (await saved).json();
    await toast.getByText('Saved to #general', { exact: true }).waitFor();
    await page.request.post('/api/v1/channels/general/items', { data: { body: 'Later item' } });
    await toast.getByRole('button', { name: 'Show' }).click();
    await page.waitForURL('**/#channel/general');
    await page.locator(`article.item-jump-highlight[data-item-id="${item.id}"]`).getByText('Text from ' + name).waitFor();
    await page.goBack();
    await page.waitForURL('**/#lens/' + lens);
    if (search) assert.equal(await page.getByLabel(search).inputValue(), 'field recording');
  }
});

test('Back from a hidden save returns to the same Files page, extension and scroll position', async t => {
  const page = await openPage(t);
  const ids = [];
  t.after(async () => {
    for (const id of ids) await fetch(baseURL + '/api/v1/items/' + id, { method: 'DELETE' });
  });
  for (let batch = 0; batch < 6; batch++) {
    const form = new FormData();
    for (let i = 0; i < 20; i++) {
      const name = `take-${batch * 20 + i}.mixset`;
      form.append('files', new Blob([name]), name);
    }
    if (!batch) form.append('files', new Blob(['Notes']), 'notes.txt');
    const post = await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form });
    assert.equal(post.status, 201);
    ids.push((await post.json()).id);
  }
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  const extension = page.getByRole('button', { name: /^\.mixset/ });
  await extension.click();
  const rows = page.locator('[data-file-row]');
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await rows.nth(99).scrollIntoViewIfNeeded();
  await rows.nth(115).scrollIntoViewIfNeeded();
  const top = await feed.evaluate(el => el.scrollTop);
  assert.ok(top > 0);
  const composer = page.locator('main textarea');
  await composer.fill('Keep my place in Files');
  await composer.press('Enter');
  await page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Show' }).click();
  await page.locator('article.item-jump-highlight').getByText('Keep my place in Files').waitFor();
  await page.goBack();
  await rows.nth(115).waitFor();
  assert.equal(await extension.getAttribute('aria-pressed'), 'true');
  assert.equal(await rows.count(), 120);
  assert.equal((await scrollState(feed)).top, top);
});

test('Show clears a same-channel filter, focuses the saved note and Back restores that filter', async t => {
  const page = await openPage(t);
  await page.locator('[data-filter-trigger]').click();
  await page.getByRole('menuitemradio', { name: 'Image', exact: true }).click();
  const composer = page.locator('main textarea');
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await composer.fill('A note in a channel showing images');
  await composer.press('Enter');
  const post = await (await saved).json();
  const row = page.locator('main article[data-item-id="' + post.id + '"]');
  await toast.getByText('Saved to #general', { exact: true }).waitFor();
  assert.equal(await row.count(), 0);
  await toast.getByRole('button', { name: 'Show' }).click();
  await row.and(page.locator('.item-jump-highlight')).waitFor();
  assert.ok(await row.evaluate(el => el.getBoundingClientRect().top < window.innerHeight));
  await page.goBack();
  await page.getByRole('button', { name: 'Clear type filter' }).waitFor();
  await row.waitFor({ state: 'detached' });
});

test('visible file and image saves stay quiet, including a delayed Files refresh', async t => {
  const page = await openPage(t);
  const views = page.getByRole('navigation', { name: 'Views' });
  const buffer = await (await page.request.get('/icon-512.png')).body();
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  for (const lens of ['Files', 'Media']) {
    await views.getByRole('button', { name: lens, exact: true }).click();
    if (lens === 'Files') {
      await page.getByLabel('Search filenames').waitFor();
      await page.route('**/api/v1/files?*', async route => {
        await delay(300);
        await route.continue();
      });
    }
    await page.locator('main input[type=file]').setInputFiles({
      name: 'visible-' + lens + '.png', mimeType: 'image/png', buffer
    });
    const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
    await page.locator('main textarea').press('Enter');
    const post = await (await saved).json();
    await page.locator('main [data-item-id="' + post.id + '"]').first().waitFor();
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    assert.equal(await toast.getByRole('button', { name: 'Show' }).count(), 0, lens);
  }
});

test('a visible save cannot swallow an earlier hidden save during a Files refresh', async t => {
  const page = await openPage(t);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.getByLabel('Search filenames').fill('mixdown');
  await page.locator('[data-library-status]').waitFor({ state: 'detached' });
  const gate = Promise.withResolvers();
  await page.route('**/api/v1/files?*', async route => {
    await gate.promise;
    await route.continue();
  });
  const posts = [];
  for (const name of ['outtakes.txt', 'mixdown.txt']) {
    await page.locator('main input[type=file]').setInputFiles({
      name, mimeType: 'text/plain', buffer: Buffer.from(name)
    });
    const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
    await page.locator('main textarea').press('Enter');
    posts.push(await (await saved).json());
    await page.locator('[data-staged-file]').waitFor({ state: 'detached' });
  }
  gate.resolve();
  await page.locator('[data-file-row]').getByText('mixdown.txt', { exact: true }).waitFor();
  await page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Show' }).click();
  await page.locator(`article.item-jump-highlight[data-item-id="${posts[0].id}"]`).waitFor();
});

test('a crop saved from Lightbox can be shown directly and Back restores its source', async t => {
  const page = await openPage(t);
  const { card } = await uploadImages(page, ['crop-source.png']);
  await card.getByAltText('crop-source.png').click();
  const box = page.getByRole('dialog', { name: 'crop-source.png' });
  await box.getByRole('button', { name: 'Crop', exact: true }).click();
  await box.getByRole('button', { name: 'Crop image' }).press('ArrowRight');
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await box.getByRole('button', { name: 'Save Crop' }).click();
  const item = await (await saved).json();
  await box.getByText('Saved to #general', { exact: true }).waitFor();
  await box.getByRole('button', { name: 'Show', exact: true }).click();
  await box.waitFor({ state: 'detached' });
  await page.locator('article.item-jump-highlight[data-item-id="' + item.id + '"]').waitFor();
  await page.goBack();
  await box.waitFor();
});

test('a visible save to Scratchpad in Everything keeps its place without a toast', async t => {
  const page = await openPage(t);
  const composer = page.locator('main [data-wzyrm-part="composer"]');
  await page.getByRole('button', { name: 'Everything', exact: true }).click();
  await page.waitForURL('**/#lens/everything');
  await composer.getByPlaceholder('Drop anything...').fill('One temporary note');
  await composer.getByRole('button', { name: 'Destination #general' }).click();
  const search = composer.getByRole('combobox', { name: 'Find a channel' });
  await search.fill('scratch');
  await search.press('Enter');
  await composer.getByRole('button', { name: 'Destination Scratchpad' }).waitFor();
  await composer.getByRole('button', { name: 'Save', exact: true }).click();
  await page.locator('main article:not([data-item-id^="queued-"])').getByText('One temporary note').waitFor();
  await composer.getByRole('button', { name: 'Destination #general' }).waitFor();
  assert.ok(page.url().endsWith('#lens/everything'));
  const [post] = await (await page.request.get('/api/v1/channels/_/items')).json();
  assert.equal(post.body, 'One temporary note');
  assert.ok(post.expires_at);
  assert.equal(await page.getByText('Saved to Scratchpad', { exact: true }).count(), 0);
});

test('composer appends global and local clipboard images, reorders them and splits in order', async t => {
  const page = await openPage(t);
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.locator('[data-channel-drop-slug="general"]').click();
  const composer = page.locator('main [data-wzyrm-part="composer"]');
  const text = composer.locator('textarea');
  const files = composer.locator('[data-staged-file]');
  const names = () => files.evaluateAll(tiles => tiles.map(el => el.dataset.stagedFile));
  const paste = async global => page.evaluate(async global => {
    const canvas = document.createElement('canvas');
    canvas.width = 2 + document.querySelectorAll('[data-staged-file]').length;
    const blob = await new Promise(resolve => canvas.toBlob(resolve));
    const clipboardData = new DataTransfer();
    clipboardData.items.add(new File([blob], 'image.png', { type: 'image/png' }));
    const target = global ? window : document.querySelector('main textarea');
    target.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  }, global);
  await text.fill('Three studies #series');
  await paste(false);
  await text.blur();
  await paste(true);
  await paste(false);
  assert.deepEqual(await names(), ['image.png', 'image-2.png', 'image-3.png']);
  await files.first().press('Alt+ArrowRight');
  assert.deepEqual(await names(), ['image-2.png', 'image.png', 'image-3.png']);
  await files.last().hover();
  await page.mouse.down();
  await files.first().hover({ position: { x: 5, y: 32 }, steps: 8 });
  const first = await files.first().boundingBox();
  await page.mouse.move(first.x + 4, first.y + 32);
  assert.equal(await files.first().evaluate(el => getComputedStyle(el, '::before').width), '2px');
  assert.equal(await page.locator('[data-wzyrm-part="file-drop"]').count(), 0);
  await page.mouse.up();
  const order = ['image-3.png', 'image-2.png', 'image.png'];
  assert.deepEqual(await names(), order);
  await composer.getByRole('button', { name: 'Split (3 posts)' }).click();
  const responses = [];
  page.on('response', r => {
    if (generalItems.test(r.url()) && r.request().method() === 'POST') responses.push(r);
  });
  await text.press('Enter');
  await page.waitForFunction(() => document.querySelector('main [aria-label="Save"]')?.getAttribute('aria-busy') === 'false');
  const posts = await Promise.all(responses.map(r => r.json()));
  assert.deepEqual(posts.map(p => p.attachments.map(f => f.filename)), order.map(name => [name]));
  assert.deepEqual(posts.map(p => p.body), ['Three studies #series', '#series', '#series']);
  assert.ok(posts.every(p => p.tags.some(tag => tag.name === 'series')));
  assert.equal(await files.count(), 0);
  assert.equal(await text.inputValue(), '');
  await paste(true);
  await paste(true);
  assert.deepEqual(await names(), ['image.png', 'image-2.png']);
  assert.equal(await composer.getByRole('button', { name: 'One post' }).getAttribute('aria-pressed'), 'true');
  await files.last().press('Alt+ArrowLeft');
  const grouped = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await text.press('Enter');
  const item = await (await grouped).json();
  assert.deepEqual(item.attachments.map(file => file.filename), ['image-2.png', 'image.png']);
});

test('a fresh press clears a stranded palette and sidebar reorder without a drop', async t => {
  const page = await openPage(t);
  const rail = page.locator('aside[data-wzyrm-part="rail"]');
  const palette = page.locator('[data-wzyrm-part="drop-palette"]');
  await dropImage(page, 'main', { type: 'dragover', altKey: true });
  await palette.waitFor();
  assert.ok(await rail.evaluate(el => el.classList.contains('dragging')));
  const channel = rail.locator('[data-channel-drop-slug="general"]');
  await channel.dispatchEvent('dragstart', { dataTransfer: await page.evaluateHandle(() => new DataTransfer()) });
  await page.locator('main').evaluate(el => {
    el.addEventListener('pointerdown', e => e.stopPropagation(), { once: true });
    el.dispatchEvent(new PointerEvent('pointerdown', { button: 0, bubbles: true, isPrimary: true }));
  });
  await palette.waitFor({ state: 'detached' });
  assert.ok(!await rail.evaluate(el => el.classList.contains('dragging')));
  await dropImage(page, 'main', { type: 'dragover' });
  const hint = page.locator('[data-wzyrm-part="file-drop"]');
  await hint.waitFor();
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange', { bubbles: true })));
  await hint.waitFor({ state: 'detached' });
});

async function openDragPage(t) {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.addInitScript(() => {
    localStorage.wzyrm_hub_url = location.origin;
    window.staging = Promise.withResolvers();
    window.exports = [];
    window.prepared = [];
    window.__TAURI__ = { core: { invoke: async (name, args) => {
      if (name === 'get_hub_config') return { url: location.origin };
      if (name === 'copy_attachment_to_clipboard') window.copiedFiles = args.items;
      if (name === 'prepare_drag_files') {
        window.prepared.push(...args.items);
        await window.staging.promise;
        return args.items.map(file => '/' + file.filename);
      }
      if (name === 'start_native_drag') window.exports.push(args.paths);
      return null;
    } } };
  });
  const page = await openPage(t, context);
  await page.locator('[data-wzyrm-part="header"]').waitFor();
  return page;
}

test('desktop drag works on every Stream image layout without hover or a competing web drag', async t => {
  const page = await openDragPage(t);
  await page.evaluate(() => {
    window.staging.resolve();
    window.addEventListener('pointerenter', event => event.stopImmediatePropagation(), true);
  });
  for (const count of [1, 2, 3, 4, 6]) {
    const names = Array.from({ length: count }, (_, index) => `group-${count}-${index}.png`);
    const { card } = await uploadImages(page, names);
    const images = card.locator('[data-preview-id] img');
    assert.equal(await images.count(), count);
    for (const img of await images.all()) {
      await img.hover();
      const { x, y, width, height } = await img.boundingBox();
      await page.mouse.down();
      const { name, draggable, css, cancelled } = await img.evaluate(el => {
        const attempt = new DragEvent('dragstart', { bubbles: true, cancelable: true, dataTransfer: new DataTransfer() });
        return { name: el.alt, draggable: el.draggable, css: getComputedStyle(el).webkitUserDrag,
          cancelled: !el.dispatchEvent(attempt) };
      });
      assert.deepEqual([draggable, css, cancelled], [false, 'none', true], name);
      await page.mouse.move(x + width / 2 + 12, y + height / 2);
      await page.locator('[data-drag-preview]').waitFor();
      assert.deepEqual(await page.evaluate(() => window.exports), []);
      await page.mouse.move(1, y + height / 2);
      await page.waitForFunction(() => window.exports.length);
      await page.mouse.up();
      assert.deepEqual(await page.evaluate(() => window.exports.splice(0)), [['/' + name]]);
      assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
    }
  }
});

test('Escape cancels an in-flight desktop drag before dismissing Lightbox or Quick Find', async t => {
  const page = await openDragPage(t);
  const { card, post } = await uploadImages(page, ['esc.png']);
  const cancel = async (target, dialog) => {
    await target.hover();
    const box = await target.boundingBox();
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 + 20, box.y + box.height / 2);
    const preview = page.locator('[data-drag-preview]');
    await preview.waitFor();
    await page.keyboard.press('Escape');
    await preview.waitFor({ state: 'detached' });
    assert.ok(await dialog.isVisible());
    await page.mouse.up();
    await page.keyboard.press('Escape');
    await dialog.waitFor({ state: 'detached' });
  };
  await card.getByAltText('esc.png').click();
  const viewer = page.locator('[data-wzyrm-part="lightbox"]');
  await cancel(viewer.getByRole('button', { name: 'Drag', exact: true }), viewer);
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const results = page.locator('#qf-results');
  await cancel(results.locator(`[data-attachment-id="${post.attachments[0].id}"]`).first(), results);
  await page.evaluate(() => window.staging.resolve());
  assert.deepEqual(await page.evaluate(() => window.exports), []);
});

test('desktop image drag keeps the preview button through a thumbnail swap and releases capture on handoff', async t => {
  const page = await openDragPage(t);
  const { card } = await uploadImages(page, ['swap.png']);
  const button = card.locator('[data-preview-id]');
  const img = button.locator('img');
  await img.hover();
  await button.evaluate(el => el.addEventListener('pointerdown', e => { window.pointer = e.pointerId; }));
  await page.mouse.down();
  const capture = () => button.evaluate(el => el.hasPointerCapture(window.pointer));
  assert.ok(await capture());
  const { x, y, width, height } = await img.boundingBox();
  await img.evaluate(el => el.replaceWith(el.cloneNode()));
  await page.mouse.move(x + width / 2 + 14, y + height / 2);
  await page.locator('[data-drag-preview]').waitFor();
  await page.evaluate(() => window.staging.resolve());
  assert.ok(await capture());
  assert.deepEqual(await page.evaluate(() => window.exports), []);
  await page.mouse.move(1, y + height / 2);
  await page.waitForFunction(() => window.exports.length === 1);
  assert.equal(await capture(), false);
  assert.deepEqual(await page.evaluate(() => window.exports), [['/swap.png']]);
  await page.mouse.up();
  assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
  await button.click();
  await page.locator('[data-wzyrm-part="lightbox"]').waitFor();
});

test('desktop drag from Inspector, fitted Lightbox and filmstrip exports originals while zoom keeps panning', async t => {
  const page = await openDragPage(t);
  await page.evaluate(() => window.staging.resolve());
  const { card } = await uploadImages(page, ['pick-a.png', 'pick-b.png']);
  const viewer = page.locator('[data-wzyrm-part="lightbox"]');
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const drag = async (target, name) => {
    await target.hover();
    const { x, y, width, height } = await target.boundingBox();
    await page.mouse.down();
    await page.mouse.move(x + width / 2 + 22, y + height / 2);
    if (name) await page.waitForFunction(() => window.exports.length);
    await page.mouse.up();
    assert.deepEqual(await page.evaluate(() => window.exports.splice(0)), name ? [['/' + name]] : []);
  };
  await card.getByAltText('pick-a.png').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Tag this file', exact: true }).click();
  const preview = drawer.getByAltText('pick-a.png');
  await drag(preview, 'pick-a.png');
  assert.equal(await viewer.count(), 0);
  await preview.click();
  const canvas = viewer.locator('[data-pane="A"] img').first();
  await drag(canvas, 'pick-a.png');
  const strip = viewer.getByRole('group', { name: 'Filmstrip' });
  await drag(strip.getByRole('button', { name: 'Preview pick-b.png' }), 'pick-b.png');
  assert.equal(await viewer.getAttribute('aria-label'), 'pick-a.png');
  await canvas.dblclick();
  await viewer.locator('.panes.zoomed').waitFor();
  await drag(canvas);
  await viewer.locator('.panes.zoomed').waitFor();
});

test('a slow desktop image drag survives child handlers and never opens a preview on release', async t => {
  const page = await openDragPage(t);
  const { card } = await uploadImages(page, ['first.png', 'second.png']);
  const photo = card.locator('[data-preview-id] img').first();
  await photo.evaluate(el => el.addEventListener('pointermove', e => e.stopPropagation()));
  const { x, y } = await photo.boundingBox();
  await page.mouse.move(x + 50, y + 50);
  await page.mouse.down();
  await page.mouse.move(x + 74, y + 51);
  await page.locator('[data-drag-preview]').waitFor();
  await page.mouse.move(1, y + 51);
  await delay(300);
  await page.mouse.up();
  await page.locator('[data-drag-preview]').waitFor({ state: 'detached' });
  assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
  await page.evaluate(() => window.staging.resolve());
  await page.getByText(/File staged/).waitFor();
  assert.deepEqual(await page.evaluate(() => window.exports), []);
  await page.mouse.move(x + 50, y + 50);
  await page.mouse.down();
  await page.mouse.move(-12, y + 51);
  await page.waitForFunction(() => window.exports.length > 0);
  await page.mouse.up();
  assert.deepEqual(await page.evaluate(() => window.exports), [['/first.png']]);
  await photo.click();
  await page.locator('[data-wzyrm-part="lightbox"]').waitFor();
});

test('desktop drag works across Stream, Selection, Shelf, Grid, Audio and Files after lost native ends', async t => {
  const page = await openDragPage(t);
  await page.evaluate(() => window.staging.resolve());
  const names = ['drag-one.png', 'drag-two.png'];
  const audio = 'drag-take.wav';
  const lens = name => page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name, exact: true }).click();
  const drag = async (target, expected, workspace = true) => {
    await target.scrollIntoViewIfNeeded();
    const rect = await target.boundingBox();
    const x = rect.x + rect.width / 2, y = rect.y + rect.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x, y - 32, { steps: 5 });
    if (workspace) {
      await page.locator('[data-drag-preview]').waitFor();
      assert.deepEqual(await page.evaluate(() => window.exports), []);
      await page.mouse.move(x, 1);
    }
    await page.waitForFunction(() => window.exports.length);
    await page.mouse.up();
    assert.deepEqual(await page.evaluate(() => window.exports.splice(0)), [expected.map(name => '/' + name)]);
    assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
  };
  // A late auto-tag grows the bottom-pinned post and moves the grip between hover and press.
  await uploadStudioPad(audio, 'sample');
  await drag(page.getByRole('button', { name: 'Drag ' + audio + ' to export' }), [audio]);
  const { post, card } = await uploadImages(page, names);
  for (const name of names) await card.getByRole('button', { name: 'Select ' + name }).click();
  await drag(card.locator('[data-preview-id] img').last(), names);
  await drag(page.getByTitle('Drag selected files'), names);
  await page.getByRole('button', { name: 'Keep on Shelf' }).click();
  const shelf = page.locator('[data-wzyrm-part="shelf"]');
  await drag(shelf.getByRole('button', { name: 'Drag All' }), names);
  await drag(shelf.locator('button.tile').first(), [names[0]]);
  await lens('Media');
  await drag(page.locator(`[data-attachment-id="${post.attachments[1].id}"]`), [names[1]]);
  await lens('Audio');
  await drag(page.getByRole('button', { name: 'Drag ' + audio, exact: true }), [audio], false);
  await lens('Files');
  await drag(page.locator(`[data-file-row="${post.attachments[0].id}"] .filename`), [names[0]], false);
});

test('the open drop palette and sidebar follow a renamed favorite by ID during a drag', async t => {
  const general = await renameableGeneral(t);
  const page = await openPage(t);
  await page.locator('[data-channel-drop-slug="general"]').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Add to Favorites' }).click();
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.locator('main textarea').fill('Leave this draft here');
  await dropImage(page, 'main', { type: 'dragover', altKey: true });
  const first = page.locator('[data-palette-channel]').first();
  assert.equal(await first.getAttribute('data-palette-channel'), 'general');
  await general.update('kpop');
  await page.getByRole('region', { name: 'Favorites' }).getByText('kpop').waitFor();
  assert.equal(await first.getAttribute('data-palette-channel'), 'kpop');
  for (const target of ['[data-palette-channel="kpop"]', '[aria-label="Favorites"] [data-channel-drop-slug="kpop"]']) {
    const sending = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
    await dropImage(page, target, { altKey: true });
    const response = await sending;
    assert.equal(new URL(response.url()).pathname, '/api/v1/channels/' + general.id + '/items');
    assert.equal(response.status(), 201);
    assert.equal((await response.json()).channel_id, general.id);
    assert.equal(await page.locator('main textarea').inputValue(), 'Leave this draft here');
  }
});

test('external files drop directly on a sidebar channel or an anchored Alt palette row', async t => {
  const page = await openPage(t);
  const session = await page.context().newCDPSession(page);
  const files = ['sketch.txt', 'take.txt'].map(name => join(home, name));
  for (const path of files) await writeFile(path, 'sample');
  const drag = (type, point, alt = false) => session.send('Input.dispatchDragEvent', {
    type, ...point, modifiers: alt ? 1 : 0, data: { items: [], files, dragOperationsMask: 1 }
  });
  const center = async row => {
    const box = await row.boundingBox();
    return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
  };
  const checkSaved = async slug => {
    await page.getByText('Saved to #' + slug, { exact: true }).waitFor();
    const [last] = await (await page.request.get('/api/v1/channels/' + slug + '/items')).json();
    assert.deepEqual(last.attachments.map(file => file.filename), ['sketch.txt', 'take.txt']);
    assert.equal(await page.locator('main textarea').inputValue(), 'Still writing');
    assert.equal(await page.locator('[data-staged-file]').count(), 0);
    return last;
  };

  const overlay = page.locator('[data-wzyrm-part="file-drop"]');
  const palette = page.locator('[data-wzyrm-part="drop-palette"]');
  const notes = page.locator('[data-channel-drop-slug="notes"]');
  const pointer = { x: 745, y: 320 };
  await page.locator('[data-channel-drop-slug="inspo"]').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Add to Favorites' }).click();
  await page.getByRole('region', { name: 'Favorites' }).waitFor();
  await page.locator('main textarea').fill('Still writing');
  await drag('dragEnter', pointer);
  await drag('dragOver', pointer);
  await overlay.getByText(/Hold .+ to choose channel/).waitFor();
  const sidebar = await center(notes);
  await drag('dragOver', sidebar);
  assert.equal(await notes.getAttribute('data-channel-drop-active'), 'true');
  assert.equal(await overlay.count(), 0);
  await drag('drop', sidebar);
  await checkSaved('notes');

  await drag('dragEnter', pointer);
  await drag('dragOver', pointer, true);
  await palette.getByText('Drop 2 files into...').waitFor();
  assert.equal(await palette.locator('[data-palette-channel]').first().getAttribute('data-palette-channel'), 'inspo');
  assert.equal(await overlay.count(), 0);
  const start = await palette.boundingBox();
  assert.ok(start.x > pointer.x && start.x - pointer.x < 30);
  await drag('dragOver', pointer);
  await palette.waitFor({ state: 'hidden' });
  await overlay.waitFor();
  await drag('dragOver', pointer, true);
  const row = palette.locator('[data-palette-channel="audio"]');
  const target = await center(row);
  await drag('dragOver', target, true);
  assert.deepEqual(await palette.boundingBox(), start);
  await drag('drop', target, true);
  await palette.waitFor({ state: 'hidden' });
  const post = await checkSaved('audio');
  await page.getByRole('button', { name: 'Show', exact: true }).click();
  await page.waitForURL('**/#channel/audio');
  await page.locator(`article.item-jump-highlight[data-item-id="${post.id}"]`).waitFor();
  assert.equal(await page.locator('main textarea').inputValue(), '');
  await drag('dragEnter', pointer, true);
  await palette.waitFor();
  await drag('dragOver', pointer);
  await drag('drop', pointer);
  assert.equal(await palette.count(), 0);
  await page.locator('[data-staged-file]').nth(1).waitFor();
  assert.equal(await page.locator('[data-staged-file]').count(), 2);
});

test('an external file dropped on a sidebar thread bypasses the unrelated open draft', async t => {
  const page = await openPage(t);
  const response = await page.request.post('/api/v1/channels/notes/threads', { data: { title: 'Client A' } });
  const thread = await response.json();
  const input = page.locator('main textarea');
  await input.fill('Personal draft');
  const target = '[data-sidebar-thread="' + thread.id + '"]';
  await dropImage(page, target, { type: 'dragover' });
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
  await dropImage(page, target + ' span.truncate');
  const post = await (await saved).json();
  assert.equal(post.thread_id, thread.id);
  assert.equal(post.channel_id, thread.channel_id);
  assert.equal(post.attachments[0].filename, 'cover.png');
  assert.equal(post.body, '');
  assert.equal(await input.inputValue(), 'Personal draft');
  assert.equal(await page.locator('[data-staged-file]').count(), 0);
});

test('internal item moves and outgoing files never start external captures', async t => {
  const page = await openPage(t);
  const item = await (await page.request.post('/api/v1/channels/general/items', { data: { body: 'Refile once' } })).json();
  const article = page.locator(`article[data-item-id="${item.id}"]`);
  const notes = page.locator('[data-channel-drop-slug="notes"]');
  const uploads = [];
  page.on('request', r => {
    if (r.method() === 'POST' && r.url().endsWith('/items')) uploads.push(r.url());
  });
  await article.hover();
  await article.locator('[data-move-item-grip]').dragTo(notes);
  await page.getByText('Moved to #notes', { exact: true }).waitFor();
  await article.waitFor({ state: 'detached' });
  const outgoing = await page.evaluateHandle(() => {
    const data = new DataTransfer();
    data.setData('application/x-wzyrm-attachment', 'internal');
    data.items.add(new File(['outgoing'], 'internal.txt'));
    return data;
  });
  await notes.dispatchEvent('dragover', { dataTransfer: outgoing, altKey: true });
  assert.equal(await page.locator('[data-wzyrm-part="file-drop"], [data-wzyrm-part="drop-palette"]').count(), 0);
  await notes.dispatchEvent('drop', { dataTransfer: outgoing, altKey: true });
  await outgoing.dispose();
  const rows = await (await page.request.get('/api/v1/channels/notes/items')).json();
  assert.ok(rows.some(row => row.id === item.id));
  assert.deepEqual(uploads, []);
  assert.equal(await page.locator('[data-staged-file]').count(), 0);
});

async function stageSplit(page, body, names) {
  const composer = page.locator('main [data-wzyrm-part="composer"]');
  await composer.locator('textarea').fill(body);
  await composer.locator('input[type=file]').setInputFiles(names.map(name => ({
    name, mimeType: 'text/plain', buffer: Buffer.from(name)
  })));
  await composer.getByRole('button', { name: `Split (${names.length} posts)` }).click();
  await composer.getByRole('button', { name: 'Save', exact: true }).click();
}

test('composer retries a partially rejected split without resending the first file', async t => {
  const page = await openPage(t);
  const names = ['partial-a.txt', 'partial-b.txt', 'partial-c.txt'];
  let count = 0;
  await page.route(generalItems, route => ++count === 2
    ? route.fulfill({ status: 503, json: { error: 'storage_offline' } }) : route.continue());
  await stageSplit(page, 'First only #partial', names);
  await page.getByText(/Couldn't save/).waitFor();
  assert.equal(await page.locator('main textarea').inputValue(), '#partial');
  const files = page.locator('[data-staged-file]');
  assert.deepEqual(await files.evaluateAll(tiles => tiles.map(tile => tile.dataset.stagedFile)), names.slice(1));
  assert.equal(await page.getByRole('button', { name: 'Split (2 posts)' }).getAttribute('aria-pressed'), 'true');
  await page.locator('main textarea').press('Enter');
  await page.locator('article').getByText(names[2], { exact: true }).waitFor();
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  const posts = rows.filter(item => names.includes(item.attachments?.[0]?.filename)).reverse();
  assert.deepEqual(posts.map(item => item.attachments[0].filename), names);
  assert.deepEqual(posts.map(item => item.body), ['First only #partial', '#partial', '#partial']);
});

test('a hidden partial split offers the saved post and retries only the failed files', async t => {
  const page = await openPage(t);
  const names = ['accepted.txt', 'refused-1.txt', 'refused-2.txt'];
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Media' }).click();
  let count = 0;
  await page.route(generalItems, route => ++count === 2
    ? route.fulfill({ status: 503, json: { error: 'storage_offline' } }) : route.continue());
  await stageSplit(page, 'Partly saved', names);
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.getByText('Saved to #general · 2 failed').waitFor();
  await toast.getByRole('button', { name: 'Show', exact: true }).waitFor();
  await toast.getByRole('button', { name: 'Retry', exact: true }).click();
  await toast.getByText('Saved to #general', { exact: true }).waitFor();
  await toast.getByRole('button', { name: 'Show', exact: true }).click();
  await page.locator('article.item-jump-highlight').getByText(names[2], { exact: true }).waitFor();
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  const files = rows.flatMap(item => item.attachments || []).map(file => file.filename);
  assert.deepEqual(files.filter(file => names.includes(file)).reverse(), names);
});

test('composer queues the rest of a split in order if the connection drops', async t => {
  const page = await openPage(t);
  const names = ['queued-a.txt', 'queued-b.txt', 'queued-c.txt'];
  await page.route(generalItems, route => route.abort(), { times: 1 });
  await stageSplit(page, 'First queued #offline', names);
  await page.locator('[data-wzyrm-part="action-toast"]').getByText('Waiting to sync').waitFor();
  await page.locator('[data-outbox-trigger]').waitFor();
  assert.equal(await page.locator('[data-item-id^="queued-"]').count(), names.length);
  await page.evaluate(() => dispatchEvent(new Event('online')));
  await page.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  const posts = rows.filter(item => names.includes(item.attachments?.[0]?.filename)).reverse();
  assert.deepEqual(posts.map(item => item.attachments[0].filename), names);
  assert.deepEqual(posts.map(item => item.body), ['First queued #offline', '#offline', '#offline']);
});

test('dragging a WebM voice memo slice advertises the WAV the hub actually exports', async t => {
  const page = await openPage(t, await freshLibrary(t));
  const path = join(home, 'voice-trim.webm');
  execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'sine=duration=1', '-c:a', 'libopus', path],
    { timeout: 5000 });
  const upload = await page.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'voice-trim.webm', mimeType: 'audio/webm', buffer: await readFile(path) } }
  });
  assert.equal(upload.status(), 201);
  const item = await upload.json();
  const file = item.attachments[0];
  assert.equal(file.kind, 'audio');
  const player = page.locator('[data-audio-id="' + file.id + '"]');
  await player.getByRole('button', { name: 'Toggle slice selection' }).click();
  await page.waitForFunction(id => {
    const duration = document.querySelector('[data-audio-id="' + id + '"] audio')?.duration;
    return Number.isFinite(duration) && duration > 0;
  }, file.id);
  const canvas = player.locator('canvas');
  await canvas.scrollIntoViewIfNeeded();
  const { x, y, width } = await canvas.boundingBox();
  await page.mouse.move(x + width * 0.2, y + 10);
  await page.mouse.down();
  await page.mouse.move(x + width * 0.7, y + 10, { steps: 4 });
  await page.mouse.up();
  const payload = await player.getByRole('button', { name: 'Drag Slice' }).evaluate(button => {
    const dataTransfer = new DataTransfer();
    button.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
    button.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    return dataTransfer.getData('DownloadURL');
  });
  const url = new URL(payload.split(':').slice(2).join(':'));
  const response = await page.request.get(url.href);
  assert.equal(response.status(), 200);
  assert.equal((await response.body()).toString('ascii', 8, 12), 'WAVE');
  assert.equal(response.headers()['content-type'], 'audio/wav');
  assert.match(payload, /^audio\/wav:voice-trim_slice\.wav:http/);
  await player.getByRole('button', { name: 'Save Loop' }).click();
  const range = ['start_ms', 'end_ms'].map(key => '00:00.' + url.searchParams.get(key)).join('–');
  const label = 'From voice-trim.webm · ' + range;
  const from = page.getByRole('button', { name: label, exact: true });
  await from.waitFor();
  assert.equal(await from.getAttribute('title'), label);
});

test('enabling media tools preserves the audio selection through dismissal and retry', async t => {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => closeContext(context));
  const wav = renderWav({ left: new Float32Array(24000), sampleRate: 24000 }, defaultPatch(1), 16);
  const upload = await context.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name: 'slice-me.wav', mimeType: 'audio/wav', buffer: Buffer.from(wav) } }
  });
  assert.equal(upload.status(), 201);
  const item = await upload.json();
  t.after(() => fetch(baseURL + '/api/v1/items/' + item.id, { method: 'DELETE' }));
  let attempts = 0;
  await context.route(/\/api\/v1\/(bootstrap|status)(\?|$)/, async route => {
    const response = await route.fetch();
    const json = await response.json();
    (json.status ?? json).hub.ffmpeg_enabled = attempts === 2;
    await route.fulfill({ response, json });
  });
  await context.route('/api/v1/tools/ffmpeg/install', route => ++attempts === 1
    ? route.fulfill({ status: 502, json: { error: 'Try again.' } })
    : route.fulfill({ json: { ok: true, installed: true, managed: true } }));
  const page = await openPage(t, context);
  const id = item.attachments[0].id;
  const player = page.locator(`[data-audio-id="${id}"]`);
  const button = name => player.getByRole('button', { name, exact: true });
  await page.waitForFunction(id => document.querySelector(`[data-audio-id="${id}"] audio`)?.duration > 0, id);
  await button('Toggle slice selection').click();
  await button('Later').click();
  const canvas = player.locator('canvas');
  await canvas.scrollIntoViewIfNeeded();
  const { x, y, width } = await canvas.boundingBox();
  await page.mouse.move(x + width * 0.2, y + 10);
  await page.mouse.down();
  await page.mouse.move(x + width * 0.8, y + 10, { steps: 4 });
  await page.mouse.up();
  const selection = () => player.locator('[data-start-ms]').evaluate(el => [el.dataset.startMs, el.dataset.endMs]);
  const range = await selection();
  await button('Later').click();
  await button('Download trimmed slice').click();
  await button('Later').click();
  const drag = button('Drag Slice');
  assert.equal(await drag.getAttribute('draggable'), 'false');
  await drag.click();
  await button('Enable').click();
  await player.getByRole('alert').filter({ hasText: 'Try again.' }).waitFor();
  assert.deepEqual(await selection(), range);
  await button('Enable').click();
  await player.locator('[data-wzyrm-part="media-tools"]').waitFor({ state: 'hidden' });
  assert.equal(attempts, 2);
  assert.deepEqual(await selection(), range);
  assert.equal(await drag.getAttribute('draggable'), 'true');
});

// Playwright routing disables the HTTP cache. Use a second origin so Chrome also
// enforces v0.2's preflight policy and caches its origin-less media previews.
async function legacyLibraryHub(t) {
  const server = createHttpServer(async (req, res) => {
    const url = new URL(req.url, baseURL);
    if (url.origin !== baseURL || !url.pathname.startsWith('/api/')) return res.writeHead(404).end();
    if (req.headers.origin === baseURL) {
      res.setHeader('Vary', 'Origin');
      res.setHeader('Access-Control-Allow-Origin', baseURL);
      res.setHeader('Access-Control-Allow-Headers', 'Authorization, Content-Type, X-Upload-Offset, X-Device-Name');
      res.setHeader('Access-Control-Allow-Methods', 'GET, POST, PATCH, PUT, DELETE, OPTIONS');
    }
    if (req.method === 'OPTIONS') return res.writeHead(204).end();
    if (['/api/v1/audio', '/api/v1/files'].includes(url.pathname)) {
      return res.writeHead(404, { 'Content-Type': 'application/json' }).end('{"error":"not found"}');
    }
    if (req.method !== 'GET') return res.writeHead(405).end();
    if (url.pathname === '/api/v1/items') url.searchParams.delete('page');
    const upstream = await fetch(url, { headers: req.headers.range ? { Range: req.headers.range } : {} });
    res.statusCode = upstream.status;
    for (const name of ['Content-Type', 'Accept-Ranges', 'Content-Range', 'Cache-Control', 'ETag', 'Last-Modified']) {
      if (upstream.headers.has(name)) res.setHeader(name, upstream.headers.get(name));
    }
    if (['/api/v1/bootstrap', '/api/v1/status'].includes(url.pathname)) {
      const data = await upstream.json();
      (data.status ?? data).hub.version = '0.2.0';
      if (data.server_info) data.server_info.version = '0.2.0';
      return res.end(JSON.stringify(data));
    }
    if (upstream.headers.has('Content-Length')) res.setHeader('Content-Length', upstream.headers.get('Content-Length'));
    if (upstream.body) Readable.fromWeb(upstream.body).pipe(res);
    else res.end();
  }).listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => server.close());
  return 'http://127.0.0.1:' + server.address().port;
}

for (const legacy of [false, true]) {
  test(`Audio and Files load and play on a ${legacy ? 'legacy 0.2.0' : 'current'} hub`, { timeout: 30000 }, async t => {
    const hub = legacy ? await legacyLibraryHub(t) : baseURL;
    const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
    t.after(() => context.close());
    const prefix = legacy ? 'compat-old' : 'compat-current';
    const post = async data => {
      const response = await fetch(baseURL + '/api/v1/channels/audio/items', { method: 'POST', body: data });
      assert.equal(response.status, 201);
      const item = await response.json();
      t.after(() => fetch(baseURL + '/api/v1/items/' + item.id, { method: 'DELETE' }));
      return item;
    };
    const samples = new FormData();
    samples.append('metadata', JSON.stringify({ derived_kind: 'audio_edit' }));
    for (const ext of ['wav', 'mp3', 'm4a', 'flac']) {
      const name = prefix + '_128_Am.' + ext;
      const path = join(home, name);
      try {
        execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'sine=frequency=440:duration=1', path], { timeout: 5000 });
      } catch (err) {
        if (err.code === 'ENOENT') return t.skip('Requires ffmpeg');
        throw err;
      }
      samples.append('files', new Blob([await readFile(path)]), name);
    }
    const { attachments, metadata } = await post(samples);
    assert.equal(metadata.derived_kind, 'audio_edit');
    assert.equal(attachments.length, 4);
    assert.ok(attachments.every(f => f.kind === 'audio'));
    const other = new FormData();
    other.append('files', new Blob(['notes']), prefix + '.txt');
    const [notes] = (await post(other)).attachments;

    await context.addInitScript(hub => {
      localStorage.wzyrm_hub_url = hub;
      localStorage.wzyrm_updates_auto = 'false';
      window.__TAURI__ = { core: { invoke: async command => {
        if (command === 'get_hub_config') return { url: hub, autostart_local: false };
        if (command === 'get_quick_capture_shortcut' || command === 'get_quick_find_shortcut') return '';
        if (command === 'get_host_settings') return { keep_running_in_background: false, launch_at_login: false };
        if (command === 'get_updater_info') return { current_version: '0.4.4', can_install: false };
        return null;
      } } };
    }, hub);
    const indexed = new Set(), types = new Set(), decodes = new Set();
    context.on('request', request => {
      const url = new URL(request.url());
      if (url.origin !== hub) return;
      if (/^\/api\/v1\/(audio|files)$/.test(url.pathname)) indexed.add(url.pathname.split('/').pop());
      if (url.pathname === '/api/v1/items') types.add(url.searchParams.get('type'));
      if (url.searchParams.get('cors') === '1') decodes.add(url.pathname);
    });
    if (legacy) await context.routeWebSocket(/.*/, () => {});
    const page = await openPage(t, context);
    const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
    const views = page.getByRole('navigation', { name: 'Views' });
    if (legacy) {
      await button('Older hub').click();
      await page.getByText(/restart the hub service .*this computer/).waitFor();
      await button('Close settings').click();
    } else {
      assert.equal(await button('Older hub').count(), 0);
      // A waveform-ready event can refresh the list before Retry is visible.
      await page.route('**/api/v1/audio?*', route => route.fulfill({ status: 503, json: { error: 'busy' } }));
    }
    await button('Audio', views).click();
    const status = page.locator('[data-library-status]');
    if (!legacy) {
      const retry = button('Retry', status);
      await retry.waitFor();
      await page.unroute('**/api/v1/audio?*');
      await retry.click();
    }
    await button('Loop').click();
    await page.getByLabel('Search audio').fill(prefix);
    for (const file of attachments) {
      await button('Play ' + file.filename).click();
      await button('Pause ' + file.filename).click();
    }
    assert.equal(await status.getByRole('alert').count(), 0);
    await button('Files', views).click();
    const table = page.getByRole('grid', { name: 'Files' });
    await page.getByLabel('Search filenames').fill(prefix);
    for (const file of [...attachments, notes]) await table.locator(`[data-file-row="${file.id}"]`).waitFor();
    const track = attachments.find(file => file.filename.endsWith('.wav'));
    await button('Preview ' + track.filename, table).click();
    const preview = table.locator(`[data-file-preview="${track.id}"]`);
    await button('Play audio', preview).click();
    await button('Pause audio', preview).click();
    assert.equal(await status.getByRole('alert').count(), 0);
    assert.deepEqual(indexed, new Set(['audio', 'files']));
    if (legacy) {
      assert.ok(types.has('audio') && types.has('file'));
      for (const file of attachments) assert.ok(decodes.has(file.content_url));
    }
  });
}

test('audio content retries recover inline, in Sample Editor and in the audio browser', { timeout: 20000 }, async t => {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const wav = renderWav({ left: new Float32Array(48000), sampleRate: 48000 }, defaultPatch(1));
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const name = 'retry-content.wav';
  const upload = await context.request.post('/api/v1/channels/general/items', {
    multipart: { files: { name, mimeType: 'audio/wav', buffer: Buffer.from(wav) } }
  });
  const { id, attachments: [file] } = await upload.json();
  t.after(() => fetch(baseURL + '/api/v1/items/' + id, { method: 'DELETE' }));
  let unavailable = true;
  await context.route(file.content_url, route => unavailable
    ? route.fulfill({ status: 503, json: { error: 'storage_offline' } })
    : route.continue());
  const page = await openPage(t, context);
  const button = (root, name) => root.getByRole('button', { name, exact: true });
  const retry = async root => {
    await root.getByRole('alert').waitFor();
    unavailable = false;
    await button(root, 'Retry').click();
    await root.getByRole('alert').waitFor({ state: 'detached' });
  };
  const inline = page.locator(`[data-audio-id="${file.id}"]`);
  await button(inline, 'Play audio').click();
  await retry(inline);
  await button(inline, 'Pause audio').click();
  await button(page.getByRole('navigation', { name: 'Views' }), 'Audio').click();
  const audio = page.locator('[data-wzyrm-part="audio-browser"]');
  unavailable = true;
  await button(audio, 'Play ' + name).click();
  await retry(audio);
  await button(audio, 'Pause ' + name).click();
  await page.reload();
  unavailable = true;
  await button(audio, 'Open Sample Editor for ' + name).click();
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  await retry(editor);
  await editor.locator('canvas').waitFor();
});

test('Audio auditions siblings, keeps the dock playing and saves a reversible sample edit', { timeout: 20000 }, async t => {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const sampleRate = 48000, files = ['sampler_loop_128_Am.wav', 'sampler_bass_120_Fm.wav'];
  const body = new FormData();
  for (const [i, name] of files.entries()) {
    const left = Float32Array.from({ length: sampleRate }, (_, n) => 0.5 * Math.sin(2 * Math.PI * (220 + 110 * i) * n / sampleRate));
    const wav = renderWav({ left, right: left.map(x => x / 2), sampleRate }, defaultPatch(1), 16);
    body.append('files', new Blob([wav], { type: 'audio/wav' }), name);
  }
  const upload = await fetch(baseURL + '/api/v1/channels/audio/items', { method: 'POST', body });
  assert.equal(upload.status, 201);
  const source = await upload.json();
  const page = await openPage(t);
  const button = (name, parent = page) => parent.getByRole('button', { name, exact: true });
  const lens = () => button('Audio', page.getByRole('navigation', { name: 'Views' })).click();
  await lens();
  await button('Loop').click();
  const search = page.getByLabel('Search audio');
  await search.fill('sampler_');
  await search.press('ArrowDown');
  await button('Pause ' + files[0]).waitFor();
  await page.keyboard.press('ArrowDown');
  await button('Pause ' + files[1]).waitFor();
  await page.locator('[data-channel-drop-slug="general"]').click();
  const dock = page.locator('[data-wzyrm-part="audio-dock"]');
  await button('Pause preview', dock).waitFor();
  assert.ok((await dock.innerText()).includes(files[1]));
  await button('Open Sample Editor', dock).click();
  const editor = page.locator('[data-wzyrm-part="sample-editor"][data-engine="AudioWorklet"]');
  await editor.locator('canvas').waitFor();
  const adjust = async (name, value) => {
    const input = editor.getByRole('spinbutton', { name, exact: true });
    await input.fill(String(value));
    await input.press('Enter');
  };
  await adjust('Start', 0.125);
  await adjust('End', 0.875);
  await button('Time stretch', editor).click();
  await adjust('Stretch ratio', 150);
  await adjust('Transpose', 12);
  await button('Save region', editor).click();
  await editor.getByLabel('Region name').fill('Main phrase');
  await button('Save region', editor).click();
  await editor.getByText('Main phrase', { exact: true }).waitFor();
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
  await button('Save to #audio', editor).click();
  const derived = await (await saved).json();
  assert.equal(derived.metadata.derived_kind, 'audio_edit');
  assert.equal(derived.metadata.source_attachment_id, source.attachments[1].id);
  assert.equal(derived.metadata.patch.transposeSemitones, 12);
  const bytes = Buffer.from(await (await page.request.get(derived.attachments[0].content_url)).body());
  assert.equal(bytes.toString('ascii', 0, 4), 'RIFF');
  assert.equal(bytes.readUInt16LE(34), 24);
  assert.equal(bytes.length, 44 + sampleRate * 0.75 * 1.5 * 6);
  await button('Show', editor).click();
  await page.locator('article[data-item-id="' + derived.id + '"]').waitFor();
  await page.goBack();
  await editor.waitFor();
  await button('Close Sample Editor').click();
  await lens();
  await page.getByRole('group', { name: files[1], exact: true }).getByText('Main phrase').waitFor();
});

async function uploadStudioPad(filename, tag) {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const sampleRate = 48000;
  const left = Float32Array.from({ length: sampleRate }, (_, i) => 0.6 * Math.sin(Math.PI * 880 * i / sampleRate));
  const body = new FormData();
  if (tag) body.append('tags', tag);
  body.append('files', new Blob([renderWav({ left, sampleRate }, defaultPatch(1))], { type: 'audio/wav' }), filename);
  const source = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body })).json();
  return { source, sampleRate };
}

test('a region removal or late save leaves a newer sample name intact', { timeout: 15000 }, async t => {
  const file = 'unfinished-region.wav';
  const { source } = await uploadStudioPad(file);
  const page = await openPage(t);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Audio', exact: true }).click();
  await page.getByRole('button', { name: 'Open Sample Editor for ' + file }).click();
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  const save = editor.getByRole('button', { name: 'Save region', exact: true });
  const name = editor.getByLabel('Region name');
  await save.click();
  await name.fill('First take');
  await save.click();
  const remove = editor.getByRole('button', { name: 'Remove region First take' });
  await remove.waitFor();
  await save.click();
  await name.fill('Second take');
  await remove.click();
  await remove.waitFor({ state: 'detached' });
  assert.equal(await name.inputValue(), 'Second take');
  const held = Promise.withResolvers();
  await page.route('**/items/' + source.id, r => r.request().method() === 'PATCH' ? held.resolve(r) : r.continue());
  await save.click();
  const route = await held.promise;
  await name.fill('Third take');
  await route.continue();
  await editor.getByText('Second take', { exact: true }).waitFor();
  assert.equal(await name.inputValue(), 'Third take');
});

test('phone Stream keeps both saved cut intervals visible beside Drag Slice for a long filename', async t => {
  const filename = 'North pier rehearsal — microphone number three on the outer breakwater.wav';
  const { source } = await uploadStudioPad(filename);
  const page = await openPage(t);
  await page.setViewportSize({ width: 390, height: 844 });
  for (const [start_ms, end_ms] of [[140, 290], [350, 810]]) {
    const result = await page.request.post('/api/v1/channels/general/items', { data: {
      ref_item_ids: [source.id], ref_relation: 'derived',
      metadata: { derived_kind: 'audio_loop', start_ms, end_ms, source_filename: filename,
        source_item_id: source.id, source_attachment_id: source.attachments[0].id }
    } });
    assert.equal(result.status(), 201);
    const id = (await result.json()).id;
    const row = page.locator('article[data-item-id="' + id + '"] [data-wzyrm-part="provenance"]');
    const range = '00:00.' + start_ms + '–00:00.' + end_ms;
    const label = row.getByRole('button', { name: 'From ' + filename + ' · ' + range, exact: true });
    await label.waitFor();
    const drag = await row.getByRole('button', { name: 'Drag Slice' }).boundingBox();
    const bounds = await label.evaluate((button, text) => {
      const walker = document.createTreeWalker(button, NodeFilter.SHOW_TEXT);
      for (let node; (node = walker.nextNode());) {
        const offset = node.data.indexOf(text);
        if (offset < 0) continue;
        const interval = document.createRange();
        interval.setStart(node, offset);
        interval.setEnd(node, offset + text.length);
        const rect = interval.getBoundingClientRect();
        const box = button.getBoundingClientRect();
        return { visible: rect.width > 0 && rect.left >= box.left && rect.right <= box.right, right: rect.right };
      }
    }, range);
    assert.ok(bounds?.visible && bounds.right <= drag.x && drag.x + drag.width <= 390, range);
  }
});

test('Audio keeps a filtered-out loop identifiable and pausable by mouse and Space', async t => {
  await uploadStudioPad('shore-loop.wav');
  await uploadStudioPad('unrelated-horn.wav');
  const page = await openPage(t);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Audio' }).click();
  const panel = page.locator('[data-wzyrm-part="audio-browser"]');
  const dock = page.locator('[data-wzyrm-part="audio-dock"]');
  const search = panel.getByLabel('Search audio');
  await panel.getByRole('button', { name: 'Loop', exact: true }).click();
  await panel.getByRole('button', { name: 'Play shore-loop.wav' }).click();
  await panel.getByRole('button', { name: 'Pause shore-loop.wav' }).waitFor();
  assert.equal(await dock.count(), 0);
  await search.fill('unrelated-horn');
  await panel.getByRole('button', { name: 'Pause shore-loop.wav' }).waitFor({ state: 'detached' });
  await dock.getByText('shore-loop.wav').waitFor({ timeout: 1600 });
  await search.fill('no matching shore recording');
  const empty = panel.getByText('No matching samples', { exact: true });
  await empty.waitFor();
  for (const width of [390, 1024]) {
    await page.setViewportSize({ width, height: 844 });
    await empty.click();
    await page.keyboard.press('Space');
    await dock.getByRole('button', { name: 'Play preview' }).click();
    await dock.getByRole('button', { name: 'Pause preview' }).waitFor();
  }
  await dock.getByRole('button', { name: 'Pause preview' }).click();
  await search.fill('shore-loop');
  await panel.getByRole('button', { name: 'Play shore-loop.wav' }).waitFor();
  assert.equal(await dock.count(), 0);
});

test('Audio Space acts on the focused button or sample even when another track was auditioned', async t => {
  await uploadStudioPad('keys-first.wav');
  await uploadStudioPad('keys-second.wav');
  const page = await openPage(t);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Audio' }).click();
  const panel = page.locator('[data-wzyrm-part="audio-browser"]');
  const action = name => panel.getByRole('button', { name, exact: true });
  const search = panel.getByLabel('Search audio');
  await search.fill('keys-');
  await search.press('ArrowDown');
  await action('Pause keys-second.wav').waitFor();
  await action('Loop').press('Space');
  assert.equal(await action('Loop').getAttribute('aria-pressed'), 'true');
  await action('Play keys-first.wav').press('Space');
  await action('Pause keys-first.wav').waitFor();
  await panel.getByRole('group', { name: 'keys-second.wav' }).locator('.sample-name').press('Space');
  await action('Pause keys-second.wav').waitFor();
  await page.getByRole('button', { name: 'Settings', exact: true }).press('Space');
  await page.getByRole('dialog', { name: 'Settings' }).waitFor();
});

test('Sample Editor retries a failed AudioWorklet load after reopening and releases module URLs', async t => {
  await uploadStudioPad('Worklet-retry.wav');
  const page = await openPage(t);
  await page.evaluate(() => {
    const original = AudioWorklet.prototype.addModule;
    window.moduleURLs = [];
    AudioWorklet.prototype.addModule = function (url, options) {
      window.moduleURLs.push(url);
      if (window.moduleURLs.length === 1) return Promise.reject(new Error('Temporary worklet failure'));
      return original.call(this, url, options);
    };
  });
  const open = page.getByRole('button', { name: 'Open Sample Editor for Worklet-retry.wav' });
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  const close = editor.getByRole('button', { name: 'Close Sample Editor' });
  await open.click();
  await editor.getByText('Temporary worklet failure').waitFor();
  await close.click();
  await open.click();
  await editor.locator('button.gate:enabled').waitFor({ timeout: 2000 });
  await close.click();
  await open.click();
  await editor.locator('button.gate:enabled').waitFor({ timeout: 2000 });
  await close.click();
  assert.deepEqual(await page.evaluate(() => Promise.all(window.moduleURLs.map(url =>
    fetch(url).then(() => 'live', () => 'released')))), ['released', 'released']);
});

test('Sample Editor Space activates focused controls and still auditions from the waveform', async t => {
  await uploadStudioPad('Gate.wav');
  const page = await openPage(t);
  await page.getByRole('button', { name: 'Open Sample Editor for Gate.wav' }).click();
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  const gate = editor.getByRole('button', { name: /Audition/ });
  await editor.locator('button.gate:enabled').waitFor();
  await editor.locator('[data-handle="start"]').press('Space');
  await editor.getByRole('button', { name: 'Stop sample' }).click();
  await gate.focus();
  await page.keyboard.down('Space');
  assert.equal(await gate.getAttribute('aria-pressed'), 'true');
  await page.keyboard.up('Space');
  assert.equal(await gate.getAttribute('aria-pressed'), 'false');
  await editor.getByRole('button', { name: 'Close Sample Editor' }).press('Space');
  await editor.waitFor({ state: 'detached' });
});

test('Sample Editor keeps keyboard focus on the controls and captures vertical drags beyond a dial', async t => {
  await uploadStudioPad('Encoder.wav');
  const page = await openPage(t);
  const opener = page.getByRole('button', { name: 'Open Sample Editor for Encoder.wav' });
  await opener.press('Enter');
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  const dial = editor.getByRole('slider', { name: 'Transpose slider' });
  const value = editor.getByRole('spinbutton', { name: 'Transpose' });
  await dial.waitFor();
  assert.deepEqual(await editor.evaluate(el => [el.matches(':focus-visible'), getComputedStyle(el).outlineStyle]), [true, 'none']);
  await dial.press('ArrowUp');
  assert.equal(await dial.evaluate(el => getComputedStyle(el).outlineStyle), 'solid');
  assert.equal(Number(await value.inputValue()), 1);
  await value.click();
  await page.keyboard.type('-7');
  await value.press('Escape');
  assert.equal(Number(await value.inputValue()), 1);
  await dial.dblclick();
  const { x, y, width, height } = await dial.boundingBox();
  for (const fine of [false, true]) {
    if (fine) await page.keyboard.down('Shift');
    await page.mouse.move(x + width / 2, y + height / 2);
    await page.mouse.down();
    await page.mouse.move(x + width / 2, y + height / 2 - 48, { steps: 4 });
    await page.mouse.up();
    if (fine) await page.keyboard.up('Shift');
    assert.equal(Number(await value.inputValue()), fine ? 1.3 : 13);
    await dial.dblclick();
    assert.equal(Number(await dial.getAttribute('aria-valuenow')), 0);
  }
  await editor.getByRole('button', { name: 'Time stretch', exact: true }).click();
  const ratio = editor.getByRole('spinbutton', { name: 'Stretch ratio' });
  await ratio.fill('67.5');
  await ratio.press('Enter');
  await editor.getByRole('button', { name: 'Double stretch' }).click();
  assert.equal(Number(await ratio.inputValue()), 135);
  await editor.getByRole('button', { name: 'Halve stretch' }).click();
  assert.equal(Number(await ratio.inputValue()), 67.5);
  await page.keyboard.press('Escape');
  await editor.waitFor({ state: 'detached' });
  assert.ok(await opener.evaluate(el => el === document.activeElement));
});

test('Grain auditions in the worklet and a rename reuses the WAV for drag, download and save', { timeout: 20000 }, async t => {
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const filename = 'Studio Pad.wav';
  const { source, sampleRate } = await uploadStudioPad(filename);
  const page = await openPage(t);
  await page.evaluate(() => {
    const connected = new Set();
    window.connectedSamplers = () => connected.size;
    window.AudioWorkletNode = class extends AudioWorkletNode {
      connect(...args) { connected.add(this); return super.connect(...args); }
      disconnect(...args) { connected.delete(this); return super.disconnect(...args); }
    };
  });
  await page.getByRole('button', { name: 'Open Sample Editor for ' + filename }).click();
  const editor = page.getByRole('dialog', { name: 'Sample Editor' });
  const button = name => editor.getByRole('button', { name, exact: true });
  const control = name => editor.getByRole('spinbutton', { name, exact: true });
  const slider = name => editor.getByRole('slider', { name: name + ' slider' });
  const download = editor.getByRole('link', { name: 'Download WAV' });
  await download.waitFor();
  assert.equal(await download.getAttribute('download'), 'Studio Pad_edit.wav');
  assert.doesNotMatch(await editor.innerText(), /Scroll to zoom/);
  await button('Time stretch').click();
  await button('Double stretch').click();
  const algorithm = editor.getByRole('radiogroup', { name: 'Time stretch algorithm' });
  const grain = algorithm.getByRole('radio', { name: 'Grain' });
  await grain.check();
  assert.ok(await grain.isChecked());
  assert.equal(await control('Cycle').count(), 0);
  assert.equal(Number(await control('Grain size').inputValue()), 65);
  assert.equal(Number(await control('Flux').inputValue()), 25);
  await slider('Grain size').hover();
  await page.mouse.wheel(0, -100);
  await page.waitForFunction(el => el.valueAsNumber === 66, await control('Grain size').elementHandle());
  await slider('Grain size').dblclick();
  assert.equal(Number(await control('Grain size').inputValue()), 65);
  await page.keyboard.down('Shift');
  await page.mouse.wheel(0, 100);
  await page.keyboard.up('Shift');
  await page.waitForFunction(el => el.valueAsNumber === 64.9, await control('Grain size').elementHandle());
  await control('Flux').fill('60');
  await control('Flux').press('Enter');
  await download.waitFor();
  assert.equal(await editor.getAttribute('data-engine'), 'AudioWorklet');
  await button('Play sample').click();
  await editor.locator('.playhead').waitFor();
  await button('Stop sample').click();
  const url = await download.getAttribute('href');
  const name = editor.getByRole('textbox', { name: 'Sample name' });
  await name.click();
  await name.pressSequentially('z l');
  assert.equal(await name.inputValue(), 'z l');
  assert.equal(await button('Loop').getAttribute('aria-pressed'), 'false');
  assert.equal(await button('Play sample').count(), 1);
  await name.press('Escape');
  assert.equal(await name.inputValue(), 'Studio Pad_edit');
  await name.fill('Warm Pad Grain.wav');
  await name.press('Enter');
  assert.equal(await name.inputValue(), 'Warm Pad Grain');
  assert.equal(await download.getAttribute('href'), url);
  assert.equal(await download.getAttribute('download'), 'Warm Pad Grain.wav');
  const drag = await button('Drag WAV').evaluate(el => {
    const dataTransfer = new DataTransfer();
    el.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
    const result = [dataTransfer.files[0].name, dataTransfer.getData('DownloadURL')];
    el.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    return result;
  });
  assert.deepEqual(drag, ['Warm Pad Grain.wav', 'audio/wav:Warm Pad Grain.wav:' + url]);
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && generalItems.test(r.url()));
  await button('Save to #general').click();
  const post = await (await saved).json();
  assert.equal(post.attachments[0].filename, 'Warm Pad Grain.wav');
  assert.equal(post.attachments[0].size_bytes, 44 + 2 * sampleRate * 6);
  assert.equal(post.metadata.derived_kind, 'audio_edit');
  assert.equal(post.metadata.source_attachment_id, source.attachments[0].id);
  assert.equal(post.metadata.source_filename, filename);
  assert.deepEqual(post.metadata.patch.timestretch, {
    ...defaultPatch(1).timestretch, enabled: true, algorithm: 'grain-texture', stretchRatio: 2, grainSizeMs: 64.9, flux: 0.6
  });
  await button('Reset').click();
  assert.equal(await name.inputValue(), 'Warm Pad Grain');
  await control('Cycle').waitFor();
  await algorithm.evaluate(el => {
    for (const id of ['grain-texture', 'akai-s950', 'grain-texture']) {
      el.querySelector('input[value="' + id + '"]').click();
    }
  });
  await download.waitFor();
  assert.equal(await page.evaluate(() => window.connectedSamplers()), 1);
  await button('Close Sample Editor').click();
  await page.waitForFunction(() => window.connectedSamplers() === 0);
});

test('grid video scrubbing covers each tile without stretching when Inspector resizes the sheet', { timeout: 30000 }, async t => {
  const form = new FormData();
  const sizes = ['640x360', '360x640', '480x480', '840x360'];
  try {
    execFileSync('ffprobe', ['-version'], { timeout: 3000 });
    for (const size of sizes) {
      const filename = `grid-${size}.mp4`;
      const path = join(home, filename);
      execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', `testsrc2=s=${size}:r=10:d=2`,
        '-c:v', 'mpeg4', path], { timeout: 10000 });
      form.append('files', new Blob([await readFile(path)], { type: 'video/mp4' }), filename);
    }
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg and ffprobe');
    throw err;
  }
  const upload = await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form });
  assert.equal(upload.status, 201);
  const { id } = await upload.json();
  let files;
  for (let i = 0; i < 100; i++) {
    files = (await (await fetch(baseURL + '/api/v1/items/' + id)).json()).attachments;
    if (files.every(file => file.sprite_frames > 1)) break;
    await delay(100);
  }
  assert.equal(files.filter(file => file.sprite_frames > 1).length, sizes.length);

  const page = await openPage(t);
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const tileFor = file => page.locator(`[data-sheet-cell] [data-attachment-id="${file.id}"]`);
  async function checkFrame(file, pointerX, label) {
    const sprite = tileFor(file).locator('[data-scrub-sprite]');
    await sprite.waitFor();
    const frame = await sprite.evaluate(async (img, { cols, pointerX }) => {
      await img.decode();
      const tile = img.closest('button');
      const box = tile.getBoundingClientRect();
      const strip = img.getBoundingClientRect();
      const index = Math.floor((pointerX - box.x) / box.width * cols);
      const w = strip.width / cols;
      return {
        ratio: w / strip.height, natural: img.naturalWidth / cols / img.naturalHeight,
        dx: strip.x + (index + 0.5) * w - (box.x + box.width / 2),
        dy: strip.y + strip.height / 2 - (box.y + box.height / 2),
        fit: Math.min(w - box.width, strip.height - box.height),
        barOffset: tile.querySelector('.scrub-track div').getBoundingClientRect().right - pointerX
      };
    }, { cols: file.sprite_frames, pointerX });
    const context = `${label}, ${file.filename}, x=${pointerX}: ${JSON.stringify(frame)}`;
    assert.ok(Math.abs(frame.ratio / frame.natural - 1) < 0.01, context);
    assert.ok(Math.abs(frame.fit) < 1 && Math.abs(frame.dx) < 1 && Math.abs(frame.dy) < 1, context);
    assert.ok(Math.abs(frame.barOffset) < 1, context);
  }

  const first = tileFor(files[0]);
  for (const width of [1030, 1680]) {
    await page.setViewportSize({ width, height: 960 });
    for (const layout of ['Justified', 'Square']) {
      await page.getByRole('button', { name: layout, exact: true }).click();
      for (const open of [true, false]) {
        const label = `${width}px ${layout}, inspector=${open}`;
        await first.scrollIntoViewIfNeeded();
        const box = await first.boundingBox();
        const pointerX = box.x + box.width * 0.475;
        await page.mouse.move(pointerX, box.y + box.height / 3);
        await first.locator('[data-scrub-sprite]').waitFor();
        await page.keyboard.press('i');
        await drawer.waitFor({ state: open ? 'visible' : 'detached' });
        await first.scrollIntoViewIfNeeded();
        await checkFrame(files[0], pointerX, label);

        for (const file of files) {
          const tile = tileFor(file);
          await tile.scrollIntoViewIfNeeded();
          const rect = await tile.boundingBox();
          const cols = file.sprite_frames;
          for (const i of [0, Math.floor(cols / 2), cols - 1]) {
            const x = rect.x + rect.width * (i + 0.5) / cols;
            await page.mouse.move(x, rect.y + rect.height / 2);
            await checkFrame(file, x, label);
          }
        }
      }
    }
  }
});

test('the contact sheet keeps a focused photo in place and separates marquee from click', async t => {
  const page = await openPage(t);
  const { post } = await uploadImages(page, Array.from({ length: 18 }, (_, i) => `contact-${i}.png`));
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Media' }).click();
  const images = page.locator(`[data-item-id="${post.id}"] [data-attachment-id]`);
  const focused = images.nth(10);
  await focused.evaluate(el => {
    el.scrollIntoView({ block: 'center' });
    el.focus({ preventScroll: true });
  });
  const center = el => el.evaluate(node => {
    const { x, y, width, height } = node.getBoundingClientRect();
    return [x + width / 2, y + height / 2];
  });
  const [, y] = await center(focused);
  const slider = page.getByRole('slider', { name: 'Thumbnail size' });
  await slider.press('End');
  assert.ok(Math.abs((await center(focused))[1] - y) < 2);
  await page.getByRole('button', { name: 'Justified', exact: true }).click();
  assert.ok(Math.abs((await center(focused))[1] - y) < 2);
  await page.keyboard.press('Home');
  assert.ok(await images.first().evaluate(el => el === document.activeElement));
  assert.equal(await page.locator('[data-wzyrm-part="feed"]').evaluate(el => el.scrollTop), 0);
  await page.mouse.move(...await center(images.first()));
  await page.keyboard.down('Shift');
  await page.mouse.down();
  await page.mouse.move(...await center(images.nth(1)), { steps: 5 });
  await page.locator('[data-sheet-marquee]').waitFor();
  assert.equal(await page.locator('[data-sheet-cell].selected').count(), 2);
  await page.mouse.up();
  await page.keyboard.up('Shift');
  assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
  await page.keyboard.press('Escape');
  await images.first().click();
  await page.locator('[data-wzyrm-part="lightbox"]').waitFor();
});

for (const [view, next, previous] of [['Grid', 'ArrowRight', 'ArrowLeft'], ['Files', 'ArrowDown', 'ArrowUp']]) {
  test(`${view} starts a fresh range after Escape even if Shift stays held`, async t => {
    const page = await openPage(t);
    const { post } = await uploadImages(page, ['range1.png', 'range2.png', 'range3.png', 'range4.png']);
    const grid = view === 'Grid';
    const nav = grid ? page : page.getByRole('navigation', { name: 'Views' });
    await nav.getByRole('button', { name: view, exact: true }).click();
    const rows = page.locator(`[data-item-id="${post.id}"]${grid ? ' [data-attachment-id]' : '[data-file-row]'}`);
    const selected = () => rows.evaluateAll(nodes => nodes.flatMap((el, i) =>
      el.closest('.selected, [aria-selected="true"]') ? [i] : []));
    await rows.nth(3).press('x');
    await rows.first().focus();
    await page.keyboard.down('Shift');
    await page.keyboard.press(next);
    assert.deepEqual(await selected(), [0, 1, 3]);
    await page.keyboard.press('Escape');
    assert.deepEqual(await selected(), []);
    await page.keyboard.press(next);
    assert.deepEqual(await selected(), [1, 2]);
    await page.keyboard.press(previous);
    assert.deepEqual(await selected(), [1]);
    await page.keyboard.up('Shift');
  });
}

test('Files ranges and outbound drags follow the filtered list in natural sort order', async t => {
  const page = await openPage(t);
  for (const name of ['Session 2.xrns', 'Session 10.xrns', 'Notes.txt']) {
    const response = await page.request.post('/api/v1/channels/general/items', {
      multipart: { files: { name, mimeType: 'application/octet-stream', buffer: Buffer.from(name) } }
    });
    assert.equal(response.status(), 201);
  }
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  await page.getByRole('button', { name: /^\.xrns/ }).click();
  const table = page.getByRole('grid', { name: 'Files' });
  await table.getByRole('button', { name: 'Name', exact: true }).click();
  const rows = table.locator('[data-file-row]');
  await rows.first().waitFor();
  assert.deepEqual(await rows.locator('.filename').allTextContents(), ['Session 2.xrns', 'Session 10.xrns']);
  await page.keyboard.press('ArrowDown');
  assert.ok(await rows.first().evaluate(el => el === document.activeElement));
  await rows.first().getByRole('checkbox').click();
  await page.keyboard.press('ArrowDown');
  assert.ok(await rows.last().evaluate(el => el === document.activeElement));
  await page.keyboard.press('ArrowUp');
  await rows.last().click({ modifiers: ['Shift'] });
  assert.equal(await table.locator('[aria-selected="true"]').count(), 2);
  const ids = await rows.first().evaluate(el => {
    const dataTransfer = new DataTransfer();
    el.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
    el.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    return dataTransfer.getData('application/x-wzyrm-attachment').split(',');
  });
  assert.deepEqual(ids, await rows.evaluateAll(nodes => nodes.map(row => row.dataset.fileRow)));
});

test('Transfers keeps a rejected file and its note together across reload and destination changes', async t => {
  const page = await openPage(t);
  const notes = await (await page.request.get('/api/v1/channels/notes')).json();
  const text = 'Take the print specs to the new room';
  const composer = page.locator('main textarea');
  await composer.fill(text);
  await page.locator('main input[type=file]').setInputFiles({
    name: 'margins.txt', mimeType: 'text/plain', buffer: Buffer.from('18 mm')
  });
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
  await composer.press('Enter');
  const trigger = page.locator('[data-outbox-trigger]');
  await trigger.getByText('1 needs attention').waitFor();
  assert.equal(await composer.inputValue(), text);
  assert.equal(await trigger.innerText(), '1 needs attention');
  await page.reload();
  await trigger.click();
  const panel = page.locator('[data-outbox-popover]');
  await panel.getByText('margins.txt').waitFor();
  await panel.getByLabel('Change destination').selectOption(notes.id);
  await panel.getByText(/Destination changed/).waitFor();
  await panel.getByRole('button', { name: 'Retry', exact: true }).click();
  await trigger.waitFor({ state: 'detached' });
  assert.equal(await composer.inputValue(), '');
  const rows = await (await page.request.get('/api/v1/channels/notes/items')).json();
  const saves = rows.filter(row => row.body === text);
  assert.equal(saves.length, 1);
  assert.equal(saves[0].attachments[0].filename, 'margins.txt');
  assert.equal(await (await page.request.get(saves[0].attachments[0].content_url)).text(), '18 mm');
});

test('scrollback preserves grouped rows and a search jump can page in both directions', { timeout: 15000 }, async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const slug = 'scrollback';
  const response = await context.request.post('/api/v1/channels', { data: { name: 'Scrollback', slug } });
  assert.equal(response.status(), 201);
  const records = [];
  for (let i = 1; i <= 150; i++) {
    const body = i === 64 ? 'northboundmarker' : 'Session ' + i;
    const result = await context.request.post('/api/v1/channels/scrollback/items', { data: { body, source_device: 'Recorder' } });
    records.push((await result.json()).id);
  }
  const page = await openPage(t, context);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  const card = i => feed.locator(`article[data-item-id="${records[i - 1]}"]`);
  const jump = page.getByRole('button', { name: 'Jump to latest' });
  await page.locator('[data-channel-drop-slug="scrollback"]').click();
  await assertLatest(feed, 'Session 150');
  assert.equal(await page.locator('[data-feed-count]').innerText(), '150');
  await delay(160);
  const top = await feed.evaluate(el => {
    el.scrollTop = 90;
    return el.querySelectorAll('article')[3].getBoundingClientRect().top;
  });
  await card(1).waitFor();
  await scrollState(feed);
  assert.ok(Math.abs((await card(54).boundingBox()).y - top) <= 1);
  await jump.click();
  await assertLatest(feed, 'Session 150');
  await page.locator('[data-channel-drop-slug="general"]').click();
  const around = page.waitForResponse(r => new URL(r.url()).searchParams.get('around') === records[63]);
  await (await find(page, 'northboundmarker')).press('Enter');
  const result = await (await around).json();
  assert.ok(result.has_older && result.has_newer);
  await card(63).waitFor();
  await card(65).waitFor();
  await jump.waitFor();
  await scrollState(feed);
  await feed.evaluate(el => el.scrollTop = 0);
  await card(1).waitFor();
  await feed.evaluate(el => el.scrollTop = el.scrollHeight);
  await card(150).waitFor();
  assert.deepEqual(await feed.locator('article[data-item-id]').evaluateAll(rows => rows.map(el => el.dataset.itemId)), records);
  await jump.click();
  await assertLatest(feed, 'Session 150');
});

test('Retry all leaves a refused file in Transfers and each routed save can be undone', async t => {
  const page = await openPage(t);
  const rule = await page.request.post('/api/v1/rules', {
    data: { name: 'Proofs', match_contains: 'proofbatch', action_channel_slug: 'notes', action_add_tags: ['proofbatch', 'review'] }
  });
  assert.ok(rule.ok());
  const names = ['refused.txt', 'second-proof.txt', 'third-proof.txt'];
  await page.route(generalItems, route => route.fulfill({ status: 503, json: { error: 'Busy' } }), { times: 1 });
  await stageSplit(page, 'Print run #proofbatch', names);
  await page.locator('[data-outbox-trigger]').click();
  const panel = page.locator('[data-outbox-popover]');
  await panel.getByText(names[2], { exact: true }).waitFor();
  await page.route(generalItems, route => route.fulfill({ status: 403, json: { error: 'Destination is read-only' } }), { times: 1 });
  await panel.getByRole('button', { name: 'Retry all' }).click();
  await panel.getByText('Destination is read-only').waitFor();
  assert.equal(await panel.locator('[data-outbox-item]').count(), 1);
  await panel.getByText(names[0], { exact: true }).waitFor();
  await panel.getByRole('button', { name: 'Close transfers' }).click();
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.getByText(/Applied Proofs/).waitFor();
  await toast.getByRole('button', { name: 'Undo' }).click();
  const returned = page.locator('main article:not([data-item-id^="queued-"])');
  await returned.getByText(names[2], { exact: true }).waitFor();
  await toast.getByText('Undone').waitFor();
  await page.locator('[data-wzyrm-part="header"] h1').click();
  await page.keyboard.press('Control+z');
  await returned.getByText(names[1], { exact: true }).waitFor();
  const rows = await (await page.request.get('/api/v1/channels/general/items')).json();
  const saved = rows.filter(item => names.includes(item.attachments?.[0]?.filename));
  assert.deepEqual(saved.map(post => post.attachments[0].filename).sort(), names.slice(1));
  for (const post of saved) assert.deepEqual(post.tags.map(tag => tag.name), ['proofbatch']);
});

test('an inherited hub pin has an explicit channel action and an independent device download', async t => {
  const page = await openPage(t);
  const hostName = (await (await page.request.get('/api/v1/status')).json()).hub.host_name;
  const host = hostName === 'wzyrm Hub' ? 'hub' : hostName;
  const created = await page.request.post('/api/v1/channels', { data: { name: 'Studio work', slug: 'studio-work' } });
  const channel = await created.json();
  const buffer = await (await page.request.get('/icon-512.png')).body();
  const upload = await page.request.post('/api/v1/channels/' + channel.id + '/items', {
    multipart: { files: { name: 'studio.png', mimeType: 'image/png', buffer } }
  });
  assert.equal(upload.status(), 201);
  const row = page.locator('[data-channel-drop-slug="studio-work"]');
  await row.click();
  const image = page.getByAltText('studio.png', { exact: true });
  const action = name => page.getByRole('menuitem', { name, exact: true });
  await image.click({ button: 'right' });
  await action('Download to this device').waitFor();
  await action('Keep on ' + host).waitFor();
  await page.keyboard.press('Escape');
  await row.click({ button: 'right' });
  await action('Keep on ' + host).click();
  await page.getByText('Kept on ' + host, { exact: true }).first().waitFor();
  await image.click({ button: 'right' });
  await action('Managed by #Studio work').waitFor();
  await action('Inspect').click();
  const inspector = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const manage = inspector.getByRole('button', { name: 'Managed by #Studio work', exact: true });
  await inspector.getByText('Kept on ' + host, { exact: true }).waitFor();
  await manage.click();
  const stop = action('Stop keeping #Studio work on ' + host);
  await stop.waitFor();
  await page.keyboard.press('Escape');
  const hasPin = async () => (await (await page.request.get('/api/v1/offline-pins')).json()).pins
    .some(pin => pin.target_kind === 'channel' && pin.target_id === channel.id);
  assert.equal(await hasPin(), true);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Settings' });
  await settings.getByRole('button', { name: 'Storage', exact: true }).click();
  await settings.getByText(host + ' (including offline copies)', { exact: true }).waitFor();
  await settings.getByRole('button', { name: 'Close settings' }).click();
  await manage.click();
  await stop.click();
  await inspector.getByRole('button', { name: 'Keep on ' + host, exact: true }).waitFor();
  assert.equal(await hasPin(), false);
});

test('routing rule writes outrun stale lists, preserve new drafts and report failed removal', async t => {
  const page = await openPage(t);
  const past = Promise.withResolvers(), send = Promise.withResolvers();
  let creates = 0;
  await page.route('**/api/v1/rules', async route => {
    if (route.request().method() === 'GET') {
      const response = await route.fetch();
      past.resolve(() => route.fulfill({ response }));
    } else {
      creates++;
      await send.promise;
      await route.continue();
    }
  });
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Settings' });
  await settings.getByRole('button', { name: 'Rules', exact: true }).click();
  const name = settings.getByPlaceholder(/^Rule name/);
  const text = settings.getByPlaceholder(/^Text contains/);
  const tags = settings.getByPlaceholder(/^Add tags/);
  await name.fill('Keep quotes');
  await text.fill('lake');
  await tags.fill('atlas');
  await tags.press('Enter');
  await tags.press('Enter');
  await name.fill('Next rule');
  await text.fill('mountain');
  await tags.fill('journey');
  send.resolve();
  const remove = settings.getByRole('button', { name: 'Delete rule Keep quotes' });
  await remove.waitFor();
  await (await past.promise)();
  await settings.getByRole('button', { name: 'Create Rule' }).waitFor();
  assert.equal(creates, 1);
  assert.deepEqual(await Promise.all([name, text, tags].map(el => el.inputValue())), ['Next rule', 'mountain', 'journey']);
  await page.route('**/api/v1/rules/*', route => route.fulfill({ status: 503 }), { times: 1 });
  await remove.click();
  await settings.getByRole('alert').filter({ hasText: 'Routing may still be active' }).waitFor();
  await remove.click();
  await remove.waitFor({ state: 'detached' });
});

test('Settings refuses to save a routing rule that would never match', async t => {
  const page = await openPage(t);
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Settings' });
  await settings.getByRole('button', { name: 'Rules', exact: true }).click();
  await settings.getByPlaceholder(/^Rule name/).fill('Unroutable');
  await settings.getByLabel('Route to channel').selectOption('audio');
  await settings.getByRole('button', { name: 'Create Rule' }).click();
  await settings.getByText(/at least one condition/).waitFor({ timeout: 1500 });
  assert.ok(!(await (await page.request.get('/api/v1/rules')).json()).some(rule => rule.name === 'Unroutable'));
});

async function openTestShare(t, title, ttl = 3600) {
  const page = await openPage(t);
  const post = await save(page, title);
  const result = await page.request.post('/api/v1/shares', { data: { title, item_ids: [post.id], ttl_sec: ttl } });
  assert.equal(result.status(), 201);
  const share = await result.json();
  const path = '/api/v1/shares/' + share.id;
  t.after(() => fetch(baseURL + path, { method: 'DELETE' }));
  return { page, path, share, settings: page.getByRole('dialog', { name: 'Settings' }) };
}

test('Settings distinguishes an unavailable share list from an empty one', async t => {
  const { page, settings } = await openTestShare(t, 'View the cut');
  await page.route('**/api/v1/shares', route => route.fulfill({ status: 503 }), { times: 1 });
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await settings.getByRole('button', { name: 'Tokens & Shares' }).click();
  await settings.getByRole('alert').filter({ hasText: /load share links/ }).waitFor({ timeout: 1500 });
  assert.equal(await settings.getByText('No active share links.').count(), 0);
  await settings.getByRole('button', { name: 'Retry' }).click();
  await settings.getByText('View the cut', { exact: false }).waitFor();
});

test('Settings reports a failed share revocation and lets the user retry', async t => {
  const { page, path, share, settings } = await openTestShare(t, 'Review cut');
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await settings.getByRole('button', { name: 'Tokens & Shares' }).click();
  const row = settings.getByText('Review cut', { exact: false });
  await row.waitFor();
  await page.route('**' + path, route => route.fulfill({ status: 503 }), { times: 1 });
  const revoke = settings.getByRole('button', { name: 'Revoke', exact: true }).first();
  await revoke.click();
  await settings.getByRole('alert').filter({ hasText: /revoke/ }).waitFor();
  assert.equal((await page.request.get('/s/' + share.token)).status(), 200);
  await revoke.click();
  await row.waitFor({ state: 'detached' });
  assert.equal((await page.request.get('/s/' + share.token)).status(), 410);
});

test('Settings revisits active shares after another client revokes a link', async t => {
  const { page, settings, share, path } = await openTestShare(t, 'Other window review');
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.setViewportSize({ width: 390, height: 844 });
  const tab = settings.getByRole('button', { name: 'Tokens & Shares' });
  await tab.click();
  const row = settings.getByText('Other window review', { exact: false });
  await row.waitFor();
  assert.ok((await page.request.delete(path)).ok());
  assert.equal((await page.request.get('/s/' + share.token)).status(), 410);
  await settings.getByRole('button', { name: 'Backups', exact: true }).click();
  await settings.getByRole('button', { name: 'Storage', exact: true }).click();
  await tab.click();
  await settings.getByText('No active share links.').waitFor({ timeout: 2000 });
  assert.equal(await row.count(), 0);
});

test('Settings removes an expired share while the list stays open', async t => {
  const { page, settings } = await openTestShare(t, 'Short review', 60);
  await page.clock.install();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await settings.getByRole('button', { name: 'Tokens & Shares' }).click();
  const row = settings.getByText('Short review', { exact: false });
  await row.waitFor();
  await page.clock.fastForward(61000);
  assert.equal(await row.count(), 0);
});

test('public shares play PCM AIFF and distinguish long filenames without changing downloads', async t => {
  const page = await openPage(t);
  const path = join(home, 'shared-stem.aiff');
  execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-f', 'lavfi', '-i', 'sine=duration=1', path], { timeout: 5000 });
  const audio = await readFile(path);
  const prefix = 'North pier rehearsal — mic B take 015 — intermediate reference 2026-';
  const names = [prefix + '330.aiff', prefix + '220.pdf', 'Session' + 'draft'.repeat(28) + '.mid'];
  const data = new FormData();
  for (const name of names) {
    data.append('files', new Blob([name === names[0] ? audio : name]), name);
  }
  const post = await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.equal(post.status, 201);
  const ids = (await post.json()).attachments.map(file => file.id);
  const response = await page.request.post('/api/v1/shares', { data: { attachment_ids: ids } });
  const share = await response.json();
  t.after(() => fetch(baseURL + '/api/v1/shares/' + share.id, { method: 'DELETE' }));
  await page.goto('/s/' + share.token);
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 844 });
    for (const name of names) {
      const label = page.locator('.att-name').filter({ hasText: name });
      assert.ok(await label.evaluate(el => el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight), name);
      await page.getByRole('link', { name: 'Download ' + name, exact: true }).waitFor();
    }
    assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  }
  const player = page.locator('audio');
  await player.evaluate(el => el.play());
  await page.waitForFunction(() => document.querySelector('audio').currentTime > 0);
  const link = page.getByRole('link', { name: 'Download ' + names[0], exact: true });
  const download = await page.request.get(await link.getAttribute('href'));
  assert.ok((await download.body()).equals(audio));
});

test('Quick Find shows remaining Tab Dump counts after partial and complete extraction', async t => {
  const page = await openPage(t);
  const title = 'Seafloor reference brief';
  const created = await page.request.post('/api/v1/channels/general/tab-dumps', {
    data: { title, tabs: [1, 2, 3].map(n => ({ url: baseURL + '/seafloor/' + n, title: 'Survey ' + n })) }
  });
  const { item } = await created.json();
  const detail = async () => (await page.request.get('/api/v1/tab-dumps/' + item.id)).json();
  for (const remaining of [2, 0]) {
    const { tabs } = await detail();
    const moved = await page.request.post('/api/v1/items/batch', { data: {
      item_ids: tabs.slice(remaining).map(tab => tab.id), action: 'move', channel_slug: 'notes', clear_thread: true
    } });
    assert.ok(moved.ok());
    assert.equal((await detail()).stats.unfiled, remaining);
    const input = await find(page, title);
    const count = page.locator('[data-wzyrm-part="asset-preview"] .meta').filter({ hasText: 'Tab dump' }).locator('span');
    await count.waitFor();
    assert.equal(await count.textContent(), remaining + ' of 3 tabs');
    await input.press('Escape');
  }
});

test('Inspector, Around Time and Semantic Grid agree on remaining Tab Dump counts', async t => {
  const page = await openPage(t);
  const title = 'Estuary field records';
  const created = await page.request.post('/api/v1/channels/general/tab-dumps', {
    data: { title, tabs: [1, 2, 3].map(n => ({ url: baseURL + '/estuary/' + n, title: 'Field log ' + n })) }
  });
  const { item } = await created.json();
  for (const remaining of [2, 0]) {
    const { tabs } = await (await page.request.get('/api/v1/tab-dumps/' + item.id)).json();
    const moved = await page.request.post('/api/v1/items/batch', { data: {
      item_ids: tabs.slice(remaining).map(tab => tab.id), action: 'move', channel_slug: 'notes', clear_thread: true
    } });
    assert.ok(moved.ok());
    await page.reload();
    const card = page.locator('main article[data-item-id="' + item.id + '"]');
    await cardAction(page, card, 'Inspect');
    const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
    await drawer.getByText(title, { exact: true }).first().waitFor();
    const inspector = await drawer.getByText(/^\d+ (of \d+ )?tabs$/).textContent();
    await drawer.getByRole('button', { name: 'Close inspector' }).click();
    const input = await find(page, title);
    await input.press('ControlOrMeta+j');
    await page.getByRole('menuitem', { name: 'Saved around this time' }).click();
    const anchor = page.locator('[data-around-id="' + item.id + '"][data-anchor="true"]');
    const anchorCount = anchor.getByText(/^Tab dump ·/);
    const around = await anchorCount.textContent();
    await page.setViewportSize({ width: 390, height: 844 });
    assert.ok(await anchorCount.evaluate(el => el.clientWidth > 0 && el.scrollWidth <= el.clientWidth), 'phone anchor fits');
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.keyboard.press('Escape');
    await input.press('Escape');
    await page.locator('.view-switch [data-view-mode="semantic"]').click();
    const cell = page.locator('[data-semantic-cell="' + item.id + '"]');
    const badge = await cell.locator('.sg-badge-mono').textContent();
    const label = remaining + ' of 3 tabs';
    assert.deepEqual({ inspector, around, badge }, { inspector: label, around: 'Tab dump · ' + label, badge: remaining + '/3' });
    await page.locator('.view-switch [data-view-mode="grid"]').click();
    const tile = page.locator('[data-tab-dump-tile="' + item.id + '"]');
    await tile.getByText(remaining + '/3 tabs').waitFor();
    await page.locator('.view-switch [data-view-mode="stream"]').click();
  }
});

test('Tab Dump Back from Everything Grid does not promise a return to its source channel', async t => {
  const page = await openPage(t);
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', {
    data: { title: 'Dock studies', tabs: [{ url: baseURL + '/dock/1', title: 'Pier' }] }
  });
  const { item } = await result.json();
  await page.getByRole('button', { name: 'Everything', exact: true }).click();
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const tile = page.locator('[data-tab-dump-tile="' + item.id + '"]');
  for (const width of [1024, 390]) {
    await page.setViewportSize({ width, height: 700 });
    await tile.click();
    await page.locator('[data-wzyrm-part="header"] h1').filter({ hasText: 'Dock studies' }).waitFor();
    const back = page.locator('[data-wzyrm-part="header"]').getByRole('button', { name: /^Back/ });
    assert.equal(await back.getAttribute('aria-label'), 'Back');
    assert.equal(await back.getAttribute('title'), 'Back');
    assert.doesNotMatch(await back.textContent(), /general/);
    await back.click();
    await tile.waitFor();
    await page.waitForURL('**/#lens/everything');
  }
});

test('Tab Dump exposes touch actions before the first tap and Undo restores the tab', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', hasTouch: true });
  t.after(() => context.close());
  const page = await openPage(t, context);
  const tabs = ['Coast', 'Forest'].map((title, i) => ({ title, url: baseURL + '/touch/' + i }));
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', { data: { title: 'Touch test', tabs } });
  const { item } = await result.json();
  await page.locator(`article[data-item-id="${item.id}"]`).press('Enter');
  const remove = page.getByRole('button', { name: 'Delete Coast' });
  for (const width of [390, 720, 1024]) {
    await page.setViewportSize({ width, height: 750 });
    await remove.waitFor();
    assert.ok(await remove.evaluate(button => {
      const rect = button.getBoundingClientRect();
      const hit = document.elementFromPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
      return button.checkVisibility({ opacityProperty: true }) && button.contains(hit);
    }), String(width));
  }
  await remove.tap();
  await remove.waitFor({ state: 'detached' });
  await page.getByRole('button', { name: 'Undo', exact: true }).tap();
  await remove.waitFor();
});

test('Tab Dump filters canonically equivalent titles without losing the selected tab', async t => {
  const page = await openPage(t);
  const tabs = [{ url: baseURL + '/field', title: 'Café' }, { url: baseURL + '/garden', title: 'Garden' }];
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', { data: { title: 'Locations', tabs } });
  const { item } = await result.json();
  await page.locator(`article[data-item-id="${item.id}"]`).press('Enter');
  await page.getByRole('button', { name: 'Select Café', exact: true }).click();
  const selected = page.getByRole('button', { name: 'Deselect Café', exact: true });
  await selected.waitFor();
  await page.getByLabel('Filter tabs').fill('CAFÉ'.normalize('NFD'));
  assert.equal(await page.getByRole('button', { name: 'Select Garden', exact: true }).count(), 0);
  assert.ok(await selected.isVisible());
});

test('Back restores the live Tab Dump filter, grid, grouping, selection, destination and scroll', async t => {
  const page = await openPage(t);
  const tabs = Array.from({ length: 24 }, (_, i) => ({
    url: baseURL + '/research/' + i, title: i ? 'Study ' + i : 'Unrelated'
  }));
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', { data: { title: 'Research', tabs } });
  const { item } = await result.json();
  await page.locator(`article[data-item-id="${item.id}"]`).press('Enter');
  const filter = page.getByLabel('Filter tabs');
  const action = name => page.getByRole('button', { name, exact: true });
  await filter.fill('Study');
  await action('By Site').click();
  await action('Grid').click();
  await action('Select Study 1').click();
  await action('Select Study 2').click();
  const destination = page.getByLabel('Destination channel');
  await destination.selectOption({ label: '#notes' });
  const list = page.locator('.dump > .overflow-y-auto');
  await list.evaluate(el => el.scrollTop = 200);
  const snapshot = () => page.locator('.dump').evaluate(el => ({
    filter: el.querySelector('[aria-label="Filter tabs"]').value,
    selected: Array.from(el.querySelectorAll('[aria-label^="Deselect Study"]'), b => b.ariaLabel),
    destination: el.querySelector('[aria-label="Destination channel"]')?.value,
    grouped: !!el.querySelector('[aria-label^="Select all in "]'),
    grid: !!el.querySelector('[aria-label="Open Study 1 in browser"]'),
    top: el.querySelector(':scope > .overflow-y-auto').scrollTop
  }));
  const before = await snapshot();
  assert.ok(before.grouped && before.grid && before.top > 0 && before.selected.length === 2);
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.locator('main textarea').waitFor();
  await page.goBack();
  await action('Select Study 3').waitFor();
  assert.deepEqual(await snapshot(), before);
  await action('Clear selection').click();
  await page.goForward();
  await page.locator('main textarea').waitFor();
  await page.goBack();
  await action('Select Study 1').waitFor();
  assert.equal(await filter.inputValue(), 'Study');
  assert.equal(await destination.count(), 0);
});

test('long channel names keep both Tab Dump extraction controls reachable on a phone', async t => {
  const page = await openPage(t);
  const created = await page.request.post('/api/v1/channels', {
    data: { name: 'instruments-and-production-samples-project-oktoberfest' }
  });
  const channel = await created.json();
  t.after(() => fetch(baseURL + '/api/v1/channels/' + channel.id, { method: 'DELETE' }));
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', {
    data: { tabs: [{ url: baseURL + '/notes/1', title: 'Recording' }, { url: baseURL + '/notes/2', title: 'Mix' }] }
  });
  const { item } = await result.json();
  await page.locator(`article[data-item-id="${item.id}"]`).press('Enter');
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole('button', { name: 'By Site' }).click();
  await page.getByRole('button', { name: 'Select Recording', exact: true }).click();
  const destination = page.getByLabel('Destination channel');
  await destination.selectOption(channel.id);
  const extract = page.getByRole('button', { name: 'Extract', exact: true });
  for (const control of [extract, destination, page.getByRole('combobox', { name: /^Extract .* to channel$/ })]) {
    const box = await control.boundingBox();
    assert.ok(box.width > 0 && box.x >= 0 && box.x + box.width <= 390);
  }
  await extract.click();
  await page.getByRole('button', { name: 'Deselect Recording' }).waitFor({ state: 'detached' });
  const extracted = await (await page.request.get('/api/v1/channels/' + channel.id + '/items')).json();
  assert.equal(extracted.length, 1);
});

test('a tapped Move submenu fits a short screen and Escape returns to its own trigger', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', hasTouch: true });
  t.after(() => context.close());
  const channels = [];
  for (let i = 0; i < 10; ++i) {
    const response = await context.request.post('/api/v1/channels', { data: { name: 'menu-target-' + i } });
    channels.push((await response.json()).id);
  }
  t.after(async () => {
    for (const id of channels) await fetch(baseURL + '/api/v1/channels/' + id, { method: 'DELETE' });
  });
  const page = await openPage(t, context);
  const note = await save(page, 'Move by touch');
  await page.setViewportSize({ width: 640, height: 240 });
  await page.locator(`article[data-item-id="${note.id}"]`).click({ button: 'right' });
  const move = page.getByRole('menuitem', { name: /^Move to/ });
  await move.waitFor();
  await page.keyboard.press('End');
  await move.tap();
  const submenu = page.locator('[data-wzyrm-context-submenu]');
  await submenu.waitFor();
  await page.keyboard.press('End');
  const visible = await submenu.evaluate(el => {
    const row = document.activeElement;
    return el.contains(row) && row.getBoundingClientRect().bottom <= innerHeight;
  });
  await page.keyboard.press('Escape');
  await submenu.waitFor({ state: 'detached' });
  const focused = await move.evaluate(el => el === document.activeElement);
  assert.deepEqual({ visible, focused }, { visible: true, focused: true });
});

test('a file menu separates individual actions from changes to the whole post', async t => {
  const page = await openPage(t);
  const { card, post } = await uploadImages(page, ['a.png', 'b.png', 'c.png', 'd.png']);
  const file = card.getByAltText('b.png', { exact: true });
  await file.click({ button: 'right' });
  const action = name => page.getByRole('menuitem', { name, exact: true });
  for (const label of [
    'Remove this file', 'Copy this image', 'Share this file', 'Move entire post (4 files)',
    'Archive entire post', 'Delete entire post (4 files)', 'Download to this device'
  ]) await action(label).waitFor();
  const pinned = page.waitForResponse(r => r.url().includes('/items/' + post.id) && r.request().method() === 'PATCH');
  await action('Pin entire post').click();
  await pinned;
  await card.getByRole('button', { name: 'Unpin entire post' }).waitFor({ state: 'attached' });
  await file.click({ button: 'right' });
  await action('Unpin entire post').waitFor();
});

test('Undo stays with Settings until it closes and preserves the deleted post for workspace Undo', async t => {
  const page = await openPage(t);
  const note = await save(page, 'Recover only from the workspace');
  const card = page.locator(`main article[data-item-id="${note.id}"]`);
  await card.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Delete entire post', exact: true }).click();
  await card.waitFor({ state: 'detached' });
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const close = page.getByRole('button', { name: 'Close settings' });
  await close.focus();
  const unhandled = await close.evaluate(el => el.dispatchEvent(new KeyboardEvent('keydown', {
    key: 'z', ctrlKey: true, bubbles: true, cancelable: true
  })));
  assert.ok(unhandled);
  await page.keyboard.press('Escape');
  await close.waitFor({ state: 'detached' });
  assert.equal(await card.count(), 0);
  await page.keyboard.press('Control+z');
  await card.waitFor();
});

test('Trash cancel and Escape restore the original row action', async t => {
  const page = await openPage(t);
  const item = await save(page, 'Trash focus target');
  await page.request.delete('/api/v1/items/' + item.id);
  await page.getByRole('button', { name: /Recently Deleted/ }).first().click();
  const dialog = page.getByRole('dialog', { name: 'Recently Deleted' });
  const remove = dialog.getByRole('listitem').filter({ hasText: item.body }).getByRole('button', { name: 'Delete permanently' });
  for (const key of ['Escape', 'Enter']) {
    await remove.press('Enter');
    await dialog.getByRole('button', { name: 'Cancel' }).press(key);
    await remove.and(page.locator(':focus')).waitFor();
  }
});

test('a date range survives moving the utility rail into More', async t => {
  const page = await openPage(t);
  await page.locator('[data-date-filter-trigger]').click();
  const picker = page.getByRole('dialog', { name: 'Date filter' });
  await picker.getByRole('button', { name: 'Range' }).click();
  const from = picker.getByLabel('From');
  await from.fill('2026-11-23');
  await page.setViewportSize({ width: 390, height: 780 });
  await page.locator('[data-utility-overflow]').waitFor();
  assert.equal(await from.inputValue(), '2026-11-23');
  assert.ok(await from.evaluate(el => el === document.activeElement));
});

test('backup review keeps keyboard focus through failure, success and recalculation', async t => {
  const page = await openPage(t);
  let reviews = 0;
  await page.route('**/api/v1/backups/review', route => ++reviews === 1
    ? route.fulfill({ status: 503 })
    : route.fulfill({ json: { library_name: 'Test', items: 1, managed: 0, managed_bytes: 0, estimated_bytes: 1,
        linked: 0, linked_bytes: 0, linked_unavailable: 0 } }));
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await page.getByRole('button', { name: 'Backups', exact: true }).click();
  await page.getByRole('button', { name: /Choose a folder/ }).click();
  const input = page.locator('[data-backup-dest-input]');
  await input.fill('/tmp/test');
  await input.press('Enter');
  await page.locator('.backups [role=alert]').waitFor();
  await input.and(page.locator(':focus')).waitFor();
  await input.press('Enter');
  await page.getByText('Review your backup', { exact: true }).and(page.locator(':focus')).waitFor();
  const linked = page.getByRole('checkbox', { name: /Include linked originals/ });
  await page.keyboard.press('Tab');
  assert.ok(await linked.evaluate(el => el === document.activeElement));
  await linked.press('Space');
  await linked.and(page.locator(':focus')).waitFor();
  assert.equal(reviews, 3);
});

test('Trash distinguishes single-file posts sharing a caption in the list and confirmation', async t => {
  const page = await openPage(t);
  const names = ['Cyan proof.psd', 'Observations from the northern harbour on a very clear day.pdf'];
  for (const name of names) {
    const response = await page.request.post('/api/v1/channels/general/items', {
      multipart: { body: 'Same caption', files: { name, mimeType: 'application/octet-stream', buffer: Buffer.from(name) } }
    });
    assert.equal(response.status(), 201);
    assert.ok((await page.request.delete('/api/v1/items/' + (await response.json()).id)).ok());
  }
  await page.getByRole('button', { name: /Recently Deleted/ }).click();
  const trash = page.getByRole('dialog', { name: 'Recently Deleted' });
  await trash.getByRole('listitem').filter({ hasText: 'Same caption' }).nth(1).waitFor();
  for (const width of [1280, 390]) {
    await page.setViewportSize({ width, height: 844 });
    for (const name of names) {
      const entry = trash.getByRole('listitem').filter({ hasText: name });
      assert.equal(await entry.count(), 1, name);
      await entry.getByRole('button', { name: 'Delete permanently' }).click();
      const prompt = trash.locator('footer span');
      assert.ok((await prompt.innerText()).includes(name));
      assert.ok(await prompt.evaluate(el => el.scrollWidth <= el.clientWidth));
      await trash.getByRole('button', { name: 'Cancel' }).click();
    }
  }
});

test('a delayed Undo cannot restore a later deletion of a revised post', { timeout: 12000 }, async t => {
  const page = await openPage(t);
  const note = await save(page, 'Original deletion');
  const path = '/api/v1/items/' + note.id;
  const card = page.locator(`main article[data-item-id="${note.id}"]`);
  const undo = page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Undo' });
  await card.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Delete entire post', exact: true }).click();
  const pending = Promise.withResolvers();
  await page.route('**' + path + '/restore*', route => pending.resolve(route), { times: 1 });
  await undo.click();
  const held = await pending.promise;
  assert.ok((await page.request.post(path + '/restore')).ok());
  assert.ok((await page.request.patch(path, { data: { body: 'Revised deletion' } })).ok());
  assert.ok((await page.request.delete(path)).ok());
  await held.continue();
  assert.equal((await held.request().response()).status(), 409);
  const trash = await (await page.request.get('/api/v1/trash')).json();
  assert.equal(trash.items.find(item => item.id === note.id)?.body, 'Revised deletion');
  await page.getByText(/This deletion changed/).waitFor();
});

test('Trash dismisses a permanent deletion when a second window restores its target', async t => {
  const owner = await openPage(t);
  const peer = await openPage(t);
  for (const body of ['Keep this recording', 'Discarded rough cut']) {
    const post = await save(owner, body);
    assert.ok((await owner.request.delete('/api/v1/items/' + post.id)).ok());
  }
  for (const page of [owner, peer]) await page.getByRole('button', { name: /Recently Deleted/ }).click();
  const dialog = page => page.getByRole('dialog', { name: 'Recently Deleted' });
  const target = page => dialog(page).getByRole('listitem').filter({ hasText: 'Discarded rough cut' });
  await target(owner).getByRole('button', { name: 'Delete permanently' }).click();
  await dialog(owner).getByRole('button', { name: 'Cancel' }).waitFor();
  await target(peer).getByRole('button', { name: 'Restore' }).click();
  await target(owner).waitFor({ state: 'detached' });
  assert.equal(await dialog(owner).getByRole('button', { name: 'Cancel' }).count(), 0);
  const remaining = dialog(owner).getByRole('listitem').filter({ hasText: 'Keep this recording' });
  assert.ok(await remaining.getByRole('button', { name: 'Restore' }).isEnabled());
});

test('removing one file and deleting a post can be reversed by Undo or Recently Deleted', async t => {
  const page = await openPage(t);
  const note = await save(page, 'A note to recover');
  const noteCard = page.locator(`main article[data-item-id="${note.id}"]`);
  const names = ['left-proof.png', 'middle-proof.png', 'right-proof.png'];
  const { card, post } = await uploadImages(page, names);
  const middle = card.getByAltText(names[1], { exact: true });
  const undo = page.locator('[data-wzyrm-part="action-toast"]').getByRole('button', { name: 'Undo' });
  for (const viaTrash of [false, true]) {
    await middle.click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Remove this file', exact: true }).click();
    await middle.waitFor({ state: 'detached' });
    const item = await (await page.request.get('/api/v1/items/' + post.id)).json();
    assert.deepEqual(item.attachments.map(file => file.filename), [names[0], names[2]]);
    if (!viaTrash) await undo.click();
    await noteCard.click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Delete entire post', exact: true }).click();
    await noteCard.waitFor({ state: 'detached' });
    if (viaTrash) {
      await page.getByRole('button', { name: /Recently Deleted/ }).click();
      const trash = page.getByRole('dialog', { name: 'Recently Deleted' });
      for (const text of [names[1], note.body]) {
        const entry = trash.getByRole('listitem').filter({ hasText: text });
        await entry.getByRole('button', { name: 'Restore', exact: true }).click();
        await entry.waitFor({ state: 'detached' });
      }
      await trash.getByRole('button', { name: 'Close Recently Deleted' }).click();
    } else {
      await undo.click();
    }
    await middle.waitFor();
    await noteCard.waitFor();
  }
});

test('image stacks keep all captures and reopen with the saved contact sheet layout', async t => {
  const page = await openPage(t);
  const button = (name, root = page) => root.getByRole('button', { name, exact: true });
  const { post } = await uploadImages(page, ['coast-1.png', 'coast-2.png', 'coast-3.png']);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Media' }).click();
  const cells = page.locator(`[data-sheet-cell][data-item-id="${post.id}"]`);
  await cells.nth(2).waitFor();
  await button('Justified').click();
  await button('Tight').click();
  const slider = page.getByRole('slider', { name: 'Thumbnail size' });
  await slider.evaluate(input => {
    input.value = '240';
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await button('Group by date').click();
  await button('Stack similar').click();
  const badge = cells.locator('[data-stack-size]');
  await badge.waitFor();
  assert.equal(await cells.count(), 1);
  assert.equal(await page.locator('[data-wzyrm-part="feed"]').evaluate(el => el.scrollTop), 0);
  await badge.click();
  const files = cells.locator('[data-attachment-id]');
  assert.deepEqual(await files.evaluateAll(els => els.map(el => el.dataset.attachmentId)), post.attachments.map(a => a.id));
  await button('Select all in stack').click();
  assert.equal(await cells.locator('.check[aria-pressed="true"]').count(), 3);
  await button('Deselect stack').click();
  await files.first().press('Enter');
  assert.equal(await cells.count(), 1);
  await button('Filter').click();
  await page.getByRole('menuitem', { name: 'Save view' }).click();
  const dialog = page.getByRole('dialog', { name: 'Save view' });
  await dialog.getByLabel('Name').fill('Coastal proofs');
  await button('Save', dialog).click();
  await dialog.waitFor({ state: 'hidden' });
  await button('Square').click();
  await button('Comfortable').click();
  await slider.press('Home');
  await button('Group by date').click();
  await button('Stack similar').click();
  await button('Stream').click();
  const photos = page.locator(`article[data-item-id="${post.id}"] [data-preview-id]`);
  await photos.nth(2).waitFor();
  await button('Coastal proofs').click();
  await badge.waitFor();
  await page.reload();
  await badge.waitFor();
  assert.equal(await slider.inputValue(), '240');
  for (const name of ['Justified', 'Tight', 'Stack similar']) {
    assert.equal(await button(name).getAttribute('aria-pressed'), 'true');
  }
  assert.equal(await button('Group by date').getAttribute('aria-pressed'), 'false');
  assert.equal(await cells.count(), 1);
});

for (const gesture of ['paste', 'drop']) {
  test(`an image ${gesture} in Quiet Mode puts Enter back in the composer`, async t => {
    const page = await openPage(t);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.locator('[data-utility="quiet"]').click();
    await page.getByRole('button', { name: 'Exit Quiet Mode' }).waitFor();
    if (gesture === 'drop') await dropImage(page, 'main');
    else await page.evaluate(async () => {
      const clipboardData = new DataTransfer();
      const blob = await (await fetch('/icon-512.png')).blob();
      clipboardData.items.add(new File([blob], 'cover.png', { type: 'image/png' }));
      document.activeElement.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
    });
    const staged = page.locator('main [data-staged-file]');
    await staged.waitFor();
    assert.ok(await page.locator('main textarea').evaluate(el => document.activeElement === el));
    const saved = page.waitForResponse(r => r.request().method() === 'POST' && generalItems.test(r.url()));
    await page.keyboard.press('Enter');
    assert.equal((await (await saved).json()).attachments.length, 1);
    await staged.waitFor({ state: 'detached' });
    assert.ok(await page.locator('main textarea').isVisible());
  });
}

test('Quiet Mode gives Lightbox Escape priority and restores the sidebar and scroll offset', async t => {
  const page = await openPage(t);
  const { post } = await uploadImages(page, Array.from({ length: 25 }, (_, i) => `quiet-${i}.png`));
  const part = key => page.locator(`[data-wzyrm-part="${key}"]`);
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Media' }).click();
  const target = page.locator(`[data-sheet-cell][data-item-id="${post.id}"] [data-attachment-id]`).nth(12);
  await target.waitFor();
  const viewport = part('feed');
  const scroll = await viewport.evaluate(el => { el.scrollTop = 182; return el.scrollTop; });
  assert.ok(scroll > 0);
  await page.keyboard.press('Control+Shift+Period');
  const exit = page.getByRole('button', { name: 'Exit Quiet Mode' });
  await exit.waitFor();
  for (const key of ['rail', 'utility-rail', 'header', 'composer', 'status-strip', 'contact-sheet-toolbar']) {
    assert.equal(await part(key).isVisible(), false, key);
  }
  assert.deepEqual(await viewport.boundingBox(), { x: 0, y: 0, ...page.viewportSize() });
  await target.click();
  await part('lightbox').waitFor();
  await page.keyboard.press('Escape');
  await part('lightbox').waitFor({ state: 'detached' });
  await viewport.evaluate(el => el.scrollTop = 0);
  await page.keyboard.press('Escape');
  await exit.waitFor({ state: 'detached' });
  await part('rail').waitFor();
  assert.equal(await viewport.evaluate(el => el.scrollTop), scroll);
  const sidebar = page.getByRole('button', { name: 'Toggle sidebar' });
  await sidebar.click();
  await page.locator('[data-utility="quiet"]').click();
  await page.mouse.move(page.viewportSize().width - 2, 2);
  await exit.click();
  await exit.waitFor({ state: 'detached' });
  assert.equal(await sidebar.getAttribute('aria-expanded'), 'false');
  await sidebar.click();
  await part('rail').waitFor();
});

test('Files peeks at individual images and Quick Find pins the sorted List', async t => {
  const page = await openPage(t);
  const form = new FormData();
  form.append('files', new Blob(['Draft'], { type: 'text/plain' }), 'draft.txt');
  form.append('files', await (await fetch(baseURL + '/icon-512.png')).blob(), 'draft-preview.png');
  const post = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).json();
  const file = post.attachments.find(a => a.kind === 'image');
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files' }).click();
  const table = page.getByRole('grid', { name: 'Files' });
  const row = table.locator(`[data-file-row="${file.id}"][data-preview-id]`);
  await row.focus();
  await page.keyboard.down('Space');
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  await box.getByText('Peek', { exact: true }).waitFor();
  assert.equal(await box.getAttribute('aria-label'), file.filename);
  await page.keyboard.up('Space');
  await box.waitFor({ state: 'detached' });
  await table.getByRole('button', { name: 'Name', exact: true }).click();
  await page.keyboard.press('Control+k');
  await page.getByRole('button', { name: 'Pin view', exact: true }).click();
  assert.equal(await page.getByLabel('View layout').inputValue(), 'list');
  await page.getByLabel('View name').fill('Proofs by name');
  await page.getByRole('button', { name: 'Pin View', exact: true }).click();
  await page.getByLabel('View name').waitFor({ state: 'hidden' });
  await page.keyboard.press('Escape');
  await table.getByRole('button', { name: 'Size', exact: true }).click();
  await page.getByRole('button', { name: 'Stream', exact: true }).click();
  await page.getByRole('button', { name: 'Proofs by name', exact: true }).click();
  await row.waitFor();
  await table.locator('th[aria-sort="ascending"]').getByText('Name').waitFor();
});

test('large library finds old files and samples and keeps the Quick Find cursor across pages', { timeout: 30000 }, async t => {
  const { renderWav } = await import('../../src/lib/sampler/dsp/renderWav.ts');
  const { defaultPatch } = await import('../../src/lib/sampler/types.ts');
  const wav = renderWav({ left: new Float32Array(240), sampleRate: 24000 }, defaultPatch(0.01), 16);
  const sample = new Blob([wav], { type: 'audio/wav' });
  for (let i = 102; i > 0; i--) {
    const form = new FormData();
    if (i <= 60) form.append('body', 'seventhreerecall ' + i);
    if (i === 101) form.append('files', new Blob([new Uint8Array(wav.byteLength + 1)]), 'recallpack.zip');
    else {
      const name = i === 102 ? 'recallpack_marimba_128bpm.wav' : 'recallpack_' + i + '_90bpm_Am.wav';
      form.append('files', sample, name);
    }
    assert.equal((await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form })).status, 201);
  }
  const page = await openPage(t);
  const views = page.getByRole('navigation', { name: 'Views' });
  const count = page.locator('[data-feed-count]');
  const trigger = page.locator('[data-library-status]');
  const more = async (selector, expected) => {
    await trigger.getByText(/^100 of /).waitFor();
    assert.equal(await page.locator(selector).count(), 100);
    await trigger.scrollIntoViewIfNeeded();
    await trigger.waitFor({ state: 'detached' });
    assert.equal(await page.locator(selector).count(), expected);
  };
  await views.getByRole('button', { name: 'Files', exact: true }).click();
  const files = page.getByRole('grid', { name: 'Files' });
  const filename = page.getByLabel('Search filenames');
  await filename.fill('recallpack');
  await count.getByText('102', { exact: true }).waitFor();
  assert.equal(await files.locator('[data-file-row]').count(), 100);
  assert.equal(await files.getByText('recallpack.zip').count(), 0);
  await page.getByRole('button', { name: /^\.zip\s*1$/ }).waitFor();
  await files.getByRole('button', { name: 'Size', exact: true }).click();
  await files.locator('[data-file-row]').first().getByText('recallpack.zip').waitFor();
  await page.getByRole('button', { name: /^\.zip\s*1$/ }).click();
  await count.getByText('1', { exact: true }).waitFor();
  assert.deepEqual(await files.locator('.filename').allTextContents(), ['recallpack.zip']);
  await page.getByRole('button', { name: /^All\s*102$/ }).click();
  await more('[data-file-row]', 102);
  await views.getByRole('button', { name: 'Audio', exact: true }).click();
  const audio = page.getByLabel('Search audio');
  const marimba = page.getByRole('group', { name: 'recallpack_marimba_128bpm.wav' });
  await audio.fill('recallpack');
  await count.getByText('101', { exact: true }).waitFor();
  assert.equal(await page.locator('[data-audio-row]').count(), 100);
  assert.equal(await marimba.count(), 0);
  await audio.fill('marimba');
  await audio.press('ArrowDown');
  await marimba.locator('.sample-name:focus').waitFor();
  await audio.fill('recallpack');
  await page.getByLabel('Minimum BPM').fill('125');
  await page.getByLabel('Maximum BPM').fill('130');
  await count.getByText('1', { exact: true }).waitFor();
  await marimba.waitFor();
  await page.getByLabel('Minimum BPM').clear();
  await page.getByLabel('Maximum BPM').clear();
  await more('[data-audio-row]', 101);

  const input = await find(page, 'seventhreerecall');
  const results = page.locator('#qf-results');
  await page.getByText('Showing 40 of 60 results').waitFor();
  for (let n = 0; n < 12; n++) await input.press('ArrowDown');
  const cursor = () => results.evaluate(el => [el.querySelector('[aria-selected=true]').dataset.itemId, el.scrollTop]);
  const before = await cursor();
  assert.ok(before[0] && before[1] > 0);
  await input.press('ControlOrMeta+Enter');
  await page.getByText('Showing 60 of 60 results').waitFor();
  assert.deepEqual(await cursor(), before);
  const ids = await results.getByRole('option').evaluateAll(rows => rows.map(row => row.dataset.itemId));
  assert.equal(ids.length, 60);
  assert.equal(new Set(ids).size, 60);
  assert.equal(await page.getByRole('button', { name: 'Show more results' }).count(), 0);
  const last = results.getByRole('option').last();
  const description = () => last.evaluate(el => el.getAttribute('aria-describedby').split(' ')
    .map(id => document.getElementById(id).textContent));
  const original = await description();
  const height = await results.evaluate(el => { el.scrollTop = el.scrollHeight; return el.scrollHeight; });
  await last.locator('.thumb').waitFor();
  assert.deepEqual(await description(), original);
  assert.equal(await results.evaluate(el => el.scrollHeight), height);
});

test('Lightbox history restores the active comparison, swapped sides and an explicit exit', async t => {
  const page = await openPage(t);
  const { card, post } = await uploadImages(page, ['compare-left.png', 'compare-middle.png', 'compare-right.png']);
  const [left, , right] = post.attachments;
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  const strip = box.getByRole('group', { name: 'Filmstrip' });
  const image = file => box.getByRole('img', { name: file.filename, exact: true });
  const revisit = async (primary, other) => {
    await page.goBack();
    await box.waitFor({ state: 'detached' });
    await page.goForward();
    await image(primary).waitFor();
    assert.equal(await box.getAttribute('aria-label'), primary.filename);
    if (other) await image(other).waitFor();
    else assert.equal(await box.getByTitle('Swap images (S)').count(), 0);
  };
  await card.locator(`[data-preview-id="${left.id}"]`).click();
  await strip.getByRole('button', { name: 'Preview ' + right.filename }).click({ modifiers: ['Shift'] });
  await image(right).waitFor();
  await revisit(left, right);
  await page.keyboard.press('x');
  await page.keyboard.press('s');
  await page.keyboard.press('x');
  await revisit(right, left);
  await page.keyboard.press('Escape');
  await image(left).waitFor({ state: 'hidden' });
  await revisit(right);
});

test('Files, Audio and Quick Find wait for the hub before declaring no matches', async t => {
  const page = await openPage(t);
  const views = page.getByRole('navigation', { name: 'Views' });
  for (const [name, field, url, empty] of [
    ['Files', 'Search filenames', /\/files\?.*absentquery/, 'No matching files'],
    ['Audio', 'Search audio', /\/audio\?.*absentquery/, 'No matching samples'],
    ['Quick Find', 'Quick Find', /\/search\?.*absentquery/, /No matches/]
  ]) {
    const find = name === 'Quick Find';
    await (find ? page : views).getByRole('button', { name, exact: true }).click();
    const response = Promise.withResolvers();
    await page.route(url, async route => { await response.promise; await route.continue(); }, { times: 1 });
    const requested = page.waitForRequest(url);
    await page.getByRole(find ? 'combobox' : 'searchbox', { name: field }).fill('absentquery');
    await requested;
    const target = find ? page.getByRole('dialog', { name }) : page.locator('[data-wzyrm-part="feed"]');
    try {
      await target.getByText(find ? 'Searching…' : 'Loading…', { exact: true }).waitFor();
      assert.equal(await target.getByText(empty).count(), 0);
    } finally {
      response.resolve();
    }
    await target.getByText(empty).waitFor();
  }
});

function largeProofPNG() {
  const width = 4096, height = 4096;
  const chunk = (type, payload) => {
    const buf = Buffer.alloc(payload.length + 12);
    buf.writeUInt32BE(payload.length);
    buf.write(type, 4);
    payload.copy(buf, 8);
    buf.writeUInt32BE(crc32(buf.subarray(4, -4)), buf.length - 4);
    return buf;
  };
  const header = Buffer.alloc(13);
  header.writeUInt32BE(width);
  header.writeUInt32BE(height, 4);
  header[8] = 8;
  header[9] = 2;
  const data = Buffer.alloc((width * 3 + 1) * height);
  let seed = 1;
  for (let y = 0, i = 0; y < height; y++) {
    i++;
    for (let x = 0; x < width; x++) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      data[i++] = (x >>> 4 & 240) | (seed >>> 29);
      data[i++] = (y >>> 4 & 240) | (seed >>> 24 & 7);
      data[i++] = (seed >>> 20 & 7);
    }
  }
  // A one-pixel mark will not survive downscaling or a JPEG round trip.
  data.set([211, 70, 35], (width * 3 + 1) * 1024 + 1 + 1024 * 3);
  return Buffer.concat([Buffer.from('89504e470d0a1a0a', 'hex'), chunk('IHDR', header),
    chunk('IDAT', deflateSync(data, { level: 1 })), chunk('IEND', Buffer.alloc(0))]);
}

async function largeProofPair(name = 'proof-4096.png', compare = false) {
  const data = new FormData();
  const proof = new Blob([largeProofPNG()], { type: 'image/png' });
  data.append('files', proof, name);
  if (compare) data.append('files', proof, 'compare-b.png');
  else data.append('files', await (await fetch(baseURL + '/icon-512.png')).blob(), 'next.png');
  const post = await (await fetch(baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data })).json();
  const file = post.attachments[0];
  assert.ok(file.size_bytes > 25 * 1024 ** 2);
  assert.ok((await fetch(baseURL + file.thumb_url, { method: 'HEAD' })).ok);
  return post.attachments;
}

test('large Lightbox comparison after a missing thumbnail keeps Stream, Inspector and Grid off originals', { timeout: 20000 }, async t => {
  const [file, peer] = await largeProofPair('compare-a.png', true);
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const originals = [];
  context.on('request', r => {
    if ([file.content_url, peer.content_url].includes(new URL(r.url()).pathname)) originals.push(r.url());
  });
  await context.route('**' + file.thumb_url + '*', route => route.fulfill({ status: 404 }));
  const page = await openPage(t, context);
  const target = '[data-preview-id="' + file.id + '"]';
  const tile = page.locator('main ' + target);
  await tile.locator('svg').waitFor();
  await tile.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Tag this file', exact: true }).click();
  const drawer = page.locator('[data-wzyrm-part="inspector-drawer"]');
  await drawer.getByRole('button', { name: 'Open ' + file.filename + ' in Lightbox' }).locator('svg').waitFor();
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const grid = page.locator('[data-grid-date-group] ' + target);
  await grid.getByText(file.filename, { exact: true }).waitFor();
  await grid.click();
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  await box.getByRole('button', { name: 'Preview ' + peer.filename }).click({ modifiers: ['Shift'] });
  const displays = box.locator('[data-image-tier="display"]:visible');
  await displays.nth(1).waitFor();
  assert.deepEqual(await displays.evaluateAll(imgs => imgs.map(img => img.naturalWidth)), [2400, 2400]);
  assert.deepEqual(originals, []);
});

test('large Lightbox keeps its thumbnail across a slow failure, retries, and crops original pixels', { timeout: 30000 }, async t => {
  const [file] = await largeProofPair();
  const page = await openDragPage(t);
  const tile = page.locator('main [data-preview-id="' + file.id + '"]');
  await tile.locator('img').evaluate(img => img.decode());
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  const pane = box.locator('[data-pane="A"]');
  const thumb = pane.locator('[data-image-tier="thumb"]:visible');
  const display = pane.locator('[data-image-tier="display"]:visible');
  const source = pane.locator('[data-image-tier="original"]:visible');
  const network = await page.context().newCDPSession(page);
  await network.send('Network.enable');
  await network.send('Network.emulateNetworkConditions', {
    offline: false, latency: 60, downloadThroughput: 2_500_000, uploadThroughput: 2_500_000
  });
  const stall = Promise.withResolvers();
  const originals = [], previews = [];
  page.on('request', request => {
    const url = new URL(request.url());
    if (url.pathname === file.content_url) originals.push(url);
    if (url.pathname === file.preview_url) previews.push(url);
  });
  await page.route('**' + file.preview_url + '*', async route => {
    await stall.promise;
    await route.abort('timedout');
  }, { times: 1 });
  try {
    await tile.click();
    await thumb.waitFor();
    assert.equal(await thumb.evaluate(img => img.naturalWidth), 800);
    await pane.getByText('Loading preview…').waitFor();
    assert.ok((await thumb.boundingBox()).width > 500);
  } finally {
    stall.resolve();
  }
  await pane.getByText('Couldn’t reach the hub.').waitFor();
  assert.ok(await thumb.isVisible());
  assert.equal(previews.length, 1);
  await pane.getByRole('button', { name: 'Try again' }).click();
  await display.waitFor();
  assert.equal(await display.evaluate(img => img.naturalWidth), 2400);
  assert.equal(await thumb.count(), 0);
  assert.equal(previews.length, 2);
  assert.equal(previews[1].searchParams.get('retry'), '1');
  assert.equal(originals.length, 0);
  assert.deepEqual(await page.evaluate(() => window.prepared), []);
  await box.getByRole('button', { name: 'Copy', exact: true }).click();
  assert.equal(await page.evaluate(() => window.copiedFiles[0].content_url), file.content_url);
  await network.send('Network.emulateNetworkConditions', {
    offline: false, latency: 0, downloadThroughput: -1, uploadThroughput: -1
  });
  await page.route('**' + file.content_url + '*', route =>
    route.fulfill({ status: 503, json: { error: 'storage_offline' } }), { times: 1 });
  await page.keyboard.press('1');
  await pane.getByText(/is offline/).waitFor();
  assert.ok(await display.isVisible());
  await box.getByLabel('Zoom level').filter({ hasText: '100%' }).waitFor();
  const resume = Promise.withResolvers();
  await page.route('**' + file.content_url + '*', async route => {
    await resume.promise;
    await route.continue();
  }, { times: 1 });
  try {
    await pane.getByRole('button', { name: 'Try again' }).click();
    await box.getByRole('button', { name: 'Crop', exact: true }).click();
    await pane.getByText('Loading original…').waitFor();
    assert.ok(await display.isVisible());
    assert.equal(await pane.getByRole('button', { name: 'Crop image' }).count(), 0);
    assert.ok(await box.getByRole('button', { name: 'Save Crop' }).isDisabled());
  } finally {
    resume.resolve();
  }
  await source.waitFor();
  assert.equal(await source.evaluate(img => img.naturalWidth), 4096);
  assert.equal((await source.boundingBox()).width, 4096);
  assert.equal(originals.length, 2);
  await box.getByRole('button', { name: 'Crop image' }).press('ArrowRight');
  const saved = page.waitForResponse(r => generalItems.test(r.url()) && r.request().method() === 'POST');
  await box.getByRole('button', { name: 'Save Crop' }).click();
  const item = await (await saved).json();
  assert.deepEqual(item.metadata.crop, { x: 1024, y: 1024, w: 2048, h: 2048 });
  assert.deepEqual(await page.evaluate(async path => {
    const image = await createImageBitmap(await (await fetch(path)).blob());
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 1;
    const ctx = canvas.getContext('2d');
    ctx.drawImage(image, 0, 0);
    const result = [image.width, image.height, ...ctx.getImageData(0, 0, 1, 1).data];
    image.close();
    return result;
  }, item.attachments[0].content_url), [2048, 2048, 211, 70, 35, 255]);
});

test('large Lightbox aborts an in-flight original on navigation and opens the next file', { timeout: 20000 }, async t => {
  const [file, next] = await largeProofPair();
  const page = await openPage(t);
  const tile = page.locator('main [data-preview-id="' + file.id + '"]');
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  await tile.click();
  await box.locator('[data-pane="A"] [data-image-tier="display"]:visible').waitFor();
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Network.enable');
  await cdp.send('Network.emulateNetworkConditions', {
    offline: false, latency: 100, downloadThroughput: 500_000, uploadThroughput: 500_000
  });
  const original = request => new URL(request.url()).pathname === file.content_url;
  const start = page.waitForRequest(original);
  const aborted = page.waitForEvent('requestfailed', original);
  await box.getByRole('button', { name: 'Eyedropper' }).click();
  await start;
  await box.getByText('Loading original…').waitFor();
  assert.equal(await box.locator('.loupe').count(), 0);
  await page.keyboard.press('ArrowRight');
  assert.match((await aborted).failure().errorText, /ABORTED/);
  await box.getByRole('img', { name: next.filename }).waitFor();
  assert.equal(await box.getByRole('button', { name: 'Try again' }).count(), 0);
});

test('large Lightbox, Peek, Float and Quick Find reserve the original for 1:1 when dimensions are pending', { timeout: 20000 }, async t => {
  const [file] = await largeProofPair('pendingproof.png');
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', reducedMotion: 'reduce' });
  t.after(() => closeContext(context));
  const originals = [];
  context.on('request', r => {
    if (new URL(r.url()).pathname === file.content_url) originals.push(r.url());
  });
  await context.route(/\/api\/v1\/(bootstrap|sync|channels\/[^/]+\/items)(\?|$)/, async route => {
    const response = await route.fetch();
    const json = JSON.parse(await response.text(), (_, row) =>
      row?.id === file.id ? { ...row, width: undefined, height: undefined } : row);
    await route.fulfill({ response, json });
  });
  const page = await openPage(t, context);
  const tile = page.locator('main [data-preview-id="' + file.id + '"]');
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  const display = '[data-image-tier="display"]:visible';
  await tile.focus();
  await page.keyboard.down('Space');
  await box.getByText('Peek', { exact: true }).waitFor();
  await box.locator(display).waitFor();
  await page.keyboard.up('Space');
  await box.waitFor({ state: 'detached' });
  await find(page, 'pendingproof');
  await page.locator('[data-wzyrm-part="asset-preview"] ' + display).waitFor();
  await page.keyboard.press('Escape');
  const board = await context.newPage();
  await board.goto('/?mode=float&items=' + encodeURIComponent(JSON.stringify([file])));
  await board.locator('[data-wzyrm-part="float-board"] ' + display).waitFor({ timeout: 4000 });
  await board.close();
  await tile.click();
  await box.locator(display).waitFor();
  assert.equal(originals.length, 0);
  await page.keyboard.press('1');
  const source = box.locator('[data-image-tier="original"]:visible');
  await source.waitFor();
  assert.equal((await source.boundingBox()).width, 4096);
  assert.equal(originals.length, 1);
});

async function markdownChannel(t, slug) {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block', viewport: { width: 1440, height: 900 } });
  t.after(() => context.close());
  const response = await context.request.post('/api/v1/channels', { data: { name: slug, slug } });
  assert.equal(response.status(), 201);
  await context.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async value => window.copied = value } });
  });
  const page = await openPage(t, context);
  await page.locator('[data-channel-drop-slug="' + slug + '"]').click();
  await page.waitForURL('**/#channel/' + slug);
  return page;
}

test('Markdown posts keep code literal, copy the exact snippet and reveal spoilers from the keyboard', async t => {
  const page = await markdownChannel(t, 'snippets');
  const input = page.locator('main textarea');
  const python = '# Keep the original #take\nfor track in ["keys", "drums"]:\n    print(track, 120)';
  const ts = 'const tempo: number = 120;';
  const source = [
    '# Session notes #studio', 'Try `porch_keys_118bpm.wav` at **120 BPM** with *swing* and ~~reverb~~.',
    '> Use **take two**.\n> Keep the room sound. #roomtone', '- [x] Print stems #exports\n- [ ] Send mix',
    '```py', python, '```', '~~~ts', ts, '~~~', '||Bridge enters here||'
  ].join('\n');
  await page.evaluate(text => {
    document.activeElement.blur();
    const clipboardData = new DataTransfer();
    clipboardData.setData('text/plain', text);
    window.dispatchEvent(new ClipboardEvent('paste', { clipboardData, cancelable: true }));
  }, source);
  assert.equal(await input.inputValue(), source);
  await input.press('Enter');
  const card = page.locator('main article').filter({ hasText: 'Session notes' });
  await card.locator('pre code').first().waitFor();
  assert.deepEqual(await card.locator('pre code').allTextContents(), [python, ts]);
  assert.deepEqual(await card.locator('pre .keyword').allTextContents(), ['for', 'in', 'const', 'number']);
  assert.equal(await card.locator('blockquote strong').innerText(), 'take two');
  assert.equal(await card.locator('p em').innerText(), 'swing');
  assert.equal(await card.locator('s').innerText(), 'reverb');
  assert.equal(await card.locator('p code').innerText(), 'porch_keys_118bpm.wav');
  assert.equal(await card.locator('li').count(), 2);
  assert.equal(await card.getByRole('button', { name: 'Tag studio' }).count(), 1);
  assert.equal(await card.getByRole('button', { name: 'Tag take' }).count(), 0);
  const copy = card.getByRole('button', { name: 'Copy code', exact: true }).first();
  await copy.click();
  assert.equal(await page.evaluate(() => window.copied), python);
  await card.getByText('Copied', { exact: true }).waitFor();
  const spoiler = card.getByRole('button', { name: 'Reveal spoiler' });
  await spoiler.press('Space');
  await card.getByText('Bridge enters here', { exact: true }).waitFor();
  const [saved] = await (await page.request.get('/api/v1/channels/snippets/items')).json();
  assert.equal(saved.body, source);
  assert.deepEqual(saved.tags.map(tag => tag.name).sort(), ['exports', 'roomtone', 'studio']);
  for (const [selector, tag] of [['blockquote', 'roomtone'], ['li', 'exports']]) {
    await card.locator(selector).getByRole('button', { name: 'Tag ' + tag }).click();
    const remove = page.getByRole('button', { name: 'Remove tag ' + tag + ' filter' });
    await remove.waitFor();
    await card.waitFor();
    await remove.click();
    await card.waitFor();
  }
});

test('Markdown edits re-render from source and carry through pins, thread replies and bounded grid tiles', async t => {
  const page = await markdownChannel(t, 'playback');
  const input = page.locator('main textarea');
  await input.fill('# Raw #session');
  await input.press('Shift+Enter');
  await page.keyboard.insertText('```py');
  await input.press('Shift+Enter');
  await page.keyboard.insertText('print("one")');
  const original = '# Raw #session\n```py\nprint("one")';
  assert.equal(await input.inputValue(), original);
  await input.press('Enter');
  const card = page.locator('main article').filter({ hasText: 'Raw' });
  await card.locator('pre code').waitFor();
  await cardAction(page, card, 'Edit message');
  const note = page.locator('main [data-message-editor="inline"] textarea');
  assert.equal(await note.inputValue(), original);
  await note.press('Enter');
  await page.keyboard.insertText('```\n> **Revised** #mixroom\n' + 'line\n'.repeat(20));
  await note.press('Control+Enter');
  await card.locator('blockquote strong').getByText('Revised').waitFor();
  assert.equal(await page.locator('[data-wzyrm-part="inspector-drawer"]').count(), 0);
  await card.getByRole('button', { name: 'Pin', exact: true }).press('Enter');
  await card.getByRole('button', { name: 'Unpin', exact: true }).waitFor({ state: 'attached' });
  await page.getByRole('button', { name: 'Pinned items', exact: true }).click();
  const pins = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await pins.locator('blockquote strong').waitFor();
  assert.equal(await pins.locator('pre code').textContent(), 'print("one")');
  await pins.getByRole('button', { name: 'Copy code', exact: true }).click();
  assert.equal(await page.evaluate(() => window.copied), 'print("one")');
  assert.ok(await pins.isVisible());
  await pins.getByRole('button', { name: 'Close pinned drawer' }).click();
  await cardAction(page, card, 'Reply');
  const thread = page.locator('[data-wzyrm-part="thread-drawer"]');
  await thread.locator('textarea').fill('> **Reply** #echo\n~~~ts\nlet value = 1\n~~~');
  await thread.locator('textarea').press('Enter');
  await thread.locator('blockquote strong').filter({ hasText: 'Reply' }).waitFor();
  assert.equal(await thread.locator('pre code').last().textContent(), 'let value = 1');
  await thread.getByRole('button', { name: 'Close thread' }).click();
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const tile = page.locator('[data-sheet-cell]').filter({ hasText: 'Raw' });
  await tile.locator('[data-message-body] .heading').waitFor();
  assert.equal(await tile.locator('button button, button a').count(), 0);
  assert.ok(await tile.evaluate(el => el.scrollHeight <= el.clientHeight + 1 && el.scrollWidth <= el.clientWidth + 1));
});

test('Markdown Quick Find jumps to rendered text, quotes and offscreen code instead of the code header', async t => {
  const page = await markdownChannel(t, 'retrieval');
  const input = page.locator('main textarea');
  const source = ['# **Arrangermark** #mixsearch', '> Keep *roomneedle* here', '```ts',
    'const tracks = ["' + 'recording'.repeat(28) + '", "Copy", "sequenceneedle"];', '```'].join('\n');
  await input.fill(source);
  await input.press('Enter');
  const card = page.locator('main article').filter({ hasText: 'Arrangermark' });
  await card.locator('pre').waitFor();
  for (const [query, selector] of [['Arrangermark', 'strong'], ['roomneedle', 'blockquote em'], ['sequenceneedle', 'pre code']]) {
    const search = await find(page, query);
    await search.press('Enter');
    await page.waitForFunction(({ query, selector }) => {
      const hit = Array.from(CSS.highlights.get('note-match') ?? [])[0];
      return hit?.toString() === query && hit.startContainer.parentElement.closest(selector);
    }, { query, selector });
  }
  assert.ok(await card.locator('pre').evaluate(el => {
    const hit = Array.from(CSS.highlights.get('note-match'))[0].getBoundingClientRect();
    const box = el.getBoundingClientRect();
    return hit.left >= box.left && hit.right <= box.right;
  }), 'the matched token should be horizontally visible');
  await (await find(page, 'Copy sequenceneedle')).press('Enter');
  await page.waitForFunction(() => {
    const hits = Array.from(CSS.highlights.get('note-match') ?? []);
    return hits.length === 2 && hits.every(r => r.startContainer.parentElement.closest('pre code'));
  });
  await card.getByRole('button', { name: 'Tag mixsearch' }).click();
  await page.getByRole('button', { name: 'Remove tag mixsearch filter' }).waitFor();
  await card.waitFor();
});

test('Markdown long lines scroll inside the code frame on desktop and mobile in every theme', async t => {
  const page = await markdownChannel(t, 'studio');
  const source = [
    '# Tape delay #mixing',
    'Set `wow_depth` to **0.25** and leave *flutter* off for the first pass.',
    '> The second repeat should fall just behind the snare.',
    '> Try a **dotted eighth** on the return.',
    '```python',
    'def delay_ms(bpm, beats=0.75):',
    '    # Beats to milliseconds',
    '    return round(60_000 * beats / bpm)',
    '',
    'print("Delay", delay_ms(120))',
    '```',
    '## Print settings',
    '- [x] Bounce the dry signal',
    '- [ ] Check the return in mono',
    '~~~typescript',
    'const feedback: number = 0.32;',
    'const preset = {',
    '  name: "Studio A", feedback,',
    '  highCut: 4200, lowCut: 120',
    '};',
    '~~~',
    '-# Saved with the session notes'
  ].join('\n');
  const input = page.locator('main textarea');
  await input.fill(source);
  await input.press('Enter');
  const card = page.locator('main article').filter({ hasText: 'Tape delay' });
  await card.locator('pre').last().waitFor();
  await input.blur();
  await page.mouse.move(1, 1);
  async function showTheme(theme) {
    await page.evaluate(async theme => {
      const root = document.documentElement;
      root.dataset.theme = theme;
      root.classList.toggle('dark', ['dark', 'charcoal'].includes(theme));
      await document.fonts.ready;
      await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
    }, theme);
  }
  const sizes = [{ width: 1440, height: 900 }, { width: 390, height: 844 }];
  const dir = process.env.WZYRM_MARKDOWN_SCREENSHOTS;
  if (dir) {
    for (const size of sizes) {
      await page.setViewportSize(size);
      for (const theme of ['light', 'mono', 'charcoal']) {
        await showTheme(theme);
        const name = 'markdown-' + theme + (size.width === 390 ? '-mobile' : '') + '.png';
        await page.screenshot({ path: join(dir, name), animations: 'disabled' });
      }
    }
  }

  const longLine = 'const sample = "' + 'studio'.repeat(100) + '";';
  await input.fill('```js\n' + longLine + '\n```');
  await input.press('Enter');
  const long = page.locator('main pre').filter({ hasText: longLine });
  await long.waitFor();
  for (const size of sizes) {
    await page.setViewportSize(size);
    for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
      await showTheme(theme);
      const overflow = await page.evaluate(() => Array.from(document.querySelectorAll(
        'html, body, main, [data-wzyrm-part="feed"], main article, [data-message-body], .code-block'
      )).filter(el => el.scrollWidth > el.clientWidth + 1 || el.getBoundingClientRect().right > innerWidth + 1)
        .map(el => [el.tagName, el.className, el.scrollWidth, el.clientWidth]));
      assert.deepEqual(overflow, [], theme + ' at ' + size.width);
      assert.ok(await long.evaluate(pre => pre.scrollWidth > pre.clientWidth && getComputedStyle(pre).overflowX === 'auto'));
    }
  }
});

test('a windowed stream holds the reading line across history, preserves drafts and can jump offscreen', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  const channel = await context.request.post('/api/v1/channels', { data: { name: 'Recordings', slug: 'recordings' } });
  assert.equal(channel.status(), 201);
  const ids = [];
  for (let i = 0; i < 220; i++) {
    const body = (i === 148 ? 'oboeouttake' : 'Recording ' + i) + '\n\n' + 'A **take** with *room tone*. '.repeat(10 + i % 9);
    const response = await context.request.post('/api/v1/channels/recordings/items', { data: { body } });
    ids.push((await response.json()).id);
  }
  const page = await openPage(t, context);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  const card = i => feed.locator(`article[data-item-id="${ids[i]}"]`);
  await page.locator('[data-channel-drop-slug="recordings"]').click();
  await card(219).waitFor();
  assert.ok((await scrollState(feed)).gap <= 1);
  await feed.evaluate(el => el.scrollTop = el.scrollHeight * .75);
  await scrollState(feed);
  const reading = await feed.evaluate(el => {
    const top = el.getBoundingClientRect().top;
    const post = [...el.querySelectorAll('article')].find(row => row.getBoundingClientRect().top >= top);
    return { id: post.dataset.itemId, y: post.getBoundingClientRect().top };
  });
  await page.locator('[data-channel-drop-slug="general"]').first().click();
  await card(219).waitFor({ state: 'detached' });
  await page.goBack();
  const restored = feed.locator(`article[data-item-id="${reading.id}"]`);
  await page.waitForFunction(({ id, y }) => {
    const post = document.querySelector(`article[data-item-id="${id}"]`);
    return post && Math.abs(post.getBoundingClientRect().top - y) <= 1;
  }, reading);
  await scrollState(feed);
  assert.ok(Math.abs((await restored.boundingBox()).y - reading.y) <= 1);
  const held = Promise.withResolvers();
  await page.route(url => url.searchParams.has('before_id'), route => held.resolve(route), { times: 1 });
  await feed.evaluate(el => el.scrollTop = 95);
  const older = await held.promise;
  await card(121).waitFor();
  await scrollState(feed);
  const top = (await card(121).boundingBox()).y;
  await older.continue();
  await page.waitForFunction(() => document.querySelector('[data-wzyrm-part="feed"]').scrollTop > 2000);
  await scrollState(feed);
  assert.ok(Math.abs((await card(121).boundingBox()).y - top) <= 1);
  assert.ok(await feed.locator('article').count() < 60);
  await cardAction(page, card(121), 'Add tag');
  const draft = card(121).getByPlaceholder('Add tag…');
  await draft.fill('reed');
  await feed.evaluate(el => el.scrollTop = el.scrollHeight);
  assert.ok((await scrollState(feed)).gap <= 1);
  await card(219).click();
  assert.equal(await draft.inputValue(), 'reed');
  await (await find(page, 'oboeouttake')).press('Enter');
  await card(148).waitFor();
  await scrollState(feed);
  const offset = await card(148).evaluate(el => {
    const { top, bottom } = el.closest('[data-wzyrm-part="feed"]').getBoundingClientRect();
    const row = el.getBoundingClientRect();
    return (row.top + row.bottom - top - bottom) / 2;
  });
  assert.ok(Math.abs(offset) <= 2, String(offset));
  await page.getByRole('button', { name: 'Jump to latest' }).click();
  assert.ok((await scrollState(feed)).gap <= 1);
});

test('mixed Grid retries only the rejected post batch after the files save', async t => {
  const page = await openPage(t);
  const note = await save(page, 'Shore note');
  const { post } = await uploadImages(page, ['bay.png', 'pier.png']);
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  await page.locator('[data-sheet-cell] [data-browse-target]').first().press('Control+a');
  const calls = [];
  await page.route('/api/v1/items/batch', route => {
    calls.push(route.request().postDataJSON());
    return calls.length === 2 ? route.fulfill({ status: 503, json: { error: 'Offline' } }) : route.continue();
  });
  await page.getByRole('button', { name: 'Tag selected files' }).click();
  const input = page.getByLabel('Tags for selected files');
  await input.fill('shore,award');
  await input.press('Enter');
  await page.getByText(/Tagged [0-9]+ files\. Could not tag posts\./).waitFor();
  await page.getByRole('button', { name: 'Clear selection', exact: true }).click();
  const done = page.waitForResponse('/api/v1/items/batch');
  await page.getByRole('button', { name: 'Retry', exact: true }).click();
  assert.ok((await done).ok());
  assert.equal(calls.length, 3);
  assert.ok(post.attachments.every(file => calls[0].attachment_ids.includes(file.id)));
  assert.ok(calls[1].item_ids.includes(note.id));
  assert.deepEqual(calls[2], calls[1]);
});

test('Tab Dump retries rejected tags on the original tabs', async t => {
  const page = await openPage(t);
  const tabs = ['Dunes', 'Waves'].map((title, i) => ({ title, url: baseURL + '/waves/' + i }));
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', { data: { title: 'Coast', tabs } });
  const { item } = await result.json();
  await page.locator('article[data-item-id="' + item.id + '"]').press('Enter');
  const action = name => page.getByRole('button', { name, exact: true });
  const fail = route => route.fulfill({ status: 503, json: { error: 'Offline' } });
  await page.route('/api/v1/items/batch', fail, { times: 1 });
  await action('Select all').click();
  await action('Tag').click();
  await page.getByLabel('Tags for selected tabs').fill('shore,award');
  await action('Apply').click();
  await action('Retry').waitFor();
  await action('Deselect all').click();
  await action('Retry').click();
  await page.getByText('Tagged 2 tabs').waitFor();
  await page.route('**/api/v1/items/*/tags', fail, { times: 1 });
  await action('Add tag').first().press('Enter');
  const input = page.getByLabel('Tag name', { exact: true });
  await input.fill('tidal');
  await input.press('Enter');
  await action('Retry').click();
  await action('Remove tag tidal').waitFor({ state: 'attached' });
});

test('selecting a Tab Dump title keeps the selection and Enter still opens it', async t => {
  const page = await openPage(t);
  const tabs = [{ title: 'Archive', url: baseURL + '/archive/1' }];
  const result = await page.request.post('/api/v1/channels/general/tab-dumps', { data: { title: 'Research archive', tabs } });
  const { item } = await result.json();
  const card = page.locator('article[data-item-id="' + item.id + '"]');
  await card.getByText('Research archive', { exact: true }).evaluate(el => {
    const range = document.createRange();
    range.selectNodeContents(el);
    getSelection().removeAllRanges();
    getSelection().addRange(range);
    el.click();
  });
  assert.equal(await page.evaluate(() => getSelection().toString()), 'Research archive');
  assert.equal(await page.locator('.dump').count(), 0);
  await card.press('Enter');
  await page.getByLabel('Filter tabs').waitFor();
});

test('channel sidebar restores each stream reading position until returning to latest', async t => {
  const context = await freshLibrary(t);
  for (const slug of ['general', 'notes']) {
    for (let i = 0; i < 32; i++) {
      const response = await context.request.post('/api/v1/channels/' + slug + '/items', { data: { body: slug + ' page ' + i } });
      assert.ok(response.ok());
    }
  }
  const page = await openPage(t, context);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  const visit = async slug => {
    await page.locator('[data-channel-drop-slug="' + slug + '"]').first().click();
    await feed.getByText(slug + ' page 31', { exact: true }).waitFor();
    return scrollState(feed);
  };
  await visit('general');
  await feed.evaluate(el => el.scrollTop = 320);
  await scrollState(feed);
  await visit('notes');
  await feed.evaluate(el => el.scrollTop = 510);
  await scrollState(feed);
  assert.equal((await visit('general')).top, 320);
  await feed.evaluate(el => el.scrollTop = el.scrollHeight);
  await scrollState(feed);
  assert.equal((await visit('notes')).top, 510);
  assert.ok((await visit('general')).gap <= 1);
});
