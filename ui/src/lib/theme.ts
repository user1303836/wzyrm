import { resolveApiUrl, sameOriginAuthHeaders } from './api';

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
  size_bytes?: number;
  updated_at?: string;
}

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

const STORAGE_KEY = 'wzyrm_theme';
const CUSTOM_APPEARANCE_KEY = 'wzyrm_custom_theme_appearance';
const CUSTOM_CSS_PREFIX = 'wzyrm_custom_theme_css:';
const CUSTOM_STYLE_ID = 'wzyrm-custom-theme';

export function isBuiltinTheme(v: string): v is BuiltinThemeId {
  return v === 'light' || v === 'paper' || v === 'mono' || v === 'dark' || v === 'charcoal';
}

export function isCustomThemeMode(v: string): v is `custom:${string}` {
  return v.startsWith('custom:') && v.length > 7;
}

export function isValidThemeMode(v: unknown): v is ThemeMode {
  if (typeof v !== 'string') return false;
  return v === 'system' || isBuiltinTheme(v) || isCustomThemeMode(v);
}

export function loadSavedTheme(): ThemeMode {
  const raw = stored(STORAGE_KEY);
  return isValidThemeMode(raw) ? raw : 'light';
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
  }
  if (el.textContent !== css) el.textContent = css;
}

function dispatchThemeChanged(mode: ThemeMode, resolved: BuiltinThemeId) {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new CustomEvent('wzyrm-theme-changed', { detail: { mode, resolved } }));
}

type ThemeOptions = { customAppearance?: 'light' | 'dark'; customCss?: string };

function stored(key: string) {
  try { return localStorage.getItem(key); } catch { return null; }
}

function luminance(rgb: Uint8ClampedArray) {
  const [r, g, b] = Array.from(rgb, (v) => {
    const c = v / 255;
    return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4;
  });
  return .2126 * r + .7152 * g + .0722 * b;
}

// Resolve CSS mixes and translucent tints in sRGB once per custom palette.
function customChrome(root: HTMLElement) {
  const style = getComputedStyle(root);
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = 1;
  const ctx = canvas.getContext('2d', { willReadFrequently: true });
  if (!ctx) return;
  const paint = (token: string) => {
    ctx.fillStyle = 'transparent';
    ctx.fillStyle = style.getPropertyValue(token).trim();
    ctx.fillRect(0, 0, 1, 1);
    return ctx.getImageData(0, 0, 1, 1).data;
  };
  const [r, g, b, a] = paint('--bg-frame');
  const frame = a === 255 ? '#' + [r, g, b].map(v => v.toString(16).padStart(2, '0')).join('') : undefined;
  const lowContrast = [
    ['--bg-canvas', '--accent-soft-hover'],
    ['--bg-frame', '--accent-soft-hover'],
    ['--bg-selected', '--accent-soft']
  ].some(([base, tint]) => {
    ctx.clearRect(0, 0, 1, 1);
    paint(base);
    const bg = luminance(paint(tint));
    const fg = luminance(paint('--accent-hover'));
    return (Math.max(bg, fg) + .05) / (Math.min(bg, fg) + .05) < 4.5;
  });
  return { frame, lowContrast };
}

let painted: { mode: ThemeMode; resolved: BuiltinThemeId; css: string | null } | undefined;

export function paintTheme(mode: ThemeMode, opts?: ThemeOptions): BuiltinThemeId {
  const custom = isCustomThemeMode(mode);
  const appearance = opts?.customAppearance ?? (custom && stored(CUSTOM_APPEARANCE_KEY) === 'dark' ? 'dark' : 'light');
  const resolved = resolveBuiltinTheme(mode, appearance);
  const slug = custom ? mode.slice(7) : '';
  const css = custom ? opts?.customCss ?? stored(CUSTOM_CSS_PREFIX + slug) : null;
  if (painted?.mode === mode && painted.resolved === resolved && painted.css === css) return resolved;

  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    const isDark = resolved === 'dark' || resolved === 'charcoal';
    root.dataset.theme = resolved;
    root.classList.toggle('dark', isDark);
    root.style.colorScheme = isDark ? 'dark' : 'light';
    if (custom) root.dataset.customTheme = slug;
    else delete root.dataset.customTheme;
    setCustomStyleContent(css);

    const chrome = css ? customChrome(root) : undefined;
    root.toggleAttribute('data-low-contrast-hover', !!chrome?.lowContrast);
    document.querySelector('meta[name="theme-color"]')?.setAttribute('content', chrome?.frame ?? THEME_COLOR_MAP[resolved]);
    painted = { mode, resolved, css };
  }

  dispatchThemeChanged(mode, resolved);
  return resolved;
}

export function applyTheme(mode: ThemeMode, opts?: ThemeOptions): BuiltinThemeId {
  const resolved = paintTheme(mode, opts);
  function save(key: string, value: string) {
    if (stored(key) !== value) localStorage.setItem(key, value);
  }
  try {
    save(STORAGE_KEY, mode);
    if (isCustomThemeMode(mode)) {
      save(CUSTOM_APPEARANCE_KEY, resolved);
      if (opts?.customCss !== undefined) save(CUSTOM_CSS_PREFIX + mode.slice(7), opts.customCss);
    }
  } catch {}
  return resolved;
}

export function watchSavedTheme(update: (mode: ThemeMode, resolved: BuiltinThemeId) => void) {
  function refresh() {
    const mode = loadSavedTheme();
    update(mode, paintTheme(mode));
  }
  function onStorage({ key }: StorageEvent) {
    if (!key || key === STORAGE_KEY || key === CUSTOM_APPEARANCE_KEY) refresh();
    else if (key.startsWith(CUSTOM_CSS_PREFIX) && loadSavedTheme() === 'custom:' + key.slice(CUSTOM_CSS_PREFIX.length)) refresh();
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

export async function loadCustomThemeCss(
  slug: string,
  meta?: CustomThemeMeta | null,
  cacheBust = false
): Promise<string | undefined> {
  const cssPath = meta?.css_url || `/api/v1/themes/${encodeURIComponent(slug)}.css`;
  const url = resolveApiUrl(cacheBust ? `${cssPath}?t=${Date.now()}` : cssPath);

  try {
    const resp = await fetch(url, {
      cache: 'no-store',
      headers: sameOriginAuthHeaders(url)
    });
    if (resp.ok) return await resp.text();
  } catch {}
}

export function clearCachedCustomThemeCss(slug: string): void {
  try {
    localStorage.removeItem(`${CUSTOM_CSS_PREFIX}${slug}`);
  } catch {}
}

export function watchSystemTheme(
  getMode: () => ThemeMode,
  onChange?: (resolved: BuiltinThemeId) => void
): () => void {
  if (typeof window === 'undefined' || !window.matchMedia) return () => {};
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const listener = () => {
    if (getMode() === 'system') {
      const resolved = paintTheme('system');
      onChange?.(resolved);
    }
  };
  mq.addEventListener('change', listener);
  return () => mq.removeEventListener('change', listener);
}

export const CUSTOM_THEME_STARTER_TEMPLATE = `/* @wzyrm-theme
 * name: Studio Glass
 * author: @you
 * appearance: light
 * description: Soft frosted chrome with subtle hover transitions
 * swatches: #eef2f6, #ffffff, #1d4ed8
 */

:root {
  --bg-frame: #eef2f6;
  --bg-sidebar: #f4f7fb;
  --bg-canvas: #ffffff;
  --bg-subtle: #f1f4f8;
  --bg-hover: #e7ecf2;
  --bg-selected: #dde5ef;
  --accent: #1d4ed8;
  --accent-fg: #ffffff;
  --accent-hover: color-mix(in srgb, var(--accent) 85%, var(--ink-primary));
  --accent-soft: rgba(29, 78, 216, 0.1);
  --accent-soft-hover: color-mix(in srgb, var(--accent) 15%, transparent);
  --accent-border: rgba(29, 78, 216, 0.34);
  --wave-idle: #cfd7e3;
  --wave-hover: #7aa2f7;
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
