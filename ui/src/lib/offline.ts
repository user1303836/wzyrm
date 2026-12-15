import type { BootstrapResponse, Channel, Item, QueuedDrop } from './types';
import type { ChannelIndex } from './channels';

const DB_NAME = 'wzyrm_cache_v1';
const DB_VERSION = 1;
const STORE_KV = 'kv';
const STORE_FEEDS = 'feeds';
const STORE_OUTBOX = 'outbox';
const LIBRARY_ID_KEY = 'wzyrm_library_id';

export const MAX_OFFLINE_QUEUE_BYTES = 25 * 1024 * 1024; // 25 MB per queued offline item

let connection: Promise<IDBDatabase> | undefined;
let storageWarningHandler: ((msg: string) => void) | null = null;
let lastStorageWarnAt = 0;

export function setOfflineStorageErrorHandler(fn: ((msg: string) => void) | null): void {
  storageWarningHandler = fn;
}

function describeStorageError(err: unknown, fallback: string): string {
  const name = err && typeof err === 'object' && 'name' in err ? String((err as { name?: unknown }).name) : '';
  if (name === 'QuotaExceededError') {
    return 'Browser storage is full — free some space to keep offline captures.';
  }
  if (err instanceof Error && err.message) return err.message;
  return fallback;
}

function reportCacheWriteWarning(err: unknown): void {
  if (!storageWarningHandler) return;
  const now = Date.now();
  if (now - lastStorageWarnAt < 15000) return;
  lastStorageWarnAt = now;
  storageWarningHandler(describeStorageError(err, 'Could not write local offline cache'));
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
      reject(new Error('Browser offline storage (IndexedDB) is unavailable'));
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
    req.onerror = () => reject(req.error);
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
      req.onerror = () => reject(req.error);
    });
  } catch {
    return null;
  }
}

async function idbPutStrict(store: string, key: string | null, value: unknown): Promise<void> {
  const db = await openIDB();
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(store, 'readwrite');
    const os = tx.objectStore(store);
    const req = key !== null ? os.put(value, key) : os.put(value);
    tx.oncomplete = () => resolve();
    req.onerror = () => reject(req.error ?? new Error('IndexedDB write failed'));
    tx.onabort = () => reject(tx.error ?? new Error('IndexedDB transaction aborted'));
  });
}

async function idbPutSoft(store: string, key: string | null, value: unknown): Promise<void> {
  try {
    await idbPutStrict(store, key, value);
  } catch (err) {
    reportCacheWriteWarning(err);
  }
}

async function idbDelete(store: string, key: string): Promise<void> {
  const db = await openIDB();
  await new Promise<void>((resolve, reject) => {
    const tx = db.transaction(store, 'readwrite');
    tx.objectStore(store).delete(key);
    tx.oncomplete = () => resolve();
    tx.onabort = () => reject(tx.error ?? new Error('IndexedDB transaction aborted'));
  });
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
  try {
    const db = await openIDB();
    // Read and update in one transaction so a second window can't resurrect a sent drop.
    const tx = db.transaction([STORE_FEEDS, STORE_OUTBOX], 'readwrite');
    tx.onabort = () => reportCacheWriteWarning(tx.error);
    const feeds = tx.objectStore(STORE_FEEDS);
    for (const [oldSlug, slug] of index.renamed) {
      const from = scopedFeedKey(`ch:${oldSlug}:`, libraryId);
      const to = scopedFeedKey(`ch:${slug}:`, libraryId);
      const request = feeds.openCursor(IDBKeyRange.bound(from, from + '\uffff'));
      request.onsuccess = () => {
        const cursor = request.result;
        if (!cursor) return;
        feeds.put((cursor.value as Item[]).map(index.item), to + String(cursor.key).slice(from.length));
        cursor.delete();
        cursor.continue();
      };
    }
    const outbox = tx.objectStore(STORE_OUTBOX).openCursor();
    outbox.onsuccess = () => {
      const cursor = outbox.result;
      if (!cursor) return;
      const drop = cursor.value as QueuedDrop;
      if (drop.libraryId === libraryId) {
        const next = index.drop(drop);
        if (drop !== next) cursor.update(next);
      }
      cursor.continue();
    };
  } catch (err) {
    reportCacheWriteWarning(err);
  }
}

const sessionDrops = new Map<string, QueuedDrop>();
const persisted = new Map<string, QueuedDrop>();

export const outboxSignal = 'wzyrm_outbox_change';

function signalChange() {
  try { localStorage.setItem(outboxSignal, crypto.randomUUID()); } catch {}
}

// A rejected or aborted transaction must keep the original File objects alive.
export async function enqueueOfflineDrop(drop: QueuedDrop): Promise<QueuedDrop> {
  const { memoryOnly, ...value } = drop;
  const normalized: QueuedDrop = {
    ...value,
    libraryId: drop.libraryId ?? getStoredLibraryId() ?? undefined,
    state: drop.state ?? 'queued',
    attempts: drop.attempts ?? 0
  };
  try {
    if (drop.files.reduce((size, f) => size + f.size, 0) > MAX_OFFLINE_QUEUE_BYTES) {
      throw new Error('Files over 25 MB are held in this window.');
    }
    await idbPutStrict(STORE_OUTBOX, null, normalized);
    persisted.set(drop.id, normalized);
    sessionDrops.delete(drop.id);
    signalChange();
  } catch (err) {
    normalized.memoryOnly = describeStorageError(err, 'Local storage unavailable');
    normalized.state = 'needs_attention';
    sessionDrops.set(drop.id, normalized);
  }
  return normalized;
}

export const updateOfflineDrop = enqueueOfflineDrop;

export async function listOfflineDrops(libraryId?: string | null): Promise<QueuedDrop[]> {
  const active = libraryId !== undefined ? libraryId : getStoredLibraryId();
  try {
    const db = await openIDB();
    const all = await new Promise<QueuedDrop[]>((resolve, reject) => {
      const tx = db.transaction(STORE_OUTBOX, 'readonly');
      const req = tx.objectStore(STORE_OUTBOX).getAll();
      req.onsuccess = () => resolve((req.result as QueuedDrop[]) ?? []);
      req.onerror = () => reject(req.error);
    });
    persisted.clear();
    for (const drop of all) persisted.set(drop.id, drop);
  } catch (error) {
    reportCacheWriteWarning(error);
  }
  const drops = new Map(persisted);
  for (const [id, drop] of sessionDrops) drops.set(id, drop);
  return [...drops.values()].filter(d => !d.libraryId || d.libraryId === active)
    .sort((a, b) => a.createdAt.localeCompare(b.createdAt));
}

export function transferSummary(drops: QueuedDrop[]) {
  const failed = drops.filter(d => d.state === 'needs_attention' || d.state === 'auth_required').length;
  const waiting = drops.length - failed;
  return {
    tone: failed ? 'danger' : 'warn',
    label: [waiting && `${waiting} waiting`, failed && `${failed} ${failed === 1 ? 'needs' : 'need'} attention`]
      .filter(Boolean).join(' · ')
  };
}

export function transferFiles(drop: QueuedDrop) {
  return drop.files.map(f => f.blob instanceof File && f.blob.name === f.name
    ? f.blob : new File([f.blob], f.name, { type: f.type }));
}

export function changeDestination(drop: QueuedDrop, channel: Pick<Channel, 'id' | 'slug'>): QueuedDrop {
  return {
    ...drop, channelId: channel.id, channelSlug: channel.slug,
    threadId: drop.channelId === channel.id ? drop.threadId : null,
    state: 'needs_attention', lastError: 'Destination changed. Retry to save.'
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
  if (!sessionDrops.has(id) || persisted.has(id)) {
    await idbDelete(STORE_OUTBOX, id);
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
