import { writable } from 'svelte/store';
import { isSafeReleaseUrl, stripInstallFooter } from './releaseNotes.ts';

export {
  formatReleaseDate,
  formatReleaseDateExact,
  isSafeReleaseUrl,
  parseReleaseNotes,
  type ParsedReleaseNotes
} from './releaseNotes.ts';

export const checkInterval = 12 * 60 * 60 * 1000;
export const releasesUrl = 'https://github.com/user1303836/wzyrm/releases';
export const composeUpdate = 'docker compose pull && docker compose up -d';
export const androidUpdateEvent = 'wzyrm:android-update';
const latestApi = 'https://api.github.com/repos/user1303836/wzyrm/releases/latest';
const checkError = 'Couldn’t check GitHub for updates. Try again later.';
const androidInstallError = 'Couldn’t start the Android update. Try again.';
const versionPattern = /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;
const sha256DigestPattern = /^sha256:([0-9a-f]{64})$/i;
const androidUaPattern = /\bwzyrm-android\/([^\s]+)/i;

export interface WzyrmAndroidBridge {
  openHubSettings?: () => void;
  onThemeChanged?: (bgHex: string, isDark: boolean) => void;
  getAppVersion?: () => string;
  installUpdate?: (url: string, version: string, sha256: string) => boolean | void;
}

export interface AndroidEnvironment {
  isAndroidApp: boolean;
  isAndroidBrowser: boolean;
  appVersion: string;
  canNativeInstall: boolean;
  bridge?: WzyrmAndroidBridge;
}

export interface VerifiedAndroidApk {
  url: string;
  sha256?: string;
}

export interface UpdaterInfo {
  current_version: string;
  platform: string;
  arch: string;
  can_install: boolean;
  reason: string | null;
}

export type AvailableUpdate = {
  status: 'available';
  current_version: string;
  version: string;
  pub_date: string | null;
  notes: string | null;
  release_url: string;
  android_apk_url?: string;
  android_apk_sha256?: string;
} & (
  | { can_install: true; update_id: number; download_url: string }
  | { can_install: false; update_id: null; download_url: null }
);

export type UpdateCheck = AvailableUpdate | { status: 'up_to_date'; current_version: string };
export type UpdateProgress =
  | { stage: 'downloading'; downloaded_bytes: number; total_bytes: number | null; percent: number | null }
  | { stage: 'verifying' | 'installing' | 'restarting' }
  | { stage: 'permission_required'; message?: string }
  | { stage: 'idle' }
  | { stage: 'error'; message: string };

export type ActiveUpdateProgress = Exclude<UpdateProgress, { stage: 'error' | 'idle' }>;

export interface NativeUpdater {
  getUpdaterInfo: () => Promise<UpdaterInfo>;
  checkForUpdate: () => Promise<UpdateCheck>;
  installUpdate: (updateId: number) => Promise<void>;
}

export type UpdatePrimaryAction =
  | { kind: 'desktop-install' }
  | { kind: 'android-native-install'; label: string }
  | { kind: 'link'; label: string; href: string }
  | { kind: 'none' };

function parseVersion(value: string) {
  const match = versionPattern.exec(value.trim());
  if (!match) return null;
  const pre = match[4]?.split('.') ?? [];
  if (pre.some(part => /^0\d+$/.test(part))) return null;
  return { core: match.slice(1, 4), pre };
}

function normalizeValidVersion(value: unknown): string {
  if (typeof value !== 'string') return '';
  if (!parseVersion(value)) return '';
  return value.trim().replace(/^v/, '');
}

function compareIdentifier(a: string, b: string) {
  if (a === b) return 0;
  const numericA = /^\d+$/.test(a);
  const numericB = /^\d+$/.test(b);
  if (numericA !== numericB) return numericA ? -1 : 1;
  if (numericA && a.length !== b.length) return a.length < b.length ? -1 : 1;
  return a < b ? -1 : 1;
}

export function compareVersions(left: string, right: string): number | null {
  const a = parseVersion(left);
  const b = parseVersion(right);
  if (!a || !b) return null;
  for (let i = 0; i < 3; i++) {
    const order = compareIdentifier(a.core[i], b.core[i]);
    if (order) return order;
  }
  if (!a.pre.length || !b.pre.length) return a.pre.length ? -1 : b.pre.length ? 1 : 0;
  for (let i = 0; i < Math.min(a.pre.length, b.pre.length); i++) {
    const order = compareIdentifier(a.pre[i], b.pre[i]);
    if (order) return order;
  }
  return Math.sign(a.pre.length - b.pre.length);
}

export function expectedAndroidApkUrl(version: string): string | null {
  const clean = normalizeValidVersion(version);
  if (!clean || /[\s/?#]/.test(clean)) return null;
  return `${releasesUrl}/download/v${clean}/wzyrm-android-v${clean}.apk`;
}

export function extractVerifiedAndroidApk(version: string, assets: unknown): VerifiedAndroidApk | null {
  const expectedUrl = expectedAndroidApkUrl(version);
  if (!expectedUrl || !Array.isArray(assets)) return null;
  for (const asset of assets) {
    if (!asset || typeof asset !== 'object') continue;
    const rawUrl = (asset as { browser_download_url?: unknown }).browser_download_url;
    if (typeof rawUrl !== 'string' || rawUrl.trim() !== expectedUrl) continue;
    const rawDigest = (asset as { digest?: unknown }).digest;
    const match = typeof rawDigest === 'string' ? sha256DigestPattern.exec(rawDigest.trim()) : null;
    return match ? { url: expectedUrl, sha256: match[1].toLowerCase() } : { url: expectedUrl };
  }
  return null;
}

export function detectAndroidEnvironment(env?: {
  userAgent?: string;
  bridge?: WzyrmAndroidBridge | null;
}): AndroidEnvironment {
  const ua = env?.userAgent ?? (typeof navigator !== 'undefined' ? navigator.userAgent : '');
  const bridge = env && 'bridge' in env
    ? (env.bridge ?? undefined)
    : (typeof window !== 'undefined' ? window.WzyrmAndroid : undefined);
  const uaAppVersion = androidUaPattern.exec(ua)?.[1];
  const isAndroidApp = Boolean(bridge) || Boolean(uaAppVersion);
  const isAndroidBrowser = !isAndroidApp && /\bAndroid\b/i.test(ua);
  let bridgeVersion = '';
  if (bridge && typeof bridge.getAppVersion === 'function') {
    try {
      bridgeVersion = normalizeValidVersion(bridge.getAppVersion());
    } catch {
      bridgeVersion = '';
    }
  }
  const appVersion = bridgeVersion || normalizeValidVersion(uaAppVersion);
  const canNativeInstall = Boolean(isAndroidApp && typeof bridge?.installUpdate === 'function');
  return { isAndroidApp, isAndroidBrowser, appVersion, canNativeInstall, bridge };
}

export function effectiveCurrentVersion(appVersion?: string, hubVersion?: string): string {
  const app = normalizeValidVersion(appVersion);
  const hub = normalizeValidVersion(hubVersion);
  if (app && hub) return compareVersions(app, hub) === 1 ? hub : app;
  return app || hub;
}

export function parseAndroidUpdateEvent(detail: unknown): UpdateProgress | null {
  if (!detail || typeof detail !== 'object') return null;
  const payload = detail as Record<string, unknown>;
  const stage = payload.stage;
  if (stage === 'downloading') {
    const rawDownloaded = payload.downloaded_bytes;
    const rawTotal = payload.total_bytes;
    const rawPercent = payload.percent;
    const downloaded_bytes = typeof rawDownloaded === 'number' && Number.isFinite(rawDownloaded) && rawDownloaded >= 0
      ? Math.round(rawDownloaded) : 0;
    const total_bytes = typeof rawTotal === 'number' && Number.isFinite(rawTotal) && rawTotal > 0
      ? Math.round(rawTotal) : null;
    let percent: number | null = null;
    if (typeof rawPercent === 'number' && Number.isFinite(rawPercent)) {
      percent = Math.max(0, Math.min(100, Math.round(rawPercent)));
    } else if (total_bytes) {
      percent = Math.max(0, Math.min(100, Math.round((downloaded_bytes / total_bytes) * 100)));
    }
    return { stage: 'downloading', downloaded_bytes, total_bytes, percent };
  }
  if (stage === 'verifying' || stage === 'installing' || stage === 'idle') {
    return { stage };
  }
  if (stage === 'permission_required') {
    const message = typeof payload.message === 'string' && payload.message.trim() ? payload.message.trim() : undefined;
    return message ? { stage: 'permission_required', message } : { stage: 'permission_required' };
  }
  if (stage === 'error') {
    const message = typeof payload.message === 'string' && payload.message.trim()
      ? payload.message.trim() : 'Couldn’t install the update. Try again.';
    return { stage: 'error', message };
  }
  return null;
}

export function resolveUpdateAction(
  available: AvailableUpdate,
  state: Pick<UpdateState, 'isAndroidApp' | 'isAndroidBrowser' | 'canAndroidInstall' | 'androidAppVersion'>,
  desktop: boolean
): UpdatePrimaryAction {
  const safeReleaseUrl = isSafeReleaseUrl(available.release_url) ? available.release_url : null;
  const expectedApk = expectedAndroidApkUrl(available.version);
  const safeApkUrl = available.android_apk_url && available.android_apk_url === expectedApk && isSafeReleaseUrl(available.android_apk_url)
    ? available.android_apk_url : null;

  if (desktop) {
    if (available.can_install) return { kind: 'desktop-install' };
    return safeReleaseUrl ? { kind: 'link', label: 'Download Release', href: safeReleaseUrl } : { kind: 'none' };
  }
  if (state.isAndroidApp) {
    const appOutdated = !state.androidAppVersion || compareVersions(state.androidAppVersion, available.version) === -1;
    if (appOutdated) {
      if (state.canAndroidInstall && safeApkUrl) return { kind: 'android-native-install', label: 'Update Android app' };
      if (safeApkUrl) return { kind: 'link', label: 'Download Android APK', href: safeApkUrl };
    }
    return safeReleaseUrl ? { kind: 'link', label: `Download v${available.version}`, href: safeReleaseUrl } : { kind: 'none' };
  }
  if (state.isAndroidBrowser) {
    if (safeApkUrl) return { kind: 'link', label: 'Download Android APK', href: safeApkUrl };
    return safeReleaseUrl ? { kind: 'link', label: `Download v${available.version}`, href: safeReleaseUrl } : { kind: 'none' };
  }
  return safeReleaseUrl ? { kind: 'link', label: `Download v${available.version}`, href: safeReleaseUrl } : { kind: 'none' };
}

export function hubUpdateNotice(hub: string | undefined, desktop: string | undefined, local: boolean): string {
  if (!hub || !desktop || compareVersions(hub, desktop) !== -1) return '';
  const action = local
    ? 'Update and restart the hub service (wzyrmd) on this computer.'
    : 'Update and restart wzyrm on your hub computer.';
  const detail = compareVersions(hub, '0.4.0') === -1
    ? 'Audio and Files may load more slowly until then.'
    : 'Some newer features may be unavailable until then.';
  return `Your hub is running an older version. ${action} ${detail}`;
}

export function releaseNotes(notes: string | null): string {
  return stripInstallFooter(notes ?? '')
    .replace(/^#{1,6}\s+/gm, '').replace(/\*\*|`/g, '').replace(/\[([^\]]+)\]\([^)]+\)/g, '$1').trim();
}

export function githubUpdate(current: string, release: {
  tag_name?: unknown; published_at?: unknown; body?: unknown; assets?: unknown;
}): UpdateCheck {
  const tag = typeof release?.tag_name === 'string' ? release.tag_name.trim() : '';
  const order = compareVersions(current, tag);
  if (order === null) throw new Error(checkError);
  const current_version = current.trim().replace(/^v/, '');
  if (order >= 0) return { status: 'up_to_date', current_version };
  const version = tag.replace(/^v/, '');
  const apk = extractVerifiedAndroidApk(version, release.assets);
  return {
    status: 'available', current_version, version,
    pub_date: typeof release.published_at === 'string' ? release.published_at : null,
    notes: typeof release.body === 'string' ? release.body : null,
    release_url: releasesUrl + '/tag/' + tag,
    can_install: false, update_id: null, download_url: null,
    ...(apk ? { android_apk_url: apk.url, ...(apk.sha256 ? { android_apk_sha256: apk.sha256 } : {}) } : {})
  };
}

export interface UpdateState {
  info: UpdaterInfo | null;
  automatic: boolean;
  current: string;
  hubVersion: string;
  androidAppVersion: string;
  isAndroidApp: boolean;
  isAndroidBrowser: boolean;
  canAndroidInstall: boolean;
  checking: boolean;
  result: UpdateCheck | null;
  error: string;
  progress: ActiveUpdateProgress | null;
  reminder: string;
}

const autoKey = 'wzyrm_updates_auto';
const lastKey = 'wzyrm_updates_checked';
const versionKey = 'wzyrm_updates_available';
const dismissedKey = 'wzyrm_updates_dismissed';

type Preferences = Pick<Storage, 'getItem' | 'setItem'>;

export interface CreateUpdatesOptions {
  storage?: Preferences;
  android?: AndroidEnvironment;
  eventTarget?: Pick<EventTarget, 'addEventListener' | 'removeEventListener'>;
}

export function createUpdates(native?: NativeUpdater, storageOrOptions?: Preferences | CreateUpdatesOptions) {
  const options: CreateUpdatesOptions = storageOrOptions && 'getItem' in storageOrOptions
    ? { storage: storageOrOptions }
    : (storageOrOptions ?? {});
  const storage = options.storage;
  const android: AndroidEnvironment = native
    ? { isAndroidApp: false, isAndroidBrowser: false, appVersion: '', canNativeInstall: false }
    : (options.android ?? detectAndroidEnvironment());
  const eventTarget = !native && android.canNativeInstall
    ? (options.eventTarget ?? (typeof window !== 'undefined' ? window : undefined))
    : undefined;

  function read(key: string) {
    try { return (storage ?? localStorage).getItem(key); } catch { return null; }
  }
  function write(key: string, value: string) {
    try { (storage ?? localStorage).setItem(key, value); } catch {}
  }
  function lastAttempt() {
    const value = Number(read(lastKey) ?? NaN);
    return Number.isFinite(value) ? value : -Infinity;
  }

  let lastChecked = lastAttempt();
  let latest = read(versionKey) ?? '';
  let dismissed = read(dismissedKey);
  let request: AbortController | undefined;
  let disposed = false;
  let androidInstallAttempted = false;

  const initialCurrent = effectiveCurrentVersion(android.appVersion, '');
  let state: UpdateState = {
    info: null,
    current: initialCurrent,
    hubVersion: '',
    androidAppVersion: android.appVersion,
    isAndroidApp: android.isAndroidApp,
    isAndroidBrowser: android.isAndroidBrowser,
    canAndroidInstall: android.canNativeInstall,
    automatic: read(autoKey) !== 'false',
    checking: false,
    progress: null,
    result: null,
    error: '',
    reminder: latest && latest !== dismissed && compareVersions(initialCurrent, latest) === -1 ? latest : ''
  };
  const { subscribe, set } = writable(state);

  function patch(change: Partial<UpdateState>) {
    if (disposed) return;
    state = { ...state, ...change };
    state.reminder = latest && latest !== dismissed && compareVersions(state.current, latest) === -1 ? latest : '';
    set(state);
  }

  const onAndroidUpdate = (raw: Event) => {
    if (disposed) return;
    const event = parseAndroidUpdateEvent((raw as CustomEvent).detail);
    if (!event) return;
    if (event.stage === 'idle') {
      androidInstallAttempted = false;
      if (state.progress) patch({ progress: null });
      return;
    }
    if (event.stage === 'error') {
      if (!state.progress && !androidInstallAttempted) return;
      androidInstallAttempted = false;
      patch({ progress: null, error: event.message });
      return;
    }
    if (!state.progress && !androidInstallAttempted) return;
    patch({ error: '', progress: event });
  };
  eventTarget?.addEventListener(androidUpdateEvent, onAndroidUpdate);

  async function loadInfo() {
    if (!native) return;
    try {
      const info = await native.getUpdaterInfo();
      patch({ info, current: info.current_version });
    } catch {
      // The version can also come from a manual check.
    }
  }

  function setHubVersion(version?: string) {
    if (native) return;
    const hubVersion = (version ?? '').trim().replace(/^v/, '');
    const current = effectiveCurrentVersion(state.androidAppVersion, hubVersion);
    if (hubVersion === state.hubVersion && current === state.current) return;
    const currentChanged = current !== state.current;
    patch({
      hubVersion,
      current,
      ...(currentChanged ? { result: null, error: '' } : {})
    });
  }

  async function browserCheck(): Promise<{ result: UpdateCheck; latestTag: string }> {
    const controller = new AbortController();
    request = controller;
    const timer = setTimeout(() => controller.abort(), 10000);
    try {
      const response = await fetch(latestApi, {
        headers: { Accept: 'application/vnd.github+json' },
        credentials: 'omit', referrerPolicy: 'no-referrer', cache: 'no-store', signal: controller.signal
      });
      if (!response.ok) throw new Error(checkError);
      const release = await response.json();
      const result = githubUpdate(state.current, release);
      const latestTag = normalizeValidVersion(release?.tag_name);
      return { result, latestTag };
    } finally {
      clearTimeout(timer);
      request = undefined;
    }
  }

  async function check(manual = true, now = Date.now()) {
    if (disposed || state.checking || state.progress) return;
    if (!manual) {
      if (!state.automatic || read(autoKey) === 'false') return;
      const previous = Math.max(lastChecked, lastAttempt());
      if (previous <= now && now - previous < checkInterval) return;
    }
    if (!native && !parseVersion(state.current)) {
      if (manual) patch({ error: 'Connect to a hub with a release version to check for updates.' });
      return;
    }
    androidInstallAttempted = false;
    // Record attempts, including failed ones, so an offline hub cannot cause a retry loop.
    lastChecked = now;
    write(lastKey, String(now));
    patch({ checking: true, result: null, error: '' });
    try {
      if (native) {
        const result = await native.checkForUpdate();
        if (disposed) return;
        latest = result.status === 'available' ? result.version : '';
        write(versionKey, latest);
        patch({ current: result.current_version, result, checking: false });
      } else {
        const { result, latestTag } = await browserCheck();
        if (disposed) return;
        const storedLatest = result.status === 'available' ? result.version : '';
        latest = storedLatest || latestTag;
        write(versionKey, storedLatest);
        patch({ current: result.current_version, result, checking: false });
      }
    } catch {
      patch({ checking: false, error: checkError });
    }
  }

  function progress(event: UpdateProgress) {
    if (!state.progress) return;
    if (event.stage === 'idle') patch({ progress: null });
    else if (event.stage === 'error') patch({ progress: null, error: event.message });
    else patch({ progress: event });
  }

  async function install() {
    const update = state.result;
    if (disposed || state.progress || state.checking || update?.status !== 'available') return;
    if (native) {
      if (!update.can_install) return;
      patch({ error: '', progress: { stage: 'downloading', downloaded_bytes: 0, total_bytes: null, percent: null } });
      try {
        await native.installUpdate(update.update_id);
      } catch (error) {
        progress({ stage: 'error', message: typeof error === 'string' ? error : 'Couldn’t install the update. Try again.' });
      }
      return;
    }
    if (!android.canNativeInstall || !android.bridge?.installUpdate) return;
    const expectedApk = expectedAndroidApkUrl(update.version);
    if (!expectedApk || update.android_apk_url !== expectedApk) return;
    androidInstallAttempted = true;
    patch({ error: '', progress: { stage: 'downloading', downloaded_bytes: 0, total_bytes: null, percent: null } });
    try {
      const accepted = android.bridge.installUpdate(expectedApk, update.version, update.android_apk_sha256 ?? '');
      if (accepted === false && state.progress) {
        patch({ progress: null, error: androidInstallError });
      }
    } catch (error) {
      androidInstallAttempted = false;
      progress({
        stage: 'error',
        message: typeof error === 'string' && error.trim()
          ? error.trim()
          : error instanceof Error && error.message
            ? error.message
            : androidInstallError
      });
    }
  }

  function setAutomatic(automatic: boolean) {
    write(autoKey, String(automatic));
    patch({ automatic });
  }

  function dismiss() {
    if (!state.reminder) return;
    dismissed = state.reminder;
    write(dismissedKey, dismissed);
    patch({});
  }

  function sync(event: StorageEvent) {
    if (event.key === autoKey) patch({ automatic: event.newValue !== 'false' });
    if (event.key === versionKey && !state.checking && !state.progress) {
      latest = event.newValue ?? '';
      patch({ result: null, error: '' });
    }
    if (event.key === dismissedKey) {
      dismissed = event.newValue;
      patch({});
    }
  }

  return {
    subscribe, loadInfo, setHubVersion, check, progress, install, setAutomatic, dismiss, sync,
    destroy() {
      disposed = true;
      androidInstallAttempted = false;
      eventTarget?.removeEventListener(androidUpdateEvent, onAndroidUpdate);
      request?.abort();
    }
  };
}

export type UpdateController = ReturnType<typeof createUpdates>;
