import assert from 'node:assert/strict';
import test from 'node:test';
import { get } from 'svelte/store';
import { channelIndex } from '../src/lib/channels.ts';
import { createComposerDrafts, partitionRecoveries } from '../src/lib/composerDrafts.ts';
import { createDrafts } from '../src/lib/drafts.ts';
import { createNavHistory, workspaceState } from '../src/lib/navHistory.ts';

const channel = slug => ({ id: 'id-' + slug, name: slug, slug, kind: 'stream' });
const [general, notes, plums, pears] = ['general', 'notes', 'plums', 'pears'].map(channel);
const nav = (ch, threadId) => ({ kind: 'channel', slug: ch.slug, threadId });
const file = name => new File(['data-' + name], name + '.txt');
const value = (body = '', files = [], split = false) => ({ body, files, split });
const key = ch => 'channel:' + ch.id;
const stored = (library = 'home') => new Map(JSON.parse(localStorage.getItem('wzyrm_drafts_v1:' + library) ?? '[]'));

test.beforeEach(() => {
  const values = new Map();
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: k => values.get(k) ?? null,
    setItem: (k, v) => values.set(k, v),
    removeItem: k => values.delete(k)
  } });
});

function workspace(initial = general, channels = [general, notes, plums, pears]) {
  const routes = createComposerDrafts();
  const { draftFor, pickedCapture, recoveries } = routes;
  let current = nav(initial);
  let library = 'home';
  const base = () => routes.home(library, current, current.kind === 'channel'
    ? channels.find(ch => ch.slug === current.slug) : general);
  const capture = () => get(pickedCapture) ?? base();
  const drafts = () => get(recoveries).map(row => row.draft);
  const blocked = () => !capture().channelId && drafts().includes(capture().draft);
  function replace(next, redirects, id = library) {
    const index = channelIndex(next, channels, redirects);
    routes.replaceChannels({ libraryId: id, previous: channels, next, channels: index, nav: current, current: capture(), ready: true });
    if (index.hasRemaps) routes.mergeChannels(id, index);
    channels = next;
    library = id;
    current = index.nav(current);
    if (current.kind === 'channel' && !next.some(ch => ch.slug === current.slug)) current = nav(general);
  }
  replace(channels);
  const snapshot = () => ({
    ...workspaceState(current), activeNav: current, scrollTop: 0, focusedItemId: null,
    recoveryKey: blocked() ? capture().draft.draftKey : undefined
  });
  const history = createNavHistory(snapshot, state => {
    routes.selectNav(state.recoveryKey);
    current = state.activeNav;
  }, () => {});
  history.reset();
  function select(next) {
    const before = snapshot();
    routes.selectNav();
    current = next;
    history.push(before);
  }
  const pick = ch => routes.pick(ch, capture(), base());
  return { ...routes, replace, drafts, blocked, capture, pick, select, history, draft: ch => draftFor(library, key(ch)) };
}

test('channel deletion blocks posting only while the lost draft is active, including Back and Forward', async () => {
  const ws = workspace(plums);
  const draft = ws.capture().draft;
  const files = [file('plums'), file('extra')];
  draft.set(value('  Draft plums\n', files, true));
  ws.replace([general, notes]);
  assert.equal(ws.blocked(), true);
  assert.equal(ws.capture().draft, draft);
  ws.select(nav(notes));
  assert.equal(ws.blocked(), false);
  assert.equal(ws.capture().draft, ws.draft(notes));
  assert.deepEqual(ws.capture().draft.value, value());
  ws.replace([general, notes]);
  assert.deepEqual(ws.drafts(), [draft]);
  ws.history.go(-1);
  assert.equal(ws.blocked(), true);
  assert.equal(ws.capture().draft.value.files[1], files[1]);
  ws.history.go(1);
  for (const next of [{ kind: 'lens', lens: 'media' }, { kind: 'lens', lens: 'everything' }, nav(notes, 'thread')]) {
    ws.select(next);
    assert.equal(ws.blocked(), false);
    assert.deepEqual(ws.drafts(), [draft]);
  }
  ws.resume(draft);
  assert.deepEqual(ws.capture().draft.value, value('  Draft plums\n', files, true));
  ws.pick(notes);
  assert.equal(ws.blocked(), false);
  assert.equal(ws.capture().threadId, null);
  assert.equal(ws.capture().draft, ws.draft(notes));
  assert.equal(ws.capture().draft.value.files[0], files[0]);
  assert.equal(ws.drafts().length, 0);
  assert.equal(stored().has(key(plums)), false);
  assert.equal(stored().get(key(notes)), '  Draft plums\n');
  await ws.capture().draft.submit(async posts => posts.length);
  assert.equal(stored().size, 0);
});

test('an occupied target gets a separate one-time save, and never absorbs or sends its own draft', async () => {
  const ws = workspace();
  const own = value('Draft notes', [file('notes')]);
  ws.draft(notes).set(own);
  await ws.draft(notes).flush();
  ws.pick(plums);
  const orphan = ws.capture().draft;
  const staged = file('plums');
  orphan.set(value('Draft plums', [staged]));
  await orphan.flush();
  ws.replace([general, notes]);
  ws.select(nav(notes));
  assert.deepEqual(ws.capture().draft.value, own);
  ws.resume(orphan);
  ws.pick(notes);
  assert.equal(ws.blocked(), false);
  assert.equal(ws.capture().draft, orphan);
  assert.equal(ws.capture().separate, true);
  const request = ws.capture();
  const sent = await request.draft.submit(async posts => {
    assert.equal(request.channelId, notes.id);
    assert.equal(request.threadId, null);
    assert.equal(posts.length, 1);
    assert.equal(posts[0].body, 'Draft plums');
    assert.equal(posts[0].files[0], staged);
    ws.selectNav();
    assert.deepEqual(ws.capture().draft.value, own);
    return 1;
  });
  assert.equal(sent, true);
  assert.equal(ws.drafts().length, 0);
  assert.deepEqual(stored(), new Map([[key(notes), 'Draft notes']]));
  ws.history.go(-1);
  assert.equal(ws.capture().draft, ws.draft(general));
  assert.equal(ws.blocked(), false);
});

test('a file-only draft and inactive text draft survive independent deletions, discard and a reused slug', async () => {
  const ws = workspace(plums);
  const first = ws.draft(plums);
  first.set(value('My plums'));
  await first.flush();
  const second = ws.draft(pears);
  const staged = file('pears');
  second.set(value('', [staged]));
  ws.replace([general, notes]);
  assert.deepEqual(ws.drafts(), [first, second]);
  assert.equal(ws.draftFor.unsafeToClose(), true);
  ws.resume(second);
  ws.replace([general, notes, { ...plums, id: 'replacement' }]);
  assert.equal(ws.capture().draft.value.files[0], staged);
  first.discard();
  assert.equal(stored().size, 0);
  assert.deepEqual(ws.drafts(), [second]);
  second.discard();
  assert.deepEqual(ws.drafts(), []);
  assert.equal(ws.draftFor.unsafeToClose(), false);
  assert.equal(ws.blocked(), false);
  assert.equal(get(ws.pickedCapture), undefined);
  ws.select(nav(plums));
  assert.deepEqual(ws.capture().draft.value, value());
});

test('a reload scans only the current library and respects redirects, provisional replies and actual channel IDs', async () => {
  const open = createDrafts();
  for (const [library, id, body] of [
    ['home', key(plums), 'recover'], ['home', key(pears), 'merged'], ['home', key(notes), 'live'],
    ['home', 'thread:reply', 'keep reply'], ['home', 'reply:post', 'keep parent'],
    ['away', key(plums), 'other library']
  ]) {
    const draft = open(library, id);
    draft.set(value(body));
    await draft.flush();
  }
  const ws = workspace();
  ws.replace([general, notes, { ...plums, id: 'new' }], { by_id: { [pears.id]: notes.id }, by_slug: {} });
  assert.deepEqual(ws.drafts().map(d => d.value.body), ['recover']);
  assert.equal(ws.draft(notes).value.body, 'live\n\nmerged');
  assert.equal(ws.blocked(), false);
  ws.resume(ws.drafts()[0]);
  ws.replace([general, notes], undefined, 'away');
  assert.deepEqual(ws.drafts().map(d => d.value.body), ['other library']);
  assert.equal(ws.blocked(), false);
  ws.drafts()[0].discard();
  assert.equal(stored('away').size, 0);
  assert.equal(stored().get(key(plums)), 'recover');
  assert.equal(stored().get('thread:reply'), 'keep reply');
});

test('an incomplete channel cache cannot mark a live draft unavailable before bootstrap', async () => {
  const routes = createComposerDrafts();
  const draft = routes.draftFor('home', key(plums));
  draft.set(value('still live'));
  await draft.flush();
  const current = routes.home('home', nav(general), general);
  function replace(next, ready) {
    routes.replaceChannels({
      libraryId: 'home', previous: [], next, channels: channelIndex(next), current, nav: nav(general), ready
    });
  }
  replace([general], false);
  assert.deepEqual(get(routes.recoveries), []);
  replace([general, plums], true);
  assert.deepEqual(get(routes.recoveries), []);
  assert.equal(routes.home('home', nav(plums), plums).draft, draft);
});

test('a confirmed deleted reply or provisional parent reopens as a draft for a fresh top-level post', async () => {
  const ws = workspace();
  const parent = { id: 'post', channel_id: general.id };
  const reply = ws.reply('home', parent, 'thread');
  reply.set(value('unsent reply'));
  await reply.flush();
  ws.replace([general, notes]);
  assert.equal(ws.drafts().length, 0);
  ws.removedThread('thread', ws.capture());
  assert.deepEqual(ws.drafts(), [reply]);
  assert.equal(stored().has('thread:thread'), false);
  const first = ws.reply('home', { ...parent, id: 'new-post' }, null);
  first.set(value('first reply'));
  ws.removedItems(new Set(['unrelated', 'new-post']));
  assert.equal(stored().has('reply:new-post'), false);
  const next = workspace();
  assert.deepEqual(next.drafts().map(d => d.value.body).sort(), ['first reply', 'unsent reply']);
  next.resume(next.drafts()[0]);
  next.pick(notes);
  assert.equal(next.capture().threadId, null);
  assert.equal(next.drafts().length, 1);
  assert.equal(next.draft(general).hasWork, false);
});

test('two tabs retiring the same thread leave a single stored reply and keep local files', async () => {
  const parent = { id: 'post', channel_id: general.id };
  const owner = workspace();
  const original = owner.reply('home', parent, 'thread');
  const staged = file('reply');
  original.set(value('reply', [staged]));
  await original.flush();
  const passive = workspace();
  passive.removedThread('thread', passive.capture());
  owner.removedThread('thread', owner.capture());
  assert.equal(owner.drafts()[0].value.files[0], staged);
  assert.equal(get(original.warning), null);
  assert.equal(stored().size, 1);
  assert.deepEqual(workspace().drafts().map(draft => draft.value.body), ['reply']);
  original.discard();
  passive.draftFor.storageChanged('wzyrm_drafts_v1:home');
  assert.deepEqual(passive.drafts(), []);
});

test('late work from a removed thread or channel cannot disappear after closing the drawer', async () => {
  const ws = workspace();
  const parent = { id: 'post', channel_id: plums.id };
  const recording = ws.reply('home', parent, 'thread');
  ws.removedThread('thread', ws.capture());
  assert.deepEqual(ws.drafts(), []);
  const fileAfterClose = file('memo');
  recording.set(value('', [fileAfterClose]));
  assert.equal(ws.drafts()[0].value.files[0], fileAfterClose);
  const reply = ws.reply('home', parent, 'another-thread');
  reply.set(value('pending reply'));
  const request = Promise.withResolvers();
  const sending = reply.submit(() => request.promise);
  ws.replace([general, notes]);
  assert.deepEqual(ws.drafts(), [recording]);
  request.resolve(0);
  assert.equal(await sending, false);
  assert.deepEqual(ws.drafts(), [recording, reply]);
  assert.deepEqual(ws.capture().draft.value, value());
});

test('a stored sidebar thread is recovered when its owning channel is removed after reload', async () => {
  const plumsWithThread = { ...plums, threads: [{ id: 'plans', channel_id: plums.id }] };
  const original = createDrafts()('home', 'thread:plans');
  original.set(value('remember this'));
  await original.flush();
  const ws = workspace(general, [general, notes, plumsWithThread]);
  assert.deepEqual(ws.drafts(), []);
  ws.replace([general, notes]);
  assert.deepEqual(ws.drafts().map(draft => draft.value.body), ['remember this']);
  assert.equal(stored().has('thread:plans'), false);
});

test('a pending submission is not a second recoverable draft, but failure makes it reachable again', async () => {
  const ws = workspace(plums);
  const original = ws.draft(plums);
  const attachment = file('plums');
  original.set(value('unsaved', [attachment]));
  const hold = Promise.withResolvers();
  const saving = original.submit(() => hold.promise);
  ws.replace([general, notes]);
  assert.equal(ws.blocked(), false);
  assert.deepEqual(ws.drafts(), []);
  ws.select(nav(notes));
  ws.draft(notes).set(value('new note'));
  hold.resolve(0);
  assert.equal(await saving, false);
  assert.deepEqual(ws.drafts(), [original]);
  assert.equal(ws.capture().draft.value.body, 'new note');
  ws.resume(original);
  assert.equal(ws.capture().draft.value.files[0], attachment);
});

test('a one-time target with its own draft cannot leak the redirected source back into #general', async () => {
  const ws = workspace();
  ws.draft(plums).set(value('prior plums', [file('prior')]));
  const generalDraft = ws.draft(general);
  generalDraft.set(value('from general', [file('general')]));
  await generalDraft.flush();
  ws.pick(plums);
  assert.equal(ws.capture().draft, generalDraft);
  ws.replace([general, notes]);
  assert.equal(ws.blocked(), true);
  assert.equal(ws.drafts().length, 2);
  assert.notEqual(ws.draft(general), generalDraft);
  assert.equal(stored().has(key(general)), false);
  ws.resume();
  assert.equal(ws.capture().draft.hasContent, false);
  ws.resume(generalDraft);
  ws.pick(notes);
  assert.equal(ws.capture().draft.value.body, 'from general');
  assert.deepEqual(ws.drafts().map(d => d.value.body), ['prior plums']);
});

test('passive recovery follows another window while local files and newer stored work remain independent', async () => {
  const other = createDrafts()('home', key(plums));
  other.set(value('first version'));
  await other.flush();
  const ws = workspace(general, [general, notes]);
  const [draft] = ws.drafts();
  const notify = () => ws.draftFor.storageChanged('wzyrm_drafts_v1:home');
  other.set(value('later version'));
  await other.flush();
  notify();
  assert.equal(draft.value.body, 'later version');
  other.discard();
  notify();
  assert.equal(ws.drafts().length, 0);
  const staged = file('mine');
  draft.set(value('my work', [staged]));
  await draft.flush();
  const newer = createDrafts()('home', key(plums));
  newer.set(value('different window'));
  await newer.flush();
  notify();
  assert.equal(draft.value.files[0], staged);
  assert.equal(get(draft.warning), 'conflict');
  draft.discard();
  assert.equal(stored().get(key(plums)), 'different window');
});

test('a move cannot claim another window’s destination text even when the captions match', async () => {
  const ws = workspace(plums);
  ws.draft(notes);
  const other = createDrafts()('home', key(notes));
  other.set(value('same caption'));
  await other.flush();
  ws.draftFor.storageChanged('wzyrm_drafts_v1:home');
  const original = ws.capture().draft;
  original.set(value('same caption', [file('plums')]));
  ws.replace([general, notes]);
  ws.pick(notes);
  assert.equal(ws.capture().draft, original);
  await ws.capture().draft.submit(async () => 1);
  assert.deepEqual(stored(), new Map([[key(notes), 'same caption']]));
});

test('a newly available channel ID retires its recovery prompt without losing staged files', async () => {
  const ws = workspace(plums);
  const draft = ws.capture().draft;
  const staged = file('local');
  draft.set(value('local', [staged]));
  ws.replace([general, notes]);
  assert.equal(ws.blocked(), true);
  ws.replace([general, notes, plums]);
  assert.equal(ws.blocked(), false);
  assert.equal(ws.drafts().length, 0);
  ws.select(nav(plums));
  assert.equal(ws.capture().draft.value.files[0], staged);
});

test('an empty one-time pick follows a channel merge and keeps later edits on the surviving ID', () => {
  const ws = workspace();
  ws.pick(plums);
  ws.replace([general, notes], { by_id: { [plums.id]: notes.id }, by_slug: {} });
  const staged = file('after-merge');
  ws.capture().draft.set(value('after merge', [staged]));
  assert.equal(ws.capture().channelId, notes.id);
  assert.equal(ws.drafts().length, 0);
  ws.select(nav(notes));
  assert.equal(ws.capture().draft.value.files[0], staged);
});

test('moving the newest of 32 persisted drafts does not evict the oldest to make a temporary copy', async () => {
  const live = Array.from({ length: 31 }, (_, i) => channel('keep-' + i));
  const ws = workspace(plums, [plums, general, ...live]);
  for (const ch of [...live, plums]) {
    const draft = ws.draft(ch);
    draft.set(value(ch.name));
    await draft.flush();
  }
  ws.replace([general, ...live]);
  ws.pick(general);
  assert.equal(stored().has(key(plums)), false);
  assert.equal(stored().get(key(general)), 'plums');
  for (const ch of live) assert.equal(stored().get(key(ch)), ch.name);
});

test('#41: restoring a deleted parent post reconciles its recovered reply back into an empty reply drawer without touching main draft', async () => {
  const ws = workspace();
  const mainDraft = ws.capture().draft;
  mainDraft.set(value('Main draft'));
  const parent = { id: 'post-41', channel_id: general.id, channel_slug: 'general', body: 'Parent post', reply_thread_id: 'thr-41' };
  const reply = ws.reply('home', parent, parent.reply_thread_id);
  const staged = file('plans');
  reply.set(value('Reply plans', [staged]));
  await reply.flush();

  ws.removedItems(new Set([parent.id]));
  assert.deepEqual(ws.drafts(), [reply]);
  assert.equal(get(ws.recoveries)[0].restoredParent, undefined);
  assert.equal(mainDraft.value.body, 'Main draft');

  ws.observeLiveItems([parent]);
  assert.equal(get(ws.recoveries)[0].restoredParent?.id, parent.id);

  assert.equal(ws.resumeReply(reply, parent, parent.reply_thread_id), true);
  assert.deepEqual(ws.drafts(), []);
  assert.equal(get(ws.pickedReply), undefined);
  assert.equal(mainDraft.value.body, 'Main draft');
  const restored = ws.reply('home', parent, parent.reply_thread_id);
  assert.equal(restored.value.body, 'Reply plans');
  assert.equal(restored.value.files[0], staged);
  assert.equal(stored().get('thread:' + parent.reply_thread_id), 'Reply plans');
  assert.equal(stored().has('orphan:thread:' + parent.reply_thread_id), false);
});

test('#41: resuming a recovered reply into an occupied reply drawer preserves both the main draft and the independent reply draft', async () => {
  const ws = workspace();
  const mainDraft = ws.capture().draft;
  mainDraft.set(value('Main draft'));
  const parent = { id: 'post-41b', channel_id: general.id, channel_slug: 'general', body: 'Parent post', reply_thread_id: null };
  const recovered = ws.reply('home', parent, null);
  const staged = file('plans');
  recovered.set(value('Reply plans', [staged]));
  await recovered.flush();

  ws.removedItems(new Set([parent.id]));
  ws.observeLiveItems([parent]);

  // User opens the restored reply drawer and types a newer independent reply draft first
  const independent = ws.reply('home', parent, null);
  const otherFile = file('other');
  independent.set(value('Independent reply', [otherFile]));
  await independent.flush();

  // Resuming recovered reply keeps it separate without overwriting independent or mainDraft
  assert.equal(ws.resumeReply(recovered, parent, null), true);
  const picked = get(ws.pickedReply);
  assert.ok(picked);
  assert.equal(picked.parentId, parent.id);
  assert.equal(picked.draft, recovered);
  assert.equal(picked.separate, true);
  assert.equal(independent.value.body, 'Independent reply');
  assert.equal(independent.value.files[0], otherFile);
  assert.equal(mainDraft.value.body, 'Main draft');

  // Submitting recovered reply clears pickedReply & recoveries while preserving independent and mainDraft
  assert.equal(await picked.draft.submit(async posts => {
    assert.equal(posts.length, 1);
    assert.equal(posts[0].body, 'Reply plans');
    assert.equal(posts[0].files[0], staged);
    return 1;
  }), true);
  assert.equal(get(ws.pickedReply), undefined);
  assert.deepEqual(ws.drafts(), []);
  assert.equal(independent.value.body, 'Independent reply');
  assert.equal(independent.value.files[0], otherFile);
  assert.equal(mainDraft.value.body, 'Main draft');
});

test('#41: recovered reply reconciles across reload, re-deletion clears availability, and permanent thread deletion stays unavailable', async () => {
  const open = createDrafts();
  for (const [id, body] of [
    ['orphan:reply:parent-no-thread', 'Provisional reply'],
    ['orphan:thread:thr-existing', 'Existing thread reply']
  ]) {
    const d = open('home', id);
    d.set(value(body));
    await d.flush();
  }
  const ws = workspace();
  assert.equal(get(ws.recoveries).length, 2);

  const p1 = { id: 'parent-no-thread', channel_id: general.id, channel_slug: 'general', reply_thread_id: null };
  const p2 = { id: 'parent-with-thread', channel_id: general.id, channel_slug: 'general', reply_thread_id: 'thr-existing' };
  ws.observeLiveItems([p1, p2]);
  assert.deepEqual(
    get(ws.recoveries).map(r => r.restoredParent?.id).sort(),
    ['parent-no-thread', 'parent-with-thread']
  );

  // Re-deleting p1 clears its restoredParent and reverts to unavailable fallback
  ws.removedItems(new Set([p1.id]));
  assert.equal(get(ws.recoveries).find(r => r.draft.value.body === 'Provisional reply')?.restoredParent, undefined);
  assert.equal(get(ws.recoveries).find(r => r.draft.value.body === 'Existing thread reply')?.restoredParent?.id, p2.id);

  // Deleting a reply thread directly (while parent remains alive with reply_thread_id: null) must NOT reconcile to parent
  const liveParent = { id: 'live-parent', channel_id: general.id, channel_slug: 'general', reply_thread_id: 'thr-deleted' };
  const reply = ws.reply('home', liveParent, 'thr-deleted');
  reply.set(value('Lost thread reply'));
  await reply.flush();
  ws.removedThread('thr-deleted', ws.capture());
  ws.observeLiveItems([{ ...liveParent, reply_thread_id: null }]);
  assert.equal(get(ws.recoveries).find(r => r.draft === reply)?.restoredParent, undefined);

  // Partitioning puts a matching restored reply into thread recovery and avoids duplicating it in main
  const mainDraft = ws.capture().draft;
  const rows = get(ws.recoveries);
  const whenOpen = partitionRecoveries(rows, p2.id, mainDraft);
  assert.deepEqual(whenOpen.thread.map(r => r.restoredParent?.id), [p2.id]);
  assert.equal(whenOpen.main.some(r => r.restoredParent?.id === p2.id), false);
  const whenClosed = partitionRecoveries(rows, undefined, mainDraft);
  assert.equal(whenClosed.thread.length, 0);
  assert.equal(whenClosed.main.length, rows.length);
});
