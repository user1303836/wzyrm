export const DEFAULT_HUB_URL = 'http://127.0.0.1:7433';
export const DEFAULT_CHANNEL = 'general';

const MIME_TO_EXT = {
  'image/jpeg': 'jpg',
  'image/jpg': 'jpg',
  'image/png': 'png',
  'image/webp': 'webp',
  'image/gif': 'gif',
  'image/avif': 'avif',
  'image/svg+xml': 'svg',
  'image/bmp': 'bmp',
  'image/x-icon': 'ico',
  'image/vnd.microsoft.icon': 'ico'
};

const VALID_IMAGE_EXTS = new Set(['jpg', 'jpeg', 'png', 'webp', 'gif', 'avif', 'svg', 'bmp', 'ico']);

function getExtApi() {
  return globalThis.chrome ?? globalThis.browser ?? null;
}

export function normalizeHubUrl(raw) {
  const trimmed = String(raw ?? '').trim();
  if (!trimmed) return DEFAULT_HUB_URL;
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    throw new Error('Hub URL must start with http:// or https://');
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    throw new Error('Hub URL must use http:// or https://');
  }
  if (parsed.username || parsed.password) throw new Error('Use a hub URL without a username or password.');
  parsed.search = '';
  parsed.hash = '';
  return parsed.href.replace(/\/+$/, '');
}

export function originPatternForUrl(rawUrl) {
  try {
    const parsed = new URL(rawUrl);
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null;
    // MV3 host match patterns reject explicit port numbers.
    return `${parsed.protocol}//${parsed.hostname}/*`;
  } catch {
    return null;
  }
}

export function hostLabel(hubUrl) {
  try {
    const parsed = new URL(hubUrl);
    return parsed.host;
  } catch {
    return hubUrl;
  }
}

export function isRestrictedTabUrl(url) {
  if (!url) return true;
  const lower = url.toLowerCase();
  const blockedPrefixes = [
    'chrome://',
    'chrome-extension://',
    'edge://',
    'brave://',
    'arc://',
    'about:',
    'moz-extension://',
    'devtools://',
    'view-source:',
    'https://chromewebstore.google.com/',
    'https://chrome.google.com/webstore',
    'https://addons.mozilla.org/'
  ];
  return blockedPrefixes.some((p) => lower.startsWith(p));
}

export async function loadConfig() {
  const ext = getExtApi();
  let syncData = {};
  let localData = {};

  if (ext?.storage?.sync) {
    try {
      syncData = await ext.storage.sync.get(['hubUrl', 'lastChannel']);
    } catch {}
  }
  if (ext?.storage?.local) {
    try {
      localData = await ext.storage.local.get(['hubUrl', 'apiToken', 'lastChannel', 'lastChannelId']);
    } catch {}
  }

  let hubUrl = DEFAULT_HUB_URL;
  let configured = false;
  try {
    const stored = localData.hubUrl || syncData.hubUrl;
    hubUrl = normalizeHubUrl(stored);
    configured = !!stored?.trim();
  } catch {
    hubUrl = DEFAULT_HUB_URL;
  }

  return {
    hubUrl,
    configured,
    apiToken: configured && localData.hubUrl ? String(localData.apiToken ?? '').trim() : '',
    lastChannelId: localData.lastChannelId || '',
    lastChannel: String(localData.lastChannel || syncData.lastChannel || DEFAULT_CHANNEL).trim() || DEFAULT_CHANNEL
  };
}

let settingsWrites = Promise.resolve();

export function saveConfig(partial) {
  const write = settingsWrites.then(() => writeConfig(partial));
  settingsWrites = write.then(() => {}, () => {});
  return write;
}

async function writeConfig(partial) {
  const ext = getExtApi();
  const current = await loadConfig();
  const next = {
    configured: partial.hubUrl !== undefined || current.configured,
    hubUrl: partial.hubUrl !== undefined ? normalizeHubUrl(partial.hubUrl) : current.hubUrl,
    apiToken: partial.apiToken !== undefined ? String(partial.apiToken).trim() : current.apiToken,
    lastChannelId: partial.lastChannel !== undefined ? partial.lastChannelId || '' : current.lastChannelId,
    lastChannel: partial.lastChannel !== undefined
      ? (String(partial.lastChannel).trim() || DEFAULT_CHANNEL)
      : current.lastChannel
  };
  if (next.hubUrl !== current.hubUrl) {
    next.lastChannelId = '';
    if (next.apiToken === current.apiToken) next.apiToken = '';
    if (partial.lastChannel === undefined) next.lastChannel = DEFAULT_CHANNEL;
  }

  if (ext?.storage?.local) {
    await ext.storage.local.set({
      ...(next.configured && { hubUrl: next.hubUrl }),
      apiToken: next.apiToken,
      lastChannelId: next.lastChannelId,
      lastChannel: next.lastChannel
    });
  }
  if (ext?.storage?.sync) {
    try {
      await ext.storage.sync.set({
        ...(next.configured && { hubUrl: next.hubUrl }),
        lastChannel: next.lastChannel
      });
    } catch {}
  }

  return next;
}

export function buildHeaders(apiToken, extra = {}) {
  const headers = new Headers(extra);
  headers.set('X-Device-Name', 'browser');
  if (apiToken) {
    headers.set('Authorization', `Bearer ${apiToken}`);
  }
  return headers;
}

async function fetchJson(url, options, timeoutMs = 8000) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const res = await fetch(url, { ...options, signal: controller.signal });
    if (!res.ok) throw await parseErrorResponse(res);
    return await res.json();
  } catch (err) {
    if (err?.status || err instanceof SyntaxError) throw err;
    if (err?.name === 'AbortError') {
      const timeoutErr = new Error('Request timed out');
      timeoutErr.status = 0;
      throw timeoutErr;
    }
    const netErr = new Error('Hub unreachable');
    netErr.status = 0;
    throw netErr;
  } finally {
    clearTimeout(timer);
  }
}

async function parseErrorResponse(res) {
  let msg = `HTTP ${res.status}`;
  try {
    const data = await res.json();
    if (data?.error) msg = data.error;
  } catch {}
  if (res.status === 401 || res.status === 403) {
    msg = 'Unauthorized — check API token';
  }
  const err = new Error(msg);
  err.status = res.status;
  return err;
}

export function pageLookupUrl(raw, hubUrl) {
  if (!hubUrl || !isDumpableTabUrl(raw, hubUrl)) return '';
  const url = new URL(raw);
  url.hash = '';
  for (const key of [...url.searchParams.keys()]) {
    if (/^(utm_.*|fbclid|gclid|igshid|s|t)$/i.test(key)) url.searchParams.delete(key);
  }
  return url.href;
}

export async function lookupLink(config, pageUrl) {
  const url = pageLookupUrl(pageUrl, config.hubUrl);
  if (!url) return null;
  return fetchJson(
    `${normalizeHubUrl(config.hubUrl)}/api/v1/links/lookup?url=${encodeURIComponent(url)}`,
    { headers: buildHeaders(config.apiToken), cache: 'no-store', redirect: 'error' },
    3500
  );
}

export async function fetchDumpTabs(config, id) {
  const dump = await fetchJson(
    `${normalizeHubUrl(config.hubUrl)}/api/v1/tab-dumps/${encodeURIComponent(id)}`,
    { headers: buildHeaders(config.apiToken) }
  );
  return dump.tabs || [];
}

export function isPermanentChannel(ch) {
  return !!ch?.slug && ch.slug !== '_' && ch.kind !== 'scratchpad' && !ch.default_ttl_sec;
}

export async function fetchChannel(config, idOrSlug, timeoutMs = 5000) {
  if (!idOrSlug) return null;
  const base = normalizeHubUrl(config.hubUrl);
  return fetchJson(
    `${base}/api/v1/channels/${encodeURIComponent(idOrSlug)}`,
    {
      method: 'GET',
      headers: buildHeaders(config.apiToken)
    },
    timeoutMs
  );
}

export async function fetchChannels(config, timeoutMs = 5000) {
  const base = normalizeHubUrl(config.hubUrl);
  const channels = await fetchJson(
    `${base}/api/v1/channels`,
    {
      method: 'GET',
      headers: buildHeaders(config.apiToken)
    },
    timeoutMs
  );
  if (!Array.isArray(channels)) return [];

  return [...channels].sort((a, b) => {
    if (a.slug === DEFAULT_CHANNEL && b.slug !== DEFAULT_CHANNEL) return -1;
    if (b.slug === DEFAULT_CHANNEL && a.slug !== DEFAULT_CHANNEL) return 1;
    return 0;
  });
}

export async function createTextItem(config, channelSlug, { body, tags = [], captureId }) {
  const base = normalizeHubUrl(config.hubUrl);
  const slug = encodeURIComponent(channelSlug || DEFAULT_CHANNEL);
  const payload = { body: String(body ?? '') };
  if (captureId) payload.capture_id = captureId;
  if (tags.length > 0) payload.tags = tags;

  return fetchJson(
    `${base}/api/v1/channels/${slug}/items`,
    {
      method: 'POST',
      headers: buildHeaders(config.apiToken, { 'Content-Type': 'application/json' }),
      body: JSON.stringify(payload)
    },
    15000
  );
}

export async function createMultipartItem(config, channelSlug, { body = '', tags = [], files = [], captureId }) {
  const base = normalizeHubUrl(config.hubUrl);
  const slug = encodeURIComponent(channelSlug || DEFAULT_CHANNEL);
  const form = new FormData();
  if (captureId) form.append('capture_id', captureId);
  if (body) form.append('body', body);
  if (tags.length > 0) form.append('tags', tags.join(','));
  form.append('source_device', 'browser');

  for (let i = 0; i < files.length; i++) {
    const entry = files[i];
    const name = entry.filename || `image-${i + 1}.png`;
    form.append('files', entry.blob, name);
  }

  return fetchJson(
    `${base}/api/v1/channels/${slug}/items`,
    {
      method: 'POST',
      headers: buildHeaders(config.apiToken),
      body: form
    },
    45000
  );
}

export function isDumpableTabUrl(rawUrl, hubUrl = '') {
  if (!rawUrl) return false;
  let parsed;
  try {
    parsed = new URL(rawUrl);
  } catch {
    return false;
  }
  if ((parsed.protocol !== 'http:' && parsed.protocol !== 'https:') || parsed.username || parsed.password) {
    return false;
  }
  if (hubUrl) {
    try {
      const hubOrigin = new URL(normalizeHubUrl(hubUrl)).origin;
      if (parsed.origin === hubOrigin) return false;
    } catch {}
  }
  return true;
}

export function normalizeTabUrl(raw) {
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

export function missingUrls(urls, tabs) {
  const seen = new Set(tabs.map(tab => normalizeTabUrl(tab.url)));
  return urls.filter(url => {
    const key = normalizeTabUrl(url);
    if (!key || seen.has(key)) return false;
    seen.add(key);
    return true;
  });
}

export function filterDumpableTabs(rawTabs, hubUrl = '') {
  const out = [];
  for (const tab of Array.isArray(rawTabs) ? rawTabs : []) {
    const url = String(tab?.url || '').trim();
    if (!isDumpableTabUrl(url, hubUrl)) continue;
    let domain = '';
    try {
      domain = new URL(url).hostname.replace(/^www\./i, '');
    } catch {}
    const rawFavicon = String(tab?.favIconUrl || tab?.favicon_url || '').trim();
    const faviconUrl = /^https?:\/\//i.test(rawFavicon) ? rawFavicon : '';
    out.push({
      id: tab?.id ?? null,
      windowId: tab?.windowId ?? null,
      url,
      title: String(tab?.title || '').trim(),
      favicon_url: faviconUrl,
      pinned: Boolean(tab?.pinned),
      domain
    });
  }
  return out;
}

export function scopeDumpableTabs(allTabs, currentWindowId, scope = 'current') {
  const list = Array.isArray(allTabs) ? allTabs : [];
  const windowOrder = [];
  const windowSet = new Set();

  if (currentWindowId != null && list.some((t) => t.windowId === currentWindowId)) {
    windowOrder.push(currentWindowId);
    windowSet.add(currentWindowId);
  }
  for (const tab of list) {
    if (tab.windowId != null && !windowSet.has(tab.windowId)) {
      windowSet.add(tab.windowId);
      windowOrder.push(tab.windowId);
    }
  }

  const currentTabs = currentWindowId != null
    ? list.filter((t) => t.windowId === currentWindowId)
    : list;

  const hasMultipleWindows = windowOrder.length > 1 || (currentWindowId != null && list.length > currentTabs.length);
  let scopedTabs;
  if (scope === 'all' && hasMultipleWindows) {
    const rank = new Map(windowOrder.map((id, idx) => [id, idx]));
    scopedTabs = [...list].sort((a, b) => {
      const ra = rank.has(a.windowId) ? rank.get(a.windowId) : windowOrder.length;
      const rb = rank.has(b.windowId) ? rank.get(b.windowId) : windowOrder.length;
      return ra - rb;
    });
  } else {
    scopedTabs = currentTabs;
  }

  return {
    tabs: scopedTabs,
    currentCount: currentTabs.length,
    allCount: list.length,
    windowCount: windowOrder.length,
    windowOrder,
    hasMultipleWindows
  };
}

export function buildTabDumpPayload(selectedTabs, { keepPinned = true, activeTabId = null, currentWindowId = null, liveTabs } = {}) {
  const deduped = [];
  const byUrl = new Map();
  const live = liveTabs && new Map(liveTabs.map(tab => [tab.id, tab]));
  const closeEntries = [];
  const closeWindowIds = new Set();

  for (const tab of selectedTabs) {
    if (!tab?.url) continue;
    const key = normalizeTabUrl(tab.url);
    if (!key) continue;
    const existing = byUrl.get(key);
    if (existing) {
      if (tab.pinned) existing.pinned = true;
      if (!existing.title && tab.title) existing.title = tab.title;
      if (!existing.favicon_url && tab.favicon_url) existing.favicon_url = tab.favicon_url;
    } else {
      const entry = {
        url: tab.url,
        title: tab.title || '',
        pinned: Boolean(tab.pinned)
      };
      if (tab.favicon_url) entry.favicon_url = tab.favicon_url;
      byUrl.set(key, entry);
      deduped.push(entry);
    }
    if (live) {
      const current = live.get(tab.id);
      if (!current || current.windowId !== tab.windowId || current.url !== tab.url ||
          (current.pendingUrl && current.pendingUrl !== tab.url) || (keepPinned && current.pinned)) continue;
    }
    if (tab.id != null && !(keepPinned && tab.pinned)) {
      closeEntries.push(tab);
      if (tab.windowId != null) closeWindowIds.add(tab.windowId);
    }
  }

  // Close tabs in other windows before the active popup tab so fallback loops never abort mid-close.
  closeEntries.sort((a, b) => {
    const rank = (t) => {
      if (activeTabId != null && t.id === activeTabId) return 2;
      if (currentWindowId != null && t.windowId === currentWindowId) return 1;
      return 0;
    };
    return rank(a) - rank(b);
  });

  return {
    tabs: deduped,
    tabIdsToClose: closeEntries.map((t) => t.id),
    closeWindowCount: closeWindowIds.size
  };
}

export function defaultTabDumpTitle(date = new Date()) {
  return `${date.getMonth() + 1}/${date.getDate()}/${date.getFullYear()} Tab Dump`;
}

export function detectBrowserName(userAgent = globalThis.navigator?.userAgent || '') {
  const ua = String(userAgent || '');
  if (globalThis.navigator?.brave) return 'Brave';
  if (/Edg\//i.test(ua)) return 'Edge';
  if (/Firefox\//i.test(ua)) return 'Firefox';
  if (/Vivaldi\//i.test(ua)) return 'Vivaldi';
  if (/OPR\//i.test(ua)) return 'Opera';
  if (/Chrome\//i.test(ua)) return 'Chrome';
  if (/Safari\//i.test(ua)) return 'Safari';
  return 'Browser';
}

export async function createTabDump(config, channelSlug, { title = '', browser = '', tabs = [] }) {
  const base = normalizeHubUrl(config.hubUrl);
  const slug = encodeURIComponent(channelSlug || DEFAULT_CHANNEL);
  const payload = {
    title: String(title || '').trim(),
    source_device: 'browser',
    browser: String(browser || detectBrowserName()).trim(),
    tabs
  };

  return fetchJson(
    `${base}/api/v1/channels/${slug}/tab-dumps`,
    {
      method: 'POST',
      headers: buildHeaders(config.apiToken, { 'Content-Type': 'application/json' }),
      body: JSON.stringify(payload)
    },
    20000
  );
}

export function buildPageBody({ title, url, note }) {
  const cleanTitle = String(title ?? '').trim();
  const cleanUrl = String(url ?? '').trim();
  const cleanNote = String(note ?? '').trim();
  const lines = [];

  if (cleanTitle && cleanTitle !== cleanUrl) {
    lines.push(cleanTitle);
  }
  if (cleanUrl) {
    lines.push(cleanUrl);
  }
  if (cleanNote) {
    if (lines.length > 0) lines.push('');
    lines.push(cleanNote);
  }
  return lines.join('\n').trim();
}

export function inferImageFilename(rawUrl, mimeType = '', index = 0) {
  const normMime = String(mimeType).split(';')[0].trim().toLowerCase();
  const mimeExt = MIME_TO_EXT[normMime] || '';
  let baseName = '';

  if (rawUrl && !/^data:/i.test(rawUrl)) {
    try {
      const parsed = new URL(rawUrl);
      const lastSeg = decodeURIComponent(parsed.pathname.split('/').filter(Boolean).pop() || '');
      baseName = lastSeg.replace(/[^a-zA-Z0-9._-]+/g, '-').replace(/^-+|-+$/g, '');
      if (baseName.length > 80) {
        const dot = baseName.lastIndexOf('.');
        if (dot > 0 && baseName.length - dot <= 6) {
          baseName = baseName.slice(0, 72) + baseName.slice(dot);
        } else {
          baseName = baseName.slice(0, 80);
        }
      }
    } catch {}
  }

  if (!baseName) {
    return `image-${index + 1}.${mimeExt || 'png'}`;
  }

  const dot = baseName.lastIndexOf('.');
  const rawExt = dot > 0 ? baseName.slice(dot + 1).toLowerCase() : '';
  if (VALID_IMAGE_EXTS.has(rawExt)) {
    return baseName;
  }
  return `${baseName}.${mimeExt || 'png'}`;
}

export function makeSnapFilename(pageUrl, elementHint = '') {
  let host = 'page';
  try {
    host = new URL(pageUrl).hostname.replace(/^www\./, '');
  } catch {}
  const hostSlug = host.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 32) || 'page';
  const hintSlug = String(elementHint || '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 24);
  const now = new Date();
  const stamp = [
    String(now.getHours()).padStart(2, '0'),
    String(now.getMinutes()).padStart(2, '0'),
    String(now.getSeconds()).padStart(2, '0')
  ].join('');
  return hintSlug ? `snap-${hostSlug}-${hintSlug}-${stamp}.png` : `snap-${hostSlug}-${stamp}.png`;
}

export function dataUrlToBlob(dataUrl) {
  const raw = String(dataUrl ?? '');
  if (!/^data:/i.test(raw)) throw new Error('Invalid data URL');
  const comma = raw.indexOf(',');
  if (comma === -1) throw new Error('Invalid data URL');

  const header = raw.slice(5, comma);
  const payload = raw.slice(comma + 1);
  const isBase64 = /(?:^|;)base64(?:;|$)/i.test(header);
  const mimePart = header.split(';')[0].trim().toLowerCase();
  const mime = mimePart && mimePart !== 'base64' ? mimePart : 'application/octet-stream';

  if (isBase64) {
    let b64 = payload;
    if (b64.includes('%')) {
      try {
        b64 = decodeURIComponent(b64);
      } catch {}
    }
    b64 = b64.replace(/\s+/g, '');
    const bin = atob(b64);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      bytes[i] = bin.charCodeAt(i);
    }
    return new Blob([bytes], { type: mime });
  }

  // Percent escapes represent arbitrary bytes, alongside raw UTF-8 and literal SVG percents.
  const bytes = new TextEncoder().encode(payload);
  let written = 0;
  for (let i = 0; i < bytes.length; i++) {
    if (bytes[i] === 0x25 && i + 2 < bytes.length) {
      const hex = String.fromCharCode(bytes[i + 1], bytes[i + 2]);
      if (/^[0-9a-f]{2}$/i.test(hex)) {
        bytes[written++] = parseInt(hex, 16);
        i += 2;
        continue;
      }
    }
    bytes[written++] = bytes[i];
  }
  return new Blob([bytes.subarray(0, written)], { type: mime });
}

async function fetchInTabImage(tabId, imageUrl) {
  const results = await getExtApi().scripting.executeScript({
    target: { tabId },
    args: [imageUrl],
    func: async (url) => {
      try {
        const res = await fetch(url, { credentials: 'include' });
        if (res.status !== 200) return null;
        const blob = await res.blob();
        const dataUrl = await new Promise((resolve, reject) => {
          const reader = new FileReader();
          reader.onload = () => resolve(reader.result);
          reader.onerror = () => reject(new Error('read failed'));
          reader.readAsDataURL(blob);
        });
        return { dataUrl, type: blob.type || '' };
      } catch {
        return null;
      }
    }
  });
  const payload = results?.[0]?.result;
  if (!payload?.dataUrl) return null;
  return dataUrlToBlob(payload.dataUrl);
}

function usableImage(blob) {
  return blob?.size > 0 && (!blob.type || /^(image\/|application\/octet-stream(?:;|$))/i.test(blob.type));
}

export async function fetchImageBlob(imageUrl, tabId) {
  if (!imageUrl) return null;
  if (/^data:/i.test(imageUrl)) {
    try {
      const blob = dataUrlToBlob(imageUrl);
      return usableImage(blob) ? blob : null;
    } catch {
      return null;
    }
  }
  try {
    const res = await fetch(imageUrl);
    if (res.status === 200) {
      const blob = await res.blob();
      if (usableImage(blob)) return blob;
    }
  } catch {}

  if (tabId != null) {
    try {
      const blob = await fetchInTabImage(tabId, imageUrl);
      if (usableImage(blob)) return blob;
    } catch {}
  }
  return null;
}
