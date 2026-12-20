import type { Item, PairingMethod, PairingSessionCreated, PairingState, PairingStatus, WSEvent } from './types';

export interface PairingLink {
  hubUrl: string;
  pairToken: string;
  id?: string;
}

export function parsePairingLink(input: string): PairingLink | null {
  const raw = input.trim();
  if (!/^https?:\/\/[^/]/i.test(raw) || /[\s\\]/.test(raw)) return null;
  let url: URL;
  try { url = new URL(raw); } catch { return null; }
  if (url.username || url.password || url.port === '0') return null;

  const pairPath = /^\/pair\/?$/.test(url.pathname);
  const fragment = url.hash.slice(1).replace(/^\//, '');
  const pairHash = /^pair[?&=/]/.test(fragment);
  if (!pairPath && !(pairHash && url.pathname === '/')) return null;
  const params = url.searchParams;
  if (fragment) {
    if (fragment.startsWith('pair/')) {
      const parts = fragment.slice(5).split('/');
      if (parts.length > 2) return null;
      if (parts.length === 2) params.append('id', parts[0]);
      params.append('p', parts.at(-1)!);
    } else if (fragment.startsWith('pair=')) {
      const fields = new URLSearchParams(fragment);
      const hasToken = ['p', 'pair_token', 'token'].some(key => fields.has(key));
      fields.forEach((value, key) => params.append(key === 'pair' ? (hasToken ? 'id' : 'p') : key, value));
    } else {
      const fields = new URLSearchParams(pairHash ? fragment.slice(5) : fragment);
      fields.forEach((value, key) => params.append(key, value));
    }
  }
  const tokens = ['p', 'pair_token', 'token'].flatMap(key => params.getAll(key));
  const ids = params.getAll('id');
  if (tokens.length !== 1 || !/^[A-Za-z0-9._~+/-]{1,512}={0,2}$/.test(tokens[0]) ||
      ids.length > 1 || (ids.length && !/^[A-Za-z0-9_-]{1,128}$/.test(ids[0]))) return null;
  return { hubUrl: url.origin, pairToken: tokens[0], ...(ids.length ? { id: ids[0] } : {}) };
}

export function pairingState(status: PairingStatus): PairingState {
  if (status === 'requested') return 'waiting';
  if (status === 'claimed') return 'connected';
  return status;
}

export function pairingArrival(event: WSEvent, deviceId: string | undefined, clientId: string): Item | null {
  if (!deviceId || event.type !== 'item.created' || event.replayed || event.restored || event.client_id === clientId ||
      event.actor_id !== 'device:' + deviceId || !event.item_id || event.payload?.id !== event.item_id) return null;
  return event.payload as Item;
}

export function pairingCodes(
  create: (method: PairingMethod) => Promise<PairingSessionCreated>,
  deny: (id: string) => Promise<void>
) {
  let generation = 0;
  let activeId: string | undefined;

  function clear(revoke = true) {
    generation++;
    if (revoke && activeId) void deny(activeId).catch(() => {});
    activeId = undefined;
  }

  async function next(method: PairingMethod) {
    clear();
    const run = generation;
    try {
      const session = await create(method);
      if (generation !== run || session.method !== method) {
        void deny(session.id).catch(() => {});
        if (generation !== run) return null;
        throw new Error('Update wzyrm on the computer with your library to use this connection.');
      }
      activeId = session.id;
      return session;
    } catch (error) {
      if (generation !== run) return null;
      throw error;
    }
  }

  return { next, clear };
}
