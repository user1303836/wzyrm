import type { BootstrapResponse, Channel, Item, QueuedDrop } from './types';
import type { ChannelIndex } from './channels';

const DB_NAME = 'wzyrm_cache_v1';
const DB_VERSION = 1;
const STORE_KV = 'kv';
const STORE_FEEDS = 'feeds';
const STORE_OUTBOX = 'outbox';
const LIBRARY_ID_KEY = 'wzyrm_library_id';

let connection: Promise<IDBDatabase> | undefined;
let storageWarningHandler: ((msg: string) => void) | null = null;
let lastStorageWarnAt = 0;

export function setOfflineStorageErrorHandler(fn: ((msg: string) => void) | null): void {
  storageWarningHandler = fn;
}

const RAW_STORAGE_ERROR_RE =
  /\b(indexeddb|idb[a-z]*|datacloneerror|invalidstateerror|unknownerror|aborterror|transactioninactiveerror|readonlyerror|constrainterror|versionerror|notfounderror|securityerror|notreadableerror|domexception)\b|object\s+store|blob\/file|could not be cloned|transaction aborted|failed to execute\b/i;

function isQuotaStorageError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const name = 'name' in err ? String((err as { name?: unknown }).name) : '';
  if (name === 'QuotaExceededError' || name === 'NS_ERROR_DOM_QUOTA_REACHED') return true;
  const code = 'code' in err ? (err as { code?: unknown }).code : undefined;
  if (code === 22 || code === 1014) return true;
  const message = 'message' in err ? String((err as { message?: unknown }).message) : '';
  return /\bQuotaExceededError\b|quota\s+exceeded/i.test(message);
}

function isAttachmentStorageError(err: unknown): boolean {
  if (!err || typeof err !== 'object') return false;
  const name = 'name' in err ? String((err as { name?: unknown }).name) : '';
  if (name === 'DataCloneError') return true;
  const message = 'message' in err ? String((err as { message?: unknown }).message) : '';
  return /\b(blob|file)\b|object\s+store|could not be cloned/i.test(message);
}

function storageFallbackForDrop(drop: { files?: QueuedDrop['files'] }): string {
  const count = drop.files?.length ?? 0;
  if (count === 1) return "Local storage couldn't save the attached file offline.";
  if (count > 1) return "Local storage couldn't save the attached files offline.";
  return "Local storage couldn't save this capture offline.";
}

function ensureSentence(text: string): string {
  const clean = text.trim();
  if (!clean) return '';
  return /[.!?]$/.test(clean) ? clean : `${clean}.`;
}

export function describeStorageError(err: unknown, fallback?: string): string {
  if (isQuotaStorageError(err)) {
    return 'Browser storage is full — free some space to keep offline captures.';
  }
  if (fallback) return fallback;
  if (isAttachmentStorageError(err)) {
    return "Local storage couldn't save the attached files offline.";
  }
  return "Local storage couldn't save this capture offline.";
}

export function formatMemoryOnlyNotice(
  drop: Pick<QueuedDrop, 'memoryOnly' | 'state' | 'sentItemId' | 'uploading'> & { files?: QueuedDrop['files'] },
  opts?: { includeRetry?: boolean }
): string {
  if (!drop.memoryOnly) return '';
  const raw = RAW_STORAGE_ERROR_RE.test(drop.memoryOnly) ? storageFallbackForDrop(drop) : drop.memoryOnly;
  const reason = ensureSentence(raw);
  if (drop.sentItemId) return reason;
  const retry = opts?.includeRetry ?? (!drop.uploading && drop.state !== 'editing');
  if (!retry) return `${reason} Keep this window open until saved.`;
  const nextStep = drop.state === 'auth_required'
    ? 'Sign in and choose Retry to send.'
    : 'Reconnect and choose Retry to send.';
  return `${reason} Keep this window open until saved. ${nextStep}`;
}

function reportCacheWriteWarning(err: unknown): void {
  if (!storageWarningHandler) return;
  const now = Date.now();
  if (now - lastStorageWarnAt < 15000) return;
  lastStorageWarnAt = now;
  storageWarningHandler(describeStorageError(err, 'Could not update the local offline cache.'));
}

export function getStoredLibraryId(): string | null {
  try {
    const v = localStorage.getItem(LIBRARY_ID_KEY)?.trim();
    return v || null;
  } catch {
    return null;
  }
}

export function setStoredLibraryId(libraryId: string | null): void {
  try {
    if (libraryId && libraryId.trim()) {
      localStorage.setItem(LIBRARY_ID_KEY, libraryId.trim());
    } else {
      localStorage.removeItem(LIBRARY_ID_KEY);
    }
  } catch {}
}

function scopedBootstrapKey(libraryId?: string | null): string {
  const lib = libraryId ?? getStoredLibraryId();
  return lib ? `bootstrap:${lib}` : 'bootstrap';
}

function scopedFeedKey(feedKey: string, libraryId?: string | null): string {
  const lib = libraryId ?? getStoredLibraryId();
  return lib ? `lib:${lib}:${feedKey}` : feedKey;
}

function openIDB(): Promise<IDBDatabase> {
  if (connection) return connection;
  connection = new Promise<IDBDatabase>((resolve, reject) => {
    if (typeof indexedDB === 'undefined') {
      reject(new Error('Local offline storage is unavailable.'));
      return;
    }
    const req = indexedDB.open(DB_NAME, DB_VERSION);
    req.onupgradeneeded = () => {
      const db = req.result;
      if (!db.objectStoreNames.contains(STORE_KV)) db.createObjectStore(STORE_KV);
      if (!db.objectStoreNames.contains(STORE_FEEDS)) db.createObjectStore(STORE_FEEDS);
      if (!db.objectStoreNames.contains(STORE_OUTBOX)) db.createObjectStore(STORE_OUTBOX, { keyPath: 'id' });
    };
    req.onsuccess = () => {
      const db = req.result;
      db.onclose = () => {
        connection = undefined;
      };
      db.onversionchange = () => {
        db.close();
        connection = undefined;
      };
      resolve(db);
    };
    req.onerror = () => reject(req.error ?? new Error('Local offline storage is unavailable.'));
  }).catch((err) => {
    connection = undefined;
    throw err;
  });
  return connection;
}

async function idbGet<T>(store: string, key: string): Promise<T | null> {
  try {
    const db = await openIDB();
    return await new Promise((resolve, reject) => {
      const tx = db.transaction(store, 'readonly');
      const req = tx.objectStore(store).get(key);
      req.onsuccess = () => resolve((req.result as T) ?? null);
      req.onerror = () => reject(req.error ?? new Error('Local offline storage is unavailable.'));
    });
  } catch {
    return null;
  }
}

async function writeTransaction(store: string, write: (os: IDBObjectStore) => void): Promise<void> {
  const db = await openIDB();
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(store, 'readwrite', store === STORE_OUTBOX ? { durability: 'strict' } : undefined);
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error ?? new Error('Local offline storage could not finish saving.'));
    try {
      write(tx.objectStore(store));
    } catch (error) {
      try { tx.abort(); } catch {}
      reject(error);
    }
  });
}

async function idbPutSoft(store: string, key: string | null, value: unknown): Promise<void> {
  try {
    await writeTransaction(store, os => os.put(value, key ?? undefined));
  } catch (err) {
    reportCacheWriteWarning(err);
  }
}

type CachedBootstrap = BootstrapResponse & { cacheHub?: string };

export async function loadCachedBootstrap(libraryId?: string | null, hub?: string): Promise<BootstrapResponse | null> {
  const lib = libraryId ?? getStoredLibraryId();
  const matches = (entry: CachedBootstrap) => !hub || (entry.cacheHub ?? location.origin) === hub;
  if (lib) {
    const scoped = await idbGet<CachedBootstrap>(STORE_KV, scopedBootstrapKey(lib));
    if (scoped) return matches(scoped) ? scoped : null;
  }
  const legacy = await idbGet<CachedBootstrap>(STORE_KV, 'bootstrap');
  if (legacy && !matches(legacy)) return null;
  if (legacy && lib) {
    const legacyLib = legacy.server_info?.library_id ?? legacy.status?.hub?.library_id ?? null;
    if (legacyLib && legacyLib !== lib) return null;
  }
  return legacy;
}

export async function saveCachedBootstrap(
  data: BootstrapResponse,
  libraryId?: string | null,
  hub?: string
): Promise<void> {
  const lib = libraryId ?? data.server_info?.library_id ?? data.status?.hub?.library_id ?? getStoredLibraryId();
  if (lib) setStoredLibraryId(lib);
  return idbPutSoft(STORE_KV, scopedBootstrapKey(lib), { ...data, cacheHub: hub });
}

export async function loadCachedFeed(
  feedKey: string,
  libraryId?: string | null
): Promise<Item[] | null> {
  const lib = libraryId ?? getStoredLibraryId();
  if (lib) {
    const scoped = await idbGet<Item[]>(STORE_FEEDS, scopedFeedKey(feedKey, lib));
    if (scoped) return scoped;
    return null;
  }
  return idbGet<Item[]>(STORE_FEEDS, feedKey);
}

export async function saveCachedFeed(
  feedKey: string,
  items: Item[],
  libraryId?: string | null,
  limit = 150
): Promise<void> {
  return idbPutSoft(STORE_FEEDS, scopedFeedKey(feedKey, libraryId), items.slice(0, limit));
}

export async function renameCachedChannels(libraryId: string, index: ChannelIndex): Promise<void> {
  return remapCachedChannels(libraryId, index);
}

export async function remapCachedChannels(
  libraryId: string,
  index: ChannelIndex,
  invalidSlugs?: Iterable<string>
): Promise<void> {
  const dropSlugs = new Set<string>();
  for (const slug of invalidSlugs ?? []) {
    if (slug) dropSlugs.add(slug.toLowerCase());
  }
  let memoryChanged = false;
  for (const [id, drop] of sessionDrops) {
    if (drop.libraryId === libraryId) {
      const next = index.drop(drop);
      if (next !== drop) {
        sessionDrops.set(id, next);
        memoryChanged = true;
      }
    }
  }
  try {
    const db = await openIDB();
    // Read and update in one transaction so a second window can't resurrect a sent drop.
    const updatedOutbox: QueuedDrop[] = [];
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction([STORE_FEEDS, STORE_OUTBOX], 'readwrite');
      tx.oncomplete = () => resolve();
      tx.onabort = () => reject(tx.error ?? new Error('Local offline storage could not finish saving.'));
      const feeds = tx.objectStore(STORE_FEEDS);
      const libPrefix = scopedFeedKey('', libraryId);
      const feedReq = feeds.openCursor(
        libPrefix ? IDBKeyRange.bound(libPrefix, libPrefix + '\uffff') : undefined
      );
      feedReq.onsuccess = () => {
        const cursor = feedReq.result;
        if (!cursor) return;
        const fullKey = String(cursor.key);
        const relKey = libPrefix && fullKey.startsWith(libPrefix) ? fullKey.slice(libPrefix.length) : fullKey;
        const rows = cursor.value as Item[];
        const chMatch = relKey.match(/^ch:([^:]+):(.*)$/);
        if (chMatch) {
          const [, slug, rest] = chMatch;
          if (dropSlugs.has(slug.toLowerCase())) {
            cursor.delete();
          } else {
            const nextSlug = index.renamed.get(slug) ?? index.renamed.get(slug.toLowerCase());
            if (nextSlug && nextSlug !== slug) {
              if (dropSlugs.has(nextSlug.toLowerCase())) {
                cursor.delete();
              } else {
                feeds.put(rows.map(index.item), scopedFeedKey(`ch:${nextSlug}:${rest}`, libraryId));
                cursor.delete();
              }
            }
          }
        } else if (Array.isArray(rows)) {
          const nextRows = rows.map(index.item);
          if (nextRows.some((row, i) => row !== rows[i])) cursor.update(nextRows);
        }
        cursor.continue();
      };

      const outboxReq = tx.objectStore(STORE_OUTBOX).openCursor();
      outboxReq.onsuccess = () => {
        const cursor = outboxReq.result;
        if (!cursor) return;
        const drop = cursor.value as QueuedDrop;
        if (!drop.libraryId || drop.libraryId === libraryId) {
          const next = index.drop(drop);
          if (drop !== next) {
            cursor.update(next);
            updatedOutbox.push(next);
          }
        }
        cursor.continue();
      };
    });
    for (const drop of updatedOutbox) persisted.set(drop.id, drop);
    if (updatedOutbox.length || memoryChanged) signalChange();
  } catch (err) {
    reportCacheWriteWarning(err);
  }
}

const sessionDrops = new Map<string, QueuedDrop>();
const persisted = new Map<string, QueuedDrop>();
const uploading = new Set<string>();
const writing = new Set<QueuedDrop>();
let flushingMemory: Promise<void> | undefined;

export const outboxSignal = 'wzyrm_outbox_change';

function signalChange() {
  try { localStorage.setItem(outboxSignal, crypto.randomUUID()); } catch {}
}

// Commit the entire split before transmitting its first file.
export async function stageOfflineDrops(
  drops: QueuedDrop[],
  mode: 'stage' | 'restore' | 'edit' = 'stage',
  replaced: string[] = [],
  allowedEditChannelIds?: Iterable<string>
): Promise<QueuedDrop[]> {
  const copies: QueuedDrop[] = drops.map(({ memoryOnly, uploading, ...drop }) => ({
    ...drop,
    libraryId: drop.libraryId ?? getStoredLibraryId() ?? undefined,
    state: drop.state ?? 'queued',
    attempts: drop.attempts ?? 0
  }));
  for (const drop of copies) writing.add(drop);
  try {
    let stale = false;
    await writeTransaction(STORE_OUTBOX, store => {
      if (mode !== 'edit') {
        for (const id of replaced) store.delete(id);
        for (const drop of copies) store.put(drop);
        return;
      }
      // A delayed draft write must not recreate a discarded or resubmitted transfer.
      const [edit] = copies;
      const allowedChannels = new Set<string>([edit.channelId, ...(allowedEditChannelIds ?? [])]);
      const request = store.get(edit.id);
      request.onsuccess = () => {
        const current = request.result as QueuedDrop | undefined;
        if (current?.state === 'editing' && allowedChannels.has(current.channelId)) {
          for (const id of replaced) {
            if (id !== edit.id) store.delete(id);
          }
          store.put(edit);
        } else {
          stale = true;
        }
      };
    });
    if (stale) return [];
    for (const drop of copies) {
      persisted.set(drop.id, drop);
      sessionDrops.delete(drop.id);
      releaseDropUrls(drop.id);
    }
    signalChange();
  } catch (err) {
    // Never transmit a combined save if rollback left its individual transfers on disk.
    if (replaced.some(id => !sessionDrops.has(id) || persisted.has(id))) {
      throw new Error(describeStorageError(err, 'Could not combine transfers. Try again.'));
    }
    if (mode === 'restore') throw new Error(describeStorageError(err, 'Could not pause this transfer for editing.'));
    for (const drop of copies) holdInMemory(drop, describeStorageError(err, storageFallbackForDrop(drop)));
  } finally {
    for (const drop of copies) writing.delete(drop);
  }
  for (const id of replaced) {
    persisted.delete(id);
    sessionDrops.delete(id);
    releaseDropUrls(id);
  }
  return copies;
}

function holdInMemory(drop: QueuedDrop, reason: string) {
  const previous = sessionDrops.get(drop.id);
  if (!previous || previous.files.length !== drop.files.length ||
      drop.files.some((file, i) => file.blob !== previous.files[i].blob)) releaseDropUrls(drop.id);
  drop.memoryOnly = reason;
  if (drop.state !== 'editing') drop.state = 'needs_attention';
  sessionDrops.set(drop.id, drop);
  return drop;
}

export async function enqueueOfflineDrop(drop: QueuedDrop): Promise<QueuedDrop> {
  return (await stageOfflineDrops([drop]))[0];
}

export async function reviseRejectedDrop(drop: QueuedDrop, body: string) {
  if (drop.memoryOnly && sessionDrops.has(drop.id)) return holdInMemory({ ...drop, body }, drop.memoryOnly);
  let revised: QueuedDrop | undefined;
  await writeTransaction(STORE_OUTBOX, store => {
    const request = store.get(drop.id);
    request.onsuccess = () => {
      const current = request.result as QueuedDrop | undefined;
      if (current?.state !== 'needs_attention' || current.sentItemId || current.libraryId !== drop.libraryId ||
          current.channelId !== drop.channelId || current.body !== drop.body || current.createdAt !== drop.createdAt) return;
      revised = { ...current, body };
      store.put(revised);
    };
  });
  if (revised) {
    persisted.set(drop.id, revised);
    signalChange();
  }
  return revised;
}

export async function updateOfflineDrop(drop: QueuedDrop): Promise<QueuedDrop> {
  if (drop.memoryOnly && flushingMemory) await flushingMemory;
  return drop.memoryOnly && sessionDrops.has(drop.id) ? holdInMemory(drop, drop.memoryOnly) : enqueueOfflineDrop(drop);
}

export async function editOfflineDrop(drop: QueuedDrop) {
  if (drop.sentItemId || drop.uploading) throw new Error('This transfer is already saving.');
  if (drop.state === 'editing') return drop;
  const draftKey = drop.threadId ? `thread:${drop.threadId}` :
    drop.replyTo ? `reply:${drop.replyTo.id}` : `channel:${drop.channelId}`;
  // A queued disk copy must stop retrying before its files can be edited.
  const mode = drop.memoryOnly && !persisted.has(drop.id) ? 'stage' : 'restore';
  return (await stageOfflineDrops([{ ...drop, draftKey, state: 'editing', lastError: undefined }], mode))[0];
}

export function canRetryDrop(drop: QueuedDrop, includeFailed = false) {
  return !drop.uploading && drop.state !== 'editing' && (includeFailed || !drop.state || drop.state === 'queued');
}

export function unsafeToClose() {
  return !!(sessionDrops.size || writing.size || uploading.size);
}

export function flushMemoryDrops() {
  if (flushingMemory || !sessionDrops.size) return flushingMemory;
  const pending = new Set(Array.from(writing, drop => drop.id));
  const drops = [...sessionDrops.values()].filter(drop => !pending.has(drop.id));
  if (drops.length) flushingMemory = stageOfflineDrops(drops).then(() => { flushingMemory = undefined; });
  return flushingMemory;
}

export function protectOutbox(event: BeforeUnloadEvent, busy = false) {
  if (!busy && !unsafeToClose()) return;
  event.preventDefault();
  event.returnValue = true;
  return flushMemoryDrops();
}

const uploadLock = (id: string) => 'wzyrm:upload:' + id;

async function withBrowserLock<T>(name: string, run: () => Promise<T>, ifAvailable = false) {
  let entered = false;
  try {
    if (navigator.locks) return await navigator.locks.request(name, { ifAvailable }, lock => {
      entered = true;
      if (!lock) throw new Error('This transfer is already saving.');
      return run();
    });
  } catch (error) {
    // A browser can block the API. Never repeat an operation that already started.
    if (entered) throw error;
  }
  return run();
}

export function withOutboxLock(library: string | null, run: () => Promise<void>) {
  return withBrowserLock('wzyrm:outbox:' + library, run);
}

export async function duringUpload<T>(ids: string[], send: () => Promise<T>) {
  if (ids.some(id => uploading.has(id))) throw new Error('This transfer is already saving.');
  for (const id of ids) uploading.add(id);
  try {
    return await withBrowserLock(uploadLock(ids[0]), send, true);
  } finally {
    for (const id of ids) uploading.delete(id);
    signalChange();
  }
}

export async function listOfflineDrops(libraryId?: string | null): Promise<QueuedDrop[]> {
  const active = libraryId !== undefined ? libraryId : getStoredLibraryId();
  try {
    const db = await openIDB();
    const all = await new Promise<QueuedDrop[]>((resolve, reject) => {
      const tx = db.transaction(STORE_OUTBOX, 'readonly');
      const req = tx.objectStore(STORE_OUTBOX).getAll();
      req.onsuccess = () => resolve((req.result as QueuedDrop[]) ?? []);
      req.onerror = () => reject(req.error ?? new Error('Local offline storage is unavailable.'));
    });
    persisted.clear();
    for (const drop of all) persisted.set(drop.id, drop);
  } catch (error) {
    reportCacheWriteWarning(error);
  }
  const drops = new Map(persisted);
  for (const [id, drop] of sessionDrops) drops.set(id, drop);
  // Locks disappear with the uploading tab. A crash leaves a retryable row.
  const held = new Set<string>();
  if (drops.size) {
    try {
      const locks = await navigator.locks?.query();
      for (const lock of locks?.held ?? []) if (lock.name) held.add(lock.name);
    } catch {}
  }
  return [...drops.values()].filter(d => !d.libraryId || d.libraryId === active)
    .map(d => uploading.has(d.id) || held.has(uploadLock(d.id)) || (d.batchId && held.has(uploadLock(d.batchId)))
      ? { ...d, uploading: true } : d)
    .sort((a, b) => a.createdAt.localeCompare(b.createdAt));
}

export function transferSummary(drops: QueuedDrop[]) {
  const active = drops.filter(d => d.uploading).length;
  const editing = drops.filter(d => !d.uploading && d.state === 'editing').length;
  const failed = drops.filter(d => !d.uploading && (d.state === 'needs_attention' || d.state === 'auth_required')).length;
  const waiting = drops.length - failed - editing - active;
  return {
    tone: failed || drops.some(d => d.memoryOnly) ? 'danger' : 'warn',
    label: [active && `${active} uploading`, waiting && `${waiting} waiting`, editing && `${editing} editing`,
      failed && `${failed} ${failed === 1 ? 'needs' : 'need'} attention`]
      .filter(Boolean).join(' · ')
  };
}

export function transferFiles(drop: QueuedDrop) {
  return drop.files.map(f => f.blob instanceof File && f.blob.name === f.name
    ? f.blob : new File([f.blob], f.name, { type: f.type }));
}

export function changeDestination(drop: QueuedDrop, channel: Pick<Channel, 'id' | 'slug'>): QueuedDrop {
  const editing = drop.state === 'editing';
  return {
    ...drop, channelId: channel.id, channelSlug: channel.slug,
    threadId: drop.channelId === channel.id ? drop.threadId : null,
    replyTo: drop.channelId === channel.id ? drop.replyTo : undefined,
    draftKey: editing && drop.channelId !== channel.id ? `channel:${channel.id}` : drop.draftKey,
    state: editing ? 'editing' : 'needs_attention',
    lastError: editing ? undefined : 'Destination changed. Retry to save.'
  };
}

export async function claimLegacyDropsForLibrary(libraryId: string): Promise<void> {
  if (!libraryId) return;
  try {
    const all = await listOfflineDrops(libraryId);
    for (const drop of all) {
      if (!drop.libraryId) {
        await updateOfflineDrop({ ...drop, libraryId });
      }
    }
  } catch {}
}

const dropObjectUrls = new Map<string, string[]>();

function getOrCreateDropUrls(drop: QueuedDrop): string[] {
  const existing = dropObjectUrls.get(drop.id);
  if (existing && existing.length === drop.files.length) {
    return existing;
  }
  if (existing) {
    for (const u of existing) URL.revokeObjectURL(u);
  }
  const created = drop.files.map((f) => URL.createObjectURL(f.blob));
  dropObjectUrls.set(drop.id, created);
  return created;
}

export async function removeOfflineDrop(id: string): Promise<void> {
  if (sessionDrops.has(id) && flushingMemory) await flushingMemory;
  if (!sessionDrops.has(id) || persisted.has(id)) {
    await writeTransaction(STORE_OUTBOX, store => store.delete(id));
    persisted.delete(id);
    signalChange();
  }
  sessionDrops.delete(id);
  releaseDropUrls(id);
}

function releaseDropUrls(id: string) {
  const urls = dropObjectUrls.get(id);
  if (urls) {
    for (const u of urls) URL.revokeObjectURL(u);
    dropObjectUrls.delete(id);
  }
}

export function releaseUnusedDropUrls(drops: QueuedDrop[] = []) {
  const live = new Set(drops.map(d => d.id));
  for (const id of dropObjectUrls.keys()) if (!live.has(id)) releaseDropUrls(id);
}

export function queuedDropToOptimisticItem(drop: QueuedDrop): Item {
  const urls = getOrCreateDropUrls(drop);
  return {
    id: `queued-${drop.id}`,
    seq: 0,
    channel_id: drop.channelId,
    channel_slug: drop.channelSlug,
    thread_id: drop.threadId ?? null,
    author_kind: 'user',
    author_name: 'me',
    source_device: drop.sourceDevice,
    body: drop.body,
    pinned: false,
    created_at: drop.createdAt,
    updated_at: drop.createdAt,
    attachments: drop.files.map((f, idx) => ({
      id: `qatt-${drop.id}-${idx}`,
      item_id: `queued-${drop.id}`,
      kind: f.type.startsWith('image/')
        ? 'image'
        : f.type.startsWith('video/')
          ? 'video'
          : f.type.startsWith('audio/')
            ? 'audio'
            : 'file',
      storage_mode: 'managed',
      storage_backend: 'local',
      filename: f.name,
      mime_type: f.type || 'application/octet-stream',
      size_bytes: f.size,
      content_url: urls[idx],
      thumb_url: f.type.startsWith('image/') ? urls[idx] : undefined,
      created_at: drop.createdAt
    })),
    _queued: true,
    _queueId: drop.id,
    _queueState: drop.state ?? 'queued',
    _queueError: drop.lastError
  };
}
