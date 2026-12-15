import { HttpError, postItem, type UploadProgress } from './api';
import { detectDefaultDevice } from './format';
import { enqueueOfflineDrop } from './offline';
import type { CapturePost } from './stagedFiles';
import type { Channel, Item, QueuedDrop } from './types';

export const unavailableDestination = 'This channel or thread is unavailable. Choose another channel and try again.';

interface Destination {
  libraryId: string | null;
  channel: Pick<Channel, 'id' | 'slug'>;
  threadId: string | null;
  isCurrent: () => boolean;
  onProgress?: (progress: UploadProgress) => void;
}

export function channelCapture({ libraryId, channel, threadId, isCurrent, onProgress }: Destination) {
  let previous: QueuedDrop | undefined;

  return async ({ body, files }: CapturePost, retryId?: string): Promise<Item | QueuedDrop> => {
    const id = retryId ?? crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}`;
    let state = previous?.state ?? 'queued';
    let lastError = previous?.lastError;
    // Later parts of a split must not overtake an unsent file on reconnect.
    if (!previous) {
      try {
        return await postItem(channel.id, {
          captureId: id, body, threadId, onProgress,
          files: files.map(file => ({ file, name: file.name, type: file.type }))
        });
      } catch (err) {
        if (!isCurrent() || (err instanceof HttpError && err.data?.error === 'library_relocated')) throw err;
        if (err instanceof HttpError) {
          state = err.status === 401 ? 'auth_required' : 'needs_attention';
          lastError = err.status === 404 ? unavailableDestination : err.message;
        } else {
          lastError = 'Could not reach the hub. Waiting for a connection.';
        }
      }
    }
    const created = Math.max(Date.now(), previous ? Date.parse(previous.createdAt) + 1 : 0);
    previous = await enqueueOfflineDrop({
      id, libraryId: libraryId ?? undefined,
      channelSlug: channel.slug, channelId: channel.id, threadId, body,
      files: files.map(blob => ({ blob, name: blob.name, type: blob.type, size: blob.size })),
      createdAt: new Date(created).toISOString(),
      sourceDevice: detectDefaultDevice(), state, lastError, attempts: previous ? 0 : 1
    });
    return previous;
  };
}
