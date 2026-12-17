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
