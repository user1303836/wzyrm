export type ThemeMode = 'light' | 'dark' | 'system';

const STORAGE_KEY = 'wzyrm_theme';

export function loadSavedTheme(): ThemeMode {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === 'light' || raw === 'dark' || raw === 'system') {
      return raw;
    }
  } catch {}
  return 'light';
}

export function resolveTheme(mode: ThemeMode): 'light' | 'dark' {
  if (mode === 'light' || mode === 'dark') return mode;
  if (typeof window !== 'undefined' && window.matchMedia) {
    return window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  }
  return 'light';
}

export function applyTheme(mode: ThemeMode): 'light' | 'dark' {
  const resolved = resolveTheme(mode);
  if (typeof document !== 'undefined') {
    const root = document.documentElement;
    root.dataset.theme = resolved;
    root.classList.toggle('dark', resolved === 'dark');
    root.style.colorScheme = resolved;

    const meta = document.querySelector('meta[name="theme-color"]');
    if (meta) {
      meta.setAttribute('content', resolved === 'dark' ? '#0F1013' : '#F4F4F6');
    }
  }
  try {
    localStorage.setItem(STORAGE_KEY, mode);
  } catch {}
  return resolved;
}

export function watchSystemTheme(getMode: () => ThemeMode, onChange?: (resolved: 'light' | 'dark') => void): () => void {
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
