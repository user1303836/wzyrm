// Remount-safe per-library session store for Take… (preserves in-flight desktop publish & scoped state across QuickFind keyed remounts without touching App.svelte).
import type { FindSelection } from './exploreMemory';
import type { LocalFileDigest, PickedFolder, TakePublishEntry, TakePublishResult } from './native.ts';
import {
  classifyTakeError,
  classifyTakePickerError,
  classifyTakePublishError,
  flattenTakeCompanions,
  lookupTakeByHash,
  revokeBrowserOriginals,
  type CheckedBrowserOriginal,
  type TakeError,
  type TakeLookupResponse
} from './take.ts';
import { HttpError } from './api.ts';

export type TakePhase = 'idle' | 'hashing' | 'loading' | 'result' | 'error' | 'publishing' | 'done';

export interface TakeActiveScope {
  id: string;
  slug: string;
}

export interface TakeSavedQuickFind {
  query: string;
  literal: boolean;
  scopeCleared: boolean;
  selected: FindSelection | null;
  scrollTop: number;
}

export interface TakeActiveDesktopPublish {
  runToken: number;
  opId: string;
  targetCount: number;
  cancelling: boolean;
  commitStarted: boolean;
  cancelFn: (operationId: string) => Promise<boolean>;
}

export interface TakeActiveBrowserPrepare {
  runToken: number;
  targetCount: number;
  controller: AbortController;
}

export interface TakeActiveSeedOp {
  runToken: number;
  kind: 'pick' | 'hash' | 'lookup';
  controller: AbortController;
  prevPhase: 'idle' | 'result';
}

export interface TakeSessionState {
  open: boolean;
  savedQuickFind: TakeSavedQuickFind | null;
  activeScope: TakeActiveScope | null;
  scopeSeenInChannels: boolean;
  scopeMissingConfirmed: boolean;
  phase: TakePhase;
  pickedFile: LocalFileDigest | null;
  lookup: TakeLookupResponse | null;
  errorState: TakeError | null;
  publishError: string;
  selectedKeys: string[];
  demotedAuditionIds: string[];
  focusedIndex: number;
  chosenFolder: PickedFolder | null;
  activeSeedOp: TakeActiveSeedOp | null;
  activePublish: TakeActiveDesktopPublish | null;
  activeBrowserPrepare: TakeActiveBrowserPrepare | null;
  publishResult: TakePublishResult | null;
  doneNames: string[];
  browserOriginals: CheckedBrowserOriginal[];
  browserDispatchActive: boolean;
}

interface SessionRecord {
  state: TakeSessionState;
  knownChannels: { id: string; slug: string }[];
  listeners: Set<(state: TakeSessionState) => void>;
  detachTimer: ReturnType<typeof setTimeout> | null;
}

const sessions = new Map<string, SessionRecord>();
let nextPublishRunToken = 0;

function keyFor(libraryId: string | null): string {
  return libraryId ?? '__default__';
}

function emptySession(): TakeSessionState {
  return {
    open: false,
    savedQuickFind: null,
    activeScope: null,
    scopeSeenInChannels: false,
    scopeMissingConfirmed: false,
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
  };
}

function ensureRecord(libraryId: string | null): SessionRecord {
  const key = keyFor(libraryId);
  let rec = sessions.get(key);
  if (!rec) {
    rec = { state: emptySession(), knownChannels: [], listeners: new Set(), detachTimer: null };
    sessions.set(key, rec);
  }
  return rec;
}

function emit(rec: SessionRecord): void {
  for (const listener of rec.listeners) {
    listener(rec.state);
  }
}

export function getTakeSession(libraryId: string | null): TakeSessionState {
  return sessions.get(keyFor(libraryId))?.state ?? emptySession();
}

function isBusy(s: TakeSessionState | undefined): boolean {
  return Boolean(
    s &&
      (s.activePublish !== null ||
        s.activeBrowserPrepare !== null ||
        s.phase === 'publishing' ||
        s.browserDispatchActive)
  );
}

export function isTakeSessionOpen(libraryId: string | null): boolean {
  const s = sessions.get(keyFor(libraryId))?.state;
  return Boolean(s && (s.open || isBusy(s)));
}

export function hasActiveTakeWork(libraryId: string | null): boolean {
  return isBusy(sessions.get(keyFor(libraryId))?.state);
}

export function subscribeTakeSession(
  libraryId: string | null,
  listener: (state: TakeSessionState) => void
): () => void {
  const rec = ensureRecord(libraryId);
  rec.listeners.add(listener);
  return () => {
    rec.listeners.delete(listener);
  };
}

export function openTakeSession(
  libraryId: string | null,
  savedQuickFind: TakeSavedQuickFind,
  initialScope: TakeActiveScope | null
): TakeSessionState {
  const rec = ensureRecord(libraryId);
  if (rec.detachTimer !== null) {
    clearTimeout(rec.detachTimer);
    rec.detachTimer = null;
  }
  if (!rec.state.open) {
    rec.state = {
      ...emptySession(),
      open: true,
      savedQuickFind,
      activeScope: initialScope
    };
  } else {
    rec.state = {
      ...rec.state,
      open: true,
      savedQuickFind: rec.state.savedQuickFind ?? savedQuickFind
    };
  }
  emit(rec);
  return rec.state;
}

export function patchTakeSession(
  libraryId: string | null,
  patch: Partial<TakeSessionState>
): TakeSessionState {
  const rec = ensureRecord(libraryId);
  rec.state = { ...rec.state, ...patch };
  emit(rec);
  return rec.state;
}

export function syncTakeKnownChannels(
  libraryId: string | null,
  channels: readonly { id: string; slug: string }[]
): void {
  const rec = ensureRecord(libraryId);
  rec.knownChannels = channels.map((c) => ({ id: c.id, slug: c.slug }));
  const scope = rec.state.activeScope;
  if (!scope) return;
  const live = channels.find((c) => c.id === scope.id);
  if (live) {
    const needsSlug = live.slug !== scope.slug;
    if (needsSlug || !rec.state.scopeSeenInChannels || rec.state.scopeMissingConfirmed) {
      rec.state = {
        ...rec.state,
        activeScope: needsSlug ? { id: live.id, slug: live.slug } : scope,
        scopeSeenInChannels: true,
        scopeMissingConfirmed: false
      };
      emit(rec);
    }
  } else if (rec.state.scopeSeenInChannels && channels.length > 0 && !rec.state.scopeMissingConfirmed) {
    // Only mark confirmed deletion when a channel that WAS live in this library disappears from channels.
    rec.state = {
      ...rec.state,
      scopeMissingConfirmed: true
    };
    emit(rec);
  }
}

export function markQuickFindMounted(libraryId: string | null): void {
  const rec = sessions.get(keyFor(libraryId));
  if (rec && rec.detachTimer !== null) {
    clearTimeout(rec.detachTimer);
    rec.detachTimer = null;
  }
}

// Synchronous Svelte {#key quickFind} remounts (e.g. channel.updated rename) re-mount before setTimeout(0) fires,
// preserving both ordinary scoped results and active desktop writes; genuine QuickFind teardown cleans up cleanly.
export function scheduleQuickFindUnmount(libraryId: string | null): void {
  const key = keyFor(libraryId);
  const rec = sessions.get(key);
  if (!rec) return;
  if (isBusy(rec.state)) {
    return;
  }
  if (rec.detachTimer !== null) {
    clearTimeout(rec.detachTimer);
  }
  rec.detachTimer = setTimeout(() => {
    rec.detachTimer = null;
    if (isBusy(rec.state)) {
      return;
    }
    rec.state.activeSeedOp?.controller.abort();
    revokeBrowserOriginals(rec.state.browserOriginals);
    sessions.delete(key);
  }, 0);
}

export function closeTakeSession(libraryId: string | null): TakeSavedQuickFind | null {
  const key = keyFor(libraryId);
  const rec = sessions.get(key);
  if (!rec) return null;
  if (isBusy(rec.state)) {
    return null;
  }
  if (rec.detachTimer !== null) {
    clearTimeout(rec.detachTimer);
    rec.detachTimer = null;
  }
  const saved = rec.state.savedQuickFind;
  rec.state.activeSeedOp?.controller.abort();
  revokeBrowserOriginals(rec.state.browserOriginals);
  rec.state = emptySession();
  emit(rec);
  sessions.delete(key);
  return saved;
}

export function resetTakeSessionOnLibrarySwitch(oldLibraryId: string | null): void {
  const key = keyFor(oldLibraryId);
  const rec = sessions.get(key);
  if (!rec) return;
  if (rec.detachTimer !== null) {
    clearTimeout(rec.detachTimer);
    rec.detachTimer = null;
  }
  rec.state.activeSeedOp?.controller.abort();
  if (rec.state.activePublish) {
    const { opId, cancelFn } = rec.state.activePublish;
    void cancelFn(opId).catch(() => {});
  }
  if (rec.state.activeBrowserPrepare) {
    rec.state.activeBrowserPrepare.controller.abort();
  }
  revokeBrowserOriginals(rec.state.browserOriginals);
  rec.state = emptySession();
  emit(rec);
  sessions.delete(key);
}

// Session-owned lookup execution so synchronous {#key quickFind} channel-rename remounts never abort or wedge pending lookups.
export async function runTakeLookup(params: {
  libraryId: string | null;
  digest: LocalFileDigest;
  scope: TakeActiveScope | null;
  hubName: string;
  exactChannelId?: boolean;
  lookupFn?: typeof lookupTakeByHash;
}): Promise<void> {
  const rec = ensureRecord(params.libraryId);
  if (isBusy(rec.state)) return;
  rec.state.activeSeedOp?.controller.abort();
  revokeBrowserOriginals(rec.state.browserOriginals);

  const runToken = ++nextPublishRunToken;
  const controller = new AbortController();
  const prevPhase: 'idle' | 'result' = rec.state.lookup ? 'result' : 'idle';
  const scopeKnown = Boolean(params.scope && rec.knownChannels.some((c) => c.id === params.scope!.id));

  rec.state = {
    ...rec.state,
    open: true,
    activeSeedOp: { runToken, kind: 'lookup', controller, prevPhase },
    activeScope: params.scope,
    scopeSeenInChannels: scopeKnown ? true : params.scope ? rec.state.scopeSeenInChannels && rec.state.activeScope?.id === params.scope.id : false,
    scopeMissingConfirmed: false,
    pickedFile: params.digest,
    lookup: null,
    errorState: null,
    publishError: '',
    publishResult: null,
    doneNames: [],
    selectedKeys: [],
    demotedAuditionIds: [],
    focusedIndex: 0,
    browserOriginals: [],
    browserDispatchActive: false,
    phase: 'loading'
  };
  emit(rec);

  const doLookup = params.lookupFn ?? lookupTakeByHash;
  const exactChannelId = params.exactChannelId ?? scopeKnown;

  try {
    const response = await doLookup(params.digest.sha256, params.scope?.id ?? null, {
      signal: controller.signal,
      hubName: params.hubName,
      exactChannelId
    });
    if (
      controller.signal.aborted ||
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeSeedOp?.runToken !== runToken
    ) {
      return;
    }

    let nextScope = rec.state.activeScope;
    let nextSeen = rec.state.scopeSeenInChannels;
    if (params.scope && response.scoped_channel_id && response.scoped_channel_id !== params.scope.id) {
      const redirected = rec.knownChannels.find((c) => c.id === response.scoped_channel_id);
      if (redirected) {
        nextScope = { id: redirected.id, slug: redirected.slug };
        nextSeen = true;
      } else {
        nextScope = {
          id: response.scoped_channel_id,
          slug: response.posts[0]?.channel_slug || response.scoped_channel_id
        };
        nextSeen = false;
      }
    }

    const flat = response.status === 'ok' ? flattenTakeCompanions(response.posts) : [];
    const selectedKeys = flat.length === 1 ? [flat[0].key] : [];
    rec.state = {
      ...rec.state,
      activeSeedOp: null,
      activeScope: nextScope,
      scopeSeenInChannels: nextSeen,
      scopeMissingConfirmed: false,
      lookup: response,
      selectedKeys,
      focusedIndex: 0,
      phase: 'result'
    };
    emit(rec);
  } catch (err) {
    if (
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeSeedOp?.runToken !== runToken
    ) {
      return;
    }
    const classified = classifyTakeError(err, params.hubName);
    if (classified.kind === 'cancelled') {
      rec.state = {
        ...rec.state,
        activeSeedOp: null,
        phase: rec.state.lookup ? 'result' : 'idle'
      };
      emit(rec);
      return;
    }
    const missingChannel = Boolean(
      rec.state.activeScope &&
        ((err instanceof HttpError && err.status === 404) || classified.status === 404)
    );
    rec.state = {
      ...rec.state,
      activeSeedOp: null,
      scopeMissingConfirmed: rec.state.scopeMissingConfirmed || missingChannel,
      errorState: classified,
      phase: 'error'
    };
    emit(rec);
  }
}

// Session-owned seed picking/hashing -> lookup chain so synchronous {#key quickFind} remounts never orphan or wedge fingerprinting.
export async function runTakeSeedPickAndLookup(params: {
  libraryId: string | null;
  kind: 'pick' | 'hash';
  hubName: string;
  acquireDigest: (signal: AbortSignal) => Promise<LocalFileDigest | null>;
  lookupFn?: typeof lookupTakeByHash;
}): Promise<void> {
  const rec = ensureRecord(params.libraryId);
  if (isBusy(rec.state) || rec.state.activeSeedOp) return;
  revokeBrowserOriginals(rec.state.browserOriginals);

  const runToken = ++nextPublishRunToken;
  const controller = new AbortController();
  const prevPhase: 'idle' | 'result' = rec.state.lookup ? 'result' : 'idle';

  rec.state = {
    ...rec.state,
    open: true,
    activeSeedOp: { runToken, kind: params.kind, controller, prevPhase },
    phase: 'hashing',
    errorState: null,
    publishError: '',
    browserOriginals: [],
    browserDispatchActive: false
  };
  emit(rec);

  try {
    const digest = await params.acquireDigest(controller.signal);
    if (
      controller.signal.aborted ||
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeSeedOp?.runToken !== runToken
    ) {
      return;
    }
    if (!digest) {
      rec.state = {
        ...rec.state,
        activeSeedOp: null,
        phase: rec.state.lookup ? 'result' : 'idle'
      };
      emit(rec);
      return;
    }
    // Use the CURRENT live scope (already updated if channel.updated renamed it while picking/hashing!).
    const liveScope = rec.state.activeScope;
    const exactChannelId = Boolean(liveScope && rec.knownChannels.some((c) => c.id === liveScope.id));
    await runTakeLookup({
      libraryId: params.libraryId,
      digest,
      scope: liveScope,
      hubName: params.hubName,
      exactChannelId,
      lookupFn: params.lookupFn
    });
  } catch (err) {
    if (
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeSeedOp?.runToken !== runToken
    ) {
      return;
    }
    const classified = classifyTakePickerError(err, params.hubName);
    if (classified.kind === 'cancelled') {
      rec.state = {
        ...rec.state,
        activeSeedOp: null,
        phase: rec.state.lookup ? 'result' : 'idle'
      };
      emit(rec);
      return;
    }
    // Clear previous attempt state so stale file/result never lingers above the new error.
    rec.state = {
      ...rec.state,
      activeSeedOp: null,
      pickedFile: null,
      lookup: null,
      selectedKeys: [],
      demotedAuditionIds: [],
      focusedIndex: 0,
      chosenFolder: null,
      publishResult: null,
      doneNames: [],
      publishError: '',
      errorState: classified,
      phase: 'error'
    };
    emit(rec);
  }
}

export function cancelActiveTakeSeedOp(libraryId: string | null): boolean {
  const rec = sessions.get(keyFor(libraryId));
  if (!rec) return false;
  const active = rec.state.activeSeedOp;
  if (!active && rec.state.phase !== 'hashing' && rec.state.phase !== 'loading') {
    return false;
  }
  active?.controller.abort();
  const nextPhase: TakePhase = rec.state.lookup ? 'result' : 'idle';
  rec.state = {
    ...rec.state,
    activeSeedOp: null,
    phase: nextPhase
  };
  emit(rec);
  return true;
}

// Runs desktop publication at session scope so keyed remounts never detach or discard the settled outcome (F06/F07).
export async function runDesktopTakePublish(params: {
  libraryId: string | null;
  hubName: string;
  operationId: string;
  targetDir: string;
  seedSha256: string;
  entries: TakePublishEntry[];
  publishFn: (args: {
    targetDir: string;
    seedSha256: string;
    entries: TakePublishEntry[];
    operationId: string;
  }) => Promise<TakePublishResult>;
  cancelFn: (operationId: string) => Promise<boolean>;
}): Promise<void> {
  const rec = ensureRecord(params.libraryId);
  if (rec.state.activePublish) {
    return;
  }
  revokeBrowserOriginals(rec.state.browserOriginals);
  const runToken = ++nextPublishRunToken;
  const activePublish: TakeActiveDesktopPublish = {
    runToken,
    opId: params.operationId,
    targetCount: params.entries.length,
    cancelling: false,
    commitStarted: false,
    cancelFn: params.cancelFn
  };
  rec.state = {
    ...rec.state,
    open: true,
    phase: 'publishing',
    publishError: '',
    publishResult: null,
    doneNames: [],
    browserOriginals: [],
    browserDispatchActive: false,
    activePublish
  };
  emit(rec);

  try {
    const result = await params.publishFn({
      targetDir: params.targetDir,
      seedSha256: params.seedSha256,
      entries: params.entries,
      operationId: params.operationId
    });
    // Ignore late settlement if the library session was explicitly switched/cleared.
    if (sessions.get(keyFor(params.libraryId)) !== rec || rec.state.activePublish?.runToken !== runToken) {
      return;
    }
    if (result.status === 'cancelled') {
      rec.state = {
        ...rec.state,
        activePublish: null,
        phase: 'result',
        publishResult: null,
        doneNames: [],
        publishError: result.message || 'Export cancelled.'
      };
      emit(rec);
      return;
    }
    const writtenNames =
      Array.isArray(result.written_names) && result.written_names.length > 0
        ? result.written_names
        : result.written_paths.map((p) => p.split(/[\\/]/).pop() || p);
    rec.state = {
      ...rec.state,
      activePublish: null,
      phase: 'done',
      publishResult: result,
      doneNames: writtenNames,
      publishError: ''
    };
    emit(rec);
  } catch (err) {
    if (sessions.get(keyFor(params.libraryId)) !== rec || rec.state.activePublish?.runToken !== runToken) {
      return;
    }
    const classified = classifyTakePublishError(err, params.hubName);
    rec.state = {
      ...rec.state,
      activePublish: null,
      phase: 'result',
      publishResult: null,
      doneNames: [],
      publishError: classified.message
    };
    emit(rec);
  }
}

export async function cancelDesktopTakePublish(libraryId: string | null): Promise<boolean> {
  const rec = sessions.get(keyFor(libraryId));
  const active = rec?.state.activePublish;
  if (!rec || !active || active.cancelling) return false;
  rec.state = {
    ...rec.state,
    activePublish: { ...active, cancelling: true }
  };
  emit(rec);
  try {
    const accepted = await active.cancelFn(active.opId);
    if (rec.state.activePublish && rec.state.activePublish.runToken === active.runToken) {
      rec.state = {
        ...rec.state,
        activePublish: {
          ...rec.state.activePublish,
          cancelling: accepted,
          commitStarted: !accepted
        }
      };
      emit(rec);
    }
    return accepted;
  } catch {
    return false;
  }
}

// Runs browser/PWA verified staging at session scope so keyed remounts (e.g. channel.updated) never wedge or drop in-flight prepares (F06).
export async function runBrowserTakePrepare(params: {
  libraryId: string | null;
  hubName: string;
  targetCount: number;
  prepareFn: (signal: AbortSignal) => Promise<CheckedBrowserOriginal[]>;
}): Promise<void> {
  const rec = ensureRecord(params.libraryId);
  if (rec.state.activeBrowserPrepare || rec.state.activePublish) {
    return;
  }
  revokeBrowserOriginals(rec.state.browserOriginals);
  const runToken = ++nextPublishRunToken;
  const controller = new AbortController();
  const activeBrowserPrepare: TakeActiveBrowserPrepare = {
    runToken,
    targetCount: params.targetCount,
    controller
  };
  rec.state = {
    ...rec.state,
    open: true,
    phase: 'publishing',
    publishError: '',
    publishResult: null,
    doneNames: [],
    browserOriginals: [],
    browserDispatchActive: false,
    activeBrowserPrepare
  };
  emit(rec);

  try {
    const checked = await params.prepareFn(controller.signal);
    if (
      controller.signal.aborted ||
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeBrowserPrepare?.runToken !== runToken
    ) {
      revokeBrowserOriginals(checked);
      return;
    }
    rec.state = {
      ...rec.state,
      activeBrowserPrepare: null,
      phase: 'done',
      browserOriginals: checked,
      browserDispatchActive: checked.some((item) => item.status === 'queued'),
      publishError: ''
    };
    emit(rec);
  } catch (err) {
    if (
      sessions.get(keyFor(params.libraryId)) !== rec ||
      rec.state.activeBrowserPrepare?.runToken !== runToken
    ) {
      return;
    }
    const classified = classifyTakeError(err, params.hubName);
    rec.state = {
      ...rec.state,
      activeBrowserPrepare: null,
      phase: 'result',
      browserOriginals: [],
      browserDispatchActive: false,
      publishError: classified.kind === 'cancelled' ? 'Download cancelled.' : classified.message
    };
    emit(rec);
  }
}

export function cancelBrowserTakePrepare(libraryId: string | null): boolean {
  const rec = sessions.get(keyFor(libraryId));
  const active = rec?.state.activeBrowserPrepare;
  if (!rec || !active) return false;
  active.controller.abort();
  rec.state = {
    ...rec.state,
    activeBrowserPrepare: null,
    phase: 'result',
    browserOriginals: [],
    browserDispatchActive: false,
    publishError: 'Download cancelled.'
  };
  emit(rec);
  return true;
}
