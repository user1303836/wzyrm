import { createThread, getEffectiveHubUrl, HttpError, postItem, postShelfReference, savePiece, type UploadProgress } from './api.ts';
import { detectDefaultDevice } from './format.ts';
import { mediaSource, type Region } from './pieces.ts';
import { duringUpload, removeOfflineDrop, stageOfflineDrops, updateOfflineDrop } from './offline.ts';
import type { ShelfTarget } from './shelf';
import type { CapturePost } from './stagedFiles';
import type { Attachment, Channel, Item, QueuedDrop } from './types';

export const unavailableDestination = 'This channel or thread is unavailable. Choose another channel and try again.';
export const deletedCaptureMessage = 'This capture was already saved and deleted.';

export function isDeletedCaptureError(err: unknown): boolean {
  return err instanceof HttpError && err.status === 410 && err.data?.code === 'capture_deleted';
}

export interface QuickCaptureDraft {
  library: string | null;
  channel: string;
  body: string;
  files: File[];
  id?: string;
  memoryOnly?: boolean;
}

export function quickCaptureRecovery(failed: QuickCaptureDraft, current: QuickCaptureDraft, choosing: boolean) {
  if (!choosing && !current.body && !current.files.length && current.channel === failed.channel &&
      current.library === failed.library) return 'restore';
  return failed.id && !failed.memoryOnly ? 'transfers' : 'keep';
}

export function quickCapturePost(draft: QuickCaptureDraft, library: string): CapturePost {
  if (draft.library && draft.library !== library) throw new Error('Reconnect to the original library.');
  return { body: draft.body.trim(), files: draft.files, transferId: draft.id };
}

interface Destination {
  libraryId: string | null;
  channel: Pick<Channel, 'id' | 'slug'>;
  threadId: string | null;
  replyTo?: QueuedDrop['replyTo'];
  replaced?: string[];
  onThread?: (id: string) => void;
  isCurrent: () => boolean;
  onProgress?: (progress: UploadProgress) => void;
  onStaged?: (drops: QueuedDrop[]) => void;
}

function captureId() {
  return crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}`;
}

export function createClipSaver(onMissingTools: () => void) {
  let attempt: { key: string; captureId: string } | undefined;
  return async (channel: string | undefined, file: Attachment, region: Region) => {
    const hub = getEffectiveHubUrl();
    const key = JSON.stringify([hub, channel, file.id, region.start_ms, region.end_ms]);
    if (attempt?.key !== key) attempt = { key, captureId: captureId() };
    try {
      const saved = await savePiece(channel, { ...mediaSource(file), derived_kind: 'video_clip', ...region }, attempt);
      if (hub !== getEffectiveHubUrl()) return;
      if (!saved?.id || saved.id === file.item_id ||
          !saved.attachments?.some(a => a.kind === 'video' && a.id && a.id !== file.id && a.content_url)) {
        throw new Error('The hub did not return a saved video.');
      }
      attempt = undefined;
      return saved;
    } catch (error) {
      if (hub !== getEffectiveHubUrl()) return;
      if (error instanceof HttpError) {
        if (isDeletedCaptureError(error)) {
          attempt = undefined;
          throw new Error(deletedCaptureMessage);
        }
        if (error.status === 503 && error.data?.code === 'media_tools_missing') {
          onMissingTools();
          return;
        }
        if (error.status === 405 || (error.status === 404 && (!error.data || error.message === 'not found'))) {
          throw new Error('Update your hub to save video clips.');
        }
        if (error.status === 403) throw new Error('You need access to the video and permission to post in this channel.');
      }
      if (error instanceof TypeError) throw new Error('Could not reach the hub. Try saving the clip again.');
      throw error;
    }
  };
}

export function createShelfReferenceSender() {
  let attempt: { key: string; id: string } | undefined;
  return async (channelId: string, body: string, entries: ShelfTarget[], threadId?: string) => {
    const key = JSON.stringify([channelId, threadId, body]);
    if (attempt?.key !== key) attempt = { key, id: captureId() };
    try {
      const item = await postShelfReference(channelId, body, entries, threadId, attempt.id);
      attempt = undefined;
      return item;
    } catch (err) {
      if (isDeletedCaptureError(err)) {
        attempt = undefined;
        throw new Error(deletedCaptureMessage);
      }
      if (err instanceof HttpError && err.status === 404) {
        throw new Error('That destination is no longer available.');
      }
      throw err instanceof Error ? err : new Error('Could not save the collection.');
    }
  };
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
  let saved: Item;
  try {
    saved = await postItem(drop.channelId, {
      captureId: drop.id, body: drop.body, threadId: drop.threadId, onProgress: options.onProgress,
      files: drop.files.map(({ blob, name, type }) => ({ file: blob, name, type }))
    });
  } catch (err) {
    if (!isDeletedCaptureError(err)) throw err;
    try {
      await removeOfflineDrop(drop.id);
    } catch {
      await updateOfflineDrop({ ...drop, sentItemId: 'deleted', state: 'needs_attention',
        lastError: 'Already deleted on the hub. Retry to remove the local copy.' });
    }
    return null;
  }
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
  const replaced = destination.replaced ?? [];
  return duringUpload([...pending.map(d => d.id), ...replaced], async () => {
    const drops = await stageOfflineDrops(pending, 'stage', replaced);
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
  const results: (Item | QueuedDrop | null)[] = [];
  let previous: QueuedDrop | undefined;
  let threadId = destination.threadId;
  for (const drop of drops) {
    drop.threadId = threadId;
    if (!previous && destination.isCurrent()) {
      try {
        const saved = await sendDrop(drop, destination);
        threadId = drop.threadId ?? null;
        results.push(saved);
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
