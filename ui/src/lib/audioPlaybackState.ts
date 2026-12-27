import type { Attachment, Item } from './types.ts';
import { olderItem } from './itemWrites.ts';

export type AudioTarget = { item: Item; file: Attachment };

export type AudioErrorKind = 'unsupported' | 'network' | 'decode' | 'playback';
export type AudioErrorInfo = {
  kind: AudioErrorKind;
  message: string;
  retryable: boolean;
};

export const WEB_AUDIO_UNAVAILABLE_PLAYBACK =
  "Web Audio playback isn't available in this browser. Open or download the original file to listen.";
export const WEB_AUDIO_UNAVAILABLE_EDITOR =
  "Sample Editor requires Web Audio, which isn't available in this browser. Open or download the original file instead.";
export const WEB_AUDIO_UNAVAILABLE_ANALYSIS =
  "Audio analysis requires Web Audio, which isn't available in this browser.";

export class AudioCapabilityError extends Error {
  readonly kind: AudioErrorKind = 'unsupported';
  readonly retryable = false;
  constructor(message = WEB_AUDIO_UNAVAILABLE_PLAYBACK) {
    super(message);
    this.name = 'AudioCapabilityError';
  }
}

export class AudioPlaybackError extends Error {
  readonly kind: AudioErrorKind;
  readonly retryable: boolean;
  constructor(kind: AudioErrorKind, message: string, retryable = kind !== 'unsupported') {
    super(message);
    this.name = 'AudioPlaybackError';
    this.kind = kind;
    this.retryable = retryable;
  }
}

type AudioEnv = Record<string, unknown>;

function resolveAudioCtor<T>(env: AudioEnv, standard: string, legacy: string): T | undefined {
  if (typeof env[standard] === 'function') return env[standard] as T;
  if (standard in env) return undefined;
  if (typeof env[legacy] === 'function') return env[legacy] as T;
  return undefined;
}

export function getAudioContextCtor(env: AudioEnv = globalThis as AudioEnv): (typeof AudioContext) | undefined {
  return resolveAudioCtor<typeof AudioContext>(env, 'AudioContext', 'webkitAudioContext');
}

export function getOfflineAudioContextCtor(env: AudioEnv = globalThis as AudioEnv): (typeof OfflineAudioContext) | undefined {
  return resolveAudioCtor<typeof OfflineAudioContext>(env, 'OfflineAudioContext', 'webkitOfflineAudioContext');
}

export function webAudioSupport(env: AudioEnv = globalThis as AudioEnv) {
  const audioContext = getAudioContextCtor(env);
  const offlineAudioContext = getOfflineAudioContextCtor(env);
  return {
    audioContext,
    offlineAudioContext,
    supported: Boolean(audioContext && offlineAudioContext)
  };
}

export function classifyAudioError(
  err: unknown,
  fallback = 'Could not play audio.',
  env: AudioEnv = globalThis as AudioEnv,
  unsupportedMessage = WEB_AUDIO_UNAVAILABLE_PLAYBACK
): AudioErrorInfo {
  if (err instanceof AudioCapabilityError) {
    return { kind: 'unsupported', message: err.message, retryable: false };
  }
  if (err instanceof AudioPlaybackError) {
    return { kind: err.kind, message: err.message, retryable: err.retryable };
  }
  const raw = err instanceof Error ? err.message : typeof err === 'string' ? err : '';
  if (!webAudioSupport(env).supported || /\b(?:webkit)?(?:Offline)?AudioContext\b/i.test(raw)) {
    return { kind: 'unsupported', message: unsupportedMessage, retryable: false };
  }
  return { kind: 'playback', message: raw || fallback, retryable: true };
}

export type AudioEditorLike = {
  file: Attachment;
  item?: Item;
  sourceUnavailable?: boolean;
};

export type AudioSlots<E extends AudioEditorLike = AudioEditorLike> = {
  current?: AudioTarget;
  a?: AudioTarget;
  b?: AudioTarget;
  editor: E | null;
};

export type AudioReconcileResult<E extends AudioEditorLike = AudioEditorLike> = AudioSlots<E> & {
  changed: boolean;
  currentRemoved: boolean;
  removedFileIds: string[];
};

function updateTargetForItem(
  target: AudioTarget | undefined,
  itemId: string,
  source: Item | undefined,
  removedFileIds: Set<string>
): AudioTarget | undefined {
  if (!target || target.item.id !== itemId) return target;
  if (!source) {
    removedFileIds.add(target.file.id);
    return undefined;
  }
  if (olderItem(source, target.item)) return target;
  const file = source.attachments?.find(att => att.id === target.file.id);
  if (!file) {
    removedFileIds.add(target.file.id);
    return undefined;
  }
  if (source === target.item && file === target.file) return target;
  return { item: source, file };
}

export function reconcileAudioSlotsForItem<E extends AudioEditorLike>(
  slots: AudioSlots<E>,
  itemId: string,
  source?: Item
): AudioReconcileResult<E> {
  const removed = new Set<string>();
  const current = updateTargetForItem(slots.current, itemId, source, removed);
  const a = updateTargetForItem(slots.a, itemId, source, removed);
  const b = updateTargetForItem(slots.b, itemId, source, removed);
  let editor = slots.editor;
  if (editor && (editor.item?.id === itemId || editor.file.item_id === itemId)) {
    if (!source) {
      removed.add(editor.file.id);
      if (editor.item || !editor.sourceUnavailable) {
        editor = { ...editor, item: undefined, sourceUnavailable: true };
      }
    } else if (!editor.item || !olderItem(source, editor.item)) {
      const file = source.attachments?.find(att => att.id === editor!.file.id);
      if (!file) {
        removed.add(editor.file.id);
        if (editor.item || !editor.sourceUnavailable) {
          editor = { ...editor, item: undefined, sourceUnavailable: true };
        }
      } else if (source !== editor.item || file !== editor.file || editor.sourceUnavailable) {
        editor = { ...editor, item: source, file, sourceUnavailable: false };
      }
    }
  }
  const currentRemoved = Boolean(slots.current && !current);
  const changed = current !== slots.current || a !== slots.a || b !== slots.b || editor !== slots.editor;
  return { current, a, b, editor, changed, currentRemoved, removedFileIds: [...removed] };
}

export function reconcileAudioSlotsForAttachmentRemoval<E extends AudioEditorLike>(
  slots: AudioSlots<E>,
  attachmentId: string
): AudioReconcileResult<E> {
  const removed = new Set<string>([attachmentId]);
  const current = slots.current?.file.id === attachmentId ? undefined : slots.current;
  const a = slots.a?.file.id === attachmentId ? undefined : slots.a;
  const b = slots.b?.file.id === attachmentId ? undefined : slots.b;
  let editor = slots.editor;
  if (editor && editor.file.id === attachmentId && (editor.item || !editor.sourceUnavailable)) {
    editor = { ...editor, item: undefined, sourceUnavailable: true };
  }
  const currentRemoved = Boolean(slots.current && !current);
  const changed = current !== slots.current || a !== slots.a || b !== slots.b || editor !== slots.editor;
  return { current, a, b, editor, changed, currentRemoved, removedFileIds: [...removed] };
}

export function matchesAudioContainer(
  item: Pick<Item, 'channel_id' | 'thread_id'> | undefined,
  filter: { channelId?: string | null; threadId?: string | null }
): boolean {
  if (!item) return false;
  if (filter.channelId && item.channel_id === filter.channelId) return true;
  if (filter.threadId && item.thread_id === filter.threadId) return true;
  return false;
}

export function reconcileAudioSlotsForContainerRemoval<E extends AudioEditorLike>(
  slots: AudioSlots<E>,
  filter: { channelId?: string | null; threadId?: string | null }
): AudioReconcileResult<E> {
  const removed = new Set<string>();
  const drop = (target?: AudioTarget) => {
    if (!target) return target;
    if (matchesAudioContainer(target.item, filter)) {
      removed.add(target.file.id);
      return undefined;
    }
    return target;
  };
  const current = drop(slots.current);
  const a = drop(slots.a);
  const b = drop(slots.b);
  let editor = slots.editor;
  if (editor && matchesAudioContainer(editor.item, filter)) {
    removed.add(editor.file.id);
    editor = { ...editor, item: undefined, sourceUnavailable: true };
  }
  const currentRemoved = Boolean(slots.current && !current);
  const changed = current !== slots.current || a !== slots.a || b !== slots.b || editor !== slots.editor;
  return { current, a, b, editor, changed, currentRemoved, removedFileIds: [...removed] };
}

export function reconcileAudioSlotsForPage<E extends AudioEditorLike>(
  slots: AudioSlots<E>,
  rows: AudioTarget[],
  complete: boolean
): AudioReconcileResult<E> {
  const byFileId = new Map(rows.map(row => [row.file.id, row]));
  const removed = new Set<string>();
  const sync = (target?: AudioTarget) => {
    if (!target) return target;
    const fresh = byFileId.get(target.file.id);
    if (fresh) {
      if (olderItem(fresh.item, target.item)) return target;
      return fresh.item === target.item && fresh.file === target.file ? target : { item: fresh.item, file: fresh.file };
    }
    if (complete) {
      removed.add(target.file.id);
      return undefined;
    }
    return target;
  };
  const current = sync(slots.current);
  const a = sync(slots.a);
  const b = sync(slots.b);
  let editor = slots.editor;
  if (editor) {
    const fresh = byFileId.get(editor.file.id);
    if (fresh) {
      if (!editor.item || !olderItem(fresh.item, editor.item)) {
        if (fresh.item !== editor.item || fresh.file !== editor.file || editor.sourceUnavailable) {
          editor = { ...editor, item: fresh.item, file: fresh.file, sourceUnavailable: false };
        }
      }
    } else if (complete) {
      removed.add(editor.file.id);
      if (editor.item || !editor.sourceUnavailable) {
        editor = { ...editor, item: undefined, sourceUnavailable: true };
      }
    }
  }
  const currentRemoved = Boolean(slots.current && !current);
  const changed = current !== slots.current || a !== slots.a || b !== slots.b || editor !== slots.editor;
  return { current, a, b, editor, changed, currentRemoved, removedFileIds: [...removed] };
}
