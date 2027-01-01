// Run with Playwright on NODE_PATH and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

const button = (scope, name) => scope.getByRole('button', { name, exact: true });
const editor = scope => scope.locator('[data-message-editor="inline"]');
const text = scope => editor(scope).locator('textarea');
const cue = scope => scope.getByText('Unsaved edit', { exact: true });
const path = item => '/api/v1/items/' + item.id;
const card = (scope, item) => scope.locator('article[data-item-id="' + item.id + '"]');

async function workspace(t, { muteEvents = false, history = 0 } = {}) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL, serviceWorkers: 'block', viewport: { width: 1440, height: 900 }
  });
  const errors = [];
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  if (muteEvents) await context.routeWebSocket(/\/api\/v1\/events/, () => {});
  const page = await context.newPage();
  page.setDefaultTimeout(6000);
  page.on('pageerror', e => errors.push(e.message));
  const writes = [];
  page.on('request', request => {
    if (request.method() === 'PATCH' && /\/api\/v1\/items\/[^/]+$/.test(request.url())) {
      writes.push(request.postDataJSON());
    }
  });

  async function post(body, channel = 'general') {
    const response = await page.request.post('/api/v1/channels/' + channel + '/items', { data: { body } });
    assert.equal(response.status(), 201);
    return response.json();
  }
  for (let i = 0; i < history; i++) await post('Earlier entry ' + i);
  const older = await post('Opening line');
  const latest = await post('Closing line');
  await post('Notes channel', 'notes');
  await page.goto('/');
  const main = page.locator('main');
  const composer = main.locator('[data-wzyrm-part="composer"]');
  const first = card(main, older);
  const last = card(main, latest);
  await last.waitFor();
  return { page, older, latest, first, last, composer, writes };
}

async function saved(page, item) {
  const response = await page.request.get(path(item));
  assert.equal(response.status(), 200);
  return (await response.json()).body;
}

async function guardedReload(page) {
  const dialogs = [];
  const accept = async d => { dialogs.push(d.type()); await d.accept(); };
  page.on('dialog', accept);
  try {
    await page.reload();
    assert.deepEqual(dialogs, ['beforeunload']);
  } finally {
    page.off('dialog', accept);
  }
}

async function resume(row) {
  await cue(row).waitFor();
  await button(row, 'Resume').click();
  return text(row).inputValue();
}

test('E edits at prose width, Enter inserts a line and only Mod+Enter saves', async t => {
  const { page, older, first, writes } = await workspace(t);
  const prose = await first.locator('[data-message-body]').boundingBox();
  await first.press('e');
  const field = text(first);
  await field.waitFor();
  assert.ok(await field.evaluate(node => node === document.activeElement));
  assert.equal(await field.inputValue(), older.body);
  const size = await field.boundingBox();
  assert.ok(size.width >= prose.width * 0.95 && size.height >= 60);
  await field.fill('Long paragraph\n'.repeat(40));
  const tall = await field.boundingBox();
  assert.ok(tall.height > size.height * 2 && tall.height <= 450);
  await field.fill('First line');
  await field.press('Enter');
  await page.keyboard.insertText('Second line');
  const result = 'First line\nSecond line';
  assert.equal(await field.inputValue(), result);
  assert.deepEqual(writes, []);
  await field.press('ControlOrMeta+Enter');
  await editor(first).waitFor({ state: 'detached' });
  assert.equal(await saved(page, older), result);
  assert.equal(writes.length, 1);
  assert.equal(writes[0].expected_body, older.body);
});

test('ArrowUp leaves text and staged files alone, edits the newest post when empty and restores focus on Escape', async t => {
  const { page, latest, last, composer, writes } = await workspace(t);
  const input = composer.locator('textarea');
  for (const body of ['line one\nline two', ' ']) {
    await input.fill(body);
    await input.press('ArrowUp');
    assert.equal(await input.inputValue(), body);
    assert.equal(await editor(page).count(), 0);
  }
  await input.fill('');
  await composer.locator('input[type=file]').setInputFiles({
    name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('notes')
  });
  const remove = button(composer, 'Remove notes.txt');
  await remove.waitFor();
  await input.press('ArrowUp');
  assert.equal(await editor(page).count(), 0);
  await remove.click();
  await input.press('ArrowUp');
  assert.equal(await text(last).inputValue(), latest.body);
  await text(last).press('Escape');
  await editor(last).waitFor({ state: 'detached' });
  assert.ok(await last.evaluate(node => node === document.activeElement));
  assert.equal(await cue(last).count(), 0);
  assert.deepEqual(writes, []);
});

test('Quick Find, channels and lenses leave multiple drafts intact through reload, Escape, discard and Undo', async t => {
  const { page, older, latest, first, last, writes } = await workspace(t);
  const draft = '  Unfinished paragraph\n\n    indented line\n';
  await first.hover();
  await button(first, 'Edit message').click();
  await text(first).fill(draft);
  await text(first).press('ControlOrMeta+k');
  const find = page.getByRole('combobox', { name: 'Quick Find' });
  await find.waitFor();
  await find.press('Escape');
  await find.waitFor({ state: 'hidden' });
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await first.waitFor({ state: 'detached' });
  await page.locator('[data-channel-drop-slug="general"]').click();
  assert.equal(await resume(first), draft);
  await text(first).press('Escape');
  await cue(first).waitFor();
  await last.press('e');
  await text(last).fill('Second unfinished draft');
  await button(page.getByRole('navigation', { name: 'Views' }), 'Files').click();
  await last.waitFor({ state: 'detached' });
  await page.locator('[data-channel-drop-slug="general"]').click();
  await cue(last).waitFor();
  await guardedReload(page);
  await cue(first).waitFor();
  await cue(last).waitFor();
  assert.equal(await resume(last), 'Second unfinished draft');
  await text(last).press('Escape');
  await button(last, 'Discard').click();
  await cue(last).waitFor({ state: 'detached' });
  await button(page.locator('[data-wzyrm-part="action-toast"]'), 'Undo').click();
  assert.equal(await resume(last), 'Second unfinished draft');
  await text(last).press('Escape');
  assert.equal(await resume(first), draft);
  assert.deepEqual(writes, []);
  assert.equal(await saved(page, older), older.body);
  assert.equal(await saved(page, latest), latest.body);
});

test('expanded editor preserves the selection, previews Markdown and explicitly saves the source', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('e');
  const body = '**Final take**\n\n```js\nconst bpm = 118;\n```';
  await text(last).fill(body);
  await text(last).evaluate(node => node.setSelectionRange(2, 12));
  await button(editor(last), 'Expand').click();
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  const field = modal.locator('textarea');
  assert.equal(await field.inputValue(), body);
  assert.deepEqual(await field.evaluate(node => [node.selectionStart, node.selectionEnd]), [2, 12]);
  await button(modal, 'Preview').click();
  assert.equal(await modal.locator('strong').innerText(), 'Final take');
  assert.equal(await modal.locator('pre code').textContent(), 'const bpm = 118;');
  await button(modal, 'Write').click();
  assert.equal(await field.inputValue(), body);
  assert.deepEqual(writes, []);
  const revised = body + '\n\nApproved.';
  await field.fill(revised);
  await button(modal, 'Save').click();
  await modal.waitFor({ state: 'detached' });
  await last.getByText('Approved.').waitFor();
  assert.equal(await saved(page, latest), revised);
});

test('editing an article quotation shows the new Markdown and retains the original source', async t => {
  const { page, older } = await workspace(t);
  const body = '> Opening line\n\n— Field notes\nhttps://example.org/field';
  const response = await page.request.post('/api/v1/channels/general/items', { data: {
    body, ref_item_ids: [older.id], ref_relation: 'derived',
    metadata: {
      derived_kind: 'article_quote', source_item_id: older.id, quote: 'Opening line',
      source_title: 'Field notes', source_url: 'https://example.org/field'
    }
  } });
  assert.equal(response.status(), 201);
  const quote = await response.json();
  const row = card(page.locator('main'), quote);
  assert.equal(await row.locator('blockquote').innerText(), 'Opening line');
  await row.press('e');
  assert.equal(await text(row).inputValue(), body);
  await text(row).fill('**Edited passage**');
  await text(row).press('ControlOrMeta+Enter');
  assert.equal(await row.locator('strong').innerText(), 'Edited passage');
  assert.equal(await row.locator('blockquote').count(), 0);
  assert.ok(await row.locator('[data-wzyrm-part="provenance"]').isVisible());
  assert.equal(await saved(page, quote), '**Edited passage**');
});

test('pasting at the bottom of a long feed keeps controls visible and the selection survives keyboard expansion', async t => {
  const { page, last, writes } = await workspace(t, { history: 18 });
  await last.press('e');
  const field = text(last);
  await field.waitFor();
  await page.keyboard.insertText('\n' + Array.from({ length: 50 }, (_, i) => 'Line ' + i).join('\n'));
  await page.waitForFunction(() => {
    const panel = document.querySelector('[data-message-editor="inline"]');
    const feed = document.querySelector('[data-wzyrm-part="feed"]');
    const textarea = panel.querySelector('textarea');
    return textarea.scrollTop > 0 && panel.getBoundingClientRect().bottom <= feed.getBoundingClientRect().bottom + 1;
  });
  const draft = await field.inputValue();
  await field.press('Escape');
  assert.equal(await resume(last), draft);
  await field.press('ControlOrMeta+Shift+Enter');
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  const expanded = modal.locator('textarea');
  await expanded.waitFor();
  await page.setViewportSize({ width: 800, height: 500 });
  await page.waitForFunction(() => {
    const field = document.querySelector('[data-message-editor="expanded"] textarea');
    return field.scrollHeight <= field.clientHeight + field.scrollTop + 1;
  });
  await expanded.evaluate(node => node.setSelectionRange(11, 23));
  await expanded.press('ControlOrMeta+Shift+Enter');
  await modal.waitFor({ state: 'detached' });
  assert.deepEqual(await field.evaluate(node => [node === document.activeElement, node.selectionStart, node.selectionEnd]), [true, 11, 23]);
  assert.equal(await field.evaluate(node => node.scrollTop), 0);
  await field.dispatchEvent('keydown', { key: 'Enter', ctrlKey: true, isComposing: true });
  await field.dispatchEvent('keydown', { key: 'Escape', isComposing: true });
  assert.equal(await field.inputValue(), draft);
  assert.deepEqual(writes, []);
});

test('a phone-sized editor keeps long unbroken text and all controls inside the viewport', async t => {
  const { page, last, writes } = await workspace(t);
  await page.setViewportSize({ width: 390, height: 844 });
  await button(last, 'More').click();
  await page.getByRole('menuitem', { name: 'Edit message', exact: true }).click();
  const draft = 'paragraph\n' + 'recording'.repeat(160);
  await text(last).fill(draft);
  const fits = scope => scope.evaluate(node => [node, ...node.querySelectorAll('button, textarea')].every(el => {
    const box = el.getBoundingClientRect();
    return box.left >= 0 && box.right <= innerWidth + 1 && el.scrollWidth <= el.clientWidth + 1;
  }));
  assert.ok(await fits(editor(last)));
  await button(editor(last), 'Expand').click();
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  assert.equal(await modal.locator('textarea').inputValue(), draft);
  assert.ok(await fits(modal));
  assert.deepEqual(writes, []);
});

test('the Inspector, inline field and expanded editor share one draft without writing on blur', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('i');
  const inspector = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const note = inspector.locator('[data-inspector-note]');
  await note.fill('From Inspector');
  assert.equal(await resume(last), 'From Inspector');
  await text(last).fill('From Stream');
  assert.equal(await note.inputValue(), 'From Stream');
  await button(inspector, 'Expand').click();
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  const field = modal.locator('textarea');
  assert.equal(await field.inputValue(), 'From Stream');
  await field.fill('From expanded editor');
  await field.press('Escape');
  await modal.waitFor({ state: 'hidden' });
  assert.equal(await note.inputValue(), 'From expanded editor');
  await button(inspector, 'Close inspector').click();
  assert.deepEqual(writes, []);
  assert.equal(await saved(page, latest), latest.body);
});

test('reply edits survive closing the thread, and the Pinned drawer shares unsaved edits with Stream', async t => {
  const { page, latest, last, writes } = await workspace(t);
  assert.ok((await page.request.patch(path(latest), { data: { pinned: true } })).ok());
  await button(last, 'Unpin').waitFor({ state: 'attached' });
  await button(page, 'Pinned items').click();
  const pins = page.locator('[data-wzyrm-part="pinned-drawer"]');
  const pinned = pins.locator('[data-pinned-id="' + latest.id + '"]');
  await pinned.hover();
  await button(pinned, 'Edit message').click();
  await text(pinned).fill('Draft from pins');
  await button(pins, 'Close pinned drawer').click();
  assert.equal(await resume(last), 'Draft from pins');
  await text(last).press('Escape');

  const thread = page.locator('[data-wzyrm-part="thread-drawer"]');
  const openThread = async () => {
    await last.hover();
    await button(last, 'More').click();
    await page.getByRole('menuitem', { name: 'Reply', exact: true }).click();
    await thread.waitFor();
  };
  await openThread();
  await cue(card(thread, latest)).waitFor();
  const replyBox = thread.locator('[data-wzyrm-part="composer"] textarea');
  await replyBox.fill('Original reply');
  const posted = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
  await replyBox.press('Enter');
  const reply = await (await posted).json();
  const row = card(thread, reply);
  await row.waitFor();
  await replyBox.press('ArrowUp');
  assert.equal(await text(row).inputValue(), reply.body);
  await text(row).fill('Draft from replies');
  await button(thread, 'Close thread').click();
  await thread.waitFor({ state: 'detached' });
  await openThread();
  assert.equal(await resume(row), 'Draft from replies');
  assert.deepEqual(writes, []);
  assert.equal(await saved(page, reply), reply.body);
  assert.equal(await saved(page, latest), latest.body);
});

test('live changes update a clean field, then preserve the draft and show the latest version until explicitly chosen', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('e');
  const remote = async body => {
    assert.ok((await page.request.patch(path(latest), { data: { body } })).ok());
  };
  await text(last).waitFor();
  await remote('Clean refresh');
  await page.waitForFunction(() =>
    document.querySelector('[data-message-editor="inline"] textarea')?.value === 'Clean refresh');
  await text(last).fill('My draft');
  await remote('A newer message');
  await editor(last).getByText('A newer message', { exact: true }).waitFor();
  assert.equal(await text(last).inputValue(), 'My draft');
  await text(last).press('Control+Enter');
  await button(editor(last), 'Keep draft').click();
  await last.getByText('Changed elsewhere', { exact: true }).waitFor();
  assert.equal(await resume(last), 'My draft');
  await button(editor(last), 'Use latest').click();
  assert.equal(await text(last).inputValue(), 'A newer message');
  assert.equal(await saved(page, latest), 'A newer message');
  assert.deepEqual(writes, []);
});

test('HTTP 409 without a live event reveals the remote body and a guarded Save my version', async t => {
  const { page, latest, last, writes } = await workspace(t, { muteEvents: true });
  await last.press('e');
  await text(last).fill('My version');
  assert.ok((await page.request.patch(path(latest), { data: { body: 'Remote version' } })).ok());
  const conflict = page.waitForResponse(r => r.request().method() === 'PATCH' && r.url().endsWith(path(latest)));
  await text(last).press('Control+Enter');
  assert.equal((await conflict).status(), 409);
  await editor(last).getByText('Remote version', { exact: true }).waitFor();
  assert.equal(await text(last).inputValue(), 'My version');
  assert.equal(await saved(page, latest), 'Remote version');
  await button(editor(last), 'Save my version').click();
  await editor(last).waitFor({ state: 'detached' });
  assert.deepEqual(writes.map(write => write.expected_body), [latest.body, 'Remote version']);
  assert.equal(await saved(page, latest), 'My version');
});

test('expanded preview keeps both versions through a second remote change and saves against the newest one', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('e');
  await text(last).fill('**My version**');
  await button(editor(last), 'Expand').click();
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  await button(modal, 'Preview').click();
  for (const body of ['First revision', 'Second revision']) {
    assert.ok((await page.request.patch(path(latest), { data: { body } })).ok());
    await modal.getByText(body, { exact: true }).waitFor();
    assert.equal(await modal.locator('strong').textContent(), 'My version');
  }
  assert.deepEqual(writes, []);
  await button(modal, 'Save my version').click();
  await modal.waitFor({ state: 'detached' });
  assert.deepEqual(writes.map(write => write.expected_body), ['Second revision']);
  assert.equal(await saved(page, latest), '**My version**');
});

test('a stale recovery read cannot retire a draft after a newer live update with the original body', { timeout: 15000 }, async t => {
  const { page, latest, last, writes } = await workspace(t);
  const draft = 'Unsaved on this device';
  await last.press('e');
  await text(last).fill(draft);
  const held = Promise.withResolvers();
  await page.route('**' + path(latest), route => held.resolve(route), { times: 1 });
  await guardedReload(page);
  const route = await held.promise;
  await cue(last).waitFor();
  assert.ok((await page.request.patch(path(latest), { data: { pinned: true } })).ok());
  await button(last, 'Unpin').waitFor({ state: 'attached' });
  await route.fulfill({ json: { ...latest, body: draft } });
  await (await route.request().response()).finished();
  assert.equal(await resume(last), draft);
  assert.deepEqual(writes, []);
});

test('storage quota failures are visible and preserve the exact in-memory draft across navigation', async t => {
  const { page, first, writes } = await workspace(t);
  await page.evaluate(() => {
    const set = Storage.prototype.setItem;
    Storage.prototype.setItem = function (key, value) {
      if (key.startsWith('wzyrm_note_edits_v1:')) throw new DOMException('Full', 'QuotaExceededError');
      return set.call(this, key, value);
    };
  });
  const draft = 'A paragraph\n\n  indentation\n';
  await first.press('e');
  await text(first).fill(draft);
  await editor(first).getByRole('alert').filter({ hasText: /only in memory/ }).waitFor();
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await first.waitFor({ state: 'detached' });
  await page.locator('[data-channel-drop-slug="general"]').click();
  await first.getByText('In memory only', { exact: true }).waitFor();
  assert.equal(await resume(first), draft);
  assert.deepEqual(writes, []);
});

test('a 503 leaves a visible retryable inline draft across reload', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('e');
  await text(last).fill('Save after reconnect');
  await page.route('**' + path(latest), route => route.request().method() === 'PATCH'
    ? route.fulfill({ status: 503, json: { error: 'unavailable' } })
    : route.continue(), { times: 1 });
  await text(last).press('Control+Enter');
  await editor(last).getByText(/Couldn't save/).waitFor();
  await button(editor(last), 'Retry save').waitFor();
  assert.equal(await saved(page, latest), latest.body);
  await guardedReload(page);
  assert.equal(await resume(last), 'Save after reconnect');
  await button(editor(last), 'Retry save').click();
  await editor(last).waitFor({ state: 'detached' });
  assert.equal(await saved(page, latest), 'Save after reconnect');
  assert.deepEqual(writes.map(write => write.expected_body), [latest.body, latest.body]);
});

test('typing beyond an in-flight save stays local after switching to another post', async t => {
  const { page, latest, last, first, writes } = await workspace(t, { muteEvents: true });
  await last.press('e');
  await text(last).fill('Revision one');
  const hold = Promise.withResolvers();
  await page.route('**' + path(latest), route => {
    if (route.request().method() !== 'PATCH') return route.continue();
    hold.resolve(route);
  });
  const sent = page.waitForRequest(r => r.url().endsWith(path(latest)) && r.method() === 'PATCH');
  await text(last).press('Control+Enter');
  await sent;
  await text(last).fill('Unsubmitted revision two');
  await first.press('e');
  await text(first).fill('Independent draft');
  await (await hold.promise).continue();
  await last.getByText('Revision one', { exact: true }).waitFor();
  assert.equal(await text(first).inputValue(), 'Independent draft');
  assert.equal(await resume(last), 'Unsubmitted revision two');
  assert.equal(await saved(page, latest), 'Revision one');
  assert.deepEqual(writes.map(write => write.body), ['Revision one']);
});

test('a deleted post keeps unsaved text available after reload until discarded', async t => {
  const { page, latest, last, writes } = await workspace(t);
  await last.press('e');
  const draft = 'A long unsaved thought\n\nwith another paragraph.';
  await text(last).fill(draft);
  assert.ok((await page.request.delete(path(latest))).ok());
  await last.waitFor({ state: 'detached' });
  const recovery = page.locator('[data-deleted-edit]');
  assert.equal(await recovery.locator('textarea').inputValue(), draft);
  await guardedReload(page);
  assert.equal(await recovery.locator('textarea').inputValue(), draft);
  await page.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.copied = text; } } });
  });
  await button(recovery, 'Copy text').click();
  assert.equal(await page.evaluate(() => window.copied), draft);
  await button(recovery, 'Discard').click();
  await recovery.waitFor({ state: 'detached' });
  assert.deepEqual(writes, []);
});

test('Quick Find and the status strip resume paused edits without navigating or saving', async t => {
  const { page, older, first, last, writes } = await workspace(t);
  const modal = page.getByRole('dialog', { name: 'Edit message' });
  await first.press('e');
  await text(first).fill('Version for later');
  await button(editor(first), 'Keep draft').click();
  await page.keyboard.press('ControlOrMeta+k');
  const search = page.getByRole('combobox', { name: 'Quick Find' });
  await search.fill(older.body);
  const find = page.locator('[data-wzyrm-part="quick-find"]');
  await cue(find).first().waitFor();
  await button(find, 'Resume edit').click();
  assert.equal(await modal.locator('textarea').inputValue(), 'Version for later');
  await search.waitFor({ state: 'hidden' });
  await button(modal, 'Keep draft').click();

  await last.press('e');
  await text(last).fill('An unrelated edit');
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await first.waitFor({ state: 'detached' });
  const strip = page.locator('[data-wzyrm-part="status-strip"]');
  await button(strip, '2 unsaved edits').click();
  await page.getByRole('menuitem', { name: 'Version for later' }).click();
  assert.equal(await modal.locator('textarea').inputValue(), 'Version for later');
  await button(modal, 'Discard').click();
  await button(strip, '1 unsaved edit').click();
  assert.equal(await modal.locator('textarea').inputValue(), 'An unrelated edit');
  await modal.locator('textarea').press('Escape');
  await page.locator('main article').getByText('Notes channel', { exact: true }).waitFor();
  assert.deepEqual(writes, []);
});

test('deletion while disconnected is detected after reloading in another channel', async t => {
  const { page, first, older, writes } = await workspace(t);
  await first.press('e');
  await text(first).fill('Remember these words');
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await first.waitFor({ state: 'detached' });
  page.once('dialog', dialog => dialog.accept());
  await page.goto('about:blank');
  assert.ok((await page.request.delete(path(older))).ok());
  await page.goto('/');
  const recovery = page.locator('[data-deleted-edit]');
  assert.equal(await recovery.locator('textarea').inputValue(), 'Remember these words');
  await button(recovery, 'Discard').click();
  await recovery.waitFor({ state: 'detached' });
  assert.deepEqual(writes, []);
});
