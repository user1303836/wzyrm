import type { BrowserWindowTabs } from './native';
import type { Item } from './types';

export function tabDumpCount(item: Item) {
  const total = typeof item.metadata?.total_tabs === 'number' ? item.metadata.total_tabs : 0;
  // Empty threads omit reply_count on the wire.
  const remaining = item.reply_count ?? (item.reply_thread_id ? 0 : total);
  const changed = total > 0 && remaining !== total;
  const unit = !changed && remaining === 1 ? 'tab' : 'tabs';
  const label = changed ? `${remaining} of ${total} tabs` : `${remaining} ${unit}`;
  const compact = changed ? `${remaining}/${total}` : String(remaining);
  return { remaining, label, compact, compactLabel: `${compact} ${unit}` };
}

export function normalizeTabUrl(raw: string) {
  try {
    const url = new URL(raw);
    if (!/^https?:$/.test(url.protocol) || url.username || url.password) return '';
    for (const key of [...url.searchParams.keys()]) {
      if (/^(utm_.*|fbclid|gclid|igshid)$/i.test(key)) url.searchParams.delete(key);
    }
    url.searchParams.sort();
    const route = url.hash.includes('/') || url.hash.startsWith('#!') || url.hostname === 'mail.google.com' ? url.hash : '';
    return url.host.replace(/^www\./, '') + url.pathname.replace(/\/+$/, '') + url.search + route;
  } catch {
    return '';
  }
}

export function tabUrl(item: Item): string {
  const raw = item.metadata?.tab_url;
  const link = item.links?.[0];
  return (typeof raw === 'string' && raw ? raw : link?.url || link?.canonical_url || item.body).trim();
}

export function openTabKeys(windows: BrowserWindowTabs[]): Set<string> | null {
  const keys = new Set(windows.flatMap(win => win.tabs.map(tab => normalizeTabUrl(tab.url))).filter(Boolean));
  return keys.size ? keys : null;
}

export function tabSession(items: Item[], open: ReadonlySet<string> | null) {
  const seen = new Set<string>();
  const urls: string[] = [];
  const missing: string[] = [];
  for (const item of items) {
    const url = tabUrl(item);
    const key = normalizeTabUrl(url);
    if (!key || seen.has(key)) continue;
    seen.add(key);
    urls.push(url);
    if (!open?.has(key)) missing.push(url);
  }
  return { urls, missing, alreadyOpen: urls.length - missing.length };
}

export function visibleTabSelection(selected: Set<string>, visibleIds: string[]) {
  if (!selected.size) return selected;
  const visible = new Set(visibleIds);
  const kept = [...selected].filter(id => visible.has(id));
  return kept.length === selected.size ? selected : new Set(kept);
}
