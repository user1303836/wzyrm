// Run with Playwright on NODE_PATH and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const prompt = 'That channel is unavailable. Choose a channel to save your draft.';
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

const composer = page => page.locator('main [data-wzyrm-part="composer"]');
const text = page => composer(page).getByRole('textbox', { name: 'Drop anything' });
const recovery = page => composer(page).getByRole('region', { name: 'Unsent drafts' });
const row = (page, slug) => page.locator(`[data-channel-drop-slug="${slug}"]`);
const button = (scope, name) => scope.getByRole('button', { name, exact: true });
const destination = (page, label) => button(composer(page), 'Destination ' + label);

async function windows(t, shared = false) {
  const hub = await startHub();
  const errors = [];
  const contexts = [];
  t.after(async () => {
    await Promise.all(contexts.map(context => context.close()));
    await hub.close();
    assert.deepEqual(errors, []);
  });
  async function open() {
    const context = (shared && contexts[0]) || await browser.newContext({ baseURL: hub.baseURL, serviceWorkers: 'block' });
    if (!contexts.includes(context)) contexts.push(context);
    const page = await context.newPage();
    page.setDefaultTimeout(6000);
    page.on('pageerror', error => errors.push(error.message));
    await page.goto('/');
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
    await destination(page, '#general').waitFor();
    return page;
  }
  return [await open(), await open()];
}

async function create(page, name = 'plums') {
  const response = await page.request.post('/api/v1/channels', { data: { name } });
  assert.equal(response.status(), 201);
  return response.json();
}

async function remove(page, slug = 'plums') {
  await row(page, slug).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Delete Channel' }).click();
  await button(page.getByRole('dialog', { name: 'Delete #' + slug }), 'Delete Channel').click();
  await row(page, slug).waitFor({ state: 'detached' });
}

async function stage(scope, name) {
  await scope.locator('textarea').fill('Draft ' + name);
  await scope.locator('input[type="file"]').setInputFiles({
    name: name + '.txt', mimeType: 'text/plain', buffer: Buffer.from('contents of ' + name)
  });
  await button(scope, 'Remove ' + name + '.txt').waitFor();
}

async function choose(page, slug) {
  await composer(page).getByRole('button', { name: /^Destination / }).click();
  await pick(page, slug);
}

async function pick(page, slug) {
  const search = composer(page).getByRole('combobox', { name: 'Find a channel' });
  await search.fill(slug);
  await search.press('Enter');
  await destination(page, '#' + slug).waitFor();
}

async function expectDraft(page, name) {
  assert.equal(await text(page).inputValue(), name ? 'Draft ' + name : '');
  assert.deepEqual(await composer(page).locator('[data-staged-file]').evaluateAll(
    nodes => nodes.map(node => node.dataset.stagedFile)), name ? [name + '.txt'] : []);
}

async function stored(page) {
  return new Map(await page.evaluate(() =>
    JSON.parse(localStorage.getItem('wzyrm_drafts_v1:' + localStorage.wzyrm_library_id) ?? '[]')));
}

async function posts(page, slug) {
  const response = await page.request.get('/api/v1/channels/' + slug + '/items');
  assert.ok(response.ok());
  return response.json();
}

async function save(page) {
  const saved = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
  await text(page).press('Enter');
  assert.equal((await saved).status(), 201);
}

async function submit(page, slug, name) {
  await expectDraft(page, name);
  await save(page);
  await recovery(page).waitFor({ state: 'detached' });
  const items = await posts(page, slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Draft ' + name);
  assert.equal(items[0].attachments.length, 1);
  const [file] = items[0].attachments;
  assert.equal(file.filename, name + '.txt');
  assert.equal(await (await page.request.get(file.content_url)).text(), 'contents of ' + name);
}

for (const occupied of [false, true]) {
  test('deleting #plums in window B keeps its draft through navigation to ' +
    (occupied ? 'an occupied' : 'an empty') + ' #notes in window A', async t => {
    const [a, b] = await windows(t);
    const plums = await create(b);
    if (occupied) {
      await row(a, 'notes').click();
      await stage(composer(a), 'notes');
    }
    await row(a, 'plums').click();
    await stage(composer(a), 'plums');
    await remove(b);
    await a.waitForURL('**/#channel/general');
    await destination(a, 'Choose channel').waitFor();
    await a.getByText(prompt, { exact: true }).waitFor();
    await expectDraft(a, 'plums');
    await row(a, 'notes').click();
    await destination(a, '#notes').waitFor();
    await expectDraft(a, occupied ? 'notes' : '');
    assert.equal(await a.getByText(prompt, { exact: true }).count(), 0);
    await recovery(a).getByText('Draft plums', { exact: true }).waitFor();
    assert.equal((await stored(a)).get('channel:' + plums.id), 'Draft plums');
    await a.goBack();
    await destination(a, 'Choose channel').waitFor();
    await expectDraft(a, 'plums');
    await a.goForward();
    await destination(a, '#notes').waitFor();
    await expectDraft(a, occupied ? 'notes' : '');
    await button(recovery(a), 'Resume').click();
    await expectDraft(a, 'plums');
    await choose(a, 'notes');
    assert.equal(await a.getByText(prompt, { exact: true }).count(), 0);
    if (occupied) await recovery(a).getByText('Your #notes draft is separate.').waitFor();
    assert.deepEqual(await posts(b, 'notes'), []);
    await submit(a, 'notes', 'plums');
    await expectDraft(a, occupied ? 'notes' : '');
    assert.equal((await stored(a)).has('channel:' + plums.id), false);
    assert.deepEqual(await posts(b, 'general'), []);
    await a.goBack();
    await destination(a, '#general').waitFor();
    await expectDraft(a, '');
    assert.equal(await recovery(a).count(), 0);
  });
}

test('on a phone the fallback draft can be saved independently before choosing a new destination', async t => {
  const [a, b] = await windows(t);
  await create(b);
  await stage(composer(a), 'general');
  await row(a, 'plums').click();
  await stage(composer(a), 'plums');
  await a.setViewportSize({ width: 320, height: 590 });
  await remove(b);
  const chooseChannel = destination(a, 'Choose channel');
  await chooseChannel.waitFor();
  assert.ok(await chooseChannel.locator('span').evaluate(label => label.scrollWidth <= label.clientWidth));
  await expectDraft(a, 'plums');
  await button(recovery(a), 'Set aside').click();
  await expectDraft(a, 'general');
  await save(a);
  assert.deepEqual((await posts(b, 'general')).map(item => item.body), ['Draft general']);
  await recovery(a).getByText('plums.txt').waitFor();
  await button(recovery(a), 'Discard draft').click();
  await button(recovery(a), 'Cancel').press('Escape');
  await button(recovery(a), 'Choose channel').click();
  await pick(a, 'notes');
  await submit(a, 'notes', 'plums');
  assert.equal((await stored(a)).size, 0);
});

for (const discard of [false, true]) {
  test('a deleted one-time destination can be ' + (discard ? 'discarded' : 'moved') + ' after leaving #general', async t => {
    const [a, b] = await windows(t);
    const plums = await create(b);
    await row(a, 'plums').waitFor();
    await choose(a, 'plums');
    await stage(composer(a), 'plums');
    await remove(b);
    await destination(a, 'Choose channel').waitFor();
    await recovery(a).getByText(prompt).waitFor();
    await expectDraft(a, 'plums');
    assert.ok(a.url().endsWith('#channel/general'));
    await text(a).press('Enter');
    await recovery(a).getByText('Choose an available channel').waitFor();
    await row(a, 'notes').click();
    await destination(a, '#notes').waitFor();
    await expectDraft(a, '');
    assert.equal(await a.getByText('Choose an available channel').count(), 0);
    await recovery(a).getByText('plums.txt').waitFor();
    if (discard) {
      await stage(composer(a), 'notes');
      await button(recovery(a), 'Discard draft').click();
      await button(recovery(a), 'Cancel').click();
      await button(recovery(a), 'Resume').click();
      await expectDraft(a, 'plums');
      await button(recovery(a), 'Discard draft').click();
      await button(recovery(a), 'Discard').click();
      await recovery(a).waitFor({ state: 'detached' });
      await expectDraft(a, 'notes');
      assert.deepEqual(await posts(b, 'notes'), []);
    } else {
      await button(recovery(a), 'Move to #notes').click();
      await destination(a, '#notes').waitFor();
      assert.deepEqual(await posts(b, 'notes'), []);
      await submit(a, 'notes', 'plums');
    }
    assert.equal((await stored(a)).has('channel:' + plums.id), false);
    assert.deepEqual(await posts(b, 'general'), []);
    await a.goBack();
    await destination(a, '#general').waitFor();
    await expectDraft(a, '');
    assert.equal(await recovery(a).count(), 0);
    await a.reload();
    await destination(a, '#general').waitFor();
    assert.equal(await recovery(a).count(), 0);
  });
}

test('multiple missing destinations stay separate through lenses, slug reuse, and a reload', async t => {
  const [a, b] = await windows(t);
  const plums = await create(b);
  await create(b, 'pears');
  await row(a, 'plums').click();
  await stage(composer(a), 'plums');
  await row(a, 'pears').click();
  await stage(composer(a), 'pears');
  await remove(b);
  await recovery(a).getByText('plums.txt').waitFor();
  await expectDraft(a, 'pears');
  await remove(b, 'pears');
  await destination(a, 'Choose channel').waitFor();
  await expectDraft(a, 'pears');
  await button(recovery(a), 'Set aside').click();
  for (const lens of ['media', 'everything']) {
    await a.locator(`[data-lens="${lens}"]`).click();
    await destination(a, '#general').waitFor();
    await expectDraft(a, '');
    assert.equal(await button(recovery(a), 'Resume').count(), 2);
    assert.equal(await a.getByText(prompt).count(), 0);
  }
  const replacement = await create(b);
  assert.notEqual(replacement.id, plums.id);
  await row(a, 'plums').click();
  await expectDraft(a, '');
  await button(recovery(a), 'Resume').first().click();
  await expectDraft(a, 'plums');
  await button(recovery(a), 'Discard draft').first().click();
  await button(recovery(a), 'Discard').click();
  await expectDraft(a, '');
  await a.reload();
  await destination(a, '#plums').waitFor();
  await recovery(a).getByText('Draft pears').waitFor();
  assert.equal(await button(recovery(a), 'Resume').count(), 1);
  await button(recovery(a), 'Resume').click();
  assert.equal(await text(a).inputValue(), 'Draft pears');
  assert.equal(await composer(a).locator('[data-staged-file]').count(), 0);
  await choose(a, 'notes');
  await save(a);
  assert.deepEqual((await posts(b, 'notes')).map(item => item.body), ['Draft pears']);
  assert.equal((await stored(a)).size, 0);
});

async function makeThread(page, parent) {
  const response = await page.request.post('/api/v1/channels/general/threads', {
    data: { title: 'Plans', parent_item_id: parent?.id }
  });
  assert.equal(response.status(), 201);
  return response.json();
}

test('a deleted sidebar thread cannot silently turn an unsent post into a channel post', async t => {
  const [a, b] = await windows(t);
  const thread = await makeThread(b);
  await a.locator(`[data-sidebar-thread="${thread.id}"]`).click();
  await stage(composer(a), 'plans');
  assert.ok((await b.request.delete('/api/v1/threads/' + thread.id)).ok());
  await a.waitForURL('**/#channel/general');
  await destination(a, 'Choose channel').waitFor();
  await recovery(a).getByText(/That thread is unavailable/).waitFor();
  await expectDraft(a, 'plans');
  await row(a, 'notes').click();
  await button(recovery(a), 'Resume').click();
  await expectDraft(a, 'plans');
  await choose(a, 'general');
  await submit(a, 'general', 'plans');
  assert.ok(!(await posts(b, 'general'))[0].thread_id);
  assert.equal((await stored(a)).size, 0);
});

test('an unsent reply stays separate from the main composer when its thread is deleted', async t => {
  const [a, b] = await windows(t);
  const save = async data => (await b.request.post('/api/v1/channels/general/items', { data })).json();
  const parent = await save({ body: 'Parent' });
  const thread = await makeThread(b, parent);
  await save({ body: 'First reply', thread_id: thread.id });
  await stage(composer(a), 'general');
  const card = a.locator(`main article[data-item-id="${parent.id}"]`);
  await card.getByRole('button', { name: /1 repl/i }).click();
  const drawer = a.locator('[data-wzyrm-part="thread-drawer"]');
  await stage(drawer.locator('[data-wzyrm-part="composer"]'), 'reply');
  assert.equal(await recovery(a).count(), 0);
  assert.ok((await b.request.delete('/api/v1/threads/' + thread.id)).ok());
  await drawer.waitFor({ state: 'detached' });
  await expectDraft(a, 'general');
  await recovery(a).getByText('reply.txt').waitFor();
  await button(recovery(a), 'Choose channel').click();
  await expectDraft(a, 'reply');
  await pick(a, 'notes');
  await submit(a, 'notes', 'reply');
  await expectDraft(a, 'general');
  assert.ok(!(await posts(b, 'notes'))[0].thread_id);
});

async function recoverRecording(t) {
  const [a, b] = await windows(t);
  await create(b);
  await row(a, 'plums').click();
  await a.evaluate(() => {
    const audio = new AudioContext();
    const source = audio.createOscillator();
    const target = audio.createMediaStreamDestination();
    source.connect(target);
    source.start();
    Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia: async () => target.stream } });
  });
  await button(composer(a), 'Attach files').click();
  await a.getByRole('menuitem', { name: 'Record Voice Memo' }).click();
  await button(composer(a), 'Pause recording').waitFor();
  await composer(a).getByText('0:01', { exact: true }).waitFor();
  await remove(b);
  await a.waitForURL('**/#channel/general');
  await a.locator('[data-outbox-trigger]').getByText('1 editing').waitFor();
  await row(a, 'notes').click();
  await recovery(a).getByText(/voice-memo-/).waitFor();
  await a.reload();
  await button(recovery(a), 'Resume').click();
  await destination(a, 'Choose channel').waitFor();
  await composer(a).locator('[data-staged-file^="voice-memo-"]').waitFor();
  return [a, b];
}

test('an interrupted voice memo survives deletion and reload, then leaves Transfers on discard', async t => {
  const [a, b] = await recoverRecording(t);
  await button(recovery(a), 'Discard draft').click();
  await button(recovery(a), 'Discard').click();
  await recovery(a).waitFor({ state: 'detached' });
  await a.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  await a.reload();
  await destination(a, '#notes').waitFor();
  assert.equal(await recovery(a).count(), 0);
  assert.deepEqual(await posts(b, 'general'), []);
  assert.deepEqual(await posts(b, 'notes'), []);
});

test('an interrupted recording saves once with its caption in the chosen channel', async t => {
  const [a, b] = await recoverRecording(t);
  await text(a).fill('My recording');
  await choose(a, 'notes');
  await recovery(a).waitFor({ state: 'detached' });
  await a.waitForFunction(async () => {
    const db = await new Promise(resolve => {
      const request = indexedDB.open('wzyrm_cache_v1');
      request.onsuccess = () => resolve(request.result);
    });
    const drops = await new Promise(resolve => {
      const request = db.transaction('outbox').objectStore('outbox').getAll();
      request.onsuccess = () => resolve(request.result);
    });
    db.close();
    return drops.length === 1 && drops[0].state === 'editing' && drops[0].channelSlug === 'notes';
  });
  await a.reload();
  await destination(a, '#notes').waitFor();
  await composer(a).locator('[data-staged-file^="voice-memo-"]').waitFor();
  assert.equal(await text(a).inputValue(), 'My recording');
  await text(a).press('Enter');
  await a.locator('[data-outbox-trigger]').waitFor({ state: 'detached' });
  const items = await posts(b, 'notes');
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'My recording');
  const [memo] = items[0].attachments;
  assert.match(memo.filename, /^voice-memo-/);
  assert.match(memo.mime_type, /^audio\//);
  assert.ok(memo.size_bytes > 0);
  assert.deepEqual(await posts(b, 'general'), []);
  assert.equal(await recovery(a).count(), 0);
  assert.equal((await stored(a)).size, 0);
});

test('shared storage clears the passive preview in the second window when the first sends', async t => {
  const [a, b] = await windows(t, true);
  await create(b);
  await row(a, 'plums').click();
  await stage(composer(a), 'plums');
  await b.waitForFunction(() => localStorage['wzyrm_drafts_v1:' + localStorage.wzyrm_library_id]?.includes('Draft plums'));
  await remove(b);
  await recovery(b).getByText('Draft plums').waitFor();
  await destination(a, 'Choose channel').waitFor();
  await choose(a, 'notes');
  await submit(a, 'notes', 'plums');
  await recovery(b).waitFor({ state: 'detached' });
  assert.equal((await stored(b)).size, 0);
});

test('a picked target with a prior draft releases the original editor when set aside', async t => {
  const [a, b] = await windows(t);
  await create(b);
  await row(a, 'plums').click();
  await stage(composer(a), 'prior');
  await row(a, 'general').click();
  await stage(composer(a), 'redirected');
  await choose(a, 'plums');
  await expectDraft(a, 'redirected');
  await remove(b);
  await destination(a, 'Choose channel').waitFor();
  await expectDraft(a, 'redirected');
  await button(recovery(a), 'Set aside').click();
  await destination(a, '#general').waitFor();
  await expectDraft(a, '');
  await recovery(a).getByText('prior.txt').waitFor();
  await recovery(a).getByText('redirected.txt').waitFor();
  assert.equal(await button(recovery(a), 'Resume').count(), 2);
  assert.deepEqual(await posts(b, 'general'), []);
});
