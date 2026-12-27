<script lang="ts">
  import { stripFade } from '../lib/stripFade';
  import { preserveSuffix } from '../lib/filename';
  import { onDestroy, onMount } from 'svelte';
  import { loadSavedTheme, paintTheme } from '../lib/theme';
  import { autofocus, overlayDrag } from '../lib/focus';
  import type { Channel, ChannelMergedEvent, ChannelRedirects, Item, QueuedDrop } from '../lib/types';
  import { fetchBootstrap, getEffectiveHubUrl, HttpError, setAuthToken, setHubBaseUrl, watchChannelUpdates } from '../lib/api';
  import { channelIndex, channelLabel, mergeChannelRedirects, permanentDestination } from '../lib/channels';
  import {
    deletedCaptureMessage,
    failedDrop,
    quickCapturePost,
    quickCaptureRecovery,
    saveCaptures,
    sendDrop,
    unavailableDestination,
    type QuickCaptureDraft
  } from '../lib/capture';
  import {
    canRetryDrop,
    duringUpload,
    getStoredLibraryId,
    listOfflineDrops,
    outboxSignal,
    protectOutbox,
    withOutboxLock
  } from '../lib/offline';
  import {
    activatePickerOption,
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
    updatePickerQuery,
    type QuickCapturePickerState,
    type TrackedSyncEntry
  } from '../lib/quickCapture';
  import { fileExtension, formatBytes } from '../lib/format';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import {
    altArrowStep,
    consumeCaptureEnter,
    formatComboDisplay,
    isCompositionKey,
    isEditing,
    isMacPlatform,
    loadSavedHotkeys,
    mergeHotkeys,
    preventRepeatedEnter,
    type HotkeyMap
  } from '../lib/hotkeys';
  import {
    getHubConfig, hideQuickCapture, isTauri, listenTauriEvent, notifyQuickCapture,
    shouldIgnoreFileDrop, showSavedItem, subscribeNativeOutboundDragEvents
  } from '../lib/native';
  import Icon from './Icon.svelte';

  let channels = $state.raw<Channel[]>([]);
  let channelRedirects = $state.raw<ChannelRedirects | undefined>(undefined);
  let channelHub: string | undefined;
  let libraryId = $state(getStoredLibraryId());
  let held = $state.raw<QuickCaptureDraft>();
  let deferred = $state.raw<QuickCaptureDraft[]>([]);
  const previous = $derived(deferred.find(draft => !draft.library || draft.library === libraryId));
  let selectedId = $state('');
  const selected = $derived(channels.find((c) => c.id === selectedId));
  let body = $state('');
  let stagedFiles = $state<File[]>([]);
  let previews = $state<Map<File, string>>(new Map());
  let sending = $state(false);
  let errorMsg = $state<string | null>(null);
  let waiting = $state(false);
  let syncStatusOwned = $state(false);
  let postedFlash = $state.raw<Item>();
  let syncFlash = $state<string | null>(null);
  let flashTimer: ReturnType<typeof setTimeout> | undefined;
  let syncFlashTimer: ReturnType<typeof setTimeout> | undefined;
  let autoFlushTimer: ReturnType<typeof setTimeout> | undefined;
  let uploadingPollTimer: ReturnType<typeof setInterval> | undefined;
  let outboxDrops = $state.raw<QueuedDrop[]>([]);
  let trackedSync = $state.raw<TrackedSyncEntry[]>([]);
  let flushingOutbox = $state(false);
  let outboxSeq = 0;
  let outboxChangedWhileSending = false;
  let hubReady: Promise<void> | undefined;
  let refreshId = 0;
  let textareaEl: HTMLTextAreaElement | undefined = $state();
  let fileInput: HTMLInputElement | undefined = $state();
  let dragOver = $state(false);

  let hotkeys = $state<HotkeyMap>(loadSavedHotkeys());
  let pickerOpen = $state(false);
  let pickerQuery = $state('');
  let pickerState = $state<QuickCapturePickerState>({ activeId: null, notice: null, lostActive: false });
  let pickerInputEl: HTMLInputElement | undefined = $state();
  let pickerListEl: HTMLDivElement | undefined = $state();

  const pickerListboxId = 'qc-channel-listbox';
  const pickerNoticeId = 'qc-channel-notice';
  const inTauri = isTauri();
  const channelHotkey = $derived(hotkeys.quick_capture_channel);
  const filteredChannels = $derived(filterQuickCaptureChannels(channels, pickerQuery));
  const activeChannel = $derived(resolvePickerCommit(filteredChannels, pickerState.activeId));
  const activeOptionId = $derived(activeChannel ? channelOptionId(activeChannel.id) : undefined);
  const outboxSummary = $derived(describeQuickCaptureOutbox(outboxDrops, held?.id));

  function clearSyncFlash() {
    clearTimeout(syncFlashTimer);
    syncFlashTimer = undefined;
    syncFlash = null;
  }

  function showSyncFlash(message: string) {
    clearSyncFlash();
    syncFlash = message;
    syncFlashTimer = setTimeout(() => {
      syncFlash = null;
      syncFlashTimer = undefined;
    }, 5000);
  }

  function setStatusError(msg: string | null, opts: { waiting?: boolean; ownedBySync?: boolean } = {}) {
    errorMsg = msg;
    waiting = Boolean(msg && opts.waiting);
    syncStatusOwned = Boolean(msg && opts.ownedBySync);
    if (msg) clearSyncFlash();
  }

  function cancelAutoFlush() {
    clearTimeout(autoFlushTimer);
    autoFlushTimer = undefined;
  }

  function syncUploadingPoll(hasExternalUploading: boolean) {
    if (hasExternalUploading && !uploadingPollTimer) {
      uploadingPollTimer = setInterval(() => {
        void reconcileOutbox();
      }, 1500);
    } else if (!hasExternalUploading && uploadingPollTimer) {
      clearInterval(uploadingPollTimer);
      uploadingPollTimer = undefined;
    }
  }

  function replaceChannels(next: Channel[], merged?: ChannelMergedEvent) {
    const prevChannels = channels;
    if (merged) channelRedirects = mergeChannelRedirects(channelRedirects, merged);
    const index = channelIndex(next, prevChannels, channelRedirects);
    channels = next;
    if (held) {
      const remappedHeld = index.resolve(held.channel);
      if (remappedHeld && remappedHeld.id !== held.channel) held = { ...held, channel: remappedHeld.id };
    }
    if (outboxDrops.length) {
      const mappedDrops = outboxDrops.map(index.drop);
      if (mappedDrops.some((d, i) => d !== outboxDrops[i])) outboxDrops = mappedDrops;
    }
    if (trackedSync.length) {
      trackedSync = trackedSync.map((entry) => {
        const resolved = index.resolve(entry.channelId, entry.channelSlug);
        if (!resolved) return entry;
        if (resolved.id === entry.channelId && resolved.slug === entry.channelSlug && resolved.name === entry.channelName) {
          return entry;
        }
        return { ...entry, channelId: resolved.id, channelSlug: resolved.slug, channelName: resolved.name };
      });
    }
    if (!selected) {
      if (selectedId) {
        const remapped = index.resolve(selectedId);
        if (remapped) {
          selectedId = remapped.id;
          if (!syncStatusOwned) setStatusError(null);
        } else if (body || stagedFiles.length || sending) {
          setStatusError('Choose an available channel');
        } else {
          selectedId = permanentDestination(channels)?.id ?? '';
        }
      } else {
        selectedId = permanentDestination(channels)?.id ?? '';
      }
    }
    if (pickerOpen) {
      pickerState = reconcilePickerChannels({
        prevChannels,
        nextChannels: next,
        query: pickerQuery,
        selectedId,
        state: pickerState
      }).state;
    }
  }

  $effect(() => {
    const current = new Set(stagedFiles);
    let changed = false;
    const next = new Map(previews);

    for (const [f, url] of next.entries()) {
      if (!current.has(f)) {
        URL.revokeObjectURL(url);
        next.delete(f);
        changed = true;
      }
    }

    for (const f of stagedFiles) {
      if (!next.has(f) && f.type.startsWith('image/')) {
        next.set(f, URL.createObjectURL(f));
        changed = true;
      }
    }

    if (changed) previews = next;
  });

  onDestroy(() => {
    clearTimeout(flashTimer);
    clearSyncFlash();
    cancelAutoFlush();
    if (uploadingPollTimer) clearInterval(uploadingPollTimer);
    for (const url of previews.values()) URL.revokeObjectURL(url);
  });

  function focusInput() {
    if (!pickerOpen) textareaEl?.focus();
  }

  function openPicker() {
    pickerQuery = '';
    pickerState = openQuickCapturePicker(channels, selectedId);
    pickerOpen = true;
  }

  $effect(() => {
    if (!pickerOpen || !activeOptionId || !pickerListEl) return;
    const opt = document.getElementById(activeOptionId);
    if (opt && pickerListEl.contains(opt)) {
      opt.scrollIntoView({ block: 'nearest' });
    }
  });

  function closePicker(refocusTextarea = true) {
    pickerOpen = false;
    pickerQuery = '';
    pickerState = { activeId: null, notice: null, lostActive: false };
    if (refocusTextarea) focusInput();
  }

  function handlePickerInput() {
    pickerState = updatePickerQuery(channels, pickerQuery).state;
  }

  function activateOption(channelId: string) {
    if (pickerState.activeId === channelId && !pickerState.notice) return;
    pickerState = activatePickerOption(channelId);
  }

  function pickChannel(id: string) {
    selectedId = id;
    if (!syncStatusOwned) setStatusError(null);
    closePicker(true);
  }

  function cycleChannel(delta: number) {
    if (!channels.length) return;
    const cur = channels.findIndex((c) => c.id === selectedId);
    const next = (Math.max(0, cur) + delta + channels.length) % channels.length;
    pickChannel(channels[next].id);
  }

  function addFiles(list: FileList | File[]) {
    const incoming = Array.from(list);
    if (incoming.length > 0) {
      stagedFiles = [...stagedFiles, ...incoming];
      focusInput();
    }
  }

  function removeFile(idx: number) {
    stagedFiles = stagedFiles.filter((_, i) => i !== idx);
    focusInput();
  }

  function currentDraft(): QuickCaptureDraft {
    return { ...held, library: held?.library ?? libraryId, channel: selectedId, body, files: [...stagedFiles] };
  }

  function restoreDraft(draft: QuickCaptureDraft) {
    held = draft;
    selectedId = draft.channel;
    body = draft.body;
    stagedFiles = draft.files;
    waiting = false;
    syncStatusOwned = false;
  }

  function resumePrevious() {
    if (!previous || sending || body || stagedFiles.length) return;
    const draft = previous;
    deferred = deferred.filter(entry => entry !== draft);
    restoreDraft(draft);
    setStatusError('Check the destination and retry');
    postedFlash = undefined;
    focusInput();
  }

  async function reconcileOutbox(opts: { flushIfOnline?: boolean; flushDelayMs?: number } = {}) {
    const seq = ++outboxSeq;
    const libs = new Set<string | null>([libraryId]);
    for (const entry of trackedSync) libs.add(entry.libraryId);

    const dropsByLibrary = new Map<string | null, QueuedDrop[]>();
    const index = channelIndex(channels, [], channelRedirects);
    for (const lib of libs) {
      const raw = await listOfflineDrops(lib);
      dropsByLibrary.set(lib, raw.map(index.drop));
    }
    if (seq !== outboxSeq) return;

    const currentDrops = dropsByLibrary.get(libraryId) ?? [];
    outboxDrops = currentDrops;

    if (trackedSync.length > 0) {
      const reconciled = reconcileTrackedSync(trackedSync, dropsByLibrary);
      trackedSync = reconciled.next;

      if (reconciled.pendingCount > 0) {
        if (syncStatusOwned) {
          setStatusError('Waiting to sync', { waiting: true, ownedBySync: true });
        }
      } else if (reconciled.failed.length > 0 && reconciled.failedDrop) {
        if (syncStatusOwned || (!errorMsg && !postedFlash)) {
          setStatusError(failedSyncStatusText(reconciled.failedDrop), { waiting: false, ownedBySync: true });
        }
      } else if (reconciled.completed.length > 0) {
        if (syncStatusOwned) {
          setStatusError(null);
          if (!sending && !postedFlash && !body && !stagedFiles.length) {
            showSyncFlash(formatSyncedConfirmation(reconciled.completed, channels));
          }
        }
      } else if (reconciled.clearedWithoutConfirm) {
        if (syncStatusOwned) setStatusError(null);
      }
    }

    const hasExternalUploading = !flushingOutbox && currentDrops.some((d) => Boolean(d.uploading));
    syncUploadingPoll(hasExternalUploading);

    if (
      opts.flushIfOnline &&
      !flushingOutbox &&
      (typeof navigator === 'undefined' || navigator.onLine !== false) &&
      currentDrops.some((d) => d.id !== held?.id && canRetryDrop(d, false))
    ) {
      scheduleAutoFlush(opts.flushDelayMs ?? 300);
    }
  }

  function scheduleAutoFlush(delayMs = 300) {
    cancelAutoFlush();
    if (delayMs <= 0) {
      void flushQuickCaptureOutbox();
      return;
    }
    autoFlushTimer = setTimeout(() => {
      autoFlushTimer = undefined;
      void flushQuickCaptureOutbox();
    }, delayMs);
  }

  async function flushQuickCaptureOutbox(opts: { includeFailed?: boolean } = {}) {
    cancelAutoFlush();
    if (flushingOutbox) return;
    if (typeof navigator !== 'undefined' && navigator.onLine === false && !opts.includeFailed) return;

    if (!channels.length || channelHub !== getEffectiveHubUrl() || !libraryId) {
      try {
        let ready: Promise<void>;
        do {
          ready = hubReady ??= refreshHubAndChannels();
          await ready;
        } while (hubReady && ready !== hubReady);
      } catch {
        return;
      }
    }
    const library = libraryId;
    if (!library || !channels.length || channelHub !== getEffectiveHubUrl()) return;

    flushingOutbox = true;
    const posted: Item[] = [];
    try {
      await withOutboxLock(library, async () => {
        const isCurrent = () => libraryId === library && channelHub === getEffectiveHubUrl();
        const currentIndex = channelIndex(channels, [], channelRedirects);
        const queued = (await listOfflineDrops(library)).map(currentIndex.drop);
        if (!isCurrent()) return;
        outboxDrops = queued;
        const candidates = queued.filter((drop) => drop.id !== held?.id && canRetryDrop(drop, opts.includeFailed));
        if (candidates.length === 0) return;

        for (const drop of candidates) {
          if (!isCurrent()) return;
          const resolved = currentIndex.resolve(drop.channelId, drop.channelSlug);
          try {
            if (!resolved && !drop.sentItemId) {
              throw new HttpError(404, unavailableDestination);
            }
            const mapped = currentIndex.drop(drop);
            outboxDrops = outboxDrops.map((row) => (row.id === mapped.id ? { ...row, uploading: true } : row));
            const saved = await duringUpload([mapped.id], () => sendDrop(mapped, { isCurrent }));
            if (saved && isCurrent()) posted.push(saved);
          } catch (err) {
            if (err instanceof Error && err.message === 'This transfer is already saving.') continue;
            const failed = await failedDrop(drop, err);
            if (!isCurrent()) return;
            if (failed.state === 'queued' || failed.state === 'auth_required') break;
          }
        }
      });
    } finally {
      flushingOutbox = false;
      await reconcileOutbox();
      if (posted.length > 0 && !sending && !postedFlash && !syncFlash && !body && !stagedFiles.length && !errorMsg) {
        showSyncFlash(
          posted.length === 1
            ? 'Saved to ' + channelLabel(channels.find((c) => c.id === posted[0].channel_id) ?? posted[0].channel_slug)
            : `Saved ${posted.length} captures`
        );
      }
    }
  }

  async function submit() {
    if (sending) return;
    const draft = currentDraft();
    if (!draft.body.trim() && !draft.files.length) return;

    held = undefined;
    body = '';
    stagedFiles = [];
    focusInput();
    sending = true;
    outboxChangedWhileSending = false;
    postedFlash = undefined;
    clearSyncFlash();
    setStatusError(null);
    try {
      // Reopening the window can supersede a pending bootstrap.
      let ready: Promise<void>;
      do {
        ready = hubReady ??= refreshHubAndChannels();
        await ready;
      } while (hubReady && ready !== hubReady);
      if (channelHub !== getEffectiveHubUrl()) {
        hubReady = undefined;
        throw new Error('Reconnect to load channels and retry.');
      }
      const channel = draft.channel ? channels.find(c => c.id === draft.channel) : selected;
      if (!channel) throw new Error('Choose an available channel');
      const library = libraryId;
      if (!library) throw new Error('Reconnect to your library before saving.');

      // Replay earlier queued drops before a newer online post so it cannot bypass them.
      if ((typeof navigator === 'undefined' || navigator.onLine !== false) && !flushingOutbox) {
        const existing = await listOfflineDrops(library);
        if (existing.some((drop) => drop.id !== draft.id && canRetryDrop(drop, false))) {
          await flushQuickCaptureOutbox();
        }
      }

      const post = quickCapturePost(draft, library);
      draft.library = library;
      draft.channel = channel.id;
      const [result] = await saveCaptures({
        libraryId: library, channel, threadId: null,
        isCurrent: () => libraryId === library && channelHub === getEffectiveHubUrl(),
        onStaged: ([drop]) => {
          draft.id = drop.id;
          draft.memoryOnly = !!drop.memoryOnly;
          if (drop.memoryOnly) setStatusError('Keep window open until saved');
        }
      }, [post]);
      if (!result) {
        setStatusError(deletedCaptureMessage);
        await reconcileOutbox();
        return;
      }
      if ('channelSlug' in result) {
        if (result.state !== 'queued') {
          draft.memoryOnly = !!result.memoryOnly;
          throw new Error(result.memoryOnly ? 'Keep window open and retry' :
            result.state === 'auth_required' ? 'Sign in to retry' : "Couldn't save");
        }
        trackedSync = trackQueuedSync(trackedSync, result, channel);
        setStatusError('Waiting to sync', { waiting: true, ownedBySync: true });
        await reconcileOutbox({ flushIfOnline: outboxChangedWhileSending, flushDelayMs: 0 });
        return;
      }
      setStatusError(null);
      await reconcileOutbox();
      if (inTauri && !pickerOpen && !body && !stagedFiles.length && !previous && !outboxSummary) {
        await notifyQuickCapture(result, library).catch(() => {});
        if (!pickerOpen && !body && !stagedFiles.length && !outboxSummary) await hideQuickCapture().catch(() => {});
      } else {
        postedFlash = result;
        clearTimeout(flashTimer);
        flashTimer = setTimeout(() => (postedFlash = undefined), 7000);
      }
    } catch (err) {
      const recovery = quickCaptureRecovery(draft, currentDraft(), pickerOpen);
      if (recovery === 'restore') {
        restoreDraft(draft);
        setStatusError(err instanceof Error ? err.message : 'Failed to post');
      } else {
        if (recovery === 'keep') deferred = [...deferred, draft];
        setStatusError(
          recovery === 'transfers' ? 'Previous capture in Transfers' : 'Keep window open to retry',
          { waiting: true, ownedBySync: false }
        );
      }
      await reconcileOutbox();
    } finally {
      sending = false;
    }
  }

  function handleWindowKeydown(e: KeyboardEvent) {
    if (e.defaultPrevented || isCompositionKey(e)) return;
    const toggleAction = shouldToggleQuickCapturePicker(e, channelHotkey);
    if (toggleAction !== 'ignore') {
      e.preventDefault();
      if (toggleAction === 'consume') return;
      if (pickerOpen) {
        closePicker(true);
      } else {
        openPicker();
      }
      return;
    }

    const step = altArrowStep(e, 'vertical');
    if (step) {
      e.preventDefault();
      cycleChannel(step);
      return;
    }

    if (e.key === 'Escape') {
      e.preventDefault();
      if (e.repeat) return;
      if (pickerOpen) {
        closePicker(true);
      } else {
        hideQuickCapture();
      }
    }
  }

  function handlePickerKeydown(e: KeyboardEvent) {
    if (isCompositionKey(e) || e.metaKey || e.altKey || e.shiftKey) return;
    if (e.ctrlKey && (isMacPlatform || (e.key !== 'n' && e.key !== 'p'))) return;
    if (e.key === 'ArrowDown' || (e.ctrlKey && e.key === 'n')) {
      e.preventDefault();
      pickerState = stepPickerActive(filteredChannels, pickerState, 1);
      return;
    }
    if (e.key === 'ArrowUp' || (e.ctrlKey && e.key === 'p')) {
      e.preventDefault();
      pickerState = stepPickerActive(filteredChannels, pickerState, -1);
      return;
    }
    if (e.key === 'Enter' || e.key === 'Tab') {
      e.preventDefault();
      if (e.repeat) return;
      const target = resolvePickerCommit(filteredChannels, pickerState.activeId);
      if (target) pickChannel(target.id);
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      if (e.repeat) return;
      closePicker(true);
    }
  }

  function handleTextareaKeydown(e: KeyboardEvent) {
    if (isCompositionKey(e)) return;
    if (
      e.key === 'Tab' &&
      !e.shiftKey &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      (body.length === 0 || (textareaEl?.selectionStart === 0 && textareaEl?.selectionEnd === 0))
    ) {
      e.preventDefault();
      if (e.repeat) return;
      openPicker();
      return;
    }
    if (consumeCaptureEnter(e)) void submit();
  }

  function extractClipboardFiles(dt: DataTransfer | null): File[] {
    if (!dt) return [];
    const files: File[] = [];
    if (dt.items) {
      for (const item of dt.items) {
        if (item.kind === 'file') {
          const f = item.getAsFile();
          if (f) files.push(f);
        }
      }
    }
    if (files.length === 0 && dt.files?.length) {
      files.push(...Array.from(dt.files));
    }
    return files;
  }

  function handlePaste(e: ClipboardEvent) {
    const files = extractClipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
    }
  }

  function handleWindowPaste(e: ClipboardEvent) {
    if (e.defaultPrevented || isEditing(e)) return;
    const files = extractClipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      addFiles(files);
      return;
    }
    const text = e.clipboardData?.getData('text/plain') || '';
    if (text) {
      e.preventDefault();
      body = body && !/\s$/.test(body) ? `${body} ${text}` : `${body}${text}`;
      focusInput();
    }
  }

  let disconnect: (() => void) | undefined;
  let request: AbortController | undefined;

  async function refreshHubAndChannels() {
    request?.abort();
    request = new AbortController();
    const { signal } = request;
    const current = ++refreshId;
    hotkeys = loadSavedHotkeys();
    try {
      if (inTauri) {
        const cfg = await getHubConfig();
        if (signal.aborted || current !== refreshId) return;
        if (cfg?.url) {
          setHubBaseUrl(cfg.url);
          setAuthToken(cfg.token ?? null);
        }
      }
      const hub = getEffectiveHubUrl();
      const boot = await fetchBootstrap(signal);
      if (signal.aborted || current !== refreshId || hub !== getEffectiveHubUrl()) return;
      disconnect?.();
      channelHub = hub;
      libraryId = boot.server_info?.library_id || boot.status?.hub?.library_id || null;
      channelRedirects = boot.channel_redirects;
      replaceChannels(boot.channels);
      disconnect = watchChannelUpdates(boot, replaceChannels, undefined, (connected) => {
        if (connected) void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
      });
      if (boot.prefs?.hotkeys && typeof boot.prefs.hotkeys === 'object') {
        hotkeys = mergeHotkeys(boot.prefs.hotkeys);
      }
      void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
    } catch {
      if (signal.aborted || current !== refreshId) return;
      if (channelHub !== getEffectiveHubUrl()) {
        disconnect?.();
        hubReady = undefined;
        const prevChannels = channels;
        channels = [];
        if (pickerOpen) {
          pickerState = reconcilePickerChannels({
            prevChannels,
            nextChannels: [],
            query: pickerQuery,
            selectedId,
            state: pickerState
          }).state;
        }
        setStatusError('Reconnect to load channels');
      } else replaceChannels(channels);
      void reconcileOutbox();
    }
  }

  onMount(() => {
    focusInput();
    hubReady = refreshHubAndChannels();
    void reconcileOutbox();
    const outboundDrags = subscribeNativeOutboundDragEvents();
    const unlisten = listenTauriEvent('wzyrm://quick-capture-shown', () => {
      paintTheme(loadSavedTheme());
      if (!body && !stagedFiles.length) {
        if (!syncStatusOwned) setStatusError(null);
        selectedId = '';
      }
      closePicker();
      hubReady = refreshHubAndChannels();
      void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
    });

    const onWinFocus = () => {
      hotkeys = loadSavedHotkeys();
      if (pickerOpen) pickerInputEl?.focus();
      else focusInput();
      void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
    };
    const onVisibilityChange = () => {
      if (document.visibilityState === 'visible') {
        void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
      }
    };
    const onOnline = () => {
      if (!channels.length || channelHub !== getEffectiveHubUrl()) {
        hubReady = refreshHubAndChannels();
      }
      void reconcileOutbox({ flushIfOnline: true, flushDelayMs: 300 });
    };
    const onStorage = async (e: StorageEvent) => {
      if (e.key === 'wzyrm_hotkeys_v1') hotkeys = loadSavedHotkeys();
      if (e.key !== outboxSignal && e.key !== null) return;
      if (sending) outboxChangedWhileSending = true;
      void reconcileOutbox();
      if (!held?.id || sending) return;
      const original = held;
      const drops = await listOfflineDrops(original.library);
      if (held !== original || drops.some(d => d.id === original.id && d.channelId === original.channel && d.state !== 'editing')) return;
      held = undefined;
      const remaining = stagedFiles.filter(file => !original.files.includes(file));
      if (original.files.length && remaining.length === stagedFiles.length) return;
      if (body === original.body) body = '';
      stagedFiles = remaining;
      setStatusError(null);
    };
    window.addEventListener('focus', onWinFocus);
    window.addEventListener('storage', onStorage);
    window.addEventListener('online', onOnline);
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      refreshId++;
      cancelAutoFlush();
      if (uploadingPollTimer) {
        clearInterval(uploadingPollTimer);
        uploadingPollTimer = undefined;
      }
      window.removeEventListener('focus', onWinFocus);
      window.removeEventListener('storage', onStorage);
      window.removeEventListener('online', onOnline);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      request?.abort();
      disconnect?.();
      void outboundDrags.then(remove => remove());
      void unlisten.then((remove) => remove());
    };
  });
</script>

<svelte:window onkeydown={handleWindowKeydown} onpaste={handleWindowPaste} onbeforeunload={e => { void protectOutbox(e, sending || deferred.length > 0); }} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  data-wzyrm-part="quick-capture"
  ondragover={(e) => {
    if (shouldIgnoreFileDrop(e)) {
      e.preventDefault();
      dragOver = false;
      if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
    } else if (e.dataTransfer?.types.includes('Files')) {
      e.preventDefault();
      dragOver = true;
    }
  }}
  ondragleave={() => (dragOver = false)}
  ondrop={(e) => {
    dragOver = false;
    if (shouldIgnoreFileDrop(e)) {
      e.preventDefault();
    } else if (e.dataTransfer?.files?.length) {
      e.preventDefault();
      addFiles(e.dataTransfer.files);
    }
  }}
  class={`relative h-screen w-screen flex flex-col bg-[var(--bg-elevated)] text-[var(--ink-primary)] border transition ${
    dragOver ? 'border-[var(--accent)]' : 'border-[var(--border-subtle)]'
  }`}
>
  <div
    data-tauri-drag-region
    class="detached-title h-9 px-3 flex items-center justify-between gap-2 shrink-0 select-none"
  >
    <div class="relative flex items-center gap-1.5 min-w-0">
      <span class="brand-mark size-5 shrink-0" aria-hidden="true"></span>

      <button
        type="button"
        onclick={() => (pickerOpen ? closePicker(true) : openPicker())}
        aria-haspopup="listbox"
        aria-expanded={pickerOpen}
        aria-controls={pickerOpen ? pickerListboxId : undefined}
        aria-label="Switch target channel"
        title={channelHotkey ? `Switch channel (${formatComboDisplay(channelHotkey)})` : 'Switch channel'}
        class={`inline-flex min-w-0 items-center gap-1 font-mono-meta text-[11.5px] font-medium px-2 py-0.5 rounded-md border transition cursor-pointer ${
          pickerOpen
            ? 'bg-[var(--bg-selected)] border-[var(--accent-border)] text-[var(--ink-primary)]'
            : 'bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border-[var(--border-hairline)] text-[var(--ink-primary)]'
        }`}
      >
        <span class="truncate max-w-[180px]">{channelLabel(selected) || 'Choose channel'}</span>
        <Icon name="chevron-down" size={11} class="text-[var(--ink-muted)]" />
      </button>

      {#if pickerOpen}
        <button
          type="button"
          use:overlayDrag
          aria-label="Close channel picker"
          onclick={() => closePicker(true)}
          class="fixed inset-0 z-20 cursor-default"
        ></button>

        <div
          class="menu-surface absolute left-0 top-[calc(100%+6px)] z-30 w-[236px] flex flex-col max-h-[calc(100dvh-44px)]"
        >
          <div class="px-2 py-1.5 border-b border-[var(--border-hairline)] flex items-center gap-1.5 shrink-0">
            <ChannelSymbol channel={selected} size={13} class="text-[var(--ink-muted)] shrink-0" />
            <input
              bind:this={pickerInputEl}
              use:autofocus
              bind:value={pickerQuery}
              role="combobox"
              aria-label="Filter target channels"
              aria-autocomplete="list"
              aria-expanded="true"
              aria-controls={pickerListboxId}
              aria-activedescendant={activeOptionId}
              aria-describedby={pickerState.notice ? pickerNoticeId : undefined}
              onkeydown={handlePickerKeydown}
              oninput={handlePickerInput}
              placeholder="Switch channel…"
              class="w-full bg-transparent text-[12px] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none font-mono-meta"
            />
          </div>

          {#if pickerState.notice}
            <div
              id={pickerNoticeId}
              role="status"
              aria-live="polite"
              class="px-2.5 py-1.5 text-[11px] border-b border-[var(--border-hairline)] bg-[var(--status-warn-soft)] shrink-0"
              style:color="var(--status-warn-ink)"
            >
              {pickerState.notice}
            </div>
          {/if}

          <div
            bind:this={pickerListEl}
            id={pickerListboxId}
            role="listbox"
            aria-label="Target channels"
            class="min-h-0 max-h-[168px] overflow-y-auto py-1"
          >
            {#if filteredChannels.length === 0}
              <div class="px-2.5 py-2 text-[11px] text-[var(--ink-muted)]">No matching channel</div>
            {:else}
              {#each filteredChannels as ch (ch.id)}
                {@const active = activeChannel?.id === ch.id}
                {@const current = ch.id === selectedId}
                <button
                  type="button"
                  id={channelOptionId(ch.id)}
                  role="option"
                  tabindex="-1"
                  aria-selected={active}
                  aria-current={current ? 'true' : undefined}
                  onpointermove={() => activateOption(ch.id)}
                  onclick={() => pickChannel(ch.id)}
                  class={`w-full px-2.5 py-1.5 text-left flex items-center justify-between gap-2 text-[12px] transition cursor-pointer ${
                    active
                      ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)]'
                      : 'text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span class="font-mono-meta truncate">{channelLabel(ch)}</span>
                  {#if current}
                    <Icon name="check" size={12} class="text-[var(--accent)]" />
                  {:else if ch.slug !== '_' && ch.name && ch.name.toLowerCase() !== ch.slug.toLowerCase()}
                    <span class="text-[10.5px] text-[var(--ink-muted)] truncate">{channelLabel(ch.slug)}</span>
                  {/if}
                </button>
              {/each}
            {/if}
          </div>
        </div>
      {/if}
    </div>

    <div class="flex items-center gap-1.5 min-w-0">
      {#if previous && !sending && !body && !stagedFiles.length}
        <button type="button" class="text-[11px] font-medium text-[var(--accent)]" onclick={resumePrevious}>
          Resume previous capture
        </button>
      {:else if postedFlash && (inTauri || (!body && !stagedFiles.length))}
        {@const saved = postedFlash}
        {@const confirmation = 'Saved to ' + channelLabel(channels.find(c => c.id === saved.channel_id) ?? saved.channel_slug)}
        <span class="text-[11px] text-[var(--ink-secondary)] truncate max-w-[160px]" title={confirmation}>{confirmation}</span>
        <button type="button" class="text-[11px] font-medium hover:underline cursor-pointer"
          onclick={() => showSavedItem(saved).catch(() => { postedFlash = undefined; setStatusError('Could not open the post'); })}>Show</button>
      {:else if syncFlash && (inTauri || (!body && !stagedFiles.length))}
        <span class="text-[11px] text-[var(--ink-secondary)] truncate max-w-[200px]" title={syncFlash}>{syncFlash}</span>
      {:else if errorMsg}
        <span class="text-[11px] truncate max-w-[200px]" title={errorMsg}
          style:color={waiting ? 'var(--status-warn-ink)' : 'var(--status-danger-ink)'}>{errorMsg}</span>
      {/if}
      <button
        type="button"
        onclick={() => hideQuickCapture()}
        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
        title="Close (Esc)"
        aria-label="Close quick capture"
      >
        <Icon name="x" size={13} />
      </button>
    </div>
  </div>

  <div class="flex-1 min-h-0 flex flex-col px-3 pt-2.5 pb-2">
    {#if stagedFiles.length > 0}
      <div data-staged-strip class="mb-2 flex items-center gap-1.5 overflow-x-auto shrink-0">
        {#each stagedFiles as f, idx (`${f.name}-${idx}`)}
          {@const imgUrl = previews.get(f)}
          {#if imgUrl}
            <div class="relative w-11 h-11 rounded-md overflow-hidden border border-[var(--border-subtle)] shrink-0">
              <img use:stripFade src={imgUrl} alt={f.name} class="w-full h-full object-cover" />
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="absolute top-0.5 right-0.5 w-4 h-4 rounded-full bg-[var(--media-badge-bg)] text-[var(--media-control-ink)] flex items-center justify-center cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={9} strokeWidth={2.2} />
              </button>
            </div>
          {:else}
            <div class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] shrink-0">
              <Icon name="file" size={12} class="text-[var(--ink-muted)]" />
              <span class="max-w-[120px] truncate" use:preserveSuffix={f.name}>{f.name}</span>
              <span class="font-mono-meta text-[10px] text-[var(--ink-muted)]">
                {fileExtension(f.name)} · {formatBytes(f.size)}
              </span>
              <button
                type="button"
                onclick={() => removeFile(idx)}
                class="text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
                aria-label={`Remove ${f.name}`}
              >
                <Icon name="x" size={11} />
              </button>
            </div>
          {/if}
        {/each}
      </div>
    {/if}

    <textarea
      bind:this={textareaEl}
      bind:value={body}
      onkeydown={handleTextareaKeydown}
      onpaste={handlePaste}
      placeholder={selected ? `Drop into ${channelLabel(selected)}…` : 'Drop anything...'}
      class="flex-1 w-full bg-transparent resize-none outline-none text-[13.5px] leading-[1.55] text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)]"
    ></textarea>
  </div>

  <div class="h-9 px-3 border-t border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-between gap-2 shrink-0 select-none">
    <div class="flex items-center gap-2 min-w-0">
      <button
        type="button"
        onclick={() => fileInput?.click()}
        class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer shrink-0"
        title="Attach files"
        aria-label="Attach files"
      >
        <Icon name="plus" size={14} />
      </button>
      <input
        bind:this={fileInput}
        type="file"
        multiple
        class="hidden"
        oncancel={focusInput}
        onchange={(e) => {
          if (e.currentTarget.files) addFiles(e.currentTarget.files);
          e.currentTarget.value = '';
        }}
      />
      {#if outboxSummary}
        <div class="flex items-center gap-1.5 min-w-0" data-quick-capture-queue-status>
          <span
            role="status"
            class="font-mono-meta text-[11px] font-medium truncate"
            title={outboxSummary.label}
            style:color={outboxSummary.tone === 'danger' ? 'var(--status-danger-ink)' : 'var(--status-warn-ink)'}
          >
            {outboxSummary.label}
          </span>
          {#if !flushingOutbox && !outboxSummary.hasUploading && (outboxSummary.hasFailed || outboxSummary.hasQueued)}
            <button
              type="button"
              onclick={() => void flushQuickCaptureOutbox({ includeFailed: outboxSummary.hasFailed })}
              class="font-mono-meta text-[10.5px] font-medium px-1.5 py-0.5 rounded-sm border border-[var(--border-subtle)] bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] text-[var(--ink-primary)] transition cursor-pointer shrink-0"
            >
              {outboxSummary.hasFailed ? 'Sync again' : 'Sync now'}
            </button>
          {/if}
        </div>
      {:else}
        <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] truncate">
          {#if channelHotkey}{formatComboDisplay(channelHotkey)} channel · {/if}Enter Save · Esc Hide
        </span>
      {/if}
    </div>

    <button
      type="button"
      disabled={sending || (!body.trim() && stagedFiles.length === 0)}
      onkeydown={preventRepeatedEnter}
      onclick={submit}
      class="h-6 px-2.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-35 disabled:cursor-not-allowed shrink-0"
    >
      <Icon name="arrow-up" size={12} />
      <span>{sending ? 'Saving...' : held || (errorMsg && !waiting && !syncStatusOwned) ? 'Retry' : 'Drop'}</span>
    </button>
  </div>
</div>
