import { savedRegionFile } from './pieces.ts';
import type { ChannelIndex } from './channels';
import type { Attachment, Item } from './types';

export interface ShelfTarget {
  item_id: string;
  attachment_id?: string;
}

export function shareGrants(targets: ShelfTarget[], includePost = false) {
  const files = targets.filter((target) => target.attachment_id);
  const parents = new Set(files.map((file) => file.item_id));
  return {
    item_ids: [...new Set(targets.map((target) => target.item_id).filter((id) => !parents.has(id)))],
    attachment_ids: [...new Set(files.map((file) => file.attachment_id!))],
    include_post: includePost
  };
}

export interface ShelfEntry {
  key: string;
  item: Item;
  attachment?: Attachment;
  region?: Attachment;
  sourceCount: number;
}

interface ShelfState {
  entries: ShelfEntry[];
  lastClearedShelf: ShelfEntry[];
  collapsed: boolean;
  channel: string;
  channelId?: string;
}

export interface ShelfEvents {
  emit: (libraryId: string) => Promise<void>;
  listen: (handler: (libraryId: string) => void) => Promise<() => void>;
}

function snapshot(file: Attachment): Attachment {
  const { extracted_text, waveform, ...rest } = file;
  return rest;
}

export function shelfEntry(item: Item, attachment?: Attachment): ShelfEntry {
  if (!item.id || item._queued) throw new Error('Wait for this item to finish saving.');
  if (attachment && attachment.item_id !== item.id) throw new Error('This file belongs to another item.');
  const { refs, links, attachments, ...rest } = item;
  const file = attachment && snapshot(attachment);
  const region = !attachment && savedRegionFile(item);
  return {
    key: file ? `attachment:${file.id}` : `item:${item.id}`,
    item: {
      ...rest,
      attachments: file ? undefined : attachments?.map(snapshot),
      links: links?.map(({ article_markdown, article_text, ...link }) => link)
    },
    attachment: file,
    region: region ? snapshot(region) : undefined,
    sourceCount: attachments?.length ?? 0
  };
}

export function shelfTargets(entries: ShelfEntry[]): ShelfTarget[] {
  return entries.map(({ item, attachment }) => ({ item_id: item.id, attachment_id: attachment?.id }));
}

export function collectionEntries(collection: Item): ShelfEntry[] {
  const meta = collection.metadata;
  const tabs = meta?.derived_kind === 'tab_collection' && Array.isArray(meta.tab_ids);
  const targets = tabs ? (meta.tab_ids as string[]).map((item_id) => ({ item_id })) : meta?.shelf_entries;
  if ((!tabs && meta?.kind !== 'shelf_collection') || !Array.isArray(targets)) return [];
  const items = new Map(collection.refs?.map((ref) => [ref.target_item_id, ref.target]));
  const entries: ShelfEntry[] = [];
  for (const target of targets) {
    const item = items.get(target?.item_id);
    if (!item) continue;
    const file = item.attachments?.find((att) => att.id === target.attachment_id);
    if (target.attachment_id && !file) continue;
    entries.push(shelfEntry(item, file));
  }
  return unique(entries);
}

export function itemDragFiles(item: Item, attachment?: Attachment): Attachment[] {
  if (attachment) return [attachment];
  if (item.attachments?.length) return item.attachments;
  if (item._queued) return [];
  const region = savedRegionFile(item);
  if (region) return [region];
  const title = item.body.trim().split('\n')[0]?.replace(/[^\p{L}\p{N} _-]+/gu, ' ').trim().slice(0, 52);
  return [{
    id: `note-${item.id}`, item_id: item.id, filename: `${title || 'Note'}.txt`,
    content_url: `/api/v1/items/${encodeURIComponent(item.id)}/text?v=${encodeURIComponent(item.updated_at)}`,
    kind: 'document', storage_mode: 'managed', storage_backend: 'local',
    mime_type: 'text/plain', size_bytes: new TextEncoder().encode(item.body).length, created_at: item.created_at
  }];
}

export function shelfFiles(entries: ShelfEntry[]): Attachment[] {
  const files = new Map<string, Attachment>();
  for (const { item, attachment, region } of entries) {
    for (const file of itemDragFiles(item, attachment ?? region)) files.set(file.id, file);
  }
  return [...files.values()];
}

function unique(entries: ShelfEntry[]): ShelfEntry[] {
  return [...new Map(entries.map((entry) => [entry.key, entry])).values()];
}

function validEntries(entries: unknown): ShelfEntry[] {
  return Array.isArray(entries) ? unique(entries.filter((entry) =>
    typeof entry?.item?.id === 'string' && typeof entry.item.body === 'string' &&
    (entry.attachment ? entry.attachment.item_id === entry.item.id && entry.key === `attachment:${entry.attachment.id}`
      : entry.key === `item:${entry.item.id}`)
  )) : [];
}

export class ShelfStore {
  readonly libraryId: string | null;
  private key: string;
  private events?: ShelfEvents;
  private subscribers = new Set<(value: ShelfState) => void>();
  private unlisten?: Promise<() => void>;

  constructor(libraryId: string | null, events?: ShelfEvents) {
    this.libraryId = libraryId;
    this.key = `wzyrm_shelf:${libraryId}`;
    this.events = events;
  }

  private read(): ShelfState {
    const raw = this.libraryId && localStorage.getItem(this.key);
    let data;
    try { data = raw && JSON.parse(raw); } catch { data = null; }
    return {
      entries: validEntries(data?.entries),
      lastClearedShelf: validEntries(data?.lastClearedShelf),
      collapsed: Boolean(data?.collapsed),
      channel: typeof data?.channel === 'string' ? data.channel : '',
      channelId: typeof data?.channelId === 'string' ? data.channelId : undefined
    };
  }

  private refresh = () => {
    let state: ShelfState;
    try {
      state = this.read();
    } catch {
      state = { entries: [], lastClearedShelf: [], collapsed: false, channel: '' };
    }
    for (const run of this.subscribers) run(state);
  };

  private storageChanged = (event: StorageEvent) => {
    if (event.key === this.key || event.key === null) this.refresh();
  };

  subscribe(run: (value: ShelfState) => void) {
    this.subscribers.add(run);
    if (this.subscribers.size === 1) {
      window.addEventListener('storage', this.storageChanged);
      this.unlisten = this.events?.listen((id) => {
        if (id === this.libraryId) this.refresh();
      });
    }
    this.refresh();
    return () => {
      this.subscribers.delete(run);
      if (!this.subscribers.size) {
        window.removeEventListener('storage', this.storageChanged);
        void this.unlisten?.then((remove) => remove());
      }
    };
  }

  private async update(change: (state: ShelfState) => void): Promise<ShelfState> {
    const id = this.libraryId;
    if (!id) throw new Error('Connect to a library to use the shelf.');
    const write = () => {
      const state = this.read();
      const previous = JSON.stringify(state);
      change(state);
      const next = JSON.stringify(state);
      if (previous === next) return state;
      try {
        localStorage.setItem(this.key, next);
      } catch {
        throw new Error('Could not save the shelf. Check available local storage.');
      }
      for (const run of this.subscribers) run(state);
      void this.events?.emit(id).catch(() => {});
      return state;
    };
    // Read inside the lock so simultaneous drops in different windows compose.
    return navigator.locks ? navigator.locks.request(this.key, write) : write();
  }

  setChannel(channel: string, channelId: string) {
    return this.update((state) => {
      state.channel = channel;
      state.channelId = channelId;
    });
  }

  syncChannels(index: ChannelIndex) {
    return this.update((state) => {
      const current = index.resolve(state.channelId, state.channel);
      if (current) {
        state.channel = current.slug;
        state.channelId = current.id;
      }
      for (const entries of [state.entries, state.lastClearedShelf]) {
        for (const entry of entries) entry.item = index.item(entry.item);
      }
    });
  }

  add(entries: ShelfEntry[]) {
    return this.update((state) => {
      state.entries = unique([...state.entries, ...entries]);
      state.collapsed = false;
    });
  }

  move(key: string, toKey: string) {
    return this.update((state) => {
      const from = state.entries.findIndex((entry) => entry.key === key);
      const to = state.entries.findIndex((entry) => entry.key === toKey);
      if (from >= 0 && to >= 0 && from !== to) state.entries.splice(to, 0, ...state.entries.splice(from, 1));
    });
  }

  collapse(collapsed: boolean) {
    return this.update((state) => { state.collapsed = collapsed; });
  }

  remove(key?: string) {
    return this.update((state) => {
      const kept = key ? state.entries.filter((entry) => entry.key !== key) : [];
      if (!kept.length && state.entries.length) {
        state.lastClearedShelf = state.entries;
        state.collapsed = false;
      }
      state.entries = kept;
    });
  }

  reconcile(id: string, source?: Item) {
    return this.update((state) => {
      function refresh(entries: ShelfEntry[]) {
        return entries.flatMap((entry) => {
          if (entry.item.id !== id) return [entry];
          if (!source) return [];
          if (entry.item.seq > source.seq) return [entry];
          const file = source.attachments?.find((att) => att.id === entry.attachment?.id);
          return entry.attachment && !file ? [] : [shelfEntry(source, file)];
        });
      }
      state.entries = refresh(state.entries);
      state.lastClearedShelf = refresh(state.lastClearedShelf);
    });
  }

  restore(snapshot?: ShelfEntry[]) {
    return this.update((state) => {
      state.entries = unique([...(snapshot ?? state.lastClearedShelf), ...state.entries]);
      state.lastClearedShelf = [];
      state.collapsed = false;
    });
  }
}
