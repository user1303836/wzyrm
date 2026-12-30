import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  activatePickerOption,
  backgroundOutboxDrops,
  channelOptionId,
  describeQuickCaptureOutbox,
  failedSyncStatusText,
  filterQuickCaptureChannels,
  formatSyncedConfirmation,
  openQuickCapturePicker,
  reconcilePickerChannels,
  reconcileTrackedSync,
  resolvePickerCommit,
  shouldToggleQuickCapturePicker,
  stepPickerActive,
  trackQueuedSync,
  updatePickerQuery
} from '../src/lib/quickCapture.ts';
import { unavailableDestination } from '../src/lib/capture.ts';

function ch(id, name, slug = name.toLowerCase().replace(/\s+/g, '-')) {
  return {
    id,
    slug,
    name,
    icon: '',
    position: 0,
    kind: 'stream',
    default_view: 'stream',
    item_count: 0,
    created_at: '2026-01-01T00:00:00Z'
  };
}

test('Quick Capture destinations match canonically equivalent names in either direction', () => {
  const channel = ch('studio', '音がく', 'studio');
  const decomposed = channel.name.normalize('NFD');
  assert.deepEqual(filterQuickCaptureChannels([channel], decomposed), [channel]);
  assert.deepEqual(filterQuickCaptureChannels([{ ...channel, name: decomposed }], channel.name).map(c => c.id), [channel.id]);
});

function keyEvent(props = {}) {
  return {
    key: 'j',
    code: 'KeyJ',
    ctrlKey: false,
    metaKey: false,
    altKey: false,
    shiftKey: false,
    repeat: false,
    defaultPrevented: false,
    isComposing: false,
    keyCode: 74,
    target: { tagName: 'TEXTAREA' },
    composedPath: () => [{ tagName: 'TEXTAREA' }],
    ...props
  };
}

test('shouldToggleQuickCapturePicker toggles once on initial press and consumes auto-repeats (#44)', () => {
  // Match platform Mod key (Meta on macOS, Ctrl elsewhere).
  const isMac = /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent || '');
  const mod = isMac ? { metaKey: true } : { ctrlKey: true };

  assert.equal(shouldToggleQuickCapturePicker(keyEvent({ ...mod, key: 'j', repeat: false }), 'Mod+J'), 'toggle');
  for (let i = 1; i <= 6; i++) {
    assert.equal(shouldToggleQuickCapturePicker(keyEvent({ ...mod, key: 'j', repeat: true }), 'Mod+J'), 'consume');
  }
  assert.equal(shouldToggleQuickCapturePicker(keyEvent({ ...mod, key: 'k', repeat: false }), 'Mod+J'), 'ignore');
  assert.equal(shouldToggleQuickCapturePicker(keyEvent({ key: 'j', repeat: false }), 'Mod+J'), 'ignore');
  assert.equal(
    shouldToggleQuickCapturePicker(keyEvent({ ...mod, shiftKey: true, key: 'L', repeat: false }), 'Mod+Shift+L'),
    'toggle'
  );
  assert.equal(
    shouldToggleQuickCapturePicker(keyEvent({ ...mod, shiftKey: true, key: 'L', repeat: true }), 'Mod+Shift+L'),
    'consume'
  );
});

test('picker tracks active highlight by stable channel ID across live deletions, renames, and insertions (#45)', () => {
  const general = ch('ch-gen', 'general');
  const surveyA = ch('ch-a', 'Survey A');
  const surveyB = ch('ch-b', 'Survey B');
  const surveyC = ch('ch-c', 'Survey C');
  const initial = [general, surveyA, surveyB, surveyC];

  let state = openQuickCapturePicker(initial, general.id);
  assert.equal(state.activeId, general.id);

  // Filter "survey" -> [Survey A, Survey B, Survey C], highlight starts on Survey A.
  let filtered;
  ({ filtered, state } = updatePickerQuery(initial, 'survey'));
  assert.deepEqual(filtered.map((c) => c.id), [surveyA.id, surveyB.id, surveyC.id]);
  assert.equal(state.activeId, surveyA.id);

  // Press Down once -> highlight moves to Survey B.
  state = stepPickerActive(filtered, state, 1);
  assert.equal(state.activeId, surveyB.id);
  assert.equal(resolvePickerCommit(filtered, state.activeId)?.id, surveyB.id);

  // Another window deletes Survey A -> list becomes [Survey B, Survey C].
  // Highlight MUST stay locked on Survey B (index 0), NOT shift to Survey C (index 1).
  const afterDeleteA = [general, surveyB, surveyC];
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: initial,
    nextChannels: afterDeleteA,
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.deepEqual(filtered.map((c) => c.id), [surveyB.id, surveyC.id]);
  assert.equal(state.activeId, surveyB.id);
  assert.equal(state.notice, null);
  assert.equal(resolvePickerCommit(filtered, state.activeId)?.id, surveyB.id);

  // Another window renames Survey A out of the filter (starting from full list) -> still locked on Survey B.
  const renamedA = ch('ch-a', 'Archive');
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: initial,
    nextChannels: [general, renamedA, surveyB, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(state.activeId, surveyB.id);
  assert.equal(resolvePickerCommit(filtered, state.activeId)?.id, surveyB.id);

  // Another window inserts a matching channel ahead of Survey B -> still locked on Survey B.
  const survey0 = ch('ch-0', 'Survey');
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: afterDeleteA,
    nextChannels: [general, survey0, surveyB, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(filtered[0].id, survey0.id);
  assert.equal(state.activeId, surveyB.id);

  // Another window renames Survey B while still matching filter -> still locked on Survey B.
  const surveyBeta = ch('ch-b', 'Survey Beta');
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: afterDeleteA,
    nextChannels: [general, surveyBeta, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(state.activeId, surveyB.id);
  assert.equal(resolvePickerCommit(filtered, state.activeId)?.name, 'Survey Beta');
});

test('deleting or renaming the highlighted channel clears active selection and blocks silent Enter commit (#45)', () => {
  const general = ch('ch-gen', 'general');
  const surveyA = ch('ch-a', 'Survey A');
  const surveyB = ch('ch-b', 'Survey B');
  const surveyC = ch('ch-c', 'Survey C');
  const list = [general, surveyA, surveyB, surveyC];

  let { filtered, state } = updatePickerQuery(list, 'survey');
  state = stepPickerActive(filtered, state, 1); // Survey B
  assert.equal(state.activeId, surveyB.id);

  // Delete Survey B itself.
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: list,
    nextChannels: [general, surveyA, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(state.activeId, null);
  assert.equal(state.lostActive, true);
  assert.match(state.notice ?? '', /Survey B.*no longer available/i);
  assert.equal(resolvePickerCommit(filtered, state.activeId), undefined);

  // A subsequent live update while lostActive stays cleared (never silently picks a channel).
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: [general, surveyA, surveyC],
    nextChannels: [general, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(state.activeId, null);
  assert.equal(resolvePickerCommit(filtered, state.activeId), undefined);

  // ArrowDown cleanly resumes from top of visible list and clears notice.
  state = stepPickerActive(filtered, state, 1);
  assert.equal(state.activeId, surveyC.id);
  assert.equal(state.notice, null);
  assert.equal(state.lostActive, false);
  assert.equal(resolvePickerCommit(filtered, state.activeId)?.id, surveyC.id);

  // Rename highlighted channel out of filter.
  ({ filtered, state } = updatePickerQuery(list, 'survey'));
  state = stepPickerActive(filtered, state, 1); // Survey B
  const movedB = ch('ch-b', 'Archive');
  ({ filtered, state } = reconcilePickerChannels({
    prevChannels: list,
    nextChannels: [general, surveyA, movedB, surveyC],
    query: 'survey',
    selectedId: general.id,
    state
  }));
  assert.equal(state.activeId, null);
  assert.equal(state.lostActive, true);
  assert.match(state.notice ?? '', /Survey B.*left this filter/i);
  assert.equal(resolvePickerCommit(filtered, state.activeId), undefined);

  // ArrowUp picks last visible match and clears notice.
  state = stepPickerActive(filtered, state, -1);
  assert.equal(state.activeId, surveyC.id);
  assert.equal(state.notice, null);

  // Typing a new filter highlights the first matching option normally.
  ({ filtered, state } = updatePickerQuery([general, surveyA, movedB, surveyC], 'arch'));
  assert.equal(state.activeId, movedB.id);
  assert.equal(state.notice, null);
});

test('picker navigation wraps cleanly, supports pointer hover, and generates deterministic safe option IDs (#45, #46)', () => {
  const a = ch('id/alpha:1', 'Alpha');
  const b = ch('id/beta 2', 'Beta');
  const c = ch('id-gamma', 'Gamma');
  const list = [a, b, c];

  const idA = channelOptionId(a.id);
  const idB = channelOptionId(b.id);
  const idC = channelOptionId(c.id);
  assert.match(idA, /^qc-channel-opt-[a-zA-Z0-9_-]+$/);
  assert.match(idB, /^qc-channel-opt-[a-zA-Z0-9_-]+$/);
  assert.equal(idC, 'qc-channel-opt-id-gamma');
  assert.equal(new Set([idA, idB, idC]).size, 3);

  // Wraparound Up from first -> last, Down from last -> first.
  let state = openQuickCapturePicker(list, a.id);
  state = stepPickerActive(list, state, -1);
  assert.equal(state.activeId, c.id);
  state = stepPickerActive(list, state, 1);
  assert.equal(state.activeId, a.id);

  // Pointer hover activates exact channel and clears any prior notice.
  state = activatePickerOption(b.id);
  assert.equal(state.activeId, b.id);
  assert.equal(state.notice, null);
  assert.equal(resolvePickerCommit(list, state.activeId)?.id, b.id);

  // Initial bootstrap load after opening picker while empty.
  const emptyOpened = openQuickCapturePicker([], b.id);
  assert.equal(emptyOpened.activeId, null);
  const hydrated = reconcilePickerChannels({
    prevChannels: [],
    nextChannels: list,
    query: '',
    selectedId: b.id,
    state: emptyOpened
  });
  assert.equal(hydrated.state.activeId, b.id);
});

test('filterQuickCaptureChannels matches slug, display name, and strips leading #', () => {
  const general = ch('1', 'General', 'general');
  const notes = ch('2', 'Field Notes', 'notes');
  const res = filterQuickCaptureChannels([general, notes], '#notes');
  assert.equal(res[0].id, notes.id);
});

test('reconcileTrackedSync clears completed queued captures, keeps pending/uploading, and surfaces failures honestly (#47)', () => {
  const general = ch('ch-gen', 'General', 'general');
  const notes = ch('ch-notes', 'Field Notes', 'notes');
  let tracked = trackQueuedSync(
    [],
    { id: 'drop-1', libraryId: 'lib-1', channelId: notes.id, channelSlug: notes.slug },
    notes
  );

  // 1. Still queued -> stays pending, not completed.
  let res = reconcileTrackedSync(
    tracked,
    new Map([['lib-1', [{ id: 'drop-1', channelId: notes.id, channelSlug: notes.slug, state: 'queued' }]]])
  );
  assert.equal(res.pendingCount, 1);
  assert.equal(res.uploadingCount, 0);
  assert.equal(res.completed.length, 0);
  assert.equal(res.failed.length, 0);
  tracked = res.next;

  // 2. Actively uploading in another tab -> stays pending with uploadingCount=1.
  res = reconcileTrackedSync(
    tracked,
    new Map([['lib-1', [{ id: 'drop-1', channelId: notes.id, channelSlug: notes.slug, state: 'queued', uploading: true }]]])
  );
  assert.equal(res.pendingCount, 1);
  assert.equal(res.uploadingCount, 1);
  assert.equal(res.completed.length, 0);
  tracked = res.next;

  // 3. Disappeared cleanly from queue -> completed! Confirmation follows live channel rename.
  const renamedNotes = ch('ch-notes', 'Studio Notes', 'studio-notes');
  res = reconcileTrackedSync(tracked, new Map([['lib-1', []]]));
  assert.equal(res.next.length, 0);
  assert.equal(res.pendingCount, 0);
  assert.equal(res.completed.length, 1);
  assert.equal(formatSyncedConfirmation(res.completed, [general, renamedNotes]), 'Saved to #Studio Notes');

  // 4. Transitioned to failed (needs_attention / auth_required) -> NEVER clears or claims saved.
  let failedTracked = trackQueuedSync(
    [],
    { id: 'drop-2', libraryId: 'lib-1', channelId: general.id, channelSlug: general.slug },
    general
  );
  res = reconcileTrackedSync(
    failedTracked,
    new Map([['lib-1', [{ id: 'drop-2', channelId: general.id, channelSlug: general.slug, state: 'auth_required', lastError: 'Unauthorized' }]]])
  );
  assert.equal(res.pendingCount, 0);
  assert.equal(res.completed.length, 0);
  assert.equal(res.failed.length, 1);
  assert.equal(failedSyncStatusText(res.failedDrop), 'Sign in to retry in Transfers');
  failedTracked = res.next;

  // Removing a previously-failed drop clears without falsely claiming "Saved".
  res = reconcileTrackedSync(failedTracked, new Map([['lib-1', []]]));
  assert.equal(res.next.length, 0);
  assert.equal(res.completed.length, 0);
  assert.equal(res.clearedWithoutConfirm, true);

  // Moving a pending drop to 'editing' in main window clears without falsely claiming "Saved".
  const editingTracked = trackQueuedSync(
    [],
    { id: 'drop-3', libraryId: 'lib-1', channelId: general.id, channelSlug: general.slug },
    general
  );
  res = reconcileTrackedSync(
    editingTracked,
    new Map([['lib-1', [{ id: 'drop-3', channelId: general.id, channelSlug: general.slug, state: 'editing' }]]])
  );
  assert.equal(res.next.length, 0);
  assert.equal(res.completed.length, 0);
  assert.equal(res.clearedWithoutConfirm, true);

  // Unavailable destination failure copy.
  assert.equal(
    failedSyncStatusText({ state: 'needs_attention', lastError: unavailableDestination }),
    'Destination unavailable — check Transfers'
  );
  assert.equal(
    failedSyncStatusText({ state: 'needs_attention', lastError: 'Busy' }),
    "Couldn't sync — check Transfers"
  );
});

test('describeQuickCaptureOutbox exposes independent pending/failed summary while excluding active held/editing drafts (#48)', () => {
  const heldDrop = { id: 'held-1', state: 'needs_attention' };
  const editingDrop = { id: 'edit-1', state: 'editing' };
  const queuedDrop = { id: 'q-1', state: 'queued' };
  const failedDrop = { id: 'f-1', state: 'needs_attention' };
  const uploadingDrop = { id: 'u-1', state: 'queued', uploading: true };

  // Held draft alone + editing draft -> no redundant background queue bar.
  assert.deepEqual(backgroundOutboxDrops([heldDrop, editingDrop], heldDrop.id), []);
  assert.equal(describeQuickCaptureOutbox([heldDrop, editingDrop], heldDrop.id), null);

  // Background queued drop -> warn tone, hasQueued=true.
  const waitingSummary = describeQuickCaptureOutbox([queuedDrop], undefined);
  assert.equal(waitingSummary.label, '1 waiting');
  assert.equal(waitingSummary.tone, 'warn');
  assert.equal(waitingSummary.hasQueued, true);
  assert.equal(waitingSummary.hasFailed, false);
  assert.equal(waitingSummary.hasUploading, false);

  // Mixed queued + failed -> danger tone, honest combined label.
  const mixedSummary = describeQuickCaptureOutbox([queuedDrop, failedDrop, heldDrop], heldDrop.id);
  assert.equal(mixedSummary.label, '1 waiting · 1 needs attention');
  assert.equal(mixedSummary.tone, 'danger');
  assert.equal(mixedSummary.count, 2);
  assert.equal(mixedSummary.hasQueued, true);
  assert.equal(mixedSummary.hasFailed, true);

  // Uploading drop -> hasUploading=true.
  const uploadingSummary = describeQuickCaptureOutbox([uploadingDrop], undefined);
  assert.equal(uploadingSummary.label, '1 uploading');
  assert.equal(uploadingSummary.hasUploading, true);
});
