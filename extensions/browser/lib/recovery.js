import { DEFAULT_CHANNEL, createMultipartItem, createTextItem, fetchChannels, isPermanentChannel, normalizeHubUrl } from './api.js';

const memory = new Map();

function outbox(operation) {
  return new Promise((resolve, reject) => {
    const open = indexedDB.open('wzyrm_clips', 1);
    open.onupgradeneeded = () => open.result.createObjectStore('outbox', { keyPath: 'captureId' });
    open.onerror = () => reject(open.error);
    open.onsuccess = () => {
      const db = open.result;
      try {
        const tx = db.transaction('outbox', 'readwrite');
        const request = operation(tx.objectStore('outbox'));
        tx.oncomplete = () => resolve(request.result);
        tx.onabort = () => reject(tx.error);
      } catch (error) {
        reject(error);
      } finally {
        db.close();
      }
    };
  });
}

export async function unsentClips(config) {
  const hub = normalizeHubUrl(config.hubUrl);
  const clips = await outbox(store => store.getAll()).catch(() => []);
  const all = new Map(clips.map(clip => [clip.captureId, clip]));
  for (const [id, clip] of memory) all.set(id, clip);
  return [...all.values()].filter(clip => clip.hub === hub).sort((a, b) => a.created - b.created);
}

export async function resolveDefaultChannel(config) {
  const channels = await fetchChannels(config).catch(err => {
    // Write-only tokens can still post to the standard destination.
    if (err.status === 403) return [{ slug: DEFAULT_CHANNEL }];
    throw err;
  });
  const target = channels.find(isPermanentChannel);
  if (!target) throw new Error('This hub has no permanent channel. Create one and retry.');
  return target;
}

export async function retryClip(config, clip) {
  if (normalizeHubUrl(config.hubUrl) !== clip.hub) throw new Error('Reconnect to the original hub to retry.');
  if (!clip.channel) {
    const target = await resolveDefaultChannel(config);
    clip.channel = target.slug;
    clip.channelId = target.id;
    await remember(clip);
  }
  const send = clip.files.length ? createMultipartItem : createTextItem;
  const item = await send(config, clip.channelId || clip.channel, clip);
  memory.delete(clip.captureId);
  await outbox(store => store.delete(clip.captureId)).catch(() => {});
  return item;
}

async function remember(clip) {
  await outbox(store => store.put(clip)).catch(() => memory.set(clip.captureId, clip));
}

export async function saveClip(config, channel, { channelId, body, files = [] }) {
  const clip = { captureId: crypto.randomUUID(), hub: normalizeHubUrl(config.hubUrl), channel, channelId, body, files, created: Date.now() };
  // Closing a popup or suspending a worker can interrupt an in-flight request.
  await remember(clip);
  return retryClip(config, clip);
}
