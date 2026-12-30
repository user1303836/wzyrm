// @ts-expect-error Node built-in test runner has no @types/node in browser tsconfig.
import assert from 'node:assert/strict';
// @ts-expect-error Node built-in test runner has no @types/node in browser tsconfig.
import { test } from 'node:test';
import {
  addExcludedAuthor,
  addExcludedDomain,
  applyImportWSEvent,
  buildActiveFilterPills,
  collectRolledBackItemIds,
  computeBatchProgressPercent,
  computeMirrorDestinationPreview,
  computeTriState,
  computeVirtualWindow,
  countActiveFilters,
  dateFilterToImportTimestamps,
  defaultImportFilters,
  defaultImportMapping,
  defaultSelectionSpec,
  ensureCustomMappingOverrides,
  extractImportBatchFromWSPayload,
  formatAuthSessionError,
  formatCountdownSeconds,
  formatImportError,
  formatPreservedChannelsNote,
  formatRollbackSummary,
  getImportMeta,
  groupGuildChannels,
  importPreviewMediaUrl,
  isDraftImportStatus,
  isExcludedByRule,
  isLocalHubConnection,
  isMessageContentIntentError,
  isMessageIncluded,
  mergeActiveImportBatch,
  normalizeDomainInput,
  normalizePreviewMessage,
  registerLocalArchive,
  removeExcludedAuthor,
  removeExcludedDomain,
  removeFilterPill,
  resolvePreviewAttachmentDisplay,
  setRangeSelection,
  slugifyDiscordName,
  summarizeSelection,
  switchSelectionMode,
  toggleMessageSelection,
  toggleTriStateGroup,
  type ImportBatch,
  type PreviewMessage
} from './discordImport.ts';
import { HttpError, setAuthToken, setHubBaseUrl, setLibraryRelocatedHandler } from './api.ts';
import { continuesCapture } from './feed.ts';

function msg(id: string, overrides: Partial<PreviewMessage> = {}): PreviewMessage {
  return {
    id,
    channel_id: '123456789012345678',
    author_id: '987654321098765432',
    author_name: 'Alice',
    author_username: 'alice',
    timestamp: '2026-11-28T14:22:00.000Z',
    content: `Message ${id}`,
    domains: [],
    ...overrides
  };
}

test('SelectionSpec exclude mode, bulk rules, range toggle, and mode switching preserve string snowflakes', () => {
  const m1 = msg('1311223344556677881', { author_id: '100000000000000001', author_name: 'Alice', domains: ['shadertoy.com'] });
  const m2 = msg('1311223344556677882', { author_id: '100000000000000002', author_name: 'MEE6', domains: ['tenor.com'] });
  const m3 = msg('1311223344556677883', { author_id: '100000000000000003', author_name: 'Bob', domains: ['sub.tenor.com'] });
  const list = [m1, m2, m3];

  let sel = defaultSelectionSpec();
  assert.equal(sel.mode, 'exclude');
  assert.equal(isMessageIncluded(m1, sel), true);

  sel = toggleMessageSelection(sel, m1);
  assert.equal(isMessageIncluded(m1, sel), false);
  assert.deepEqual(sel.ids, ['1311223344556677881']);

  sel = addExcludedAuthor(sel, '100000000000000002');
  assert.deepEqual(isExcludedByRule(m2, sel), { kind: 'author', value: 'MEE6' });
  assert.equal(isMessageIncluded(m2, sel), false);

  sel = addExcludedDomain(sel, 'https://www.Tenor.com/view/abc');
  assert.deepEqual(sel.excluded_domains, ['tenor.com']);
  assert.deepEqual(isExcludedByRule(m3, sel), { kind: 'domain', value: 'tenor.com' });
  assert.equal(isMessageIncluded(m3, sel), false);

  sel = removeExcludedAuthor(sel, '100000000000000002');
  sel = removeExcludedDomain(sel, 'tenor.com');
  assert.equal(isMessageIncluded(m2, sel), true);
  assert.equal(isMessageIncluded(m3, sel), true);

  sel = setRangeSelection(sel, list, 0, 2, false);
  assert.deepEqual(sel.ids.sort(), list.map((x) => x.id).sort());
  sel = setRangeSelection(sel, list, 1, 2, true);
  assert.deepEqual(sel.ids, ['1311223344556677881']);

  const picked = switchSelectionMode(sel, 'include', list);
  assert.equal(picked.mode, 'include');
  assert.deepEqual(picked.ids, ['1311223344556677882', '1311223344556677883']);
  assert.equal(isMessageIncluded(m1, picked), false);
  assert.equal(isMessageIncluded(m2, picked), true);

  const backToExclude = switchSelectionMode(picked, 'exclude', list);
  assert.deepEqual(backToExclude, defaultSelectionSpec());
});

test('summarizeSelection formats exact archive counts, approximate Search counts, and partial History scan counts', () => {
  const loaded = [msg('1'), msg('2'), msg('3')];
  let sel = defaultSelectionSpec();
  sel = toggleMessageSelection(sel, loaded[0]);

  const archiveSum = summarizeSelection(sel, loaded, {
    totalResults: 1248,
    totalIsApproximate: false,
    queryEngine: 'archive'
  });
  assert.equal(archiveSum.matchSummary, '1,248 matches · 3 loaded');
  assert.equal(archiveSum.buttonLabel, 'Import 1,247 items');
  assert.equal(archiveSum.excludedCount, 1);

  const searchSum = summarizeSelection(sel, loaded, {
    totalResults: 1248,
    totalIsApproximate: true,
    queryEngine: 'search'
  });
  assert.equal(searchSum.matchSummary, '~1,248 matches · 3 loaded');
  assert.equal(searchSum.buttonLabel, 'Import ~1,247 items');

  const historySum = summarizeSelection(defaultSelectionSpec(), loaded, {
    totalResults: null,
    scannedCount: 500,
    matchedCount: 50,
    partialScan: true,
    queryEngine: 'history'
  });
  assert.equal(historySum.matchSummary, '50 matches · scanned 500 msgs');
  assert.equal(historySum.buttonLabel, 'Import matching (50+ found)');

  const pickSum = summarizeSelection({ mode: 'include', ids: ['1'], excluded_author_ids: [], excluded_domains: [] }, loaded, {
    totalResults: 1248,
    totalIsApproximate: true
  });
  assert.equal(pickSum.buttonLabel, 'Import 1 item');
  assert.equal(pickSum.canImport, true);

  // Exact zero matches omits unnecessary ~ prefix
  const zeroSum = summarizeSelection(defaultSelectionSpec(), [], {
    totalResults: 0,
    totalIsApproximate: true,
    queryEngine: 'search'
  });
  assert.equal(zeroSum.buttonLabel, 'Import 0 items');
  assert.equal(zeroSum.matchSummary, '0 matches · 0 loaded');
  assert.equal(zeroSum.canImport, false);
});

test('filter pills, removal, domain normalization, and inclusive date filter timestamps work cleanly', () => {
  assert.equal(normalizeDomainInput('https://WWW.Shadertoy.com/view/123'), 'shadertoy.com');
  const ts = dateFilterToImportTimestamps({ mode: 'range', from: '2026-11-01', to: '2026-11-15' });
  if (!ts.after_ts || !ts.before_ts) throw new Error('expected after_ts and before_ts');
  assert.ok(Date.parse(ts.after_ts) < Date.parse(ts.before_ts));

  const authors = new Map([['42', { id: '42', username: 'alice', global_name: 'Alice' }]]);
  const filters = {
    ...defaultImportFilters(),
    after_ts: ts.after_ts,
    before_ts: ts.before_ts,
    has: ['link', 'image'] as ('link' | 'image')[],
    pinned: true,
    author_ids: ['42'],
    exclude_bots: true,
    keyword: 'caustics',
    domains: ['shadertoy.com']
  };
  assert.equal(countActiveFilters(filters), 8);
  const pills = buildActiveFilterPills(filters, 'Nov 1 – Nov 15', authors);
  assert.equal(pills.length, 8);
  assert.equal(pills.find((p) => p.kind === 'author')?.label, 'From Alice');
  assert.equal(pills.find((p) => p.kind === 'pinned')?.label, 'Pinned');

  const afterRemove = removeFilterPill(filters, pills.find((p) => p.kind === 'domain')!);
  assert.deepEqual(afterRemove.domains, []);
  const afterDateRemove = removeFilterPill(afterRemove, pills.find((p) => p.kind === 'date')!);
  assert.equal(afterDateRemove.after_ts, null);
  assert.equal(afterDateRemove.before_ts, null);

  // Plain YYYY-MM-DD dates parse as local noon (no off-by-one UTC shift) and collapse identical start/end dates
  const sameDayPills = buildActiveFilterPills({
    ...defaultImportFilters(),
    after_ts: '2026-04-10',
    before_ts: '2026-04-10'
  });
  const sameDayLabel = sameDayPills.find((p) => p.kind === 'date')?.label ?? '';
  assert.ok(sameDayLabel.includes('10') && !sameDayLabel.includes('–'), `expected collapsed Apr 10 label, got ${sameDayLabel}`);

  const normalized = normalizePreviewMessage({
    id: '1311223344556677889',
    channel_id: '555',
    author: { id: '77', username: 'alice', global_name: 'Alice', bot: false },
    content: 'Hello',
    timestamp: '2026-11-28T14:22:00Z',
    attachments: [{ ref: 'a1', filename: 'pic.png', size: 2048, content_type: 'image/png', media_status: 'cdn_expired' }],
    stickers: [{ id: 'st1', name: 'wave_cat', format_type: 1 }]
  });
  assert.equal(normalized.author_id, '77');
  assert.equal(normalized.author_name, 'Alice');
  assert.equal(normalized.attachments?.[0].size_bytes, 2048);
  assert.equal(normalized.attachments?.[0].expired, true);
  assert.deepEqual(normalized.stickers, [{ id: 'st1', name: 'wave_cat', format_type: 1 }]);

  // Backend sends expired=false + media_status=cdn_expired when live session/refresh bot can auto-refresh.
  const refreshableNormalized = normalizePreviewMessage({
    id: '1311223344556677890',
    channel_id: '555',
    author: { id: '77', username: 'alice' },
    content: '',
    timestamp: '2026-11-28T14:22:00Z',
    attachments: [
      {
        ref: 'm1:a1',
        filename: 'refreshable.png',
        size_bytes: 8200,
        content_type: 'image/png',
        kind: 'image',
        media_status: 'cdn_expired',
        expired: false
      }
    ]
  });
  const refreshAtt = refreshableNormalized.attachments?.[0];
  if (!refreshAtt) throw new Error('expected attachment');
  assert.equal(refreshAtt.expired, false);
  assert.deepEqual(resolvePreviewAttachmentDisplay(refreshAtt, true, false), {
    isImage: true,
    showImage: true,
    showExpired: false,
    showUnavailable: false
  });
  assert.deepEqual(resolvePreviewAttachmentDisplay(refreshAtt, true, true), {
    isImage: true,
    showImage: false,
    showExpired: true,
    showUnavailable: false
  });
  assert.deepEqual(resolvePreviewAttachmentDisplay(refreshAtt, false, false), {
    isImage: true,
    showImage: false,
    showExpired: true,
    showUnavailable: false
  });

  assert.equal(isDraftImportStatus('draft'), true);
  assert.equal(isDraftImportStatus('staging'), true);
  assert.equal(isDraftImportStatus('running'), false);

  const grouped = groupGuildChannels(
    'g1',
    [
      { id: 'ch1', name: 'general', type: 0, category_id: 'cat1' },
      { id: 'th_child', name: 'child-thread', type: 11, parent_id: 'ch1' },
      { id: 'th_orphan', name: 'standalone-thread', type: 11, parent_id: 'missing_parent' }
    ],
    [{ id: 'cat1', name: 'Main', position: 0 }]
  );
  assert.equal(grouped.topChannels.length, 2);
  assert.equal(grouped.orphanThreadIds.has('th_orphan'), true);
  assert.equal(grouped.orphanThreadIds.has('th_child'), false);
  assert.deepEqual(grouped.threadsByParent.get('ch1')?.map((t) => t.id), ['th_child']);
  assert.equal(grouped.groups.some((g) => g.channels.some((c) => c.id === 'th_orphan')), true);

  const customMap = ensureCustomMappingOverrides(
    { ...defaultImportMapping(), mode: 'custom', channel_overrides: { ch1: 'existing_id' } },
    [
      { id: 'ch1', name: 'general' },
      { id: 'ch2', name: 'Shader Inspo' }
    ]
  );
  assert.equal(customMap.channel_overrides?.ch1, 'existing_id');
  assert.deepEqual(customMap.channel_overrides?.ch2, {
    source_channel_id: 'ch2',
    source_name: 'Shader Inspo',
    target_channel_id: null,
    target_channel_slug: 'shader-inspo',
    target_channel_name: 'Shader Inspo',
    create_new: true
  });
});

test('tri-state tree math, slugify/collision badges, and fixed 60px virtualizer window', () => {
  const children = ['c1', 'c2', 'c3'];
  let selected = new Set<string>();
  assert.equal(computeTriState(children, selected), 'unchecked');
  selected = toggleTriStateGroup(children, selected);
  assert.equal(computeTriState(children, selected), 'checked');
  selected.delete('c2');
  assert.equal(computeTriState(children, selected), 'mixed');
  selected = toggleTriStateGroup(children, selected);
  assert.equal(computeTriState(children, selected), 'checked');
  selected = toggleTriStateGroup(children, selected);
  assert.equal(computeTriState(children, selected), 'unchecked');

  assert.equal(slugifyDiscordName('  Shader Inspo #2! '), 'shader-inspo-2');
  assert.equal(slugifyDiscordName('音楽'), 'imported');
  assert.equal(slugifyDiscordName('---'), 'imported');
  const preview = computeMirrorDestinationPreview(
    [
      { id: '1', name: 'inspo', categoryName: 'Art' },
      { id: '2', name: 'inspo', categoryName: 'Music' },
      { id: '3', name: '音楽', categoryName: 'Music' },
      { id: '4', name: '写真', categoryName: 'Music' },
      { id: '5', name: 'audio-refs', categoryName: 'Music' }
    ],
    [
      { id: 'ch1', slug: 'inspo', name: 'inspo', icon: 'hash', position: 0, kind: 'stream', default_view: 'stream', item_count: 10, created_at: '' },
      { id: 'ch_imp', slug: 'imported', name: 'imported', icon: 'hash', position: 1, kind: 'stream', default_view: 'stream', item_count: 2, created_at: '' }
    ],
    [{ id: 'cat1', name: 'Art', position: 0, collapsed: false, created_at: '' }]
  );
  assert.equal(preview[0].slug, 'inspo');
  assert.equal(preview[0].existingChannel?.id, 'ch1');
  assert.equal(preview[0].existingCategory?.id, 'cat1');
  // Duplicate #inspo in a second category gets #inspo-2 (new), never merges into #inspo
  assert.equal(preview[1].slug, 'inspo-2');
  assert.equal(preview[1].existingChannel, null);
  // Non-ASCII fallback slugs never collide with existing #imported or with each other
  assert.equal(preview[2].slug, 'imported-2');
  assert.equal(preview[2].existingChannel, null);
  assert.equal(preview[3].slug, 'imported-3');
  assert.equal(preview[3].existingChannel, null);
  assert.equal(preview[4].slug, 'audio-refs');
  assert.equal(preview[4].existingChannel, null);
  assert.equal(preview[4].existingCategory, null);

  const win = computeVirtualWindow(600, 300, 1000, 60, 4);
  assert.equal(win.startIndex, 6);
  assert.equal(win.endIndex, 19);
  assert.equal(win.offsetTop, 360);
  assert.equal(win.totalHeight, 60000);
});

test('422 message_content_intent_disabled detection, WS payload extraction, countdown, and preview media proxy URL', () => {
  const intentErr = new HttpError(422, 'message_content_intent_disabled', {
    error: 'message_content_intent_disabled',
    message: 'Enable Message Content Intent',
    application_id: '1234567890',
    developer_portal_url: 'https://discord.com/developers/applications/1234567890/bot',
    invite_url: 'https://discord.com/oauth2/authorize?client_id=1234567890'
  });
  const parsed = isMessageContentIntentError(intentErr);
  if (!parsed) throw new Error('expected intent error');
  assert.equal(parsed.developer_portal_url, 'https://discord.com/developers/applications/1234567890/bot');
  assert.equal(isMessageContentIntentError(new HttpError(401, 'unauthorized')), null);

  const batch: ImportBatch = {
    id: 'imp_1',
    provider: 'discord',
    mode: 'api_bot',
    label: 'Studio Server',
    status: 'running',
    stats: { total_estimated: 200, imported_items: 50, imported_attachments: 12, imported_bytes: 1024 },
    created_at: '2026-12-25T00:00:00Z',
    updated_at: '2026-12-25T00:01:00Z'
  };
  assert.equal(extractImportBatchFromWSPayload({ batch })?.id, 'imp_1');
  assert.equal(extractImportBatchFromWSPayload(batch)?.id, 'imp_1');
  assert.equal(computeBatchProgressPercent(batch), 25);
  assert.equal(computeBatchProgressPercent({ ...batch, status: 'partial' }), 100);
  assert.equal(computeBatchProgressPercent({ ...batch, status: 'completed' }), 100);

  assert.equal(formatPreservedChannelsNote(null), '');
  assert.equal(formatRollbackSummary({ label: 'Studio Lab', rollback: null }), 'Undid import “Studio Lab”');
  assert.equal(
    formatRollbackSummary({
      label: 'Studio Lab',
      rollback: { preserved_channels: [{ id: 'ch_a', slug: 'audio-sketches', name: 'audio-sketches' }] }
    }),
    'Undid import “Studio Lab” · kept #audio-sketches (has newer posts)'
  );
  assert.equal(
    formatRollbackSummary({
      label: 'Studio Lab',
      rollback: {
        preserved_channels: [
          { id: 'ch_a', slug: 'audio-sketches', name: 'audio-sketches' },
          { id: 'ch_b', slug: 'inspo', name: 'inspo' }
        ]
      }
    }),
    'Undid import “Studio Lab” · kept #audio-sketches, #inspo (have newer posts)'
  );

  const now = Date.parse('2026-12-25T00:00:00Z');
  assert.equal(formatCountdownSeconds('2026-12-25T00:00:45Z', now), '45s');
  assert.equal(formatCountdownSeconds('2026-12-25T00:02:10Z', now), '2m 10s');

  const mediaUrl = importPreviewMediaUrl('imp_1', 'att/123');
  assert.ok(mediaUrl.includes('/api/v1/imports/batches/imp_1/media/att%2F123'));
  assert.ok(!mediaUrl.includes('cdn.discordapp.com'));

  const seen: string[] = [];
  let refreshes = 0;
  assert.equal(
    applyImportWSEvent({ type: 'item.created' }, { onBatch: () => seen.push('b'), onRefresh: () => refreshes++, onToast: (m) => seen.push(m) }),
    false
  );
  assert.equal(
    applyImportWSEvent(
      { type: 'import.batch_committed', payload: { batch: { ...batch, status: 'completed' } } },
      { onBatch: (b) => seen.push(b.status), onRefresh: () => refreshes++, onToast: (m) => seen.push(m) }
    ),
    true
  );
  assert.equal(refreshes, 1);
  assert.deepEqual(seen, ['completed', 'Imported 50 items from Discord']);

  seen.length = 0;
  let rolledBackBatchId = '';
  assert.equal(
    applyImportWSEvent(
      {
        type: 'import.rolled_back',
        payload: {
          batch: {
            ...batch,
            status: 'rolled_back',
            rollback: { preserved_channels: [{ id: 'ch_a', slug: 'audio-sketches', name: 'audio-sketches' }] }
          }
        }
      },
      {
        onBatch: (b) => seen.push(b.status),
        onRolledBack: (b) => { rolledBackBatchId = b.id; },
        onRefresh: () => refreshes++,
        onToast: (m) => seen.push(m)
      }
    ),
    true
  );
  assert.equal(rolledBackBatchId, 'imp_1');
  assert.equal(refreshes, 2);
  assert.deepEqual(seen, ['rolled_back', 'Undid import “Studio Server” · kept #audio-sketches (has newer posts)']);

  // mergeActiveImportBatch never lets drafts or unrelated past batches clobber a running background import
  const runningBatch: ImportBatch = { ...batch, id: 'imp_live', status: 'running' };
  const draftBatch: ImportBatch = { ...batch, id: 'imp_draft', status: 'staging' };
  const pastRolledBack: ImportBatch = { ...batch, id: 'imp_old', status: 'rolled_back' };
  assert.equal(mergeActiveImportBatch(runningBatch, draftBatch)?.id, 'imp_live');
  assert.equal(mergeActiveImportBatch(runningBatch, pastRolledBack)?.id, 'imp_live');
  assert.equal(mergeActiveImportBatch(null, draftBatch), null);
  assert.equal(mergeActiveImportBatch(runningBatch, { ...runningBatch, status: 'paused' })?.status, 'paused');

  // Reference identity stability: populated rollback must NOT allocate a fresh clone (prevents $effect ping-pong)
  const rolledWithSummary: ImportBatch = {
    ...batch,
    id: 'imp_rb',
    status: 'rolled_back',
    rollback: { preserved_channels: [{ id: 'ch_a', slug: 'audio-sketches', name: 'audio-sketches' }] }
  };
  assert.equal(mergeActiveImportBatch(rolledWithSummary, rolledWithSummary), rolledWithSummary);
  assert.equal(mergeActiveImportBatch(null, rolledWithSummary), rolledWithSummary);
  const pollWithoutSummary: ImportBatch = { ...batch, id: 'imp_rb', status: 'rolled_back' };
  assert.deepEqual(
    mergeActiveImportBatch(rolledWithSummary, pollWithoutSummary)?.rollback,
    rolledWithSummary.rollback
  );

  // Fast-import WS vs POST /start race: stale running 0% must NEVER regress an already-completed batch
  const completedBatch: ImportBatch = {
    ...batch,
    id: 'imp_fast',
    status: 'completed',
    stats: { total_estimated: 21, imported_items: 21, imported_attachments: 3, imported_bytes: 4096 }
  };
  const staleStarted: ImportBatch = {
    ...batch,
    id: 'imp_fast',
    status: 'running',
    stats: { total_estimated: 21, imported_items: 0, imported_attachments: 0, imported_bytes: 0 }
  };
  assert.equal(mergeActiveImportBatch(completedBatch, staleStarted), completedBatch);
  // Retrying a failed batch (failed -> running) is still allowed
  const failedBatch: ImportBatch = { ...batch, id: 'imp_retry', status: 'failed' };
  const retriedRunning: ImportBatch = { ...batch, id: 'imp_retry', status: 'running' };
  assert.equal(mergeActiveImportBatch(failedBatch, retriedRunning)?.status, 'running');

  // collectRolledBackItemIds finds batch items by metadata.import.batch_id, removed channels, and removed threads
  const rbIds = collectRolledBackItemIds(
    {
      id: 'imp_1',
      rollback: { removed_channel_ids: ['ch_del'], removed_thread_ids: ['th_del'] }
    },
    [
      { id: 'it_meta', channel_id: 'ch_keep', metadata: { import: { batch_id: 'imp_1' } } },
      { id: 'it_ch', channel_id: 'ch_del' },
      { id: 'it_th', channel_id: 'ch_keep', thread_id: 'th_del' },
      { id: 'it_safe', channel_id: 'ch_keep', metadata: { import: { batch_id: 'imp_other' } } }
    ]
  );
  assert.deepEqual(rbIds.sort(), ['it_ch', 'it_meta', 'it_th']);

  // formatImportError translates browser network errors into calm human-readable guidance
  assert.equal(
    formatImportError(new TypeError('Failed to fetch'), 'Fallback'),
    'Unable to reach the wzyrm hub — check your connection and try again.'
  );
  assert.equal(formatImportError(new HttpError(409, 'Batch already running'), 'Fallback'), 'Batch already running');
  assert.ok(formatAuthSessionError(new HttpError(401, 'authentication failed'), 'api_bot', 'Fallback').includes('Bot Token'));
  assert.ok(formatAuthSessionError(new HttpError(401, 'authentication failed'), 'api_user', 'Fallback').includes('account token'));

  // normalizePreviewMessage preserves rich embed fields/footer and poll
  const richMsg = normalizePreviewMessage({
    id: '999',
    channel_id: '555',
    author_id: '1',
    author_name: 'Linear',
    timestamp: '2026-12-25T00:00:00Z',
    content: '',
    embeds: [{ title: 'ENG-402', fields: [{ name: 'Status', value: 'In Progress' }], footer: 'Linear' }],
    poll: { question: 'Lunch?', answers: [{ id: 1, text: 'Ramen', count: 7 }] }
  });
  assert.equal(richMsg.embeds?.[0]?.fields?.[0]?.name, 'Status');
  assert.equal(richMsg.embeds?.[0]?.footer, 'Linear');
  assert.equal(richMsg.poll?.question, 'Lunch?');
  assert.equal(richMsg.poll?.answers?.[0]?.count, 7);
});

test('late Discord snapshots cannot undo a pause, retry, or rollback within the same millisecond', () => {
  const earlier: ImportBatch = {
    id: 'archive', provider: 'discord', mode: 'archive_json', label: 'Studio', status: 'running',
    stats: { imported_items: 3, imported_attachments: 0, imported_bytes: 0 },
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:01:00.000000001Z'
  };
  const paused: ImportBatch = { ...earlier, status: 'paused', updated_at: '2026-12-01T00:01:00.000000002Z' };
  const retry: ImportBatch = { ...earlier, updated_at: '2026-12-01T00:01:00.000000003Z' };
  const undone: ImportBatch = { ...earlier, status: 'rolled_back', updated_at: '2026-12-01T00:01:00.000000004Z' };
  assert.equal(mergeActiveImportBatch(paused, earlier), paused);
  assert.equal(mergeActiveImportBatch(paused, retry), retry);
  assert.equal(mergeActiveImportBatch(retry, paused), retry);
  assert.equal(mergeActiveImportBatch(undone, { ...retry, status: 'completed' }), undone);
});

test('Discord Undo keeps preserved channels when a cleanup poll shares the committed timestamp', () => {
  const cleaning: ImportBatch = {
    id: 'archive', provider: 'discord', mode: 'archive_json', label: 'Studio', status: 'rolling_back',
    stats: { imported_items: 3, imported_attachments: 0, imported_bytes: 0 },
    created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:01:00Z'
  };
  const undone: ImportBatch = {
    ...cleaning, status: 'rolled_back',
    rollback: { preserved_channels: [{ id: 'ch_a', slug: 'studio', name: 'Studio' }] }
  };
  assert.equal(mergeActiveImportBatch(cleaning, undone), undone);
  const afterPoll = mergeActiveImportBatch(undone, cleaning);
  assert.equal(afterPoll?.status, 'rolled_back');
  assert.equal(mergeActiveImportBatch(afterPoll, { ...undone, rollback: null })?.rollback, undone.rollback);
});

test('getImportMeta and continuesCapture group consecutive imported messages by same author within 5 min', () => {
  const base = {
    id: '1',
    seq: 1,
    channel_id: 'ch1',
    author_kind: 'user' as const,
    author_name: 'Alice',
    actor_id: 'import:discord',
    source_device: '',
    body: 'First',
    pinned: false,
    metadata: { import: { provider: 'discord', author_id: '101', channel_name: 'inspo' } },
    created_at: '2026-12-14T14:00:00.000Z',
    updated_at: '2026-12-14T14:00:00.000Z'
  };
  assert.equal(getImportMeta(base)?.channel_name, 'inspo');

  const second = { ...base, id: '2', created_at: '2026-12-14T14:04:00.000Z' };
  assert.equal(continuesCapture(base, second), true);

  const diffAuthor = { ...second, author_name: 'Bob', metadata: { import: { provider: 'discord', author_id: '202' } } };
  assert.equal(continuesCapture(base, diffAuthor), false);

  const replyItem = {
    ...second,
    metadata: { import: { provider: 'discord', author_id: '101', reply_to: { author_name: 'Bob', excerpt: 'Hi' } } }
  };
  assert.equal(continuesCapture(base, replyItem), false);

  const nonImportedEmptyDevice = { ...base, metadata: undefined };
  assert.equal(continuesCapture(nonImportedEmptyDevice, { ...second, metadata: undefined }), false);
});

test('isLocalHubConnection requires loopback without Bearer token and 409 library_relocated notifies handler', async () => {
  const store = new Map<string, string>();
  const origLS = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => { store.set(k, String(v)); },
      removeItem: (k: string) => { store.delete(k); },
      clear: () => store.clear()
    }
  });
  let relocatedTo = '';
  let relocatedLib = '';
  setLibraryRelocatedHandler((url, libId) => {
    relocatedTo = url;
    relocatedLib = libId ?? '';
  });
  const origFetch = globalThis.fetch;
  globalThis.fetch = (async () =>
    new Response(
      JSON.stringify({
        error: 'library_relocated',
        relocated_to: 'https://new-hub.tailnet.ts.net',
        library_id: 'lib_99'
      }),
      { status: 409, headers: { 'Content-Type': 'application/json' } }
    )) as typeof fetch;
  try {
    setHubBaseUrl('http://127.0.0.1:7433');
    setAuthToken(null);
    assert.equal(isLocalHubConnection(), true);
    setAuthToken('wzyrm_admin_token');
    assert.equal(isLocalHubConnection(), false);
    setAuthToken(null);
    setHubBaseUrl('https://my-hub.tailnet.ts.net');
    assert.equal(isLocalHubConnection(), false);

    await assert.rejects(
      () => registerLocalArchive('/tmp/test.json'),
      (err: unknown) => {
        if (!(err instanceof HttpError)) throw new Error('expected HttpError');
        assert.equal(err.status, 409);
        assert.ok(err.message.includes('moved to a new hub'));
        return true;
      }
    );
    assert.equal(relocatedTo, 'https://new-hub.tailnet.ts.net');
    assert.equal(relocatedLib, 'lib_99');
  } finally {
    globalThis.fetch = origFetch;
    setLibraryRelocatedHandler(null);
    setHubBaseUrl('');
    setAuthToken(null);
    if (origLS) Object.defineProperty(globalThis, 'localStorage', origLS);
  }
});
