import { test, beforeEach } from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import vm from 'node:vm';

import {
  applyTheme,
  createThemeSyncController,
  CUSTOM_THEME_STARTER_TEMPLATE,
  enterSafeThemeMode,
  exitSafeThemeMode,
  fetchCustomThemeCss,
  isCustomThemeMode,
  isSafeThemeActive,
  loadLastKnownGoodTheme,
  loadSavedTheme,
  loadThemeCacheEntry,
  MAX_THEME_CSS_BYTES,
  paintTheme,
  parseThemeHeader,
  proposeThemeSlug,
  resetThemeRuntimeForTests,
  sanitizeThemeSlug,
  setThemeStorageErrorHandler,
  themeCacheKey,
  validateThemeCssLocal,
  watchSavedTheme
} from '../src/lib/theme.ts';

function createMockStorage(opts = {}) {
  const map = new Map();
  let quotaPredicate = opts.quotaPredicate ?? null;
  return {
    _map: map,
    setQuotaPredicate(fn) {
      quotaPredicate = fn;
    },
    get length() {
      return map.size;
    },
    key(index) {
      return Array.from(map.keys())[index] ?? null;
    },
    getItem(k) {
      return map.has(k) ? map.get(k) : null;
    },
    setItem(k, v) {
      const val = String(v);
      if (quotaPredicate && quotaPredicate(k, val, map)) {
        const err = new Error('QuotaExceededError');
        err.name = 'QuotaExceededError';
        throw err;
      }
      map.set(k, val);
    },
    removeItem(k) {
      map.delete(k);
    },
    clear() {
      map.clear();
    }
  };
}

function createMockDom(opts = {}) {
  const listeners = new Map();
  const docListeners = new Map();
  const styles = new Map();
  const attrs = new Set();
  const classes = new Set();
  const dataset = {};
  const styleProps = {};
  let themeColor = '#F4F4F6';
  const dispatched = [];

  const root = {
    dataset,
    style: {
      set colorScheme(v) {
        styleProps.colorScheme = v;
      },
      get colorScheme() {
        return styleProps.colorScheme;
      },
      set backgroundColor(v) {
        styleProps.backgroundColor = v;
      },
      get backgroundColor() {
        return styleProps.backgroundColor;
      },
      removeProperty(prop) {
        delete styleProps[prop];
      }
    },
    classList: {
      add(c) {
        classes.add(c);
      },
      remove(c) {
        classes.delete(c);
      },
      toggle(c, force) {
        if (force === undefined) {
          if (classes.has(c)) classes.delete(c);
          else classes.add(c);
        } else if (force) {
          classes.add(c);
        } else {
          classes.delete(c);
        }
      },
      contains(c) {
        return classes.has(c);
      }
    },
    toggleAttribute(name, force) {
      if (force) attrs.add(name);
      else attrs.delete(name);
    },
    hasAttribute(name) {
      return attrs.has(name);
    }
  };

  const headChildren = [];
  const head = {
    get lastElementChild() {
      return headChildren[headChildren.length - 1] ?? null;
    },
    appendChild(node) {
      const idx = headChildren.indexOf(node);
      if (idx >= 0) headChildren.splice(idx, 1);
      headChildren.push(node);
      node.parentNode = head;
      if (node.id) styles.set(node.id, node);
      return node;
    },
    removeChild(node) {
      const idx = headChildren.indexOf(node);
      if (idx >= 0) headChildren.splice(idx, 1);
      node.parentNode = null;
      if (node.id) styles.delete(node.id);
    }
  };

  const metaEl = {
    setAttribute(k, v) {
      if (k === 'content') themeColor = v;
    },
    getAttribute(k) {
      return k === 'content' ? themeColor : null;
    }
  };

  const documentMock = {
    documentElement: root,
    head,
    getElementById(id) {
      return styles.get(id) ?? null;
    },
    createElement(tag) {
      const el = {
        tagName: tag.toUpperCase(),
        id: '',
        textContent: '',
        parentNode: null,
        width: 0,
        height: 0,
        getContext() {
          return null;
        },
        remove() {
          if (this.parentNode) this.parentNode.removeChild(this);
        }
      };
      return el;
    },
    querySelector(sel) {
      if (sel === 'meta[name="theme-color"]') return metaEl;
      return null;
    },
    addEventListener(type, fn) {
      if (!docListeners.has(type)) docListeners.set(type, new Set());
      docListeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      docListeners.get(type)?.delete(fn);
    }
  };

  let currentHref = opts.href ?? 'http://127.0.0.1:7433/';
  const makeLocation = () => {
    const u = new URL(currentHref);
    return {
      get href() {
        return u.href;
      },
      get origin() {
        return u.origin;
      },
      get protocol() {
        return u.protocol;
      },
      get hostname() {
        return u.hostname;
      },
      get port() {
        return u.port;
      },
      get pathname() {
        return u.pathname;
      },
      get search() {
        return u.search;
      },
      get hash() {
        return u.hash;
      }
    };
  };

  const windowMock = {
    get location() {
      return makeLocation();
    },
    history: {
      state: null,
      replaceState(_state, _title, nextUrl) {
        currentHref = new URL(String(nextUrl), currentHref).href;
      }
    },
    matchMedia() {
      return {
        matches: Boolean(opts.prefersDark),
        addEventListener() {},
        removeEventListener() {}
      };
    },
    addEventListener(type, fn) {
      if (!listeners.has(type)) listeners.set(type, new Set());
      listeners.get(type).add(fn);
    },
    removeEventListener(type, fn) {
      listeners.get(type)?.delete(fn);
    },
    dispatchEvent(ev) {
      dispatched.push(ev);
      for (const fn of listeners.get(ev.type) ?? []) fn(ev);
      return true;
    }
  };

  return {
    window: windowMock,
    document: documentMock,
    root,
    styles,
    dispatched,
    getThemeColor: () => themeColor,
    getHref: () => currentHref,
    fireStorage(key) {
      for (const fn of listeners.get('storage') ?? []) fn({ key });
    }
  };
}

function deferred() {
  let resolve;
  let reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

function contrastRatio(hexA, hexB) {
  const parse = (hex) => {
    const h = hex.replace('#', '');
    const full = h.length === 3 ? h.split('').map((c) => c + c).join('') : h;
    return [0, 2, 4].map((i) => parseInt(full.slice(i, i + 2), 16) / 255);
  };
  const lum = (hex) => {
    const [r, g, b] = parse(hex).map((c) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const l1 = lum(hexA);
  const l2 = lum(hexB);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

let storage;
let dom;

function installEnv(opts = {}) {
  storage = createMockStorage(opts);
  dom = createMockDom(opts);
  globalThis.localStorage = storage;
  globalThis.window = dom.window;
  globalThis.document = dom.document;
  globalThis.location = dom.window.location;
  globalThis.getComputedStyle = () => ({ getPropertyValue: () => '' });
  resetThemeRuntimeForTests({ safeMode: opts.safeMode ?? false });
}

beforeEach(() => {
  installEnv();
});

test('P0 race 1: slower older fetch for the same custom slug cannot overwrite newer CSS or cache', async () => {
  const older = deferred();
  const newer = deferred();
  let calls = 0;
  const abortedSignals = [];

  const controller = createThemeSyncController({
    getIdentity: () => ({ hub: 'http://127.0.0.1:7433', libraryId: 'lib-1', connectionRevision: 1 }),
    fetchCss: async (_slug, opts) => {
      const idx = ++calls;
      opts?.signal?.addEventListener('abort', () => abortedSignals.push(idx));
      return idx === 1 ? older.promise : newer.promise;
    },
    persistThemePref: async () => {},
    onStateChange: () => {}
  });

  const meta1 = { id: 'nordic', name: 'Nordic', appearance: 'light', css_url: '/api/v1/themes/nordic.css', revision: 'rev-1' };
  const meta2 = { ...meta1, revision: 'rev-2' };

  const p1 = controller.selectTheme('custom:nordic', { metaOverride: meta1, forceFetch: true, persist: false });
  const p2 = controller.selectTheme('custom:nordic', { metaOverride: meta2, forceFetch: true, persist: false });

  assert.deepEqual(abortedSignals, [1], 'older in-flight fetch must be aborted when newer fetch starts');

  newer.resolve({ ok: true, status: 'ok', css: ':root { --accent: #00aa55; } /* v2 */', revision: 'rev-2' });
  await p2;

  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #00aa55; } /* v2 */');

  // Now resolve the older response late (even ignoring abort) and verify it is discarded completely.
  older.resolve({ ok: true, status: 'ok', css: ':root { --accent: #ff0000; } /* v1 stale */', revision: 'rev-1' });
  await p1;

  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #00aa55; } /* v2 */');
  const cached = loadThemeCacheEntry({ hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' });
  assert.equal(cached?.css, ':root { --accent: #00aa55; } /* v2 */');
  assert.equal(cached?.revision, 'rev-2');
});

test('P0 race 2: cross-hub switch with identical slug rejects late response from previous hub and isolates cache', async () => {
  const hubAFetch = deferred();
  const hubBFetch = deferred();
  let identity = { hub: 'http://hub-a.local:7433', libraryId: 'lib-a', connectionRevision: 1 };

  const controller = createThemeSyncController({
    getIdentity: () => identity,
    fetchCss: async () => (identity.hub === 'http://hub-a.local:7433' ? hubAFetch.promise : hubBFetch.promise),
    persistThemePref: async () => {},
    onStateChange: () => {}
  });

  const metaA = { id: 'nordic', name: 'Nordic A', appearance: 'dark', css_url: '/api/v1/themes/nordic.css', revision: 'a1' };
  const metaB = { id: 'nordic', name: 'Nordic B', appearance: 'light', css_url: '/api/v1/themes/nordic.css', revision: 'b1' };

  const reqA = controller.selectTheme('custom:nordic', { metaOverride: metaA, persist: false });

  // Switch to Hub B before Hub A resolves.
  identity = { hub: 'http://hub-b.local:7433', libraryId: 'lib-b', connectionRevision: 2 };
  controller.onConnectionChanged();

  const reqB = controller.selectTheme('custom:nordic', { metaOverride: metaB, persist: false });
  hubBFetch.resolve({ ok: true, status: 'ok', css: ':root { --bg-canvas: #fafafa; } /* hub B */', revision: 'b1' });
  await reqB;

  assert.equal(dom.root.dataset.theme, 'light');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --bg-canvas: #fafafa; } /* hub B */');

  // Hub A resolves late — must NOT overwrite Hub B DOM or Hub B cache!
  hubAFetch.resolve({ ok: true, status: 'ok', css: ':root { --bg-canvas: #09090b; } /* hub A */', revision: 'a1' });
  await reqA;

  assert.equal(dom.root.dataset.theme, 'light');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --bg-canvas: #fafafa; } /* hub B */');
  const cacheB = loadThemeCacheEntry({ hub: 'http://hub-b.local:7433', libraryId: 'lib-b' });
  assert.equal(cacheB?.appearance, 'light');
  assert.equal(cacheB?.css, ':root { --bg-canvas: #fafafa; } /* hub B */');
  assert.equal(loadThemeCacheEntry({ hub: 'http://hub-a.local:7433', libraryId: 'lib-a' }), null);
});

test('P0 race 3: atomic bootstrap reconciliation applies valid hub pref and never writes light on missing local theme or catalog error', async () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  applyTheme('custom:removed-old', {
    customAppearance: 'dark',
    customCss: ':root { --bg-canvas: #111; }',
    scope
  });

  const persisted = [];
  const controller = createThemeSyncController({
    getIdentity: () => ({ ...scope, connectionRevision: 1 }),
    fetchCss: async () => ({ ok: true, status: 'ok', css: ':root {}' }),
    persistThemePref: async (mode) => {
      persisted.push(mode);
    },
    onStateChange: () => {}
  });

  // Case 3a: Local cache was missing custom:removed-old, hub bootstrap has valid pref "paper".
  controller.reconcileBootstrap({
    customThemes: [{ id: 'other', name: 'Other', appearance: 'light', css_url: '/api/v1/themes/other.css' }],
    prefs: { theme: 'paper' }
  });

  assert.equal(controller.getState().themeMode, 'paper');
  assert.equal(dom.root.dataset.theme, 'paper');
  assert.deepEqual(persisted, [], 'must NOT persist light back to hub when hub already has valid paper pref');

  // Case 3b: Active custom theme + errored bootstrap (custom_themes_error: true) must NOT reset to light or persist light!
  await controller.selectTheme('custom:active-one', {
    metaOverride: { id: 'active-one', name: 'Active One', appearance: 'dark', css_url: '/api/v1/themes/active-one.css', revision: 'r1' },
    cssOverride: ':root { --accent: #ff8800; }',
    persist: false
  });
  persisted.length = 0;

  controller.reconcileBootstrap({
    customThemes: undefined,
    customThemesError: true,
    prefs: { theme: 'custom:active-one' }
  });

  assert.equal(controller.getState().themeMode, 'custom:active-one');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #ff8800; }');
  assert.deepEqual(persisted, [], 'custom_themes_error must NEVER persist light to hub');

  // Case 3c: Authoritative catalog without slug + bootstrap WITHOUT prefs must fall back locally without clobbering unknown hub prefs.
  controller.reconcileBootstrap({
    customThemes: [],
    prefs: undefined
  });
  assert.equal(controller.getState().themeMode, 'light');
  assert.deepEqual(persisted, [], 'incomplete bootstrap without prefs must not persist light');

  // Case 3d: Authoritative catalog without slug + hub prefs explicitly pointing at missing slug DOES clean up hub pref to light.
  await controller.selectTheme('custom:deleted-on-hub', {
    metaOverride: { id: 'deleted-on-hub', name: 'Deleted', appearance: 'light', css_url: '/api/v1/themes/deleted-on-hub.css' },
    cssOverride: ':root { --accent: #123456; }',
    persist: false
  });
  controller.reconcileBootstrap({
    customThemes: [],
    prefs: { theme: 'custom:deleted-on-hub' }
  });
  assert.equal(controller.getState().themeMode, 'light');
  assert.deepEqual(persisted, ['light']);
});

test('P0 race 4: failed uncached custom theme fetch preserves previous dark theme and never reuses foreign appearance', async () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  const errors = [];
  const persisted = [];

  const controller = createThemeSyncController({
    getIdentity: () => ({ ...scope, connectionRevision: 1 }),
    fetchCss: async () => ({ ok: false, status: 'error', error: 'Failed to load theme CSS (HTTP 500).' }),
    persistThemePref: async (mode) => {
      persisted.push(mode);
    },
    onStateChange: () => {},
    onError: (msg) => errors.push(msg)
  });

  // Start on a working dark custom theme.
  await controller.selectTheme('custom:dark-working', {
    metaOverride: { id: 'dark-working', name: 'Dark Working', appearance: 'dark', css_url: '/api/v1/themes/dark-working.css' },
    cssOverride: ':root { --bg-canvas: #101014; }',
    persist: false
  });
  assert.equal(dom.root.dataset.theme, 'dark');
  assert.equal(dom.root.dataset.customTheme, 'dark-working');

  // Attempt to select uncached custom theme without metadata and fail fetch.
  const res = await controller.selectTheme('custom:broken-uncached');
  assert.equal(res.ok, false);
  assert.equal(errors.length, 1);

  // Previous working dark theme must remain painted and persisted; broken slug must NOT be persisted!
  assert.equal(controller.getState().themeMode, 'custom:dark-working');
  assert.equal(dom.root.dataset.customTheme, 'dark-working');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --bg-canvas: #101014; }');
  assert.deepEqual(persisted, []);

  // Even calling paintTheme directly for an uncached slug must default to light, never inherit dark-working's appearance.
  const resolvedDirect = paintTheme('custom:never-cached', { scope });
  assert.equal(resolvedDirect, 'light');
  assert.equal(dom.root.dataset.theme, 'light');
});

test('P0 race 5: storage quota exhaustion never leaves mode/appearance split from CSS and surfaces error', () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  const storageWarnings = [];
  setThemeStorageErrorHandler((msg) => storageWarnings.push(msg));

  applyTheme('custom:alpha', {
    customAppearance: 'dark',
    customCss: ':root { --bg-canvas: #111; } /* alpha */',
    revision: 'rev-a',
    scope
  });

  // Reject any write exceeding 200 bytes to simulate localStorage quota exhaustion on larger CSS.
  storage.setQuotaPredicate((_k, val) => val.length > 200);

  const hugeCss = ':root { --bg-canvas: #fff; } /* ' + 'x'.repeat(500) + ' */';
  applyTheme('custom:beta', {
    customAppearance: 'light',
    customCss: hugeCss,
    revision: 'rev-b',
    scope
  });

  // Live DOM painted beta, storage error was surfaced, AND persisted cache remained 100% coherent (alpha dark + alpha CSS)!
  assert.equal(dom.root.dataset.theme, 'light');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, hugeCss);
  assert.equal(storageWarnings.length, 1);

  const storedEntry = loadThemeCacheEntry(scope);
  assert.equal(storedEntry?.mode, 'custom:alpha');
  assert.equal(storedEntry?.appearance, 'dark');
  assert.equal(storedEntry?.css, ':root { --bg-canvas: #111; } /* alpha */');

  // A subsequent repaint from storage reads coherent alpha (dark + alpha CSS), NEVER beta light + alpha CSS!
  resetThemeRuntimeForTests({ safeMode: false });
  const repainted = paintTheme(loadSavedTheme(scope), { scope });
  assert.equal(repainted, 'dark');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --bg-canvas: #111; } /* alpha */');
});

test('P1 fixes: deduplicates unchanged prefs/revisions, supports ETag 304, handles null theme pref, and surfaces reload errors', async () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  let fetchCount = 0;
  let fetchMode = 'v1';
  let catalogList = [
    { id: 'nordic', name: 'Nordic', appearance: 'light', css_url: '/api/v1/themes/nordic.css', revision: 'rev-1' }
  ];
  const errors = [];

  const controller = createThemeSyncController({
    getIdentity: () => ({ ...scope, connectionRevision: 1 }),
    listThemes: async () => catalogList,
    fetchCss: async (_slug, opts) => {
      fetchCount++;
      if (fetchMode === 'fail') {
        return { ok: false, status: 'error', error: 'Hub unreachable during reload.' };
      }
      if (fetchMode === '304') {
        assert.equal(opts?.ifNoneMatch, 'rev-1');
        return { ok: true, status: 'not_modified', revision: 'rev-1' };
      }
      if (fetchMode === 'v2') {
        return { ok: true, status: 'ok', css: ':root { --accent: #222; } /* v2 */', revision: 'rev-2' };
      }
      return { ok: true, status: 'ok', css: ':root { --accent: #111; } /* v1 */', revision: 'rev-1' };
    },
    persistThemePref: async () => {},
    onStateChange: () => {},
    onError: (m) => errors.push(m)
  });

  controller.reconcileBootstrap({ customThemes: catalogList, prefs: { theme: 'custom:nordic' } });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(fetchCount, 1);

  // Two unrelated full preference updates carrying unchanged custom:nordic trigger ZERO extra CSS fetches!
  controller.applyPrefsUpdate({ theme: 'custom:nordic', auto_tag_enabled: true });
  controller.applyPrefsUpdate({ theme: 'custom:nordic', sidebar_collapsed: true });
  await new Promise((r) => setTimeout(r, 0));
  assert.equal(fetchCount, 1);

  // themes.updated with identical revision triggers ZERO extra CSS fetches!
  await controller.applyCatalogUpdate(catalogList, { cacheBust: true });
  assert.equal(fetchCount, 1);

  // Reload failure surfaces explicit error and preserves working v1 CSS.
  fetchMode = 'fail';
  const failedReload = await controller.reloadActiveCustomTheme();
  assert.equal(failedReload.ok, false);
  assert.match(failedReload.error ?? '', /unreachable/i);
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #111; } /* v1 */');

  // Reload with 304 preserves CSS cleanly and returns ok.
  fetchMode = '304';
  const notModReload = await controller.reloadActiveCustomTheme();
  assert.equal(notModReload.ok, true);
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #111; } /* v1 */');

  // Reload refreshes metadata (appearance light -> dark) AND new CSS v2 together!
  catalogList = [{ ...catalogList[0], appearance: 'dark', revision: 'rev-2' }];
  fetchMode = 'v2';
  const okReload = await controller.reloadActiveCustomTheme();
  assert.equal(okReload.ok, true);
  assert.equal(dom.root.dataset.theme, 'dark');
  assert.equal(dom.styles.get('wzyrm-custom-theme')?.textContent, ':root { --accent: #222; } /* v2 */');

  // Null theme preference update resets back to built-in light.
  controller.applyPrefsUpdate({ theme: null });
  assert.equal(controller.getState().themeMode, 'light');
  assert.equal(dom.root.dataset.theme, 'light');
});

test('P0.1 safe mode: index.html ?safe-theme=1 skips broken cached CSS, blocks live overwrites, and restores lastKnownGood offline', async () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  storage.setItem('wzyrm_library_id', 'lib-1');

  // Step 1: User starts on Paper, then switches to a broken custom theme hiding all content.
  applyTheme('paper', { scope });
  applyTheme('custom:evil-hide', {
    customAppearance: 'dark',
    customCss: 'body { display: none !important; }',
    revision: 'evil1',
    scope
  });

  // Verify Paper was saved as lastKnownGood automatically!
  const lkg = loadLastKnownGoodTheme(scope);
  assert.equal(lkg?.mode, 'paper');

  // Step 2: Execute actual ui/index.html boot script with ?safe-theme=1!
  const html = fs.readFileSync(new URL('../index.html', import.meta.url), 'utf8');
  const scriptMatch = html.match(/<script>([\s\S]*?)<\/script>/);
  assert.ok(scriptMatch, 'index.html inline boot script must exist');

  const safeDom = createMockDom({ href: 'http://127.0.0.1:7433/?safe-theme=1' });
  const bootContext = vm.createContext({
    window: safeDom.window,
    document: safeDom.document,
    location: safeDom.window.location,
    localStorage: storage,
    URLSearchParams,
    getComputedStyle: () => ({ getPropertyValue: () => '' })
  });
  vm.runInContext(scriptMatch[1], bootContext);

  assert.equal(safeDom.root.dataset.theme, 'light');
  assert.equal(safeDom.root.dataset.safeTheme, '1');
  assert.equal(safeDom.root.dataset.customTheme, undefined);
  assert.equal(safeDom.styles.get('wzyrm-custom-theme'), undefined, 'safe-theme=1 must NOT inject broken cached CSS');

  // Step 3: Mount runtime controller in safe mode while offline; verify incoming prefs & storage events are ignored!
  installEnv({ href: 'http://127.0.0.1:7433/?safe-theme=1', safeMode: true });
  // Restore pre-restart storage entries (evil active, paper LKG).
  storage.setItem('wzyrm_library_id', 'lib-1');
  storage.setItem(
    themeCacheKey(scope),
    JSON.stringify({ schema: 1, ...scope, mode: 'custom:evil-hide', appearance: 'dark', slug: 'evil-hide', css: 'body{display:none}' })
  );
  storage.setItem(
    'wzyrm_theme_lkg_v1:http://127.0.0.1:7433|lib-1',
    JSON.stringify({ schema: 1, ...scope, mode: 'paper', appearance: 'light' })
  );

  let online = false;
  const persisted = [];
  const controller = createThemeSyncController({
    getIdentity: () => ({ ...scope, connectionRevision: 1 }),
    fetchCss: async () => ({ ok: true, status: 'ok', css: 'body{display:none}' }),
    persistThemePref: async (mode) => {
      if (!online) throw new Error('offline');
      persisted.push(mode);
    },
    onStateChange: () => {}
  });

  assert.equal(isSafeThemeActive(), true);
  assert.equal(dom.root.dataset.theme, 'light');
  assert.equal(dom.styles.get('wzyrm-custom-theme'), undefined);

  // Storage event and hub pref event while in safe mode must be ignored completely!
  const unwatch = watchSavedTheme(() => {
    assert.fail('watchSavedTheme must ignore updates while safe mode is active');
  });
  dom.fireStorage(themeCacheKey(scope));
  controller.applyPrefsUpdate({ theme: 'custom:evil-hide' });
  controller.reconcileBootstrap({
    customThemes: [{ id: 'evil-hide', name: 'Evil', appearance: 'dark', css_url: '/api/v1/themes/evil-hide.css' }],
    prefs: { theme: 'custom:evil-hide' }
  });
  assert.equal(dom.root.dataset.theme, 'light');
  assert.equal(dom.styles.get('wzyrm-custom-theme'), undefined);
  unwatch();

  // Step 4: Restore Previous Theme while offline -> exits safe mode, strips ?safe-theme=1, paints Paper, queues write.
  const restoreRes = await controller.restorePreviousTheme();
  assert.equal(restoreRes.ok, true);
  assert.equal(restoreRes.restoredMode, 'paper');
  assert.equal(restoreRes.queuedOffline, true);
  assert.equal(isSafeThemeActive(), false);
  assert.equal(dom.getHref(), 'http://127.0.0.1:7433/');
  assert.equal(dom.root.dataset.theme, 'paper');

  // Step 5: Reconnect while hub still has broken pref custom:evil-hide -> queued recovery pushes Paper and blocks reactivation!
  online = true;
  controller.reconcileBootstrap({
    customThemes: [{ id: 'evil-hide', name: 'Evil', appearance: 'dark', css_url: '/api/v1/themes/evil-hide.css' }],
    prefs: { theme: 'custom:evil-hide' }
  });
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(persisted, ['paper']);
  assert.equal(dom.root.dataset.theme, 'paper');
  assert.equal(dom.styles.get('wzyrm-custom-theme'), undefined);
});

test('P0.1 safe mode: Use Light on This Device and Reset Theme on All Devices behave distinctly without deleting files', async () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  installEnv({ href: 'http://127.0.0.1:7433/?safe-theme=1', safeMode: true });
  const persisted = [];

  const controller = createThemeSyncController({
    getIdentity: () => ({ ...scope, connectionRevision: 1 }),
    persistThemePref: async (mode) => {
      persisted.push(mode);
    },
    onStateChange: () => {}
  });

  // Use Light on This Device: zero hub pref mutations, ignores broken hub pref on reconnect.
  controller.useLightOnThisDevice();
  assert.equal(isSafeThemeActive(), false);
  assert.equal(dom.root.dataset.theme, 'light');
  assert.deepEqual(persisted, []);

  controller.reconcileBootstrap({
    customThemes: [{ id: 'evil', name: 'Evil', appearance: 'dark', css_url: '/api/v1/themes/evil.css' }],
    prefs: { theme: 'custom:evil' }
  });
  assert.equal(controller.getState().themeMode, 'light');
  assert.deepEqual(persisted, []);

  // Re-enter safe mode and Reset Theme on All Devices: persists light to hub.
  enterSafeThemeMode();
  assert.equal(isSafeThemeActive(), true);
  const resetRes = await controller.resetThemeOnAllDevices();
  assert.equal(resetRes.ok, true);
  assert.equal(isSafeThemeActive(), false);
  assert.deepEqual(persisted, ['light']);
});

test('legacy localStorage keys migrate atomically and malformed custom slugs are rejected identically', () => {
  const scope = { hub: 'http://127.0.0.1:7433', libraryId: 'lib-1' };
  storage.setItem('wzyrm_library_id', 'lib-1');
  storage.setItem('wzyrm_theme', 'custom:alpine-mist');
  storage.setItem('wzyrm_custom_theme_appearance', 'dark');
  storage.setItem('wzyrm_custom_theme_css:alpine-mist', ':root { --accent: #38bdf8; }');

  const migrated = loadThemeCacheEntry(scope);
  assert.equal(migrated?.mode, 'custom:alpine-mist');
  assert.equal(migrated?.appearance, 'dark');
  assert.equal(migrated?.css, ':root { --accent: #38bdf8; }');
  assert.equal(storage.getItem('wzyrm_theme'), null, 'legacy split keys should be cleaned up after migration');

  assert.equal(isCustomThemeMode('custom:'), false);
  assert.equal(isCustomThemeMode('custom:../escape'), false);
  assert.equal(isCustomThemeMode('custom:Valid-Upper'), false);
  assert.equal(isCustomThemeMode('custom:valid-slug-1'), true);
});

test('fetchCustomThemeCss retries cleanly without If-None-Match if an older hub rejects CORS preflight', async () => {
  let calls = 0;
  const seenIfNoneMatch = [];
  const res = await fetchCustomThemeCss('nordic', {
    meta: { id: 'nordic', name: 'Nordic', appearance: 'light', css_url: '/api/v1/themes/nordic.css', revision: 'abc123' },
    ifNoneMatch: 'abc123',
    fetchImpl: async (_url, init) => {
      calls++;
      seenIfNoneMatch.push(init?.headers?.['If-None-Match'] ?? null);
      if (calls === 1) throw new TypeError('Failed to fetch');
      return new Response(':root { --accent: #123456; }', {
        status: 200,
        headers: { 'Content-Type': 'text/css; charset=utf-8' }
      });
    }
  });
  assert.equal(res.ok, true);
  assert.equal(calls, 2);
  assert.deepEqual(seenIfNoneMatch, ['"abc123"', null]);
});

test('local validator catches escape-obfuscated URLs, @IMPORT, syntax errors, and starter passes with >= 4.5:1 AA contrast', () => {
  assert.equal(sanitizeThemeSlug('My Cool_Theme!!.css'), 'my-cool-theme');
  assert.equal(proposeThemeSlug('___', 'Nordic Frost'), 'nordic-frost');

  const starterHeader = parseThemeHeader(CUSTOM_THEME_STARTER_TEMPLATE);
  assert.equal(starterHeader.name, 'Studio Glass');
  assert.equal(starterHeader.appearance, 'light');
  assert.equal(starterHeader.swatches.length, 4);

  const starterCheck = validateThemeCssLocal(CUSTOM_THEME_STARTER_TEMPLATE, 'studio-glass');
  assert.equal(starterCheck.valid, true, JSON.stringify(starterCheck.errors));
  assert.equal(starterCheck.errors.length, 0);
  assert.match(CUSTOM_THEME_STARTER_TEMPLATE, /--wzyrm-wave-rest:/);
  assert.doesNotMatch(CUSTOM_THEME_STARTER_TEMPLATE, /--wave-hover:/);
  assert.ok(contrastRatio('#60606a', '#dde5ef') >= 4.5, 'starter --ink-muted on --bg-selected must clear 4.5:1 AA');

  // Escape bypass attempts must be rejected.
  const escapedUrl = validateThemeCssLocal(`:root { background: u\\72l("https://evil.test/track.png"); }`, 'evil');
  assert.equal(escapedUrl.valid, false);
  assert.ok(escapedUrl.errors.some((e) => e.code === 'resource.unsafe_url'));

  const upperImport = validateThemeCssLocal(`@IMPORT "https://evil.test/a.css"; :root { color: red; }`, 'evil2');
  assert.equal(upperImport.valid, false);
  assert.ok(upperImport.errors.some((e) => e.code === 'resource.external_import'));

  const svgScript = validateThemeCssLocal(
    `:root { background: url("data:image/svg+xml,<svg onload=alert(1)></svg>"); }`,
    'evil3'
  );
  assert.equal(svgScript.valid, false);

  const oversized = validateThemeCssLocal('a'.repeat(MAX_THEME_CSS_BYTES + 1), 'huge');
  assert.equal(oversized.valid, false);
  assert.ok(oversized.errors.some((e) => e.code === 'size.exceeded'));

  // Hidden control warning.
  const hidingModal = validateThemeCssLocal(`[data-wzyrm-part="modal"] { display: none; }`, 'hide-modal');
  assert.ok(hidingModal.warnings.some((w) => w.code === 'safety.hidden_control'));

  // Safe inline PNG data URL is allowed.
  const safeData = validateThemeCssLocal(
    `/* @wzyrm-theme\n * name: Safe\n */\n:root { background-image: url("data:image/png;base64,iVBORw0KGgo="); }`,
    'safe'
  );
  assert.equal(safeData.valid, true, JSON.stringify(safeData.errors));
  exitSafeThemeMode(false);
});
