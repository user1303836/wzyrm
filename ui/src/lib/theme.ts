import { getEffectiveHubUrl, resolveApiUrl, sameOriginAuthHeaders, validateCustomTheme } from './api.ts';
import type { UserPrefs } from './types';

export type BuiltinThemeId = 'light' | 'paper' | 'mono' | 'dark' | 'charcoal';
export type ThemeMode = BuiltinThemeId | 'system' | `custom:${string}`;

export interface BuiltinThemeDef {
  id: BuiltinThemeId;
  name: string;
  description: string;
  appearance: 'light' | 'dark';
  themeColor: string;
  swatches: [string, string, string];
}

export interface CustomThemeMeta {
  id: string;
  name: string;
  author?: string;
  appearance: 'light' | 'dark';
  description?: string;
  swatches?: string[];
  css_url: string;
  revision?: string;
  size_bytes?: number;
  updated_at?: string;
}

export interface ThemeScope {
  hub: string;
  libraryId: string;
}

export interface ThemeCacheEntry {
  schema: 1;
  hub: string;
  libraryId: string;
  mode: ThemeMode;
  appearance: 'light' | 'dark';
  slug?: string;
  revision?: string;
  css?: string;
  updatedAt?: number;
}

export interface ThemeDiagnostic {
  severity: 'error' | 'warning';
  code: string;
  message: string;
  line?: number;
  column?: number;
  field?: string;
  suggestion?: string;
}

export interface ParsedThemeHeader {
  name?: string;
  author?: string;
  appearance: 'light' | 'dark';
  description?: string;
  swatches: string[];
  hasHeader: boolean;
}

export interface ThemeValidationResult {
  valid: boolean;
  slug?: string;
  revision?: string;
  size_bytes?: number;
  meta?: {
    name?: string;
    author?: string;
    appearance?: 'light' | 'dark';
    description?: string;
    swatches?: string[];
  };
  errors: ThemeDiagnostic[];
  warnings: ThemeDiagnostic[];
  source?: 'server' | 'client';
}

export type ThemeCssFetchResult =
  | { ok: true; status: 'ok'; css: string; revision?: string; etag?: string }
  | { ok: true; status: 'not_modified'; revision?: string; etag?: string }
  | { ok: false; status: 'aborted'; error: string }
  | { ok: false; status: 'not_found'; error: string }
  | { ok: false; status: 'forbidden'; error: string }
  | { ok: false; status: 'error'; error: string };

export const MAX_THEME_CSS_BYTES = 512 * 1024;
export const THEME_SLUG_REGEX = /^[a-z0-9][a-z0-9-]{0,47}$/;
const HEX_COLOR_RE = /^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$/;

export const BUILTIN_THEMES: BuiltinThemeDef[] = [
  {
    id: 'light',
    name: 'Light',
    description: 'Neutral daylight',
    appearance: 'light',
    themeColor: '#F4F4F6',
    swatches: ['#f6f6f8', '#ffffff', '#2b4bf2']
  },
  {
    id: 'paper',
    name: 'Paper',
    description: 'Warm archival stock',
    appearance: 'light',
    themeColor: '#ECE9DC',
    swatches: ['#f2f0e5', '#fffcf0', '#205ea6']
  },
  {
    id: 'mono',
    name: 'Mono',
    description: 'Achromatic studio',
    appearance: 'light',
    themeColor: '#ECECEC',
    swatches: ['#f3f3f3', '#ffffff', '#171717']
  },
  {
    id: 'dark',
    name: 'Dark',
    description: 'Neutral graphite',
    appearance: 'dark',
    themeColor: '#0F1013',
    swatches: ['#121317', '#16181d', '#8ea3ff']
  },
  {
    id: 'charcoal',
    name: 'Charcoal',
    description: 'Warm matte studio',
    appearance: 'dark',
    themeColor: '#100F0F',
    swatches: ['#141312', '#191816', '#da8a42']
  }
];

const THEME_COLOR_MAP: Record<BuiltinThemeId, string> = {
  light: '#F4F4F6',
  paper: '#ECE9DC',
  mono: '#ECECEC',
  dark: '#0F1013',
  charcoal: '#100F0F'
};

const THEME_ENTRY_PREFIX = 'wzyrm_theme_v1:';
const THEME_LKG_PREFIX = 'wzyrm_theme_lkg_v1:';
const LEGACY_STORAGE_KEY = 'wzyrm_theme';
const LEGACY_CUSTOM_APPEARANCE_KEY = 'wzyrm_custom_theme_appearance';
const LEGACY_CUSTOM_CSS_PREFIX = 'wzyrm_custom_theme_css:';
const LIBRARY_ID_KEY = 'wzyrm_library_id';
const HUB_URL_KEY = 'wzyrm_hub_url';
const CUSTOM_STYLE_ID = 'wzyrm-custom-theme';
const MAX_SCOPED_ENTRIES = 6;

let storageErrorHandler: ((msg: string) => void) | null = null;
let lastStorageErrorAt = 0;

export function setThemeStorageErrorHandler(fn: ((msg: string) => void) | null): void {
  storageErrorHandler = fn;
}

function reportThemeStorageError(err: unknown): string {
  const name = err && typeof err === 'object' && 'name' in err ? String((err as { name?: unknown }).name) : '';
  const msg =
    name === 'QuotaExceededError'
      ? 'Browser storage is full — theme applied for this session, but could not be cached locally.'
      : err instanceof Error && err.message
        ? err.message
        : 'Could not save theme cache locally.';
  if (storageErrorHandler) {
    const now = Date.now();
    if (now - lastStorageErrorAt > 10000) {
      lastStorageErrorAt = now;
      storageErrorHandler(msg);
    }
  }
  return msg;
}

export function isBuiltinTheme(v: string): v is BuiltinThemeId {
  return v === 'light' || v === 'paper' || v === 'mono' || v === 'dark' || v === 'charcoal';
}

export function isValidThemeSlug(slug: string): boolean {
  return THEME_SLUG_REGEX.test(slug);
}

export function isCustomThemeMode(v: string): v is `custom:${string}` {
  return v.startsWith('custom:') && isValidThemeSlug(v.slice(7));
}

export function isValidThemeMode(v: unknown): v is ThemeMode {
  if (typeof v !== 'string') return false;
  return v === 'system' || isBuiltinTheme(v) || isCustomThemeMode(v);
}

export function sanitizeThemeSlug(raw: string): string {
  let s = raw.trim().toLowerCase();
  if (s.endsWith('.css')) s = s.slice(0, -4);
  s = s.replace(/[_ ]+/g, '-');
  s = s.replace(/[^a-z0-9-]+/g, '-');
  s = s.replace(/-{2,}/g, '-');
  s = s.replace(/^-+|-+$/g, '');
  if (s.length > 48) s = s.slice(0, 48).replace(/-+$/g, '');
  return isValidThemeSlug(s) ? s : '';
}

export function proposeThemeSlug(filename?: string, headerName?: string): string {
  if (filename) {
    const fromFile = sanitizeThemeSlug(filename);
    if (fromFile) return fromFile;
  }
  if (headerName) {
    const fromName = sanitizeThemeSlug(headerName);
    if (fromName) return fromName;
  }
  return '';
}

function utf8ByteLength(text: string): number {
  return new TextEncoder().encode(text).length;
}

function sliceUtf8Bytes(text: string, maxBytes: number): string {
  const bytes = new TextEncoder().encode(text);
  if (bytes.length <= maxBytes) return text;
  return new TextDecoder().decode(bytes.slice(0, maxBytes));
}

function truncateRunes(s: string, max: number): string {
  const chars = Array.from(s);
  return chars.length <= max ? s : chars.slice(0, max).join('');
}

export function parseThemeHeader(css: string): ParsedThemeHeader {
  const meta: ParsedThemeHeader = {
    appearance: 'light',
    swatches: [],
    hasHeader: false
  };
  const head = sliceUtf8Bytes(css, 4096);
  let idx = 0;
  while (idx < head.length) {
    const start = head.indexOf('/*', idx);
    if (start < 0) return meta;
    const end = head.indexOf('*/', start + 2);
    if (end < 0) return meta;
    const block = head.slice(start + 2, end);
    idx = end + 2;
    if (!block.includes('@wzyrm-theme')) continue;
    meta.hasHeader = true;
    for (const rawLine of block.split('\n')) {
      let line = rawLine.trim();
      line = line.replace(/^\*+/, '').trim();
      if (!line || line.startsWith('@wzyrm-theme')) continue;
      const colon = line.indexOf(':');
      if (colon <= 0) continue;
      const key = line.slice(0, colon).trim().toLowerCase();
      const val = line.slice(colon + 1).trim();
      if (!val) continue;
      if (key === 'name') meta.name = truncateRunes(val, 80);
      else if (key === 'author') meta.author = truncateRunes(val, 80);
      else if (key === 'appearance') {
        const lower = val.toLowerCase();
        if (lower === 'dark' || lower === 'light') meta.appearance = lower;
      } else if (key === 'description') meta.description = truncateRunes(val, 200);
      else if (key === 'swatches') {
        const swatches: string[] = [];
        for (const part of val.split(',')) {
          const c = part.trim();
          if (HEX_COLOR_RE.test(c)) {
            swatches.push(c);
            if (swatches.length === 4) break;
          }
        }
        meta.swatches = swatches;
      }
    }
    return meta;
  }
  return meta;
}

function decodeCssIdentEscapes(raw: string): string {
  return raw.replace(/\\([0-9a-fA-F]{1,6})[\t\r\n\f ]?|\\([^\r\n\f])/g, (_, hex?: string, ch?: string) => {
    if (hex) {
      const code = parseInt(hex, 16);
      if (Number.isFinite(code) && code > 0 && code <= 0x10ffff) {
        try {
          return String.fromCodePoint(code);
        } catch {
          return '';
        }
      }
      return '';
    }
    return ch ?? '';
  });
}

function checkUnsafeUrlValue(rawValue: string): string | null {
  const unquoted = decodeCssIdentEscapes(rawValue.trim().replace(/^(['"])([\s\S]*)\1$/, '$2').trim());
  if (!unquoted || unquoted.startsWith('#')) return null;
  const lower = unquoted.toLowerCase();
  if (lower.startsWith('http://') || lower.startsWith('https://') || lower.startsWith('//')) {
    return 'External network URLs are not allowed in portable themes.';
  }
  if (lower.startsWith('javascript:') || lower.startsWith('file:') || lower.startsWith('vbscript:')) {
    return `Unsafe URL scheme "${lower.split(':')[0]}:" is not allowed.`;
  }
  if (lower.startsWith('data:')) {
    if (!lower.startsWith('data:image/')) {
      return 'Only data:image/ inline assets are allowed in portable themes.';
    }
    if (lower.startsWith('data:image/svg+xml')) {
      const decoded = (() => {
        try {
          return decodeURIComponent(unquoted);
        } catch {
          return unquoted;
        }
      })();
      if (/<script\b|\bon[a-z]+\s*=|javascript:/i.test(decoded)) {
        return 'Inline SVG data URLs must not contain scripts or event handlers.';
      }
    }
  }
  return null;
}

export function validateThemeCssLocal(css: string, requestedId?: string): ThemeValidationResult {
  const errors: ThemeDiagnostic[] = [];
  const warnings: ThemeDiagnostic[] = [];
  const sizeBytes = utf8ByteLength(css);

  if (sizeBytes > MAX_THEME_CSS_BYTES) {
    errors.push({
      severity: 'error',
      code: 'size.exceeded',
      message: `Theme CSS is ${sizeBytes} bytes, exceeding the 512 KB (${MAX_THEME_CSS_BYTES} byte) limit.`
    });
    return {
      valid: false,
      slug: requestedId ? sanitizeThemeSlug(requestedId) || undefined : undefined,
      size_bytes: sizeBytes,
      errors,
      warnings,
      source: 'client'
    };
  }
  if (!css.trim()) {
    errors.push({
      severity: 'error',
      code: 'css.empty',
      message: 'Theme CSS cannot be empty.'
    });
  }

  const header = parseThemeHeader(css);
  if (!header.hasHeader) {
    warnings.push({
      severity: 'warning',
      code: 'header.missing',
      message: 'Missing /* @wzyrm-theme ... */ metadata header.'
    });
  } else {
    const head = sliceUtf8Bytes(css, 4096);
    const seenKeys = new Set<string>();
    const knownKeys = new Set(['name', 'author', 'appearance', 'description', 'swatches']);
    const start = head.indexOf('/*');
    if (start >= 0) {
      let idx = 0;
      while (idx < head.length) {
        const s = head.indexOf('/*', idx);
        if (s < 0) break;
        const e = head.indexOf('*/', s + 2);
        if (e < 0) break;
        const block = head.slice(s + 2, e);
        idx = e + 2;
        if (!block.includes('@wzyrm-theme')) continue;
        for (const rawLine of block.split('\n')) {
          const line = rawLine.trim().replace(/^\*+/, '').trim();
          if (!line || line.startsWith('@wzyrm-theme')) continue;
          const colon = line.indexOf(':');
          if (colon <= 0) continue;
          const key = line.slice(0, colon).trim().toLowerCase();
          const val = line.slice(colon + 1).trim();
          if (!knownKeys.has(key)) {
            warnings.push({ severity: 'warning', code: 'header.unknown_key', field: key, message: `Unknown header key "${key}".` });
          } else if (seenKeys.has(key)) {
            warnings.push({ severity: 'warning', code: 'header.duplicate_key', field: key, message: `Duplicate header key "${key}".` });
          }
          seenKeys.add(key);
          if (key === 'appearance' && val && !['light', 'dark'].includes(val.toLowerCase())) {
            warnings.push({
              severity: 'warning',
              code: 'header.invalid_appearance',
              field: 'appearance',
              message: `Appearance must be "light" or "dark" (got "${val}").`
            });
          }
        }
        break;
      }
    }
  }

  let slug = '';
  if (requestedId && requestedId.trim()) {
    if (/[\\/]/.test(requestedId) || requestedId.includes('..')) {
      errors.push({ severity: 'error', code: 'slug.invalid', message: 'Theme slug contains disallowed path characters.' });
    } else {
      slug = isValidThemeSlug(requestedId) ? requestedId : sanitizeThemeSlug(requestedId);
    }
  } else if (header.name) {
    slug = sanitizeThemeSlug(header.name);
  }
  if (!slug && !errors.some((e) => e.code === 'slug.invalid')) {
    errors.push({
      severity: 'error',
      code: 'slug.missing',
      message: 'Could not determine a valid theme slug from filename or @wzyrm-theme name.'
    });
  }

  // Tokenize comments, strings, braces, parens, @import, and url(...) with CSS escape decoding.
  let line = 1;
  let col = 1;
  let braceDepth = 0;
  let parenDepth = 0;
  let stripped = '';

  for (let i = 0; i < css.length; ) {
    const ch = css[i];
    if (ch === '\n') {
      line++;
      col = 1;
      stripped += '\n';
      i++;
      continue;
    }
    if (ch === '/' && css[i + 1] === '*') {
      const startLine = line;
      const startCol = col;
      const close = css.indexOf('*/', i + 2);
      if (close < 0) {
        errors.push({ severity: 'error', code: 'css.unclosed_comment', line: startLine, column: startCol, message: 'Unclosed CSS comment.' });
        break;
      }
      const comment = css.slice(i, close + 2);
      for (const c of comment) {
        if (c === '\n') {
          line++;
          col = 1;
        } else {
          col++;
        }
      }
      stripped += ' ';
      i = close + 2;
      continue;
    }
    if (ch === '"' || ch === "'") {
      const quote = ch;
      const startLine = line;
      const startCol = col;
      let j = i + 1;
      let closed = false;
      while (j < css.length) {
        if (css[j] === '\\') {
          j += 2;
          continue;
        }
        if (css[j] === quote) {
          closed = true;
          j++;
          break;
        }
        if (css[j] === '\n') break;
        j++;
      }
      if (!closed) {
        errors.push({ severity: 'error', code: 'css.unclosed_string', line: startLine, column: startCol, message: 'Unclosed string literal.' });
        break;
      }
      const seg = css.slice(i, j);
      stripped += seg;
      col += seg.length;
      i = j;
      continue;
    }
    if (ch === '{') braceDepth++;
    else if (ch === '}') {
      braceDepth--;
      if (braceDepth < 0) {
        errors.push({ severity: 'error', code: 'css.unmatched_brace', line, column: col, message: 'Unexpected closing brace "}".' });
        braceDepth = 0;
      }
    } else if (ch === '(') parenDepth++;
    else if (ch === ')') {
      parenDepth--;
      if (parenDepth < 0) {
        errors.push({ severity: 'error', code: 'css.unmatched_paren', line, column: col, message: 'Unexpected closing parenthesis ")".' });
        parenDepth = 0;
      }
    }
    stripped += ch;
    col++;
    i++;
  }
  if (braceDepth > 0) {
    errors.push({ severity: 'error', code: 'css.unclosed_brace', message: `Missing ${braceDepth} closing brace(s) "}".` });
  }
  if (parenDepth > 0) {
    errors.push({ severity: 'error', code: 'css.unclosed_paren', message: `Missing ${parenDepth} closing parenthesis ")".` });
  }

  // Linear O(N) scan of stripped CSS for @import and url(...) including backslash-escaped identifiers.
  const isIdentChar = (c: string) =>
    (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c === '_' || c === '-';

  const readIdent = (src: string, start: number): { raw: string; end: number } => {
    let j = start;
    while (j < src.length) {
      const c = src[j];
      if (isIdentChar(c)) {
        j++;
      } else if (c === '\\' && j + 1 < src.length && src[j + 1] !== '\n') {
        j++;
        let hexCount = 0;
        while (j < src.length && hexCount < 6 && /[0-9a-fA-F]/.test(src[j])) {
          j++;
          hexCount++;
        }
        if (hexCount > 0) {
          if (j < src.length && (src[j] === ' ' || src[j] === '\t')) j++;
        } else {
          j++;
        }
      } else {
        break;
      }
    }
    return { raw: src.slice(start, j), end: j };
  };

  let scanLine = 1;
  for (let i = 0; i < stripped.length; i++) {
    const ch = stripped[i];
    if (ch === '\n') {
      scanLine++;
      continue;
    }
    if (ch === '"' || ch === "'") {
      const q = ch;
      i++;
      while (i < stripped.length && stripped[i] !== q) {
        if (stripped[i] === '\\') i++;
        if (stripped[i] === '\n') scanLine++;
        i++;
      }
      continue;
    }
    if (ch === '@') {
      const ident = readIdent(stripped, i + 1);
      if (ident.raw) {
        if (decodeCssIdentEscapes(ident.raw).toLowerCase() === 'import') {
          errors.push({
            severity: 'error',
            code: 'resource.external_import',
            line: scanLine,
            message: '@import rules are disallowed in portable themes.'
          });
        }
        i = ident.end - 1;
      }
      continue;
    }
    if (isIdentChar(ch) || ch === '\\') {
      const ident = readIdent(stripped, i);
      let k = ident.end;
      while (k < stripped.length && (stripped[k] === ' ' || stripped[k] === '\t')) k++;
      if (ident.raw && stripped[k] === '(' && decodeCssIdentEscapes(ident.raw).toLowerCase() === 'url') {
        const argStart = k + 1;
        let depth = 1;
        let j = argStart;
        let inQ: string | null = null;
        while (j < stripped.length && depth > 0) {
          const c = stripped[j];
          if (c === '\n') scanLine++;
          if (inQ) {
            if (c === '\\') j++;
            else if (c === inQ) inQ = null;
          } else if (c === '"' || c === "'") {
            inQ = c;
          } else if (c === '(') {
            depth++;
          } else if (c === ')') {
            depth--;
            if (depth === 0) break;
          }
          j++;
        }
        const arg = stripped.slice(argStart, j);
        const urlErr = checkUnsafeUrlValue(arg);
        if (urlErr) {
          errors.push({
            severity: 'error',
            code: 'resource.unsafe_url',
            line: scanLine,
            message: urlErr
          });
        }
        i = j;
        continue;
      }
      if (ident.end > i) i = ident.end - 1;
    }
  }

  // Warn if selectors hide critical interactive surfaces.
  const criticalHideRe =
    /(?:^|[},])\s*([^{}]*(?:\b(?:html|body)\b|data-wzyrm-part\s*=\s*["'](?:modal|rail|header|composer|quick-find)["'])[^{}]*)\{([^}]*)\}/gi;
  let match: RegExpExecArray | null;
  while ((match = criticalHideRe.exec(stripped)) !== null) {
    const body = match[2];
    if (/(?:display\s*:\s*none|visibility\s*:\s*hidden|opacity\s*:\s*0(?:\D|$)|pointer-events\s*:\s*none)/i.test(body)) {
      warnings.push({
        severity: 'warning',
        code: 'safety.hidden_control',
        message: `Rule targeting "${match[1].trim()}" may hide or disable critical application controls.`
      });
    }
  }

  return {
    valid: errors.length === 0,
    slug: slug || undefined,
    size_bytes: sizeBytes,
    meta: {
      name: header.name || slug || undefined,
      author: header.author,
      appearance: header.appearance,
      description: header.description,
      swatches: header.swatches
    },
    errors,
    warnings,
    source: 'client'
  };
}

export async function validateThemeWithFallback(payload: {
  id?: string;
  css: string;
  filename?: string;
  signal?: AbortSignal;
}): Promise<ThemeValidationResult> {
  const remote = await validateCustomTheme(payload);
  if (remote) return remote;
  return validateThemeCssLocal(payload.css, payload.id);
}

function stored(key: string): string | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage.getItem(key) : null;
  } catch {
    return null;
  }
}

function removeStored(key: string): void {
  try {
    if (typeof localStorage !== 'undefined') localStorage.removeItem(key);
  } catch {}
}

function normalizeScopeHub(hub?: string): string {
  const raw = (hub ?? getEffectiveHubUrl()).trim().replace(/\/+$/, '');
  return raw || 'http://127.0.0.1:7433';
}

export function currentThemeScope(override?: Partial<ThemeScope>): ThemeScope {
  return {
    hub: normalizeScopeHub(override?.hub),
    libraryId: (override?.libraryId ?? stored(LIBRARY_ID_KEY) ?? '').trim()
  };
}

export function themeCacheKey(scope: ThemeScope, prefix = THEME_ENTRY_PREFIX): string {
  return `${prefix}${scope.hub}|${scope.libraryId}`;
}

function parseCacheEntry(raw: string | null, expected?: ThemeScope): ThemeCacheEntry | null {
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Partial<ThemeCacheEntry>;
    if (!parsed || parsed.schema !== 1) return null;
    if (typeof parsed.hub !== 'string' || typeof parsed.libraryId !== 'string') return null;
    if (!isValidThemeMode(parsed.mode)) return null;
    const appearance = parsed.appearance === 'dark' ? 'dark' : 'light';
    if (expected) {
      if (parsed.hub !== expected.hub) return null;
      if (expected.libraryId && parsed.libraryId && parsed.libraryId !== expected.libraryId) return null;
    }
    if (isCustomThemeMode(parsed.mode)) {
      const slug = parsed.mode.slice(7);
      if (parsed.slug && parsed.slug !== slug) return null;
      return {
        schema: 1,
        hub: parsed.hub,
        libraryId: parsed.libraryId,
        mode: parsed.mode,
        appearance,
        slug,
        revision: typeof parsed.revision === 'string' && parsed.revision ? parsed.revision : undefined,
        css: typeof parsed.css === 'string' && parsed.css.length > 0 ? parsed.css : undefined,
        updatedAt: typeof parsed.updatedAt === 'number' ? parsed.updatedAt : undefined
      };
    }
    return {
      schema: 1,
      hub: parsed.hub,
      libraryId: parsed.libraryId,
      mode: parsed.mode,
      appearance,
      updatedAt: typeof parsed.updatedAt === 'number' ? parsed.updatedAt : undefined
    };
  } catch {
    return null;
  }
}

function clearLegacyThemeKeys(): void {
  if (typeof localStorage === 'undefined') return;
  try {
    const toRemove: string[] = [LEGACY_STORAGE_KEY, LEGACY_CUSTOM_APPEARANCE_KEY];
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (k && k.startsWith(LEGACY_CUSTOM_CSS_PREFIX)) toRemove.push(k);
    }
    for (const k of toRemove) localStorage.removeItem(k);
  } catch {}
}

function listScopedThemeKeys(prefix: string): { key: string; updatedAt: number }[] {
  if (typeof localStorage === 'undefined') return [];
  const rows: { key: string; updatedAt: number }[] = [];
  try {
    for (let i = 0; i < localStorage.length; i++) {
      const k = localStorage.key(i);
      if (!k || !k.startsWith(prefix)) continue;
      const entry = parseCacheEntry(localStorage.getItem(k));
      rows.push({ key: k, updatedAt: entry?.updatedAt ?? 0 });
    }
  } catch {}
  rows.sort((a, b) => a.updatedAt - b.updatedAt);
  return rows;
}

function pruneScopedEntries(prefix: string, keepKey: string): void {
  const rows = listScopedThemeKeys(prefix);
  const excess = rows.length - MAX_SCOPED_ENTRIES;
  if (excess <= 0) return;
  let removed = 0;
  for (const row of rows) {
    if (row.key === keepKey) continue;
    removeStored(row.key);
    removed++;
    if (removed >= excess) break;
  }
}

function writeAtomicCacheEntry(
  entry: ThemeCacheEntry,
  prefix = THEME_ENTRY_PREFIX
): { ok: boolean; error?: string } {
  if (typeof localStorage === 'undefined') return { ok: true };
  const key = themeCacheKey({ hub: entry.hub, libraryId: entry.libraryId }, prefix);
  const serialized = JSON.stringify({ ...entry, updatedAt: entry.updatedAt ?? Date.now() });
  const activeKeyForScope = themeCacheKey({ hub: entry.hub, libraryId: entry.libraryId }, THEME_ENTRY_PREFIX);

  const attemptWrite = () => {
    if (stored(key) !== serialized) {
      localStorage.setItem(key, serialized);
    }
  };

  try {
    attemptWrite();
    pruneScopedEntries(prefix, key);
    return { ok: true };
  } catch (firstErr) {
    // Reclaim space by dropping legacy split keys and oldest non-current scoped caches, then retry once.
    clearLegacyThemeKeys();
    for (const p of [THEME_LKG_PREFIX, THEME_ENTRY_PREFIX]) {
      for (const row of listScopedThemeKeys(p)) {
        if (row.key === key || row.key === activeKeyForScope) continue;
        removeStored(row.key);
      }
    }
    try {
      attemptWrite();
      return { ok: true };
    } catch {
      if (prefix === THEME_ENTRY_PREFIX) {
        const sameScopeLkg = themeCacheKey({ hub: entry.hub, libraryId: entry.libraryId }, THEME_LKG_PREFIX);
        removeStored(sameScopeLkg);
        try {
          attemptWrite();
          return { ok: true };
        } catch (finalErr) {
          return { ok: false, error: reportThemeStorageError(finalErr) };
        }
      }
      return { ok: false, error: reportThemeStorageError(firstErr) };
    }
  }
}

function migrateLegacyThemeEntry(scope: ThemeScope): ThemeCacheEntry | null {
  const rawMode = stored(LEGACY_STORAGE_KEY);
  if (!rawMode || !isValidThemeMode(rawMode)) return null;
  let entry: ThemeCacheEntry;
  if (isCustomThemeMode(rawMode)) {
    const slug = rawMode.slice(7);
    const appearance = stored(LEGACY_CUSTOM_APPEARANCE_KEY) === 'dark' ? 'dark' : 'light';
    const css = stored(LEGACY_CUSTOM_CSS_PREFIX + slug) || undefined;
    entry = {
      schema: 1,
      hub: scope.hub,
      libraryId: scope.libraryId,
      mode: rawMode,
      appearance,
      slug,
      css,
      updatedAt: Date.now()
    };
  } else {
    const appearance = rawMode === 'dark' || rawMode === 'charcoal' ? 'dark' : 'light';
    entry = {
      schema: 1,
      hub: scope.hub,
      libraryId: scope.libraryId,
      mode: rawMode,
      appearance,
      updatedAt: Date.now()
    };
  }
  const written = writeAtomicCacheEntry(entry, THEME_ENTRY_PREFIX);
  if (written.ok) clearLegacyThemeKeys();
  return entry;
}

export function loadThemeCacheEntry(scope?: Partial<ThemeScope>): ThemeCacheEntry | null {
  const s = currentThemeScope(scope);
  const exact = parseCacheEntry(stored(themeCacheKey(s, THEME_ENTRY_PREFIX)), s);
  if (exact) return exact;
  if (s.libraryId) {
    const hubFallback = parseCacheEntry(stored(themeCacheKey({ hub: s.hub, libraryId: '' }, THEME_ENTRY_PREFIX)), s);
    if (hubFallback) return hubFallback;
  }
  return migrateLegacyThemeEntry(s);
}

export function loadLastKnownGoodTheme(scope?: Partial<ThemeScope>): ThemeCacheEntry | null {
  const s = currentThemeScope(scope);
  const exact = parseCacheEntry(stored(themeCacheKey(s, THEME_LKG_PREFIX)), s);
  const candidate =
    exact ??
    (s.libraryId
      ? parseCacheEntry(stored(themeCacheKey({ hub: s.hub, libraryId: '' }, THEME_LKG_PREFIX)), s)
      : null);
  if (!candidate) return null;
  if (isCustomThemeMode(candidate.mode) && !candidate.css) return null;
  return candidate;
}

export function saveLastKnownGoodTheme(entry: ThemeCacheEntry): boolean {
  if (isCustomThemeMode(entry.mode) && !entry.css) return false;
  const res = writeAtomicCacheEntry(entry, THEME_LKG_PREFIX);
  if (res.ok) return true;
  if (isCustomThemeMode(entry.mode)) {
    const fallback: ThemeCacheEntry = {
      schema: 1,
      hub: entry.hub,
      libraryId: entry.libraryId,
      mode: entry.appearance === 'dark' ? 'dark' : 'light',
      appearance: entry.appearance,
      updatedAt: Date.now()
    };
    return writeAtomicCacheEntry(fallback, THEME_LKG_PREFIX).ok;
  }
  return false;
}

export function isSafeThemeUrl(search?: string): boolean {
  const raw =
    search !== undefined
      ? search
      : typeof window !== 'undefined' && window.location
        ? window.location.search
        : '';
  if (!raw) return false;
  try {
    return new URLSearchParams(raw).get('safe-theme') === '1';
  } catch {
    return /(?:^|[?&])safe-theme=1(?:&|$)/.test(raw);
  }
}

let safeThemeMode = isSafeThemeUrl();

export function isSafeThemeActive(): boolean {
  return safeThemeMode;
}

export function loadSavedTheme(scope?: Partial<ThemeScope>): ThemeMode {
  if (safeThemeMode) return 'light';
  const entry = loadThemeCacheEntry(scope);
  return entry?.mode ?? 'light';
}

export function resolveBuiltinTheme(
  mode: ThemeMode,
  customAppearance: 'light' | 'dark' = 'light'
): BuiltinThemeId {
  if (isBuiltinTheme(mode)) return mode;
  if (isCustomThemeMode(mode)) return customAppearance === 'dark' ? 'dark' : 'light';
  if (typeof window !== 'undefined' && window.matchMedia) {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  return 'light';
}

function setCustomStyleContent(css: string | null) {
  if (typeof document === 'undefined') return;
  let el = document.getElementById(CUSTOM_STYLE_ID) as HTMLStyleElement | null;
  if (!css) {
    el?.remove();
    return;
  }
  if (!el) {
    el = document.createElement('style');
    el.id = CUSTOM_STYLE_ID;
    document.head.appendChild(el);
  } else if (el.parentNode === document.head && document.head.lastElementChild !== el) {
    // Keep custom overrides ordered after Vite's stylesheet link regardless of warm boot vs live switch.
    document.head.appendChild(el);
  }
  if (el.textContent !== css) el.textContent = css;
}

function dispatchThemeChanged(mode: ThemeMode, resolved: BuiltinThemeId) {
  if (typeof window === 'undefined' || typeof CustomEvent === 'undefined') return;
  window.dispatchEvent(new CustomEvent('wzyrm-theme-changed', { detail: { mode, resolved } }));
}

export type ThemeOptions = {
  customAppearance?: 'light' | 'dark';
  customCss?: string;
  revision?: string;
  scope?: Partial<ThemeScope>;
  recordLastKnownGood?: boolean;
};

function luminance(rgb: Uint8ClampedArray) {
  const [r, g, b] = Array.from(rgb, (v) => {
    const c = v / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

// Resolve CSS mixes and translucent tints in sRGB once per custom palette.
function customChrome(root: HTMLElement) {
  if (typeof getComputedStyle !== 'function' || typeof document.createElement !== 'function') return;
  const style = getComputedStyle(root);
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 1;
  const ctx = canvas.getContext?.('2d', { willReadFrequently: true });
  if (!ctx) return;
  const paint = (token: string) => {
    ctx.fillStyle = 'transparent';
    ctx.fillStyle = style.getPropertyValue(token).trim();
    ctx.fillRect(0, 0, 1, 1);
    return ctx.getImageData(0, 0, 1, 1).data;
  };
  const [r, g, b, a] = paint('--bg-frame');
  const frame = a === 255 ? '#' + [r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('') : undefined;
  const lowContrast = [
    ['--bg-canvas', '--accent-soft-hover'],
    ['--bg-frame', '--accent-soft-hover'],
    ['--bg-selected', '--accent-soft']
  ].some(([base, tint]) => {
    ctx.clearRect(0, 0, 1, 1);
    paint(base);
    const bg = luminance(paint(tint));
    const fg = luminance(paint('--accent-hover'));
    return (Math.max(bg, fg) + 0.05) / (Math.min(bg, fg) + 0.05) < 4.5;
  });
  return { frame, lowContrast };
}

let painted:
  | {
      hub: string;
      libraryId: string;
      mode: ThemeMode;
      resolved: BuiltinThemeId;
      css: string | null;
      safe: boolean;
      revision?: string;
    }
  | undefined;

export function resetThemeRuntimeForTests(opts?: { safeMode?: boolean }): void {
  painted = undefined;
  safeThemeMode = opts?.safeMode ?? isSafeThemeUrl();
  storageErrorHandler = null;
  lastStorageErrorAt = 0;
}

function paintSafeLight(): BuiltinThemeId {
  if (painted?.safe && painted.mode === 'light' && painted.resolved === 'light' && painted.css === null) {
    return 'light';
  }
  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    root.dataset.theme = 'light';
    root.dataset.safeTheme = '1';
    delete root.dataset.customTheme;
    root.classList.remove('dark');
    root.style.colorScheme = 'light';
    setCustomStyleContent(null);
    root.toggleAttribute('data-low-contrast-hover', false);
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', THEME_COLOR_MAP.light);
  }
  const scope = currentThemeScope();
  painted = { hub: scope.hub, libraryId: scope.libraryId, mode: 'light', resolved: 'light', css: null, safe: true };
  dispatchThemeChanged('light', 'light');
  return 'light';
}

export function enterSafeThemeMode(): BuiltinThemeId {
  safeThemeMode = true;
  return paintSafeLight();
}

export function exitSafeThemeMode(clearUrl = true): void {
  safeThemeMode = false;
  painted = undefined;
  if (typeof document !== 'undefined') {
    delete document.documentElement.dataset.safeTheme;
  }
  if (clearUrl && typeof window !== 'undefined' && window.history?.replaceState && window.location) {
    try {
      const next = new URL(window.location.href);
      if (next.searchParams.has('safe-theme')) {
        next.searchParams.delete('safe-theme');
        window.history.replaceState(window.history.state, '', next.pathname + next.search + next.hash);
      }
    } catch {}
  }
}

export function paintTheme(mode: ThemeMode, opts?: ThemeOptions): BuiltinThemeId {
  if (safeThemeMode) return paintSafeLight();

  const scope = currentThemeScope(opts?.scope);
  const effectiveMode: ThemeMode = isValidThemeMode(mode) ? mode : 'light';
  const custom = isCustomThemeMode(effectiveMode);
  const slug = custom ? effectiveMode.slice(7) : '';
  const cached = custom ? loadThemeCacheEntry(scope) : null;
  const cachedMatches = Boolean(custom && cached?.slug === slug);

  // Never inherit a different custom theme's appearance when painting an uncached slug.
  const appearance: 'light' | 'dark' = custom
    ? opts?.customAppearance ?? (cachedMatches ? cached!.appearance : 'light')
    : 'light';
  const resolved = resolveBuiltinTheme(effectiveMode, appearance);
  const css = custom ? (opts?.customCss !== undefined ? opts.customCss : cachedMatches ? cached?.css ?? null : null) : null;

  if (
    painted &&
    !painted.safe &&
    painted.hub === scope.hub &&
    painted.libraryId === scope.libraryId &&
    painted.mode === effectiveMode &&
    painted.resolved === resolved &&
    painted.css === css
  ) {
    return resolved;
  }

  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    delete root.dataset.safeTheme;
    const isDark = resolved === 'dark' || resolved === 'charcoal';
    root.dataset.theme = resolved;
    root.classList.toggle('dark', isDark);
    root.style.colorScheme = isDark ? 'dark' : 'light';
    if (custom) root.dataset.customTheme = slug;
    else delete root.dataset.customTheme;
    setCustomStyleContent(css);

    const chrome = css ? customChrome(root) : undefined;
    root.toggleAttribute('data-low-contrast-hover', !!chrome?.lowContrast);
    document
      .querySelector('meta[name="theme-color"]')
      ?.setAttribute('content', chrome?.frame ?? THEME_COLOR_MAP[resolved]);
  }
  painted = {
    hub: scope.hub,
    libraryId: scope.libraryId,
    mode: effectiveMode,
    resolved,
    css,
    safe: false,
    revision: opts?.revision ?? (cachedMatches ? cached?.revision : undefined)
  };
  dispatchThemeChanged(effectiveMode, resolved);
  return resolved;
}

export function applyTheme(mode: ThemeMode, opts?: ThemeOptions): BuiltinThemeId {
  if (safeThemeMode) return paintSafeLight();

  const scope = currentThemeScope(opts?.scope);
  const effectiveMode: ThemeMode = isValidThemeMode(mode) ? mode : 'light';
  const prevEntry = loadThemeCacheEntry(scope);
  const custom = isCustomThemeMode(effectiveMode);
  const slug = custom ? effectiveMode.slice(7) : '';
  const prevMatchesSlug = Boolean(custom && prevEntry?.slug === slug);

  const css = custom
    ? opts?.customCss !== undefined
      ? opts.customCss
      : prevMatchesSlug
        ? prevEntry?.css
        : undefined
    : undefined;
  const appearance: 'light' | 'dark' = custom
    ? opts?.customAppearance ?? (prevMatchesSlug ? prevEntry!.appearance : 'light')
    : effectiveMode === 'dark' || effectiveMode === 'charcoal'
      ? 'dark'
      : 'light';
  const revision = custom ? opts?.revision ?? (prevMatchesSlug ? prevEntry?.revision : undefined) : undefined;

  const resolved = paintTheme(effectiveMode, {
    customAppearance: appearance,
    customCss: css,
    revision,
    scope
  });

  // Never persist an uncached custom theme entry without CSS over a working cached entry.
  if (custom && !css) {
    return resolved;
  }

  const nextEntry: ThemeCacheEntry = custom
    ? {
        schema: 1,
        hub: scope.hub,
        libraryId: scope.libraryId,
        mode: effectiveMode,
        appearance: resolved === 'dark' ? 'dark' : 'light',
        slug,
        revision,
        css,
        updatedAt: Date.now()
      }
    : {
        schema: 1,
        hub: scope.hub,
        libraryId: scope.libraryId,
        mode: effectiveMode,
        appearance: resolved === 'dark' || resolved === 'charcoal' ? 'dark' : 'light',
        updatedAt: Date.now()
      };

  const changed =
    prevEntry &&
    (prevEntry.mode !== nextEntry.mode ||
      prevEntry.appearance !== nextEntry.appearance ||
      (prevEntry.slug && prevEntry.css !== nextEntry.css));

  if (opts?.recordLastKnownGood !== false && prevEntry && changed) {
    if (!isCustomThemeMode(prevEntry.mode) || Boolean(prevEntry.css)) {
      saveLastKnownGoodTheme(prevEntry);
    }
  }

  writeAtomicCacheEntry(nextEntry, THEME_ENTRY_PREFIX);
  return resolved;
}

export function clearCachedCustomThemeCss(slug: string, scope?: Partial<ThemeScope>): void {
  const s = currentThemeScope(scope);
  removeStored(LEGACY_CUSTOM_CSS_PREFIX + slug);
  for (const key of [
    themeCacheKey(s, THEME_ENTRY_PREFIX),
    ...(s.libraryId ? [themeCacheKey({ hub: s.hub, libraryId: '' }, THEME_ENTRY_PREFIX)] : [])
  ]) {
    const entry = parseCacheEntry(stored(key));
    if (entry?.slug === slug) {
      removeStored(key);
    }
  }
}

export function watchSavedTheme(
  update: (mode: ThemeMode, resolved: BuiltinThemeId) => void,
  getScope?: () => Partial<ThemeScope>
) {
  function refresh() {
    if (safeThemeMode) return;
    const scope = getScope?.();
    const mode = loadSavedTheme(scope);
    update(mode, paintTheme(mode, { scope }));
  }
  function onStorage({ key }: StorageEvent) {
    if (safeThemeMode) return;
    if (
      !key ||
      key.startsWith(THEME_ENTRY_PREFIX) ||
      key === HUB_URL_KEY ||
      key === LIBRARY_ID_KEY ||
      key === LEGACY_STORAGE_KEY ||
      key === LEGACY_CUSTOM_APPEARANCE_KEY ||
      key.startsWith(LEGACY_CUSTOM_CSS_PREFIX)
    ) {
      refresh();
    }
  }
  window.addEventListener('storage', onStorage);
  window.addEventListener('focus', refresh);
  document.addEventListener('visibilitychange', refresh);
  return () => {
    window.removeEventListener('storage', onStorage);
    window.removeEventListener('focus', refresh);
    document.removeEventListener('visibilitychange', refresh);
  };
}

function parseEtag(raw: string | null): string | undefined {
  if (!raw) return undefined;
  const cleaned = raw.trim().replace(/^W\//i, '').replace(/^"|"$/g, '').trim();
  return cleaned || undefined;
}

function formatIfNoneMatch(revision: string): string {
  const cleaned = revision.trim().replace(/^"|"$/g, '');
  return `"${cleaned}"`;
}

export async function fetchCustomThemeCss(
  slug: string,
  opts?: {
    meta?: CustomThemeMeta | null;
    cacheBust?: boolean;
    ifNoneMatch?: string;
    signal?: AbortSignal;
    fetchImpl?: typeof fetch;
  }
): Promise<ThemeCssFetchResult> {
  if (!isValidThemeSlug(slug)) {
    return { ok: false, status: 'not_found', error: `Invalid theme identifier "${slug}".` };
  }
  const doFetch = opts?.fetchImpl ?? fetch;
  const meta = opts?.meta ?? null;
  const cssPath = meta?.css_url || `/api/v1/themes/${encodeURIComponent(slug)}.css`;
  const useConditional = Boolean(opts?.ifNoneMatch && meta?.revision);
  const url = resolveApiUrl(opts?.cacheBust && !useConditional ? `${cssPath}?t=${Date.now()}` : cssPath);

  const runFetch = async (includeConditional: boolean) => {
    const headers: Record<string, string> = { ...sameOriginAuthHeaders(url) };
    if (includeConditional && opts?.ifNoneMatch) {
      headers['If-None-Match'] = formatIfNoneMatch(opts.ifNoneMatch);
    }
    return doFetch(url, {
      cache: 'no-store',
      headers,
      signal: opts?.signal
    });
  };

  let resp: Response;
  try {
    resp = await runFetch(useConditional);
  } catch (err) {
    if (opts?.signal?.aborted || (err instanceof Error && err.name === 'AbortError')) {
      return { ok: false, status: 'aborted', error: 'Theme CSS request was cancelled.' };
    }
    // Older hubs or proxies may reject If-None-Match in CORS preflight; retry cleanly once without it.
    if (useConditional) {
      try {
        resp = await runFetch(false);
      } catch (retryErr) {
        if (opts?.signal?.aborted || (retryErr instanceof Error && retryErr.name === 'AbortError')) {
          return { ok: false, status: 'aborted', error: 'Theme CSS request was cancelled.' };
        }
        return { ok: false, status: 'error', error: 'Could not reach hub to load theme CSS.' };
      }
    } else {
      return { ok: false, status: 'error', error: 'Could not reach hub to load theme CSS.' };
    }
  }

  const etag = resp.headers?.get?.('ETag') ?? resp.headers?.get?.('etag') ?? null;
  const revision = parseEtag(etag) ?? meta?.revision;

  if (resp.status === 304) {
    return { ok: true, status: 'not_modified', revision, etag: etag ?? undefined };
  }
  if (resp.status === 404) {
    return { ok: false, status: 'not_found', error: `Theme "${slug}" was not found on the hub.` };
  }
  if (resp.status === 401 || resp.status === 403) {
    return { ok: false, status: 'forbidden', error: 'Permission denied while loading theme CSS.' };
  }
  if (!resp.ok) {
    return { ok: false, status: 'error', error: `Failed to load theme CSS (HTTP ${resp.status}).` };
  }

  const ct = (resp.headers?.get?.('Content-Type') ?? resp.headers?.get?.('content-type') ?? '').toLowerCase();
  if (ct && (ct.includes('text/html') || ct.includes('application/json'))) {
    return { ok: false, status: 'error', error: 'Hub returned an unexpected response instead of CSS.' };
  }

  let css: string;
  try {
    css = await resp.text();
  } catch (err) {
    if (opts?.signal?.aborted || (err instanceof Error && err.name === 'AbortError')) {
      return { ok: false, status: 'aborted', error: 'Theme CSS request was cancelled.' };
    }
    return { ok: false, status: 'error', error: 'Failed to read theme CSS response.' };
  }

  if (utf8ByteLength(css) > MAX_THEME_CSS_BYTES) {
    return { ok: false, status: 'error', error: 'Theme CSS exceeds the 512 KB limit.' };
  }
  return { ok: true, status: 'ok', css, revision, etag: etag ?? undefined };
}

export async function loadCustomThemeCss(
  slug: string,
  meta?: CustomThemeMeta | null,
  cacheBust = false,
  signal?: AbortSignal
): Promise<string | undefined> {
  const res = await fetchCustomThemeCss(slug, { meta, cacheBust, signal });
  return res.ok && res.status === 'ok' ? res.css : undefined;
}

export function watchSystemTheme(
  getMode: () => ThemeMode,
  onChange?: (resolved: BuiltinThemeId) => void
): () => void {
  if (typeof window === 'undefined' || !window.matchMedia) return () => {};
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const listener = () => {
    if (safeThemeMode) return;
    if (getMode() === 'system') {
      const resolved = paintTheme('system');
      onChange?.(resolved);
    }
  };
  mq.addEventListener('change', listener);
  return () => mq.removeEventListener('change', listener);
}

export interface ThemeSyncIdentity {
  hub: string;
  libraryId: string;
  connectionRevision: number;
}

export interface ThemeSyncState {
  themeMode: ThemeMode;
  resolvedTheme: BuiltinThemeId;
  customThemes: CustomThemeMeta[];
  safeMode: boolean;
  deviceThemeOverride: boolean;
  pendingThemeWrite: ThemeMode | null;
  lastKnownGood: ThemeCacheEntry | null;
}

export interface ThemeSyncControllerDeps {
  getIdentity: () => ThemeSyncIdentity;
  fetchCss?: typeof fetchCustomThemeCss;
  listThemes?: (signal?: AbortSignal) => Promise<CustomThemeMeta[]>;
  persistThemePref: (mode: ThemeMode) => Promise<void>;
  onStateChange: (state: ThemeSyncState) => void;
  onError?: (message: string) => void;
}

function dedupeThemes(list: CustomThemeMeta[]): CustomThemeMeta[] {
  const seen = new Set<string>();
  const out: CustomThemeMeta[] = [];
  for (const t of list) {
    if (t && typeof t.id === 'string' && !seen.has(t.id)) {
      seen.add(t.id);
      out.push(t);
    }
  }
  return out;
}

function sameIdentity(a: ThemeSyncIdentity, b: ThemeSyncIdentity): boolean {
  return a.hub === b.hub && a.libraryId === b.libraryId && a.connectionRevision === b.connectionRevision;
}

export function createThemeSyncController(deps: ThemeSyncControllerDeps) {
  const doFetchCss = deps.fetchCss ?? fetchCustomThemeCss;
  let requestGen = 0;
  let activeController: AbortController | null = null;
  let customThemes: CustomThemeMeta[] = [];
  let deviceThemeOverride = false;
  let pendingThemeWrite: ThemeMode | null = null;

  const initialId = deps.getIdentity();
  const initialScope: ThemeScope = { hub: normalizeScopeHub(initialId.hub), libraryId: initialId.libraryId };
  let themeMode: ThemeMode = safeThemeMode ? 'light' : loadSavedTheme(initialScope);
  let resolvedTheme: BuiltinThemeId = safeThemeMode
    ? enterSafeThemeMode()
    : paintTheme(themeMode, { scope: initialScope });

  function currentScope(): ThemeScope {
    const id = deps.getIdentity();
    return { hub: normalizeScopeHub(id.hub), libraryId: id.libraryId };
  }

  function snapshot(): ThemeSyncState {
    return {
      themeMode,
      resolvedTheme,
      customThemes,
      safeMode: isSafeThemeActive(),
      deviceThemeOverride,
      pendingThemeWrite,
      lastKnownGood: loadLastKnownGoodTheme(currentScope())
    };
  }

  function emit() {
    deps.onStateChange(snapshot());
  }

  function cancelInFlight(): number {
    activeController?.abort();
    activeController = null;
    return ++requestGen;
  }

  function isCurrent(gen: number, captured: ThemeSyncIdentity, signal?: AbortSignal): boolean {
    return !signal?.aborted && gen === requestGen && sameIdentity(captured, deps.getIdentity());
  }

  async function persistPrefSafe(mode: ThemeMode, captured: ThemeSyncIdentity): Promise<{ ok: boolean; error?: string }> {
    try {
      await deps.persistThemePref(mode);
      if (sameIdentity(captured, deps.getIdentity()) && pendingThemeWrite === mode) {
        pendingThemeWrite = null;
      }
      return { ok: true };
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Could not save theme preference to hub.';
      return { ok: false, error: msg };
    }
  }

  function alreadyPaintedExact(
    mode: ThemeMode,
    meta: CustomThemeMeta | null,
    scope: ThemeScope
  ): boolean {
    if (
      !isCustomThemeMode(mode) ||
      !painted ||
      painted.safe ||
      painted.hub !== scope.hub ||
      painted.libraryId !== scope.libraryId ||
      painted.mode !== mode ||
      !painted.css
    ) {
      return false;
    }
    const slug = mode.slice(7);
    const cached = loadThemeCacheEntry(scope);
    if (!cached || cached.slug !== slug || !cached.css) return false;
    if (meta?.appearance && cached.appearance !== meta.appearance) return false;
    if (meta?.revision) {
      return cached.revision === meta.revision && painted.revision === meta.revision;
    }
    return true;
  }

  async function syncCustomMode(
    mode: `custom:${string}`,
    opts: {
      meta: CustomThemeMeta | null;
      forceFetch: boolean;
      persist: boolean;
      cssOverride?: string;
      surfaceErrors: boolean;
    }
  ): Promise<{ ok: boolean; error?: string }> {
    if (isSafeThemeActive()) return { ok: false, error: 'Safe mode is active.' };
    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    const slug = mode.slice(7);
    const meta = opts.meta ?? customThemes.find((t) => t.id === slug) ?? null;
    const cached = loadThemeCacheEntry(scope);
    const cachedMatches = Boolean(cached?.slug === slug && cached.css);

    if (opts.cssOverride !== undefined) {
      cancelInFlight();
      themeMode = mode;
      resolvedTheme = applyTheme(mode, {
        customAppearance: meta?.appearance ?? 'light',
        customCss: opts.cssOverride,
        revision: meta?.revision,
        scope
      });
      emit();
      if (opts.persist) {
        const res = await persistPrefSafe(mode, captured);
        if (!res.ok && opts.surfaceErrors) deps.onError?.(res.error!);
        return res;
      }
      return { ok: true };
    }

    if (!opts.forceFetch && alreadyPaintedExact(mode, meta, scope)) {
      if (themeMode !== mode) {
        themeMode = mode;
        emit();
      }
      if (opts.persist) {
        const res = await persistPrefSafe(mode, captured);
        if (!res.ok && opts.surfaceErrors) deps.onError?.(res.error!);
        return res;
      }
      return { ok: true };
    }

    if (!opts.forceFetch && cachedMatches && (!meta?.revision || cached!.revision === meta.revision)) {
      cancelInFlight();
      themeMode = mode;
      resolvedTheme = applyTheme(mode, {
        customAppearance: meta?.appearance ?? cached!.appearance,
        customCss: cached!.css,
        revision: meta?.revision ?? cached!.revision,
        scope
      });
      emit();
      if (opts.persist) {
        const res = await persistPrefSafe(mode, captured);
        if (!res.ok && opts.surfaceErrors) deps.onError?.(res.error!);
        return res;
      }
      return { ok: true };
    }

    const gen = cancelInFlight();
    const controller = new AbortController();
    activeController = controller;

    // If we already have matching cached CSS for this exact slug, paint it immediately for instant feedback;
    // if uncached, keep the previous working theme painted until the fetch succeeds (prevents broken half-state).
    if (cachedMatches && !opts.forceFetch) {
      themeMode = mode;
      resolvedTheme = paintTheme(mode, {
        customAppearance: meta?.appearance ?? cached!.appearance,
        customCss: cached!.css,
        revision: cached!.revision,
        scope
      });
      emit();
    }

    const result = await doFetchCss(slug, {
      meta,
      cacheBust: opts.forceFetch && !meta?.revision,
      ifNoneMatch: cachedMatches ? cached?.revision : undefined,
      signal: controller.signal
    });

    if (!isCurrent(gen, captured, controller.signal) || isSafeThemeActive()) {
      return { ok: false };
    }
    activeController = null;

    if (!result.ok) {
      if (opts.surfaceErrors && result.status !== 'aborted') {
        deps.onError?.(result.error);
      }
      return { ok: false, error: result.error };
    }

    const nextCss = result.status === 'not_modified' ? cached?.css : result.css;
    if (!nextCss) {
      const msg = `Theme "${slug}" returned empty CSS.`;
      if (opts.surfaceErrors) deps.onError?.(msg);
      return { ok: false, error: msg };
    }

    const nextRevision =
      result.revision ?? meta?.revision ?? (result.status === 'not_modified' ? cached?.revision : undefined);
    const nextAppearance = meta?.appearance ?? (cachedMatches ? cached!.appearance : 'light');

    themeMode = mode;
    resolvedTheme = applyTheme(mode, {
      customAppearance: nextAppearance,
      customCss: nextCss,
      revision: nextRevision,
      scope
    });
    emit();

    if (opts.persist) {
      const res = await persistPrefSafe(mode, captured);
      if (!res.ok && opts.surfaceErrors) deps.onError?.(res.error!);
      return res;
    }
    return { ok: true };
  }

  async function selectTheme(
    mode: ThemeMode,
    opts?: { persist?: boolean; forceFetch?: boolean; metaOverride?: CustomThemeMeta; cssOverride?: string }
  ): Promise<{ ok: boolean; error?: string }> {
    if (!isValidThemeMode(mode)) return { ok: false, error: 'Invalid theme selection.' };
    if (isSafeThemeActive()) exitSafeThemeMode(true);
    deviceThemeOverride = false;
    pendingThemeWrite = null;

    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };

    if (isCustomThemeMode(mode)) {
      return syncCustomMode(mode, {
        meta: opts?.metaOverride ?? null,
        forceFetch: Boolean(opts?.forceFetch),
        persist: opts?.persist !== false,
        cssOverride: opts?.cssOverride,
        surfaceErrors: true
      });
    }

    cancelInFlight();
    themeMode = mode;
    resolvedTheme = applyTheme(mode, { scope });
    emit();
    if (opts?.persist !== false) {
      const res = await persistPrefSafe(mode, captured);
      if (!res.ok) deps.onError?.(res.error!);
      return res;
    }
    return { ok: true };
  }

  function onConnectionChanged(): void {
    cancelInFlight();
    customThemes = [];
    if (isSafeThemeActive()) {
      resolvedTheme = enterSafeThemeMode();
      emit();
      return;
    }
    const scope = currentScope();
    const cached = loadThemeCacheEntry(scope);
    themeMode = cached?.mode ?? 'light';
    resolvedTheme = paintTheme(themeMode, { scope });
    emit();
  }

  function reconcileBootstrap(input: {
    customThemes?: CustomThemeMeta[];
    customThemesError?: boolean;
    prefs?: UserPrefs | null;
    isOfflineCache?: boolean;
  }): void {
    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    const catalogAuthoritative = !input.customThemesError && Array.isArray(input.customThemes);

    if (catalogAuthoritative) {
      customThemes = dedupeThemes(input.customThemes!);
    }

    if (isSafeThemeActive()) {
      emit();
      return;
    }

    if (pendingThemeWrite !== null && !input.isOfflineCache) {
      const toFlush = pendingThemeWrite;
      emit();
      void persistPrefSafe(toFlush, captured).then((res) => {
        if (res.ok) emit();
      });
      return;
    }

    if (deviceThemeOverride) {
      emit();
      return;
    }

    const prefsHasTheme = Boolean(input.prefs && Object.prototype.hasOwnProperty.call(input.prefs, 'theme'));
    const rawPrefTheme: unknown = prefsHasTheme ? (input.prefs as Record<string, unknown>).theme : undefined;

    let desiredMode: ThemeMode = themeMode;
    if (prefsHasTheme) {
      if (rawPrefTheme === null || rawPrefTheme === '') {
        desiredMode = 'light';
      } else if (isValidThemeMode(rawPrefTheme)) {
        desiredMode = rawPrefTheme;
      }
    }

    if (isCustomThemeMode(desiredMode)) {
      const slug = desiredMode.slice(7);
      if (catalogAuthoritative) {
        const meta = customThemes.find((t) => t.id === slug) ?? null;
        if (!meta) {
          if (input.isOfflineCache) {
            emit();
            return;
          }
          cancelInFlight();
          clearCachedCustomThemeCss(slug, scope);
          themeMode = 'light';
          resolvedTheme = applyTheme('light', { scope, recordLastKnownGood: false });
          emit();
          // Only write Light back to hub when the hub's own preference explicitly pointed at the missing theme.
          if (prefsHasTheme && rawPrefTheme === desiredMode) {
            void persistPrefSafe('light', captured);
          }
          return;
        }
        emit();
        if (!input.isOfflineCache) {
          void syncCustomMode(desiredMode, {
            meta,
            forceFetch: false,
            persist: false,
            surfaceErrors: false
          });
        } else {
          const cached = loadThemeCacheEntry(scope);
          if (cached?.slug === slug && cached.css) {
            themeMode = desiredMode;
            resolvedTheme = paintTheme(desiredMode, {
              customAppearance: meta.appearance,
              customCss: cached.css,
              revision: cached.revision,
              scope
            });
            emit();
          }
        }
        return;
      }

      // Incomplete or errored catalog: never clear cache and never overwrite hub prefs with Light.
      emit();
      if (!input.isOfflineCache) {
        void syncCustomMode(desiredMode, {
          meta: customThemes.find((t) => t.id === slug) ?? null,
          forceFetch: false,
          persist: false,
          surfaceErrors: false
        });
      }
      return;
    }

    cancelInFlight();
    themeMode = desiredMode;
    resolvedTheme = applyTheme(desiredMode, { scope });
    emit();
  }

  function applyPrefsUpdate(prefs?: UserPrefs | null): void {
    if (isSafeThemeActive() || deviceThemeOverride || pendingThemeWrite !== null) return;
    if (!prefs || typeof prefs !== 'object' || !Object.prototype.hasOwnProperty.call(prefs, 'theme')) return;

    const raw: unknown = (prefs as Record<string, unknown>).theme;
    let nextMode: ThemeMode;
    if (raw === null || raw === '') {
      nextMode = 'light';
    } else if (isValidThemeMode(raw)) {
      nextMode = raw;
    } else {
      return;
    }

    const scope = currentScope();
    if (isCustomThemeMode(nextMode)) {
      const slug = nextMode.slice(7);
      const meta = customThemes.find((t) => t.id === slug) ?? null;
      if (nextMode === themeMode && alreadyPaintedExact(nextMode, meta, scope)) {
        return;
      }
      void syncCustomMode(nextMode, {
        meta,
        forceFetch: false,
        persist: false,
        surfaceErrors: false
      });
      return;
    }

    cancelInFlight();
    themeMode = nextMode;
    resolvedTheme = applyTheme(nextMode, { scope });
    emit();
  }

  async function applyCatalogUpdate(nextList: CustomThemeMeta[], opts?: { cacheBust?: boolean }): Promise<void> {
    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    customThemes = dedupeThemes(nextList);

    if (isSafeThemeActive() || deviceThemeOverride) {
      emit();
      return;
    }

    if (isCustomThemeMode(themeMode)) {
      const slug = themeMode.slice(7);
      const meta = customThemes.find((t) => t.id === slug) ?? null;
      if (!meta) {
        cancelInFlight();
        clearCachedCustomThemeCss(slug, scope);
        themeMode = 'light';
        resolvedTheme = applyTheme('light', { scope, recordLastKnownGood: false });
        emit();
        await persistPrefSafe('light', captured);
        return;
      }
      emit();
      if (meta.revision && alreadyPaintedExact(themeMode, meta, scope)) {
        return;
      }
      await syncCustomMode(themeMode, {
        meta,
        forceFetch: !meta.revision || Boolean(opts?.cacheBust),
        persist: false,
        surfaceErrors: false
      });
      return;
    }
    emit();
  }

  async function refreshCatalog(opts?: { cacheBust?: boolean }): Promise<{ ok: boolean; error?: string }> {
    if (!deps.listThemes) return { ok: false, error: 'Theme listing unavailable.' };
    const captured = deps.getIdentity();
    const controller = new AbortController();
    try {
      const list = await deps.listThemes(controller.signal);
      if (!sameIdentity(captured, deps.getIdentity())) return { ok: false };
      await applyCatalogUpdate(list, { cacheBust: opts?.cacheBust ?? false });
      return { ok: true };
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Could not refresh custom themes.';
      return { ok: false, error: msg };
    }
  }

  async function reloadActiveCustomTheme(): Promise<{ ok: boolean; error?: string }> {
    if (isSafeThemeActive()) return { ok: false, error: 'Exit safe mode before reloading a custom theme.' };
    if (!isCustomThemeMode(themeMode)) return { ok: false, error: 'No custom theme is currently active.' };

    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    const activeMode = themeMode;
    const slug = activeMode.slice(7);
    const gen = cancelInFlight();
    const controller = new AbortController();
    activeController = controller;

    let meta = customThemes.find((t) => t.id === slug) ?? null;
    if (deps.listThemes) {
      try {
        const list = await deps.listThemes(controller.signal);
        if (!isCurrent(gen, captured, controller.signal) || isSafeThemeActive()) return { ok: false };
        customThemes = dedupeThemes(list);
        meta = customThemes.find((t) => t.id === slug) ?? null;
        if (!meta) {
          activeController = null;
          clearCachedCustomThemeCss(slug, scope);
          themeMode = 'light';
          resolvedTheme = applyTheme('light', { scope, recordLastKnownGood: false });
          emit();
          await persistPrefSafe('light', captured);
          const msg = `Theme "${slug}" was removed from the hub. Switched to Light.`;
          deps.onError?.(msg);
          return { ok: false, error: msg };
        }
        emit();
      } catch (err) {
        if (!isCurrent(gen, captured, controller.signal)) return { ok: false };
        activeController = null;
        const msg = err instanceof Error ? err.message : 'Could not refresh theme metadata from hub.';
        deps.onError?.(msg);
        return { ok: false, error: msg };
      }
    }

    const cached = loadThemeCacheEntry(scope);
    const cachedMatches = Boolean(cached?.slug === slug && cached.css);
    const result = await doFetchCss(slug, {
      meta,
      cacheBust: !meta?.revision,
      ifNoneMatch: cachedMatches && meta?.revision ? cached?.revision : undefined,
      signal: controller.signal
    });

    if (!isCurrent(gen, captured, controller.signal) || isSafeThemeActive()) return { ok: false };
    activeController = null;

    if (!result.ok) {
      if (result.status !== 'aborted') deps.onError?.(result.error);
      return { ok: false, error: result.error };
    }

    const nextCss = result.status === 'not_modified' ? cached?.css : result.css;
    if (!nextCss) {
      const msg = `Theme "${slug}" returned empty CSS.`;
      deps.onError?.(msg);
      return { ok: false, error: msg };
    }

    const nextRevision =
      result.revision ?? meta?.revision ?? (result.status === 'not_modified' ? cached?.revision : undefined);
    const nextAppearance = meta?.appearance ?? (cachedMatches ? cached!.appearance : 'light');

    themeMode = activeMode;
    resolvedTheme = applyTheme(activeMode, {
      customAppearance: nextAppearance,
      customCss: nextCss,
      revision: nextRevision,
      scope
    });
    emit();
    return { ok: true };
  }

  function enterSafeMode(): void {
    cancelInFlight();
    resolvedTheme = enterSafeThemeMode();
    themeMode = 'light';
    emit();
  }

  async function restorePreviousTheme(): Promise<{
    ok: boolean;
    restoredMode?: ThemeMode;
    queuedOffline?: boolean;
    error?: string;
  }> {
    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    const lkg = loadLastKnownGoodTheme(scope);
    const targetMode: ThemeMode = lkg?.mode ?? 'light';

    cancelInFlight();
    exitSafeThemeMode(true);
    deviceThemeOverride = false;

    themeMode = targetMode;
    if (lkg && isCustomThemeMode(lkg.mode) && lkg.css) {
      resolvedTheme = applyTheme(lkg.mode, {
        customAppearance: lkg.appearance,
        customCss: lkg.css,
        revision: lkg.revision,
        scope,
        recordLastKnownGood: false
      });
    } else {
      resolvedTheme = applyTheme(targetMode, { scope, recordLastKnownGood: false });
    }
    emit();

    const persisted = await persistPrefSafe(targetMode, captured);
    if (!persisted.ok) {
      pendingThemeWrite = targetMode;
      emit();
      return { ok: true, restoredMode: targetMode, queuedOffline: true, error: persisted.error };
    }
    pendingThemeWrite = null;
    emit();
    return { ok: true, restoredMode: targetMode };
  }

  function useLightOnThisDevice(): void {
    const scope = currentScope();
    cancelInFlight();
    exitSafeThemeMode(true);
    deviceThemeOverride = true;
    pendingThemeWrite = null;
    themeMode = 'light';
    resolvedTheme = applyTheme('light', { scope, recordLastKnownGood: false });
    emit();
  }

  async function resetThemeOnAllDevices(): Promise<{ ok: boolean; queuedOffline?: boolean; error?: string }> {
    const captured = deps.getIdentity();
    const scope: ThemeScope = { hub: normalizeScopeHub(captured.hub), libraryId: captured.libraryId };
    cancelInFlight();
    exitSafeThemeMode(true);
    deviceThemeOverride = false;
    themeMode = 'light';
    resolvedTheme = applyTheme('light', { scope, recordLastKnownGood: false });
    emit();

    const persisted = await persistPrefSafe('light', captured);
    if (!persisted.ok) {
      pendingThemeWrite = 'light';
      emit();
      return { ok: true, queuedOffline: true, error: persisted.error };
    }
    pendingThemeWrite = null;
    emit();
    return { ok: true };
  }

  function syncFromStorage(mode: ThemeMode, resolved: BuiltinThemeId): void {
    if (isSafeThemeActive() || deviceThemeOverride) return;
    themeMode = mode;
    resolvedTheme = resolved;
    emit();
  }

  function destroy(): void {
    cancelInFlight();
  }

  return {
    getState: snapshot,
    selectTheme,
    onConnectionChanged,
    reconcileBootstrap,
    applyPrefsUpdate,
    applyCatalogUpdate,
    refreshCatalog,
    reloadActiveCustomTheme,
    enterSafeMode,
    restorePreviousTheme,
    useLightOnThisDevice,
    resetThemeOnAllDevices,
    syncFromStorage,
    destroy
  };
}

export const CUSTOM_THEME_STARTER_TEMPLATE = `/* @wzyrm-theme
 * name: Studio Glass
 * author: @you
 * appearance: light
 * description: Soft frosted chrome with subtle hover transitions
 * swatches: #eef2f6, #ffffff, #1d4ed8, #18181b
 */

:root {
  --bg-frame: #eef2f6;
  --bg-sidebar: #f4f7fb;
  --bg-canvas: #ffffff;
  --bg-subtle: #f1f4f8;
  --bg-hover: #e7ecf2;
  --bg-selected: #dde5ef;
  --ink-muted: #60606a;
  --accent: #1d4ed8;
  --accent-fg: #ffffff;
  --accent-hover: color-mix(in srgb, var(--accent) 85%, var(--ink-primary));
  --accent-soft: rgba(29, 78, 216, 0.1);
  --accent-soft-hover: color-mix(in srgb, var(--accent) 15%, transparent);
  --accent-border: rgba(29, 78, 216, 0.34);
  --wave-idle: #cfd7e3;
  --wzyrm-wave-rest: #cfd7e3;
  --wave-played: #1d4ed8;
}

/* Stable layout hooks: rail, lenses, header, feed, card, composer, status-strip,
   pinned-drawer, thread-drawer, quick-find, quick-capture, float-board, reader,
   modal, contact-sheet, files-list, shelf, staged-attachments */

@supports (backdrop-filter: blur(8px)) or (-webkit-backdrop-filter: blur(8px)) {
  @media (width < 48rem) and (forced-colors: none) and (prefers-reduced-transparency: no-preference) {
    [data-wzyrm-part="rail"] {
      --bg-sidebar: rgba(244, 247, 251, 0.88);
      -webkit-backdrop-filter: blur(8px);
      backdrop-filter: blur(8px);
    }
  }
}

@media (hover: hover) and (prefers-reduced-motion: no-preference) {
  [data-wzyrm-part="card"]:hover {
    transition: background-color 90ms ease-out;
  }
}
`;
