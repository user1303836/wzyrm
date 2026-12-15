import type { ShareLink, ShareStatus } from './types';

const audiences = {
  loopback: 'Only this computer can open links right now.',
  lan: 'Devices on your local Wi-Fi network.',
  tailscale: 'Devices on your private Tailscale network.',
  public: 'Anyone with this link.'
};

type Tier = keyof typeof audiences;

function classify(host: string): Tier {
  host = host.toLowerCase().replace(/\.$/, '');
  const mapped = host.match(/^\[::ffff:([\da-f]+):([\da-f]+)\]$/);
  if (mapped) {
    const high = parseInt(mapped[1], 16);
    const low = parseInt(mapped[2], 16);
    return classify([high >> 8, high & 255, low >> 8, low & 255].join('.'));
  }
  if (!host || host === 'localhost' || host.endsWith('.localhost') || host === '[::1]' || host === '[::]') return 'loopback';
  if (host.endsWith('.ts.net') || host.startsWith('[fd7a:115c:a1e0:')) return 'tailscale';
  if (/^\d+\.\d+\.\d+\.\d+$/.test(host)) {
    const [a, b] = host.split('.').map(Number);
    if (a === 127 || a === 0) return 'loopback';
    if (a === 100 && b >= 64 && b < 128) return 'tailscale';
    if (a === 10 || (a === 192 && b === 168) || (a === 172 && b >= 16 && b < 32) || (a === 169 && b === 254)) return 'lan';
  }
  if (/^\[(?:f[cd][\da-f]{2}|fe[89ab][\da-f]):/.test(host) || /\.(local|lan|home\.arpa)$/.test(host) ||
    (!host.includes('.') && !host.includes(':'))) return 'lan';
  return 'public';
}

function endpoint(raw?: string) {
  if (!raw) return;
  try {
    const url = new URL(raw);
    if (!/^https?:$/.test(url.protocol) || url.username || url.password || url.search || url.hash ||
      !/^\/(?:s\/?)?$/.test(url.pathname)) return;
    const tier = classify(url.hostname);
    if (tier !== 'loopback') return { tier, baseUrl: url.origin };
  } catch {}
}

export function shareReachability(status: ShareStatus | null | undefined, hubUrl: string) {
  const hub = status?.hub;
  const ts = status?.tailscale;
  // An explicit empty share_url means the Serve proxy routes /s/ elsewhere.
  const excluded = ts?.share_url === '' ? endpoint(ts.serve_url)?.baseUrl : undefined;
  function available(raw?: string) {
    const candidate = endpoint(raw);
    return candidate?.baseUrl === excluded ? undefined : candidate;
  }
  const configured = available(hub?.share_base_url);
  const current = available(hubUrl);
  const serve = ts?.serve_active && ts.connected !== false && ts.serve_verified !== false ? endpoint(ts.share_url ?? ts.serve_url) : undefined;
  const funnel = ts?.funnel_active ? serve : undefined;
  const lan = endpoint(hub?.lan_url);
  const listener = hub?.listen ? endpoint(`http://${hub.listen}`) : undefined;

  const chosen = configured ?? funnel ?? (current?.tier === 'public' ? current : undefined) ?? serve ?? current ??
    (lan?.tier === 'lan' ? lan : undefined) ?? (listener?.tier === 'lan' ? listener : undefined);
  let tier: Tier = chosen?.tier ?? 'loopback';
  if (chosen && chosen.baseUrl === funnel?.baseUrl) tier = 'public';
  else if (chosen && chosen.baseUrl === serve?.baseUrl) tier = 'tailscale';
  return {
    tier,
    baseUrl: chosen?.baseUrl ?? '',
    audience: audiences[tier],
    online: hub?.server_role === 'nas' || hub?.server_role === 'server' ? 'Your server must remain online.' : 'Your computer must remain online.',
    canCreateLink: !!chosen
  };
}

export type ShareReachability = ReturnType<typeof shareReachability>;

export function shareLinkUrl(reach: ShareReachability, link: Pick<ShareLink, 'token'>): string {
  if (!reach.canCreateLink || !link.token) return '';
  return `${reach.baseUrl}/s/${encodeURIComponent(link.token)}`;
}

export function formatShareExpiry(expires: Date, now = new Date(), locale?: string): string {
  const tomorrow = new Date(now);
  tomorrow.setDate(now.getDate() + 1);
  const date = expires.toDateString();
  const day = date === tomorrow.toDateString() ? 'Tomorrow' : date === now.toDateString() ? 'Today'
    : expires.toLocaleDateString(locale, { month: 'short', day: 'numeric', year: 'numeric' });
  const time = expires.toLocaleTimeString(locale, { hour: 'numeric', minute: '2-digit' });
  return `${day} at ${time}`;
}

export function shareFallbackActions(fileCount: number, hasText: boolean, canCopyFiles: boolean) {
  return {
    copyFiles: fileCount && canCopyFiles ? (fileCount === 1 ? 'Copy file' : 'Copy files') : '',
    copyText: hasText,
    exportSelection: fileCount > 0 || hasText
  };
}
