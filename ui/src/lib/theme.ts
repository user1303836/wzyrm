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
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (isValidThemeMode(raw)) return raw;
  } catch {}
  return 'light';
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
  el.textContent = css;
}

function dispatchThemeChanged(mode: ThemeMode, resolved: BuiltinThemeId) {
  if (typeof window === 'undefined') return;
  window.dispatchEvent(new CustomEvent('wzyrm-theme-changed', { detail: { mode, resolved } }));
}

export function applyTheme(
  mode: ThemeMode,
  opts?: { customAppearance?: 'light' | 'dark'; customCss?: string }
): BuiltinThemeId {
  let appearance = opts?.customAppearance;
  if (!appearance && isCustomThemeMode(mode)) {
    try {
      const saved = localStorage.getItem(CUSTOM_APPEARANCE_KEY);
      if (saved === 'dark' || saved === 'light') appearance = saved;
    } catch {}
  }

  const resolved = resolveBuiltinTheme(mode, appearance ?? 'light');
  const isDark = resolved === 'dark' || resolved === 'charcoal';

  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    root.dataset.theme = resolved;
    root.classList.toggle('dark', isDark);
    root.style.colorScheme = isDark ? 'dark' : 'light';

    if (isCustomThemeMode(mode)) {
      const slug = mode.slice(7);
      root.dataset.customTheme = slug;
      if (opts?.customCss !== undefined) {
        setCustomStyleContent(opts.customCss);
      } else {
        try {
          const cached = localStorage.getItem(`${CUSTOM_CSS_PREFIX}${slug}`);
          if (cached) setCustomStyleContent(cached);
        } catch {}
      }
    } else {
      delete root.dataset.customTheme;
      setCustomStyleContent(null);
    }

    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', THEME_COLOR_MAP[resolved]);
    }
  }

  try {
    localStorage.setItem(STORAGE_KEY, mode);
    if (isCustomThemeMode(mode)) {
      localStorage.setItem(CUSTOM_APPEARANCE_KEY, appearance ?? 'light');
      if (opts?.customCss !== undefined) {
        localStorage.setItem(`${CUSTOM_CSS_PREFIX}${mode.slice(7)}`, opts.customCss);
      }
    }
  } catch {}

  dispatchThemeChanged(mode, resolved);
  return resolved;
}

export async function loadAndApplyCustomTheme(
  slug: string,
  meta?: CustomThemeMeta | null,
  cacheBust = false
): Promise<BuiltinThemeId> {
  const appearance: 'light' | 'dark' = meta?.appearance === 'dark' ? 'dark' : 'light';
  const cssPath = meta?.css_url || `/api/v1/themes/${encodeURIComponent(slug)}.css`;
  const url = resolveApiUrl(cacheBust ? `${cssPath}?t=${Date.now()}` : cssPath);

  try {
    const resp = await fetch(url, {
      cache: 'no-store',
      headers: sameOriginAuthHeaders(url)
    });
    if (resp.ok) {
      const css = await resp.text();
      return applyTheme(`custom:${slug}`, { customAppearance: appearance, customCss: css });
    }
  } catch {}

  return applyTheme(`custom:${slug}`, { customAppearance: appearance });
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
      const resolved = applyTheme('system');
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
  --bg-sidebar: rgba(244, 247, 251, 0.88);
  --bg-canvas: #ffffff;
  --bg-subtle: #f1f4f8;
  --bg-hover: #e7ecf2;
  --bg-selected: #dde5ef;
  --accent: #1d4ed8;
  --accent-soft: rgba(29, 78, 216, 0.1);
  --accent-border: rgba(29, 78, 216, 0.34);
  --wave-idle: #cfd7e3;
  --wave-hover: #7aa2f7;
  --wave-played: #1d4ed8;
}

/* Stable layout hooks: rail, header, feed, card, composer, status-strip,
   pinned-drawer, thread-drawer, quick-find, quick-capture, float-board, reader, modal */
[data-wzyrm-part="rail"],
[data-wzyrm-part="header"] {
  backdrop-filter: blur(12px);
}

@keyframes subtleCardIn {
  from { opacity: 0; transform: translateY(3px); }
  to { opacity: 1; transform: translateY(0); }
}

[data-wzyrm-part="card"] {
  animation: subtleCardIn 160ms ease-out;
}

@media (prefers-reduced-motion: reduce) {
  [data-wzyrm-part="card"] {
    animation: none;
  }
}
`;
