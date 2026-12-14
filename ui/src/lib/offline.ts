import type { BootstrapResponse, Item, QueuedDrop } from './types';

const DB_NAME = 'wzyrm_cache_v1';
const DB_VERSION = 1;
const STORE_KV = 'kv';
const STORE_FEEDS = 'feeds';
const STORE_OUTBOX = 'outbox';

export const MAX_OFFLINE_QUEUE_BYTES = 25 * 1024 * 1024; // 25 MB per queued offline item

let connection: Promise<IDBDatabase> | undefined;

function openIDB(): Promise<IDBDatabase> {
  if (connection) return connection;
  connection = new Promise<IDBDatabase>((resolve, reject) => {
    if (typeof indexedDB === 'undefined') {
      reject(new Error('indexedDB unavailable'));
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
      db.onclose = () => { connection = undefined; };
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

async function idbPut(store: string, key: string | null, value: unknown): Promise<void> {
  try {
    const db = await openIDB();
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(store, 'readwrite');
      const os = tx.objectStore(store);
      const req = key !== null ? os.put(value, key) : os.put(value);
      req.onsuccess = () => resolve();
      req.onerror = () => reject(req.error);
    });
  } catch {
    // Non-fatal in private browsing / restricted contexts
  }
}

async function idbDelete(store: string, key: string): Promise<void> {
  try {
    const db = await openIDB();
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction(store, 'readwrite');
      const req = tx.objectStore(store).delete(key);
      req.onsuccess = () => resolve();
      req.onerror = () => reject(req.error);
    });
  } catch {}
}

export async function loadCachedBootstrap(): Promise<BootstrapResponse | null> {
  return idbGet<BootstrapResponse>(STORE_KV, 'bootstrap');
}

export async function saveCachedBootstrap(data: BootstrapResponse): Promise<void> {
  return idbPut(STORE_KV, 'bootstrap', data);
}

export async function loadCachedFeed(feedKey: string): Promise<Item[] | null> {
  return idbGet<Item[]>(STORE_FEEDS, feedKey);
}

export async function saveCachedFeed(feedKey: string, items: Item[]): Promise<void> {
  // Keep latest 150 items cached per feed for instant 0ms channel switching
  return idbPut(STORE_FEEDS, feedKey, items.slice(0, 150));
}

export async function enqueueOfflineDrop(drop: QueuedDrop): Promise<void> {
  return idbPut(STORE_OUTBOX, null, drop);
}

export async function listOfflineDrops(): Promise<QueuedDrop[]> {
  try {
    const db = await openIDB();
    return await new Promise((resolve, reject) => {
      const tx = db.transaction(STORE_OUTBOX, 'readonly');
      const req = tx.objectStore(STORE_OUTBOX).getAll();
      req.onsuccess = () => {
        const list = (req.result as QueuedDrop[]) ?? [];
        list.sort((a, b) => a.createdAt.localeCompare(b.createdAt));
        resolve(list);
      };
      req.onerror = () => reject(req.error);
    });
  } catch {
    return [];
  }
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
  const urls = dropObjectUrls.get(id);
  if (urls) {
    for (const u of urls) URL.revokeObjectURL(u);
    dropObjectUrls.delete(id);
  }
  return idbDelete(STORE_OUTBOX, id);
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
    _queueId: drop.id
  };
}
