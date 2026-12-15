import { pairingState, type PairingLink } from './pairing.ts';
import type { PairingClaimResponse, PairingPollResponse, PairingRequestResponse } from './types';

export interface PairingConfirmation {
  name: string;
  code: string;
  approved: boolean;
}

const expired = 'This pairing link has expired. Ask for a new code on the computer with your library.';
const used = 'This pairing link has already been used. Ask for a new code.';

class PairingUnavailable extends Error {
  constructor() {
    super('Couldn’t reach the computer with your library. Check that it’s awake and both devices are on the same Wi-Fi or Tailscale.');
  }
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
    if (response.status === 410 || response.status === 404) throw new Error(expired);
    if (response.status === 409) throw new Error(used);
    if (response.status === 403) throw new Error('Turn on Local Wi-Fi on the computer with your library.');
    if (response.status === 429) throw new Error('Too many pairing attempts. Try again in a minute.');
    if (!response.ok) throw new PairingUnavailable();
    return await response.json() as T;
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
  target: PairingLink | { hubUrl: string; pairToken?: never; id?: never },
  device: { device_name: string; device_kind: string; device_platform: string },
  signal: AbortSignal,
  confirm: (step: PairingConfirmation) => void
): Promise<PairingClaimResponse> {
  const origin = new URL(target.hubUrl);
  if (!/^https?:$/.test(origin.protocol) || origin.username || origin.password) throw new Error('Invalid hub address.');
  const base = origin.origin + '/api/v1/pairing/';
  const request = await pairingRequest<PairingRequestResponse & { pair_token?: string }>(
    base + (target.pairToken ? 'request' : 'nearby-request'), signal,
    { ...device, id: target.id, pair_token: target.pairToken }
  );
  const id = request.id;
  const pairToken = target.pairToken || request.pair_token;
  if (!id || (target.id && id !== target.id) || !pairToken || !/^\d{3} ?\d{3}$/.test(request.verify_code)) {
    throw new Error('This code doesn’t match the pairing link. Ask for a new code.');
  }

  const name = request.hub_name || origin.hostname;
  const query = new URLSearchParams({ id, pair_token: pairToken });
  let status = request.status;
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
      return reply;
    }
    await waitForPoll(signal);
    try {
      const poll = await pairingRequest<PairingPollResponse>(base + 'poll?' + query, signal);
      if (poll.id !== id || poll.verify_code !== request.verify_code) throw new Error('The pairing code changed. Ask for a new code.');
      status = poll.status;
      failures = 0;
    } catch (error) {
      if (!(error instanceof PairingUnavailable) || ++failures >= 3) throw error;
    }
  }
  throw signal.reason;
}
