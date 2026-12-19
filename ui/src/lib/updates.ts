import { writable } from 'svelte/store';
import { stripInstallFooter } from './releaseNotes.ts';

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
const latestApi = 'https://api.github.com/repos/user1303836/wzyrm/releases/latest';
const checkError = 'Couldn’t check GitHub for updates. Try again later.';
const versionPattern = /^v?(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/;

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
} & (
  | { can_install: true; update_id: number; download_url: string }
  | { can_install: false; update_id: null; download_url: null }
);

export type UpdateCheck = AvailableUpdate | { status: 'up_to_date'; current_version: string };
export type UpdateProgress =
  | { stage: 'downloading'; downloaded_bytes: number; total_bytes: number | null; percent: number | null }
  | { stage: 'verifying' | 'installing' | 'restarting' }
  | { stage: 'error'; message: string };

export interface NativeUpdater {
  getUpdaterInfo: () => Promise<UpdaterInfo>;
  checkForUpdate: () => Promise<UpdateCheck>;
  installUpdate: (updateId: number) => Promise<void>;
}

function parseVersion(value: string) {
  const match = versionPattern.exec(value.trim());
  if (!match) return null;
  const pre = match[4]?.split('.') ?? [];
  if (pre.some(part => /^0\d+$/.test(part))) return null;
  return { core: match.slice(1, 4), pre };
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
  tag_name?: unknown; published_at?: unknown; body?: unknown;
}): UpdateCheck {
  const tag = typeof release?.tag_name === 'string' ? release.tag_name.trim() : '';
  const order = compareVersions(current, tag);
  if (order === null) throw new Error(checkError);
  const current_version = current.trim().replace(/^v/, '');
  if (order >= 0) return { status: 'up_to_date', current_version };
  return {
    status: 'available', current_version, version: tag.replace(/^v/, ''),
    pub_date: typeof release.published_at === 'string' ? release.published_at : null,
    notes: typeof release.body === 'string' ? release.body : null,
    release_url: releasesUrl + '/tag/' + tag,
    can_install: false, update_id: null, download_url: null
  };
}

export interface UpdateState {
  info: UpdaterInfo | null;
  automatic: boolean;
  current: string;
  checking: boolean;
  result: UpdateCheck | null;
  error: string;
  progress: Exclude<UpdateProgress, { stage: 'error' }> | null;
  reminder: string;
}

const autoKey = 'wzyrm_updates_auto';
const lastKey = 'wzyrm_updates_checked';
const versionKey = 'wzyrm_updates_available';
const dismissedKey = 'wzyrm_updates_dismissed';

type Preferences = Pick<Storage, 'getItem' | 'setItem'>;

export function createUpdates(native?: NativeUpdater, storage?: Preferences) {
  function read(key: string) {
    try { return (storage ?? localStorage).getItem(key); } catch { return null; }
  }
  function write(key: string, value: string) {
    try { (storage ?? localStorage).setItem(key, value); } catch {}
  }

  let state: UpdateState = {
    info: null, current: '', automatic: read(autoKey) !== 'false', checking: false,
    progress: null, result: null, error: '', reminder: ''
  };
  const { subscribe, set } = writable(state);
  function lastAttempt() {
    const value = Number(read(lastKey) ?? NaN);
    return Number.isFinite(value) ? value : -Infinity;
  }

  let lastChecked = lastAttempt();
  let latest = read(versionKey) ?? '';
  let dismissed = read(dismissedKey);
  let request: AbortController | undefined;
  let disposed = false;

  function patch(change: Partial<UpdateState>) {
    if (disposed) return;
    state = { ...state, ...change };
    state.reminder = latest && latest !== dismissed && compareVersions(state.current, latest) === -1 ? latest : '';
    set(state);
  }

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
    const current = (version ?? '').trim().replace(/^v/, '');
    if (native || current === state.current) return;
    patch({ current, result: null, error: '' });
  }

  async function browserCheck(): Promise<UpdateCheck> {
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
      return githubUpdate(state.current, release);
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
    // Record attempts, including failed ones, so an offline hub cannot cause a retry loop.
    lastChecked = now;
    write(lastKey, String(now));
    patch({ checking: true, result: null, error: '' });
    try {
      const result = await (native ? native.checkForUpdate() : browserCheck());
      if (disposed) return;
      latest = result.status === 'available' ? result.version : '';
      write(versionKey, latest);
      patch({ current: result.current_version, result, checking: false });
    } catch {
      patch({ checking: false, error: checkError });
    }
  }

  function progress(event: UpdateProgress) {
    if (!state.progress) return;
    if (event.stage === 'error') patch({ progress: null, error: event.message });
    else patch({ progress: event });
  }

  async function install() {
    const update = state.result;
    if (disposed || !native || state.progress || state.checking || update?.status !== 'available' || !update.can_install) return;
    patch({ error: '', progress: { stage: 'downloading', downloaded_bytes: 0, total_bytes: null, percent: null } });
    try {
      await native.installUpdate(update.update_id);
    } catch (error) {
      progress({ stage: 'error', message: typeof error === 'string' ? error : 'Couldn’t install the update. Try again.' });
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
    destroy() { disposed = true; request?.abort(); }
  };
}

export type UpdateController = ReturnType<typeof createUpdates>;
