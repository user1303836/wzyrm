import { localDayEndISO, localDayStartISO, shiftDays, shiftMonths, toLocalYMD } from './dateFilter.ts';
import type { UsageAction } from './types';

export const colorNames = ['red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink', 'brown', 'black', 'white', 'gray'];
export const orientations = ['portrait', 'landscape', 'square'];
export const formats = ['png', 'jpg', 'webp', 'gif', 'wav', 'mp3', 'flac', 'mp4', 'mov', 'pdf', 'zip'];
export const datePresets = ['today', 'yesterday', 'last-week', 'this-week', 'last-month', 'this-month',
  'last-winter', 'last-spring', 'last-summer', 'last-fall'];
export const typeLabels: Record<string, string> = {
  image: 'Images', audio: 'Audio', video: 'Videos', link: 'Links', file: 'Files',
  media: 'Media', note: 'Notes', document: 'Documents', tab_dump: 'Tab dumps'
};
export const usageLabels: Record<UsageAction, string> = {
  drag: 'Dragged', copy: 'Copied', download: 'Saved', share: 'Shared', open_with: 'Opened'
};
const typeAliases: Record<string, string> = {
  img: 'image', images: 'image', pic: 'image', photo: 'image', photos: 'image',
  vid: 'video', videos: 'video', sound: 'audio', music: 'audio', wav: 'audio', mp3: 'audio',
  doc: 'document', docs: 'document', pdf: 'document', files: 'file', notes: 'note', text: 'note',
  links: 'link', url: 'link', urls: 'link', tabdump: 'tab_dump', 'tab-dump': 'tab_dump',
  dump: 'tab_dump', dumps: 'tab_dump', tab_dumps: 'tab_dump'
};
const aliases: Record<string, string> = {
  has: 'type', channel: 'in', site: 'domain', extension: 'ext', aspect: 'orient', orientation: 'orient', colour: 'color'
};
export type FilterKind = 'type' | 'after' | 'before' | 'date' | 'in' | 'tag' | 'ext' | 'domain' |
  'device' | 'from' | 'pinned' | 'color' | 'orient' | 'is' | 'duration' | 'url' | 'used' | 'action';
export interface SearchFilter {
  kind: FilterKind;
  value: string;
  label: string;
  raw: string;
  query: string;
  natural: boolean;
}
export interface ParsedSearch {
  filters: SearchFilter[];
  text: string;
  query: string;
}

export function capitalize(s: string) {
  return s.slice(0, 1).toUpperCase() + s.slice(1);
}

export function normalizePageUrl(raw: string, allowBareHost = false): string | null {
  if (allowBareHost && /^[^/:?#]+\.[^/:?#]+/.test(raw)) raw = 'https://' + raw;
  if (!/^https?:\/\/[^/\s]/i.test(raw) || /[\s"<>\\]/.test(raw)) return null;
  try {
    const url = new URL(raw);
    if (url.username || url.password) return null;
    for (const name of [...url.searchParams.keys()]) {
      if (/^(?:utm_.*|fbclid|gclid|ref|s|t)$/i.test(name)) url.searchParams.delete(name);
    }
    url.searchParams.sort();
    return url.host.replace(/^www\./, '') + url.pathname.replace(/\/+$/, '') + url.search;
  } catch {
    return null;
  }
}

export function dateLabel(value: string) {
  return value === 'last-week' ? 'Last 7 days' : capitalize(value.replace('-', ' '));
}

function localRange(value: string, now: Date) {
  const today = toLocalYMD(now);
  const month = today.slice(0, 7) + '-01';
  let start = today, end = today;
  switch (value) {
    case 'today': break;
    case 'yesterday': start = end = shiftDays(today, -1); break;
    case 'last-week': start = shiftDays(today, -6); break;
    case 'this-week': start = shiftDays(today, -(now.getDay() + 6) % 7); break;
    case 'this-month': start = month; break;
    case 'last-month': start = shiftMonths(month, -1); end = shiftDays(month, -1); break;
    default: {
      const season = ['last-spring', 'last-summer', 'last-fall', 'last-winter'].indexOf(value);
      if (season < 0) return '';
      start = toLocalYMD(new Date(now.getFullYear(), 2 + 3 * season, 1));
      while (shiftMonths(start, 3) > today) start = shiftMonths(start, -12);
      end = shiftDays(shiftMonths(start, 3), -1);
    }
  }
  return `after:${localDayStartISO(start)} before:${localDayEndISO(end)}`;
}

function validDate(value: string) {
  const relative = /^([1-9]\d*)([hdw])$/.exec(value.toLowerCase());
  if (relative) {
    const hours = relative[2] === 'h' ? 1 : relative[2] === 'd' ? 24 : 168;
    return Number(relative[1]) * hours * 3_600_000_000_000 < 2 ** 63;
  }
  return /^(?:today|yesterday|\d{4}(?:-(?:0[1-9]|1[0-2]))?)$/i.test(value) ||
    Boolean(localDayStartISO(value)) || (/^\d{4}-\d\d-\d\dT/i.test(value) && Number.isFinite(Date.parse(value)));
}

function filterQuery(kind: string, value: string, raw: string, now: Date) {
  if (kind === 'date') {
    const range = localRange(value, now);
    if (range) return range;
    if (localDayStartISO(value)) return `after:${localDayStartISO(value)} before:${localDayEndISO(value)}`;
  }
  if (kind === 'after' && localDayStartISO(value)) return 'after:' + localDayStartISO(value);
  if (kind === 'before' && localDayEndISO(value)) return 'before:' + localDayEndISO(value);
  return raw;
}

const seconds = /^(s|secs?|seconds?)$/i;
const minutes = /^(m|mins?|minutes?)$/i;

export function durationParts(value: string) {
  const m = /^(>=?|<=?|=)?(\d+(?:\.\d+)?)(ms|s|secs?|seconds?|m|mins?|minutes?|h|hours?)?$/i.exec(value);
  if (!m) return null;
  const unit = !m[3] || seconds.test(m[3]) ? 's' : minutes.test(m[3]) ? 'm' : m[3] === 'ms' ? 'ms' : 'h';
  return { operator: m[1] ?? '=', number: m[2], unit };
}

function describe(kind: string, value: string): string | null {
  switch (kind) {
    case 'type': return Object.hasOwn(typeLabels, value) ? typeLabels[value] : null;
    case 'in': return 'In #' + value;
    case 'tag': return 'Tag ' + value;
    case 'device': case 'from': return 'From ' + value;
    case 'ext': return '.' + value;
    case 'domain': return value === 'youtube.com,youtu.be' ? 'YouTube' : value;
    case 'url': return normalizePageUrl(value, true);
    case 'used': {
      if (value === 'true') return 'Recently used';
      const days = /^([1-9]\d{0,2})d$/.exec(value)?.[1];
      return days ? `Used in last ${days} ${days === '1' ? 'day' : 'days'}` : null;
    }
    case 'action': return Object.hasOwn(usageLabels, value) ? usageLabels[value as UsageAction] : null;
    case 'pinned': return /^(true|1|yes)$/.test(value) ? 'Pinned' : /^(false|0|no)$/.test(value) ? 'Unpinned' : null;
    case 'is': return value === 'screenshot' ? 'Screenshot' : null;
    case 'color': return colorNames.includes(value) || /^#(?:[\da-f]{3}|[\da-f]{6})$/.test(value) ? capitalize(value) : null;
    case 'orient': return orientations.includes(value) ? capitalize(value) : null;
    case 'date':
      if (datePresets.includes(value)) return dateLabel(value);
      return validDate(value) ? (/^\d+[hdw]$/.test(value) ? 'Last ' + value : 'On ' + value) : null;
    case 'after': case 'before': return validDate(value) ? capitalize(kind) + ' ' + value : null;
    case 'duration': {
      const parts = durationParts(value);
      if (!parts) return null;
      const time = parts.number + ' ' + (parts.unit === 'm' ? 'min' : parts.unit === 's' ? 'sec' : parts.unit);
      switch (parts.operator) {
        case '>=': return time + ' or more';
        case '<=': return time + ' or less';
        case '>': return 'Over ' + time;
        case '<': return 'Under ' + time;
        default: return time;
      }
    }
    default: return null;
  }
}

function parseToken(token: string, now: Date): SearchFilter[] {
  if (token === '#_') return []; // Keep the Scratchpad alias available to channel search.
  const match = /^(?:#|([a-z]+):)(.+)$/i.exec(token);
  if (!match) return [];
  const key = match[1]?.toLowerCase() ?? 'tag';
  let kind = Object.hasOwn(aliases, key) ? aliases[key] : key;
  if (match[2].startsWith('"') && !match[2].endsWith('"')) return [];
  const value = match[2].replace(/^["']|["']$/g, '').trim();
  if (kind === 'used' && Object.hasOwn(usageLabels, value.toLowerCase())) kind = 'action';
  const csv = ['type', 'in', 'tag', 'ext', 'domain'].includes(kind) && value !== 'youtube.com,youtu.be';
  const parts = csv ? value.split(',') : [value];
  const out: SearchFilter[] = [];
  for (const part of parts) {
    let v = part.trim();
    if (!['device', 'from', 'date', 'before', 'after', 'url'].includes(kind)) v = v.toLowerCase();
    if (kind === 'type' && Object.hasOwn(typeAliases, v)) v = typeAliases[v];
    if (kind === 'tag' || kind === 'in') v = v.replace(/^#/, '');
    if (kind === 'ext') v = v.replace(/^\./, '');
    const label = describe(kind, v);
    if (!label || !v) return [];
    const raw = parts.length === 1 ? token : `${kind}:${v}`;
    const query = filterQuery(kind, v, raw, now);
    out.push({ kind: kind as FilterKind, value: v, label, raw, query, natural: false });
  }
  return out;
}

function phrase(words: string[], i: number): [string, number] | null {
  const a = words[i], b = words[i + 1], c = words[i + 2];
  if (datePresets.includes(a + '-' + b)) return ['date:' + a + '-' + b, 2];
  if (a === 'today' || a === 'yesterday') return ['date:' + a, 1];
  if (a === 'from' && /^(?:phone|iphone|android|mac|laptop|desktop|s\d{2})$/.test(b)) return ['device:' + b, 2];
  if ((a === 'over' || a === 'under') && b) {
    const part = /^(\d+(?:\.\d+)?)([a-z]*)$/.exec(b);
    const unit = part?.[2] || c;
    if (part && (minutes.test(unit) || seconds.test(unit))) {
      return [`duration:${a === 'over' ? '>=' : '<'}${part[1]}${minutes.test(unit) ? 'm' : 's'}`, part[2] ? 2 : 3];
    }
  }
  if (a === 'youtube') return ['domain:youtube.com,youtu.be', 1];
  if (a === 'screenshot' || a === 'screenshots') return ['is:screenshot', 1];
  if (colorNames.includes(a)) return ['color:' + a, 1];
  if (orientations.includes(a)) return ['orient:' + a, 1];
  if (formats.includes(a.replace(/^\./, ''))) return ['ext:' + a.replace(/^\./, ''), 1];
  if (/^(images?|photos?|audio|videos?|links|files|notes)$/.test(a)) return ['type:' + (typeAliases[a] ?? a), 1];
  return null;
}

export function parseSearchFilters(raw: string, now = new Date(), literal = false): ParsedSearch {
  const tokens = raw.match(/(?:[^"\s]|"[^"]*"?)+/g) ?? [];
  const words = literal ? null : tokens.map(t => t.toLowerCase());
  const filters: SearchFilter[] = [];
  const free: string[] = [];
  for (let i = 0; i < tokens.length; i++) {
    const natural = words && phrase(words, i);
    if (natural) {
      const [query, size] = natural;
      const [filter] = parseToken(query, now);
      filters.push({ ...filter, raw: tokens.slice(i, i + size).join(' '), natural: true });
      i += size - 1;
    } else {
      const parsed = parseToken(tokens[i], now);
      if (parsed.length) filters.push(...parsed);
      else free.push(tokens[i]);
    }
  }
  const text = free.join(' ') + (free.length && /\s$/.test(raw) ? ' ' : '');
  return { filters, text, query: [...filters.map(f => f.query), text.trim()].filter(Boolean).join(' ') };
}

export function editSearch(search: ParsedSearch, index: number, token = '') {
  const parts = search.filters.map(f => f.raw);
  parts.splice(index, 1, token);
  const prefix = parts.filter(Boolean).join(' ');
  return (prefix ? prefix + ' ' : '') + search.text;
}

// Preserve the original order for literal search and let "blue" grow into "bluebird".
export function updateSearchText(raw: string, search: ParsedSearch, next: string, inserted: string | null) {
  if (inserted && next === search.text + inserted && (inserted.length === 1 || !raw || /\s$/.test(raw))) {
    return raw + inserted;
  }
  const prefix = search.filters.map(f => f.raw).join(' ');
  return (prefix ? prefix + ' ' : '') + next;
}

export type FilterPanel = 'Type' | 'When' | 'Where' | 'Device' | 'Color' | 'Format' | 'More';

export const panelFor: Record<FilterKind, FilterPanel> = {
  type: 'Type', after: 'When', before: 'When', date: 'When', in: 'Where', tag: 'Where',
  device: 'Device', from: 'Device', color: 'Color', orient: 'Format', is: 'Format', ext: 'Format',
  domain: 'More', duration: 'More', pinned: 'More', url: 'More', used: 'More', action: 'More'
};

export function toggleFilter(search: ParsedSearch, token: string, edit = -1) {
  const [next] = parseSearchFilters(token).filters;
  if (!next) return null;
  if (edit >= 0) return editSearch(search, edit, token);
  const same = search.filters.findIndex(f => f.kind === next.kind && f.value === next.value);
  if (same !== -1) return editSearch(search, same);
  const multi = ['type', 'tag', 'ext', 'in', 'domain'].includes(next.kind);
  const index = multi ? -1 : search.filters.findIndex(f => f.kind === next.kind);
  return editSearch(search, index < 0 ? search.filters.length : index, token);
}
