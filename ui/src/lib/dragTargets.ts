import { itemDragFiles, type ShelfTarget } from './shelf.ts';
import type { Attachment, Item } from './types';

export function selectionEntries(files: Attachment[], posts: Item[] = []): ShelfTarget[] {
  return [
    ...files.map(file => ({ item_id: file.item_id, attachment_id: file.id })),
    ...posts.map(item => ({ item_id: item.id }))
  ];
}

export function selectionFiles(files: Attachment[], posts: Item[]) {
  return posts.length ? [...files, ...posts.flatMap(item => itemDragFiles(item))] : files;
}

export interface WorkspaceSource {
  kind: 'posts' | 'selection' | 'shelf';
  entries: ShelfTarget[];
  channelSlug?: string | null;
  threadId?: string | null;
  onMove?: (ids: string[], slug: string) => void | Promise<void>;
}

export type Destination =
  | { kind: 'channel'; channelId: string; slug: string; label: string }
  | { kind: 'thread'; channelId: string; threadId: string; label: string }
  | { kind: 'drawer'; channelId: string; parentId: string; threadId?: string; label: string }
  | { kind: 'shelf'; label: string };

export function dropAction(source: WorkspaceSource, destination: Destination) {
  if (!source.entries.length) return;
  if (destination.kind === 'shelf') return source.kind === 'shelf' ? undefined : 'keep';
  if (destination.kind === 'channel' && source.kind === 'posts') {
    return source.channelSlug === destination.slug ? undefined : 'move';
  }
  if (source.threadId && 'threadId' in destination && source.threadId === destination.threadId) return;
  if (destination.kind === 'drawer' && source.entries.some(entry => entry.item_id === destination.parentId)) return;
  return 'add';
}

export function dropLabel(source: WorkspaceSource, destination: Destination) {
  const n = source.entries.length;
  const count = n + (n === 1 ? ' item' : ' items');
  switch (dropAction(source, destination)) {
    case 'keep': return 'Keep ' + count + ' on Shelf';
    case 'move': return 'Move to ' + destination.label;
    case 'add': return 'Add ' + count + ' to ' + destination.label;
    default: return 'Already in ' + destination.label;
  }
}

type Bounds = Pick<DOMRect, 'left' | 'right' | 'top' | 'bottom'>;

export function containsPoint(r: Bounds, x: number, y: number) {
  return x >= r.left && x < r.right && y >= r.top && y < r.bottom;
}

export function hitTarget<T extends { rect: Bounds; inRail: boolean }>(
  targets: T[], rail: Bounds | undefined, x: number, y: number, railScroll = 0
): T | undefined {
  const inside = !!rail && containsPoint(rail, x, y);
  for (const target of targets) {
    if (target.inRail && !inside) continue;
    if (containsPoint(target.rect, x, target.inRail ? y + railScroll : y)) return target;
  }
}

export function atWindowEdge(x: number, y: number, width: number, height: number, inset = 3) {
  return x <= inset || y <= inset || x >= width - inset || y >= height - inset;
}
