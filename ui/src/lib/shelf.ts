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

interface Removal {
  id: string;
  cleared: boolean;
  entries: ShelfEntry[];
  positions: number[];
}

interface ShelfState {
  history: Removal[];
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
  if (item.deleted_at) throw new Error('This item is no longer available.');
  if (attachment && (!attachment.id || attachment.item_id !== item.id)) throw new Error('This file belongs to another item.');
  const { refs, links, attachments, matched_attachment_ids, match_context, similarity, last_used, routing_applied, ...rest } = item;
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
    if (!item || item.deleted_at || item._queued) continue;
    const file = item.attachments?.find((att) => att.id === target.attachment_id);
    if (target.attachment_id && !file) continue;
    entries.push(shelfEntry(item, file));
  }
  return unique(entries);
}

export function itemDragFiles(item: Item, attachment?: Attachment): Attachment[] {
  if (item._queued || item.deleted_at) return [];
  if (attachment) return [attachment];
  if (item.attachments?.length) return item.attachments;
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
  if (!Array.isArray(entries)) return [];
  return unique(entries.filter(entry => {
    const item = entry?.item;
    if (!item?.id || typeof item.id !== 'string' || typeof item.body !== 'string' || item._queued || item.deleted_at) return false;
    const valid = (file: Attachment) => !!file?.id && typeof file.id === 'string' && file.item_id === item.id &&
      typeof file.filename === 'string';
    if (item.links != null && (!Array.isArray(item.links) || !item.links.every((link: unknown) => link && typeof link === 'object'))) return false;
    if (item.attachments != null && (!Array.isArray(item.attachments) || !item.attachments.every(valid))) return false;
    if (entry.region && (!valid(entry.region) || entry.region.id !== 'region-' + item.id)) return false;
    return entry.attachment ? valid(entry.attachment) && entry.key === 'attachment:' + entry.attachment.id
      : entry.key === 'item:' + item.id;
  }));
}

const historyLimit = 50;

function decode(raw: string | null): ShelfState {
  let data;
  try { data = raw && JSON.parse(raw); } catch { data = null; }
  const history: Removal[] = [];
  if (Array.isArray(data?.history)) {
    for (const action of data.history.slice(-historyLimit)) {
      const entries = validEntries(action?.entries);
      if (entries.length && typeof action.id === 'string' && Array.isArray(action.positions)) {
        history.push({ id: action.id, cleared: !!action.cleared, entries,
          positions: entries.map((_, i) => Number.isSafeInteger(action.positions[i]) && action.positions[i] >= 0 ? action.positions[i] : i) });
      }
    }
  } else {
    const entries = validEntries(data?.lastClearedShelf);
    if (entries.length) history.push({ id: 'legacy', cleared: true, entries, positions: entries.map((_, i) => i) });
  }
  return {
    entries: validEntries(data?.entries), history, lastClearedShelf: latestClear(history)?.entries ?? [],
    collapsed: Boolean(data?.collapsed),
    channel: typeof data?.channel === 'string' ? data.channel : '',
    channelId: typeof data?.channelId === 'string' ? data.channelId : undefined
  };
}

function latestClear(history: Removal[]) {
  for (let i = history.length - 1; i >= 0; i--) if (history[i].cleared) return history[i];
}

// Keep a single atomic record. Immutable snapshots survive changes to order, undo and view state.
const encoded = new WeakMap<ShelfEntry, string>();
function encodeEntry(entry: ShelfEntry) {
  let text = encoded.get(entry);
  if (!text) {
    text = JSON.stringify(entry);
    encoded.set(entry, text);
  }
  return text;
}

function encode({ entries, history, collapsed, channel, channelId }: ShelfState) {
  const withEntries = (data: object, rows: ShelfEntry[]) =>
    JSON.stringify(data).slice(0, -1) + ',"entries":[' + rows.map(encodeEntry).join(',') + ']}';
  const actions = history.map(({ entries, ...rest }) => withEntries(rest, entries));
  return withEntries({ collapsed, channel, channelId }, entries).slice(0, -1) + ',"history":[' + actions.join(',') + ']}';
}

function updateSources(state: ShelfState, change: (entry: ShelfEntry) => ShelfEntry | undefined) {
  const changed = (entries: ShelfEntry[]) => {
    const next = entries.map(change);
    return next.every((entry, i) => entry === entries[i]) ? entries : next.filter((e): e is ShelfEntry => !!e);
  };
  state.entries = changed(state.entries);
  const history = state.history.map(action => {
    const entries = changed(action.entries);
    if (entries === action.entries) return action;
    const keys = new Set(entries.map(entry => entry.key));
    const positions = action.positions.filter((_, i) => keys.has(action.entries[i].key));
    return { ...action, entries, positions };
  });
  if (history.some((action, i) => action !== state.history[i])) state.history = history.filter(action => action.entries.length);
}

export function shelfSources(state: ShelfState) {
  return [...state.entries, ...state.history.flatMap(action => action.entries)];
}

export function addedMessage(added: number, total: number) {
  if (!added) return 'Already on shelf';
  if (added < total) return `Added ${added} · ${total - added} already on shelf`;
  return added === 1 ? 'Added to shelf' : `Added ${added} to shelf`;
}

export class ShelfStore {
  readonly libraryId: string | null;
  private key: string;
  private events?: ShelfEvents;
  private subscribers = new Set<(value: ShelfState) => void>();
  private unlisten?: Promise<() => void>;
  private cached?: { raw: string | null; state: ShelfState };
  private published?: ShelfState;
  private lastSignal = 0;
  private pendingSignal?: ReturnType<typeof setTimeout>;

  constructor(libraryId: string | null, events?: ShelfEvents) {
    this.libraryId = libraryId;
    this.key = `wzyrm_shelf:${libraryId}`;
    this.events = events;
  }

  private read() {
    const raw = (this.libraryId && localStorage.getItem(this.key)) ?? null;
    if (this.cached?.raw !== raw) this.cached = { raw, state: decode(raw) };
    return this.cached.state;
  }

  private publish(state: ShelfState) {
    if (this.published === state) return;
    this.published = state;
    for (const run of this.subscribers) run(state);
  }

  private refresh = () => {
    let state;
    try { state = this.read(); } catch { state = decode(null); }
    this.publish(state);
  };

  private storageChanged = (event: StorageEvent) => {
    if (event.key === this.key || event.key === null) this.refresh();
  };

  subscribe(run: (value: ShelfState) => void) {
    if (!this.subscribers.size) {
      window.addEventListener('storage', this.storageChanged);
      this.unlisten = this.events?.listen((id) => {
        if (id === this.libraryId) this.refresh();
      }).catch(() => () => {});
    }
    this.refresh();
    this.subscribers.add(run);
    run(this.published!);
    return () => {
      this.subscribers.delete(run);
      if (!this.subscribers.size) {
        window.removeEventListener('storage', this.storageChanged);
        void this.unlisten?.then((remove) => remove());
        if (this.pendingSignal) this.signal();
      }
    };
  }

  private signal = () => {
    clearTimeout(this.pendingSignal);
    this.pendingSignal = undefined;
    this.lastSignal = Date.now();
    void this.events?.emit(this.libraryId!).catch(() => {});
  };

  private async update(change: (state: ShelfState) => void): Promise<ShelfState> {
    if (!this.libraryId) throw new Error('Connect to a library to use the shelf.');
    const write = () => {
      const previous = this.read();
      const state = { ...previous };
      change(state);
      if (state.entries === previous.entries && state.history === previous.history &&
        state.collapsed === previous.collapsed && state.channel === previous.channel && state.channelId === previous.channelId) {
        this.publish(previous);
        return previous;
      }
      if (state.history !== previous.history) state.lastClearedShelf = latestClear(state.history)?.entries ?? [];
      const raw = encode(state);
      try { localStorage.setItem(this.key, raw); } catch {
        throw new Error('Could not save the shelf. Check available local storage.');
      }
      this.cached = { raw, state };
      this.publish(state);
      if (this.events && !this.pendingSignal) {
        if (Date.now() - this.lastSignal >= 80) this.signal();
        else this.pendingSignal = setTimeout(this.signal, 80);
      }
      return state;
    };
    // Read inside the lock so simultaneous drops in different windows compose.
    return navigator.locks ? navigator.locks.request(this.key, async () => write()) : write();
  }

  setChannel(channel: string, channelId: string) {
    return this.update(state => {
      state.channel = channel;
      state.channelId = channelId;
    });
  }

  syncChannels(index: ChannelIndex) {
    return this.update(state => {
      const current = index.resolve(state.channelId, state.channel);
      if (current) {
        state.channel = current.slug;
        state.channelId = current.id;
      }
      updateSources(state, entry => {
        const item = index.item(entry.item);
        return item === entry.item ? entry : { ...entry, item };
      });
    });
  }

  async add(entries: ShelfEntry[]) {
    let added = 0;
    const state = await this.update(state => {
      const known = new Set(state.entries.map(entry => entry.key));
      const incoming = unique(entries).filter(entry => !known.has(entry.key));
      added = incoming.length;
      if (!added) return;
      if (state.history.length) {
        const keys = new Set(incoming.map(entry => entry.key));
        updateSources(state, entry => keys.has(entry.key) ? undefined : entry);
      }
      state.entries = [...state.entries, ...incoming];
      state.collapsed = false;
    });
    return { ...state, added };
  }

  move(key: string, toKey: string) {
    return this.update(state => {
      const from = state.entries.findIndex(entry => entry.key === key);
      const to = state.entries.findIndex(entry => entry.key === toKey);
      if (from < 0 || to < 0 || from === to) return;
      const entries = state.entries.slice();
      entries.splice(to, 0, ...entries.splice(from, 1));
      state.entries = entries;
    });
  }

  collapse(collapsed: boolean) {
    return this.update(state => { state.collapsed = collapsed; });
  }

  async remove(keys?: string | string[]) {
    const selected = keys === undefined ? null : new Set(typeof keys === 'string' ? [keys] : keys);
    let removal: Removal | undefined;
    const state = await this.update(state => {
      const positions: number[] = [];
      const entries = state.entries.filter((entry, i) => {
        if (selected && !selected.has(entry.key)) return false;
        positions.push(i);
        return true;
      });
      if (!entries.length) return;
      const cleared = entries.length === state.entries.length;
      const id = crypto.randomUUID?.() ?? Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-');
      removal = { id, entries, positions, cleared };
      state.history = [...state.history.slice(1 - historyLimit), removal];
      state.entries = selected ? state.entries.filter(entry => !selected.has(entry.key)) : [];
      if (cleared) state.collapsed = false;
    });
    return { ...state, removal };
  }

  reconcile(id: string, source?: Item) {
    return this.reconcileMany(new Map([[id, source]]));
  }

  reconcileMany(sources: Map<string, Item | undefined>) {
    return this.update(state => {
      updateSources(state, entry => {
        const id = entry.item.id;
        if (!sources.has(id)) return entry;
        const source = sources.get(id);
        if (!source || source.deleted_at || source._queued) return;
        if (source.id !== id || entry.item.seq > source.seq) return entry;
        const target = entry.attachment;
        const file = target && source.attachments?.find(att => att.id === target.id);
        if (entry.attachment && !file) return;
        const next = shelfEntry(source, file);
        if (entry.region && !next.region && !source.attachments?.length) return;
        return encodeEntry(entry) === encodeEntry(next) ? entry : next;
      });
    });
  }

  restore(id?: string) {
    return this.update(state => {
      const action = id ? state.history.find(row => row.id === id) : latestClear(state.history);
      if (!action) return;
      const entries = state.entries.slice();
      const existing = new Set(entries.map(entry => entry.key));
      action.entries.forEach((entry, index) => {
        if (!existing.has(entry.key)) entries.splice(action.positions[index], 0, entry);
      });
      state.entries = entries;
      state.history = state.history.filter(row => row !== action);
      state.collapsed = false;
    });
  }
}
