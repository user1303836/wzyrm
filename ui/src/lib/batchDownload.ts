import type { Attachment } from './types';

export type BatchDownloadFailureKind = 'not_found' | 'offline' | 'transient' | 'error';

export interface BatchDownloadFailure {
  attachment: Attachment;
  reason: string;
  status?: number;
  notFound: boolean;
  retryable: boolean;
  kind: BatchDownloadFailureKind;
}

export interface BatchDownloadResult {
  mode: 'desktop' | 'browser';
  total: number;
  saved: Attachment[];
  dispatched: Attachment[];
  failed: BatchDownloadFailure[];
  count: number;
  lastPath: string | null;
}

export interface BatchDownloadFeedback {
  message: string;
  retryFiles: Attachment[];
  revealPath: string | null;
  primaryAction: 'retry' | 'reveal' | null;
  secondaryAction: 'reveal' | null;
  durationMs: number;
  wrap: boolean;
}

const OFFLINE_RE = /\b(?:source_offline|storage_offline)\b|source drive is offline|linked source is offline|external storage.*unavailable/i;
const LOCAL_PATH_RE = /\bdownloads?\s+dir(?:ectory)?\b|\blocate\s+downloads\b|\bdestination\s+(?:dir|folder)\b|\bno\s+such\s+file\s+or\s+directory\b/i;
const NOT_FOUND_RE = /\b(?:not\s+found|410\s+gone|removed|deleted|no\s+longer\s+available|missing\s+on\s+hub)\b/i;
const TRANSIENT_RE = /could not reach|failed to fetch|load failed|network\s*error|timed?\s*out|interrupted|incomplete|temporarily unavailable|connection\s+(?:refused|reset|closed)|econnrefused|econnreset/i;

function extractErrorMessage(err: unknown): string {
  if (typeof err === 'string') return err.trim();
  if (err instanceof Error) return err.message.trim();
  if (err && typeof err === 'object') {
    const rec = err as Record<string, unknown>;
    if (typeof rec.message === 'string' && rec.message.trim()) return rec.message.trim();
    if (typeof rec.error === 'string' && rec.error.trim()) return rec.error.trim();
  }
  return '';
}

function extractHttpStatus(err: unknown, message: string): number | undefined {
  if (err && typeof err === 'object' && typeof (err as { status?: unknown }).status === 'number') {
    const status = (err as { status: number }).status;
    if (Number.isInteger(status) && status >= 100 && status <= 599) return status;
  }
  const httpMatch = message.match(/\bHTTP(?:\s+error)?\s+(\d{3})\b/i);
  if (httpMatch) return Number(httpMatch[1]);
  const statusMatch = message.match(/\bstatus\s*(?:code\s*)?[:=]?\s*(\d{3})\b/i);
  if (statusMatch) return Number(statusMatch[1]);
  const leadingCode = message.match(/^\s*(40[1348]|410|429|5\d\d)\b/);
  if (leadingCode) return Number(leadingCode[1]);
  return undefined;
}

export function classifyDownloadFailure(
  attachment: Attachment,
  err: unknown,
  opts?: { offline?: boolean }
): BatchDownloadFailure {
  if (opts?.offline || attachment.source_offline) {
    return {
      attachment,
      kind: 'offline',
      notFound: false,
      retryable: true,
      reason: 'Source drive is offline'
    };
  }
  const message = extractErrorMessage(err);
  const status = extractHttpStatus(err, message);
  if (OFFLINE_RE.test(message)) {
    return {
      attachment,
      kind: 'offline',
      ...(status !== undefined ? { status } : {}),
      notFound: false,
      retryable: true,
      reason: 'Source is offline'
    };
  }
  if (
    status === 404 ||
    status === 410 ||
    (status === undefined && !LOCAL_PATH_RE.test(message) && NOT_FOUND_RE.test(message))
  ) {
    return {
      attachment,
      kind: 'not_found',
      ...(status !== undefined ? { status } : {}),
      notFound: true,
      retryable: false,
      reason: 'File was removed or is unavailable'
    };
  }
  if (
    (status !== undefined && (status === 408 || status === 429 || status >= 500)) ||
    TRANSIENT_RE.test(message)
  ) {
    return {
      attachment,
      kind: 'transient',
      ...(status !== undefined ? { status } : {}),
      notFound: false,
      retryable: true,
      reason: status !== undefined ? `Temporarily unavailable (HTTP ${status})` : (message || 'Could not reach the hub')
    };
  }
  return {
    attachment,
    kind: 'error',
    ...(status !== undefined ? { status } : {}),
    notFound: false,
    retryable: true,
    reason: message || 'Download failed'
  };
}

function fileCount(n: number): string {
  return `${n} ${n === 1 ? 'file' : 'files'}`;
}

export function formatFailedFilenames(failed: readonly BatchDownloadFailure[], maxNames = 4): string {
  if (failed.length === 0) return '';
  let ordered = failed;
  if (failed.length > maxNames) {
    const retryable = failed.filter((f) => f.retryable);
    const nonRetryable = failed.filter((f) => !f.retryable);
    if (retryable.length > 0 && nonRetryable.length > 0) {
      ordered = [...retryable, ...nonRetryable];
    }
  }
  const names = ordered.map((f) => f.attachment.filename || 'file');
  if (names.length <= maxNames) return names.join(', ');
  const shown = Math.max(1, maxNames - 1);
  return `${names.slice(0, shown).join(', ')}, +${names.length - shown} more`;
}

export function formatBatchDownloadFeedback(result: BatchDownloadResult): BatchDownloadFeedback | null {
  const succeeded = result.mode === 'desktop' ? result.saved.length : result.dispatched.length;
  const { failed, mode } = result;
  const revealPath = mode === 'desktop' && succeeded > 0 && result.lastPath ? result.lastPath : null;
  if (succeeded === 0 && failed.length === 0) return null;

  if (failed.length === 0) {
    if (mode === 'desktop') {
      return {
        message: `Saved ${fileCount(succeeded)} to Downloads`,
        retryFiles: [],
        revealPath,
        primaryAction: revealPath ? 'reveal' : null,
        secondaryAction: null,
        durationMs: 4500,
        wrap: false
      };
    }
    return {
      message: succeeded === 1 ? 'Started download for 1 file' : `Started downloading ${fileCount(succeeded)}`,
      retryFiles: [],
      revealPath: null,
      primaryAction: null,
      secondaryAction: null,
      durationMs: 3200,
      wrap: false
    };
  }

  const retryFiles = failed.filter((f) => f.retryable).map((f) => f.attachment);
  const removedCount = failed.filter((f) => f.notFound).length;
  const offlineCount = failed.filter((f) => f.kind === 'offline').length;
  const allRemoved = removedCount === failed.length;
  const allOffline = offlineCount === failed.length;
  const names = formatFailedFilenames(failed);
  const hasRetry = retryFiles.length > 0;
  const mixedRemovedNote = !allRemoved && removedCount > 0 ? ` · ${removedCount} unavailable` : '';

  let message: string;
  if (succeeded > 0) {
    const okPrefix = mode === 'desktop'
      ? `Saved ${fileCount(succeeded)}`
      : (succeeded === 1 ? 'Started 1 download' : `Started downloading ${fileCount(succeeded)}`);
    const failNoun = allRemoved ? 'unavailable' : allOffline ? 'offline' : 'failed';
    message = `${okPrefix} · ${failed.length} ${failNoun} (${names}${mixedRemovedNote})`;
  } else if (allRemoved) {
    message = failed.length === 1
      ? `${names} was removed or is unavailable`
      : `${fileCount(failed.length)} removed or unavailable (${names})`;
  } else if (allOffline) {
    message = failed.length === 1
      ? `${names} is offline`
      : `${fileCount(failed.length)} are offline (${names})`;
  } else {
    const verb = mode === 'desktop' ? 'save' : 'download';
    message = failed.length === 1
      ? `Could not ${verb} ${names}`
      : `Could not ${verb} ${fileCount(failed.length)} (${names}${mixedRemovedNote})`;
  }

  return {
    message,
    retryFiles,
    revealPath,
    primaryAction: hasRetry ? 'retry' : (revealPath ? 'reveal' : null),
    secondaryAction: hasRetry && revealPath ? 'reveal' : null,
    durationMs: hasRetry ? 8000 : 7000,
    wrap: true
  };
}

export function batchDownloadToastOptions(
  fb: BatchDownloadFeedback,
  reveal: ((path: string) => void) | undefined,
  retry: (files: Attachment[]) => void
) {
  const onReveal = fb.revealPath && reveal ? () => reveal(fb.revealPath!) : undefined;
  const onRetry = () => retry(fb.retryFiles);
  return {
    ...(fb.primaryAction === 'retry'
      ? { actionLabel: 'Retry failed', onAction: onRetry, ...(fb.secondaryAction === 'reveal' && onReveal ? { secondary: { label: 'Reveal', run: onReveal } } : {}) }
      : fb.primaryAction === 'reveal' && onReveal ? { actionLabel: 'Reveal', onAction: onReveal } : {}),
    durationMs: fb.durationMs,
    wrap: fb.wrap
  };
}
