<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { formatBytes, formatMediaLength, formatRelativeDate, formatTimeExact } from '../lib/format';
  import { isCompositionKey } from '../lib/hotkeys';
  import {
    cancelTakePublish,
    fileManagerRevealLabel,
    isTauri,
    pickLocalFileDigest,
    pickTakeFolder,
    planTakeFilenames,
    revealInFinder,
    takePublishOriginals,
    type LocalFileDigest,
    type PickedFolder,
    type TakePublishResult
  } from '../lib/native';
  import {
    MAX_TAKE_PUBLISH_FILES,
    buildTakePublishEntries,
    createTakeOperationGuard,
    digestLocalFile,
    disambiguateTakeFilenames,
    flattenTakeCompanions,
    formatBrowserDownloadLabel,
    formatMatchedSummary,
    formatPutButtonLabel,
    prepareVerifiedBrowserOriginals,
    resolveTakeHubName,
    revokeBrowserOriginals,
    splitTakeDiagnosticMessage,
    takeBrowserBatchLimitError,
    takePrivacyDisclosure,
    takeResultCopy,
    takeSelectionLimitError,
    takeTimeoutCopy,
    type CheckedBrowserOriginal,
    type TakeAttachment,
    type TakeCompanionRow,
    type TakeError,
    type TakeLookupResponse
  } from '../lib/take';
  import {
    cancelActiveTakeSeedOp,
    cancelBrowserTakePrepare,
    cancelDesktopTakePublish,
    getTakeSession,
    patchTakeSession,
    runBrowserTakePrepare,
    runDesktopTakePublish,
    runTakeLookup,
    runTakeSeedPickAndLookup,
    subscribeTakeSession,
    syncTakeKnownChannels,
    type TakeActiveBrowserPrepare,
    type TakeActiveDesktopPublish,
    type TakeActiveScope,
    type TakeActiveSeedOp,
    type TakePhase,
    type TakeSessionState
  } from '../lib/takeSession';
  import {
    createTakeAuditionController,
    DEFAULT_AUDITION_END_MS,
    DEFAULT_AUDITION_START_MS,
    hasEligibleWavCompanions,
    isEligibleWavCandidate,
    type TakeAuditionStatus
  } from '../lib/takeAudition';
  import type { Channel, StatusResponse } from '../lib/types';
  import Icon, { type IconName } from './Icon.svelte';

  let {
    libraryId,
    channels,
    initialScopeChannelId = null,
    initialScopeChannelSlug = null,
    status = null,
    onBack,
    onJumpToPost
  }: {
    libraryId: string | null;
    channels: Channel[];
    initialScopeChannelId?: string | null;
    initialScopeChannelSlug?: string | null;
    status?: StatusResponse | null;
    onBack: () => void;
    onJumpToPost: (itemId: string, signal?: AbortSignal, isCurrent?: () => boolean) => void | Promise<void>;
  } = $props();

  type Phase = TakePhase;
  type ActiveScope = TakeActiveScope;

  function resolveInitialScope(): ActiveScope | null {
    const rawId = initialScopeChannelId?.trim() || null;
    const rawSlug = initialScopeChannelSlug?.trim() || null;
    if (!rawId && !rawSlug) return null;
    const matched =
      (rawId ? channels.find((c) => c.id === rawId) : undefined) ??
      (rawSlug ? channels.find((c) => c.slug === rawSlug) : undefined);
    if (matched) return { id: matched.id, slug: matched.slug };
    return { id: rawId ?? rawSlug!, slug: rawSlug ?? rawId! };
  }

  const native = isTauri();
  const revealLabel = fileManagerRevealLabel();
  const guard = createTakeOperationGuard(untrack(() => libraryId));
  const initialSession = untrack(() => getTakeSession(libraryId));
  const initialHasLiveOp = Boolean(
    initialSession.activePublish || initialSession.activeBrowserPrepare || initialSession.activeSeedOp
  );
  const initialPhase: Phase =
    !initialHasLiveOp &&
    (initialSession.phase === 'hashing' || initialSession.phase === 'loading' || initialSession.phase === 'publishing')
      ? initialSession.lookup
        ? 'result'
        : 'idle'
      : initialSession.phase;
  if (initialPhase !== initialSession.phase) {
    untrack(() => patchTakeSession(libraryId, { phase: initialPhase }));
  }

  let panelRoot: HTMLDivElement;
  let chooseFileBtn = $state<HTMLButtonElement>();
  let fileInput: HTMLInputElement;
  let resultsList = $state<HTMLDivElement>();
  let listboxEl = $state<HTMLDivElement>();

  let currentLibraryId = untrack(() => libraryId);
  let activeScope = $state<ActiveScope | null>(
    untrack(() => (initialSession.open ? initialSession.activeScope : resolveInitialScope()))
  );
  let scopeMissingConfirmed = $state(initialSession.scopeMissingConfirmed);
  let narrowChannelId = $state('');

  let phase = $state<Phase>(initialPhase);
  let pickedFile = $state.raw<LocalFileDigest | null>(initialSession.pickedFile);
  let lookup = $state.raw<TakeLookupResponse | null>(initialSession.lookup);
  let errorState = $state.raw<TakeError | null>(initialSession.errorState);
  let publishError = $state(initialSession.publishError);
  let jumpingItemId = $state<string | null>(null);
  let activeSeedOp = $state.raw<TakeActiveSeedOp | null>(initialSession.activeSeedOp);
  let activePublish = $state.raw<TakeActiveDesktopPublish | null>(initialSession.activePublish);
  let activeBrowserPrepare = $state.raw<TakeActiveBrowserPrepare | null>(initialSession.activeBrowserPrepare);
  let browserCancelling = $state(false);

  let focusedIndex = $state(initialSession.focusedIndex);
  let selectedKeys = $state<Set<string>>(new Set(initialSession.selectedKeys));
  let demotedAuditionIds = $state<Set<string>>(new Set(initialSession.demotedAuditionIds));
  let chosenFolder = $state.raw<PickedFolder | null>(initialSession.chosenFolder);
  let publishResult = $state.raw<TakePublishResult | null>(initialSession.publishResult);
  let doneNames = $state.raw<string[]>(initialSession.doneNames);
  let browserOriginals = $state.raw<CheckedBrowserOriginal[]>(initialSession.browserOriginals);
  let browserDispatchActive = $state(initialSession.browserDispatchActive);
  let plannedNames = $state.raw<string[]>([]);

  let startMsInput = $state(String(DEFAULT_AUDITION_START_MS));
  let endMsInput = $state(String(DEFAULT_AUDITION_END_MS));
  let auditionStatus = $state.raw<TakeAuditionStatus>({ state: 'idle', message: '' });

  let planSeq = 0;
  let lookupGeneration = 0;
  let activeJumpAbort: AbortController | null = null;
  let browserDispatchGen = 0;
  let browserLoopRunning = false;
  let browserDispatchTimer: ReturnType<typeof setTimeout> | null = null;
  let browserDispatchTimerResolve: (() => void) | null = null;
  let writingSession = false;

  const hubName = $derived(resolveTakeHubName(status));
  const privacyLine = $derived(takePrivacyDisclosure(hubName));
  // F16: fail closed when capabilities are absent.
  const capabilities = $derived(lookup?.capabilities ?? { can_read_content: false, can_jump_channel: false });
  const canReadContent = $derived(capabilities.can_read_content);
  const canJumpChannel = $derived(capabilities.can_jump_channel);
  const flatCompanions = $derived(lookup?.status === 'ok' ? flattenTakeCompanions(lookup.posts) : []);
  const hasEligibleWav = $derived(
    canReadContent && lookup?.status === 'ok' && hasEligibleWavCompanions(lookup.posts, demotedAuditionIds)
  );
  const resultCopy = $derived(
    lookup
      ? takeResultCopy(lookup.status, {
          hubName,
          scopedChannelSlug: activeScope?.slug ?? null,
          postCount: lookup.posts.length,
          companionCount: flatCompanions.length
        })
      : null
  );
  const focusedRow = $derived<TakeCompanionRow | undefined>(flatCompanions[focusedIndex]);
  // F19: derive focused-row audition state for Play button & footer hints in mixed lists.
  const focusedRowAuditionable = $derived(
    Boolean(focusedRow && hasEligibleWav && isEligibleWavCandidate(focusedRow.attachment, demotedAuditionIds))
  );
  const auditionActive = $derived(
    auditionStatus.state === 'playing' || auditionStatus.state === 'loading'
  );
  const targetRows = $derived(
    flatCompanions.length ? flatCompanions.filter((row) => selectedKeys.has(row.key)) : []
  );
  const selectableCap = $derived(Math.min(flatCompanions.length, MAX_TAKE_PUBLISH_FILES));
  const allSelected = $derived(selectableCap > 0 && selectedKeys.size >= selectableCap);
  const selectionLimitError = $derived(takeSelectionLimitError(targetRows.length));
  const browserBatchLimitError = $derived(!native ? takeBrowserBatchLimitError(targetRows) : null);
  const inlineError = $derived(publishError || selectionLimitError || browserBatchLimitError || '');
  const browserQueuedCount = $derived(browserOriginals.filter((e) => e.status === 'queued').length);
  const browserRequestedCount = $derived(
    browserOriginals.filter((e) => e.status === 'requested' || e.status === 'manual_requested').length
  );
  const browserStoppedAny = $derived(browserOriginals.some((e) => e.status === 'stopped'));
  const browserBusy = $derived(phase === 'done' && !native && (browserDispatchActive || browserQueuedCount > 0));
  const panelBusy = $derived(
    phase === 'publishing' || activePublish !== null || activeBrowserPrepare !== null || browserBusy
  );
  const publishingCount = $derived(activePublish?.targetCount ?? activeBrowserPrepare?.targetCount ?? targetRows.length);
  const commitStarted = $derived(Boolean(activePublish?.commitStarted));
  const cancellingPublish = $derived(Boolean(activePublish?.cancelling || browserCancelling));
  const activeDescendantId = $derived(
    phase === 'result' && lookup?.status === 'ok' && focusedRow ? `take-row-${focusedIndex}` : undefined
  );
  const scopeMissing = $derived(Boolean(activeScope && scopeMissingConfirmed));

  function syncSession(patch: Partial<TakeSessionState>) {
    writingSession = true;
    try {
      patchTakeSession(libraryId, patch);
    } finally {
      writingSession = false;
    }
  }

  function clearBrowserDispatchTimer() {
    if (browserDispatchTimer !== null) {
      clearTimeout(browserDispatchTimer);
      browserDispatchTimer = null;
    }
    if (browserDispatchTimerResolve) {
      const fn = browserDispatchTimerResolve;
      browserDispatchTimerResolve = null;
      fn();
    }
  }

  function cancelActiveJump(bumpGeneration = true) {
    if (bumpGeneration) lookupGeneration++;
    if (activeJumpAbort) {
      activeJumpAbort.abort();
      activeJumpAbort = null;
    }
    jumpingItemId = null;
  }

  const audition = createTakeAuditionController({
    onStatus: (next) => {
      auditionStatus = next;
    },
    onCandidateInvalid: (entryId) => {
      if (!demotedAuditionIds.has(entryId)) {
        const next = new Set(demotedAuditionIds);
        next.add(entryId);
        demotedAuditionIds = next;
        syncSession({ demotedAuditionIds: [...next] });
      }
    },
    isEntryCurrent: (entryId) => focusedRow?.attachment.id === entryId
  });

  function clearBrowserOriginals() {
    browserDispatchGen++;
    clearBrowserDispatchTimer();
    browserDispatchActive = false;
    if (browserOriginals.length) {
      revokeBrowserOriginals(browserOriginals);
      browserOriginals = [];
    }
    syncSession({ browserOriginals: [], browserDispatchActive: false });
  }

  function resetState() {
    cancelActiveJump(true);
    cancelActiveTakeSeedOp(libraryId);
    clearBrowserOriginals();
    phase = 'idle';
    pickedFile = null;
    lookup = null;
    errorState = null;
    publishError = '';
    activeSeedOp = null;
    activePublish = null;
    activeBrowserPrepare = null;
    browserCancelling = false;
    focusedIndex = 0;
    selectedKeys = new Set();
    demotedAuditionIds = new Set();
    chosenFolder = null;
    publishResult = null;
    doneNames = [];
    plannedNames = [];
    syncSession({
      phase: 'idle',
      pickedFile: null,
      lookup: null,
      errorState: null,
      publishError: '',
      selectedKeys: [],
      demotedAuditionIds: [],
      focusedIndex: 0,
      chosenFolder: null,
      activeSeedOp: null,
      activePublish: null,
      activeBrowserPrepare: null,
      publishResult: null,
      doneNames: [],
      browserOriginals: [],
      browserDispatchActive: false
    });
  }

  $effect(() => {
    const lib = libraryId;
    const apply = (session: TakeSessionState) => {
      if (writingSession) return;
      const prevPhase = phase;
      const prevLookup = lookup;
      activeScope = session.activeScope;
      scopeMissingConfirmed = session.scopeMissingConfirmed;
      activeSeedOp = session.activeSeedOp;
      activePublish = session.activePublish;
      activeBrowserPrepare = session.activeBrowserPrepare;
      pickedFile = session.pickedFile;
      lookup = session.lookup;
      errorState = session.errorState;
      selectedKeys = new Set(session.selectedKeys);
      demotedAuditionIds = new Set(session.demotedAuditionIds);
      focusedIndex = session.focusedIndex;
      chosenFolder = session.chosenFolder;
      phase = session.phase;
      publishResult = session.publishResult;
      doneNames = session.doneNames;
      publishError = session.publishError;
      browserOriginals = session.browserOriginals;
      browserDispatchActive = session.browserDispatchActive;
      if (session.phase === 'result' && (prevPhase !== 'result' || prevLookup !== session.lookup)) {
        void tick().then(() => {
          if (session.lookup?.status === 'ok' && listboxEl) listboxEl.focus({ preventScroll: true });
          else panelRoot?.focus({ preventScroll: true });
        });
      } else if (session.phase === 'idle' && prevPhase !== 'idle') {
        void tick().then(() => {
          if (chooseFileBtn) chooseFileBtn.focus({ preventScroll: true });
          else panelRoot?.focus({ preventScroll: true });
        });
      }
      if (
        !native &&
        session.phase === 'done' &&
        session.browserDispatchActive &&
        !browserLoopRunning &&
        session.browserOriginals.some((e) => e.status === 'queued')
      ) {
        void dispatchRemainingBrowserDownloads();
      }
    };
    const latest = getTakeSession(lib);
    if (
      latest.open ||
      latest.activeSeedOp ||
      latest.activePublish ||
      latest.activeBrowserPrepare ||
      latest.publishResult
    ) {
      apply(latest);
    }
    return subscribeTakeSession(lib, apply);
  });

  $effect(() => {
    if (libraryId !== currentLibraryId) {
      const pendingOp = activePublish?.opId ?? null;
      currentLibraryId = libraryId;
      guard.setLibrary(libraryId);
      cancelActiveJump(true);
      if (pendingOp && native) {
        void cancelTakePublish(pendingOp).catch(() => {});
      }
      audition.clearCache();
      activeScope = null;
      scopeMissingConfirmed = false;
      narrowChannelId = '';
      resetState();
      syncSession({ activeScope: null, scopeSeenInChannels: false, scopeMissingConfirmed: false });
    }
  });

  $effect(() => {
    if (!channels.length) {
      narrowChannelId = '';
      syncTakeKnownChannels(libraryId, []);
      return;
    }
    if (!channels.some((c) => c.id === narrowChannelId)) {
      narrowChannelId = channels[0].id;
    }
    // Keep stable channel ID on rename; reserve "(removed)" strictly for confirmed deletions.
    syncTakeKnownChannels(libraryId, channels);
  });

  $effect(() => {
    const rawNames = targetRows.map((row) => row.attachment.filename);
    const localPlan = disambiguateTakeFilenames(rawNames);
    plannedNames = localPlan;
    if (!native || !rawNames.length) return;
    const seq = ++planSeq;
    void planTakeFilenames(rawNames)
      .then((nativePlan) => {
        if (seq === planSeq && Array.isArray(nativePlan) && nativePlan.length === rawNames.length) {
          plannedNames = nativePlan;
        }
      })
      .catch(() => {});
  });

  function parsedAuditionWindow(): { startMs: number; endMs: number } {
    return {
      startMs: Number(startMsInput),
      endMs: Number(endMsInput)
    };
  }

  function attachmentIcon(att: TakeAttachment): IconName {
    const mime = (att.mime_type || '').toLowerCase();
    const lower = att.filename.toLowerCase();
    if (mime.startsWith('audio/') || /\.(wav|aif|aiff|flac|mp3|m4a|ogg|opus)$/.test(lower)) return 'music';
    if (mime.startsWith('image/') || /\.(png|jpe?g|gif|webp|avif|svg)$/.test(lower)) return 'image';
    if (mime.startsWith('video/') || /\.(mp4|mov|webm|mkv)$/.test(lower)) return 'video';
    if (mime.startsWith('text/') || /\.(md|txt|json|pdf|csv)$/.test(lower)) return 'file-text';
    return 'file';
  }

  function nextPublishOperationId(opId: number): string {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID();
    }
    return `take-pub-${Date.now()}-${opId}`;
  }

  async function runLookup(digest: LocalFileDigest, scope: ActiveScope | null) {
    cancelActiveJump(true);
    audition.stop();
    const exactChannelId = Boolean(scope && channels.some((c) => c.id === scope.id));
    await runTakeLookup({
      libraryId,
      digest,
      scope,
      hubName,
      exactChannelId
    });
  }

  async function chooseFile() {
    if (phase === 'hashing' || phase === 'loading' || activeSeedOp !== null || panelBusy) return;
    cancelActiveJump(true);
    audition.stop();
    publishError = '';

    if (!native) {
      fileInput?.click();
      return;
    }

    await runTakeSeedPickAndLookup({
      libraryId,
      kind: 'pick',
      hubName,
      acquireDigest: () => pickLocalFileDigest('Choose one file')
    });
  }

  async function handleBrowserFilePicked() {
    const file = fileInput?.files?.[0];
    if (fileInput) fileInput.value = '';
    if (!file) return;

    cancelActiveJump(true);
    audition.stop();
    await runTakeSeedPickAndLookup({
      libraryId,
      kind: 'hash',
      hubName,
      acquireDigest: (signal) => digestLocalFile(file, { signal })
    });
  }

  function cancelActiveOp() {
    if (phase === 'publishing') {
      void cancelActivePublish();
      return;
    }
    audition.stop();
    guard.cancel();
    if (!cancelActiveTakeSeedOp(libraryId)) {
      phase = lookup ? 'result' : 'idle';
      syncSession({ phase });
    }
  }

  async function cancelActivePublish() {
    if (phase !== 'publishing' || cancellingPublish || commitStarted) return;
    if (native && activePublish) {
      await cancelDesktopTakePublish(libraryId);
      return;
    }
    if (cancelBrowserTakePrepare(libraryId)) {
      return;
    }
    browserCancelling = true;
    guard.cancel();
    browserCancelling = false;
    phase = 'result';
    publishError = 'Download cancelled.';
    syncSession({ phase: 'result', publishError });
  }

  function searchAllChannels() {
    if (panelBusy) return;
    cancelActiveJump(true);
    activeScope = null;
    scopeMissingConfirmed = false;
    syncSession({ activeScope: null, scopeSeenInChannels: false, scopeMissingConfirmed: false });
    if (pickedFile) {
      void runLookup(pickedFile, null);
    }
  }

  function searchNarrowChannel() {
    if (panelBusy || !narrowChannelId) return;
    const ch = channels.find((c) => c.id === narrowChannelId);
    if (!ch) return;
    cancelActiveJump(true);
    activeScope = { id: ch.id, slug: ch.slug };
    scopeMissingConfirmed = false;
    syncSession({ activeScope, scopeSeenInChannels: true, scopeMissingConfirmed: false });
    if (pickedFile) {
      void runLookup(pickedFile, activeScope);
    }
  }

  function retryLookup() {
    if (panelBusy) return;
    if (pickedFile) {
      void runLookup(pickedFile, activeScope);
    } else {
      void chooseFile();
    }
  }

  function scrollFocusedRow(idx: number) {
    resultsList?.querySelector<HTMLElement>(`[data-take-row="${idx}"]`)?.scrollIntoView({
      block: 'nearest',
      inline: 'nearest'
    });
  }

  function focusRow(idx: number, triggerAudition = false) {
    if (!flatCompanions.length) return;
    const bounded = Math.max(0, Math.min(idx, flatCompanions.length - 1));
    focusedIndex = bounded;
    syncSession({ focusedIndex: bounded });
    scrollFocusedRow(bounded);
    const row = flatCompanions[bounded];
    if (triggerAudition && hasEligibleWav && row && isEligibleWavCandidate(row.attachment, demotedAuditionIds)) {
      const { startMs, endMs } = parsedAuditionWindow();
      void audition.playWindow(row.attachment, startMs, endMs);
    } else {
      // Cancel both active playback and any in-flight WAV fetch whenever focus moves elsewhere.
      audition.stop();
    }
  }

  function toggleRowSelected(rowKey: string) {
    const next = new Set(selectedKeys);
    if (next.has(rowKey)) {
      next.delete(rowKey);
      selectedKeys = next;
      publishError = '';
      syncSession({ selectedKeys: [...next], publishError: '' });
      return;
    }
    if (next.size >= MAX_TAKE_PUBLISH_FILES) {
      publishError = `Select up to ${MAX_TAKE_PUBLISH_FILES} files at once.`;
      syncSession({ publishError });
      return;
    }
    next.add(rowKey);
    selectedKeys = next;
    publishError = '';
    syncSession({ selectedKeys: [...next], publishError: '' });
  }

  function toggleSelectAll() {
    if (allSelected || (selectedKeys.size > 0 && flatCompanions.length > MAX_TAKE_PUBLISH_FILES)) {
      selectedKeys = new Set();
      publishError = '';
      syncSession({ selectedKeys: [], publishError: '' });
      return;
    }
    selectedKeys = new Set(flatCompanions.slice(0, MAX_TAKE_PUBLISH_FILES).map((r) => r.key));
    publishError = '';
    syncSession({ selectedKeys: [...selectedKeys], publishError: '' });
  }

  function auditionWindowFocused() {
    if (!focusedRow || !focusedRowAuditionable) {
      audition.stop();
      return;
    }
    const { startMs, endMs } = parsedAuditionWindow();
    void audition.playWindow(focusedRow.attachment, startMs, endMs);
  }

  function isRowAuditionActive(attId: string): boolean {
    return auditionActive && auditionStatus.entryId === attId;
  }

  function handleRowPlayClick(flatIdx: number, att: TakeAttachment) {
    // Handle same-row Stop BEFORE focus update so stopping never immediately restarts playback.
    if (isRowAuditionActive(att.id)) {
      focusedIndex = flatIdx;
      syncSession({ focusedIndex: flatIdx });
      scrollFocusedRow(flatIdx);
      audition.stop();
      return;
    }
    focusedIndex = flatIdx;
    syncSession({ focusedIndex: flatIdx });
    scrollFocusedRow(flatIdx);
    void audition.playFull(att);
  }

  async function chooseFolder() {
    if (!native || panelBusy) return;
    publishError = '';
    syncSession({ publishError: '' });
    const op = guard.begin(libraryId);
    try {
      const folder = await pickTakeFolder('Choose folder for originals');
      if (!op.isCurrent()) return;
      if (folder) {
        chosenFolder = folder;
        syncSession({ chosenFolder: folder });
      }
    } catch (err) {
      if (!op.isCurrent()) return;
      const msg = err instanceof Error ? err.message : String(err || 'Could not choose that folder.');
      if (msg.startsWith('CANCELLED:')) return;
      publishError = msg;
      syncSession({ publishError });
    }
  }

  function triggerBlobDownload(item: CheckedBrowserOriginal): 'requested' | 'failed' {
    try {
      const a = document.createElement('a');
      a.href = item.blobUrl;
      a.download = item.plannedName;
      a.rel = 'noopener';
      document.body.appendChild(a);
      a.click();
      a.remove();
      return 'requested';
    } catch {
      return 'failed';
    }
  }

  function waitBrowserDispatchGap(ms: number, gen: number): Promise<boolean> {
    return new Promise((resolve) => {
      clearBrowserDispatchTimer();
      if (browserDispatchGen !== gen || !browserDispatchActive) {
        resolve(false);
        return;
      }
      browserDispatchTimerResolve = () => resolve(false);
      browserDispatchTimer = setTimeout(() => {
        browserDispatchTimer = null;
        browserDispatchTimerResolve = null;
        resolve(browserDispatchGen === gen && browserDispatchActive);
      }, ms);
    });
  }

  // F08: Single per-file state machine — reads live browserOriginals on every step so manual Save clicks are never overwritten or duplicated.
  async function dispatchRemainingBrowserDownloads() {
    const gen = ++browserDispatchGen;
    browserLoopRunning = true;
    browserDispatchActive = true;
    syncSession({ browserDispatchActive: true });
    try {
      for (let i = 0; i < browserOriginals.length; i++) {
        if (browserDispatchGen !== gen || !browserDispatchActive) return;
        const live = browserOriginals[i];
        if (!live || live.status !== 'queued') continue;
        const nextStatus = triggerBlobDownload(live);
        browserOriginals = browserOriginals.map((entry, idx) =>
          idx === i && entry.status === 'queued'
            ? {
                ...entry,
                status: nextStatus,
                error: nextStatus === 'failed' ? 'Download could not start automatically.' : undefined
              }
            : entry
        );
        syncSession({ browserOriginals });
        const hasMoreQueued = browserOriginals.some((entry, idx) => idx > i && entry.status === 'queued');
        if (hasMoreQueued) {
          const keepGoing = await waitBrowserDispatchGap(180, gen);
          if (!keepGoing) return;
        }
      }
    } finally {
      if (browserDispatchGen === gen) {
        browserLoopRunning = false;
        browserDispatchActive = false;
        syncSession({ browserDispatchActive: false });
      }
    }
  }

  function markBrowserDownloadManual(index: number) {
    browserOriginals = browserOriginals.map((entry, i) =>
      i === index ? { ...entry, status: 'manual_requested', error: undefined } : entry
    );
    const anyQueued = browserOriginals.some((entry) => entry.status === 'queued');
    if (!anyQueued && browserDispatchActive) {
      browserDispatchGen++;
      clearBrowserDispatchTimer();
      browserDispatchActive = false;
    }
    syncSession({ browserOriginals, browserDispatchActive });
  }

  function stopRemainingBrowserDownloads() {
    browserDispatchGen++;
    clearBrowserDispatchTimer();
    browserDispatchActive = false;
    browserOriginals = browserOriginals.map((entry) =>
      entry.status === 'queued' ? { ...entry, status: 'stopped' } : entry
    );
    syncSession({ browserOriginals, browserDispatchActive: false });
  }

  function returnToResultsAfterPartial() {
    if (panelBusy) return;
    publishResult = null;
    doneNames = [];
    publishError = '';
    phase = 'result';
    syncSession({ publishResult: null, doneNames: [], publishError: '', phase: 'result' });
  }

  async function publishOriginals() {
    if (!pickedFile || !targetRows.length || panelBusy) return;
    if (!canReadContent) {
      publishError = 'This session can’t download files.';
      syncSession({ publishError });
      return;
    }
    const limitErr = takeSelectionLimitError(targetRows.length);
    if (limitErr) {
      publishError = limitErr;
      syncSession({ publishError });
      return;
    }
    if (!native && browserBatchLimitError) {
      publishError = browserBatchLimitError;
      syncSession({ publishError });
      return;
    }
    if (native && !chosenFolder) {
      await chooseFolder();
      return;
    }

    cancelActiveJump(true);
    audition.stop();

    if (native && chosenFolder) {
      const pubOpId = nextPublishOperationId(guard.currentOperationId + 1);
      await runDesktopTakePublish({
        libraryId,
        hubName,
        operationId: pubOpId,
        targetDir: chosenFolder.path,
        seedSha256: pickedFile.sha256,
        entries: buildTakePublishEntries(targetRows),
        publishFn: takePublishOriginals,
        cancelFn: cancelTakePublish
      });
      return;
    }

    const names =
      plannedNames.length === targetRows.length
        ? [...plannedNames]
        : disambiguateTakeFilenames(targetRows.map((row) => row.attachment.filename));
    const rowsSnapshot = [...targetRows];
    const seedSha = pickedFile.sha256;

    // Browser/PWA: run verified staging at session scope so keyed remounts never wedge or discard in-flight prepares (F06).
    await runBrowserTakePrepare({
      libraryId,
      hubName,
      targetCount: rowsSnapshot.length,
      prepareFn: (signal) =>
        prepareVerifiedBrowserOriginals({
          seedSha256: seedSha,
          rows: rowsSnapshot,
          plannedNames: names,
          signal,
          hubName
        })
    });
  }

  // F04: reveal ONLY verified live paths returned by Rust; never fall back to a potentially moved/replaced target_dir.
  async function revealPublished() {
    if (!native || !publishResult) return;
    const targetPath = publishResult.written_paths[0];
    if (!targetPath) return;
    try {
      await revealInFinder(targetPath);
    } catch (err) {
      publishError = err instanceof Error ? err.message : String(err);
      syncSession({ publishError });
    }
  }

  async function jumpToPost(itemId: string) {
    if (jumpingItemId || panelBusy) return;
    if (!canJumpChannel) {
      publishError = 'This session can’t open channels.';
      syncSession({ publishError });
      return;
    }
    const gen = lookupGeneration;
    const ctrl = new AbortController();
    activeJumpAbort?.abort();
    activeJumpAbort = ctrl;
    audition.stop();
    jumpingItemId = itemId;
    publishError = '';
    syncSession({ publishError: '' });
    try {
      await onJumpToPost(itemId, ctrl.signal, () => gen === lookupGeneration && !ctrl.signal.aborted);
    } catch (err) {
      if (ctrl.signal.aborted || gen !== lookupGeneration) return;
      if (err instanceof Error && err.name === 'AbortError') return;
      publishError = err instanceof Error ? err.message : 'Couldn’t open this post.';
      syncSession({ publishError });
    } finally {
      if (activeJumpAbort === ctrl) {
        activeJumpAbort = null;
        jumpingItemId = null;
      }
    }
  }

  function handleBack() {
    if (panelBusy) return;
    cancelActiveJump(true);
    guard.cancel();
    audition.stop();
    clearBrowserOriginals();
    onBack();
  }

  function isEditableTarget(target: EventTarget | null): boolean {
    if (!(target instanceof Element)) return false;
    return Boolean(target.closest('input:not([type="checkbox"]), textarea, select, [contenteditable="true"]'));
  }

  function handleKeydown(e: KeyboardEvent) {
    if (isCompositionKey(e)) return;

    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (e.repeat) return;
      if (phase === 'publishing') {
        void cancelActivePublish();
        return;
      }
      if (browserBusy) {
        stopRemainingBrowserDownloads();
        return;
      }
      if (phase === 'hashing' || phase === 'loading') {
        cancelActiveOp();
        return;
      }
      handleBack();
      return;
    }

    const editing = isEditableTarget(e.target);
    if (editing) {
      if (e.key === 'Enter' && e.target instanceof HTMLInputElement && e.target.dataset.auditionInput !== undefined) {
        e.preventDefault();
        e.stopPropagation();
        auditionWindowFocused();
      }
      return;
    }

    if (e.metaKey || e.ctrlKey || e.altKey) return;

    if (phase === 'result' && lookup?.status === 'ok' && flatCompanions.length > 0) {
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Home' || e.key === 'End') {
        e.preventDefault();
        e.stopPropagation();
        if (listboxEl && document.activeElement !== listboxEl) {
          listboxEl.focus({ preventScroll: true });
        } else if (!listboxEl && document.activeElement !== panelRoot) {
          panelRoot?.focus({ preventScroll: true });
        }
        const next =
          e.key === 'Home'
            ? 0
            : e.key === 'End'
              ? flatCompanions.length - 1
              : (focusedIndex + (e.key === 'ArrowDown' ? 1 : -1) + flatCompanions.length) % flatCompanions.length;
        focusRow(next, hasEligibleWav);
        return;
      }
      const lower = e.key.toLowerCase();
      if (lower === 'x' && !e.shiftKey) {
        e.preventDefault();
        e.stopPropagation();
        if (!e.repeat && focusedRow) toggleRowSelected(focusedRow.key);
        return;
      }
      if (lower === 'p' && !e.shiftKey) {
        e.preventDefault();
        e.stopPropagation();
        if (e.repeat || !focusedRow) return;
        if (focusedRowAuditionable) {
          handleRowPlayClick(focusedIndex, focusedRow.attachment);
        } else {
          audition.stop();
        }
        return;
      }
      if (lower === 'j' && !e.shiftKey) {
        e.preventDefault();
        e.stopPropagation();
        if (!e.repeat && focusedRow && canJumpChannel) {
          void jumpToPost(focusedRow.post.item_id);
        }
        return;
      }
      if (e.key === ' ') {
        const targetEl = e.target instanceof Element ? e.target : null;
        if (targetEl?.closest('button[data-take-action]')) return;
        e.preventDefault();
        e.stopPropagation();
        if (e.repeat || !focusedRow) return;
        if (focusedRowAuditionable) {
          handleRowPlayClick(focusedIndex, focusedRow.attachment);
        } else {
          toggleRowSelected(focusedRow.key);
        }
        return;
      }
      if (e.key === 'Enter') {
        const targetEl = e.target instanceof Element ? e.target : null;
        if (targetEl?.closest('button[data-take-action]')) return;
        e.preventDefault();
        e.stopPropagation();
        if (e.repeat) return;
        if (!canReadContent) {
          publishError = 'This session can’t download files.';
          syncSession({ publishError });
          return;
        }
        if (selectionLimitError) {
          publishError = selectionLimitError;
          syncSession({ publishError });
          return;
        }
        if (browserBatchLimitError) {
          publishError = browserBatchLimitError;
          syncSession({ publishError });
          return;
        }
        if (!targetRows.length) return;
        if (native && !chosenFolder) {
          void chooseFolder();
        } else {
          void publishOriginals();
        }
        return;
      }
    }

    if (e.key === 'Enter') {
      const targetEl = e.target instanceof Element ? e.target : null;
      if (targetEl?.closest('button, a')) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.repeat) return;
      if (phase === 'idle') void chooseFile();
      else if (phase === 'done' && !browserBusy) handleBack();
    }
  }

  onMount(() => {
    window.addEventListener('keydown', handleKeydown, true);
    if (
      phase === 'done' &&
      !native &&
      browserDispatchActive &&
      !browserLoopRunning &&
      browserOriginals.some((e) => e.status === 'queued')
    ) {
      void dispatchRemainingBrowserDownloads();
    }
    void tick().then(() => {
      if (phase === 'result' && lookup?.status === 'ok' && listboxEl) {
        listboxEl.focus({ preventScroll: true });
      } else if (chooseFileBtn) {
        chooseFileBtn.focus({ preventScroll: true });
      } else {
        panelRoot?.focus({ preventScroll: true });
      }
    });
    return () => {
      window.removeEventListener('keydown', handleKeydown, true);
      browserDispatchGen++;
      browserLoopRunning = false;
      clearBrowserDispatchTimer();
      cancelActiveJump(true);
      guard.dispose();
      audition.dispose();
    };
  });
</script>

<div
  class="take-panel"
  data-qf-nested-panel
  tabindex="-1"
  bind:this={panelRoot}
>
  <input
    type="file"
    hidden
    bind:this={fileInput}
    onchange={handleBrowserFilePicked}
  />

  <header class="take-header" data-tauri-drag-region>
    <button
      type="button"
      class="take-back"
      data-take-action
      disabled={panelBusy}
      onclick={handleBack}
    >
      <Icon name="arrow-left" size={14} />
      <span>Back</span>
    </button>
    <div class="take-title-group" data-tauri-drag-region>
      <h2 class="take-title">Find files saved with this</h2>
      {#if activeScope}
        <span class="take-scope">
          <span>In #{activeScope.slug}{scopeMissing ? ' (removed)' : ''}</span>
          <button
            type="button"
            class="take-scope-clear"
            data-take-action
            disabled={panelBusy}
            aria-label="Search all channels"
            title="Search all channels"
            onclick={searchAllChannels}
          >
            <Icon name="x" size={12} />
          </button>
        </span>
      {/if}
    </div>
    <button
      type="button"
      class="take-esc"
      data-take-action
      disabled={panelBusy}
      aria-label="Back to Quick Find"
      title="Back (Esc)"
      onclick={handleBack}
    >
      <kbd>Esc</kbd>
    </button>
  </header>

  <div class="take-disclosure">
    <span class="take-privacy">
      <Icon name="shield" size={13} />
      <span>{privacyLine}</span>
    </span>
    {#if pickedFile}
      <div class="take-seed">
        <span class="take-seed-name" title={pickedFile.display_name}>{pickedFile.display_name}</span>
        <span class="take-mono">{formatBytes(pickedFile.size_bytes)}</span>
        <button
          type="button"
          class="take-text-btn"
          data-take-action
          disabled={phase === 'hashing' || phase === 'loading' || panelBusy}
          onclick={chooseFile}
        >
          Choose another…
        </button>
      </div>
    {/if}
  </div>

  <div class="take-body" bind:this={resultsList}>
    {#if phase === 'idle'}
      <div class="take-center">
        <Icon name="file" size={18} />
        <p class="take-heading">Choose one file on this computer</p>
        <p class="take-detail">
          Matches exact saved files by fingerprint and shows the other files saved on the same post.
        </p>
        <div class="take-actions">
          <button
            type="button"
            class="take-primary"
            data-take-action
            bind:this={chooseFileBtn}
            onclick={chooseFile}
          >
            Choose one file
          </button>
        </div>
      </div>
    {:else if phase === 'hashing' || phase === 'loading'}
      <div class="take-center" role="status">
        <p class="take-heading">
          {phase === 'hashing' ? 'Fingerprinting file locally…' : `Checking ${hubName}…`}
        </p>
        <p class="take-detail">Only the fingerprint is sent. Your file stays on this computer.</p>
        <div class="take-actions">
          <button type="button" class="take-secondary" data-take-action onclick={cancelActiveOp}>
            Cancel
          </button>
        </div>
      </div>
    {:else if phase === 'error' && errorState}
      {@const timeoutCopy = errorState.kind === 'timeout' ? takeTimeoutCopy(hubName) : null}
      {@const canRetry = Boolean(pickedFile && (errorState.kind === 'timeout' || errorState.kind === 'offline' || errorState.kind === 'protocol'))}
      <div class="take-center" role="alert">
        <Icon name="alert-circle" size={18} />
        <p class="take-heading">{timeoutCopy ? timeoutCopy.heading : errorState.message}</p>
        {#if timeoutCopy}
          <p class="take-detail">{timeoutCopy.detail}</p>
        {:else if scopeMissing}
          <p class="take-detail">The scoped channel is no longer available. Search all channels to continue.</p>
        {/if}
        <div class="take-actions">
          {#if scopeMissing && pickedFile}
            <button type="button" class="take-primary" data-take-action onclick={searchAllChannels}>
              Search all channels
            </button>
          {:else if canRetry}
            <button type="button" class="take-primary" data-take-action onclick={retryLookup}>
              Try again
            </button>
          {/if}
          <button
            type="button"
            class={canRetry || (scopeMissing && pickedFile) ? 'take-secondary' : 'take-primary'}
            data-take-action
            onclick={chooseFile}
          >
            {pickedFile ? 'Choose another file' : 'Choose one file'}
          </button>
        </div>
      </div>
    {:else if phase === 'result' && lookup && resultCopy}
      {#if lookup.status === 'not_found'}
        <div class="take-center" role="status">
          <p class="take-heading">{resultCopy.heading}</p>
          <p class="take-detail">{resultCopy.detail}</p>
          <div class="take-actions">
            {#if resultCopy.showSearchAllChannels}
              <button type="button" class="take-primary" data-take-action onclick={searchAllChannels}>
                Search all channels
              </button>
            {/if}
            <button
              type="button"
              class={resultCopy.showSearchAllChannels ? 'take-secondary' : 'take-primary'}
              data-take-action
              onclick={chooseFile}
            >
              Choose another file
            </button>
          </div>
        </div>
      {:else if lookup.status === 'too_many_posts'}
        <div class="take-center" role="status">
          <p class="take-heading">{resultCopy.heading}</p>
          <p class="take-detail">{resultCopy.detail}</p>
          {#if resultCopy.suggestNarrowChannel && channels.length > 0}
            <div class="take-narrow">
              <select aria-label="Choose a channel" bind:value={narrowChannelId}>
                {#each channels as ch (ch.id)}
                  <option value={ch.id}>#{ch.slug} — {ch.name}</option>
                {/each}
              </select>
              <button type="button" class="take-primary" data-take-action onclick={searchNarrowChannel}>
                Search channel
              </button>
            </div>
          {/if}
          <div class="take-actions">
            <button type="button" class="take-secondary" data-take-action onclick={chooseFile}>
              Choose another file
            </button>
          </div>
        </div>
      {:else if lookup.status === 'too_many_companions'}
        <div class="take-section-head">
          <div>
            <h3>{resultCopy.heading}</h3>
            <p class="take-sub">{resultCopy.detail}</p>
          </div>
          <button type="button" class="take-text-btn" data-take-action onclick={chooseFile}>
            Choose another file
          </button>
        </div>
        {#if lookup.posts.length > 0}
          <div class="take-posts">
            {#each lookup.posts as post (post.item_id)}
              <div class="take-post-row">
                <div class="take-post-meta">
                  <span class="take-channel">#{post.channel_slug}</span>
                  <span class="take-post-time take-mono" title={formatTimeExact(post.created_at)}>
                    {formatRelativeDate(post.created_at)}
                  </span>
                  {#if post.matched.length > 0}
                    {@const matchedSummary = formatMatchedSummary(post)}
                    <span class="take-matched" title={matchedSummary}>
                      {matchedSummary}
                    </span>
                  {/if}
                </div>
                {#if post.snippet}
                  <p class="take-snippet">{post.snippet}</p>
                {/if}
                <div class="take-post-actions">
                  <button
                    type="button"
                    class="take-secondary"
                    data-take-action
                    disabled={!canJumpChannel}
                    aria-busy={jumpingItemId === post.item_id}
                    title={canJumpChannel ? 'Jump to post' : 'This session can’t open channels.'}
                    onclick={() => jumpToPost(post.item_id)}
                  >
                    <Icon name="app-window" size={13} />
                    <span>{canJumpChannel ? 'Jump to post' : 'Channel unavailable'}</span>
                  </button>
                  {#if !canJumpChannel}
                    <span class="take-cap-hint">This session can’t open channels.</span>
                  {/if}
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <div class="take-center" role="status">
            <p class="take-detail">Open the matching post in Quick Find to browse its files.</p>
          </div>
        {/if}
      {:else if lookup.status === 'no_companions'}
        <div class="take-section-head">
          <div>
            <h3>{resultCopy.heading}</h3>
            <p class="take-sub">{resultCopy.detail}</p>
          </div>
          {#if resultCopy.showSearchAllChannels}
            <button type="button" class="take-text-btn" data-take-action onclick={searchAllChannels}>
              Search all channels
            </button>
          {/if}
        </div>
        <div class="take-posts">
          {#each lookup.posts as post (post.item_id)}
            <div class="take-post-row">
              <div class="take-post-meta">
                <span class="take-channel">#{post.channel_slug}</span>
                <span class="take-post-time take-mono" title={formatTimeExact(post.created_at)}>
                  {formatRelativeDate(post.created_at)}
                </span>
                {#if post.matched.length > 0}
                  {@const matchedSummary = formatMatchedSummary(post)}
                  <span class="take-matched" title={matchedSummary}>
                    {matchedSummary}
                  </span>
                {/if}
              </div>
              {#if post.snippet}
                <p class="take-snippet">{post.snippet}</p>
              {/if}
              <div class="take-post-actions">
                <button
                  type="button"
                  class="take-secondary"
                  data-take-action
                  disabled={!canJumpChannel}
                  aria-busy={jumpingItemId === post.item_id}
                  title={canJumpChannel ? 'Jump to post' : 'This session can’t open channels.'}
                  onclick={() => jumpToPost(post.item_id)}
                >
                  <Icon name="app-window" size={13} />
                  <span>{canJumpChannel ? 'Jump to post' : 'Channel unavailable'}</span>
                </button>
                {#if !canJumpChannel}
                  <span class="take-cap-hint">This session can’t open channels.</span>
                {/if}
              </div>
            </div>
          {/each}
        </div>
      {:else if lookup.status === 'ok'}
        {#if hasEligibleWav}
          <div class="take-audition-bar" data-take-audition-bar>
            <span class="take-audition-label">
              <Icon name="waveform" size={14} />
              <span>Audition</span>
            </span>
            <label class="take-ms-field">
              <span>From</span>
              <input
                type="number"
                min="0"
                max="9999"
                step="1"
                data-audition-input
                aria-label="Audition start in milliseconds"
                bind:value={startMsInput}
              />
              <span class="take-unit">ms</span>
            </label>
            <label class="take-ms-field">
              <span>To</span>
              <input
                type="number"
                min="1"
                max="10000"
                step="1"
                data-audition-input
                aria-label="Audition end in milliseconds"
                bind:value={endMsInput}
              />
              <span class="take-unit">ms</span>
            </label>
            <button
              type="button"
              class="take-secondary take-compact"
              data-take-action
              disabled={!auditionActive && !focusedRowAuditionable}
              title={auditionActive
                ? 'Stop audition'
                : focusedRowAuditionable
                  ? 'Play audition window'
                  : 'Selected row is not an eligible WAV'}
              onclick={() => {
                if (auditionActive) audition.stop();
                else auditionWindowFocused();
              }}
            >
              <Icon name={auditionActive ? 'stop' : 'play'} size={12} />
              <span>{auditionActive ? 'Stop' : 'Play'}</span>
            </button>
            <span class="take-audition-status take-mono" role="status">
              {auditionStatus.message}
            </span>
          </div>
        {/if}

        <div class="take-section-head">
          <div class="take-section-title">
            <h3>{resultCopy.heading}</h3>
            <span class="take-mono">
              {flatCompanions.length} {flatCompanions.length === 1 ? 'file' : 'files'}
              {#if selectedKeys.size > 0} · {selectedKeys.size} selected{/if}
            </span>
          </div>
          <div class="take-section-controls">
            {#if flatCompanions.length > 1}
              <button type="button" class="take-text-btn" data-take-action onclick={toggleSelectAll}>
                {#if allSelected || (selectedKeys.size > 0 && flatCompanions.length > MAX_TAKE_PUBLISH_FILES)}
                  Clear selection
                {:else if flatCompanions.length > MAX_TAKE_PUBLISH_FILES}
                  Select first {MAX_TAKE_PUBLISH_FILES}
                {:else}
                  Select all
                {/if}
              </button>
            {/if}
          </div>
        </div>

        {#if !canReadContent}
          <div class="take-cap-banner" role="status">
            <Icon name="info" size={14} />
            <span>This session can’t download files.</span>
          </div>
        {/if}

        <div
          class="take-list"
          role="listbox"
          tabindex="0"
          aria-multiselectable="true"
          aria-label={resultCopy.heading}
          aria-activedescendant={activeDescendantId}
          aria-keyshortcuts="ArrowUp ArrowDown Home End Space X P J Enter"
          bind:this={listboxEl}
        >
          {#each lookup.posts as post, pIdx (post.item_id)}
            <div class="take-post-group">
              <div class="take-post-header">
                <div class="take-post-meta">
                  <span class="take-channel">#{post.channel_slug}</span>
                  <span class="take-post-time take-mono" title={formatTimeExact(post.created_at)}>
                    {formatRelativeDate(post.created_at)}
                  </span>
                  {#if post.matched.length > 0 && Math.max(post.matched_count ?? post.matched.length, post.matched.length) > 1}
                    {@const matchedSummary = formatMatchedSummary(post)}
                    <span class="take-matched-count take-mono" title={matchedSummary}>
                      {matchedSummary}
                    </span>
                  {/if}
                  {#if post.snippet}
                    <span class="take-snippet-inline" title={post.snippet}>{post.snippet}</span>
                  {/if}
                </div>
                <button
                  type="button"
                  class="take-text-btn take-jump-btn"
                  data-take-action
                  tabindex="-1"
                  disabled={!canJumpChannel}
                  aria-busy={jumpingItemId === post.item_id}
                  title={canJumpChannel ? 'Jump to post (J)' : 'This session can’t open channels.'}
                  onclick={() => jumpToPost(post.item_id)}
                >
                  <Icon name="app-window" size={13} />
                  <span>{canJumpChannel ? 'Jump to post' : 'Can’t open channels'}</span>
                </button>
              </div>

              {#each post.companions as att, cIdx (`${post.item_id}:${att.id}`)}
                {@const rowKey = `${post.item_id}:${att.id}`}
                {@const flatIdx = flatCompanions.findIndex((r) => r.postIndex === pIdx && r.companionIndex === cIdx)}
                {@const checked = selectedKeys.has(rowKey)}
                {@const isFocused = focusedIndex === flatIdx}
                {@const eligible = hasEligibleWav && isEligibleWavCandidate(att, demotedAuditionIds)}
                {@const isActive = isRowAuditionActive(att.id)}
                <div
                  id={`take-row-${flatIdx}`}
                  class="take-row"
                  class:focused={isFocused}
                  class:checked
                  role="option"
                  aria-selected={checked}
                  data-focused={isFocused ? 'true' : undefined}
                  data-take-row={flatIdx}
                  tabindex="-1"
                  onclick={() => {
                    (listboxEl ?? panelRoot)?.focus({ preventScroll: true });
                    focusRow(flatIdx, false);
                  }}
                  onkeydown={() => {}}
                >
                  <button
                    type="button"
                    class="take-check"
                    class:checked
                    data-take-action
                    tabindex="-1"
                    role="checkbox"
                    aria-checked={checked}
                    aria-label={`Select ${att.filename}`}
                    onclick={(e) => {
                      e.stopPropagation();
                      (listboxEl ?? panelRoot)?.focus({ preventScroll: true });
                      focusRow(flatIdx, false);
                      toggleRowSelected(rowKey);
                    }}
                  >
                    {#if checked}<Icon name="check" size={11} strokeWidth={2.2} />{/if}
                  </button>
                  <Icon name={attachmentIcon(att)} size={14} />
                  <span class="take-filename" title={att.filename}>{att.filename}</span>
                  <span class="take-meta take-mono">
                    {#if att.duration_ms}<span>{formatMediaLength(att.duration_ms)}</span>{/if}
                    <span>{formatBytes(att.size)}</span>
                  </span>
                  {#if eligible}
                    <button
                      type="button"
                      class="take-play-btn"
                      data-take-action
                      tabindex="-1"
                      aria-label={isActive ? `Stop ${att.filename}` : `Play ${att.filename}`}
                      title={isActive ? 'Stop playback (Space / P)' : 'Play full file (Space / P)'}
                      onpointerdown={(e) => e.stopPropagation()}
                      onclick={(e) => {
                        e.stopPropagation();
                        (listboxEl ?? panelRoot)?.focus({ preventScroll: true });
                        handleRowPlayClick(flatIdx, att);
                      }}
                    >
                      <Icon name={isActive ? 'stop' : 'play'} size={12} />
                    </button>
                  {/if}
                </div>
              {/each}
            </div>
          {/each}
        </div>
      {/if}
    {:else if phase === 'publishing'}
      <div class="take-center" role="status">
        <p class="take-heading">
          {commitStarted
            ? 'Finishing save…'
            : cancellingPublish
              ? 'Cancelling…'
              : native
                ? `Verifying and putting ${publishingCount} ${publishingCount === 1 ? 'original' : 'originals'}…`
                : `Checking ${publishingCount} ${publishingCount === 1 ? 'original' : 'originals'}…`}
        </p>
        <p class="take-detail">
          {commitStarted
            ? 'Files are already being placed in your folder. Waiting for the final result.'
            : cancellingPublish
              ? 'Waiting for the current step to stop cleanly.'
              : 'Checking original hashes before handoff.'}
        </p>
        <div class="take-actions">
          <button
            type="button"
            class="take-secondary"
            data-take-action
            disabled={cancellingPublish || commitStarted}
            onclick={cancelActivePublish}
          >
            {commitStarted ? 'Finishing…' : cancellingPublish ? 'Cancelling…' : 'Cancel'}
          </button>
        </div>
      </div>
    {:else if phase === 'done'}
      <div class="take-center" role="status">
        {#if native && publishResult}
          {@const isPartial = publishResult.status === 'partial'}
          {@const canReveal = publishResult.written_paths.length > 0}
          {@const msgDiag = splitTakeDiagnosticMessage(publishResult.message)}
          {@const warnDiag = splitTakeDiagnosticMessage(publishResult.warning)}
          {@const techDetails = [msgDiag.detail, warnDiag.detail].filter((d): d is string => Boolean(d))}
          {@const hasWarning =
            publishResult.status === 'ok_with_warning' ||
            Boolean(warnDiag.summary) ||
            (!canReveal && publishResult.count > 0)}
          <Icon name={isPartial ? 'alert-circle' : 'check-circle'} size={20} />
          <p class="take-heading">
            {#if isPartial}
              {#if publishResult.count > 0}
                Put {publishResult.count} {publishResult.count === 1 ? 'original' : 'originals'} in
                <span class="take-folder-pre">{chosenFolder?.display_name || publishResult.target_dir}</span>
                before stopping
              {:else}
                Stopped before placing originals in
                <span class="take-folder-pre">{chosenFolder?.display_name || publishResult.target_dir}</span>
              {/if}
            {:else}
              Put {publishResult.count} {publishResult.count === 1 ? 'original' : 'originals'} in
              <span class="take-folder-pre">{chosenFolder?.display_name || publishResult.target_dir}</span>
            {/if}
          </p>
          {#if isPartial || hasWarning}
            <div class="take-warning-box" role="alert">
              <Icon name="alert-circle" size={14} />
              <div class="take-warning-lines">
                {#if msgDiag.summary}
                  <p>{msgDiag.summary}</p>
                {:else if !canReveal && publishResult.count > 0}
                  <p>The chosen folder moved while saving, so reveal is unavailable for these files.</p>
                {/if}
                {#if publishResult.failed_name && (!msgDiag.summary || !msgDiag.summary.includes(publishResult.failed_name))}
                  <p>Stopped at <span class="take-mono">{publishResult.failed_name}</span>.</p>
                {/if}
                {#if warnDiag.summary}
                  <p>{warnDiag.summary}</p>
                {/if}
                {#if techDetails.length > 0}
                  <details class="take-tech-details">
                    <summary>Technical details</summary>
                    {#each techDetails as line, idx (idx)}
                      <p class="take-mono">{line}</p>
                    {/each}
                  </details>
                {/if}
              </div>
            </div>
          {/if}
          {#if doneNames.length > 0}
            {#if isPartial || !canReveal}
              <p class="take-detail">Placed files kept on disk:</p>
            {/if}
            <ul class="take-done-list take-mono">
              {#each doneNames as name, idx (idx)}
                <li>{name}</li>
              {/each}
            </ul>
          {/if}
          <div class="take-actions">
            {#if canReveal}
              <button type="button" class="take-primary" data-take-action onclick={revealPublished}>
                <Icon name="folder-open" size={14} />
                <span>{revealLabel}</span>
              </button>
            {/if}
            {#if isPartial}
              <button type="button" class="take-secondary" data-take-action onclick={returnToResultsAfterPartial}>
                Back to results
              </button>
            {/if}
            <button
              type="button"
              class={canReveal ? 'take-secondary' : 'take-primary'}
              data-take-action
              onclick={handleBack}
            >
              Done
            </button>
          </div>
        {:else}
          <Icon name="check-circle" size={20} />
          <p class="take-heading">
            {#if browserQueuedCount > 0}
              Requesting downloads ({browserRequestedCount} of {browserOriginals.length})…
            {:else if browserOriginals.length === 1}
              Checked 1 original · download requested
            {:else if browserStoppedAny}
              Checked {browserOriginals.length} originals · {browserRequestedCount} requested, remaining stopped
            {:else}
              Checked {browserOriginals.length} originals · downloads requested
            {/if}
          </p>
          <p class="take-detail">
            Every file matched its saved fingerprint before handoff. Your browser handles saving to disk — use any Save link below to retry before closing.
          </p>
          <ul class="take-browser-done-list">
            {#each browserOriginals as item, idx (item.key)}
              {@const requested = item.status === 'requested' || item.status === 'manual_requested'}
              <li class="take-browser-done-row">
                <span class="take-filename take-mono" title={item.plannedName}>{item.plannedName}</span>
                <span class="take-mono take-meta">{formatBytes(item.size)}</span>
                <span class="take-browser-status">
                  {item.status === 'queued'
                    ? 'Queued'
                    : requested
                      ? 'Requested'
                      : item.status === 'stopped'
                        ? 'Stopped'
                        : 'Not started'}
                </span>
                <a
                  class="take-text-btn"
                  href={item.blobUrl}
                  download={item.plannedName}
                  rel="noopener"
                  onclick={() => markBrowserDownloadManual(idx)}
                >
                  <Icon name="download" size={12} />
                  <span>{requested ? 'Save again' : 'Save'}</span>
                </a>
              </li>
            {/each}
          </ul>
          <div class="take-actions">
            {#if browserQueuedCount > 0}
              <button
                type="button"
                class="take-secondary"
                data-take-action
                onclick={stopRemainingBrowserDownloads}
              >
                Stop remaining ({browserQueuedCount})
              </button>
            {/if}
            <button
              type="button"
              class="take-primary"
              data-take-action
              disabled={browserBusy}
              onclick={handleBack}
            >
              Done
            </button>
          </div>
        {/if}
      </div>
    {/if}
  </div>

  {#if inlineError}
    <div class="take-inline-error" role="alert">
      <Icon name="alert-circle" size={14} />
      <span>{inlineError}</span>
    </div>
  {/if}

  {#if phase === 'result' && lookup?.status === 'ok'}
    {#if targetRows.length > 0 && canReadContent}
      <div class="take-destination">
        <div class="take-dest-files">
          <span class="take-dest-label">{native ? 'Destination files' : 'Download names'}</span>
          <span class="take-dest-names take-mono" title={plannedNames.join(', ')}>
            {plannedNames.join(', ')}
          </span>
        </div>
        {#if native}
          <div class="take-dest-folder">
            <span class="take-dest-label">Folder</span>
            {#if chosenFolder}
              <span class="take-folder-pre" title={chosenFolder.path}>{chosenFolder.display_name}</span>
              <button type="button" class="take-text-btn" data-take-action onclick={chooseFolder}>
                Change…
              </button>
            {:else}
              <button type="button" class="take-secondary take-compact" data-take-action onclick={chooseFolder}>
                <Icon name="folder-open" size={13} />
                <span>Choose folder…</span>
              </button>
            {/if}
          </div>
        {/if}
      </div>
    {/if}

    <footer class="take-footer">
      <span class="take-keys">
        <kbd class="take-kbd-icons" aria-label="Up and Down arrows">
          <Icon name="chevron-up" size={11} />
          <Icon name="chevron-down" size={11} />
        </kbd>
        <span>{hasEligibleWav ? 'Audition' : 'Move'}</span>
        <kbd>Space</kbd>
        <span>{focusedRowAuditionable ? 'Full' : 'Select'}</span>
        {#if focusedRowAuditionable}
          <kbd>X</kbd>
          <span>Select</span>
        {/if}
        {#if canJumpChannel}
          <kbd>J</kbd>
          <span>Jump</span>
        {/if}
        <kbd>Esc</kbd>
        <span>Back</span>
      </span>
      <button
        type="button"
        class="take-primary"
        data-take-action
        disabled={!canReadContent || targetRows.length === 0 || (native && !chosenFolder) || Boolean(selectionLimitError) || Boolean(browserBatchLimitError)}
        onclick={publishOriginals}
      >
        {native
          ? formatPutButtonLabel(targetRows.length)
          : formatBrowserDownloadLabel(targetRows.length)}
      </button>
    </footer>
  {/if}
</div>

<style>
  .take-panel {
    display: flex;
    flex-direction: column;
    flex: 1;
    min-height: 0;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    outline: none;
  }
  .take-header {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 9px 12px;
    border-bottom: 1px solid var(--border-hairline);
    flex-shrink: 0;
  }
  .take-title-group {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1;
    min-width: 0;
  }
  .take-title {
    font-size: 13.5px;
    font-weight: 500;
    letter-spacing: -0.01em;
    color: var(--ink-primary);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .take-scope {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 2px 6px;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 11.5px;
    white-space: nowrap;
  }
  .take-scope-clear {
    display: inline-flex;
    align-items: center;
    padding: 2px;
    border-radius: var(--radius-micro);
    color: var(--ink-muted);
    cursor: pointer;
  }
  .take-scope-clear:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .take-back,
  .take-esc {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 28px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    font-size: 12.5px;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 120ms ease, color 120ms ease;
  }
  .take-back:hover:not(:disabled),
  .take-esc:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .take-back:disabled,
  .take-esc:disabled,
  .take-scope-clear:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .take-disclosure {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    padding: 6px 14px;
    background: var(--bg-frame);
    border-bottom: 1px solid var(--border-hairline);
    font-size: 11.5px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }
  .take-privacy {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  }
  .take-seed {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    color: var(--ink-secondary);
  }
  .take-seed-name {
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--ink-primary);
    font-weight: 500;
  }
  .take-body {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .take-center {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    text-align: center;
    gap: 8px;
    padding: 44px 24px;
    min-height: 260px;
    color: var(--ink-secondary);
  }
  .take-heading {
    font-size: 14px;
    font-weight: 500;
    color: var(--ink-primary);
    letter-spacing: -0.01em;
  }
  .take-detail {
    max-width: 440px;
    font-size: 12.5px;
    line-height: 1.5;
    color: var(--ink-muted);
  }
  .take-actions {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    margin-top: 8px;
    flex-wrap: wrap;
  }
  .take-narrow {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-top: 6px;
    flex-wrap: wrap;
    justify-content: center;
  }
  .take-narrow select {
    height: 30px;
    padding: 0 8px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-control);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font-size: 12.5px;
  }
  .take-primary,
  .take-secondary {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 30px;
    padding: 0 12px;
    border-radius: var(--radius-control);
    font-size: 12.5px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 120ms ease, color 120ms ease, border-color 120ms ease;
  }
  .take-primary {
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
  }
  .take-primary:hover:not(:disabled) {
    background: var(--action-primary-hover);
  }
  .take-primary:disabled,
  .take-secondary:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .take-secondary {
    background: var(--bg-subtle);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
  }
  .take-secondary:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }
  .take-compact {
    height: 26px;
    padding: 0 8px;
    font-size: 12px;
  }
  .take-text-btn {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 3px 6px;
    border-radius: var(--radius-control);
    font-size: 12px;
    color: var(--accent);
    text-decoration: none;
    cursor: pointer;
    transition: background-color 120ms ease;
  }
  .take-text-btn:hover:not(:disabled) {
    background: var(--accent-soft);
  }
  .take-text-btn:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  .take-cap-banner {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
  }
  .take-cap-hint {
    font-size: 11.5px;
    color: var(--ink-muted);
  }
  .take-audition-bar {
    display: flex;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
    padding: 7px 14px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    font-size: 12px;
    color: var(--ink-secondary);
  }
  .take-audition-label {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-weight: 500;
    color: var(--ink-primary);
  }
  .take-ms-field {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
    color: var(--ink-secondary);
  }
  .take-ms-field input {
    width: 68px;
    height: 24px;
    padding: 0 6px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-micro);
    background: var(--bg-canvas);
    color: var(--ink-primary);
    font: 12px var(--font-mono);
    font-variant-numeric: tabular-nums;
  }
  .take-ms-field input:focus {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
  .take-unit {
    color: var(--ink-muted);
    font: 11px var(--font-mono);
  }
  .take-audition-status {
    margin-left: auto;
    color: var(--ink-muted);
    font-size: 11.5px;
  }
  .take-section-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 14px 6px;
    border-bottom: 1px solid var(--border-hairline);
  }
  .take-section-title {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .take-section-head h3 {
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
  }
  .take-sub {
    margin-top: 2px;
    font-size: 12px;
    color: var(--ink-muted);
  }
  .take-posts {
    display: flex;
    flex-direction: column;
  }
  .take-post-row {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--border-hairline);
  }
  .take-post-actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .take-post-group {
    border-bottom: 1px solid var(--border-hairline);
  }
  .take-post-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 6px 14px;
    background: var(--bg-frame);
    border-bottom: 1px solid var(--border-hairline);
  }
  .take-post-meta {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: 1 1 0;
    min-width: 0;
    overflow: hidden;
    font-size: 11.5px;
    color: var(--ink-muted);
  }
  .take-channel {
    font-weight: 500;
    color: var(--ink-secondary);
    white-space: nowrap;
    flex-shrink: 0;
  }
  .take-post-time {
    white-space: nowrap;
    flex-shrink: 0;
  }
  .take-matched-count {
    white-space: nowrap;
    flex-shrink: 1;
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    color: var(--ink-secondary);
  }
  .take-matched,
  .take-snippet-inline {
    flex: 1 1 0;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--ink-muted);
  }
  .take-jump-btn {
    white-space: nowrap;
    flex-shrink: 0;
  }
  .take-snippet {
    font-size: 12.5px;
    color: var(--ink-secondary);
    line-height: 1.45;
  }
  .take-row {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 7px 14px;
    font-size: 13px;
    color: var(--ink-secondary);
    border-bottom: 1px solid var(--border-hairline);
    cursor: pointer;
    user-select: none;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .take-row:last-child {
    border-bottom: 0;
  }
  .take-row:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .take-row.focused {
    background: var(--bg-selected);
    color: var(--ink-primary);
  }
  .take-check {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    border-radius: var(--radius-micro);
    border: 1.5px solid var(--ink-muted);
    background: var(--bg-canvas);
    color: var(--accent-fg);
    flex-shrink: 0;
    cursor: pointer;
    transition: border-color 100ms ease, background-color 100ms ease;
  }
  .take-check:hover {
    border-color: var(--ink-primary);
  }
  .take-check.checked {
    background: var(--accent);
    border-color: var(--accent);
  }
  .take-filename {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--ink-primary);
  }
  .take-meta {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    flex-shrink: 0;
    color: var(--ink-muted);
    font-size: 11.5px;
  }
  .take-play-btn {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 24px;
    height: 24px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    flex-shrink: 0;
    cursor: pointer;
  }
  .take-play-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .take-inline-error {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 7px 14px;
    border-top: 1px solid var(--border-hairline);
    background: var(--status-danger-soft);
    color: var(--status-danger-ink);
    font-size: 12px;
    flex-shrink: 0;
  }
  .take-warning-box {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    max-width: 520px;
    padding: 8px 12px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-control);
    background: var(--status-warn-soft);
    color: var(--status-warn-ink);
    font-size: 12px;
    line-height: 1.45;
    text-align: left;
  }
  .take-warning-lines {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }
  .take-tech-details {
    margin-top: 2px;
    font-size: 11.5px;
    color: var(--ink-secondary);
  }
  .take-tech-details summary {
    cursor: pointer;
    user-select: none;
    color: var(--status-warn-ink);
  }
  .take-tech-details p {
    margin-top: 4px;
    overflow-wrap: anywhere;
  }
  .take-destination {
    display: flex;
    flex-direction: column;
    gap: 6px;
    padding: 8px 14px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    font-size: 12px;
    flex-shrink: 0;
  }
  .take-dest-files,
  .take-dest-folder {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .take-dest-label {
    color: var(--ink-muted);
    white-space: nowrap;
    flex-shrink: 0;
  }
  .take-dest-names {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    color: var(--ink-primary);
    min-width: 0;
  }
  .take-folder-pre {
    white-space: pre;
    font-family: var(--font-mono);
    font-size: 12px;
    color: var(--ink-primary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-micro);
    padding: 1px 6px;
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .take-done-list {
    list-style: none;
    padding: 0;
    margin: 4px 0 0;
    max-height: 140px;
    overflow-y: auto;
    font-size: 12px;
    color: var(--ink-secondary);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .take-browser-done-list {
    list-style: none;
    padding: 0;
    margin: 6px 0 0;
    width: min(520px, 100%);
    max-height: 180px;
    overflow-y: auto;
    border-top: 1px solid var(--border-hairline);
    text-align: left;
  }
  .take-browser-done-row {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 6px 4px;
    border-bottom: 1px solid var(--border-hairline);
    font-size: 12px;
  }
  .take-browser-status {
    font-size: 11px;
    color: var(--ink-muted);
    white-space: nowrap;
  }
  .take-footer {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 7px 12px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-frame);
    flex-shrink: 0;
  }
  .take-keys {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
    color: var(--ink-muted);
  }
  .take-kbd-icons {
    display: inline-flex;
    align-items: center;
    gap: 1px;
  }
  .take-mono,
  kbd {
    font-family: var(--font-mono);
    font-variant-numeric: tabular-nums;
  }
  kbd {
    font-size: 11px;
    color: var(--ink-secondary);
  }
  .take-list:focus:not(:focus-visible) {
    outline: none;
  }
  .take-list:focus-visible,
  button:focus-visible,
  a:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
</style>
