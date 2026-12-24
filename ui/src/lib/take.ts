import {
  HttpError,
  TakeProtocolError,
  lookupTakeByHash as apiLookupTakeByHash,
  resolveApiUrl,
  sameOriginAuthHeaders,
  verifyTakeOriginals,
  type TakeAttachment,
  type TakeCapabilities,
  type TakeLookupResponse,
  type TakeLookupStatus,
  type TakeMatchedPost,
  type TakeVerifyTarget
} from './api.ts';
import type { LocalFileDigest, TakePublishEntry } from './native.ts';
import type { StatusResponse } from './types';

export { TakeProtocolError, verifyTakeOriginals };
export type {
  TakeAttachment,
  TakeCapabilities,
  TakeLookupResponse,
  TakeLookupStatus,
  TakeMatchedPost,
  TakeVerifyTarget,
  LocalFileDigest,
  TakePublishEntry
};

export const MAX_TAKE_FILE_BYTES = 32 * 1024 * 1024; // 33,554,432 bytes
export const MAX_BROWSER_TAKE_BATCH_BYTES = 32 * 1024 * 1024; // 33,554,432 bytes aggregate in-memory cap
export const MAX_TAKE_PUBLISH_FILES = 64;
export const TAKE_LOOKUP_TIMEOUT_MS = 10_000;
export const TAKE_CONTENT_TIMEOUT_MS = 30_000;
export const SHA256_HEX_RE = /^[0-9a-f]{64}$/;

const MAX_FILENAME_BYTES = 240;
const MAX_EXT_BYTES = 32;
const TRIM_WS_NEL_BOM_RE = /^[\s\u0085\uFEFF]+|[\s\u0085\uFEFF]+$/g;
const WINDOWS_RESERVED = new Set([
  'CON', 'PRN', 'AUX', 'NUL',
  'COM1', 'COM2', 'COM3', 'COM4', 'COM5', 'COM6', 'COM7', 'COM8', 'COM9',
  'LPT1', 'LPT2', 'LPT3', 'LPT4', 'LPT5', 'LPT6', 'LPT7', 'LPT8', 'LPT9'
]);

const defaultFetch: typeof fetch = (input, init) => globalThis.fetch(input, init);

export type TakeErrorKind =
  | 'timeout'
  | 'offline'
  | 'file_too_large'
  | 'invalid_file'
  | 'cancelled'
  | 'crypto_unavailable'
  | 'seed_removed'
  | 'unauthorized'
  | 'conflict'
  | 'protocol'
  | 'unknown';

export class TakeError extends Error {
  readonly kind: TakeErrorKind;
  readonly status?: number;
  readonly code?: string;

  constructor(kind: TakeErrorKind, message: string, opts?: { status?: number; code?: string }) {
    super(message);
    this.name = 'TakeError';
    this.kind = kind;
    this.status = opts?.status;
    this.code = opts?.code;
  }
}

export function resolveTakeHubName(status?: StatusResponse | null): string {
  const dns = status?.tailscale?.dns_name?.trim().replace(/\.$/, '');
  if (dns) return dns;
  const host = status?.hub?.host_name?.trim();
  if (host && host !== 'wzyrm Hub') return host;
  return 'this library';
}

export function takePrivacyDisclosure(hubName: string): string {
  return `Checks fingerprint only on ${hubName} · file stays here · up to 32 MB`;
}

export interface TakeStatusCopy {
  heading: string;
  detail: string;
  showSearchAllChannels: boolean;
  suggestNarrowChannel: boolean;
}

export function takeTimeoutCopy(hubName: string): { heading: string; detail: string } {
  return {
    heading: `Couldn’t reach ${hubName} in time`,
    detail: `The lookup timed out before ${hubName} responded. Check your connection and try again.`
  };
}

export function takeResultCopy(
  status: TakeLookupStatus,
  opts: {
    hubName: string;
    scopedChannelSlug?: string | null;
    postCount?: number;
    companionCount?: number;
  }
): TakeStatusCopy {
  const scoped = opts.scopedChannelSlug?.trim() || null;
  switch (status) {
    case 'ok':
      return {
        heading: 'Also on this post',
        detail: '',
        showSearchAllChannels: Boolean(scoped),
        suggestNarrowChannel: false
      };
    case 'not_found':
      return {
        heading: 'No identical file found here',
        detail: scoped
          ? `Only exact byte-for-byte matches are found in #${scoped}. Edited or re-exported copies won’t match.`
          : 'Only exact byte-for-byte matches are found. Edited or re-exported copies won’t match.',
        showSearchAllChannels: Boolean(scoped),
        suggestNarrowChannel: false
      };
    case 'no_companions':
      return {
        heading: 'No other files on this post',
        detail: 'This file matched, but no other saved files were on the same post.',
        showSearchAllChannels: Boolean(scoped),
        suggestNarrowChannel: false
      };
    case 'too_many_posts':
      return {
        heading: 'Too many matching posts here',
        detail: scoped
          ? `More than 8 posts in #${scoped} contain this file. Choose a more specific file.`
          : 'More than 8 posts contain this file. Narrow to a channel and try again.',
        showSearchAllChannels: false,
        suggestNarrowChannel: !scoped
      };
    case 'too_many_companions':
      return {
        heading: 'Too many files on this post',
        detail: 'A matching post has more than 16 other files. Open a matching post below to browse it directly.',
        showSearchAllChannels: Boolean(scoped),
        suggestNarrowChannel: false
      };
  }
}

export function formatMatchedSummary(post: Pick<TakeMatchedPost, 'matched' | 'matched_count'>): string {
  if (!post.matched.length) return '';
  const total = Math.max(post.matched_count ?? post.matched.length, post.matched.length);
  if (total > 1) {
    return `${post.matched[0].filename} (+${total - 1} more)`;
  }
  return post.matched[0].filename;
}

const OS_DIAGNOSTIC_RE =
  /\(\s*(?:os error \d+|errno \d+)\s*\)|\b(?:EACCES|EPERM|ENOENT|ENOTEMPTY|EEXIST|EXDEV|EBUSY|EROFS|ENOSPC|EIO|EINVAL|EMFILE|ENFILE)\b|\bos error \d+\b/i;

// Separates raw OS/filesystem diagnostic suffixes (e.g. `os error 66`, `EACCES`) from calm plain-English summaries so UI can put raw details behind a <details> disclosure.
export function splitTakeDiagnosticMessage(raw?: string | null): { summary: string; detail: string | null } {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return { summary: '', detail: null };
  if (!OS_DIAGNOSTIC_RE.test(trimmed)) {
    return { summary: trimmed, detail: null };
  }
  let clean = trimmed
    .replace(/:\s*[^;]*\(\s*(?:os error \d+|errno \d+)\s*\)/gi, '')
    .replace(/\s*\(\s*(?:os error \d+|errno \d+)\s*\)/gi, '')
    .replace(
      /:\s*[^;]*\b(?:EACCES|EPERM|ENOENT|ENOTEMPTY|EEXIST|EXDEV|EBUSY|EROFS|ENOSPC|EIO|EINVAL|EMFILE|ENFILE)\b[^;]*/gi,
      ''
    )
    .replace(/\s*\bos error \d+\b/gi, '')
    .replace(/\bprivate staging directory\b/gi, 'temporary staging folder')
    .replace(/\s*;\s*$/g, '')
    .replace(/\s{2,}/g, ' ')
    .trim();
  if (!clean) {
    clean = 'Your files were placed, but temporary staging cleanup needs attention.';
  } else {
    clean = clean[0].toUpperCase() + clean.slice(1);
    if (!/[.!?]$/.test(clean)) clean += '.';
  }
  return { summary: clean, detail: trimmed };
}

function isRealNetworkError(err: unknown, raw: string): boolean {
  if (/illegal invocation/i.test(raw)) return false;
  if (/^(failed to fetch|load failed|networkerror|the internet connection appears to be offline)/i.test(raw)) {
    return true;
  }
  if (/err_connection|econnrefused|enotfound|enetunreach/i.test(raw)) {
    return true;
  }
  if (err instanceof TypeError && typeof navigator !== 'undefined' && navigator.onLine === false) {
    return true;
  }
  return false;
}

function stripPrefix(raw: string, prefix: string): string {
  return raw.slice(prefix.length).trim();
}

export function classifyTakeError(err: unknown, hubName = 'this library'): TakeError {
  if (err instanceof TakeError) return err;

  if (err instanceof TakeProtocolError) {
    return new TakeError(
      'protocol',
      'The hub returned an unexpected response. Try again or check that your hub is up to date.'
    );
  }

  if (err instanceof Error) {
    if (err.name === 'AbortError') {
      return new TakeError('cancelled', 'Cancelled.');
    }
    if (err.name === 'TimeoutError') {
      return new TakeError('timeout', takeTimeoutCopy(hubName).heading);
    }
  }

  if (err instanceof HttpError) {
    const code = typeof err.data?.code === 'string' ? err.data.code : undefined;
    if (err.status === 409 && code === 'seed_removed') {
      return new TakeError('seed_removed', 'This file is no longer saved alongside the original.', {
        status: err.status,
        code
      });
    }
    if (err.status === 408 || err.status === 504) {
      return new TakeError('timeout', takeTimeoutCopy(hubName).heading, { status: err.status, code });
    }
    if (err.status === 401 || err.status === 403) {
      return new TakeError('unauthorized', 'You don’t have access to that channel or file in this library.', {
        status: err.status,
        code
      });
    }
    if (err.status === 400 || err.status === 415) {
      const msg = /\b64\b|targets|too many/i.test(err.message)
        ? `Select up to ${MAX_TAKE_PUBLISH_FILES} files at once.`
        : 'Choose a regular file up to 32 MB.';
      return new TakeError('invalid_file', msg, {
        status: err.status,
        code
      });
    }
    if (err.status === 404 || err.status === 409) {
      return new TakeError('conflict', err.message || 'One of the selected files changed or is no longer available.', {
        status: err.status,
        code
      });
    }
    if (err.status >= 500) {
      return new TakeError('offline', `Couldn’t reach ${hubName}. Check your connection and try again.`, {
        status: err.status,
        code
      });
    }
    return new TakeError('unknown', err.message || 'Something went wrong.', { status: err.status, code });
  }

  const raw = err instanceof Error ? err.message : String(err ?? '');
  if (raw.startsWith('CANCELLED:')) {
    return new TakeError('cancelled', stripPrefix(raw, 'CANCELLED:') || 'Export cancelled.', { code: 'CANCELLED' });
  }
  if (raw.startsWith('FILE_TOO_LARGE:')) {
    return new TakeError('file_too_large', stripPrefix(raw, 'FILE_TOO_LARGE:') || 'Choose a file up to 32 MB.', {
      code: 'FILE_TOO_LARGE'
    });
  }
  if (/redirect/i.test(raw)) {
    return new TakeError('protocol', 'Refused an unexpected redirect while checking this library.');
  }
  if (isRealNetworkError(err, raw)) {
    return new TakeError('offline', `Couldn’t reach ${hubName}. Check your connection and try again.`);
  }
  return new TakeError('unknown', raw || 'Something went wrong.');
}

// Picker-specific error classifier (kept strictly separate from desktop publication results/errors — F07).
export function classifyTakePickerError(err: unknown, hubName = 'this library'): TakeError {
  if (err instanceof TakeError) return err;
  const raw = err instanceof Error ? err.message : String(err ?? '');
  if (raw.startsWith('FILE_TOO_LARGE:')) {
    return new TakeError('file_too_large', stripPrefix(raw, 'FILE_TOO_LARGE:') || 'Choose a file up to 32 MB.', {
      code: 'FILE_TOO_LARGE'
    });
  }
  if (/regular file|directory|fifo|socket|not a file|cannot open|failed to read/i.test(raw)) {
    return new TakeError('invalid_file', 'Choose a regular file on disk up to 32 MB.');
  }
  return classifyTakeError(err, hubName);
}

// Publish-specific error classifier using explicit Rust machine prefixes (never matches arbitrary filenames/paths — F07).
export function classifyTakePublishError(err: unknown, hubName = 'this library'): TakeError {
  if (err instanceof TakeError) return err;
  const raw = err instanceof Error ? err.message : String(err ?? '');
  if (raw.startsWith('CANCELLED:')) {
    return new TakeError('cancelled', stripPrefix(raw, 'CANCELLED:') || 'Export cancelled.', { code: 'CANCELLED' });
  }
  if (raw.startsWith('SEED_REMOVED:')) {
    return new TakeError(
      'seed_removed',
      stripPrefix(raw, 'SEED_REMOVED:') || 'This file is no longer saved alongside the original.',
      { code: 'SEED_REMOVED' }
    );
  }
  if (raw.startsWith('CONFLICT:')) {
    return new TakeError('conflict', stripPrefix(raw, 'CONFLICT:') || 'A file with that name already exists there.', {
      code: 'CONFLICT'
    });
  }
  if (raw.startsWith('NON_LOCAL_VOLUME:')) {
    return new TakeError(
      'conflict',
      stripPrefix(raw, 'NON_LOCAL_VOLUME:') || 'Choose a folder on this Mac, then copy the files to your drive.',
      { code: 'NON_LOCAL_VOLUME' }
    );
  }
  if (raw.startsWith('HUB_UNREACHABLE:')) {
    return new TakeError(
      'offline',
      stripPrefix(raw, 'HUB_UNREACHABLE:') || `Couldn’t reach ${hubName}. Check your connection and try again.`,
      { code: 'HUB_UNREACHABLE' }
    );
  }
  if (raw.startsWith('TARGET_INVALID:')) {
    return new TakeError('conflict', stripPrefix(raw, 'TARGET_INVALID:') || 'Choose a different folder and try again.', {
      code: 'TARGET_INVALID'
    });
  }
  if (raw.startsWith('DUPLICATE_OPERATION:')) {
    return new TakeError('conflict', stripPrefix(raw, 'DUPLICATE_OPERATION:') || 'An export is already in progress.', {
      code: 'DUPLICATE_OPERATION'
    });
  }
  return classifyTakeError(err, hubName);
}

export function hexFromBytes(bytes: Uint8Array): string {
  let out = '';
  for (let i = 0; i < bytes.length; i++) {
    out += bytes[i].toString(16).padStart(2, '0');
  }
  return out;
}

function basenameOnly(rawName?: string): string {
  const name = (rawName ?? '').split(/[\\/]/).pop() ?? '';
  return name || 'Selected file';
}

export interface LocalFileLike {
  name?: string;
  size: number;
  stream?: () => ReadableStream<Uint8Array>;
  slice?: (start?: number, end?: number) => Blob;
  arrayBuffer?: () => Promise<ArrayBuffer>;
}

// Browser/PWA local SHA-256 fallback: enforces 32 MiB cap before and during reads; never emits a path.
export async function digestLocalFile(
  file: LocalFileLike,
  opts?: {
    signal?: AbortSignal;
    maxBytes?: number;
    subtle?: Pick<SubtleCrypto, 'digest'> | null;
  }
): Promise<LocalFileDigest> {
  const maxBytes = opts?.maxBytes ?? MAX_TAKE_FILE_BYTES;
  if (opts?.signal?.aborted) {
    throw new TakeError('cancelled', 'Cancelled.');
  }
  if (!file || typeof file.size !== 'number' || !Number.isFinite(file.size) || file.size < 0) {
    throw new TakeError('invalid_file', 'Choose a regular file up to 32 MB.');
  }
  if (file.size > maxBytes) {
    throw new TakeError('file_too_large', 'Choose a file up to 32 MB.');
  }

  const subtle = opts?.subtle !== undefined ? opts.subtle : globalThis.crypto?.subtle;
  if (!subtle || typeof subtle.digest !== 'function') {
    throw new TakeError(
      'crypto_unavailable',
      'This browser can’t fingerprint local files over an insecure connection. Open wzyrm over HTTPS, localhost, or the desktop app.'
    );
  }

  let bytes: Uint8Array<ArrayBuffer>;
  try {
    if (typeof file.stream === 'function') {
      const reader = file.stream().getReader();
      const chunks: Uint8Array[] = [];
      let total = 0;
      try {
        while (true) {
          if (opts?.signal?.aborted) {
            await reader.cancel().catch(() => {});
            throw new TakeError('cancelled', 'Cancelled.');
          }
          const { done, value } = await reader.read();
          if (done) break;
          if (!value || value.byteLength === 0) continue;
          total += value.byteLength;
          if (total > maxBytes) {
            await reader.cancel().catch(() => {});
            throw new TakeError('file_too_large', 'Choose a file up to 32 MB.');
          }
          chunks.push(value);
        }
      } finally {
        reader.releaseLock();
      }
      bytes = new Uint8Array(new ArrayBuffer(total));
      let offset = 0;
      for (const chunk of chunks) {
        bytes.set(chunk, offset);
        offset += chunk.byteLength;
      }
    } else if (typeof file.slice === 'function') {
      const buf = await file.slice(0, maxBytes + 1).arrayBuffer();
      if (opts?.signal?.aborted) throw new TakeError('cancelled', 'Cancelled.');
      if (buf.byteLength > maxBytes) {
        throw new TakeError('file_too_large', 'Choose a file up to 32 MB.');
      }
      bytes = new Uint8Array(buf);
    } else if (typeof file.arrayBuffer === 'function') {
      const buf = await file.arrayBuffer();
      if (opts?.signal?.aborted) throw new TakeError('cancelled', 'Cancelled.');
      if (buf.byteLength > maxBytes) {
        throw new TakeError('file_too_large', 'Choose a file up to 32 MB.');
      }
      bytes = new Uint8Array(buf);
    } else {
      throw new TakeError('invalid_file', 'Couldn’t read that file. Choose a regular file up to 32 MB.');
    }
  } catch (err) {
    if (err instanceof TakeError) throw err;
    throw new TakeError('invalid_file', 'Couldn’t read that file. Choose a regular file up to 32 MB.');
  }

  if (opts?.signal?.aborted) {
    throw new TakeError('cancelled', 'Cancelled.');
  }

  let digestBuf: ArrayBuffer;
  try {
    digestBuf = await subtle.digest('SHA-256', bytes);
  } catch {
    throw new TakeError(
      'crypto_unavailable',
      'This browser couldn’t compute a local fingerprint for that file.'
    );
  }

  if (opts?.signal?.aborted) {
    throw new TakeError('cancelled', 'Cancelled.');
  }

  return {
    display_name: basenameOnly(file.name),
    size_bytes: bytes.byteLength,
    sha256: hexFromBytes(new Uint8Array(digestBuf))
  };
}

export async function lookupTakeByHash(
  sha256: string,
  channelId?: string | null,
  opts?: {
    signal?: AbortSignal;
    timeoutMs?: number;
    hubName?: string;
    exactChannelId?: boolean;
    lookupFn?: typeof apiLookupTakeByHash;
  }
): Promise<TakeLookupResponse> {
  const hubName = opts?.hubName ?? 'this library';
  if (!SHA256_HEX_RE.test(sha256)) {
    throw new TakeError('invalid_file', 'Invalid file fingerprint.');
  }
  const fn = opts?.lookupFn ?? apiLookupTakeByHash;
  try {
    return await fn(sha256, channelId ?? undefined, {
      signal: opts?.signal,
      timeoutMs: opts?.timeoutMs ?? TAKE_LOOKUP_TIMEOUT_MS,
      exactChannelId: opts?.exactChannelId
    });
  } catch (err) {
    throw classifyTakeError(err, hubName);
  }
}

export type BrowserDownloadEntryStatus = 'queued' | 'requested' | 'manual_requested' | 'stopped' | 'failed';

export interface CheckedBrowserOriginal {
  key: string;
  attachmentId: string;
  plannedName: string;
  size: number;
  sha256: string;
  blobUrl: string;
  status: BrowserDownloadEntryStatus;
  error?: string;
}

export function revokeBrowserOriginals(items: readonly Pick<CheckedBrowserOriginal, 'blobUrl'>[]): void {
  for (const item of items) {
    if (item.blobUrl) {
      try {
        URL.revokeObjectURL(item.blobUrl);
      } catch {}
    }
  }
}

export function takeBrowserBatchLimitError(
  rows: readonly Pick<TakeCompanionRow, 'attachment'>[],
  maxBytes = MAX_BROWSER_TAKE_BATCH_BYTES
): string | null {
  let total = 0;
  for (const row of rows) {
    total += Math.max(0, row.attachment.size);
    if (total > maxBytes) {
      return 'Browser download supports up to 32 MB at once — select fewer files or use the desktop app.';
    }
  }
  return null;
}

async function fetchVerifiedOriginalBlob(
  attachment: TakeAttachment,
  opts: {
    signal?: AbortSignal;
    timeoutMs: number;
    hubName: string;
    fetchFn: typeof fetch;
    subtle: Pick<SubtleCrypto, 'digest'>;
  }
): Promise<Blob> {
  const controller = new AbortController();
  let timedOut = false;
  const onParentAbort = () => controller.abort();
  opts.signal?.addEventListener('abort', onParentAbort, { once: true });
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, opts.timeoutMs);

  // Destructure fetchFn so calling it NEVER binds `this` to `opts` (prevents native Window.fetch Illegal invocation — F03).
  const doFetch = opts.fetchFn;

  try {
    if (opts.signal?.aborted) {
      throw new TakeError('cancelled', 'Cancelled.');
    }
    const url = resolveApiUrl(takeAttachmentContentPath(attachment.id));
    const resp = await doFetch(url, {
      method: 'GET',
      cache: 'no-store',
      redirect: 'error',
      credentials: 'same-origin',
      headers: sameOriginAuthHeaders(url),
      signal: controller.signal
    });
    if (!resp.ok) {
      if (resp.status === 401 || resp.status === 403) {
        throw new TakeError('unauthorized', 'This session can’t download files.');
      }
      if (resp.status === 404) {
        throw new TakeError('conflict', 'This file is no longer available on the hub.');
      }
      throw new HttpError(resp.status, `HTTP ${resp.status}`);
    }
    if (resp.status !== 200) {
      throw new TakeProtocolError(`Expected HTTP 200 for original download, got ${resp.status}.`);
    }

    const contentLengthHeader = resp.headers?.get('content-length');
    if (contentLengthHeader !== null && contentLengthHeader !== undefined) {
      const parsedLength = Number(contentLengthHeader);
      if (!Number.isInteger(parsedLength) || parsedLength !== attachment.size) {
        throw new TakeError('conflict', 'File size changed before download completed. Try again.');
      }
    }

    let bytes: Uint8Array<ArrayBuffer>;
    if (resp.body && typeof resp.body.getReader === 'function') {
      const reader = resp.body.getReader();
      const onStreamAbort = () => {
        void reader.cancel().catch(() => {});
      };
      controller.signal.addEventListener('abort', onStreamAbort, { once: true });
      const chunks: Uint8Array[] = [];
      let total = 0;
      try {
        while (true) {
          if (controller.signal.aborted) {
            await reader.cancel().catch(() => {});
            throw new DOMException('Aborted', 'AbortError');
          }
          const { done, value } = await reader.read();
          if (done) {
            if (controller.signal.aborted) {
              throw new DOMException('Aborted', 'AbortError');
            }
            break;
          }
          if (!value || value.byteLength === 0) continue;
          total += value.byteLength;
          if (total > attachment.size) {
            await reader.cancel().catch(() => {});
            throw new TakeError('conflict', 'File size changed before download completed. Try again.');
          }
          chunks.push(value);
        }
      } finally {
        controller.signal.removeEventListener('abort', onStreamAbort);
        reader.releaseLock();
      }
      bytes = new Uint8Array(new ArrayBuffer(total));
      let offset = 0;
      for (const chunk of chunks) {
        bytes.set(chunk, offset);
        offset += chunk.byteLength;
      }
    } else {
      const buf = await resp.arrayBuffer();
      bytes = new Uint8Array(buf);
    }

    if (bytes.byteLength !== attachment.size) {
      throw new TakeError('conflict', 'Downloaded file was incomplete or changed. Try again.');
    }

    const digestBuf = await opts.subtle.digest('SHA-256', bytes);
    const actualHash = hexFromBytes(new Uint8Array(digestBuf));
    if (actualHash !== attachment.sha256) {
      throw new TakeError('conflict', 'Downloaded bytes did not match the saved original. Try again.');
    }

    // Wrap into Blob immediately so raw Uint8Array reference goes out of scope per file (prevents 2x peak RAM — F09).
    return new Blob([bytes], { type: 'application/octet-stream' });
  } catch (err) {
    if (timedOut && !opts.signal?.aborted) {
      throw new TakeError('timeout', takeTimeoutCopy(opts.hubName).heading);
    }
    throw classifyTakeError(err, opts.hubName);
  } finally {
    clearTimeout(timer);
    opts.signal?.removeEventListener('abort', onParentAbort);
  }
}

// Browser/PWA verified download preparation: check aggregate byte cap -> verify #1 -> header-authed fetch + SHA-256 -> verify #2 -> Blob ObjectURLs.
export async function prepareVerifiedBrowserOriginals(params: {
  seedSha256: string;
  rows: readonly TakeCompanionRow[];
  plannedNames: readonly string[];
  signal?: AbortSignal;
  hubName?: string;
  timeoutMs?: number;
  maxBatchBytes?: number;
  verifyFn?: typeof verifyTakeOriginals;
  fetchFn?: typeof fetch;
  subtle?: Pick<SubtleCrypto, 'digest'> | null;
  createObjectURL?: (blob: Blob) => string;
  revokeObjectURL?: (url: string) => void;
}): Promise<CheckedBrowserOriginal[]> {
  const hubName = params.hubName ?? 'this library';
  const maxBatchBytes = params.maxBatchBytes ?? MAX_BROWSER_TAKE_BATCH_BYTES;
  const limitErr = takeSelectionLimitError(params.rows.length);
  if (limitErr) throw new TakeError('invalid_file', limitErr);
  if (!params.rows.length || params.plannedNames.length !== params.rows.length) {
    throw new TakeError('invalid_file', 'Select at least one file to download.');
  }
  const batchErr = takeBrowserBatchLimitError(params.rows, maxBatchBytes);
  if (batchErr) throw new TakeError('file_too_large', batchErr);

  const subtle = params.subtle !== undefined ? params.subtle : globalThis.crypto?.subtle;
  if (!subtle || typeof subtle.digest !== 'function') {
    throw new TakeError(
      'crypto_unavailable',
      'This browser can’t verify downloaded originals over an insecure connection. Open wzyrm over HTTPS, localhost, or the desktop app.'
    );
  }

  const verifyFn = params.verifyFn ?? verifyTakeOriginals;
  const fetchFn = !params.fetchFn || params.fetchFn === globalThis.fetch ? defaultFetch : params.fetchFn;
  const createUrl = params.createObjectURL ?? ((blob: Blob) => URL.createObjectURL(blob));
  const revokeUrl = params.revokeObjectURL ?? ((url: string) => URL.revokeObjectURL(url));
  const targets = buildTakeVerifyTargets(params.rows);

  try {
    await verifyFn(params.seedSha256, targets, {
      signal: params.signal,
      timeoutMs: TAKE_LOOKUP_TIMEOUT_MS
    });
  } catch (err) {
    throw classifyTakeError(err, hubName);
  }

  const staged: { row: TakeCompanionRow; plannedName: string; blob: Blob }[] = [];
  let stagedBytes = 0;
  for (let i = 0; i < params.rows.length; i++) {
    if (params.signal?.aborted) {
      throw new TakeError('cancelled', 'Cancelled.');
    }
    const row = params.rows[i];
    const blob = await fetchVerifiedOriginalBlob(row.attachment, {
      signal: params.signal,
      timeoutMs: params.timeoutMs ?? TAKE_CONTENT_TIMEOUT_MS,
      hubName,
      fetchFn,
      subtle
    });
    stagedBytes += blob.size;
    if (stagedBytes > maxBatchBytes) {
      staged.length = 0;
      throw new TakeError(
        'file_too_large',
        'Browser download supports up to 32 MB at once — select fewer files or use the desktop app.'
      );
    }
    staged.push({ row, plannedName: params.plannedNames[i], blob });
  }

  try {
    await verifyFn(params.seedSha256, targets, {
      signal: params.signal,
      timeoutMs: TAKE_LOOKUP_TIMEOUT_MS
    });
  } catch (err) {
    staged.length = 0;
    throw classifyTakeError(err, hubName);
  }

  if (params.signal?.aborted) {
    staged.length = 0;
    throw new TakeError('cancelled', 'Cancelled.');
  }

  const created: CheckedBrowserOriginal[] = [];
  try {
    for (const entry of staged) {
      const blobUrl = createUrl(entry.blob);
      created.push({
        key: entry.row.key,
        attachmentId: entry.row.attachment.id,
        plannedName: entry.plannedName,
        size: entry.row.attachment.size,
        sha256: entry.row.attachment.sha256,
        blobUrl,
        status: 'queued'
      });
    }
    return created;
  } catch (err) {
    for (const item of created) {
      try {
        revokeUrl(item.blobUrl);
      } catch {}
    }
    throw classifyTakeError(err, hubName);
  }
}

export interface TakeOperation {
  readonly id: number;
  readonly libraryId: string | null;
  readonly signal: AbortSignal;
  isCurrent: () => boolean;
}

export interface TakeOperationGuard {
  begin: (libraryId?: string | null) => TakeOperation;
  setLibrary: (nextLibraryId: string | null) => boolean;
  cancel: () => void;
  dispose: () => void;
  readonly currentOperationId: number;
  readonly libraryId: string | null;
}

// Captures libraryId + monotonic operationId so library switches, closes, or newer ops discard stale work cleanly.
export function createTakeOperationGuard(initialLibraryId: string | null): TakeOperationGuard {
  let currentLibraryId = initialLibraryId;
  let activeId = 0;
  let activeController: AbortController | null = null;
  let disposed = false;

  function abortCurrent() {
    activeId++;
    if (activeController) {
      activeController.abort();
      activeController = null;
    }
  }

  return {
    begin(libraryId = currentLibraryId): TakeOperation {
      if (disposed) {
        const dead = new AbortController();
        dead.abort();
        return { id: ++activeId, libraryId, signal: dead.signal, isCurrent: () => false };
      }
      if (libraryId !== currentLibraryId) {
        currentLibraryId = libraryId;
      }
      abortCurrent();
      const id = activeId;
      const capturedLibraryId = currentLibraryId;
      const controller = new AbortController();
      activeController = controller;
      return {
        id,
        libraryId: capturedLibraryId,
        signal: controller.signal,
        isCurrent: () =>
          !disposed &&
          activeId === id &&
          currentLibraryId === capturedLibraryId &&
          !controller.signal.aborted
      };
    },
    setLibrary(nextLibraryId: string | null): boolean {
      if (nextLibraryId === currentLibraryId) return false;
      currentLibraryId = nextLibraryId;
      abortCurrent();
      return true;
    },
    cancel() {
      abortCurrent();
    },
    dispose() {
      disposed = true;
      abortCurrent();
    },
    get currentOperationId() {
      return activeId;
    },
    get libraryId() {
      return currentLibraryId;
    }
  };
}

const utf8Encoder = new TextEncoder();

function utf8ByteLength(str: string): number {
  return utf8Encoder.encode(str).byteLength;
}

function truncateUtf8Bytes(str: string, maxBytes: number): string {
  if (utf8ByteLength(str) <= maxBytes) return str;
  let used = 0;
  let out = '';
  for (const ch of str) {
    const len = utf8ByteLength(ch);
    if (used + len > maxBytes) break;
    out += ch;
    used += len;
  }
  return out;
}

function splitStemExt(name: string): { stem: string; ext: string } {
  const dot = name.lastIndexOf('.');
  if (dot <= 0 || dot === name.length - 1) {
    return { stem: name, ext: '' };
  }
  const stem = name.slice(0, dot);
  const ext = name.slice(dot + 1);
  const extBytes = utf8ByteLength(ext);
  if (!stem || extBytes < 1 || extBytes > MAX_EXT_BYTES) {
    return { stem: name, ext: '' };
  }
  return { stem, ext };
}

function isDisallowedFilenameChar(ch: string): boolean {
  const code = ch.codePointAt(0) ?? 0;
  if (code <= 0x1f || code === 0x7f || (code >= 0x80 && code <= 0x9f) || code === 0xfeff) {
    return true;
  }
  return '<>:"/\\|?*'.includes(ch);
}

// 1:1 parity with desktop/src-tauri/src/export.rs::plan_take_filenames (#627).
export function sanitizeTakeFilename(raw: string): string {
  const segment = raw.split(/[\\/]/).pop() ?? '';
  const base = segment.replace(TRIM_WS_NEL_BOM_RE, '');
  let out = '';
  for (const ch of base) {
    out += isDisallowedFilenameChar(ch) ? '_' : ch;
  }
  let trimmed = out.replace(TRIM_WS_NEL_BOM_RE, '').replace(/[. ]+$/, '');
  if (!trimmed || trimmed === '.' || trimmed === '..') {
    return 'attachment';
  }
  const firstPart = trimmed.split('.')[0].toUpperCase();
  if (WINDOWS_RESERVED.has(firstPart)) {
    trimmed = '_' + trimmed;
  }
  if (utf8ByteLength(trimmed) > MAX_FILENAME_BYTES) {
    const { stem, ext } = splitStemExt(trimmed);
    if (ext) {
      const extBytes = utf8ByteLength(ext);
      const maxStemBytes = Math.max(1, MAX_FILENAME_BYTES - extBytes - 1);
      const shortStem = truncateUtf8Bytes(stem, maxStemBytes).replace(/[. ]+$/, '') || 'attachment';
      trimmed = `${shortStem}.${ext}`;
    } else {
      trimmed = truncateUtf8Bytes(trimmed, MAX_FILENAME_BYTES).replace(/[. ]+$/, '') || 'attachment';
    }
  }
  return trimmed;
}

function collisionKey(name: string): string {
  return name.normalize('NFD').toLowerCase();
}

// Deterministic batch disambiguation matching take-rust plan_take_filenames 1:1 (NFD + case-fold, <= 240 UTF-8 bytes).
export function disambiguateTakeFilenames(filenames: readonly string[]): string[] {
  const seen = new Set<string>();
  const resolved: string[] = [];
  for (const raw of filenames) {
    const clean = sanitizeTakeFilename(raw);
    const { stem, ext } = splitStemExt(clean);
    let candidate = clean;
    let n = 2;
    while (seen.has(collisionKey(candidate))) {
      const suffix = ` (${n})`;
      const suffixBytes = utf8ByteLength(suffix);
      if (ext) {
        const extBytes = utf8ByteLength(ext);
        const maxStem = Math.max(1, MAX_FILENAME_BYTES - suffixBytes - extBytes - 1);
        const shortStem = truncateUtf8Bytes(stem, maxStem).replace(/[. ]+$/, '') || 'attachment';
        candidate = `${shortStem}${suffix}.${ext}`;
      } else {
        const maxStem = Math.max(1, MAX_FILENAME_BYTES - suffixBytes);
        const shortStem = truncateUtf8Bytes(stem, maxStem).replace(/[. ]+$/, '') || 'attachment';
        candidate = `${shortStem}${suffix}`;
      }
      n++;
    }
    seen.add(collisionKey(candidate));
    resolved.push(candidate);
  }
  return resolved;
}

export interface TakeCompanionRow {
  key: string;
  post: TakeMatchedPost;
  attachment: TakeAttachment;
  postIndex: number;
  companionIndex: number;
}

export function flattenTakeCompanions(posts: readonly TakeMatchedPost[]): TakeCompanionRow[] {
  const rows: TakeCompanionRow[] = [];
  for (let postIndex = 0; postIndex < posts.length; postIndex++) {
    const post = posts[postIndex];
    for (let companionIndex = 0; companionIndex < post.companions.length; companionIndex++) {
      const attachment = post.companions[companionIndex];
      rows.push({
        key: `${post.item_id}:${attachment.id}`,
        post,
        attachment,
        postIndex,
        companionIndex
      });
    }
  }
  return rows;
}

export function buildTakeVerifyTargets(rows: readonly TakeCompanionRow[]): TakeVerifyTarget[] {
  return rows.map((row) => ({
    item_id: row.attachment.item_id || row.post.item_id,
    attachment_id: row.attachment.id,
    expected_channel: row.attachment.channel_id || row.post.channel_id,
    expected_hash: row.attachment.sha256,
    expected_size: row.attachment.size
  }));
}

export function buildTakePublishEntries(rows: readonly TakeCompanionRow[]): TakePublishEntry[] {
  return rows.map((row) => ({
    item_id: row.attachment.item_id || row.post.item_id,
    attachment_id: row.attachment.id,
    channel_id: row.attachment.channel_id || row.post.channel_id,
    filename: row.attachment.filename,
    sha256: row.attachment.sha256,
    size: row.attachment.size
  }));
}

export function takeAttachmentContentPath(attachmentId: string): string {
  return `/api/v1/attachments/${encodeURIComponent(attachmentId)}/content`;
}

export function formatPutButtonLabel(count: number): string {
  return `Put ${count} ${count === 1 ? 'original' : 'originals'} here`;
}

export function formatBrowserDownloadLabel(count: number): string {
  return `Download ${count} ${count === 1 ? 'original' : 'originals'}`;
}

export function takeSelectionLimitError(count: number): string | null {
  return count > MAX_TAKE_PUBLISH_FILES
    ? `Select up to ${MAX_TAKE_PUBLISH_FILES} files at once.`
    : null;
}

// Criterion 4: visible ONLY in main-window Quick Find when completely empty (zero query text, zero filter chips, zero visual search).
export function shouldShowTakeColdStartRow(state: {
  floating: boolean;
  query: string;
  hasChips: boolean;
  hasVisual: boolean;
  takeOpen: boolean;
  pinning: boolean;
}): boolean {
  return (
    !state.floating &&
    !state.takeOpen &&
    !state.pinning &&
    state.query.length === 0 &&
    !state.hasChips &&
    !state.hasVisual
  );
}
