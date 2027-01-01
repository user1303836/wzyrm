import type { Attachment, Item } from './types.ts';
import type { SamplerPatch } from './sampler/types.ts';

export type Crop = { x: number; y: number; w: number; h: number };
export type Point = { x: number; y: number };
export type Region = { start_ms: number; end_ms: number };

type MediaSource = { source_item_id: string; source_attachment_id: string; source_filename: string };
export type MediaPiece = MediaSource & (
  | { derived_kind: 'image_crop'; crop: Crop }
  | { derived_kind: 'video_frame'; timestamp_ms: number }
  | ({ derived_kind: 'audio_loop' } & Region)
  | { derived_kind: 'audio_edit'; patch: SamplerPatch }
  | ({ derived_kind: 'video_clip' } & Region)
);
export type Quote = {
  derived_kind: 'article_quote'; source_item_id: string; source_url: string;
  source_title: string; quote: string; quote_offset?: number;
};
export type TabCollection = { derived_kind: 'tab_collection'; source_item_id: string; tab_ids: string[] };
export type Piece = MediaPiece | Quote | TabCollection;

export function quoteBody(piece: Quote) {
  return `${piece.quote.split('\n').map(line => `> ${line}`).join('\n')}\n\n— ${piece.source_title}\n${piece.source_url}`;
}

export function mediaSource(file: Attachment): MediaSource {
  return { source_item_id: file.item_id, source_attachment_id: file.id, source_filename: file.filename };
}

function millis(n: unknown): n is number {
  return typeof n === 'number' && Number.isSafeInteger(n) && n >= 0;
}

export function provenance(item: Item): Piece | null {
  const p = item.metadata as Piece | undefined;
  if (!p || typeof p.source_item_id !== 'string' || !p.source_item_id) return null;
  if (p.derived_kind === 'article_quote') {
    return typeof p.quote === 'string' && p.quote && typeof p.source_title === 'string' &&
      typeof p.source_url === 'string' ? p : null;
  }
  if (p.derived_kind === 'tab_collection') {
    return Array.isArray(p.tab_ids) && p.tab_ids.length && p.tab_ids.every((id) => typeof id === 'string') ? p : null;
  }
  if (typeof p.source_attachment_id !== 'string' || !p.source_attachment_id || typeof p.source_filename !== 'string') return null;
  switch (p.derived_kind) {
    case 'audio_edit': return p.patch && Number.isFinite(p.patch.startSec) && p.patch.endSec > p.patch.startSec ? p : null;
    case 'video_frame': return millis(p.timestamp_ms) ? p : null;
    case 'audio_loop':
    case 'video_clip': return millis(p.start_ms) && millis(p.end_ms) && p.end_ms > p.start_ms ? p : null;
    case 'image_crop': {
      const c = p.crop;
      return c && [c.x, c.y, c.w, c.h].every(millis) && c.w && c.h ? p : null;
    }
    default: return null;
  }
}

function time(ms: number, precise = false) {
  const sec = Math.floor(ms / 1000);
  const clock = String(Math.floor(sec / 60)).padStart(2, '0') + ':' + String(sec % 60).padStart(2, '0');
  return precise ? clock + '.' + String(ms % 1000).padStart(3, '0') : clock;
}

export function pieceRangeLabel(p: Region) {
  const precise = p.end_ms - p.start_ms < 1000;
  return time(p.start_ms, precise) + '–' + time(p.end_ms, precise);
}

export function pieceLabel(p: Piece) {
  switch (p.derived_kind) {
    case 'audio_edit': return p.source_filename + ' · Sample edit';
    case 'article_quote': return (p.source_title || p.source_url) + ' · Quote';
    case 'tab_collection': return 'Tab Dump · ' + p.tab_ids.length + (p.tab_ids.length === 1 ? ' tab' : ' tabs');
    case 'image_crop': return p.source_filename + ' · Crop';
    case 'video_frame': return p.source_filename + ' · ' + time(p.timestamp_ms);
    default: return p.source_filename + ' · ' + pieceRangeLabel(p);
  }
}

function mediaName(filename: string) {
  const name = filename.split(/[/\\]/).at(-1) || 'media';
  const base = name.replace(/\.[^.]*$/, '').replace(/[<>:"|?*\u0000-\u001f\u007f-\u009f]/g, '_').replace(/^[. ]+|[. ]+$/g, '') || 'media';
  return { name, base };
}

function wavStem(stem: string, suffix: string) {
  if (/^(con|prn|aux|nul|com[1-9]|lpt[1-9])(?:\.|$)/i.test(stem + suffix)) stem = '_' + stem;
  // Match the desktop drag cache's 200-byte limit without splitting UTF-8.
  const { read } = new TextEncoder().encodeInto(stem, new Uint8Array(200 - suffix.length));
  return stem.slice(0, read).replace(/[.\s]+$/g, '');
}

function nextEditStem(base: string) {
  const match = base.match(/^(.*)_edit(?:_(\d+))?$/);
  if (!match) return { stem: base, suffix: '_edit.wav' };
  const next = match[2] ? Number(match[2]) + 1 : 2;
  return { stem: match[1] || 'media', suffix: `_edit_${next}.wav` };
}

export function sampleFilename(file: Pick<Attachment, 'filename'>, name = '') {
  const strip = (value: string) => value.replace(/(?:\.wav[.\s]*)+$/i, '').replace(/^[.\s]+|[.\s]+$/g, '');
  const stem = strip(name.replace(/[<>:"/\\|?*\u0000-\u001f\u007f-\u009f]/g, ''));
  if (!stem) {
    const next = nextEditStem(mediaName(file.filename).base);
    return wavStem(next.stem, next.suffix) + next.suffix;
  }
  return strip(wavStem(stem, '.wav')) + '.wav';
}

// Match Processor.SliceAudio, which exports formats such as WebM as PCM WAV.
function audioSliceFormat(filename: string) {
  switch (filename.match(/\.[^.]+$/)?.[0].toLowerCase()) {
    case '.aif':
    case '.aiff': return { ext: '.aiff', mime: 'audio/aiff' };
    case '.flac': return { ext: '.flac', mime: 'audio/flac' };
    case '.m4a': return { ext: '.m4a', mime: 'audio/mp4' };
    case '.mp3': return { ext: '.mp3', mime: 'audio/mpeg' };
    case '.ogg': return { ext: '.ogg', mime: 'audio/ogg' };
    default: return { ext: '.wav', mime: 'audio/wav' };
  }
}

export function pieceFilename(file: Attachment, piece: MediaPiece) {
  if (piece.derived_kind === 'audio_edit') return sampleFilename(file);
  const { name, base } = mediaName(file.filename);
  switch (piece.derived_kind) {
    case 'image_crop': return base + '_crop.png';
    case 'video_frame': return base + '_frame_' + time(piece.timestamp_ms).replace(':', 'm') + 's.png';
    case 'video_clip': return base + '_clip_' + piece.start_ms + '-' + piece.end_ms + '.mp4';
    case 'audio_loop': return base + '_slice' + audioSliceFormat(name).ext;
  }
}

export function regionAttachment(file: Attachment, region: Region): Attachment {
  const video = file.kind === 'video';
  const piece: MediaPiece = {
    ...mediaSource(file), derived_kind: video ? 'video_clip' : 'audio_loop',
    start_ms: region.start_ms, end_ms: region.end_ms
  };
  return {
    ...file, preview_url: undefined, filename: pieceFilename(file, piece),
    mime_type: video ? 'video/mp4' : audioSliceFormat(file.filename).mime,
    content_url: '/api/v1/attachments/' + encodeURIComponent(file.id) +
      (video ? '/video-slice' : '/slice') + '?start_ms=' + region.start_ms + '&end_ms=' + region.end_ms
  };
}

export function savedRegionFile(item: Item): Attachment | undefined {
  const p = provenance(item);
  if (!p || (p.derived_kind !== 'audio_loop' && p.derived_kind !== 'video_clip')) return;
  if (p.derived_kind === 'video_clip' && item.attachments?.length) return;
  const target = item.refs?.find((ref) => ref.relation === 'derived' && ref.target_item_id === p.source_item_id)?.target;
  const file = target?.attachments?.find((att) => att.id === p.source_attachment_id);
  if (!file || file.kind !== (p.derived_kind === 'audio_loop' ? 'audio' : 'video')) return;
  return { ...regionAttachment(file, p), id: 'region-' + item.id, item_id: item.id };
}

const clamp = (n: number, max: number) => Math.max(0, Math.min(max, Math.round(n)));

export function cropPoint(client: Point, bounds: DOMRect, width: number, height: number): Point {
  return {
    x: clamp((client.x - bounds.left) * width / bounds.width, width),
    y: clamp((client.y - bounds.top) * height / bounds.height, height)
  };
}

export function adjustCrop(rect: Crop | null, handle: string, start: Point, now: Point, width: number, height: number): Crop {
  if (rect && handle === 'move') {
    return { ...rect, x: clamp(rect.x + now.x - start.x, width - rect.w), y: clamp(rect.y + now.y - start.y, height - rect.h) };
  }
  const draw = !rect || handle === 'draw';
  const x1 = draw ? start.x : handle.includes('w') ? now.x : rect.x;
  const x2 = draw ? now.x : handle.includes('e') ? now.x : rect.x + rect.w;
  const y1 = draw ? start.y : handle.includes('n') ? now.y : rect.y;
  const y2 = draw ? now.y : handle.includes('s') ? now.y : rect.y + rect.h;
  return { x: Math.min(x1, x2), y: Math.min(y1, y2), w: Math.abs(x2 - x1), h: Math.abs(y2 - y1) };
}

export async function capturePng(media: HTMLImageElement | HTMLVideoElement, rect: Crop): Promise<Blob> {
  const canvas = document.createElement('canvas');
  canvas.width = rect.w;
  canvas.height = rect.h;
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error('Unable to create this image.');
  ctx.drawImage(media, rect.x, rect.y, rect.w, rect.h, 0, 0, rect.w, rect.h);
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => blob ? resolve(blob) : reject(new Error('Could not render PNG.')), 'image/png');
  });
}
