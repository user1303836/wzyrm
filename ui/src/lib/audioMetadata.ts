import type { Attachment, Item } from './types.ts';
import { matchedAttachments } from './tags.ts';
import { regionAttachment, type Region } from './pieces.ts';

export type MusicInfo = { bpm?: number; key?: string };
export type NamedRegion = Region & { id: string; name: string };
export type AudioRow = MusicInfo & { item: Item; file: Attachment; regions: NamedRegion[] };
export type Levels = { rms: number; peak: number };
export type Analysis = MusicInfo & Levels;

export function musicalKey(value: unknown): string | undefined {
  if (typeof value !== 'string') return;
  const m = value.trim().match(/^([a-g])([#b♭♯]?)\s*(m|major|maj|minor|min)?$/i);
  if (!m) return;
  const suffix = m[3] || '';
  const minor = suffix !== 'M' && /^(m|min|minor)$/i.test(suffix);
  return m[1].toUpperCase() + m[2].replace('♭', 'b').replace('♯', '#').toLowerCase() + (minor ? 'm' : '');
}

function tempo(value: unknown): number | undefined {
  if (typeof value !== 'string' && typeof value !== 'number') return;
  const n = Number(String(value).trim().replace(/\s*bpm$/i, ''));
  if (n >= 20 && n <= 400) return n;
}

export function filenameMusic(filename: string): MusicInfo {
  const stem = filename.replace(/\.[^.]+$/, '');
  const tokens = stem.split(/[\s_()[\]{}\-]+/).filter(Boolean);
  const explicit = stem.match(/(?:^|[\s_([\-])(?:(\d{2,3}(?:\.\d+)?)[ _-]*bpm|bpm[ _-]*(\d{2,3}(?:\.\d+)?))(?=$|[\s_)\]\-])/i);
  let bpm = tempo(explicit?.[1] ?? explicit?.[2]);
  let key: string | undefined;
  for (let i = 0; i < tokens.length; ++i) {
    const token = tokens[i];
    const prev = tokens[i - 1] || '';
    const namedKey = /^(?:[A-G][#b♭♯]?[mM]|[A-Ga-g][#b♭♯]?(?:[Mm]in(?:or)?|[Mm]aj(?:or)?))$/.test(token);
    if (namedKey || /^key$/i.test(prev) || (/^[A-G][#b♭♯]?$/.test(token) && /bpm$/i.test(prev))) {
      key = musicalKey(token);
      if (key && !bpm && /^\d{2,3}$/.test(prev) && +prev >= 50 && +prev <= 240) bpm = +prev;
      if (key) break;
    }
  }
  if (!bpm && /(?:^|[\s_-])(?:loop|break|beat)s?[\s_-]+\d{2,3}$/i.test(stem)) {
    const last = Number(tokens.at(-1));
    if (last >= 60 && last <= 220) bpm = last;
  }
  return { bpm, key };
}

export function musicInfo(file: Attachment, analysis?: MusicInfo): MusicInfo {
  const meta = file.metadata ?? {}, inferred = filenameMusic(file.filename);
  return {
    bpm: tempo(meta.bpm) ?? tempo(meta.TBPM) ?? inferred.bpm ?? analysis?.bpm,
    key: musicalKey(meta.key) ?? musicalKey(meta.TKEY) ?? musicalKey(meta.initialkey) ?? inferred.key ?? analysis?.key
  };
}

export function namedRegions(item: Item, file: Attachment): NamedRegion[] {
  const all = item.metadata?.audio_regions as Record<string, unknown> | undefined;
  const entries = all?.[file.id];
  if (!entries || typeof entries !== 'object') return [];
  const regions: NamedRegion[] = [];
  for (const [id, value] of Object.entries(entries)) {
    const region = value as NamedRegion;
    if (typeof region?.name !== 'string' || !region.name.trim() ||
        !Number.isSafeInteger(region.start_ms) || !Number.isSafeInteger(region.end_ms) ||
        region.start_ms < 0 || region.end_ms <= region.start_ms ||
        (file.duration_ms && region.start_ms >= file.duration_ms)) continue;
    regions.push({ id, name: region.name.trim().slice(0, 64), start_ms: region.start_ms, end_ms: region.end_ms });
  }
  return regions.sort((a, b) => a.start_ms - b.start_ms || a.name.localeCompare(b.name));
}

export function regionPatch(file: Attachment, id: string, value: (Region & { name: string }) | null) {
  return { audio_regions: { [file.id]: { [id]: value } } };
}

export function regionFile(file: Attachment, region: NamedRegion): Attachment {
  const slice = regionAttachment(file, region);
  const name = region.name.replace(/[\\/:*?"<>|\u0000-\u001f]/g, '_').replace(/^[. ]+|[. ]+$/g, '') || 'Region';
  const stem = file.filename.replace(/\.[^.]*$/, '');
  const ext = file.filename.match(/\.(wav|mp3|aiff?|flac|m4a|ogg)$/i)?.[1] ?? 'wav';
  return { ...slice, filename: stem + ' - ' + name + '.' + ext, mime_type: ext === 'wav' ? 'audio/wav' : file.mime_type };
}

export function audioRows(items: Item[], analyses: Record<string, Analysis> = {}): AudioRow[] {
  return items.flatMap(item => matchedAttachments(item).filter(file => file.kind === 'audio').map(file => ({
    item, file, regions: namedRegions(item, file), ...musicInfo(file, analyses[file.id])
  })));
}

export function filterRows(rows: AudioRow[], search: string, min?: number, max?: number, key = '') {
  const words = search.trim().toLowerCase().split(/\s+/).filter(Boolean);
  return rows.filter(row => {
    if (min && (!row.bpm || row.bpm < min) || max && (!row.bpm || row.bpm > max) || key && key !== row.key) return false;
    if (!words.length) return true;
    const { item, file } = row;
    const text = [file.filename, item.body, '#' + item.channel_slug, row.key, row.bpm,
      ...row.regions.map(r => r.name), ...[...item.tags ?? [], ...file.tags ?? []].map(t => t.name)].join(' ').toLowerCase();
    return words.every(word => text.includes(word));
  });
}

export function measureLevels(left: Float32Array, right?: Float32Array): Levels {
  let energy = 0, peak = 0;
  for (let i = 0; i < left.length; i++) {
    const l = left[i], r = right ? right[i] : l;
    energy += l * l + r * r;
    peak = Math.max(peak, Math.abs(l), Math.abs(r));
  }
  return { rms: Math.sqrt(energy / Math.max(1, left.length * 2)), peak };
}

export function loudnessGain({ rms, peak }: Levels, targetDb = -14): number {
  if (!(rms > 1e-8 && peak > 0)) return 1;
  return Math.min(10 ** (targetDb / 20) / rms, 0.98 / peak);
}
