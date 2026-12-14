import { HttpError, postItem, type UploadProgress } from './api';
import { detectDefaultDevice } from './format';
import { enqueueOfflineDrop, MAX_OFFLINE_QUEUE_BYTES } from './offline';
import type { CapturePost } from './stagedFiles';
import type { Channel, Item, QueuedDrop } from './types';

interface Destination {
  libraryId: string | null;
  channel: Channel;
  threadId: string | null;
  isCurrent: () => boolean;
  onProgress: (progress: UploadProgress) => void;
}

export function channelCapture({ libraryId, channel, threadId, isCurrent, onProgress }: Destination) {
  let previous: QueuedDrop | undefined;

  return async ({ body, files }: CapturePost): Promise<Item | QueuedDrop> => {
    let authError = previous?.lastError;
    // Once a split is queued, later files must not overtake it during a reconnect.
    if (!previous) {
      try {
        return await postItem(channel.id, {
          body, threadId, onProgress,
          files: files.map(file => ({ file, name: file.name, type: file.type }))
        });
      } catch (err) {
        if (!isCurrent()) throw err;
        if (err instanceof HttpError) {
          if (err.status !== 401 && err.status !== 403) throw err;
          authError = err.message || 'Sign in required';
        }
      }
    }
    if (files.reduce((sum, file) => sum + file.size, 0) > MAX_OFFLINE_QUEUE_BYTES) {
      throw new Error('Offline: files over 25 MB require an active hub connection');
    }
    const created = Math.max(Date.now(), previous ? Date.parse(previous.createdAt) + 1 : 0);
    const drop: QueuedDrop = {
      id: crypto.randomUUID?.() ?? `${created}-${Math.random()}`,
      libraryId: libraryId ?? undefined,
      channelSlug: channel.slug,
      channelId: channel.id,
      threadId,
      body,
      files: files.map(blob => ({ blob, name: blob.name, type: blob.type, size: blob.size })),
      createdAt: new Date(created).toISOString(),
      sourceDevice: detectDefaultDevice(),
      state: authError ? 'auth_required' : 'queued',
      lastError: authError,
      attempts: authError ? 1 : 0
    };
    await enqueueOfflineDrop(drop);
    previous = drop;
    return drop;
  };
}
