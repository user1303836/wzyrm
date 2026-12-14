export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let val = bytes;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx++;
  }
  return `${val < 10 && idx > 0 ? val.toFixed(1) : Math.round(val)} ${units[idx]}`;
}

export function formatDuration(ms?: number): string {
  if (!ms || ms <= 0) return '0:00';
  const totalSec = Math.round(ms / 1000);
  const h = Math.floor(totalSec / 3600);
  const m = Math.floor((totalSec % 3600) / 60);
  const s = totalSec % 60;
  if (h > 0) {
    return `${h}:${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
  }
  return `${m}:${String(s).padStart(2, '0')}`;
}

export function formatDurationPrecise(ms: number): string {
  const clamped = Math.max(0, ms);
  const totalSec = clamped / 1000;
  const m = Math.floor(totalSec / 60);
  const s = Math.floor(totalSec % 60);
  const d = Math.floor((clamped % 1000) / 100);
  return `${m}:${String(s).padStart(2, '0')}.${d}`;
}

export function makeSliceFilename(filename: string): string {
  const idx = filename.lastIndexOf('.');
  if (idx <= 0 || idx === filename.length - 1) return `${filename}_slice.wav`;
  return `${filename.slice(0, idx)}_slice${filename.slice(idx)}`;
}

export function formatAudioChannels(ch?: number): string {
  if (!ch || ch <= 0) return '';
  if (ch === 1) return 'Mono';
  if (ch === 2) return 'Stereo';
  return `${ch}ch`;
}

function dateFormatter(options: Intl.DateTimeFormatOptions) {
  let formatter: Intl.DateTimeFormat | undefined;
  return (date: Date) => {
    if (Number.isNaN(date.getTime())) return date.toString();
    if (!formatter) {
      formatter = new Intl.DateTimeFormat([], options);
      // Share a formatter within a render without pinning the OS time zone for the whole session.
      queueMicrotask(() => { formatter = undefined; });
    }
    return formatter.format(date);
  };
}

const shortTime = dateFormatter({ hour: '2-digit', minute: '2-digit' });
const shortDate = dateFormatter({ month: 'short', day: 'numeric' });
const weekdayDate = dateFormatter({ weekday: 'short', month: 'short', day: 'numeric' });
const weekdayYearDate = dateFormatter({ weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' });

export function formatTimeShort(iso: string): string {
  return shortTime(new Date(iso));
}

export function formatRelativeDate(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
  if (diffSec < 60) return 'just now';
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)}m ago`;
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)}h ago`;
  if (diffSec < 86400 * 7) return `${Math.floor(diffSec / 86400)}d ago`;
  return shortDate(d);
}

export function fileExtension(filename: string): string {
  const idx = filename.lastIndexOf('.');
  if (idx <= 0 || idx === filename.length - 1) return 'FILE';
  return filename.slice(idx + 1).toUpperCase().slice(0, 5);
}

export function formatDateDivider(iso: string): string {
  const d = new Date(iso);
  const today = new Date();
  const day = d.toDateString();
  if (day === today.toDateString()) return 'Today';
  const yesterday = new Date(today);
  yesterday.setDate(today.getDate() - 1);
  if (day === yesterday.toDateString()) return 'Yesterday';
  return d.getFullYear() === today.getFullYear() ? weekdayDate(d) : weekdayYearDate(d);
}

export function formatTTL(seconds?: number | null): string {
  if (!seconds || seconds <= 0) return '';
  const days = Math.round(seconds / 86400);
  if (days >= 1) return `${days}d`;
  const hrs = Math.round(seconds / 3600);
  return `${hrs}h`;
}

export interface TextSegment {
  kind: 'text' | 'url' | 'tag' | 'code';
  value: string;
}

const TOKEN_RE = /(`[^`]+`|https?:\/\/[^\s<>()]+|(?:^|[\s,(])#[a-zA-Z][a-zA-Z0-9_-]{1,39}\b)/g;

export function parseBodySegments(body: string): TextSegment[] {
  if (!body) return [];
  const segs: TextSegment[] = [];
  let last = 0;

  for (const m of body.matchAll(TOKEN_RE)) {
    const idx = m.index ?? 0;
    const raw = m[0];
    if (idx > last) {
      segs.push({ kind: 'text', value: body.slice(last, idx) });
    }
    if (raw.startsWith('`') && raw.endsWith('`')) {
      segs.push({ kind: 'code', value: raw.slice(1, -1) });
    } else if (raw.startsWith('http://') || raw.startsWith('https://')) {
      const cleaned = raw.replace(/[.,;:!?)\]'"]+$/, '');
      const trail = raw.slice(cleaned.length);
      segs.push({ kind: 'url', value: cleaned });
      if (trail) segs.push({ kind: 'text', value: trail });
    } else {
      const hashIdx = raw.indexOf('#');
      if (hashIdx > 0) {
        segs.push({ kind: 'text', value: raw.slice(0, hashIdx) });
      }
      segs.push({ kind: 'tag', value: raw.slice(hashIdx + 1) });
    }
    last = idx + raw.length;
  }
  if (last < body.length) {
    segs.push({ kind: 'text', value: body.slice(last) });
  }
  return segs;
}

export function detectDefaultDevice(): string {
  try {
    const saved = localStorage.getItem('wzyrm_device');
    if (saved) return saved;
  } catch {}
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent || '' : '';
  if (/Android/i.test(ua)) return 'android';
  if (/iPhone|iPad/i.test(ua)) return 'ios';
  if (/Macintosh|Mac OS/i.test(ua)) return 'mac';
  if (/Windows/i.test(ua)) return 'win';
  if (/Linux/i.test(ua)) return 'linux';
  return 'web';
}
