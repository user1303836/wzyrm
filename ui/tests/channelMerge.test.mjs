import assert from 'node:assert/strict';
import { test } from 'node:test';
import { get } from 'svelte/store';
import {
  applyChannelMerge,
  channelIndex,
  clearSlugRedirect,
  mergeChannelRedirects
} from '../src/lib/channels.ts';
import {
  isMergeableChannel,
  pruneChannelSelection,
  slugifyMergeName,
  updateChannelSelection,
  validateMergeName
} from '../src/lib/channelMerge.ts';
import { createDrafts, draftTextLimit, TransferDrafts } from '../src/lib/drafts.ts';
import { listOfflineDrops, remapCachedChannels, stageOfflineDrops } from '../src/lib/offline.ts';
import { remapRecentChannels, rememberChannel } from '../src/lib/destinations.ts';
import { recentSearches, remapRecentSearches, rememberSearch } from '../src/lib/exploreMemory.ts';
import { createNavHistory, workspaceState } from '../src/lib/navHistory.ts';
import { shelfEntry, ShelfStore } from '../src/lib/shelf.ts';
import { remapSidebarFavorites, sidebarPrefs } from '../src/lib/sidebar.ts';
import { remapSavedViewModes } from '../src/lib/workspace.ts';

function mockStorage(t) {
  const map = new Map();
  const prevLocal = globalThis.localStorage;
  const prevWin = globalThis.window;
  globalThis.localStorage = {
    getItem: (k) => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => { map.set(k, String(v)); },
    removeItem: (k) => { map.delete(k); },
    clear: () => { map.clear(); }
  };
  if (!globalThis.window) {
    globalThis.window = {
      addEventListener() {},
      removeEventListener() {}
    };
  }
  t.after(() => {
    globalThis.localStorage = prevLocal;
    globalThis.window = prevWin;
  });
  return map;
}

const chA = { id: 'ch-a', slug: 'alpha', name: 'Alpha', icon: '', position: 1, kind: 'stream', default_view: 'stream', item_count: 3, created_at: '2026-01-01T00:00:00Z' };
const chB = { id: 'ch-b', slug: 'beta', name: 'Beta', icon: '', position: 2, kind: 'stream', default_view: 'stream', item_count: 5, created_at: '2026-01-01T00:00:00Z' };
const chOther = { id: 'ch-o', slug: 'other', name: 'Other', icon: '', position: 3, kind: 'stream', default_view: 'stream', item_count: 1, created_at: '2026-01-01T00:00:00Z' };
const chScratch = { id: 'ch-s', slug: '_', name: '_', icon: '', position: 0, kind: 'scratchpad', default_view: 'stream', item_count: 0, created_at: '2026-01-01T00:00:00Z' };

test('name validation and slug normalization mirror backend rules', () => {
  assert.equal(isMergeableChannel(chA), true);
  assert.equal(isMergeableChannel(chScratch), false);

  assert.deepEqual(slugifyMergeName('  #Café Notes!!  '), { slug: 'cafe-notes', nonLatinFallback: false });
  assert.deepEqual(slugifyMergeName("Dan's v2.0"), { slug: 'dans-v20', nonLatinFallback: false });
  assert.deepEqual(slugifyMergeName('A & B / C'), { slug: 'a-b-c', nonLatinFallback: false });
  assert.deepEqual(slugifyMergeName('日本語'), { slug: '', nonLatinFallback: true });
  assert.deepEqual(slugifyMergeName('🔥'), { slug: '', nonLatinFallback: true });
  assert.deepEqual(slugifyMergeName('!!!'), { slug: '', nonLatinFallback: false });

  const all = [chA, chB, chOther, chScratch];
  assert.equal(validateMergeName('', [chA, chB], all).valid, false);
  assert.equal(validateMergeName('   ###  ', [chA, chB], all).valid, false);
  assert.equal(validateMergeName('---', [chA, chB], all).valid, false);
  assert.equal(validateMergeName('_', [chA, chB], all).valid, false);
  assert.equal(validateMergeName('a'.repeat(101), [chA, chB], all).valid, false);
  assert.equal(validateMergeName('bad\x07name', [chA, chB], all).valid, false);
  assert.equal(validateMergeName('\tvalid', [chA, chB], all).valid, false);

  const emoji = validateMergeName('🔥', [chA, chB], all);
  assert.equal(emoji.valid, true);
  assert.equal(emoji.nonLatinFallback, true);
  assert.equal(emoji.slug, '');

  const conflict = validateMergeName('#Other', [chA, chB], all);
  assert.equal(conflict.valid, false);
  assert.equal(conflict.conflictChannel?.id, 'ch-o');
  assert.match(conflict.error ?? '', /already exists/i);

  const reuse = validateMergeName('Alpha', [chA, chB], all);
  assert.equal(reuse.valid, true);
  assert.equal(reuse.reusingChannel?.id, 'ch-a');
  assert.equal(reuse.slug, 'alpha');

  const brandNew = validateMergeName('Combined Archive', [chA, chB], all);
  assert.equal(brandNew.valid, true);
  assert.equal(brandNew.reusingChannel, undefined);
  assert.equal(brandNew.slug, 'combined-archive');

  const cjk = validateMergeName('日本語メモ', [chA, chB], all);
  assert.equal(cjk.valid, true);
  assert.equal(cjk.nonLatinFallback, true);

  // R2-7: Accented & CJK channels created with legacy slugify ("caf", "channel")
  // must reuse their existing source channel when keeping name AND reject twin collisions when unselected.
  const chCafe = { ...chA, id: 'ch-cafe', slug: 'caf', name: 'Café' };
  const chJp = { ...chA, id: 'ch-jp', slug: 'channel', name: '日本語' };
  const allIntl = [chA, chB, chOther, chCafe, chJp, chScratch];

  const reuseCafe = validateMergeName('Café', [chCafe, chOther], allIntl);
  assert.equal(reuseCafe.valid, true);
  assert.equal(reuseCafe.reusingChannel?.id, 'ch-cafe');
  assert.equal(reuseCafe.slug, 'caf');
  assert.equal(reuseCafe.nonLatinFallback, false);

  const reuseJp = validateMergeName('日本語', [chJp, chOther], allIntl);
  assert.equal(reuseJp.valid, true);
  assert.equal(reuseJp.reusingChannel?.id, 'ch-jp');
  assert.equal(reuseJp.slug, 'channel');
  assert.equal(reuseJp.nonLatinFallback, false);

  const twinCafe = validateMergeName('Café', [chA, chB], allIntl);
  assert.equal(twinCafe.valid, false);
  assert.equal(twinCafe.conflictChannel?.id, 'ch-cafe');
  assert.equal(twinCafe.slug, 'caf');

  const twinJp = validateMergeName('日本語', [chA, chB], allIntl);
  assert.equal(twinJp.valid, false);
  assert.equal(twinJp.conflictChannel?.id, 'ch-jp');
  assert.equal(twinJp.slug, 'channel');

  // If two selected sources share the same normalized display name and neither matches the slug,
  // display-name fallback must not arbitrarily pick one.
  const chCafe2 = { ...chCafe, id: 'ch-cafe-2', slug: 'caf-2', name: 'café' };
  const dupSelected = validateMergeName('Café', [chCafe, chCafe2], [chCafe, chCafe2, chScratch]);
  assert.equal(dupSelected.valid, true);
  assert.equal(dupSelected.reusingChannel, undefined);
  assert.equal(dupSelected.slug, 'cafe');
});

test('sidebar multi-select handles Cmd/Ctrl toggle, Shift range, active anchor, and pruning', () => {
  const ordered = ['ch-1', 'ch-2', 'ch-3', 'ch-4', 'ch-5'];
  // Cmd-click toggles single item without auto-selecting active channel.
  let res = updateChannelSelection(new Set(), null, 'ch-2', ordered, {
    metaOrCtrl: true, shift: false, activeChannelId: 'ch-1'
  });
  assert.deepEqual([...res.selected], ['ch-2']);
  assert.equal(res.anchorId, 'ch-2');

  res = updateChannelSelection(res.selected, res.anchorId, 'ch-4', ordered, {
    metaOrCtrl: true, shift: false, activeChannelId: 'ch-1'
  });
  assert.deepEqual([...res.selected], ['ch-2', 'ch-4']);

  // Toggle off ch-2.
  res = updateChannelSelection(res.selected, res.anchorId, 'ch-2', ordered, {
    metaOrCtrl: true, shift: false, activeChannelId: 'ch-1'
  });
  assert.deepEqual([...res.selected], ['ch-4']);

  // Shift-click from activeChannelId when no prior selection exists.
  const range = updateChannelSelection(new Set(), null, 'ch-4', ordered, {
    metaOrCtrl: false, shift: true, activeChannelId: 'ch-2'
  });
  assert.deepEqual([...range.selected], ['ch-2', 'ch-3', 'ch-4']);
  assert.equal(range.anchorId, 'ch-2');

  // Reverse Shift-click range.
  const rev = updateChannelSelection(range.selected, range.anchorId, 'ch-1', ordered, {
    metaOrCtrl: false, shift: true, activeChannelId: 'ch-2'
  });
  assert.deepEqual([...rev.selected], ['ch-1', 'ch-2']);

  // Plain click clears multi-select and sets anchor.
  const plain = updateChannelSelection(rev.selected, rev.anchorId, 'ch-3', ordered, {
    metaOrCtrl: false, shift: false, activeChannelId: 'ch-1'
  });
  assert.equal(plain.selected.size, 0);
  assert.equal(plain.anchorId, 'ch-3');

  // Prune removes collapsed or remotely deleted IDs.
  const pruned = pruneChannelSelection(new Set(['ch-1', 'ch-3', 'gone']), ['ch-1', 'ch-2']);
  assert.deepEqual([...pruned], ['ch-1']);
});

test('channel merge redirects handle new target, reused target, chains, cycles, and slug reuse', () => {
  const chC = { ...chA, id: 'ch-c', slug: 'gamma', name: 'Gamma', item_count: 8 };
  const merged1 = {
    target_channel: chC,
    merged_channels: [
      { id: 'ch-a', slug: 'alpha', name: 'Alpha' },
      { id: 'ch-b', slug: 'beta', name: 'Beta' }
    ],
    source_ids: ['ch-a', 'ch-b'],
    source_slugs: ['alpha', 'beta'],
    removed_channel_ids: ['ch-a', 'ch-b'],
    removed_channel_slugs: ['alpha', 'beta'],
    reused_target_id: false,
    counts: { top_level_items: 8, reply_items: 0, total_live_items: 8, threads: 0, archived_threads: 0, pinned_items: 0, deleted_items: 0, deleted_attachments: 0, attachments: 0 }
  };

  const after1 = applyChannelMerge([chScratch, chA, chB, chOther], merged1);
  assert.deepEqual(after1.map((c) => c.id), ['ch-s', 'ch-c', 'ch-o']);

  const redirects1 = mergeChannelRedirects(undefined, merged1);
  assert.equal(redirects1.by_id['ch-a'], 'ch-c');
  assert.equal(redirects1.by_id['ch-b'], 'ch-c');
  assert.equal(redirects1.by_slug['alpha'], 'ch-c');
  assert.equal(redirects1.by_slug['beta'], 'ch-c');

  // Chained merge: gamma + other -> delta.
  const chD = { ...chC, id: 'ch-d', slug: 'delta', name: 'Delta', item_count: 9 };
  const merged2 = {
    target_channel: chD,
    merged_channels: [
      { id: 'ch-c', slug: 'gamma', name: 'Gamma' },
      { id: 'ch-o', slug: 'other', name: 'Other' }
    ],
    source_ids: ['ch-c', 'ch-o'],
    source_slugs: ['gamma', 'other'],
    removed_channel_ids: ['ch-c', 'ch-o'],
    removed_channel_slugs: ['gamma', 'other'],
    reused_target_id: false,
    counts: merged1.counts
  };
  const after2 = applyChannelMerge(after1, merged2);
  const redirects2 = mergeChannelRedirects(redirects1, merged2);
  assert.equal(redirects2.by_id['ch-a'], 'ch-d');
  assert.equal(redirects2.by_slug['alpha'], 'ch-d');

  // New channel later claims slug "alpha" -> slug redirect clears, old UUID redirect persists!
  const chAlphaNew = { ...chA, id: 'ch-a-new', slug: 'alpha', name: 'Alpha New', position: 5 };
  const redirects3 = clearSlugRedirect(redirects2, 'alpha');
  const idx = channelIndex([...after2, chAlphaNew], after2, redirects3);
  assert.equal(idx.resolve('ch-a')?.id, 'ch-d');
  assert.equal(idx.resolve(undefined, 'alpha')?.id, 'ch-a-new');
  assert.equal(idx.resolve(undefined, 'beta')?.id, 'ch-d');

  // Cycle guard on malformed redirect map never hangs.
  const cyclic = channelIndex([chD], [], { by_id: { x: 'y', y: 'x' }, by_slug: { old: 'x' } });
  assert.equal(cyclic.resolve('x'), undefined);
  assert.equal(cyclic.resolve(undefined, 'old'), undefined);

  // Item, nested refs, QueuedDrop, query CSV dedupe, and nav remap cleanly.
  const idx1 = channelIndex(after1, [chScratch, chA, chB, chOther], redirects1);
  const targetItem = { id: 'it-b', channel_id: 'ch-b', channel_slug: 'beta', body: 'hi', created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', seq: 2, author_kind: 'user', author_name: 'me', pinned: false };
  const sourceItem = { ...targetItem, id: 'it-a', channel_id: 'ch-a', channel_slug: 'alpha', refs: [{ source_item_id: 'it-a', target_item_id: 'it-b', relation: 'ref', position: 0, target: targetItem }] };
  const mappedItem = idx1.item(sourceItem);
  assert.equal(mappedItem.channel_id, 'ch-c');
  assert.equal(mappedItem.channel_slug, 'gamma');
  assert.equal(mappedItem.refs[0].target.channel_id, 'ch-c');
  assert.equal(mappedItem.refs[0].target.channel_slug, 'gamma');

  // QueuedDrop remaps channelId, channelSlug, and draftKey while preserving threadId & replyTo.
  const drop = {
    id: 'q1',
    channelId: 'ch-a',
    channelSlug: 'alpha',
    threadId: 'th-1',
    replyTo: { id: 'root-1', title: 'Root' },
    draftKey: 'channel:ch-a',
    body: 'queued',
    files: [],
    createdAt: '2026-01-01T00:00:00Z',
    sourceDevice: 'mac'
  };
  const mappedDrop = idx1.drop(drop);
  assert.equal(mappedDrop.channelId, 'ch-c');
  assert.equal(mappedDrop.channelSlug, 'gamma');
  assert.equal(mappedDrop.draftKey, 'channel:ch-c');
  assert.equal(mappedDrop.threadId, 'th-1');
  assert.deepEqual(mappedDrop.replyTo, { id: 'root-1', title: 'Root' });

  // Query CSV and separate-token deduplication.
  assert.equal(idx1.query('in:#alpha,#beta test'), 'in:#gamma test');
  assert.equal(idx1.query('in:#alpha in:#beta test'), 'in:#gamma test');
  assert.equal(idx1.query('foo channel:alpha in:#beta bar'), 'foo channel:gamma bar');
  assert.equal(idx1.query('CHANNEL:"alpha, other, #beta"'), 'CHANNEL:"gamma, other"');
  assert.deepEqual(idx1.nav({ kind: 'channel', slug: 'alpha', threadId: 'th-1' }), { kind: 'channel', slug: 'gamma', threadId: 'th-1' });
});

test('ShelfStore remaps active items, undo history, and cold-open destination across merge', async (t) => {
  mockStorage(t);
  const store = new ShelfStore('lib-merge');
  const itemA = {
    id: 'i-a', seq: 1, channel_id: 'ch-a', channel_slug: 'alpha',
    author_kind: 'user', author_name: 'me', body: 'note a', pinned: false,
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z'
  };
  const itemB = { ...itemA, id: 'i-b', seq: 2, channel_id: 'ch-b', channel_slug: 'beta', body: 'note b' };

  await store.setChannel('alpha', 'ch-a');
  await store.add([shelfEntry(itemA)]);
  await store.remove();
  await store.add([shelfEntry(itemB)]);

  const chC = { ...chA, id: 'ch-c', slug: 'gamma', name: 'Gamma' };
  const idx = channelIndex([chC], [chA, chB], {
    by_id: { 'ch-a': 'ch-c', 'ch-b': 'ch-c' },
    by_slug: { alpha: 'ch-c', beta: 'ch-c' }
  });
  const synced = await store.syncChannels(idx);
  assert.equal(synced.channelId, 'ch-c');
  assert.equal(synced.channel, 'gamma');
  assert.equal(synced.entries[0].item.channel_id, 'ch-c');
  assert.equal(synced.entries[0].item.channel_slug, 'gamma');
  assert.equal(synced.lastClearedShelf[0].item.channel_id, 'ch-c');
  assert.equal(synced.lastClearedShelf[0].item.channel_slug, 'gamma');

  // Reopen cold from localStorage to verify WeakMap cache didn't emit stale JSON.
  const reopened = new ShelfStore('lib-merge');
  const restored = await reopened.restore();
  assert.deepEqual(restored.entries.map((e) => [e.item.id, e.item.channel_id, e.item.channel_slug]), [
    ['i-a', 'ch-c', 'gamma'],
    ['i-b', 'ch-c', 'gamma']
  ]);
});

test('merging a channel with a pending save keeps destination autosave running', async t => {
  mockStorage(t);
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const open = createDrafts();
  const source = open('lib', 'channel:ch-a');
  const target = open('lib', 'channel:ch-b');
  source.set({ body: 'sending', files: [], split: false });
  const saving = source.submit(async () => 1);
  target.set({ body: 'new destination note', files: [], split: false });
  const index = channelIndex([chB], [chA, chB], { by_id: { 'ch-a': 'ch-b' } });
  assert.equal(open.mergeChannels('lib', index).length, 1);
  await saving;
  t.mock.timers.tick(250);
  assert.equal(createDrafts()('lib', 'channel:ch-b').value.body, 'new destination note');
});

test('drafts combine unsent text and staged files across merged source channels without loss', (t) => {
  const storage = mockStorage(t);
  const lib = 'lib-drafts';
  // Seed a persisted-only draft for ch-b (not currently open in session).
  storage.set(`wzyrm_drafts_v1:${lib}`, JSON.stringify([['channel:ch-b', 'Draft from beta']]));

  const draftFor = createDrafts();
  const transferDrafts = new TransferDrafts();
  const draftA = draftFor(lib, 'channel:ch-a');
  const fileA = new File(['hello'], 'photo.png', { type: 'image/png' });
  draftA.set({ body: 'Draft from alpha', files: [fileA], split: false });
  transferDrafts.hold('tx-1', draftA, { body: 'Draft from alpha', files: [fileA] });

  const threadDraft = draftFor(lib, 'thread:th-1');
  threadDraft.set({ body: 'Thread reply draft', files: [], split: false });

  const chC = { ...chA, id: 'ch-c', slug: 'gamma', name: 'Gamma' };
  const idx = channelIndex([chC], [chA, chB], {
    by_id: { 'ch-a': 'ch-c', 'ch-b': 'ch-c' },
    by_slug: { alpha: 'ch-c', beta: 'ch-c' }
  });
  const moved = draftFor.mergeChannels(lib, idx);
  for (const { from, to } of moved) if (from) transferDrafts.remapDraft(from, to);

  const targetDraft = draftFor(lib, 'channel:ch-c');
  assert.equal(targetDraft.value.body, 'Draft from alpha\n\nDraft from beta');
  assert.equal(targetDraft.value.files.length, 1);
  assert.equal(targetDraft.value.files[0], fileA);
  // Thread draft remains untouched.
  assert.equal(draftFor(lib, 'thread:th-1').value.body, 'Thread reply draft');
  // Source keys are cleared from localStorage so obsolete drafts don't linger.
  const persisted = JSON.parse(storage.get(`wzyrm_drafts_v1:${lib}`) ?? '[]');
  assert.equal(persisted.some(([k]) => k === 'channel:ch-a' || k === 'channel:ch-b'), false);
  assert.equal(persisted.some(([k]) => k === 'channel:ch-c'), true);

  // Over-limit combined drafts stay intact in memory with a 'limit' warning instead of silently truncating.
  const hugeDraft = draftFor(lib, 'channel:ch-huge');
  hugeDraft.set({ body: 'x'.repeat(draftTextLimit - 10), files: [], split: false });
  const idx2 = channelIndex([chC], [chC], { by_id: { 'ch-huge': 'ch-c' }, by_slug: {} });
  draftFor.mergeChannels(lib, idx2);
  const mergedHuge = draftFor(lib, 'channel:ch-c');
  assert.equal(mergedHuge.value.body.length, 'Draft from alpha\n\nDraft from beta'.length + 2 + (draftTextLimit - 10));
  assert.equal(get(mergedHuge.warning), 'limit');
  assert.equal(draftFor.unsafeToClose(), true);
  assert.equal(createDrafts()(lib, 'channel:ch-c').value.body.length, draftTextLimit);
});

test('channel merge preserves full over-limit combined drafts at exact boundaries and flags previewMergeDraft (#20)', (t) => {
  const storage = mockStorage(t);
  const lib = 'lib-merge-bounds';

  // Exact fit boundary: 32,767 + '\n\n' (2) + 32,767 = 65,536 === draftTextLimit.
  const fitA = 'a'.repeat(32763) + 'EndA';
  const fitB = 'b'.repeat(32763) + 'EndB';
  assert.equal(fitA.length, 32767);
  assert.equal(fitB.length, 32767);
  storage.set(`wzyrm_drafts_v1:${lib}`, JSON.stringify([['channel:ch-a', fitA], ['channel:ch-b', fitB]]));
  const fitDrafts = createDrafts();
  const fitPreview = fitDrafts.previewMergeDraft(lib, [chA, chB]);
  assert.equal(fitPreview.length, draftTextLimit);
  assert.equal(fitPreview.exceedsLimit, false);
  const chFit = { ...chA, id: 'ch-fit', slug: 'fit', name: 'Fit' };
  const fitIdx = channelIndex([chFit], [chA, chB], { by_id: { 'ch-a': 'ch-fit', 'ch-b': 'ch-fit' }, by_slug: {} });
  fitDrafts.mergeChannels(lib, fitIdx);
  const fitTarget = fitDrafts(lib, 'channel:ch-fit');
  assert.equal(fitTarget.value.body.length, draftTextLimit);
  assert.ok(fitTarget.value.body.includes('EndA'));
  assert.ok(fitTarget.value.body.endsWith('EndB'));
  assert.equal(get(fitTarget.warning), null);
  assert.equal(fitDrafts.unsafeToClose(), false);
  assert.equal(createDrafts()(lib, 'channel:ch-fit').value.body, `${fitA}\n\n${fitB}`);

  // Immediately above boundary: 32,768 + '\n\n' (2) + 32,768 = 65,538 > draftTextLimit.
  const overA = 'a'.repeat(32764) + 'EndA';
  const overB = 'b'.repeat(32764) + 'EndB';
  assert.equal(overA.length, 32768);
  assert.equal(overB.length, 32768);
  storage.set(`wzyrm_drafts_v1:${lib}`, JSON.stringify([['channel:ch-a', overA], ['channel:ch-b', overB]]));
  const overDrafts = createDrafts();
  const overPreview = overDrafts.previewMergeDraft(lib, [chA, chB]);
  assert.equal(overPreview.length, draftTextLimit + 2);
  assert.equal(overPreview.exceedsLimit, true);
  assert.ok(overPreview.combinedBody.endsWith('EndB'));
  const chOver = { ...chA, id: 'ch-over', slug: 'over', name: 'Over' };
  const overIdx = channelIndex([chOver], [chA, chB], { by_id: { 'ch-a': 'ch-over', 'ch-b': 'ch-over' }, by_slug: {} });
  overDrafts.mergeChannels(lib, overIdx);
  const overTarget = overDrafts(lib, 'channel:ch-over');
  assert.equal(overTarget.value.body.length, draftTextLimit + 2);
  assert.ok(overTarget.value.body.includes('EndA'));
  assert.ok(overTarget.value.body.endsWith('EndB'));
  assert.equal(get(overTarget.warning), 'limit');
  assert.equal(overDrafts.unsafeToClose(), true);
  assert.equal(createDrafts()(lib, 'channel:ch-over').value.body.length, draftTextLimit);

  // Large merge: 40,000 + 40,000 -> 80,002 chars kept in memory with EndA and EndB intact.
  const bigA = 'x'.repeat(39996) + 'EndA';
  const bigB = 'y'.repeat(39996) + 'EndB';
  storage.set(`wzyrm_drafts_v1:${lib}`, JSON.stringify([['channel:ch-a', bigA], ['channel:ch-b', bigB]]));
  const bigDrafts = createDrafts();
  const bigPreview = bigDrafts.previewMergeDraft(lib, [chA, chB]);
  assert.equal(bigPreview.length, 80002);
  assert.equal(bigPreview.exceedsLimit, true);
  const chBig = { ...chA, id: 'ch-big', slug: 'big', name: 'Big' };
  const bigIdx = channelIndex([chBig], [chA, chB], { by_id: { 'ch-a': 'ch-big', 'ch-b': 'ch-big' }, by_slug: {} });
  bigDrafts.mergeChannels(lib, bigIdx);
  const bigTarget = bigDrafts(lib, 'channel:ch-big');
  assert.equal(bigTarget.value.body.length, 80002);
  assert.ok(bigTarget.value.body.includes('EndA'));
  assert.ok(bigTarget.value.body.endsWith('EndB'));
  assert.equal(get(bigTarget.warning), 'limit');
  assert.equal(bigDrafts.unsafeToClose(), true);
  assert.equal(createDrafts()(lib, 'channel:ch-big').value.body.length, draftTextLimit);
});

test('favorites, recent channels, saved view modes, recent searches, and navHistory remap cleanly', (t) => {
  mockStorage(t);
  const lib = 'lib-prefs';
  const remapId = (id) => (id === 'ch-a' || id === 'ch-b' ? 'ch-c' : id);

  // Favorites remap & deduplicate.
  const rawFav = JSON.stringify({ favorites: ['channel:ch-a', 'view:v1', 'channel:ch-b', 'channel:ch-o'] });
  const nextFav = remapSidebarFavorites(rawFav, remapId);
  assert.deepEqual(sidebarPrefs(nextFav).favorites, ['channel:ch-c', 'view:v1', 'channel:ch-o']);
  assert.equal(remapSidebarFavorites(nextFav, remapId), null);

  // Recent channels remap & deduplicate.
  rememberChannel(lib, 'ch-o');
  rememberChannel(lib, 'ch-b');
  rememberChannel(lib, 'ch-a');
  remapRecentChannels(lib, remapId);
  assert.deepEqual(JSON.parse(localStorage.getItem(`wzyrm_recent_channels_v1:${lib}`)), ['ch-c', 'ch-o']);

  // Saved view modes remap threads & preserve explicit target mode.
  const rawModes = JSON.stringify({
    'ch:alpha': 'grid',
    'ch:alpha:th:t1': 'stream',
    'ch:beta': 'semantic',
    'ch:other': 'grid'
  });
  const nextModes = JSON.parse(remapSavedViewModes(rawModes, new Map([['alpha', 'gamma'], ['beta', 'gamma']])));
  assert.equal(nextModes['ch:gamma'], 'grid');
  assert.equal(nextModes['ch:gamma:th:t1'], 'stream');
  assert.equal(nextModes['ch:other'], 'grid');
  assert.equal('ch:alpha' in nextModes, false);
  assert.equal('ch:beta' in nextModes, false);

  // Recent searches rewrite & deduplicate.
  rememberSearch(lib, 'in:#beta synth');
  rememberSearch(lib, 'in:#alpha synth');
  const chC = { ...chA, id: 'ch-c', slug: 'gamma', name: 'Gamma' };
  const idx = channelIndex([chC], [chA, chB], { by_id: { 'ch-a': 'ch-c', 'ch-b': 'ch-c' }, by_slug: { alpha: 'ch-c', beta: 'ch-c' } });
  remapRecentSearches(lib, idx.query);
  assert.deepEqual(recentSearches(lib), ['in:#gamma synth']);

  // navHistory rewrites back/forward snapshots across merged channels.
  let current = {
    ...workspaceState({ kind: 'channel', slug: 'alpha', threadId: 't1' }),
    activeNav: { kind: 'channel', slug: 'alpha', threadId: 't1' },
    scrollTop: 0,
    focusedItemId: null,
    tabDumpView: { filterText: '', groupBy: 'chronological', mode: 'list', destinationId: 'ch-b', scrollTop: 0 }
  };
  const history = createNavHistory(() => current, (s) => { current = s; }, () => {});
  history.reset();
  const prev = current;
  current = {
    ...workspaceState({ kind: 'channel', slug: 'beta' }),
    activeNav: { kind: 'channel', slug: 'beta' },
    scrollTop: 0,
    focusedItemId: null
  };
  history.push(prev);
  history.rewrite((snap) => ({
    ...snap,
    activeNav: idx.nav(snap.activeNav),
    ...(snap.tabDumpView ? { tabDumpView: { ...snap.tabDumpView, destinationId: idx.resolveId(snap.tabDumpView.destinationId) } } : {})
  }));
  assert.deepEqual(history.current.activeNav, { kind: 'channel', slug: 'gamma' });
  history.go(-1);
  assert.deepEqual(current.activeNav, { kind: 'channel', slug: 'gamma', threadId: 't1' });
  assert.equal(current.tabDumpView.destinationId, 'ch-c');
});

function mockIndexedDB(t) {
  const stores = {
    kv: new Map(),
    feeds: new Map(),
    outbox: new Map()
  };
  const prevIDB = globalThis.indexedDB;
  const prevRange = globalThis.IDBKeyRange;

  function makeReq(run) {
    const req = { result: undefined, error: null, onsuccess: null, onerror: null };
    queueMicrotask(() => {
      try {
        req.result = run();
        req.onsuccess?.({ target: req });
      } catch (err) {
        req.error = err;
        req.onerror?.({ target: req });
      }
    });
    return req;
  }

  function makeStore(name, keyPath) {
    const map = stores[name];
    return {
      get: (k) => makeReq(() => map.get(k)),
      getAll: () => makeReq(() => [...map.values()]),
      put: (val, k) => makeReq(() => {
        const key = keyPath ? val[keyPath] : k;
        map.set(key, val);
        return key;
      }),
      delete: (k) => makeReq(() => { map.delete(k); }),
      openCursor: (range) => {
        const req = { result: null, error: null, onsuccess: null, onerror: null };
        const entries = [...map.entries()].filter(([k]) => {
          if (!range) return true;
          const s = String(k);
          return s >= range.lower && s <= range.upper;
        });
        let idx = 0;
        function step() {
          queueMicrotask(() => {
            if (idx >= entries.length) {
              req.result = null;
              req.onsuccess?.({ target: req });
              return;
            }
            const [key, value] = entries[idx++];
            req.result = {
              key,
              value,
              update(nextVal) { map.set(key, nextVal); },
              delete() { map.delete(key); },
              continue() { step(); }
            };
            req.onsuccess?.({ target: req });
          });
        }
        step();
        return req;
      }
    };
  }

  const db = {
    objectStoreNames: { contains: () => true },
    onclose: null,
    onversionchange: null,
    close() { this.onclose?.(); },
    transaction(names) {
      const list = Array.isArray(names) ? names : [names];
      const tx = {
        error: null,
        oncomplete: null,
        onabort: null,
        abort() { this.onabort?.(); },
        objectStore(name) {
          if (!list.includes(name)) throw new Error(`store ${name} not in tx`);
          return makeStore(name, name === 'outbox' ? 'id' : undefined);
        }
      };
      setTimeout(() => tx.oncomplete?.(), 5);
      return tx;
    }
  };

  globalThis.IDBKeyRange = { bound: (lower, upper) => ({ lower, upper }) };
  globalThis.indexedDB = {
    open() {
      const req = { result: db, onupgradeneeded: null, onsuccess: null, onerror: null };
      queueMicrotask(() => req.onsuccess?.({ target: req }));
      return req;
    }
  };
  t.after(() => {
    db.close();
    globalThis.indexedDB = prevIDB;
    globalThis.IDBKeyRange = prevRange;
  });
  return stores;
}

test('voice memo / editing drops survive single-source and dual-source merges into a new channel ID', async (t) => {
  mockStorage(t);
  const stores = mockIndexedDB(t);
  const lib = 'lib-memo-merge';
  const chC = { ...chA, id: 'ch-c', slug: 'gamma', name: 'Gamma' };
  const idx = channelIndex([chC], [chA, chB], {
    by_id: { 'ch-a': 'ch-c', 'ch-b': 'ch-c' },
    by_slug: { alpha: 'ch-c', beta: 'ch-c' }
  });

  // Case 1: Single-source editing Voice Memo in #alpha merged into brand-new #gamma BEFORE remapCachedChannels.
  const draftFor1 = createDrafts();
  const dA1 = draftFor1(lib, 'channel:ch-a');
  const memoA1 = new File(['audio-a1'], 'memo-a1.webm', { type: 'audio/webm' });
  dA1.set({ body: 'Alpha memo note', files: [], split: false });
  await dA1.keepMemo(memoA1, chA);
  assert.equal(stores.outbox.size, 1);

  draftFor1.mergeChannels(lib, idx);
  await draftFor1(lib, 'channel:ch-c').flush();
  await remapCachedChannels(lib, idx, ['alpha', 'beta', 'gamma']);

  const afterSingle = await listOfflineDrops(lib);
  assert.equal(afterSingle.length, 1);
  assert.equal(afterSingle[0].channelId, 'ch-c');
  assert.equal(afterSingle[0].channelSlug, 'gamma');
  assert.equal(afterSingle[0].draftKey, 'channel:ch-c');
  assert.equal(afterSingle[0].body, 'Alpha memo note');
  assert.deepEqual(afterSingle[0].files.map((f) => f.name), ['memo-a1.webm']);

  // Clear outbox for Case 2.
  stores.outbox.clear();

  // Case 2: Dual-source editing Voice Memos in BOTH #alpha AND #beta merged into brand-new #gamma.
  const draftFor2 = createDrafts();
  const dA2 = draftFor2(lib, 'channel:ch-a');
  const dB2 = draftFor2(lib, 'channel:ch-b');
  const memoA2 = new File(['audio-a2'], 'memo-a2.webm', { type: 'audio/webm' });
  const memoB2 = new File(['audio-b2'], 'memo-b2.webm', { type: 'audio/webm' });
  dA2.set({ body: 'Note A', files: [], split: false });
  dB2.set({ body: 'Note B', files: [], split: false });
  await dA2.keepMemo(memoA2, chA);
  await dB2.keepMemo(memoB2, chB);
  assert.equal(stores.outbox.size, 2);

  draftFor2.mergeChannels(lib, idx);
  await draftFor2(lib, 'channel:ch-c').flush();
  await remapCachedChannels(lib, idx, ['alpha', 'beta', 'gamma']);

  const afterDual = await listOfflineDrops(lib);
  assert.equal(afterDual.length, 1);
  assert.equal(afterDual[0].channelId, 'ch-c');
  assert.equal(afterDual[0].channelSlug, 'gamma');
  assert.equal(afterDual[0].draftKey, 'channel:ch-c');
  assert.equal(afterDual[0].body, 'Note A\n\nNote B');
  assert.deepEqual(afterDual[0].files.map((f) => f.name), ['memo-a2.webm', 'memo-b2.webm']);

  // Case 3: Externally discarded editing drop must NOT be resurrected by a merge edit write.
  const discardedId = afterDual[0].id;
  stores.outbox.delete(discardedId);
  const res = await stageOfflineDrops(
    [{ ...afterDual[0], channelId: 'ch-d', channelSlug: 'delta' }],
    'edit',
    [],
    ['ch-c']
  );
  assert.deepEqual(res, []);
  assert.equal(stores.outbox.has(discardedId), false);
});
