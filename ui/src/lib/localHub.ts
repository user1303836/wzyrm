import { waitWithSignal } from './retry.ts';

export interface LocalHubStatus {
  reachable: boolean;
  running_managed: boolean;
  url: string;
  binary_path: string | null;
  version: string | null;
  server_role: string | null;
  library_id: string | null;
  warning: string | null;
  error: string | null;
  log_path?: string | null;
}

export interface LocalHubErrorView {
  summary: string;
  detail: string | null;
  logPath: string | null;
}

export interface LocalHubPresentation {
  state: 'ready' | 'warning' | 'starting' | 'stopped' | 'unknown';
  statusText: string | null;
  hintText: string | null;
  buttonLabel: string;
  showGreenDot: boolean;
}

export interface LocalHubTestResult<TStatus = unknown> {
  ok: boolean;
  status?: TStatus;
  error?: string;
  retryable?: boolean;
}

export const POST_START_VERIFY_DELAYS_MS = [150, 400] as const;

export function extractErrorMessage(err: unknown, fallback: string): string {
  if (err instanceof Error) {
    const msg = err.message.trim();
    return msg || fallback;
  }
  if (typeof err === 'string') {
    const msg = err.trim();
    return msg || fallback;
  }
  if (err && typeof err === 'object' && 'message' in err) {
    const raw = (err as { message?: unknown }).message;
    if (typeof raw === 'string' && raw.trim()) return raw.trim();
  }
  return fallback;
}

export function isRawTransportError(message: string): boolean {
  const trimmed = message.trim();
  if (!trimmed) return false;
  if (/^error sending request for url\b/i.test(trimmed)) return true;
  if (/^(?:tcp connect error|client error \(connect\)|error trying to connect|reqwest::Error)\b/i.test(trimmed)) {
    return true;
  }
  if (/^(?:typeerror:\s*)?(?:failed to fetch|load failed|networkerror when attempting to fetch resource)\.?$/i.test(trimmed)) {
    return true;
  }
  return false;
}

function extractHubPort(url?: string | null): string | null {
  if (!url) return null;
  try {
    const parsed = new URL(url);
    if (parsed.port) return parsed.port;
    if (parsed.protocol === 'https:') return '443';
    if (parsed.protocol === 'http:') return '80';
  } catch {}
  return null;
}

function splitDiagnosticMessage(message: string): { summary: string; detail: string | null } {
  const lines = message
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
  if (lines.length <= 1) return { summary: lines[0] ?? '', detail: null };
  return { summary: lines[0], detail: lines.slice(1).join('\n') };
}

export function formatLocalHubStatusError(status: LocalHubStatus): LocalHubErrorView {
  const logPath = status.log_path?.trim() || null;
  const raw = status.error?.trim() || '';

  if (status.running_managed && !status.reachable) {
    if (!raw || isRawTransportError(raw) || /^couldn[’']t reach\b/i.test(raw)) {
      return {
        summary: 'The local hub is still starting. First launch can take a few seconds—try again in a moment.',
        detail: null,
        logPath
      };
    }
    const parts = splitDiagnosticMessage(raw);
    return { summary: parts.summary, detail: parts.detail, logPath };
  }

  if (!raw) {
    return {
      summary: status.binary_path
        ? 'Could not start the local hub. Try again or check the app logs.'
        : 'Could not find the local hub service (wzyrmd) on this computer. Reinstall wzyrm or install wzyrmd on your PATH.',
      detail: null,
      logPath
    };
  }

  if (isRawTransportError(raw)) {
    const port = extractHubPort(status.url);
    return {
      summary: port
        ? `Couldn’t reach the local hub on port ${port}. Try starting it again, or check whether a firewall or another app is blocking it.`
        : 'Couldn’t reach the local hub on this computer. Try starting it again, or check your firewall settings.',
      detail: null,
      logPath
    };
  }

  const parts = splitDiagnosticMessage(raw);
  return { summary: parts.summary, detail: parts.detail, logPath };
}

export function formatLocalHubException(
  err: unknown,
  fallbackLogPath?: string | null
): LocalHubErrorView {
  const logPath = fallbackLogPath?.trim() || null;
  const raw = extractErrorMessage(err, '');
  if (!raw) {
    return {
      summary: 'Could not start the local hub. Try again or check the app logs.',
      detail: null,
      logPath
    };
  }
  if (/^failed to spawn wzyrmd\b/i.test(raw)) {
    return {
      summary: 'Could not launch the local hub service on this computer.',
      detail: raw,
      logPath
    };
  }
  if (isRawTransportError(raw)) {
    return {
      summary: 'Couldn’t reach the local hub on this computer. Try again in a moment.',
      detail: null,
      logPath
    };
  }
  const parts = splitDiagnosticMessage(raw);
  return { summary: parts.summary, detail: parts.detail, logPath };
}

export function localHubPresentation(opts: {
  inTauri: boolean;
  probe: LocalHubStatus | null;
  wsConnected: boolean;
  isCurrentlyLocal: boolean;
  starting: boolean;
  connecting: boolean;
  slowStart: boolean;
}): LocalHubPresentation {
  const liveLocal = opts.isCurrentlyLocal && opts.wsConnected;
  const reachable = Boolean(opts.probe?.reachable || liveLocal);

  if (opts.inTauri && !reachable && (opts.starting || opts.probe?.running_managed)) {
    return {
      state: 'starting',
      statusText: opts.starting ? 'Starting local hub…' : 'Local hub is starting…',
      hintText: opts.slowStart
        ? 'First launch can take a few seconds while your system verifies it.'
        : null,
      buttonLabel: opts.starting ? 'Starting local hub…' : 'Connect Local Hub',
      showGreenDot: false
    };
  }

  if (opts.connecting) {
    const warning = opts.probe?.warning?.trim() || null;
    return {
      state: reachable ? (warning ? 'warning' : 'ready') : 'unknown',
      statusText: opts.inTauri && reachable
        ? warning || 'Local hub is already running and ready.'
        : null,
      hintText: null,
      buttonLabel: 'Connecting…',
      showGreenDot: reachable
    };
  }

  if (reachable) {
    const warning = opts.probe?.warning?.trim() || null;
    return {
      state: warning ? 'warning' : 'ready',
      statusText: opts.inTauri ? warning || 'Local hub is already running and ready.' : null,
      hintText: null,
      buttonLabel: 'Use This Computer',
      showGreenDot: true
    };
  }

  if (opts.inTauri && opts.probe && !opts.probe.reachable) {
    return {
      state: 'stopped',
      statusText: 'Local hub is stopped.',
      hintText: null,
      buttonLabel: 'Start & Use Local Hub',
      showGreenDot: false
    };
  }

  return {
    state: 'unknown',
    statusText: null,
    hintText: null,
    buttonLabel: 'Use This Computer',
    showGreenDot: false
  };
}

export function localHubLogRevealLabel(platform?: string): string {
  const ua = platform ?? (typeof navigator !== 'undefined' ? navigator.platform || navigator.userAgent || '' : '');
  if (/Mac/i.test(ua)) return 'Show log in Finder';
  if (/Win/i.test(ua)) return 'Show log in Explorer';
  return 'Show log file';
}

export async function verifyLocalHubConnection<TStatus>(
  localUrl: string,
  testFn: (
    url: string,
    token?: string | null,
    signal?: AbortSignal
  ) => Promise<LocalHubTestResult<TStatus>>,
  opts?: {
    signal?: AbortSignal;
    delaysMs?: readonly number[];
    wait?: (ms: number, signal?: AbortSignal) => Promise<void>;
  }
): Promise<LocalHubTestResult<TStatus>> {
  const delays = opts?.delaysMs ?? POST_START_VERIFY_DELAYS_MS;
  const wait = opts?.wait ?? waitWithSignal;
  let last: LocalHubTestResult<TStatus> = {
    ok: false,
    error: 'Could not open your local library.'
  };
  for (let attempt = 0; attempt <= delays.length; attempt++) {
    if (opts?.signal?.aborted) {
      return { ok: false, error: 'Connection cancelled.' };
    }
    last = await testFn(localUrl, null, opts?.signal);
    if (last.ok || last.retryable === false || attempt >= delays.length) {
      return last;
    }
    try {
      await wait(delays[attempt], opts?.signal);
    } catch {
      return { ok: false, error: 'Connection cancelled.' };
    }
  }
  return last;
}
