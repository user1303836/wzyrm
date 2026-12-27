import { musicInfo, namedRegions, type MusicInfo } from './audioMetadata.ts';
import { channelLabel } from './channels.ts';
import { fileExtension } from './filesView.ts';
import type { LibraryPage, LibraryQuery } from './library.ts';
import { matchingAttachments } from './quickFind.ts';
import { matchedAttachments } from './tags.ts';
import type { Attachment, Item } from './types';
import { matchesType } from './workspace.ts';

type Match = MusicInfo & { item: Item; file: Attachment; extension: string };
const natural = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

function order(sort: string) {
  const [column, direction] = sort.split('_');
  const sign = direction === 'asc' ? 1 : -1;
  function value({ item, file, extension, bpm, key }: Match) {
    switch (column) {
      case 'name': return file.filename;
      case 'size': return file.size_bytes;
      case 'channel': return channelLabel(item.channel_slug);
      case 'type': return extension || file.metadata?.friendly_type || 'file';
      case 'bpm': return bpm;
      case 'key': return key;
      default: return Date.parse(file.created_at || item.created_at) || 0;
    }
  }
  return (a: Match, b: Match) => {
    const left = value(a), right = value(b);
    if ((left == null) !== (right == null)) return left == null ? 1 : -1;
    const compared = typeof left === 'number' && typeof right === 'number'
      ? left - right : natural.compare(String(left), String(right));
    return compared * sign || (column === 'date' ? 1 : sign) * a.file.id.localeCompare(b.file.id);
  };
}

function add(counts: Map<string, number>, name: string) {
  counts.set(name, (counts.get(name) ?? 0) + 1);
}

export function legacyLibrary(items: Item[], query: LibraryQuery) {
  const { scope, lens } = query;
  const audio = lens === 'audio';
  const after = scope.after ? Date.parse(scope.after) : -Infinity;
  const before = scope.before ? Date.parse(scope.before) : Infinity;
  const filename = query.filename?.trim().normalize('NFC').toLowerCase();
  const words = query.text?.normalize('NFC').toLowerCase().split(/\s+/).filter(Boolean) ?? [];
  const channels = new Map<string, number>(), keys = new Map<string, number>(), extensions = new Map<string, number>();
  const matches: Match[] = [];
  let total = 0;
  for (const item of items) {
    const posted = Date.parse(item.created_at);
    if (item.deleted_at || posted < after || posted > before) continue;
    const files = !audio && scope.search && !item.matched_attachment_ids?.length
      ? matchingAttachments(item, scope.search) : matchedAttachments(item);
    for (const file of files) {
      if (audio && file.kind !== 'audio') continue;
      if (scope.kind !== 'all' && !matchesType({ ...item, attachments: [file] }, scope.kind)) continue;
      const extension = fileExtension(file.filename);
      if (!audio) {
        if (filename && !file.filename.normalize('NFC').toLowerCase().includes(filename)) continue;
        total++;
        add(extensions, extension);
        if (query.extension == null || query.extension === extension) matches.push({ item, file, extension });
        continue;
      }
      const tags = [...file.tags ?? [], ...item.tags ?? []].map(tag => tag.name);
      const { bpm, key } = musicInfo(file, query.estimates?.[file.id], tags);
      if (query.minimum != null && (bpm == null || bpm < query.minimum)) continue;
      if (query.maximum != null && (bpm == null || bpm > query.maximum)) continue;
      const slug = item.channel_slug ?? '';
      if (words.length) {
        const text = [file.filename, item.body, file.extracted_text, '#' + slug, key, bpm, ...tags,
          ...namedRegions(item, file).map(r => r.name),
          ...Object.values(file.metadata ?? {}).filter(v => typeof v === 'string' || typeof v === 'number')
        ].join(' ').normalize('NFC').toLowerCase();
        if (!words.every(word => text.includes(word))) continue;
      }
      total++;
      const inChannel = !query.channel || query.channel === slug || query.channel === item.channel_id;
      const inKey = !query.key || query.key === key;
      if (inKey && slug) add(channels, slug);
      if (inChannel && key) add(keys, key);
      if (inKey && inChannel) matches.push({ item, file, extension, bpm, key });
    }
  }
  matches.sort(order(query.sort));
  const facets = audio
    ? { channels: Object.fromEntries(channels), keys: Object.fromEntries(keys) }
    : { extensions: Object.fromEntries(extensions) };
  return (offset: number, limit: number): LibraryPage => {
    const page = matches.slice(offset, offset + limit);
    return {
      rows: page.map(({ file, bpm, key }) => ({ attachment_id: file.id, ...(bpm && { bpm }), ...(key && { key }) })),
      items: [...new Map(page.map(({ item }) => [item.id, item])).values()],
      total_count: matches.length, total_files: total, has_more: offset + page.length < matches.length,
      ...facets
    };
  };
}
