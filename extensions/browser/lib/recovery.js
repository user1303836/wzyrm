import { createMultipartItem, createTextItem, normalizeHubUrl } from './api.js';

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

export async function retryClip(config, clip) {
  if (normalizeHubUrl(config.hubUrl) !== clip.hub) throw new Error('Reconnect to the original hub to retry.');
  const send = clip.files.length ? createMultipartItem : createTextItem;
  const item = await send(config, clip.channel, clip);
  memory.delete(clip.captureId);
  await outbox(store => store.delete(clip.captureId)).catch(() => {});
  return item;
}

export async function saveClip(config, channel, { body, files = [] }) {
  const clip = { captureId: crypto.randomUUID(), hub: normalizeHubUrl(config.hubUrl), channel, body, files, created: Date.now() };
  // Closing a popup or suspending a worker can interrupt an in-flight request.
  await outbox(store => store.put(clip)).catch(() => memory.set(clip.captureId, clip));
  return retryClip(config, clip);
}
