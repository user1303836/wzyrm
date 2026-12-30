// Run with Playwright (or playwright-core) available to Node and WZYRM_TEST_DAEMON pointing at wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const require = createRequire(import.meta.url);
const { chromium } = (() => {
  try {
    return require('playwright');
  } catch {
    return require('playwright-core');
  }
})();

let browser;

before(async () => {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
});

async function freshHub(t) {
  const hub = await startHub();
  t.after(() => hub.close());
  return hub;
}

async function createContext(t, baseURL, opts = {}) {
  const context = await browser.newContext({
    baseURL,
    serviceWorkers: 'block',
    ...opts
  });
  t.after(() => context.close());
  return context;
}

async function openQuickCapture(t, context, opts = {}) {
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  t.after(() => assert.deepEqual(errors, []));
  if (opts.platform) {
    await page.addInitScript((platform) => {
      Object.defineProperty(navigator, 'platform', { configurable: true, get: () => platform });
    }, opts.platform);
  }
  await page.setViewportSize(opts.viewport ?? { width: 560, height: 240 });
  await page.goto('/?mode=quick-capture');
  await page.getByRole('button', { name: 'Switch target channel' }).getByText('#general', { exact: true }).waitFor();
  return page;
}

async function openWorkspace(t, context) {
  const page = await context.newPage();
  page.setDefaultTimeout(8000);
  const errors = [];
  page.on('pageerror', (e) => errors.push(e.message));
  t.after(() => assert.deepEqual(errors, []));
  await page.goto('/');
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
  await page.locator('main textarea').waitFor();
  return page;
}

async function createChannel(baseURL, name) {
  const res = await fetch(`${baseURL}/api/v1/channels`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
  assert.equal(res.status, 201, `createChannel(${name}) failed: ${res.status}`);
  return res.json();
}

async function patchChannel(baseURL, id, payload) {
  const res = await fetch(`${baseURL}/api/v1/channels/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  assert.ok(res.ok, `patchChannel(${id}) failed: ${res.status}`);
  return res.json();
}

async function deleteChannel(baseURL, id) {
  const res = await fetch(`${baseURL}/api/v1/channels/${encodeURIComponent(id)}`, { method: 'DELETE' });
  assert.ok(res.ok, `deleteChannel(${id}) failed: ${res.status}`);
}

async function listChannelItems(baseURL, slug) {
  const res = await fetch(`${baseURL}/api/v1/channels/${encodeURIComponent(slug)}/items`);
  assert.ok(res.ok, `listChannelItems(${slug}) failed: ${res.status}`);
  const data = await res.json();
  return Array.isArray(data) ? data : (data.items ?? []);
}

async function dispatchShortcutHold(page, { key, code, ctrlKey = false, metaKey = false, repeats }) {
  await page.evaluate(
    ({ key, code, ctrlKey, metaKey, repeats }) => {
      const dispatch = (type, repeat) => {
        const target = document.activeElement || window;
        target.dispatchEvent(
          new KeyboardEvent(type, {
            key,
            code,
            ctrlKey,
            metaKey,
            repeat,
            bubbles: true,
            cancelable: true
          })
        );
      };
      dispatch('keydown', false);
      for (let i = 0; i < repeats; i++) dispatch('keydown', true);
      dispatch('keyup', false);
    },
    { key, code, ctrlKey, metaKey, repeats }
  );
}

test('holding Ctrl+J or Cmd+J auto-repeat opens or closes channel picker once and keeps draft intact (#44)', async (t) => {
  const hub = await freshHub(t);

  for (const variant of [
    { label: 'Linux Ctrl+J', platform: 'Linux x86_64', ctrlKey: true, metaKey: false },
    { label: 'macOS Cmd+J', platform: 'MacIntel', ctrlKey: false, metaKey: true }
  ]) {
    const context = await createContext(t, hub.baseURL);
    const page = await openQuickCapture(t, context, { platform: variant.platform });
    const textarea = page.locator('textarea');
    const trigger = page.getByRole('button', { name: 'Switch target channel' });
    const combobox = page.getByRole('combobox', { name: 'Filter target channels' });

    for (const repeats of [1, 2, 4, 6]) {
      await trigger.click();
      await combobox.fill('general');
      await combobox.press('Enter');
      await trigger.getByText('#general', { exact: true }).waitFor();

      await textarea.fill('Remember this');
      await textarea.focus();
      await dispatchShortcutHold(page, {
        key: 'j',
        code: 'KeyJ',
        ctrlKey: variant.ctrlKey,
        metaKey: variant.metaKey,
        repeats
      });

      // Picker must stay open and focused despite repeat=true events.
      await combobox.waitFor({ state: 'visible' });
      assert.equal(
        await combobox.evaluate((el) => el === document.activeElement),
        true,
        `${variant.label} (${repeats} repeats): combobox lost focus`
      );
      assert.equal(await textarea.inputValue(), 'Remember this');

      // Typing "notes" + Enter selects #notes without appending to the draft.
      await page.keyboard.type('notes');
      await page.keyboard.press('Enter');
      await combobox.waitFor({ state: 'detached' });
      await trigger.getByText('#notes', { exact: true }).waitFor();
      assert.equal(await textarea.inputValue(), 'Remember this');

      // Holding the shortcut while already open closes it once (does not reopen on repeats).
      await dispatchShortcutHold(page, {
        key: 'j',
        code: 'KeyJ',
        ctrlKey: variant.ctrlKey,
        metaKey: variant.metaKey,
        repeats: 0
      });
      await combobox.waitFor({ state: 'visible' });
      await dispatchShortcutHold(page, {
        key: 'j',
        code: 'KeyJ',
        ctrlKey: variant.ctrlKey,
        metaKey: variant.metaKey,
        repeats
      });
      await combobox.waitFor({ state: 'detached' });
    }

    // Confirm Enter posts the intact draft to #notes and nothing to #general.
    await textarea.focus();
    const posted = page.waitForResponse((r) => r.request().method() === 'POST' && r.url().endsWith('/items'));
    await textarea.press('Enter');
    const saved = await (await posted).json();
    assert.equal(saved.body, 'Remember this');
    assert.equal(saved.channel_slug, 'notes');
  }

  const generalItems = await listChannelItems(hub.baseURL, 'general');
  assert.equal(generalItems.length, 0, 'nothing should have been posted to #general');
});

for (const removed of ['earlier', 'highlighted']) {
  test('composer keeps its keyboard destination when a remote client deletes the ' + removed + ' row', async t => {
    const hub = await freshHub(t);
    const context = await createContext(t, hub.baseURL);
    const a = await createChannel(hub.baseURL, 'take-a');
    const b = await createChannel(hub.baseURL, 'take-b');
    await createChannel(hub.baseURL, 'take-c');
    const page = await openWorkspace(t, context);
    await page.locator('main textarea').fill('Session notes');
    await page.getByRole('button', { name: 'Destination #general' }).click();
    const search = page.getByRole('combobox', { name: 'Find a channel' });
    const selected = page.getByRole('option', { selected: true });
    await search.fill('take-');
    await search.press('ArrowDown');
    assert.equal(await selected.innerText(), b.name);
    const deleted = removed === 'earlier' ? a : b;
    await deleteChannel(hub.baseURL, deleted.id);
    await page.getByRole('option', { name: deleted.name }).waitFor({ state: 'detached' });
    await search.press('Enter');
    if (deleted === b) {
      assert.ok(await search.isVisible(), 'Enter picked the next channel without a choice');
      assert.equal(await selected.count(), 0);
      await search.press('ArrowDown');
      await search.press('Enter');
    }
    assert.equal(await page.locator('main [aria-label^="Destination "]').innerText(), '#' + (deleted === b ? a : b).name);
  });
}

test('live channel deletion or rename preserves highlighted channel ID and blocks silent commit when highlighted disappears (#45)', async (t) => {
  const hub = await freshHub(t);
  const surveyA = await createChannel(hub.baseURL, 'Survey A');
  const surveyB = await createChannel(hub.baseURL, 'Survey B');
  const surveyC = await createChannel(hub.baseURL, 'Survey C');

  const context = await createContext(t, hub.baseURL);
  const page = await openQuickCapture(t, context);
  const trigger = page.getByRole('button', { name: 'Switch target channel' });
  const combobox = page.getByRole('combobox', { name: 'Filter target channels' });
  const listbox = page.getByRole('listbox', { name: 'Target channels' });

  // Subcase A: Delete Survey A while Survey B is highlighted -> Enter still picks Survey B.
  await trigger.click();
  await combobox.fill('survey');
  await listbox.getByRole('option', { name: '#Survey A' }).waitFor();
  await combobox.press('ArrowDown');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyB.id}`);

  await deleteChannel(hub.baseURL, surveyA.id);
  await listbox.getByRole('option', { name: '#Survey A' }).waitFor({ state: 'detached' });
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyB.id}`);
  assert.equal(await listbox.locator(`#qc-channel-opt-${surveyB.id}`).getAttribute('aria-selected'), 'true');
  await combobox.press('Enter');
  await listbox.waitFor({ state: 'detached' });
  await trigger.getByText('#Survey B', { exact: true }).waitFor();

  // Subcase B: Rename another matching channel out of filter while Survey B is highlighted -> Enter still picks Survey B.
  const surveyA2 = await createChannel(hub.baseURL, 'Survey A2');
  await trigger.click();
  await combobox.fill('survey');
  await listbox.getByRole('option', { name: '#Survey A2' }).waitFor();
  // Move highlight onto Survey B regardless of sort position.
  while ((await combobox.getAttribute('aria-activedescendant')) !== `qc-channel-opt-${surveyB.id}`) {
    await combobox.press('ArrowDown');
  }
  await patchChannel(hub.baseURL, surveyA2.id, { name: 'Archive Room', slug: 'archive-room' });
  await listbox.getByRole('option', { name: '#Survey A2' }).waitFor({ state: 'detached' });
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyB.id}`);
  await combobox.press('Enter');
  await trigger.getByText('#Survey B', { exact: true }).waitFor();

  // Subcase C: Delete the highlighted channel Survey B itself -> active clears, Enter does NOT silently pick Survey C.
  await trigger.click();
  await combobox.fill('survey');
  await listbox.getByRole('option', { name: '#Survey B' }).waitFor();
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyB.id}`);

  await deleteChannel(hub.baseURL, surveyB.id);
  await listbox.getByRole('option', { name: '#Survey B' }).waitFor({ state: 'detached' });
  assert.equal(await combobox.getAttribute('aria-activedescendant'), null);
  assert.equal(await listbox.locator('[role="option"][aria-selected="true"]').count(), 0);
  await page.getByRole('status').filter({ hasText: /Survey B.*no longer available/i }).waitFor();

  // Immediate Enter MUST NOT silently commit Survey C or close the picker!
  await combobox.press('Enter');
  await listbox.waitFor({ state: 'visible' });
  assert.notEqual((await trigger.innerText()).trim(), '#Survey C');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), null);

  // ArrowDown cleanly resumes selection on Survey C and clears the notice.
  await combobox.press('ArrowDown');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyC.id}`);
  assert.equal(await page.getByRole('status').filter({ hasText: /no longer available/i }).count(), 0);
  await combobox.press('Enter');
  await trigger.getByText('#Survey C', { exact: true }).waitFor();

  // Subcase D: Rename highlighted channel out of filter -> clears active, typing a new filter highlights first match.
  const surveyD = await createChannel(hub.baseURL, 'Survey D');
  await trigger.click();
  await combobox.fill('survey');
  await listbox.getByRole('option', { name: '#Survey D' }).waitFor();
  while ((await combobox.getAttribute('aria-activedescendant')) !== `qc-channel-opt-${surveyD.id}`) {
    await combobox.press('ArrowDown');
  }
  await patchChannel(hub.baseURL, surveyD.id, { name: 'Field Archive', slug: 'field-archive' });
  await listbox.getByRole('option', { name: '#Survey D' }).waitFor({ state: 'detached' });
  assert.equal(await combobox.getAttribute('aria-activedescendant'), null);
  await page.getByRole('status').filter({ hasText: /Survey D.*left this filter/i }).waitFor();
  await combobox.press('Enter');
  await listbox.waitFor({ state: 'visible' });

  await combobox.fill('field');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), `qc-channel-opt-${surveyD.id}`);
  await combobox.press('Enter');
  await trigger.getByText('#Field Archive', { exact: true }).waitFor();
});

test('channel picker exposes full WAI-ARIA combobox, listbox, aria-activedescendant, and live accessibility snapshots (#46)', async (t) => {
  const hub = await freshHub(t);
  const context = await createContext(t, hub.baseURL);
  const page = await openQuickCapture(t, context);
  const trigger = page.getByRole('button', { name: 'Switch target channel' });
  const combobox = page.getByRole('combobox', { name: 'Filter target channels' });
  const listbox = page.getByRole('listbox', { name: 'Target channels' });

  await trigger.click();
  await combobox.waitFor({ state: 'visible' });
  await listbox.waitFor({ state: 'visible' });

  // Verify ARIA wiring on trigger, combobox, listbox, and options.
  const listboxId = await listbox.getAttribute('id');
  assert.equal(listboxId, 'qc-channel-listbox');
  assert.equal(await trigger.getAttribute('aria-expanded'), 'true');
  assert.equal(await trigger.getAttribute('aria-controls'), listboxId);
  assert.equal(await combobox.getAttribute('aria-expanded'), 'true');
  assert.equal(await combobox.getAttribute('aria-autocomplete'), 'list');
  assert.equal(await combobox.getAttribute('aria-controls'), listboxId);

  const options = listbox.getByRole('option');
  const optionMeta = await options.evaluateAll((els) =>
    els.map((el) => ({ id: el.id, name: el.textContent?.trim() ?? '' }))
  );
  assert.ok(optionMeta.length >= 3, `expected >= 3 default channels, got ${optionMeta.length}`);
  for (const opt of optionMeta) {
    assert.match(opt.id, /^qc-channel-opt-[a-zA-Z0-9_-]+$/);
  }

  const initialDesc = await combobox.getAttribute('aria-activedescendant');
  const initialIdx = optionMeta.findIndex((o) => o.id === initialDesc);
  assert.ok(initialIdx >= 0, `initial aria-activedescendant ${initialDesc} must match a rendered option`);
  const snap0 = await listbox.ariaSnapshot();
  assert.match(snap0, /\[selected\]/);

  // Press ArrowDown twice and verify both DOM aria-activedescendant and ARIA snapshot move cleanly.
  await combobox.press('ArrowDown');
  await combobox.press('ArrowDown');
  const afterTwoIdx = (initialIdx + 2) % optionMeta.length;
  assert.equal(await combobox.getAttribute('aria-activedescendant'), optionMeta[afterTwoIdx].id);
  const snap2 = await listbox.ariaSnapshot();
  assert.notEqual(snap2, snap0, 'accessibility snapshot must reflect active keyboard highlight changes');
  assert.equal(await listbox.locator(`#${optionMeta[afterTwoIdx].id}`).getAttribute('aria-selected'), 'true');

  // Wraparound: move to index 0, press ArrowUp -> wraps to last option.
  while ((await combobox.getAttribute('aria-activedescendant')) !== optionMeta[0].id) {
    await combobox.press('ArrowDown');
  }
  await combobox.press('ArrowUp');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), optionMeta[optionMeta.length - 1].id);
  await combobox.press('ArrowDown');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), optionMeta[0].id);

  // Pointer hover updates aria-activedescendant in lockstep.
  const hoveredTarget = optionMeta[1];
  const hoverBox = await listbox.locator(`#${hoveredTarget.id}`).boundingBox();
  await page.mouse.move(hoverBox.x + hoverBox.width / 2, hoverBox.y + hoverBox.height / 2);
  assert.equal(await combobox.getAttribute('aria-activedescendant'), hoveredTarget.id);

  // Empty filter clears aria-activedescendant cleanly.
  await combobox.fill('zzzz-no-match');
  assert.equal(await combobox.getAttribute('aria-activedescendant'), null);

  // Filtering highlights exact channel Enter selects.
  await combobox.fill('notes');
  const activeId = await combobox.getAttribute('aria-activedescendant');
  assert.ok(activeId);
  const activeLabel = (await listbox.locator(`#${activeId}`).innerText()).trim();
  await combobox.press('Enter');
  await trigger.getByText(activeLabel, { exact: true }).waitFor();
});

test('main workspace uploading queued offline capture clears Waiting to sync in Quick Capture while preserving new drafts and reflecting failures (#47)', async (t) => {
  const hub = await freshHub(t);
  const context = await createContext(t, hub.baseURL);
  const main = await openWorkspace(t, context);
  const quick = await openQuickCapture(t, context);

  const textarea = quick.locator('textarea');
  const transfers = main.locator('[data-outbox-trigger]');
  const queueBar = quick.locator('[data-quick-capture-queue-status]');

  // 47A: Offline note + file attachment uploaded by main window clears "Waiting to sync" while preserving a newer unsent draft.
  await context.setOffline(true);
  await textarea.fill('Offline note with file #47');
  await quick.locator('input[type=file]').setInputFiles({
    name: 'receipt.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from('train-receipt-47')
  });
  await textarea.press('Enter');

  await quick.getByText('Waiting to sync', { exact: true }).waitFor();
  await queueBar.getByText('1 waiting').waitFor();
  await transfers.getByText('1 waiting').waitFor();

  // Start a new unsent draft and refocus while still offline — warning MUST remain while pending.
  await textarea.fill('Brand new draft in progress');
  await quick.evaluate(() => window.dispatchEvent(new Event('focus')));
  await delay(150);
  assert.equal(await quick.getByText('Waiting to sync', { exact: true }).isVisible(), true);

  // Come back online -> main window uploads once, Transfers clears, Quick Capture clears "Waiting to sync" and keeps draft.
  const mainUpload = main.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await context.setOffline(false);
  await mainUpload;

  await transfers.waitFor({ state: 'detached' });
  await quick.getByText('Waiting to sync', { exact: true }).waitFor({ state: 'detached' });
  await queueBar.waitFor({ state: 'detached' });
  assert.equal(await textarea.inputValue(), 'Brand new draft in progress');

  const itemsAfterA = await listChannelItems(hub.baseURL, 'general');
  const matchedA = itemsAfterA.filter((it) => it.body === 'Offline note with file #47');
  assert.equal(matchedA.length, 1, 'expected exactly one uploaded offline item');
  assert.deepEqual(
    matchedA[0].attachments.map((a) => a.filename),
    ['receipt.txt']
  );

  // 47B: Idle text-only offline capture uploaded by main window clears warning and briefly confirms "Saved to #general".
  await textarea.fill('');
  await context.setOffline(true);
  await textarea.fill('Idle text offline #47');
  await textarea.press('Enter');
  await quick.getByText('Waiting to sync', { exact: true }).waitFor();
  await transfers.getByText('1 waiting').waitFor();

  const mainUploadB = main.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await context.setOffline(false);
  await mainUploadB;

  await transfers.waitFor({ state: 'detached' });
  await quick.getByText('Waiting to sync', { exact: true }).waitFor({ state: 'detached' });
  await quick.getByText('Saved to #general', { exact: true }).waitFor();

  // 47C: Transfer that fails on reconnect MUST NOT falsely clear or claim saved.
  await context.setOffline(true);
  await textarea.fill('Will fail on reconnect #47');
  await textarea.press('Enter');
  await quick.getByText('Waiting to sync', { exact: true }).waitFor();
  await transfers.getByText('1 waiting').waitFor();

  const failRoute = (route) => route.fulfill({ status: 503, json: { error: 'Hub busy' } });
  await main.route('**/api/v1/channels/*/items', failRoute);
  await quick.route('**/api/v1/channels/*/items', failRoute);
  await context.setOffline(false);

  await transfers.getByText('1 needs attention').waitFor();
  await quick.getByText("Couldn't sync — check Transfers", { exact: true }).waitFor();
  await queueBar.getByText('1 needs attention').waitFor();
  assert.equal(await quick.getByText('Saved to #general', { exact: true }).count(), 0);

  await main.unroute('**/api/v1/channels/*/items', failRoute);
  await quick.unroute('**/api/v1/channels/*/items', failRoute);
});

test('with only Quick Capture open, reconnecting replays queued note + file without duplicates and keeps pending/failed state independent of newer saves (#48)', async (t) => {
  const hub = await freshHub(t);
  const context = await createContext(t, hub.baseURL);

  // Open workspace + Quick Capture, then close workspace so ONLY Quick Capture remains open.
  const main = await openWorkspace(t, context);
  const quick = await openQuickCapture(t, context);
  await main.close();

  const textarea = quick.locator('textarea');
  const queueBar = quick.locator('[data-quick-capture-queue-status]');

  // 48A: Offline note + file replayed automatically when connectivity returns with ONLY Quick Capture open.
  await context.setOffline(true);
  await textarea.fill('First from the train');
  await quick.locator('input[type=file]').setInputFiles({
    name: 'ticket.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from('platform-4')
  });
  await textarea.press('Enter');
  await quick.getByText('Waiting to sync', { exact: true }).waitFor();
  await queueBar.getByText('1 waiting').waitFor();

  const replayed = quick.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await context.setOffline(false);
  const replayedItem = await (await replayed).json();
  assert.equal(replayedItem.body, 'First from the train');
  assert.deepEqual(
    replayedItem.attachments.map((a) => a.filename),
    ['ticket.txt']
  );

  await quick.getByText('Waiting to sync', { exact: true }).waitFor({ state: 'detached' });
  await queueBar.waitFor({ state: 'detached' });
  await quick.getByText('Saved to #general', { exact: true }).waitFor();

  // Submit a second capture online; then reopen workspace and verify both exist once with zero duplicates.
  await textarea.fill('Second capture online');
  const secondPost = quick.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await textarea.press('Enter');
  await secondPost;
  await quick.getByText('Saved to #general', { exact: true }).waitFor();

  const reopened = await openWorkspace(t, context);
  await reopened.locator('main article').filter({ hasText: 'First from the train' }).waitFor();
  await reopened.locator('main article').filter({ hasText: 'Second capture online' }).waitFor();
  assert.equal(await reopened.locator('[data-outbox-trigger]').count(), 0);
  await reopened.close();

  const allItems = await listChannelItems(hub.baseURL, 'general');
  assert.equal(allItems.filter((it) => it.body === 'First from the train').length, 1);
  assert.equal(allItems.filter((it) => it.body === 'Second capture online').length, 1);

  // 48B: Even without a browser online event, submitting online replays an earlier queued capture first instead of bypassing it.
  await quick.route('**/api/v1/channels/*/items', (route) => route.abort('failed'), { times: 1 });
  await textarea.fill('Queued without offline event');
  await textarea.press('Enter');
  await quick.getByText('Waiting to sync', { exact: true }).waitFor();
  await queueBar.getByText('1 waiting').waitFor();

  const postedBodies = [];
  const bothPosted = Promise.withResolvers();
  const onResp = (r) => {
    if (r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201) {
      void r.json().then((json) => {
        if (json?.body) postedBodies.push(json.body);
        if (postedBodies.length >= 2) bothPosted.resolve();
      }).catch(() => {});
    }
  };
  quick.on('response', onResp);
  await textarea.fill('Online post triggers replay');
  await textarea.press('Enter');
  await bothPosted.promise;
  await quick.getByText('Saved to #general', { exact: true }).waitFor();
  await queueBar.waitFor({ state: 'detached' });
  quick.off('response', onResp);
  assert.deepEqual(postedBodies, ['Queued without offline event', 'Online post triggers replay']);

  // 48C: An earlier failed capture stays visibly indicated in Quick Capture independently of a newer "Saved to #general" flash, and can be synced cleanly.
  await context.setOffline(true);
  await textarea.fill('Stuck earlier capture');
  await textarea.press('Enter');
  await quick.getByText('Waiting to sync', { exact: true }).waitFor();

  let blockEarlier = true;
  const selective503 = async (route) => {
    const postData = route.request().postData() || '';
    if (blockEarlier && postData.includes('Stuck earlier capture')) {
      return route.fulfill({ status: 503, json: { error: 'Temporary failure' } });
    }
    return route.continue();
  };
  await quick.route('**/api/v1/channels/*/items', selective503);
  await context.setOffline(false);

  await queueBar.getByText('1 needs attention').waitFor();
  await queueBar.getByRole('button', { name: 'Sync again' }).waitFor();

  // Submit a brand-new online post — header shows "Saved to #general", AND queue bar MUST remain visible!
  await textarea.fill('Independent newer online post');
  const newerResp = quick.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await textarea.press('Enter');
  await newerResp;
  await quick.getByText('Saved to #general', { exact: true }).waitFor();
  assert.equal(await queueBar.getByText('1 needs attention').isVisible(), true);
  assert.equal(await queueBar.getByRole('button', { name: 'Sync again' }).isVisible(), true);

  // Unblock and click "Sync again" -> earlier capture uploads cleanly and clears queue indicator!
  blockEarlier = false;
  const retryResp = quick.waitForResponse(
    (r) => r.request().method() === 'POST' && r.url().endsWith('/items') && r.status() === 201
  );
  await queueBar.getByRole('button', { name: 'Sync again' }).click();
  const retriedItem = await (await retryResp).json();
  assert.equal(retriedItem.body, 'Stuck earlier capture');
  await queueBar.waitFor({ state: 'detached' });

  const finalItems = await listChannelItems(hub.baseURL, 'general');
  assert.equal(finalItems.filter((it) => it.body === 'Stuck earlier capture').length, 1);
  assert.equal(finalItems.filter((it) => it.body === 'Independent newer online post').length, 1);
});
