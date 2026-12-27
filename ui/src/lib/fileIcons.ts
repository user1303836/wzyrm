import type { IconName } from '../components/Icon.svelte';
import { writable } from 'svelte/store';
import { getEffectiveHubUrl, resolveApiUrl, sameOriginAuthHeaders, uploadExtIcon } from './api';
import { getFileTypeIcon, isTauri } from './native';

const EXT_RE = /^[a-z0-9]{1,16}$/;
export const cachedFileIconsOnly = Symbol('cachedFileIconsOnly');

const resolvedCache = new Map<string, string | null>();
const inflight = new Map<string, Promise<string | null>>();
const uploadedExts = new Set<string>();
let generation = 0;
export const fileTypeIconVersion = writable(generation);

export function clearFileTypeIconCache() {
  resolvedCache.clear();
  inflight.clear();
  uploadedExts.clear();
  fileTypeIconVersion.set(++generation);
}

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

const fileSymbols: Record<string, IconName> = {
  mid: 'midi', midi: 'midi', psd: 'layers', epub: 'book-open', pdf: 'file-text',
  ttf: 'font', otf: 'font', woff: 'font', woff2: 'font',
  aiff: 'waveform', aif: 'waveform', flac: 'waveform', wav: 'waveform', wave: 'waveform',
  mp3: 'waveform', ogg: 'waveform', m4a: 'waveform', opus: 'waveform',
  avif: 'image', svg: 'image', png: 'image', jpg: 'image', jpeg: 'image', webp: 'image', gif: 'image',
  mov: 'video', webm: 'video', mp4: 'video'
};

export function fileTypeSymbol(filenameOrExt: string): IconName | null {
  const ext = extractNormalizedExt(filenameOrExt);
  return Object.hasOwn(fileSymbols, ext) ? fileSymbols[ext] : null;
}

const pngPrefix = 'data:image/png;base64,';
const pngHeader = [137, 80, 78, 71, 13, 10, 26, 10];

function validPng(bytes: Uint8Array) {
  return bytes.length <= 65536 && pngHeader.every((byte, i) => bytes[i] === byte);
}

function decodeBase64Png(dataUrl: string): Uint8Array | null {
  if (!dataUrl.startsWith(pngPrefix)) return null;
  try {
    const bytes = Uint8Array.from(atob(dataUrl.slice(pngPrefix.length)), c => c.charCodeAt(0));
    return validPng(bytes) ? bytes : null;
  } catch {
    return null;
  }
}

function cacheKey(ext: string, localPath?: string | null) {
  return localPath && isTauri() ? `path:${ext}:${localPath}` : `ext:${ext}`;
}

export function getCachedFileTypeIcon(filenameOrExt: string, localPath?: string | null): string | null | undefined {
  const ext = extractNormalizedExt(filenameOrExt);
  return ext ? resolvedCache.get(cacheKey(ext, localPath)) : null;
}

export function resolveFileTypeIcon(filenameOrExt: string, localPath?: string | null): Promise<string | null> {
  const ext = extractNormalizedExt(filenameOrExt);
  if (!ext) return Promise.resolve(null);
  const key = cacheKey(ext, localPath);
  const extKey = `ext:${ext}`;
  if (resolvedCache.has(key)) return Promise.resolve(resolvedCache.get(key) ?? null);
  const existing = inflight.get(key);
  if (existing) return existing;

  const version = generation;
  const hub = getEffectiveHubUrl();
  const current = () => generation === version && hub === getEffectiveHubUrl();
  const request: Promise<string | null> = (async () => {
    if (isTauri()) {
      const url = await getFileTypeIcon({ extension: ext, localPath: localPath ?? null });
      if (!current()) return null;
      const png = url && decodeBase64Png(url);
      if (png) {
        resolvedCache.set(extKey, url);
        if (!uploadedExts.has(ext)) {
          uploadedExts.add(ext);
          void uploadExtIcon(ext, png).then(ok => {
            if (!ok && current()) uploadedExts.delete(ext);
          });
        }
        return url;
      }
      if (resolvedCache.has(extKey)) return resolvedCache.get(extKey) ?? null;
    }

    const url = resolveApiUrl(`/api/v1/ext-icons/${encodeURIComponent(ext)}`);
    const response = await fetch(url, { headers: sameOriginAuthHeaders(url), cache: 'no-store' });
    if (!current()) return null;
    if (!response.ok) {
      if (response.status !== 404) throw new Error('Icon unavailable');
      return null;
    }
    const bytes = new Uint8Array(await response.arrayBuffer());
    if (!validPng(bytes)) return null;
    let binary = '';
    for (const byte of bytes) binary += String.fromCharCode(byte);
    return pngPrefix + btoa(binary);
  })().then(
    (result) => {
      if (!current()) return null;
      const icon = resolvedCache.get(extKey) ?? result;
      resolvedCache.set(key, icon);
      resolvedCache.set(extKey, icon);
      return icon;
    },
    () => null
  ).finally(() => {
    if (inflight.get(key) === request) inflight.delete(key);
  });

  inflight.set(key, request);
  return request;
}
