import { isLanHubUrl, isSessionRejection, normalizePairingCode, pairingState, type PairingLink } from './pairing.ts';
import type { PairingClaimResponse, PairingPollResponse, PairingRequestResponse } from './types';
import type { WzyrmAndroidBridge } from './updates.ts';

export interface PairingConfirmation {
  name: string;
  code: string;
  approved: boolean;
}

export type PairingTarget =
  | PairingLink
  | { hubUrl: string; verifyCode: string; pairToken?: never; id?: never }
  | { hubUrl: string; transport?: string; pairToken?: never; id?: never; verifyCode?: never };

const expired = 'This pairing link has expired. Ask for a new code on the computer with your library.';
const used = 'This pairing link has already been used. Ask for a new code.';

export class PairingError extends Error {
  status?: number;
  code?: string;
  constructor(message: string, opts?: { status?: number; code?: string }) {
    super(message);
    this.name = 'PairingError';
    this.status = opts?.status;
    this.code = opts?.code;
  }
}

class PairingUnavailable extends PairingError {
  constructor() {
    super('Couldn’t reach the computer with your library. Check that it’s awake and both devices are on the same Wi-Fi or Tailscale.');
  }
}

export function canRetryPairingLink(error: unknown): boolean {
  return error instanceof PairingUnavailable || (error instanceof PairingError && error.status === 429);
}

export async function hasPairedSession(signal: AbortSignal): Promise<boolean> {
  try {
    const boot = await pairingRequest<{ device_id?: string }>('/api/v1/bootstrap', signal);
    if (typeof boot?.device_id !== 'string') throw new PairingUnavailable();
    return boot.device_id.trim() !== '';
  } catch (error) {
    if (error instanceof PairingError && error.status === 401) return false;
    throw error;
  }
}

interface AndroidSession {
  postMessage(libraryId: string): void;
  onmessage: ((event: MessageEvent<string>) => void) | null;
}

declare global {
  interface Window {
    WzyrmSession?: AndroidSession;
    WzyrmAndroid?: WzyrmAndroidBridge;
  }
}

export async function saveAndroidSession(bridge: AndroidSession | undefined, libraryId: string | undefined, signal: AbortSignal) {
  if (!bridge) return;
  signal.throwIfAborted();
  await new Promise<void>((resolve, reject) => {
    const finish = (error?: Error) => {
      clearTimeout(timer);
      signal.removeEventListener('abort', abort);
      bridge.onmessage = null;
      if (error) reject(error);
      else resolve();
    };
    const abort = () => finish(signal.reason);
    const failed = () => finish(new Error('The app couldn’t save this connection. Check free space and try again.'));
    const timer = setTimeout(failed, 8000);
    signal.addEventListener('abort', abort, { once: true });
    bridge.onmessage = event => event.data === 'saved' ? finish() : failed();
    try {
      bridge.postMessage(libraryId ?? '');
    } catch {
      failed();
    }
  });
}

async function pairingRequest<T>(url: string, signal: AbortSignal, body?: object): Promise<T> {
  const ctrl = new AbortController();
  const abort = () => ctrl.abort();
  const timer = setTimeout(abort, 10000);
  signal.addEventListener('abort', abort);
  try {
    signal.throwIfAborted();
    const response = await fetch(url, {
      method: body ? 'POST' : 'GET',
      headers: body ? { 'Content-Type': 'application/json' } : undefined,
      body: body && JSON.stringify(body),
      credentials: 'same-origin',
      cache: 'no-store',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      signal: ctrl.signal
    });
    if (!response.ok) {
      let apiCode = '';
      try {
        const errData = (await response.json()) as { error?: string };
        if (typeof errData?.error === 'string') apiCode = errData.error;
      } catch {}
      if (isSessionRejection(response.status, apiCode)) {
        throw new PairingError('This device needs to pair.', { status: 401, code: apiCode });
      }
      if (response.status === 400 && apiCode === 'invalid_pairing_code') {
        throw new PairingError('Enter the 6-digit code shown in Add a device.', { status: 400, code: apiCode });
      }
      if (response.status === 404 && apiCode === 'invalid_pairing_code') {
        throw new PairingError('That code didn’t match an open Add a device screen. Check the code and try again.', { status: 404, code: apiCode });
      }
      if (response.status === 410 || response.status === 404) {
        throw new PairingError(expired, { status: response.status, code: apiCode || 'pairing_expired' });
      }
      if (response.status === 409) {
        throw new PairingError(used, { status: 409, code: apiCode || 'pairing_used' });
      }
      if (response.status === 403) {
        throw new PairingError(
          apiCode === 'origin not allowed'
            ? 'Open the pairing link directly in your browser and try again.'
            : 'Direct requests aren’t available on this connection. Enter the 6-digit code from Add a device instead.',
          { status: 403, code: apiCode || 'direct_pairing_unavailable' }
        );
      }
      if (response.status === 429) {
        const msg =
          apiCode === 'too_many_code_attempts'
            ? 'Too many invalid code attempts. Try again in 5 minutes.'
            : 'Too many pairing attempts. Try again in a minute.';
        throw new PairingError(msg, { status: 429, code: apiCode || 'rate_limited' });
      }
      throw new PairingUnavailable();
    }
    return (await response.json()) as T;
  } catch (error) {
    if (signal.aborted) throw signal.reason;
    if (error instanceof TypeError || error instanceof SyntaxError || ctrl.signal.aborted) throw new PairingUnavailable();
    throw error;
  } finally {
    signal.removeEventListener('abort', abort);
    clearTimeout(timer);
  }
}

function waitForPoll(signal: AbortSignal) {
  return new Promise<void>((resolve, reject) => {
    signal.throwIfAborted();
    const abort = () => {
      clearTimeout(timer);
      reject(signal.reason);
    };
    const timer = setTimeout(() => {
      signal.removeEventListener('abort', abort);
      resolve();
    }, 1500);
    signal.addEventListener('abort', abort, { once: true });
  });
}

export async function joinPairing(
  target: PairingTarget,
  device: { device_name: string; device_kind: string; device_platform: string },
  signal: AbortSignal,
  confirm: (step: PairingConfirmation) => void
): Promise<PairingClaimResponse> {
  const origin = new URL(target.hubUrl);
  if (!/^https?:$/.test(origin.protocol) || origin.username || origin.password) throw new Error('Invalid hub address.');
  const base = origin.origin + '/api/v1/pairing/';

  let request: PairingRequestResponse & { pair_token?: string };
  let expectedCodeDigits: string | null = null;
  if ('pairToken' in target && target.pairToken) {
    request = await pairingRequest<PairingRequestResponse & { pair_token?: string }>(
      base + 'request',
      signal,
      { ...device, id: target.id, pair_token: target.pairToken }
    );
  } else if ('verifyCode' in target && target.verifyCode !== undefined) {
    expectedCodeDigits = normalizePairingCode(target.verifyCode);
    if (!expectedCodeDigits) {
      throw new PairingError('Enter the 6-digit code shown in Add a device.', { status: 400, code: 'invalid_pairing_code' });
    }
    request = await pairingRequest<PairingRequestResponse & { pair_token?: string }>(
      base + 'request-by-code',
      signal,
      { ...device, verify_code: expectedCodeDigits }
    );
  } else {
    request = await pairingRequest<PairingRequestResponse & { pair_token?: string }>(
      base + 'nearby-request',
      signal,
      { ...device }
    );
  }

  const id = request.id;
  const pairToken = ('pairToken' in target && target.pairToken) || request.pair_token;
  if (!id || ('id' in target && target.id && id !== target.id) || !pairToken || !/^\d{3} ?\d{3}$/.test(request.verify_code)) {
    throw new Error('This code doesn’t match the pairing link. Ask for a new code.');
  }
  if (expectedCodeDigits && normalizePairingCode(request.verify_code) !== expectedCodeDigits) {
    throw new Error('This code doesn’t match the pairing code. Ask for a new code.');
  }

  const name = request.hub_name || origin.hostname;
  const query = new URLSearchParams({ id, pair_token: pairToken });
  let status = request.status;
  let pollTailscaleUrl: string | undefined;
  let failures = 0;
  let shown: 'waiting' | 'approved' | undefined;
  while (!signal.aborted) {
    const state = pairingState(status);
    if (state === 'expired') throw new Error(expired);
    if (state === 'denied') throw new Error('Pairing was denied on ' + name + '.');
    if (state === 'connected') throw new Error(used);
    if (state !== 'waiting' && state !== 'approved') throw new Error('Unexpected pairing response.');
    if (state !== shown) {
      shown = state;
      confirm({ name, code: request.verify_code, approved: state === 'approved' });
    }
    if (state === 'approved') {
      const reply = await pairingRequest<PairingClaimResponse>(base + 'claim', signal, { id, pair_token: pairToken });
      if (!reply.session_token || !reply.device?.id || (request.library_id && reply.library_id !== request.library_id)) {
        throw new Error('Couldn’t confirm this library. Ask for a new code.');
      }
      if (!reply.tailscale_url && pollTailscaleUrl) {
        reply.tailscale_url = pollTailscaleUrl;
      }
      return reply;
    }
    await waitForPoll(signal);
    try {
      const poll = await pairingRequest<PairingPollResponse>(base + 'poll?' + query, signal);
      if (poll.id !== id || poll.verify_code !== request.verify_code) throw new Error('The pairing code changed. Ask for a new code.');
      status = poll.status;
      if (poll.status === 'approved' && poll.tailscale_url) {
        pollTailscaleUrl = poll.tailscale_url;
      }
      failures = 0;
    } catch (error) {
      if (!(error instanceof PairingUnavailable) || ++failures >= 3) throw error;
    }
  }
  throw signal.reason;
}

function validTailscaleUpgradeOrigin(raw: string): string | null {
  try {
    const ts = new URL(raw.trim());
    if (ts.protocol !== 'https:' || ts.username || ts.password) return null;
    if ((ts.pathname !== '' && ts.pathname !== '/') || ts.search || ts.hash) return null;
    const host = ts.hostname.toLowerCase();
    if (!host || host === 'localhost' || host.endsWith('.localhost')) return null;
    if (host.includes(':') || /^\d{1,3}(\.\d{1,3}){3}$/.test(host) || !host.includes('.')) return null;
    return ts.origin;
  } catch {
    return null;
  }
}

// Probes a hub's Tailscale HTTPS address after a LAN pairing approval so devices that also have
// Tailscale automatically upgrade from a home Wi-Fi IP to an anywhere HTTPS URL. Never throws.
export async function probeTailscaleUpgrade(
  currentHubUrl: string,
  tailscaleUrl: string | undefined,
  expectedLibraryId: string | undefined,
  sessionToken: string | null,
  signal?: AbortSignal,
  timeoutMs = 1500
): Promise<string | null> {
  const expectedLib = expectedLibraryId?.trim();
  if (!tailscaleUrl || !expectedLib || !isLanHubUrl(currentHubUrl)) return null;
  const tsOrigin = validTailscaleUpgradeOrigin(tailscaleUrl);
  if (!tsOrigin) return null;
  let curOrigin: string;
  try {
    curOrigin = new URL(currentHubUrl.trim()).origin;
  } catch {
    return null;
  }
  if (tsOrigin === curOrigin) return null;

  const ctrl = new AbortController();
  const abort = () => ctrl.abort();
  const timer = setTimeout(abort, timeoutMs);
  signal?.addEventListener('abort', abort, { once: true });
  try {
    if (signal?.aborted) return null;
    const healthResp = await fetch(`${tsOrigin}/api/v1/health`, {
      credentials: 'omit',
      cache: 'no-store',
      redirect: 'error',
      referrerPolicy: 'no-referrer',
      signal: ctrl.signal
    });
    if (!healthResp.ok) return null;
    const health = (await healthResp.json()) as { ok?: boolean; service?: string; library_id?: string };
    if (!health?.ok) return null;
    if (health.service && health.service !== 'wzyrm') return null;
    if (health.library_id !== expectedLib) return null;

    if (sessionToken) {
      const statusResp = await fetch(`${tsOrigin}/api/v1/status`, {
        headers: { Authorization: `Bearer ${sessionToken}` },
        credentials: 'omit',
        cache: 'no-store',
        redirect: 'error',
        referrerPolicy: 'no-referrer',
        signal: ctrl.signal
      });
      if (!statusResp.ok) return null;
      const status = (await statusResp.json()) as { hub?: { library_id?: string } };
      if (status?.hub?.library_id !== expectedLib) {
        return null;
      }
    }
    return tsOrigin;
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener('abort', abort);
  }
}
