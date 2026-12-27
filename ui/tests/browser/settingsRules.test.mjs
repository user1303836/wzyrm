// Run with Playwright on NODE_PATH and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;

before(async () => {
  browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH || undefined,
    headless: true
  });
});

after(async () => {
  await browser?.close();
});

async function openClient(context, hubBaseURL) {
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  await page.goto(hubBaseURL);
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function freshPair(t) {
  const hub = await startHub();
  const ctxA = await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  const ctxB = await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block' });
  const errors = [];
  t.after(async () => {
    await ctxA.close();
    await ctxB.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  const [clientA, clientB] = await Promise.all([
    openClient(ctxA, hub.baseURL),
    openClient(ctxB, hub.baseURL)
  ]);
  clientA.on('pageerror', e => errors.push(e.message));
  clientB.on('pageerror', e => errors.push(e.message));
  return { clientA, clientB, hub };
}

async function openRulesTab(page) {
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  const settings = page.getByRole('dialog', { name: 'Settings' });
  await settings.waitFor();
  await settings.getByRole('button', { name: 'Rules', exact: true }).click();
  await settings.getByRole('button', { name: 'Create Rule', exact: true }).waitFor();
  return settings;
}

async function posts(page, slug) {
  const res = await page.request.get(`/api/v1/channels/${slug}/items`);
  assert.ok(res.ok());
  return res.json();
}

test('#39 Repro A: delayed PATCH response after remote re-enable keeps switch on and matches hub routing', { timeout: 25000 }, async t => {
  const { clientA, clientB } = await freshPair(t);

  const createdRes = await clientA.request.post('/api/v1/rules', {
    data: {
      name: 'Route1',
      enabled: true,
      match_contains: 'route1token',
      action_channel_slug: 'notes',
      action_add_tags: []
    }
  });
  assert.equal(createdRes.status(), 201);
  const created = await createdRes.json();

  const settingsA = await openRulesTab(clientA);
  const settingsB = await openRulesTab(clientB);
  const switchA = settingsA.getByRole('switch', { name: 'Toggle rule Route1' });
  const switchB = settingsB.getByRole('switch', { name: 'Toggle rule Route1' });
  await switchA.waitFor();
  await switchB.waitFor();
  assert.equal(await switchA.getAttribute('aria-checked'), 'true');
  assert.equal(await switchB.getAttribute('aria-checked'), 'true');

  // Delay Client A's PATCH HTTP response AFTER hub commits enabled: false
  const patchCommitted = Promise.withResolvers();
  const releasePatch = Promise.withResolvers();
  await clientA.route(`**/api/v1/rules/${created.id}`, async route => {
    if (route.request().method() !== 'PATCH') return route.continue();
    const response = await route.fetch();
    assert.equal(response.status(), 200);
    patchCommitted.resolve();
    await releasePatch.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await switchA.click();
  await patchCommitted.promise;

  // Both A and B see Route1 disabled via WS
  await clientA.waitForFunction(() =>
    document.querySelector('[aria-label="Toggle rule Route1"]')?.getAttribute('aria-checked') === 'false'
  );
  await clientB.waitForFunction(() =>
    document.querySelector('[aria-label="Toggle rule Route1"]')?.getAttribute('aria-checked') === 'false'
  );

  // Client B enables Route1 again; both A and B see it enabled via WS
  await switchB.click();
  await clientA.waitForFunction(() =>
    document.querySelector('[aria-label="Toggle rule Route1"]')?.getAttribute('aria-checked') === 'true'
  );
  await clientB.waitForFunction(() =>
    document.querySelector('[aria-label="Toggle rule Route1"]')?.getAttribute('aria-checked') === 'true'
  );

  // Release Client A's older PATCH response (enabled: false)
  releasePatch.resolve();
  await clientA.waitForFunction(() => {
    const sw = document.querySelector('[aria-label="Toggle rule Route1"]');
    return sw && !sw.hasAttribute('disabled');
  });
  await delay(250);

  // Client A's switch MUST remain enabled (matching B and actual hub routing)
  assert.equal(await switchA.getAttribute('aria-checked'), 'true');
  assert.equal(await switchB.getAttribute('aria-checked'), 'true');

  // Verify actual hub routing matches the enabled switch
  const postRes = await clientB.request.post('/api/v1/channels/general/items', {
    data: { body: 'check route1token routing' }
  });
  assert.equal(postRes.status(), 201);
  assert.deepEqual((await posts(clientB, 'notes')).map(i => i.body), ['check route1token routing']);
  assert.deepEqual(await posts(clientB, 'general'), []);
});

test('#39 Repro B: delayed POST 201 after remote delete never resurrects a ghost rule', { timeout: 25000 }, async t => {
  const { clientA, clientB } = await freshPair(t);

  const settingsA = await openRulesTab(clientA);
  const settingsB = await openRulesTab(clientB);

  const postCommitted = Promise.withResolvers();
  const releasePost = Promise.withResolvers();
  await clientA.route('**/api/v1/rules', async route => {
    if (route.request().method() !== 'POST') return route.continue();
    const response = await route.fetch();
    assert.equal(response.status(), 201);
    postCommitted.resolve();
    await releasePost.promise;
    await route.fulfill({ response });
  }, { times: 1 });

  await settingsA.getByPlaceholder(/^Rule name/).fill('GhostRule');
  await settingsA.getByPlaceholder('Text contains...').fill('ghosttoken');
  await settingsA.getByLabel('Route to channel').selectOption('notes');
  await settingsA.getByRole('button', { name: 'Create Rule', exact: true }).click();
  await postCommitted.promise;

  // Both clients see GhostRule via WS
  const deleteA = settingsA.getByRole('button', { name: 'Delete rule GhostRule' });
  const deleteB = settingsB.getByRole('button', { name: 'Delete rule GhostRule' });
  await deleteA.waitFor();
  await deleteB.waitFor();

  // Client B deletes GhostRule; both lists remove the row
  await deleteB.click();
  await deleteB.waitFor({ state: 'detached' });
  await deleteA.waitFor({ state: 'detached' });

  // Release Client A's original delayed POST 201
  releasePost.resolve();
  await settingsA.getByRole('button', { name: 'Create Rule', exact: true }).waitFor();
  await clientA.waitForFunction(() => {
    const btn = Array.from(document.querySelectorAll('button')).find(b => b.textContent?.trim() === 'Create Rule');
    return btn && !btn.hasAttribute('disabled');
  });
  await delay(250);

  // Assert zero ghost rows in Client A and zero rules on hub
  assert.equal(await settingsA.getByRole('button', { name: 'Delete rule GhostRule' }).count(), 0);
  assert.equal(await settingsA.getByText('No rules yet.').count(), 1);
  assert.deepEqual(await (await clientA.request.get('/api/v1/rules')).json(), []);

  // Verify actual hub routing matches: post stays in #general, NOT routed to #notes
  const postRes = await clientB.request.post('/api/v1/channels/general/items', {
    data: { body: 'check ghosttoken routing' }
  });
  assert.equal(postRes.status(), 201);
  assert.deepEqual((await posts(clientB, 'general')).map(i => i.body), ['check ghosttoken routing']);
  assert.deepEqual(await posts(clientB, 'notes'), []);
});

for (const viewport of [{ width: 1024, height: 640 }, { width: 1280, height: 720 }]) {
  test(`#40: IncomingDeviceToast defers while Settings -> Rules is open at ${viewport.width}x${viewport.height} without hijacking Create Rule`, { timeout: 25000 }, async t => {
    const hub = await startHub();
    const ctx = await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block', viewport });
    const errors = [];
    t.after(async () => {
      await ctx.close();
      await hub.close();
      assert.deepEqual(errors, []);
    });

    const page = await openClient(ctx, hub.baseURL);
    page.on('pageerror', e => errors.push(e.message));

    const settings = await openRulesTab(page);
    await settings.getByPlaceholder(/^Rule name/).fill('ViewportRule');
    await settings.getByPlaceholder('Text contains...').fill('vp-token');
    await settings.getByLabel('Route to channel').selectOption('notes');

    const createBtn = settings.getByRole('button', { name: 'Create Rule', exact: true });
    await createBtn.scrollIntoViewIfNeeded();
    const box = await createBtn.boundingBox();
    assert.ok(box, 'Create Rule button should have a bounding box');
    const cx = box.x + box.width / 2;
    const cy = box.y + box.height / 2;

    // Hover stationary pointer over Create Rule
    await page.mouse.move(cx, cy);

    // Remote device posts a note while pointer sits on Create Rule
    const remoteRes = await page.request.post('/api/v1/channels/general/items', {
      data: { body: 'Remote note while in Settings', source_device: 'Phone' }
    });
    assert.equal(remoteRes.status(), 201);
    const remoteItem = await remoteRes.json();

    // Wait for WS item to arrive in the underlying feed
    await page.locator(`main article[data-item-id="${remoteItem.id}"]`).waitFor({ state: 'attached' });
    await delay(250);

    // IncomingDeviceToast MUST NOT mount over Settings
    assert.equal(await page.locator('[data-wzyrm-part="incoming"]').count(), 0);

    // Hit-test at (cx, cy) MUST still resolve to Create Rule, never Add to Shelf
    const hitInfo = await page.evaluate(([x, y]) => {
      const el = document.elementFromPoint(x, y);
      const btn = el?.closest('button');
      return {
        tag: btn?.tagName ?? el?.tagName ?? null,
        text: btn?.textContent?.trim() ?? null,
        aria: btn?.getAttribute('aria-label') ?? null
      };
    }, [cx, cy]);
    assert.equal(hitInfo.text, 'Create Rule');
    assert.notEqual(hitInfo.aria, 'Add to Shelf');

    // Click at the exact hovered coordinates -> creates the rule, 0 Shelf items
    await page.mouse.click(cx, cy);
    await settings.getByRole('button', { name: 'Delete rule ViewportRule' }).waitFor();
    assert.equal(await page.locator('[data-wzyrm-part="shelf"] [data-shelf-entry]').count(), 0);
    assert.equal(await page.locator('[data-wzyrm-part="incoming"]').count(), 0);

    // Close Settings -> deferred IncomingDeviceToast surfaces cleanly
    await settings.getByRole('button', { name: 'Close settings' }).click();
    await settings.waitFor({ state: 'detached' });
    const incoming = page.locator('[data-wzyrm-part="incoming"]');
    await incoming.waitFor();
    await incoming.getByText('Remote note while in Settings').waitFor();
    assert.equal(await page.locator('[data-wzyrm-part="shelf"] [data-shelf-entry]').count(), 0);
  });
}
