// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser, hub;
let timeZone, day1, day2, day1StartISO, day1EndISO, day2StartISO, day2EndISO, clockStart;

function pickSafeTZ() {
  const utcHour = new Date().getUTCHours();
  return utcHour >= 2 && utcHour <= 21 ? 'UTC' : 'America/New_York';
}

function formatYMDInTZ(date, tz) {
  const parts = new Intl.DateTimeFormat('en-CA', {
    timeZone: tz, year: 'numeric', month: '2-digit', day: '2-digit'
  }).formatToParts(date);
  const get = (type) => parts.find((p) => p.type === type).value;
  return `${get('year')}-${get('month')}-${get('day')}`;
}

function shiftYMD(ymd, deltaDays) {
  const d = new Date(`${ymd}T12:00:00Z`);
  d.setUTCDate(d.getUTCDate() + deltaDays);
  return d.toISOString().slice(0, 10);
}

function zonedTimeToDate(ymd, h, m, s, ms, tz) {
  if (tz === 'UTC') {
    return new Date(`${ymd}T${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}.${String(ms).padStart(3, '0')}Z`);
  }
  const [Y, M, D] = ymd.split('-').map(Number);
  let guess = Date.UTC(Y, M - 1, D, h, m, s, ms);
  for (let i = 0; i < 3; i++) {
    const parts = new Intl.DateTimeFormat('en-US', {
      timeZone: tz, hourCycle: 'h23',
      year: 'numeric', month: '2-digit', day: '2-digit',
      hour: '2-digit', minute: '2-digit', second: '2-digit'
    }).formatToParts(new Date(guess));
    const num = (t) => Number(parts.find((p) => p.type === t).value);
    const asUTC = Date.UTC(num('year'), num('month') - 1, num('day'), num('hour'), num('minute'), num('second'), ms);
    const desired = Date.UTC(Y, M - 1, D, h, m, s, ms);
    guess += desired - asUTC;
  }
  return new Date(guess);
}

async function postNote(body, sourceDevice = 'remote-phone') {
  const data = new FormData();
  data.set('body', body);
  data.set('source_device', sourceDevice);
  const res = await fetch(`${hub.baseURL}/api/v1/channels/general/items`, { method: 'POST', body: data });
  assert.ok(res.ok, `POST item failed: ${res.status}`);
  return res.json();
}

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });

  timeZone = pickSafeTZ();
  day2 = formatYMDInTZ(new Date(), timeZone);
  day1 = shiftYMD(day2, -1);
  day1StartISO = zonedTimeToDate(day1, 0, 0, 0, 0, timeZone).toISOString();
  day1EndISO = zonedTimeToDate(day1, 23, 59, 59, 999, timeZone).toISOString();
  day2StartISO = zonedTimeToDate(day2, 0, 0, 0, 0, timeZone).toISOString();
  day2EndISO = zonedTimeToDate(day2, 23, 59, 59, 999, timeZone).toISOString();
  clockStart = zonedTimeToDate(day1, 23, 59, 39, 0, timeZone);

  const preMidnightISO = zonedTimeToDate(day1, 23, 59, 35, 0, timeZone).toISOString();
  const seeded = await postNote('Pre-midnight note from Day 1');
  execFileSync('sqlite3', [
    join(hub.home, 'wzyrm.db'),
    `UPDATE items SET created_at = '${preMidnightISO}', updated_at = '${preMidnightISO}' WHERE id = '${seeded.id}';`
  ]);
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

function isItemsPath(pathname) {
  return pathname === '/api/v1/items' || /^\/api\/v1\/channels\/[^/]+\/items$/.test(pathname);
}

async function openAtPreMidnight(t) {
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    timezoneId: timeZone,
    viewport: { width: 1280, height: 800 },
    serviceWorkers: 'block'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  page.setDefaultTimeout(8000);
  await page.clock.install({ time: clockStart });

  const itemQueries = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (isItemsPath(url.pathname) && req.method() === 'GET') {
      itemQueries.push({
        after: url.searchParams.get('after'),
        before: url.searchParams.get('before')
      });
    }
  });

  await page.goto('/');
  await page.locator('main textarea').waitFor();
  await page.getByText('Pre-midnight note from Day 1').waitFor();
  return { page, itemQueries };
}

test('open Today date filter rolls over across local midnight and shows remote and local notes (#35)', async (t) => {
  const { page, itemQueries } = await openAtPreMidnight(t);
  const feed = page.locator('[data-wzyrm-part="feed"]');

  const dateBtn = page.locator('[data-utility="date"], [aria-label="Filter by date"]').first();
  await dateBtn.click();
  const popover = page.locator('[data-date-filter-popover]');
  await popover.waitFor({ state: 'visible' });

  itemQueries.length = 0;
  await popover.locator('.presets button', { hasText: 'Today' }).click();

  const clearChip = page.locator('[data-date-filter-clear]');
  await clearChip.waitFor({ state: 'visible' });
  assert.equal((await clearChip.innerText()).trim(), 'Today');
  await feed.getByText('Pre-midnight note from Day 1').waitFor();
  assert.ok(
    itemQueries.some((q) => q.after === day1StartISO && q.before === day1EndISO),
    `expected Day 1 query (${day1StartISO}..${day1EndISO}), got ${JSON.stringify(itemQueries)}`
  );

  // Tick past local midnight (23:59:39 -> 00:00:09 next day) without navigating away.
  itemQueries.length = 0;
  const rolloverReq = page.waitForRequest((req) => {
    const url = new URL(req.url());
    return isItemsPath(url.pathname) && req.method() === 'GET' &&
      url.searchParams.get('after') === day2StartISO && url.searchParams.get('before') === day2EndISO;
  });

  await page.clock.fastForward('00:00:30');
  await rolloverReq;

  await feed.getByText('Pre-midnight note from Day 1').waitFor({ state: 'hidden' });
  assert.equal((await clearChip.innerText()).trim(), 'Today');

  // Save a note from another client and a second note from the local composer.
  await postNote('Remote note after midnight');
  await feed.getByText('Remote note after midnight').waitFor();

  const composer = page.locator('main textarea').first();
  await composer.click();
  await composer.fill('Local composer note after midnight');
  await composer.press('Enter');
  await feed.getByText('Local composer note after midnight').waitFor();

  assert.equal(await feed.getByText('Pre-midnight note from Day 1').count(), 0);
  assert.ok(await feed.getByText('Remote note after midnight').isVisible());
  assert.ok(await feed.getByText('Local composer note after midnight').isVisible());
  assert.ok(await feed.getByText('Today', { exact: true }).isVisible());
  assert.equal(await feed.getByText('Yesterday', { exact: true }).count(), 0);

  // Reopen the popover and verify Today preset and current calendar date reflect Day 2.
  await dateBtn.click();
  await popover.waitFor({ state: 'visible' });
  assert.equal(await popover.locator('.presets button', { hasText: 'Today' }).getAttribute('aria-pressed'), 'true');
  assert.equal(await popover.locator(`button[data-day="${day2}"]`).getAttribute('aria-current'), 'date');
});

test('explicit fixed calendar date stays pinned to original day across local midnight (#35)', async (t) => {
  const { page, itemQueries } = await openAtPreMidnight(t);
  const feed = page.locator('[data-wzyrm-part="feed"]');

  const dateBtn = page.locator('[data-utility="date"], [aria-label="Filter by date"]').first();
  await dateBtn.click();
  const popover = page.locator('[data-date-filter-popover]');
  await popover.waitFor({ state: 'visible' });
  await popover.locator('.modes button', { hasText: 'Exact' }).click();
  await popover.locator(`button[data-day="${day1}"]`).click();

  itemQueries.length = 0;
  await popover.locator('button[type="submit"]').click();

  const clearChip = page.locator('[data-date-filter-clear]');
  await clearChip.waitFor({ state: 'visible' });
  assert.equal((await clearChip.innerText()).trim(), 'Today');
  await feed.getByText('Pre-midnight note from Day 1').waitFor();
  assert.ok(
    itemQueries.some((q) => q.after === day1StartISO && q.before === day1EndISO),
    `expected pinned Day 1 query, got ${JSON.stringify(itemQueries)}`
  );

  // Tick across local midnight: query must NOT roll over to Day 2.
  itemQueries.length = 0;
  await page.clock.fastForward('00:00:30');
  await page.waitForTimeout(400);

  const rolled = itemQueries.filter((q) => q.after === day2StartISO || q.before === day2EndISO);
  assert.equal(rolled.length, 0, `fixed date unexpectedly rolled over: ${JSON.stringify(rolled)}`);
  assert.notEqual((await clearChip.innerText()).trim(), 'Today');
  assert.ok(await feed.getByText('Pre-midnight note from Day 1').isVisible());
  assert.ok(await feed.getByText('Yesterday', { exact: true }).isVisible());

  // New Day 2 remote note must remain excluded from the pinned Day 1 feed.
  await postNote('Day 2 note excluded by fixed Day 1 filter');
  await page.waitForTimeout(400);
  assert.equal(await feed.getByText('Day 2 note excluded by fixed Day 1 filter').count(), 0);
});

test('open 7d relative preset rolls over its window across local midnight (#35)', async (t) => {
  const { page } = await openAtPreMidnight(t);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  const expectedAfter = zonedTimeToDate(shiftYMD(day2, -6), 0, 0, 0, 0, timeZone).toISOString();

  const dateBtn = page.locator('[data-utility="date"], [aria-label="Filter by date"]').first();
  await dateBtn.click();
  const popover = page.locator('[data-date-filter-popover]');
  await popover.waitFor({ state: 'visible' });
  await popover.locator('.presets button', { hasText: '7d' }).click();

  const clearChip = page.locator('[data-date-filter-clear]');
  await clearChip.waitFor({ state: 'visible' });
  assert.equal((await clearChip.innerText()).trim(), 'Last 7d');

  const rolloverReq = page.waitForRequest((req) => {
    const url = new URL(req.url());
    return isItemsPath(url.pathname) && req.method() === 'GET' &&
      url.searchParams.get('after') === expectedAfter && url.searchParams.get('before') === day2EndISO;
  });

  await page.clock.fastForward('00:00:30');
  await rolloverReq;
  assert.equal((await clearChip.innerText()).trim(), 'Last 7d');

  await postNote('Remote note inside rolled 7d window');
  await feed.getByText('Remote note inside rolled 7d window').waitFor();
  assert.ok(await feed.getByText('Pre-midnight note from Day 1').isVisible());
});

test('tab resume across a day boundary rolls over active Today filter via focus/visibilitychange (#35)', async (t) => {
  const { page } = await openAtPreMidnight(t);
  const feed = page.locator('[data-wzyrm-part="feed"]');

  const dateBtn = page.locator('[data-utility="date"], [aria-label="Filter by date"]').first();
  await dateBtn.click();
  const popover = page.locator('[data-date-filter-popover]');
  await popover.waitFor({ state: 'visible' });
  await popover.locator('.presets button', { hasText: 'Today' }).click();
  await feed.getByText('Pre-midnight note from Day 1').waitFor();

  // Simulate OS sleep/wake jumping wall clock past midnight without firing intermediate timers.
  const rolloverReq = page.waitForRequest((req) => {
    const url = new URL(req.url());
    return isItemsPath(url.pathname) && req.method() === 'GET' &&
      url.searchParams.get('after') === day2StartISO && url.searchParams.get('before') === day2EndISO;
  });
  await page.clock.setSystemTime(zonedTimeToDate(day2, 9, 15, 0, 0, timeZone));
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await rolloverReq;

  await feed.getByText('Pre-midnight note from Day 1').waitFor({ state: 'hidden' });
  assert.equal((await page.locator('[data-date-filter-clear]').innerText()).trim(), 'Today');
});
