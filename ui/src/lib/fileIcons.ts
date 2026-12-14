import { getExtIconUrl, resolveApiUrl, sameOriginAuthHeaders, uploadExtIcon } from './api';
import { getFileTypeIcon, isTauri } from './native';

const EXT_RE = /^[a-z0-9]{1,16}$/;

const resolvedCache = new Map<string, string | null>();
const inflight = new Map<string, Promise<string | null>>();
const uploadedExts = new Set<string>();

export function extractNormalizedExt(filenameOrExt: string): string {
  const raw = (filenameOrExt || '').trim();
  if (!raw) return '';
  let candidate = raw;
  if (raw.includes('.') || raw.includes('/') || raw.includes('\\')) {
    const base = raw.split(/[\\/]/).pop() || '';
    const dotIdx = base.lastIndexOf('.');
    if (dotIdx <= 0 || dotIdx === base.length - 1) return '';
    candidate = base.slice(dotIdx + 1);
  }
  const clean = candidate.replace(/^\.+/, '').toLowerCase();
  return EXT_RE.test(clean) ? clean : '';
}

function decodeBase64Png(dataUrl: string): Uint8Array | null {
  const prefix = 'data:image/png;base64,';
  if (!dataUrl.startsWith(prefix)) return null;
  try {
    const bin = atob(dataUrl.slice(prefix.length));
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      bytes[i] = bin.charCodeAt(i);
    }
    // Verify PNG signature before uploading to shared Hub cache.
    if (
      bytes.length < 8 ||
      bytes[0] !== 0x89 ||
      bytes[1] !== 0x50 ||
      bytes[2] !== 0x4e ||
      bytes[3] !== 0x47
    ) {
      return null;
    }
    return bytes;
  } catch {
    return null;
  }
}

export function getCachedFileTypeIcon(filenameOrExt: string, localPath?: string | null): string | null | undefined {
  const ext = extractNormalizedExt(filenameOrExt);
  if (!ext) return null;
  if (localPath && resolvedCache.has(`path:${localPath}`)) {
    return resolvedCache.get(`path:${localPath}`);
  }
  if (resolvedCache.has(`ext:${ext}`)) {
    return resolvedCache.get(`ext:${ext}`);
  }
  return undefined;
}

export async function resolveFileTypeIcon(
  filenameOrExt: string,
  localPath?: string | null
): Promise<string | null> {
  const ext = extractNormalizedExt(filenameOrExt);
  if (!ext) return null;

  const cacheKey = localPath && isTauri() ? `path:${localPath}` : `ext:${ext}`;
  if (resolvedCache.has(cacheKey)) {
    return resolvedCache.get(cacheKey) ?? null;
  }
  if (!localPath && resolvedCache.has(`ext:${ext}`)) {
    return resolvedCache.get(`ext:${ext}`) ?? null;
  }
  const existing = inflight.get(cacheKey);
  if (existing) return existing;

  const task = (async (): Promise<string | null> => {
    if (isTauri()) {
      const dataUrl = await getFileTypeIcon({ extension: ext, localPath: localPath ?? null });
      if (dataUrl) {
        resolvedCache.set(cacheKey, dataUrl);
        if (!resolvedCache.has(`ext:${ext}`)) {
          resolvedCache.set(`ext:${ext}`, dataUrl);
        }
        if (!uploadedExts.has(ext)) {
          uploadedExts.add(ext);
          const pngBytes = decodeBase64Png(dataUrl);
          if (pngBytes && pngBytes.length <= 65536) {
            uploadExtIcon(ext, pngBytes).catch(() => {});
          }
        }
        return dataUrl;
      }
    }

    try {
      const url = resolveApiUrl(`/api/v1/ext-icons/${encodeURIComponent(ext)}`);
      const resp = await fetch(url, {
        method: 'GET',
        headers: sameOriginAuthHeaders(url)
      });
      if (resp.ok) {
        const assetUrl = getExtIconUrl(ext);
        resolvedCache.set(`ext:${ext}`, assetUrl);
        resolvedCache.set(cacheKey, assetUrl);
        return assetUrl;
      }
    } catch {}

    resolvedCache.set(cacheKey, null);
    resolvedCache.set(`ext:${ext}`, null);
    return null;
  })();

  inflight.set(cacheKey, task);
  try {
    return await task;
  } finally {
    inflight.delete(cacheKey);
  }
}
