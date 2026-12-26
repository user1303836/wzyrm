import type { Item, WSEvent } from './types';

type Revision = Pick<Item, 'seq' | 'updated_at'>;
type Pending = {
  count: number;
  revision?: Revision;
  files?: Set<string>;
  removed: Set<string>;
};

export function olderItem(row: Revision, current: Revision) {
  if (row.seq && current.seq && row.seq !== current.seq) return row.seq < current.seq;
  if (!row.updated_at || !current.updated_at || row.updated_at === current.updated_at) return false;
  const delta = Date.parse(row.updated_at) - Date.parse(current.updated_at);
  if (delta !== 0) return delta < 0;
  // The hub emits RFC3339Nano. Date.parse loses changes within the same millisecond.
  const fraction = (at: string) => (at.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0');
  return fraction(row.updated_at) < fraction(current.updated_at);
}

// Keep revision barriers only as long as an old HTTP response can still arrive.
export class ItemWrites {
  private pending = new Map<string, Pending>();
  private apply: (item: Item) => boolean;

  constructor(apply: (item: Item) => boolean) {
    this.apply = apply;
  }

  clear() { this.pending.clear(); }

  remove(id: string) {
    // A restore gets a fresh entry. Writes from before the delete cannot join it.
    this.pending.delete(id);
  }

  observe(item: Item) {
    const entry = this.pending.get(item.id);
    if (!entry || (entry.revision && olderItem(item, entry.revision))) return;
    const files = new Set(item.attachments?.map(file => file.id));
    for (const id of entry.files ?? []) if (!files.has(id)) entry.removed.add(id);
    if (!entry.revision || olderItem(entry.revision, item)) {
      for (const id of files) entry.removed.delete(id);
    }
    entry.files = files;
    entry.revision = { seq: item.seq, updated_at: item.updated_at };
  }

  event(ev: WSEvent) {
    const id = ev.item_id;
    if (!id || !(ev.type.startsWith('item.') || ev.type.startsWith('attachment.') || ev.type === 'link.ready')) return;
    const entry = this.pending.get(id);
    if (!entry || (entry.revision && ev.seq < entry.revision.seq)) return;
    if (ev.type === 'item.deleted') return this.remove(id);
    if (ev.payload?.id === id && ev.payload.updated_at) this.observe(ev.payload);
    if (ev.type === 'attachment.deleted' && ev.payload?.attachment_id) entry.removed.add(ev.payload.attachment_id);
    if (!entry.revision || ev.seq > entry.revision.seq) {
      entry.revision = { seq: ev.seq, updated_at: ev.timestamp };
    }
  }

  async save(id: string, response: Promise<Item>) {
    const entry: Pending = this.pending.get(id) ?? { count: 0, removed: new Set() };
    this.pending.set(id, entry);
    entry.count++;
    try {
      const item = await response;
      if (item.id !== id || this.pending.get(id) !== entry) return;
      if (entry.revision && olderItem(item, entry.revision)) return;
      if (item.attachments?.some(file => entry.removed.has(file.id))) return;
      if (this.apply(item)) return item;
    } finally {
      if (--entry.count === 0 && this.pending.get(id) === entry) this.pending.delete(id);
    }
  }
}
