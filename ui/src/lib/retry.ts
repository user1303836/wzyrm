export const CONNECT_RETRY_DELAYS_MS = [250, 600, 1400] as const;
export const LOCAL_BIND_RETRY_DELAYS_MS = [30, 60, 120, 240, 450, 450, 450, 450, 450] as const;

export interface RetryOptions {
  delaysMs: readonly number[];
  signal?: AbortSignal;
  shouldRetry?: (error: unknown, attempt: number) => boolean;
  shouldContinue?: () => boolean;
  wait?: (ms: number, signal?: AbortSignal) => Promise<void>;
}

function abortError(): Error {
  const err = new Error('Aborted');
  err.name = 'AbortError';
  return err;
}

export function isAbortError(err: unknown): boolean {
  return Boolean(err && typeof err === 'object' && 'name' in err && (err as { name?: unknown }).name === 'AbortError');
}

export function isRetryableConnectError(err: unknown): boolean {
  if (isAbortError(err)) return false;
  if (err && typeof err === 'object' && 'status' in err) {
    const status = (err as { status?: unknown }).status;
    if (typeof status === 'number') {
      return status === 408 || status === 429 || status >= 500;
    }
  }
  return true;
}

export function waitWithSignal(ms: number, signal?: AbortSignal): Promise<void> {
  if (signal?.aborted) return Promise.reject(abortError());
  return new Promise((resolve, reject) => {
    const onAbort = () => {
      clearTimeout(timer);
      reject(abortError());
    };
    const timer = setTimeout(() => {
      signal?.removeEventListener('abort', onAbort);
      resolve();
    }, ms);
    signal?.addEventListener('abort', onAbort, { once: true });
  });
}

export async function retryTransient<T>(
  fn: (attempt: number) => Promise<T>,
  opts: RetryOptions
): Promise<T> {
  const shouldRetry = opts.shouldRetry ?? isRetryableConnectError;
  const wait = opts.wait ?? waitWithSignal;

  let attempt = 0;
  for (;;) {
    try {
      return await fn(attempt);
    } catch (err) {
      if (
        attempt >= opts.delaysMs.length ||
        opts.signal?.aborted ||
        opts.shouldContinue?.() === false ||
        !shouldRetry(err, attempt)
      ) {
        throw err;
      }
      await wait(opts.delaysMs[attempt], opts.signal);
      if (opts.signal?.aborted || opts.shouldContinue?.() === false) {
        throw err;
      }
      attempt++;
    }
  }
}
