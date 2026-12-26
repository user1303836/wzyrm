// Run with Playwright, ffmpeg and WZYRM_TEST_DAEMON pointing to the newly built daemon.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { execFileSync, spawn } from 'node:child_process';
import { mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';

const { chromium } = createRequire(import.meta.url)('playwright');
const screenshots = process.env.WZYRM_TEST_SCREENSHOTS;
let browser, daemon, home, baseURL, reference, screenshot, transcript, note, article;

async function api(path, data, method = data ? 'POST' : 'GET') {
  const init = { method };
  if (data instanceof FormData) init.body = data;
  else if (data) {
    init.body = JSON.stringify(data);
    init.headers = { 'Content-Type': 'application/json' };
  }
  const res = await fetch(baseURL + '/api/v1' + path, init);
  if (!res.ok) throw new Error(path + ' ' + (await res.text()));
  return res.json();
}

async function post(body, name, bytes, device = 'Studio Mac') {
  const data = new FormData();
  data.append('body', body);
  data.append('source_device', device);
  if (name) data.append('files', new Blob([bytes]), name);
  return api('/channels/general/items', data);
}

async function seed() {
  const page = await browser.newPage();
  async function artwork(ink, paper, title, width = 560, height = 720, mime = 'image/png') {
    const base64 = await page.evaluate(
      ({ ink, paper, title, width, height, mime }) => {
        const canvas = document.createElement('canvas');
        canvas.width = width;
        canvas.height = height;
        const ctx = canvas.getContext('2d');
        ctx.fillStyle = paper;
        ctx.fillRect(0, 0, width, height);
        ctx.fillStyle = ink;
        ctx.font = 'bold 15px sans-serif';
        ctx.fillText('FIELD RECORDINGS     /     2026', 34, 44);
        ctx.font = 'bold 55px sans-serif';
        ctx.fillText(title, 30, 113);
        ctx.strokeStyle = ink;
        ctx.lineWidth = 6;
        for (let y = 0; y < 30; y++) {
          ctx.beginPath();
          for (let i = 0; i < width - 68; i++) {
            const t = i / (width - 68);
            ctx.lineTo(
              i + 34,
              218 + (y * (height - 370)) / 30 - Math.sin(Math.PI * t) * Math.sin(Math.PI * (t * 5 + y / 13)) * 68
            );
          }
          ctx.stroke();
        }
        ctx.fillRect(35, height - 97, width - 70, 2);
        ctx.font = '22px sans-serif';
        ctx.fillText('Sidechain compression', 35, height - 49);
        return canvas.toDataURL(mime, 0.92).split(',')[1];
      },
      { ink, paper, title, width, height, mime }
    );
    return Buffer.from(base64, 'base64');
  }

  const blue = ['#fcddb8', '#255bbf', 'Blue Hour'];
  reference = await artwork(...blue);
  const other = await artwork('#183d35', '#93cfb5', 'Lake Effect', 710, 560);
  const orange = await artwork('#392636', '#f89043', 'Afterglow');
  const near = await artwork(...blue, 560, 720, 'image/jpeg');
  await page.close();
  await post('Sleeve studies', 'Lake Effect.png', other);
  await post('First proof', 'Blue Hour.jpg', near);
  await post('Print master', 'Blue Hour final.png', reference);
  await post('Sleeve studies', 'Afterglow.png', orange);
  screenshot = await post('Mixing console', 'Screenshot 2026-10-21.png', reference, 'iPhone');
  const path = join(home, 'clip.webm');
  execFileSync('ffmpeg', [
    '-hide_banner',
    '-loglevel',
    'error',
    '-f',
    'lavfi',
    '-i',
    'color=c=0x22485a:s=320x180:d=890:r=1',
    '-c:v',
    'libvpx',
    '-g',
    '5',
    path
  ]);
  const video = await readFile(path);
  transcript = await post('https://www.youtube.com/watch?v=exampleID', 'Mixing electronic drums.webm', video);
  const subtitles = await post('https://youtu.be/anotherID', 'tutorial.srt', 'timed words');
  await post('Saved phrase: images yesterday');
  const wav = execFileSync('ffmpeg', [
    '-hide_banner',
    '-loglevel',
    'error',
    '-f',
    'lavfi',
    '-i',
    'sine=d=0.2',
    '-f',
    'wav',
    'pipe:1'
  ]);
  await post('Percussion', 'kick.wav', wav);
  note = await post(
    [
      'Mixing notes',
      ...Array.from({ length: 45 }, (_, i) => 'Take ' + (i + 1) + ' • Check levels before bouncing.'),
      'The low end feels crowded. Try sidechain compression on the bass. Keep the attack short.',
      ...Array.from({ length: 24 }, (_, i) => 'Bus ' + (i + 1) + ' • Check output on headphones.')
    ].join('\n')
  );
  article = await post('https://example.invalid/dynamics');
  const paragraphs = Array.from(
    { length: 35 },
    (_, i) => 'Listen to the balance between the kick and the bass in take ' + (i + 1) + '.'
  );
  paragraphs[0] = 'The sidechain is an input to the detector.';
  paragraphs.splice(
    26,
    0,
    'Start with a dry signal.',
    'Use sidechain compression to make room for the kick.',
    'Listen for the tail of the bass.'
  );
  const text = paragraphs.join('\n\n');
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout=5000');
    const yesterday = new Date();
    yesterday.setDate(yesterday.getDate() - 1);
    db.prepare('UPDATE items SET created_at=? WHERE id=?').run(yesterday.toISOString(), screenshot.id);
    db.prepare("UPDATE link_embeds SET status='ready',title=?,article_text=?,article_markdown=? WHERE item_id=?").run(
      'A guide to dynamics',
      text,
      text.replaceAll('sidechain', '**sidechain**'),
      article.id
    );
  } finally {
    db.close();
  }
  await api('/items/' + article.id, { body: 'Reference ' + article.body }, 'PATCH');
  const patch = (item, data) => api('/attachments/' + item.attachments[0].id + '/text', data, 'PATCH');
  await patch(screenshot, {
    extracted_text:
      'Channel strip\n'.repeat(72) +
      'Dynamics • Routing\nEnable sidechain compression on input 2.\nAttack 15 ms • Release 120 ms\nOutput level\n' +
      Array.from({ length: 15 }, (_, i) => 'Fader ' + i).join('\n')
  });
  await patch(transcript, {
    transcript_cues: [
      { start_ms: 1250, text: 'Synth basics.' },
      { start_ms: 872000, text: 'The benefit of sidechain compression here is a clearer attack.' }
    ]
  });
  await patch(subtitles, { transcript_cues: [{ start_ms: 52100, text: 'External cue fallback' }] });
  for (let i = 0; i < 100; i++) {
    const hit = await api('/items/' + transcript.id);
    if (hit.attachments[0].duration_ms > 872000) return;
    await delay(100);
  }
  throw new Error('Video was not indexed');
}

before(async () => {
  const binary = resolve(process.env.WZYRM_TEST_DAEMON);
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const listen = '127.0.0.1:' + socket.address().port;
  await new Promise(done => socket.close(done));
  baseURL = 'http://' + listen;
  home = await mkdtemp(join(tmpdir(), 'wzyrm-recall-'));
  await writeFile(join(home, 'config.toml'), '[media]\nenable_unfurl = false\nauto_download_media = false\n');
  daemon = spawn(binary, ['--data-dir', home, '--listen', listen, '--ts-mode', 'none'], {
    env: {
      HOME: home,
      PATH: process.env.PATH,
      WZYRM_DATA_DIR: home,
      WZYRM_LAN_DISCOVERY: 'false',
      WZYRM_AUTO_DOWNLOAD_MEDIA: 'false'
    },
    stdio: 'inherit'
  });
  await once(daemon, 'spawn');
  for (let i = 0; i < 100; ++i) {
    if (daemon.exitCode !== null) throw new Error('Test hub exited');
    if (
      await fetch(baseURL)
        .then(r => r.ok)
        .catch(() => false)
    )
      break;
    await delay(50);
  }
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  if (screenshots) await mkdir(screenshots, { recursive: true });
  await seed();
});

after(async () => {
  await browser?.close();
  if (daemon?.pid && daemon.exitCode === null) {
    const exit = once(daemon, 'exit');
    daemon.kill();
    await exit;
  }
  if (home) await rm(home, { recursive: true, force: true });
});

async function workspace(t, onBootstrap) {
  const page = await browser.newPage({ baseURL, viewport: { width: 1350, height: 870 }, serviceWorkers: 'block' });
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => {
    await page.close();
    assert.deepEqual(errors, []);
  });
  if (onBootstrap) await page.route('**/api/v1/bootstrap', onBootstrap, { times: 1 });
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  return page;
}

const qf = page => page.locator('[data-wzyrm-part="quick-find"]');
const button = (page, name) => qf(page).getByRole('button', { name, exact: true });
async function find(page, query = '') {
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const input = page.getByRole('combobox', { name: 'Quick Find' });
  await input.waitFor();
  if (query) {
    const load = page.waitForResponse(r => r.url().includes('/api/v1/search?'));
    await input.fill(query);
    await load;
  }
  await page.locator('#qf-results[aria-busy="false"]').waitFor();
  return input;
}

async function capture(page, file) {
  if (!screenshots) return;
  await page.mouse.move(1, 1);
  await page.evaluate(async () =>
    Promise.all([...document.querySelectorAll('[data-wzyrm-part="quick-find"] img')].map(img => img.decode().catch(() => {})))
  );
  await page.screenshot({ path: join(screenshots, file + '.png'), animations: 'disabled' });
}

test('editable filters and result palette', async t => {
  const page = await workspace(t);
  const input = await find(page);
  await button(page, 'Images').click();
  await button(page, 'Edit Images').waitFor();
  await button(page, 'Portrait').click();
  await button(page, 'Edit Portrait').waitFor();
  await qf(page).getByRole('option', { name: 'Afterglow.png' }).waitFor();
  await capture(page, '01-filters-light');
  await button(page, 'Filter by color #255bbf').click();
  await button(page, 'Edit #255bbf').waitFor();
  await qf(page).getByRole('option', { name: 'Blue Hour final.png' }).waitFor();
  assert.equal(await qf(page).getByRole('option', { name: 'Afterglow.png' }).count(), 0);
  await input.press('Backspace');
  await button(page, 'Edit Portrait').click();
  await page.locator('[data-filter-menu]').getByRole('button', { name: 'Landscape' }).click();
  await qf(page).getByRole('option', { name: 'Lake Effect.png' }).waitFor();
  await button(page, 'Remove Landscape').click();
  await button(page, 'Images').click();
  assert.equal(await qf(page).locator('.chip').count(), 0);
});

test('all six phrases, deliberate literal search and structured syntax', async t => {
  const page = await workspace(t);
  const input = await find(page);
  const examples = [
    ['images yesterday', ['Images', 'Yesterday'], 'Screenshot 2026-10-21.png'],
    ['wav last week', ['.wav', 'Last 7 days'], 'kick.wav'],
    ['youtube synth', ['YouTube'], 'Mixing electronic drums.webm'],
    ['screenshots from phone', ['Screenshot', 'From phone'], 'Screenshot 2026-10-21.png'],
    ['videos over 10 minutes', ['Videos', '10 min or more'], 'Mixing electronic drums.webm'],
    ['blue portrait', ['Blue', 'Portrait'], 'Blue Hour final.png'],
    [
      'type:image after:7d device:phone in:#general is:screenshot ext:png',
      ['Images', 'After 7d', 'From phone', 'In #general', 'Screenshot', '.png'],
      'Screenshot 2026-10-21.png'
    ]
  ];
  for (const [query, labels, name] of examples) {
    await input.pressSequentially(query);
    for (const label of labels) await button(page, 'Edit ' + label).waitFor();
    await qf(page).getByRole('option', { name }).waitFor();
    if (query === 'images yesterday') {
      await button(page, 'Search literally').click();
      assert.equal(await input.inputValue(), query);
      await qf(page).getByRole('option', { name: 'Saved phrase: images yesterday' }).waitFor();
    }
    await button(page, 'Clear query').click();
  }
  await input.pressSequentially('bluebird');
  assert.equal(await input.inputValue(), 'bluebird');
  await input.fill('"blue portrait"');
  assert.equal(await qf(page).locator('.chip').count(), 0);
});

test('filter menus choose a date, channel, device, color and format without typing syntax', async t => {
  const page = await workspace(t);
  await find(page);
  const menu = page.locator('[data-filter-menu]');
  for (const [panel, value] of [
    ['When', 'Yesterday'],
    ['Where', '#general'],
    ['Device', 'Phone'],
    ['Color', 'Blue'],
    ['Format', '.png']
  ]) {
    await button(page, panel).click();
    await menu.getByRole('button', { name: value, exact: true }).click();
  }
  await qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' }).waitFor();
  assert.equal(await qf(page).locator('.chip').count(), 5);
  await button(page, 'Edit Yesterday').click();
  await menu.getByRole('button', { name: 'Today' }).click();
  await qf(page)
    .getByText(/No matches/)
    .waitFor();
  await inputEscape(page);
});

async function inputEscape(page) {
  await page.keyboard.press('Escape');
  await qf(page).waitFor({ state: 'hidden' });
}

test('channel scope works before bootstrap and duration is editable from keyboard search', async t => {
  const held = Promise.withResolvers();
  const page = await workspace(t, route => held.resolve(route));
  await page.keyboard.press('Control+f');
  await button(page, 'Edit channel #general').waitFor();
  await (await held.promise).continue();
  const input = qf(page).getByRole('combobox', { name: 'Quick Find' });
  await input.press('Backspace');
  assert.equal(await button(page, 'Remove channel scope').count(), 0);
  await inputEscape(page);
  await page.keyboard.press('Control+k');
  await button(page, 'Videos').click();
  await button(page, 'More').click();
  const menu = page.locator('[data-filter-menu]');
  const duration = menu.getByRole('spinbutton', { name: 'Duration' });
  await duration.fill('10');
  await duration.press('Enter');
  await qf(page).getByRole('option', { name: 'Mixing electronic drums.webm' }).waitFor();
  await button(page, 'Edit 10 min or more').click();
  await menu.getByLabel('Duration comparison').selectOption('<');
  await duration.press('Enter');
  await button(page, 'Edit Under 10 min').waitFor();
  await qf(page).getByText(/No matches/).waitFor();
  await input.press('Backspace');
  await button(page, 'Edit Videos').waitFor();
  await qf(page).getByRole('option', { name: 'Mixing electronic drums.webm' }).waitFor();
});

test('drop a reference, refine without re-uploading and leave the composer untouched', async t => {
  const page = await workspace(t);
  const requests = [];
  page.on('request', req => {
    if (req.url().includes('/api/v1/search/similar')) requests.push(req.headers()['content-type']);
  });
  await find(page);
  const transfer = await page.evaluateHandle(base64 => {
    const dt = new DataTransfer();
    const bytes = Uint8Array.from(atob(base64), c => c.charCodeAt(0));
    dt.items.add(new File([bytes], 'reference.png', { type: 'image/png' }));
    return dt;
  }, reference.toString('base64'));
  await qf(page).dispatchEvent('dragover', { dataTransfer: transfer });
  await qf(page).getByText('Find duplicates and similar images').waitFor();
  await qf(page).dispatchEvent('drop', { dataTransfer: transfer });
  await transfer.dispose();
  await qf(page).getByText('Exact duplicates').waitFor();
  await qf(page).getByText('Visually similar').waitFor();
  await qf(page).getByRole('option', { name: 'Blue Hour.jpg' }).waitFor();
  assert.equal(await qf(page).getByRole('option').count(), 3);
  await capture(page, '03-visual-search');
  await button(page, 'Screenshot').click();
  await qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' }).waitFor();
  assert.equal(await qf(page).getByRole('option').count(), 1);
  assert.deepEqual(requests, ['image/png', 'application/json']);
  await inputEscape(page);
  assert.equal(await page.getByRole('button', { name: 'Remove reference.png' }).count(), 0);
});

test('Back restores literal Quick Find words without turning them into filters', async t => {
  const page = await workspace(t);
  const input = await find(page, 'images yesterday');
  await button(page, 'Search literally').click();
  const hit = qf(page).getByRole('option', { name: 'Saved phrase: images yesterday' });
  await hit.waitFor();
  await input.press('Enter');
  await qf(page).waitFor({ state: 'detached' });
  await page.goBack();
  await input.waitFor();
  assert.equal(await input.inputValue(), 'images yesterday');
  await button(page, 'Use filters').waitFor();
  await hit.waitFor();
  assert.equal(await hit.getAttribute('aria-selected'), 'true');
});

test('Back restores a refined visual Quick Find from its signature without uploading the image again', async t => {
  const page = await workspace(t);
  // Resolving the startup library also refreshes any already-open visual search.
  await page.waitForURL('**/#channel/general');
  const requests = [];
  page.on('request', req => {
    if (req.url().includes('/api/v1/search/similar')) requests.push(req.headers()['content-type']);
  });
  const input = await find(page);
  await qf(page).locator('input[type=file]').setInputFiles({
    name: 'reference.png', mimeType: 'image/png', buffer: reference
  });
  await qf(page).getByText('Exact duplicates').waitFor();
  await button(page, 'Screenshot').click();
  const hit = qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' });
  await hit.waitFor();
  await input.press('Enter');
  await qf(page).waitFor({ state: 'detached' });
  await page.goBack();
  await input.waitFor();
  assert.equal(await button(page, 'Remove reference image').count(), 1);
  await button(page, 'Edit Screenshot').waitFor();
  await hit.waitFor();
  assert.equal(await hit.getAttribute('aria-selected'), 'true');
  assert.deepEqual(requests, ['image/png', 'application/json', 'application/json']);
});

test('image context action and Inspector swatches preserve hex copy', async t => {
  const page = await workspace(t);
  const image = page.locator(`article[data-item-id="${screenshot.id}"] img`).first();
  await image.click({ button: 'right' });
  await page.getByText('More like this', { exact: true }).click();
  await qf(page).getByText('Exact duplicates').waitFor();
  await qf(page).getByText('Visually similar').waitFor();
  assert.equal(await qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' }).count(), 0);
  await inputEscape(page);
  await image.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Inspect', exact: true }).click();
  const swatch = page.locator('[data-inspector-colors]').getByRole('button', { name: 'Find images with #255bbf' });
  await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
  await swatch.click({ button: 'right' });
  await page.waitForFunction(async () => (await navigator.clipboard.readText()) === '#255bbf');
  await swatch.click();
  await button(page, 'Edit #255bbf').waitFor();
  await qf(page).getByRole('option', { name: 'Blue Hour final.png' }).waitFor();
});

test('image grid actions compare the selected file and keep filters when replacing the reference', async t => {
  const page = await workspace(t);
  await find(page, 'images');
  await button(page, 'Grid view').click();
  await qf(page).getByRole('option', { name: 'Blue Hour final.png' }).click({ button: 'right' });
  await qf(page).getByRole('menuitem', { name: 'More like this' }).click();
  await qf(page).getByText('Exact duplicates').waitFor();
  assert.equal(await qf(page).getByRole('option', { name: 'Blue Hour final.png' }).count(), 0);
  await button(page, 'Screenshot').click();
  await qf(page).locator('input[type="file"]').setInputFiles({
    name: 'replacement.png',
    mimeType: 'image/png',
    buffer: reference
  });
  await qf(page).getByText('replacement.png').waitFor();
  await button(page, 'Edit Screenshot').waitFor();
  await qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' }).waitFor();
  assert.equal(await qf(page).getByRole('option').count(), 1);
});

async function match(page, source) {
  const row = qf(page)
    .locator('[role="option"]')
    .filter({ has: page.locator(`[data-source="${source}"]`) });
  await row.waitFor();
  const highlighted = await row.locator('.excerpt mark').allTextContents();
  assert.deepEqual(
    highlighted.map(word => word.toLowerCase()),
    ['sidechain', 'compression']
  );
  return row;
}

async function verifyPassage(page, name, selector) {
  await page.waitForFunction(
    ({ name, selector }) => {
      const scroller = document.querySelector(selector);
      const highlights = CSS.highlights.get(name);
      if (!scroller || !(scroller.scrollTop > 0) || !highlights || highlights.size < 2) return false;
      const bounds = scroller.getBoundingClientRect();
      return [...highlights].every(r => {
        const b = r.getBoundingClientRect();
        return b.top >= bounds.top && b.bottom <= bounds.bottom;
      });
    },
    { name, selector }
  );
  assert.deepEqual(await page.evaluate(key => Array.from(CSS.highlights.get(key), r => r.toString().toLowerCase()), name), [
    'sidechain',
    'compression'
  ]);
}

test('dark match excerpts and a seek to 14:32 in the local video', async t => {
  const page = await workspace(t);
  await page.evaluate(() => {
    document.documentElement.dataset.theme = 'dark';
    document.documentElement.classList.add('dark');
    document.documentElement.style.colorScheme = 'dark';
  });
  await find(page, 'sidechain compression');
  for (const source of ['ocr', 'article', 'body', 'transcript']) await match(page, source);
  const row = await match(page, 'transcript');
  await row.getByText('YouTube · 14:32').waitFor();
  await (await match(page, 'ocr')).hover();
  await capture(page, '02-why-matched-dark');
  await row.click();
  const video = page.locator('[data-wzyrm-part="lightbox"] video');
  await video.waitFor();
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-wzyrm-part="lightbox"] video');
    return el && !el.seeking && el.currentTime >= 872 && el.currentTime < 876 && !el.paused;
  });
});

test('OCR opens and scrolls the recognized text panel', async t => {
  const page = await workspace(t);
  await find(page, 'sidechain compression');
  await (await match(page, 'ocr')).click();
  await page.locator('[data-wzyrm-part="lightbox"] button[aria-pressed="true"]').getByText('Text').waitFor();
  await verifyPassage(page, 'search-match', '.recognized');
  await page.keyboard.press('Escape');
  await page.locator('.recognized').waitFor({ state: 'hidden' });
  assert.equal(await page.evaluate(() => CSS.highlights.has('search-match')), false);
});

test('Reader opens the archived passage across bold and plain text', async t => {
  const page = await workspace(t);
  await find(page, 'sidechain compression');
  await (await match(page, 'article')).click();
  await page.locator('[data-wzyrm-part="reader"]').waitFor();
  await verifyPassage(page, 'search-match', '[data-wzyrm-part="reader"] :has(>article)');
});

test('note jump highlights the matching passage in a tall post', async t => {
  const page = await workspace(t);
  await find(page, 'sidechain compression');
  await (await match(page, 'body')).click();
  await verifyPassage(page, 'note-match', '[data-wzyrm-part="feed"]');
  assert.equal(
    await page.evaluate(
      () => [...CSS.highlights.get('note-match')][0].startContainer.parentElement.closest('article').dataset.itemId
    ),
    note.id
  );
});

test('external YouTube transcript opens a timestamp URL without requesting YouTube', async t => {
  const page = await workspace(t);
  await page.evaluate(() => {
    window.open = url => {
      window.testTarget = url;
    };
  });
  const input = await find(page, 'external cue');
  await input.press('Enter');
  await page.waitForFunction(() => window.testTarget);
  assert.equal(await page.evaluate(() => window.testTarget), 'https://youtu.be/anotherID?t=52');
});

test('Enter during the search debounce follows the actual match', async t => {
  const page = await workspace(t);
  const input = await find(page);
  await input.fill('dynamics routing');
  await input.press('Enter');
  await page.locator('.recognized').waitFor();
  await page.waitForFunction(() => CSS.highlights.get('search-match')?.size === 2);
});

test('filters, palette and dismissal remain reachable on a narrow screen', async t => {
  const page = await workspace(t);
  const input = await find(page);
  await page.setViewportSize({ width: 360, height: 724 });
  await input.fill('images yesterday');
  await button(page, 'Filter by color #255bbf').click();
  await button(page, 'Edit #255bbf').click();
  const picker = page.locator('[data-filter-menu]');
  const box = await picker.boundingBox();
  assert.ok(box.x >= 0 && box.x + box.width <= 360 && box.y + box.height <= 724);
  await picker.getByRole('button', { name: 'Blue', exact: true }).click();
  await qf(page).getByRole('option', { name: 'Screenshot 2026-10-21.png' }).waitFor();
  assert.ok(await qf(page).evaluate(el => el.scrollWidth <= el.clientWidth));
  await button(page, 'Close Quick Find').click();
  await qf(page).waitFor({ state: 'hidden' });
});

test('detached Quick Find passes the selected excerpt to the main window through the desktop event contract', async t => {
  const context = await browser.newContext({ baseURL, serviceWorkers: 'block' });
  t.after(() => context.close());
  await context.route('**/*', route => (new URL(route.request().url()).origin === baseURL ? route.continue() : route.abort()));
  await context.addInitScript(() => localStorage.setItem('wzyrm_hub_url', location.origin));
  const main = await context.newPage();
  main.setDefaultTimeout(5000);
  await main.addInitScript(() => {
    window.handlers = {};
    window.__TAURI__ = {
      event: {
        listen: async (name, callback) => {
          window.handlers[name] = callback;
          return () => delete window.handlers[name];
        }
      }
    };
  });
  await main.goto('/');
  await main.locator('main textarea').waitFor();
  const floating = await context.newPage();
  floating.setDefaultTimeout(5000);
  await floating.exposeFunction('deliver', (name, payload) =>
    main.evaluate(({ name, payload }) => window.handlers[name]({ payload }), { name, payload })
  );
  await floating.addInitScript(() => {
    window.__TAURI__ = {
      event: {
        emitTo: async (target, name, data) => {
          if (target === 'main') await window.deliver(name, data);
        }
      },
      core: {
        invoke: async (cmd, args) => {
          if (cmd === 'get_hub_config') return { url: location.origin };
          if (cmd === 'open_quick_find_result') {
            await window.deliver('wzyrm://quick-find-result', args.result);
          }
        }
      }
    };
  });
  await floating.goto('/?mode=quick-find');
  await floating.getByRole('combobox', { name: 'Quick Find' }).fill('sidechain compression');
  await (await match(floating, 'article')).click();
  await main.locator('[data-wzyrm-part="reader"]').waitFor();
  await verifyPassage(main, 'search-match', '[data-wzyrm-part="reader"] :has(>article)');
});

test('an open visual search picks up older images as lazy indexing finishes', async t => {
  const ids = [];
  for (let i = 0; i < 9; i++) {
    const item = await post('Legacy jacket', 'Legacy art ' + i + '.png', reference);
    ids.push(item.id);
  }
  for (const id of ids) {
    for (let i = 0; i < 50; i++) {
      if ((await api('/items/' + id)).attachments[0].metadata?.dhash) break;
      await delay(50);
    }
  }
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout=5000');
    const unindex = db.prepare("UPDATE attachments SET metadata_json='{}' WHERE item_id=?");
    for (const id of ids) unindex.run(id);
  } finally {
    db.close();
  }
  const page = await workspace(t);
  const response = page.waitForResponse(r => r.url().includes('/api/v1/search?'));
  await find(page, 'color:blue legacy');
  assert.equal((await (await response).json()).indexing, true);
  await qf(page).getByRole('option', { name: 'Legacy art 8.png' }).waitFor();
  assert.equal(await qf(page).getByRole('option').count(), ids.length);
});

test('clipboard images and tracked URLs find saves without posting, with an exact literal exit', async t => {
  const page = await workspace(t);
  const input = await find(page);
  const before = await api('/items?limit=100');
  const tracked = 'https://www.example.invalid/dynamics/?utm_source=hn';
  const paste = png => input.evaluate((el, { png, tracked }) => {
    const data = new DataTransfer();
    if (png) data.items.add(new File([Uint8Array.from(atob(png), c => c.charCodeAt(0))], 'image.png', { type: 'image/png' }));
    data.setData('text/plain', tracked);
    return !el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
  }, { png, tracked });
  assert.ok(await paste(reference.toString('base64')));
  await qf(page).getByText('Similar to Clipboard image', { exact: true }).waitFor();
  await qf(page).getByText('Exact duplicates', { exact: true }).waitFor();
  await qf(page).getByRole('option', { name: 'Blue Hour final.png' }).waitFor();
  await button(page, 'Clear query').click();
  assert.ok(await paste());
  const result = qf(page).locator('[aria-selected="true"]');
  await result.getByText('Same page', { exact: true }).waitFor();
  assert.equal(await result.getAttribute('data-item-id'), article.id);
  await button(page, 'Search literally').click();
  assert.equal(await input.inputValue(), tracked);
  assert.equal(await paste(), false);
  assert.equal(await page.locator('main textarea').inputValue(), '');
  assert.equal((await api('/items?limit=100')).length, before.length);
});

test('a filename hit in a mixed post keeps Quick Find actions on the requested type', async t => {
  const data = new FormData();
  data.append('files', new Blob(['a note']), 'northferry.txt');
  data.append('files', new Blob([reference]), 'harbour.png');
  const post = await api('/channels/general/items', data);
  const image = post.attachments.find(file => file.kind === 'image');
  const page = await workspace(t);
  await find(page, 'type:image northferry');
  const result = qf(page).locator('[role="option"][data-item-id="' + post.id + '"]');
  await result.waitFor();
  assert.equal(await result.getAttribute('data-attachment-id'), image.id);
});

test('full usage history selects and re-drags a specific sibling from days ago', async t => {
  const data = new FormData();
  for (const name of ['First.png', 'Second.png']) data.append('files', new Blob([reference]), name);
  const item = await api('/channels/general/items', data);
  const target = item.attachments[1];
  for (const [i, file] of item.attachments.entries()) {
    await api('/usage', {
      item_id: item.id, attachment_id: file.id, action: 'drag',
      used_at: new Date(Date.now() - (4 - i) * 86400000).toISOString(), source_device: 'Studio Mac'
    });
  }
  const page = await workspace(t);
  const input = await find(page);
  await button(page, 'More').click();
  await page.locator('[data-filter-menu]').getByRole('button', { name: 'Recently used', exact: true }).click();
  await button(page, 'Edit Recently used').waitFor();
  await button(page, 'More').click();
  await page.locator('[data-filter-menu]').getByRole('button', { name: 'Last 7 days', exact: true }).click();
  await button(page, 'More').click();
  await page.locator('[data-filter-menu]').getByRole('button', { name: 'Dragged', exact: true }).click();
  await button(page, 'Edit Used in last 7 days').waitFor();
  await button(page, 'Edit Dragged').waitFor();
  await input.fill('Second');
  const result = qf(page).locator('[role="option"][aria-selected="true"]');
  await result.getByText('Dragged 3d ago', { exact: true }).waitFor();
  assert.equal(await result.getAttribute('data-attachment-id'), target.id);
  assert.equal(await qf(page).locator('[data-item-id="' + item.id + '"]').count(), 1);
  await api('/usage', {
    item_id: item.id, attachment_id: target.id, action: 'drag',
    used_at: new Date(Date.now() - 2 * 86400000).toISOString(), source_device: 'Laptop'
  });
  await result.getByText('Dragged 2d ago', { exact: true }).waitFor();
  assert.match(await result.innerText(), /Laptop/);
  const stored = page.waitForResponse(r => r.url().endsWith('/api/v1/usage') && r.request().method() === 'POST');
  const id = await result.evaluate(el => {
    const dataTransfer = new DataTransfer();
    el.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
    el.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    return dataTransfer.getData('application/x-wzyrm-attachment');
  });
  assert.equal(id, target.id);
  assert.equal((await stored).status(), 201);
  assert.equal((await api('/usage?limit=1'))[0].last_used.attachment_id, target.id);
  await result.hover();
  assert.equal((await page.request.delete('/api/v1/attachments/' + target.id)).status(), 200);
  await qf(page).getByText(/No matches/).waitFor();
  assert.equal(await qf(page).getByRole('option').count(), 0);
});
