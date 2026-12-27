// Run against the Vite production bundle with Playwright available to Node.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const { chromium } = createRequire(import.meta.url)('playwright');
const dist = fileURLToPath(new URL('../../dist/', import.meta.url));
const origin = 'https://hub.test';
const notes = '### Highlights\n\n- **Faster** transfers.\n'.repeat(12);
let browser;

before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(async () => { await browser?.close(); });

async function workspace(t, mode, options = {}) {
  const desktop = mode !== 'browser';
  const releaseNotesBody = options.notes !== undefined ? options.notes : notes;
  const releaseVersion = options.version ?? '0.3.2';
  const pubDate = options.pubDate ?? null;
  const hubVersion = options.hubVersion ?? (desktop ? '0.3.0' : '0.3.1');
  const serverRole = options.serverRole ?? 'nas';
  const theme = options.theme ?? 'light';
  const context = await browser.newContext({
    serviceWorkers: 'block',
    viewport: options.viewport ?? (desktop ? { width: 960, height: 640 } : { width: 320, height: 568 }),
    isMobile: options.isMobile ?? false,
    hasTouch: options.hasTouch ?? false,
    userAgent: options.userAgent
  });
  const page = await context.newPage();
  const errors = [];
  page.setDefaultTimeout(5000);
  page.on('pageerror', error => errors.push(error.message));
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });

  const save = Promise.withResolvers();
  const github = {
    checks: 0, status: 200, version: releaseVersion, body: releaseNotesBody, pubDate,
    assets: options.assets ?? []
  };
  const hub = { version: hubVersion, server_role: serverRole, library_id: 'fixture' };
  const status = { hub, storage: { backend: 'local', available: true }, tailscale: { mode: 'none' } };
  const bootstrap = {
    status, server_info: hub, prefs: { onboarding_complete: true, theme }, latest_seq: 1,
    categories: [], channels: [{ id: 'general', name: 'General', slug: 'general', kind: 'stream', threads: [] }],
    tags: [], custom_themes: [], saved_views: [], routing_rules: [], plugin_actions: []
  };
  await page.routeWebSocket(/.*/, () => {});
  await page.route('**/*', async route => {
    const url = new URL(route.request().url());
    if (!desktop && url.href === 'https://api.github.com/repos/user1303836/wzyrm/releases/latest') {
      github.checks++;
      return route.fulfill({
        status: github.status, headers: { 'Access-Control-Allow-Origin': '*' },
        json: { tag_name: 'v' + github.version, published_at: github.pubDate, body: github.body, assets: github.assets }
      });
    }
    if (url.origin !== origin) {
      errors.push(url.href);
      return route.abort();
    }
    const path = url.pathname;
    if (!path.startsWith('/api/')) return route.fulfill({ path: join(dist, path === '/' ? 'index.html' : path) });
    if (path.endsWith('/items') && route.request().method() === 'POST') {
      await save.promise;
      return route.fulfill({ json: { id: 'post', channel_id: 'general', body: 'Draft', tags: [], attachments: [] } });
    }
    const json = path.endsWith('/bootstrap') ? bootstrap : path.endsWith('/status') ? status
      : path.endsWith('/devices') ? { devices: [] } : [];
    return route.fulfill({ json });
  });
  await page.addInitScript(({ mode, notes, version, pubDate, androidBridge }) => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => window.copied = text } });
    if (androidBridge) {
      window.androidInstalls = [];
      const bridge = {
        onThemeChanged() {},
        openHubSettings() {}
      };
      if (androidBridge.appVersion) bridge.getAppVersion = () => androidBridge.appVersion;
      if (androidBridge.nativeInstall) {
        bridge.installUpdate = (url, ver, sha256) => {
          window.androidInstalls.push({ url, version: ver, sha256 });
          return true;
        };
      }
      window.WzyrmAndroid = bridge;
    }
    if (mode === 'browser') return;
    Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia: async () => {
      window.audio = new AudioContext();
      return window.audio.createMediaStreamDestination().stream;
    } } });
    const listeners = new Map();
    window.send = (name, payload) => listeners.get('wzyrm://' + name)({ payload });
    window.installs = [];
    window.checks = 0;
    window.mockUpdate = { version, notes, pub_date: pubDate };
    const can_install = mode === 'desktop';
    window.__TAURI__ = {
      event: { listen: async (name, callback) => {
        listeners.set(name, callback);
        return () => listeners.delete(name);
      } },
      core: { invoke: async (command, args) => {
        switch (command) {
          case 'get_hub_config': return { url: location.origin, autostart_local: false };
          case 'check_local_hub': return { reachable: true };
          case 'get_quick_capture_shortcut':
          case 'get_quick_find_shortcut': return '';
          case 'get_host_settings': return { keep_running_in_background: false, launch_at_login: false };
          case 'get_ui_zoom': return 1;
          case 'get_updater_info': return {
            current_version: '0.3.1', can_install, reason: can_install ? null : 'Use your package manager.'
          };
          case 'check_for_update': return {
            current_version: '0.3.1', status: 'available',
            version: window.mockUpdate.version,
            pub_date: window.mockUpdate.pub_date,
            notes: window.mockUpdate.notes,
            can_install,
            release_url: 'https://github.com/user1303836/wzyrm/releases/tag/v' + window.mockUpdate.version,
            update_id: can_install ? ++window.checks : null
          };
          case 'install_update':
            window.installs.push(args);
            return new Promise((_, reject) => { window.rejectInstall = reject; });
          default: return null;
        }
      } }
    };
  }, { mode, notes: releaseNotesBody, version: releaseVersion, pubDate, androidBridge: options.androidBridge ?? null });
  const button = name => page.getByRole('button', { name, exact: true });
  const reminder = button('Update · v' + releaseVersion);
  await page.goto(origin);
  await reminder.waitFor();
  assert.equal(await page.getByRole('dialog', { name: 'Settings' }).count(), 0);
  return { page, button, reminder, github, save };
}

async function inView(locator) {
  await locator.waitFor();
  await locator.page().waitForFunction(el => {
    const r = el.getBoundingClientRect();
    return el.contains(document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2));
  }, await locator.elementHandle());
}

test('restart waits for voice memos and pending saves, then uses the update inspected from the tray', async t => {
  const { page, button, reminder, save } = await workspace(t, 'desktop');
  const download = button('Download & Install');
  const confirm = button('Install & Restart');
  async function blocked(message) {
    await reminder.click();
    await download.click();
    await page.getByText(message).waitFor();
    assert(await confirm.isDisabled());
    await button('Cancel').click();
    await button('Close settings').click();
  }

  await button('Attach files').click();
  await page.getByRole('menuitem', { name: 'Record Voice Memo' }).click();
  await button('Pause recording').waitFor();
  await blocked('Finish your voice recording before restarting.');
  await button('Discard recording').click();
  await page.evaluate(() => window.audio.close());

  const posting = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/items'));
  await page.locator('main textarea').fill('Draft');
  await page.locator('main textarea').press('Enter');
  await posting;
  await blocked('Wait for transfers to finish before restarting.');
  save.resolve();

  await page.evaluate(() => window.send('check-updates'));
  await inView(download);
  await page.getByText('Desktop v0.3.1').waitFor();
  await page.getByText('Hub v0.3.0').waitFor();
  await button('Hotkeys').click();
  await page.evaluate(() => window.send('check-updates'));
  await inView(download);
  await download.click();
  assert.deepEqual(await page.evaluate(() => window.installs), []);
  await confirm.click();
  assert.deepEqual(await page.evaluate(() => window.installs), [{ updateId: 3 }]);
  await page.evaluate(() => window.send('update-progress', {
    stage: 'downloading', percent: 48, downloaded_bytes: 48, total_bytes: 100
  }));
  await button('Close settings').click();
  await button('Updating…').click();
  assert.equal(await page.getByRole('progressbar', { name: 'Update download' }).getAttribute('aria-valuenow'), '48');
  await page.evaluate(() => {
    window.send('update-progress', { stage: 'error', message: 'Couldn’t verify the update.' });
    window.rejectInstall('Failed');
  });
  await page.getByText('Couldn’t verify the update.').waitFor();
  await download.waitFor();
});

test('mobile NAS checks can retry, copy instructions and dismiss a single version', async t => {
  const { page, button, reminder, github } = await workspace(t, 'browser');
  assert.equal(await button('Older hub').count(), 0);
  await reminder.click();
  await inView(button('Copy'));
  await button('Copy').click();
  assert.equal(await page.evaluate(() => window.copied), 'docker compose pull && docker compose up -d');
  assert.equal(await button('Download & Install').count(), 0);
  await page.getByRole('switch', { name: 'Check for updates automatically' }).click();
  await button('Hide reminder').click();
  assert.equal(await reminder.count(), 0);
  github.status = 429;
  await button('Check for updates').click();
  await button('Retry').waitFor();
  github.status = 200;
  github.version = '0.3.3';
  await button('Retry').click();
  await page.getByText('v0.3.3', { exact: true }).waitFor();
  await button('Close settings').click();
  await page.reload();
  await button('Update · v0.3.3').waitFor();
  assert.equal(github.checks, 3);
});

test('a Debian desktop offers the release page without an installer or remote NAS instructions', async t => {
  const { page, button, reminder } = await workspace(t, 'deb');
  await button('Older hub').click();
  await inView(page.getByText(/Update and restart wzyrm on your hub computer/));
  await button('Close settings').click();
  await reminder.click();
  const link = page.getByRole('link', { name: 'Download Release' });
  await inView(link);
  assert.equal(await link.getAttribute('href'), 'https://github.com/user1303836/wzyrm/releases/tag/v0.3.2');
  assert.equal(await button('Download & Install').count(), 0);
  assert.equal(await page.getByText(/docker compose/).count(), 0);
});

test('release notes render structured markdown safely, expand on overflow, and degrade cleanly for short or empty notes', async t => {
  const richNotes = [
    '# v0.4.11',
    '',
    'Universal article extraction overhaul and calmer update formatting.',
    '',
    'Second intro paragraph verifying vertical paragraph rhythm.',
    '',
    '> Upgrade note before the bullet list.',
    '',
    '- Standalone bullet right after a blockquote.',
    '',
    '### Improved',
    '',
    '- **Universal Article Extraction (`internal/unfurl/readability.go`):** Preserves paragraph breaks and see [docs](https://wzyrm.com/docs).',
    '  - Nested sub-detail with *emphasis* and `wzyrm doctor`.',
    '- **XSS Safety Check:** Keeps <script>window.__xss=1</script> literal and ignores [bad](javascript:alert(1)).',
    '',
    '---',
    '',
    '### Fixed',
    '',
    ...Array.from({ length: 18 }, (_, i) => `- **Fix ${i + 1}:** Improves scroll rhythm, typography contrast, and clean desktop layout spacing across all themes.`),
    '',
    '---',
    '',
    '### Install & Verify',
    '- **macOS** — Open the `.dmg`.'
  ].join('\n');

  const { page, button, reminder } = await workspace(t, 'desktop', {
    version: '0.4.11',
    pubDate: '2026-12-19',
    notes: richNotes,
    viewport: { width: 1100, height: 760 }
  });

  await reminder.click();
  const region = page.getByRole('region', { name: 'Release notes' });
  await region.waitFor();

  await page.getByText('What’s new in').waitFor();
  await page.getByText('v0.4.11', { exact: true }).waitFor();
  await page.getByText(/Dec 19, 2026|19 Dec 2026/).waitFor();

  // Status live region announces both version and release date.
  const headerStatus = await page.locator('[data-wzyrm-part="release-notes"] [role="status"]').textContent();
  assert.match(headerStatus ?? '', /v0\.4\.11/);
  assert.match(headerStatus ?? '', /2026/);

  // Structured headings, bold lead-ins, code spans, nested bullets, safe links; no raw markdown or footer.
  const structure = await region.evaluate(el => {
    const nestedLi = el.querySelector('ul ul > li');
    const nestedInline = nestedLi?.querySelector('.rn-inline');
    const fixedHeading = Array.from(el.querySelectorAll('h5, h6')).find(n => n.textContent?.trim() === 'Fixed');
    const topParagraphs = Array.from(el.querySelectorAll('.rn-content > p'));
    const quote = el.querySelector('.rn-content > blockquote');
    const listAfterQuote = quote?.nextElementSibling;
    return {
      headings: Array.from(el.querySelectorAll('h5, h6')).map(n => n.textContent?.trim()),
      strongs: Array.from(el.querySelectorAll('strong')).map(n => n.textContent?.trim()),
      codes: Array.from(el.querySelectorAll('code')).map(n => n.textContent?.trim()),
      links: Array.from(el.querySelectorAll('a')).map(a => ({ text: a.textContent?.trim(), href: a.getAttribute('href') })),
      nestedLists: el.querySelectorAll('ul ul').length,
      nestedLiHeight: nestedLi?.getBoundingClientRect().height ?? 0,
      nestedTopOffset: nestedLi && nestedInline
        ? Math.abs(nestedInline.getBoundingClientRect().top - nestedLi.getBoundingClientRect().top)
        : 999,
      paragraphGap: topParagraphs.length >= 2
        ? topParagraphs[1].getBoundingClientRect().top - topParagraphs[0].getBoundingClientRect().bottom
        : -1,
      quoteToListGap: quote && listAfterQuote
        ? listAfterQuote.getBoundingClientRect().top - quote.getBoundingClientRect().bottom
        : -1,
      fixedBorderTopWidth: fixedHeading ? getComputedStyle(fixedHeading).borderTopWidth : '',
      tabIndex: el.getAttribute('tabindex'),
      text: el.textContent ?? '',
      xssTriggered: Boolean(window.__xss)
    };
  });

  assert.deepEqual(structure.headings, ['Improved', 'Fixed']);
  assert.ok(structure.strongs.some(s => s.startsWith('Universal Article Extraction')));
  assert.ok(structure.codes.includes('internal/unfurl/readability.go'));
  assert.ok(structure.codes.includes('wzyrm doctor'));
  assert.deepEqual(structure.links, [{ text: 'docs', href: 'https://wzyrm.com/docs' }]);
  assert.equal(structure.nestedLists, 1);
  // Nested bullet aligns on a single line with zero phantom blank line above it.
  assert.ok(structure.nestedLiHeight > 0 && structure.nestedLiHeight < 36, `nested li too tall: ${structure.nestedLiHeight}`);
  assert.ok(structure.nestedTopOffset < 4, `nested bullet misaligned: ${structure.nestedTopOffset}`);
  // Consecutive sibling blocks (p + p, blockquote + ul) keep clean vertical rhythm.
  assert.ok(structure.paragraphGap >= 8, `p + p gap collapsed: ${structure.paragraphGap}`);
  assert.ok(structure.quoteToListGap >= 8, `blockquote + ul gap collapsed: ${structure.quoteToListGap}`);
  // Horizontal rule directly above Fixed suppresses duplicate top border.
  assert.equal(structure.fixedBorderTopWidth, '0px');
  // Overflowing scrollable region is keyboard-focusable.
  assert.equal(structure.tabIndex, '0');
  assert.equal(structure.xssTriggered, false);
  assert.doesNotMatch(structure.text, /###|Install & Verify/);
  assert.match(structure.text, /<script>window\.__xss=1<\/script>/);
  assert.match(structure.text, /\(internal\/unfurl\/readability\.go\):/);
  assert.match(structure.text, /see docs\./);

  // Overflowing notes offer Expand/Collapse and keep Download & Install + Collapse sticky while scrolling expanded notes.
  await inView(button('Download & Install'));
  const expand = button('Expand');
  await expand.waitFor();
  assert.equal(await expand.getAttribute('aria-expanded'), 'false');
  await expand.click();
  const collapse = button('Collapse');
  await collapse.waitFor();
  assert.equal(await collapse.getAttribute('aria-expanded'), 'true');
  assert.equal(await region.getAttribute('tabindex'), null);
  await page.locator('[data-wzyrm-part="modal"] .overflow-y-auto').evaluate(el => {
    el.scrollTop = Math.floor((el.scrollHeight - el.clientHeight) * 0.55);
  });
  await inView(collapse);
  await inView(button('Download & Install'));
  await collapse.click();
  await expand.waitFor();

  // Short notes hug content cleanly without Expand button or tabindex.
  await page.evaluate(() => { window.mockUpdate.notes = 'Fixes a subtle macOS focus edge case.'; });
  await button('Check for updates').click();
  await page.getByText('Fixes a subtle macOS focus edge case.').waitFor();
  assert.equal(await button('Expand').count(), 0);
  assert.equal(await region.getAttribute('tabindex'), null);
  const shortHeight = await region.evaluate(el => el.getBoundingClientRect().height);
  assert.ok(shortHeight < 90, `expected compact height for short notes, got ${shortHeight}`);

  // Missing notes show a calm fallback message.
  await page.evaluate(() => { window.mockUpdate.notes = null; });
  await button('Check for updates').click();
  await page.getByText('No release notes were included for this version.').waitFor();
  assert.equal(await button('Expand').count(), 0);
});

test('narrow viewports keep tall release notes readable and NAS actions unclipped', async t => {
  const { page, reminder } = await workspace(t, 'desktop', {
    version: '0.4.11',
    pubDate: '2026-12-19',
    notes,
    viewport: { width: 460, height: 780 }
  });
  await reminder.click();
  const region = page.getByRole('region', { name: 'Release notes' });
  await region.waitFor();
  const height = await region.evaluate(el => el.getBoundingClientRect().height);
  assert.ok(height >= 200, `expected generous height on tall narrow viewport (460x780), got ${height}`);

  const nas = await workspace(t, 'browser', {
    version: '0.4.11',
    pubDate: '2026-12-19',
    notes,
    viewport: { width: 360, height: 640 }
  });
  await nas.reminder.click();
  await inView(nas.button('Copy'));
});

const androidChromeUa = 'Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 Chrome/156.0 Mobile Safari/537.36';
const apk0433Url = 'https://github.com/user1303836/wzyrm/releases/download/v0.4.33/wzyrm-android-v0.4.33.apk';
const apk0433Sha = '0123456789abcdef'.repeat(4);
const apk0433Assets = [{
  name: 'wzyrm-android-v0.4.33.apk',
  browser_download_url: apk0433Url,
  digest: `sha256:${apk0433Sha}`
}];

test('Android app v0.4.32 updates natively for both matched v0.4.32 and already-updated v0.4.33 Hubs', async t => {
  for (const [hubVersion, expectedHeader] of [
    ['0.4.32', 'App v0.4.32'],
    ['0.4.33', 'App v0.4.32 · Hub v0.4.33']
  ]) {
    const { page, button, reminder } = await workspace(t, 'browser', {
      version: '0.4.33',
      pubDate: '2026-12-26T18:00:00Z',
      hubVersion,
      serverRole: 'desktop',
      assets: apk0433Assets,
      viewport: { width: 412, height: 915 },
      isMobile: true,
      hasTouch: true,
      userAgent: `${androidChromeUa} wzyrm-android/0.4.32`,
      androidBridge: { appVersion: '0.4.32', nativeInstall: true }
    });

    await reminder.click();
    await page.getByText(expectedHeader, { exact: true }).waitFor();
    const updateBtn = button('Update Android app');
    await inView(updateBtn);
    await updateBtn.click();

    assert.deepEqual(await page.evaluate(() => window.androidInstalls), [{
      url: apk0433Url,
      version: '0.4.33',
      sha256: apk0433Sha
    }]);

    await page.evaluate(() => window.dispatchEvent(new CustomEvent('wzyrm:android-update', {
      detail: { stage: 'downloading', version: '0.4.33', downloaded_bytes: 6200, total_bytes: 10000, percent: 62 }
    })));
    assert.equal(await page.getByRole('progressbar', { name: 'Update download' }).getAttribute('aria-valuenow'), '62');

    await page.evaluate(() => window.dispatchEvent(new CustomEvent('wzyrm:android-update', {
      detail: { stage: 'permission_required', version: '0.4.33', message: 'Allow app installs from wzyrm in Android settings to continue.' }
    })));
    await page.getByText('Allow app installs from wzyrm in Android settings to continue.').waitFor();

    await page.evaluate(() => window.dispatchEvent(new CustomEvent('wzyrm:android-update', {
      detail: { stage: 'installing', version: '0.4.33' }
    })));
    await page.getByText('Opening Android installer…').waitFor();

    await page.evaluate(() => window.dispatchEvent(new CustomEvent('wzyrm:android-update', {
      detail: { stage: 'idle', version: '0.4.33' }
    })));
    await updateBtn.waitFor();

    await updateBtn.click();
    await page.evaluate(() => window.dispatchEvent(new CustomEvent('wzyrm:android-update', {
      detail: { stage: 'error', version: '0.4.33', message: 'Download checksum did not match.' }
    })));
    await page.getByText('Download checksum did not match.').waitFor();
    await updateBtn.waitFor();
  }
});

test('legacy v0.4.32 Android APK without installUpdate exposes direct verified APK link and falls back cleanly', async t => {
  const { page, button, reminder, github } = await workspace(t, 'browser', {
    version: '0.4.33',
    pubDate: '2026-12-26T18:00:00Z',
    hubVersion: '0.4.33',
    serverRole: 'desktop',
    assets: apk0433Assets,
    viewport: { width: 412, height: 915 },
    isMobile: true,
    hasTouch: true,
    userAgent: `${androidChromeUa} wzyrm-android/0.4.32`,
    androidBridge: { nativeInstall: false }
  });

  await reminder.click();
  await page.getByText('App v0.4.32 · Hub v0.4.33', { exact: true }).waitFor();
  const apkLink = page.getByRole('link', { name: 'Download Android APK' });
  await inView(apkLink);
  assert.equal(await apkLink.getAttribute('href'), apk0433Url);
  assert.equal(await button('Update Android app').count(), 0);

  // If release omits or spoofs the APK asset, fall back to the verified GitHub Release page link.
  github.assets = [{ name: 'wzyrm-android-v0.4.33.apk', browser_download_url: 'https://evil.example/wzyrm.apk' }];
  await button('Check for updates').click();
  const releaseLink = page.getByRole('link', { name: 'Download v0.4.33' });
  await inView(releaseLink);
  assert.equal(await releaseLink.getAttribute('href'), 'https://github.com/user1303836/wzyrm/releases/tag/v0.4.33');
});

test('Android Chrome and desktop web browsers show primary download actions', async t => {
  const androidBrowser = await workspace(t, 'browser', {
    version: '0.4.33',
    pubDate: '2026-12-26T18:00:00Z',
    hubVersion: '0.4.32',
    serverRole: 'desktop',
    assets: apk0433Assets,
    viewport: { width: 412, height: 915 },
    isMobile: true,
    hasTouch: true,
    userAgent: androidChromeUa
  });
  await androidBrowser.reminder.click();
  const androidLink = androidBrowser.page.getByRole('link', { name: 'Download Android APK' });
  await inView(androidLink);
  assert.equal(await androidLink.getAttribute('href'), apk0433Url);

  const webBrowser = await workspace(t, 'browser', {
    version: '0.4.33',
    pubDate: '2026-12-26T18:00:00Z',
    hubVersion: '0.4.32',
    serverRole: 'desktop',
    assets: apk0433Assets,
    viewport: { width: 1024, height: 720 },
    userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 15_0) AppleWebKit/605.1.15 Safari/605.1.15'
  });
  await webBrowser.reminder.click();
  const webLink = webBrowser.page.getByRole('link', { name: 'Download v0.4.33' });
  await inView(webLink);
  assert.equal(await webLink.getAttribute('href'), 'https://github.com/user1303836/wzyrm/releases/tag/v0.4.33');
});

test('mobile update card keeps 44px touch targets and zero overflow at 360x800 and 412x915 in Light and Dark themes', async t => {
  for (const [width, height] of [[360, 800], [412, 915]]) {
    for (const theme of ['light', 'dark']) {
      const { page, reminder } = await workspace(t, 'browser', {
        version: '0.4.33',
        pubDate: '2026-12-26T18:00:00Z',
        hubVersion: '0.4.33',
        serverRole: 'desktop',
        theme,
        assets: apk0433Assets,
        viewport: { width, height },
        isMobile: true,
        hasTouch: true,
        userAgent: `${androidChromeUa} wzyrm-android/0.4.32`,
        androidBridge: { appVersion: '0.4.32', nativeInstall: true }
      });

      await reminder.click();
      const primary = page.getByRole('button', { name: 'Update Android app', exact: true });
      await inView(primary);

      const metrics = await page.evaluate(() => {
        const modal = document.querySelector('[data-wzyrm-part="modal"]');
        const footer = document.querySelector('[data-update-footer]');
        const primaryEl = footer?.querySelector('.primary');
        const checkBtn = [...(footer?.querySelectorAll('button') ?? [])].find(el => el.textContent?.trim() === 'Check for updates');
        const hideBtn = [...(footer?.querySelectorAll('button') ?? [])].find(el => el.textContent?.trim() === 'Hide reminder');
        const rect = el => {
          const r = el?.getBoundingClientRect();
          return r ? { w: r.width, h: r.height, left: r.left, right: r.right } : null;
        };
        const footerRect = footer?.getBoundingClientRect();
        return {
          theme: document.documentElement.dataset.theme,
          docOverflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
          modalOverflow: modal ? modal.scrollWidth > modal.clientWidth : true,
          footerOverflow: footer ? footer.scrollWidth > footer.clientWidth : true,
          primary: rect(primaryEl),
          check: rect(checkBtn),
          hide: rect(hideBtn),
          footerLeft: footerRect?.left ?? 0,
          footerRight: footerRect?.right ?? 0,
          primaryBg: primaryEl ? getComputedStyle(primaryEl).backgroundColor : '',
          primaryColor: primaryEl ? getComputedStyle(primaryEl).color : ''
        };
      });

      assert.equal(metrics.theme, theme);
      assert.equal(metrics.docOverflow, false, `doc overflow at ${width}x${height} ${theme}`);
      assert.equal(metrics.modalOverflow, false, `modal overflow at ${width}x${height} ${theme}`);
      assert.equal(metrics.footerOverflow, false, `footer overflow at ${width}x${height} ${theme}`);
      assert.ok(metrics.primary && metrics.primary.h >= 44 && metrics.primary.w >= 44, `primary target <44px: ${JSON.stringify(metrics.primary)}`);
      assert.ok(metrics.check && metrics.check.h >= 44 && metrics.check.w >= 44, `check target <44px: ${JSON.stringify(metrics.check)}`);
      assert.ok(metrics.hide && metrics.hide.h >= 44 && metrics.hide.w >= 44, `hide target <44px: ${JSON.stringify(metrics.hide)}`);
      assert.ok(metrics.primary.left >= metrics.footerLeft - 1 && metrics.primary.right <= metrics.footerRight + 1);
      assert.notEqual(metrics.primaryBg, 'rgba(0, 0, 0, 0)');
      assert.notEqual(metrics.primaryBg, metrics.primaryColor);
    }
  }
});
