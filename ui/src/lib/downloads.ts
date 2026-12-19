import type { HubRuntimeStatus, MediaDownloaderStatus, ServerInfo, WSEvent } from './types';

export type DownloadStatus = 'preparing' | 'downloading' | 'failed';

export interface DownloadState {
  url?: string;
  platform?: string;
  platformLabel: string;
  status: DownloadStatus;
  error?: string;
  retryable?: boolean;
}

export interface MediaToolsSummary {
  ready: boolean | null;
  installing: boolean;
  passiveInstalling: boolean;
  needsSetup: boolean;
  canUpdate: boolean;
  statusLabel: string;
  detailsTooltip: string;
}

const FORMAT_OR_EXTRACT_RE =
  /requested format is not available|--list-formats|signature (?:extraction|solving)|n challenge|challenge solv|\b(?:js|javascript) runtime\b|ejs:|only images are available|no video formats found|unable to extract/i;
const NETWORK_RE =
  /no such host|temporary failure in name resolution|network is unreachable|connection refused|connection reset|dial tcp|i\/o timeout|context deadline exceeded|tls:|x509:|\beof\b|unable to download webpage|failed to resolve|err_internet_disconnected|network error|failed to fetch|load failed|getaddrinfo|offline/i;
const RATE_LIMIT_RE = /429|too many requests|rate limit|not a bot|confirm you.?re not a bot/i;
const UNAVAILABLE_RE =
  /video unavailable|private video|this video is unavailable|members[- ]only|age[- ]restricted|confirm your age|sign in to view|login required|account suspended|tweet.*deleted|post.*unavailable|not available in your country|\bhttp(?:\s+error)?\s*40[34]\b/i;
const TOO_LARGE_RE = /exceeds?\s+max|too large|file size limit|max[_ ]download/i;
const TOOL_ERROR_RE =
  /\b(yt-dlp|ytdlp|ffmpeg|ffprobe|deno|quickjs)\b|executable file not found|\bexec:|exit status \d+/i;
const SERVER_5XX_RE = /\bhttp\s*(?:error\s*)?5\d\d\b|\bstatus\s*5\d\d\b/i;
const RAW_TECHNICAL_RE = /--[a-z0-9-]+|\btraceback\b|^\s*error:\s|https?:\/\/\S+|\[[a-z0-9_+-]+\]\s+\S+:/i;

export function isDownloadInFlight(state?: DownloadState | null): boolean {
  return state?.status === 'preparing' || state?.status === 'downloading';
}

export function sanitizeDownloadError(raw?: string | null, platformLabel?: string): string {
  const cleaned = (raw ?? '').replace(/\s+/g, ' ').trim();
  if (!cleaned) {
    return platformLabel && platformLabel !== 'media'
      ? `Couldn’t save media from ${platformLabel}. Try again.`
      : 'Couldn’t save this media. Try again.';
  }
  if (FORMAT_OR_EXTRACT_RE.test(cleaned)) {
    return 'Couldn’t save this video right now. Try again in a moment.';
  }
  if (NETWORK_RE.test(cleaned)) {
    return 'Couldn’t connect to save this media. Check your internet connection and try again.';
  }
  if (RATE_LIMIT_RE.test(cleaned)) {
    return 'This site temporarily limited downloads. Try again in a moment.';
  }
  if (UNAVAILABLE_RE.test(cleaned)) {
    return 'This media is private or unavailable.';
  }
  if (TOO_LARGE_RE.test(cleaned)) {
    return 'This file is larger than your download size limit.';
  }
  if (TOOL_ERROR_RE.test(cleaned)) {
    return 'Media saving setup couldn’t finish. Check your connection and try again.';
  }
  if (SERVER_5XX_RE.test(cleaned)) {
    return 'This site is temporarily unavailable. Try again in a moment.';
  }
  if (RAW_TECHNICAL_RE.test(cleaned)) {
    return 'Couldn’t save this media right now. Try again in a moment.';
  }
  return cleaned.length > 180 ? `${cleaned.slice(0, 177).trimEnd()}…` : cleaned;
}

export function sanitizeSetupError(raw?: string | null): string {
  const cleaned = (raw ?? '').replace(/\s+/g, ' ').trim();
  if (!cleaned) {
    return 'Media saving setup couldn’t finish. Check your connection and try again.';
  }
  if (NETWORK_RE.test(cleaned)) {
    return 'Couldn’t connect to finish setup. Check your internet connection and try again.';
  }
  if (TOOL_ERROR_RE.test(cleaned) || SERVER_5XX_RE.test(cleaned) || RAW_TECHNICAL_RE.test(cleaned)) {
    return 'Media saving setup couldn’t finish right now. Try again in a moment.';
  }
  return cleaned.length > 180 ? `${cleaned.slice(0, 177).trimEnd()}…` : cleaned;
}

export function downloadStatusLabel(state: DownloadState): string {
  if (state.status === 'preparing') {
    return 'Preparing media saving…';
  }
  if (state.status === 'downloading') {
    if (state.platform === 'arena' || state.platformLabel === 'Are.na') {
      return 'Archiving Are.na…';
    }
    if (state.platform === 'youtube' || state.platformLabel === 'YouTube') {
      return 'Saving YouTube video…';
    }
    if (state.platformLabel && state.platformLabel !== 'media') {
      return `Saving from ${state.platformLabel}…`;
    }
    return 'Saving media…';
  }
  return sanitizeDownloadError(state.error, state.platformLabel);
}

export function legacyMissingToolNotice(payload?: {
  platform?: string;
  platform_label?: string;
}): { message: string; actionLabel: string } {
  const label = payload?.platform_label || payload?.platform || '';
  return {
    message: label
      ? `Set up media saving to save ${label} links automatically`
      : 'Set up media saving to save links automatically',
    actionLabel: 'Set up media saving'
  };
}

export function retryDownloadState(
  prev: DownloadState | null | undefined,
  hub: HubRuntimeStatus | null | undefined,
  isArena: boolean
): DownloadState {
  const platformLabel = prev?.platformLabel || (isArena ? 'Are.na' : 'media');
  const needsPrep = !isArena && (hub?.media_tools_ready === false || hub?.media_tools_installing === true);
  return {
    ...(prev?.platform ? { platform: prev.platform } : isArena ? { platform: 'arena' } : {}),
    platformLabel,
    status: needsPrep ? 'preparing' : 'downloading'
  };
}

export function summarizeMediaTools(
  hub?: HubRuntimeStatus | null,
  serverInfo?: ServerInfo | null,
  media?: MediaDownloaderStatus | null,
  installingLocal = false
): MediaToolsSummary {
  const ytdlpReady = media?.ytdlp_enabled ?? hub?.ytdlp_enabled ?? serverInfo?.ytdlp_enabled ?? null;
  const ffmpegReady = hub?.ffmpeg_enabled ?? serverInfo?.ffmpeg_enabled ?? null;
  const jsReady = typeof hub?.js_runtime_enabled === 'boolean' ? hub.js_runtime_enabled : null;
  const passiveInstalling = Boolean(hub?.media_tools_installing || hub?.ytdlp_installing || hub?.ffmpeg_installing);
  const installing = Boolean(installingLocal || passiveInstalling);
  const ready = typeof hub?.media_tools_ready === 'boolean' ? hub.media_tools_ready : ytdlpReady;
  const needsSetup = !installing && ready === false;
  const canUpdate = ready === true && Boolean(hub?.ytdlp_managed);

  let statusLabel = '';
  if (installing) {
    statusLabel = installingLocal && ready === true ? 'Updating…' : 'Setting up automatically…';
  } else if (ready === true) {
    statusLabel = 'Ready';
  } else if (ready === false) {
    statusLabel = 'Setup needed';
  }

  const parts: string[] = [];
  if (ytdlpReady !== null) {
    const ver = hub?.ytdlp_version?.trim();
    const suffix = ytdlpReady ? (hub?.ytdlp_managed === false ? ' (system)' : '') : '';
    parts.push(`yt-dlp ${ytdlpReady ? `${ver || 'ready'}${suffix}` : 'missing'}`);
  }
  if (ffmpegReady !== null) {
    parts.push(`ffmpeg ${ffmpegReady ? 'ready' : 'missing'}`);
  }
  if (jsReady !== null) {
    const jsName = hub?.js_runtime_name?.trim() || 'js runtime';
    parts.push(jsReady ? `${jsName} ready` : 'js runtime missing');
  }

  return {
    ready,
    installing,
    passiveInstalling,
    needsSetup,
    canUpdate,
    statusLabel,
    detailsTooltip: parts.join(' · ')
  };
}

export function updateDownloads(downloads: Record<string, DownloadState[]>, ev: WSEvent) {
  const p: {
    item_id?: string;
    platform?: string;
    platform_label?: string;
    url?: string;
    phase?: string;
    status?: string;
    error?: string;
    retryable?: boolean;
  } = ev.payload ?? {};
  const id = p.item_id || ev.item_id;
  if (!id) return;

  // Older hubs send item-wide completions without a URL.
  const next = (downloads[id] ?? []).filter(d => d.url && p.url && d.url !== p.url);
  const platformLabel = p.platform_label || p.platform || 'media';
  if (ev.type === 'xdl.started') {
    const status: DownloadStatus = p.phase === 'preparing' ? 'preparing' : 'downloading';
    next.unshift({
      url: p.url,
      ...(p.platform ? { platform: p.platform } : {}),
      platformLabel,
      status
    });
  } else if (ev.type === 'xdl.finished' && p.status === 'failed') {
    next.push({
      url: p.url,
      ...(p.platform ? { platform: p.platform } : {}),
      platformLabel,
      status: 'failed',
      error: sanitizeDownloadError(p.error, platformLabel),
      retryable: p.retryable !== false
    });
  }
  if (next.length) downloads[id] = next;
  else delete downloads[id];
}
