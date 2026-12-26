import type { Item, NearbyHub, PairingMethod, PairingSessionCreated, PairingState, PairingStatus, TailscaleStatus, WSEvent } from './types';

export interface PairingLink {
  hubUrl: string;
  pairToken: string;
  id?: string;
}

export function androidPairingIntent(link: PairingLink): string {
  const params = new URLSearchParams({ url: link.hubUrl, p: link.pairToken });
  if (link.id) params.set('id', link.id);
  return `intent://pair?${params}#Intent;scheme=wzyrm;package=io.wzyrm.android;end`;
}

export function isSessionRejection(status: number, code: unknown, hasBearer = false): boolean {
  return status === 401 && (code === 'pairing_required' || code === 'invalid_device_session' ||
    (hasBearer && code === 'unauthorized'));
}

export function normalizePairingCode(raw: string): string | null {
  const cleaned = raw.trim();
  if (!cleaned) return null;
  let digits = '';
  for (const ch of cleaned) {
    if (ch >= '0' && ch <= '9') digits += ch;
    else if (ch === ' ' || ch === '-' || ch === '\t' || ch === '\n' || ch === '\r') continue;
    else return null;
  }
  return digits.length === 6 ? digits : null;
}

export function formatPairingCodeInput(raw: string): string {
  const digits = raw.replace(/\D+/g, '').slice(0, 6);
  return digits.length > 3 ? `${digits.slice(0, 3)} ${digits.slice(3)}` : digits;
}

export function formatShortHubAddress(hubUrl: string): string {
  const raw = hubUrl.trim();
  if (!raw) return '';
  try {
    const u = new URL(raw);
    const host = u.hostname.replace(/\.$/, '');
    const isDefaultPort =
      !u.port || (u.protocol === 'https:' && u.port === '443') || (u.protocol === 'http:' && u.port === '80');
    return isDefaultPort ? host : `${host}:${u.port}`;
  } catch {
    return raw.replace(/^https?:\/\//i, '').replace(/\/.*$/, '').replace(/\.$/, '');
  }
}

export function isLanHubUrl(hubUrl: string): boolean {
  try {
    const u = new URL(hubUrl);
    const host = u.hostname.replace(/^\[|\]$/g, '').replace(/\.$/, '').toLowerCase();
    if (!host || host === 'localhost' || host === '127.0.0.1' || host === '::1') return false;
    if (host.endsWith('.ts.net')) return false;
    if (host.endsWith('.local') || host.endsWith('.lan') || host.startsWith('192.168.') || host.startsWith('10.')) {
      return true;
    }
    const m = host.match(/^172\.(\d+)\./);
    if (m) {
      const second = Number(m[1]);
      if (second >= 16 && second <= 31) return true;
    }
    return u.protocol === 'http:';
  } catch {
    return false;
  }
}

export function mergeDiscoveredHubs(
  primary: readonly NearbyHub[],
  secondary: readonly NearbyHub[] = [],
  excludeLibraryId?: string | null
): NearbyHub[] {
  const excluded = excludeLibraryId?.trim() || '';
  const byKey = new Map<string, NearbyHub>();

  const normalizeKey = (hub: NearbyHub) => {
    const id = hub.library_id?.trim();
    if (id) return `id:${id}`;
    return `url:${hub.url.trim().replace(/\/+$/, '').toLowerCase()}`;
  };

  const ingest = (hub: NearbyHub) => {
    const url = hub.url?.trim().replace(/\/+$/, '');
    if (!url) return;
    if (excluded && hub.library_id?.trim() === excluded) return;

    const isTailscale = hub.transport === 'tailscale' || Boolean(hub.tailscale_url && hub.tailscale_url === url);
    const normalized: NearbyHub = {
      ...hub,
      url,
      transport: isTailscale ? 'tailscale' : (hub.transport || 'lan'),
      ...(isTailscale ? { tailscale_url: hub.tailscale_url || url } : {})
    };

    const key = normalizeKey(normalized);
    const existing = byKey.get(key);
    if (!existing) {
      byKey.set(key, normalized);
      return;
    }

    const existingTs = existing.transport === 'tailscale';
    if (isTailscale && !existingTs) {
      byKey.set(key, {
        ...existing,
        ...normalized,
        name: normalized.name || existing.name,
        role: normalized.role || existing.role,
        pair_enabled: normalized.pair_enabled || existing.pair_enabled
      });
    } else if (!isTailscale && existingTs) {
      byKey.set(key, {
        ...normalized,
        ...existing,
        name: existing.name || normalized.name,
        role: existing.role || normalized.role,
        pair_enabled: existing.pair_enabled || normalized.pair_enabled
      });
    }
  };

  for (const h of primary) ingest(h);
  for (const h of secondary) ingest(h);

  return [...byKey.values()].sort((a, b) => {
    const nameCmp = (a.name || '').toLowerCase().localeCompare((b.name || '').toLowerCase());
    if (nameCmp !== 0) return nameCmp;
    const aTs = a.transport === 'tailscale' ? 0 : 1;
    const bTs = b.transport === 'tailscale' ? 0 : 1;
    if (aTs !== bTs) return aTs - bTs;
    return a.url.localeCompare(b.url);
  });
}

export function isPairingRoute(location: Pick<Location, 'pathname' | 'href'>): boolean {
  return /^\/pair\/?$/.test(location.pathname) || (location.pathname === '/' && !!parsePairingLink(location.href));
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

export function privateAccessUrl(ts?: TailscaleStatus) {
  if (!ts?.connected || !ts.serve_active || ts.serve_verified === false || (ts.issue && ts.issue !== 'network') ||
      !ts.serve_url?.startsWith('https://')) return null;
  try {
    const url = new URL(ts.serve_url);
    if (url.username || url.password || url.pathname !== '/' || url.search || url.hash ||
        url.hostname !== ts.dns_name?.toLowerCase().replace(/\.$/, '')) return null;
    return url.origin;
  } catch { return null; }
}

export function retryTailscalePairing(action: string, setup: string, elapsedMs: number) {
  const awaitingConsent = action === setup && (action === 'connect_tailscale' || action === 'enable_serve');
  return (action === 'wait' || awaitingConsent) && elapsedMs < (setup ? 120_000 : 60_000);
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
