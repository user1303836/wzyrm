import { createThread, HttpError, postItem, type UploadProgress } from './api.ts';
import { detectDefaultDevice } from './format.ts';
import { duringUpload, removeOfflineDrop, stageOfflineDrops, updateOfflineDrop } from './offline.ts';
import type { CapturePost } from './stagedFiles';
import type { Channel, Item, QueuedDrop } from './types';

export const unavailableDestination = 'This channel or thread is unavailable. Choose another channel and try again.';

interface Destination {
  libraryId: string | null;
  channel: Pick<Channel, 'id' | 'slug'>;
  threadId: string | null;
  replyTo?: QueuedDrop['replyTo'];
  onThread?: (id: string) => void;
  isCurrent: () => boolean;
  onProgress?: (progress: UploadProgress) => void;
  onStaged?: (drops: QueuedDrop[]) => void;
}

function captureId() {
  return crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}`;
}

export function captureFiles(files: File[]) {
  return files.map(blob => ({ blob, name: blob.name, type: blob.type, size: blob.size }));
}

export function newCapture(
  { libraryId, channel, threadId, replyTo }: Pick<Destination, 'libraryId' | 'channel' | 'threadId' | 'replyTo'>,
  { body, files, transferId }: CapturePost, created = Date.now()
): QueuedDrop {
  return {
    id: transferId ?? captureId(), libraryId: libraryId ?? undefined,
    channelSlug: channel.slug, channelId: channel.id, threadId, replyTo, body, files: captureFiles(files),
    createdAt: new Date(created).toISOString(), sourceDevice: detectDefaultDevice()
  };
}

type SendOptions = Partial<Pick<Destination, 'isCurrent' | 'onProgress' | 'onThread'>>;

export async function sendDrop(drop: QueuedDrop, options: SendOptions = {}): Promise<Item | null> {
  if (drop.state === 'editing') return null;
  if (drop.sentItemId) {
    await removeOfflineDrop(drop.id);
    return null;
  }
  if (options.isCurrent && !options.isCurrent()) throw new Error('Reconnect to the original library.');
  if (!drop.threadId && drop.replyTo) {
    const thread = await createThread(drop.channelId, { title: drop.replyTo.title, parent_item_id: drop.replyTo.id });
    if (!thread?.id) throw new Error('Missing thread confirmation.');
    drop.threadId = thread.id;
    options.onThread?.(thread.id);
    if (options.isCurrent && !options.isCurrent()) throw new Error('Reconnect to the original library.');
  }
  const saved = await postItem(drop.channelId, {
    captureId: drop.id, body: drop.body, threadId: drop.threadId, onProgress: options.onProgress,
    files: drop.files.map(({ blob, name, type }) => ({ file: blob, name, type }))
  });
  if (!saved?.id) throw new Error('Missing confirmation from the hub.');
  try {
    await removeOfflineDrop(drop.id);
  } catch {
    await updateOfflineDrop({ ...drop, sentItemId: saved.id, state: 'needs_attention',
      lastError: 'Saved to hub. Retry to remove the local copy.' });
  }
  return saved;
}

export async function saveCaptures(destination: Destination, posts: CapturePost[]) {
  const created = Date.now();
  const pending = posts.map((post, i) => newCapture(destination, post, created + i));
  if (pending.length > 1) for (const row of pending) row.batchId = pending[0].id;
  return duringUpload(pending.map(d => d.id), async () => {
    const drops = await stageOfflineDrops(pending);
    destination.onStaged?.(drops);
    return transmit(drops, destination);
  });
}

export function failedDrop(drop: QueuedDrop, err: unknown) {
  const next = { ...drop, attempts: (drop.attempts ?? 0) + 1 };
  if (drop.sentItemId) return updateOfflineDrop({ ...next, state: 'needs_attention' });
  if (!(err instanceof HttpError)) {
    return updateOfflineDrop({ ...next, state: 'queued', lastError: 'Could not reach the hub.' });
  }
  return updateOfflineDrop({
    ...next, state: err.status === 401 ? 'auth_required' : 'needs_attention',
    lastError: err.status === 404 ? unavailableDestination : err.message
  });
}

async function transmit(drops: QueuedDrop[], destination: Destination) {
  const results: (Item | QueuedDrop)[] = [];
  let previous: QueuedDrop | undefined;
  let threadId = destination.threadId;
  for (const drop of drops) {
    drop.threadId = threadId;
    if (!previous && destination.isCurrent()) {
      try {
        const saved = await sendDrop(drop, destination);
        threadId = drop.threadId ?? null;
        if (saved) results.push(saved);
        continue;
      } catch (err) {
        previous = await failedDrop(drop, err);
      }
    } else if (previous) {
      previous = await updateOfflineDrop({ ...drop, state: previous.state, lastError: previous.lastError });
    }
    results.push(previous ?? drop);
  }
  return results;
}
