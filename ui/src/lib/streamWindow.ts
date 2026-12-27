import { continuesCapture, streamGroups } from './feed.ts';
import { matchedAttachments } from './tags.ts';
import type { Item, LinkEmbed } from './types';

export const STREAM_MIN_OVERSCAN_PX = 3200;
export const STREAM_OVERSCAN_FACTOR = 3.5;
export const STREAM_MIN_BUFFER_ROWS = 4;

export function shouldVirtualizeStream(items: readonly Item[]): boolean {
  if (items.length > 200) return true;
  if (items.length <= 80) return false;
  let cost = 0;
  for (const item of items) {
    cost += (item.attachments?.length ?? 0) + (item.body.length > 250 ? 1 : 0);
    if (items.length > 100 ? cost >= 120 : cost >= 600) return true;
  }
  return false;
}

export function streamOverscan(viewHeight: number): number {
  return Math.max(STREAM_MIN_OVERSCAN_PX, Math.ceil(Math.max(300, viewHeight) * STREAM_OVERSCAN_FACTOR));
}

export function sameLocalDay(a: string, b: string): boolean {
  const da = new Date(a);
  const db = new Date(b);
  return da.getFullYear() === db.getFullYear() &&
    da.getMonth() === db.getMonth() &&
    da.getDate() === db.getDate();
}

function linkHasPreview(link: LinkEmbed, hasVisualAttachments: boolean): boolean {
  return Boolean(
    link.title ||
    link.description?.trim() ||
    link.article_markdown?.trim() ||
    link.article_text?.trim() ||
    (!hasVisualAttachments && link.image_url)
  );
}

function estimateBodyHeight(body: string, innerWidth: number): number {
  const trimmed = body.trim();
  if (!trimmed) return 0;
  const charsPerLine = Math.max(28, Math.floor(innerWidth / 7.3));
  const paragraphs = trimmed.split(/\n{2,}/);
  let total = 0;
  for (let p = 0; p < paragraphs.length; p++) {
    const lines = paragraphs[p].split('\n');
    for (const line of lines) {
      total += Math.max(1, Math.ceil(Math.max(1, line.length) / charsPerLine)) * 21;
    }
    if (p > 0) total += 8;
  }
  return total;
}

export function estimateStreamRowHeight(item: Item, previous: Item | undefined, containerWidth = 768): number {
  const innerWidth = Math.max(240, Math.min(containerWidth || 768, 768) - 24);
  const showDateDivider = !previous || !sameLocalDay(previous.created_at, item.created_at);
  let height = (showDateDivider ? 36 : 0) + 2; // date divider + wrapper pb-0.5

  if (item.metadata?.kind === 'tab_dump') {
    return Math.round(height + 140);
  }

  const grouped = continuesCapture(previous, item);
  height += grouped ? 10 : 38;

  const hasProvenance = Boolean(item.refs?.some(ref => ref.relation && ref.relation !== 'copy' && ref.relation !== 'reference'));
  const importMeta = item.metadata?.import;
  const hasReplyTo = Boolean(
    importMeta && typeof importMeta === 'object' && !Array.isArray(importMeta) &&
    (importMeta as Record<string, unknown>).reply_to
  );
  if (hasProvenance) height += 28;
  if (hasReplyTo) height += 22;

  const allAttachments = item.attachments ?? [];
  const matching = matchedAttachments(item);
  const subset = matching.length > 0 && matching.length < allAttachments.length;
  const hasVisual = matching.some(file => file.kind === 'image' || file.kind === 'video');

  const bodyTrim = item.body.trim();
  const bodyIsPreviewLink = Boolean(
    bodyTrim && item.links?.some(link => link.url === bodyTrim && linkHasPreview(link, hasVisual))
  );
  const bodyIsFileSource = Boolean(
    allAttachments.length && item.links?.length === 1 && item.links[0].url === bodyTrim
  );
  if (bodyIsFileSource) {
    height += 20;
  } else if (bodyTrim && !bodyIsPreviewLink) {
    height += estimateBodyHeight(bodyTrim, innerWidth);
  }

  const arenaRaw = item.metadata?.arena_collections;
  const arenaCount = Array.isArray(arenaRaw) ? arenaRaw.length : 0;
  if (arenaCount > 0) {
    height += 4 + arenaCount * 156 + (arenaCount - 1) * 8;
  }

  const previewLinks = (item.links ?? []).filter(link => linkHasPreview(link, hasVisual));
  if (previewLinks.length > 0) {
    height += 8; // mt-2
    for (let i = 0; i < previewLinks.length; i++) {
      const link = previewLinks[i];
      if (i > 0) height += 8; // space-y-2
      const showThumb = !hasVisual && Boolean(link.image_url);
      if (showThumb && innerWidth >= 500) {
        height += 134;
      } else {
        const titleLines = link.title ? Math.min(2, Math.ceil(link.title.length / 64)) : 0;
        const desc = link.description?.trim() || '';
        const descLines = desc ? Math.min(3, Math.ceil(desc.length / 76)) : 0;
        const hasFull = Boolean(link.article_markdown?.trim() || link.article_text?.trim() || desc.length > 150);
        height += 42 + titleLines * 18 + descLines * 18 + (hasFull ? 25 : 0) + (showThumb ? 150 : 0);
      }
    }
  }

  if (subset) height += 34;

  const longGallery = !subset && matching.length > 12 &&
    Boolean(matching[0]?.metadata?.source_link_id) &&
    matching.every(file => (file.kind === 'image' || file.kind === 'video') &&
      file.metadata?.source_link_id === matching[0].metadata?.source_link_id);
  const shown = longGallery ? matching.slice(0, 9) : matching;
  const groups = streamGroups(shown);

  for (const group of groups) {
    height += 8; // mt-2
    if (group.kind === 'image') {
      const n = group.files.length;
      if (n === 1) {
        const img = group.files[0];
        const ratio = img.width && img.height && img.width > 0 && img.height > 0 ? img.width / img.height : 4 / 3;
        const boxW = Math.min(innerWidth, Math.max(96, Math.min(img.width || 440, 440, 380 * ratio)));
        height += Math.min(380, Math.max(40, boxW / ratio));
      } else if (n === 2) {
        const gridW = Math.min(innerWidth, 540);
        height += ((gridW - 4) / 2) * 0.75;
      } else if (n === 3) {
        height += innerWidth >= 540 ? 310 : 280;
      } else if (n === 4) {
        const gridW = Math.min(innerWidth, 520);
        height += 2 * (((gridW - 4) / 2) * 0.75) + 4;
      } else {
        const gridW = Math.min(innerWidth, 560);
        const tile = (gridW - 8) / 3;
        const rows = Math.ceil(n / 3);
        height += rows * tile + (rows - 1) * 4;
      }
    } else if (group.kind === 'video') {
      const vidW = Math.min(innerWidth, 540) - 2;
      for (let i = 0; i < group.files.length; i++) {
        if (i > 0) height += 8;
        const vid = group.files[i];
        const ratio = vid.width && vid.height && vid.width > 0 && vid.height > 0 ? vid.width / vid.height : 16 / 9;
        height += Math.min(400, Math.max(96, vidW / ratio)) + 34;
      }
    } else if (group.kind === 'audio') {
      height += group.files.length * 88 + (group.files.length - 1) * 8;
    } else {
      const perRow = innerWidth >= 560 ? 2 : 1;
      const rows = Math.ceil(group.files.length / perRow);
      height += rows * 56 + (rows - 1) * 8;
    }
  }

  if (longGallery) height += 28;

  const refCount = item.refs?.filter(ref => ref.relation !== 'copy' && ref.target).length ?? 0;
  if (!hasProvenance && refCount > 0) {
    height += 8 + refCount * 72 + (refCount - 1) * 6;
  }

  if ((item.tags?.length ?? 0) > 0 || (item.reply_count ?? 0) > 0) {
    height += 28;
  }

  return Math.max(36, Math.round(height));
}

export function rowHeightSignature(item: Item, previous: Item | undefined, widthBucket: number): string {
  const day = !previous || !sameLocalDay(previous.created_at, item.created_at) ? 1 : 0;
  const grp = continuesCapture(previous, item) ? 1 : 0;
  const atts = item.attachments?.length ?? 0;
  const matched = item.matched_attachment_ids?.length ?? 0;
  const links = item.links?.length ?? 0;
  const tags = item.tags?.length ?? 0;
  const replies = item.reply_count ?? 0;
  return `${widthBucket}:${day}:${grp}:${item.body.length}:${atts}:${matched}:${links}:${tags}:${replies}`;
}

export function indexAtOffset(positions: readonly number[], count: number, y: number): number {
  if (count <= 0) return 0;
  let start = 0;
  let end = count;
  while (start < end) {
    const mid = (start + end) >>> 1;
    if (positions[mid + 1] <= y) start = mid + 1;
    else end = mid;
  }
  return Math.min(start, count - 1);
}

export function computeWindowBounds(
  positions: readonly number[],
  count: number,
  windowTop: number,
  viewHeight: number
) {
  if (count <= 0) return { first: 0, last: -1, visibleFirst: 0, visibleLast: -1, overscan: STREAM_MIN_OVERSCAN_PX };
  const overscan = streamOverscan(viewHeight);
  const clampedTop = Math.max(0, windowTop);
  const visibleFirst = indexAtOffset(positions, count, clampedTop);
  const visibleLast = indexAtOffset(positions, count, clampedTop + Math.max(1, viewHeight));
  const first = Math.max(0, Math.min(indexAtOffset(positions, count, clampedTop - overscan), visibleFirst - STREAM_MIN_BUFFER_ROWS));
  const last = Math.min(
    count - 1,
    Math.max(indexAtOffset(positions, count, clampedTop + Math.max(1, viewHeight) + overscan), visibleLast + STREAM_MIN_BUFFER_ROWS)
  );
  return { first, last, visibleFirst, visibleLast, overscan };
}

export interface MeasuredResizeRow {
  index: number;
  top: number;
  bottom: number;
  diff: number;
  wasMeasured: boolean;
}

// Reconstruct each resized row's pre-batch position in ascending index order and sum only rows
// that sat strictly above the viewport top edge before resizing (never yanking visible rows).
export function computeResizeScrollDelta(rows: readonly MeasuredResizeRow[]): number {
  if (!rows.length) return 0;
  const sorted = [...rows].sort((a, b) => a.index - b.index);
  let delta = 0;
  for (const row of sorted) {
    const prevTop = row.top - delta;
    // Unmeasured first-mount rows were never painted at their estimate; check their actual bottom.
    // Already-measured rows use their true prior bottom (bottom - delta - diff) so an offscreen
    // card above the viewport whose growth pushes into view still compensates cleanly.
    const effectiveBottom = row.wasMeasured ? row.bottom - delta - row.diff : row.bottom - delta;
    if (prevTop < 0 && effectiveBottom <= 1) {
      delta += row.diff;
    }
  }
  return delta;
}
