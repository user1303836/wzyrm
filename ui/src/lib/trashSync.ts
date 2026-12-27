import type { Item, TrashEntry, TrashKind, WSEvent } from './types';

export interface RevisionStamp {
  seq: number;
  at?: string;
}

export interface DeleteTargetInput {
  kind: TrashKind;
  id: string;
  itemId: string;
  baseSeq?: number;
  channelId?: string;
  threadId?: string | null;
}

export interface UndoableDeleteTarget {
  kind: TrashKind;
  id: string;
  itemId: string;
  version?: string;
}

export interface DeleteResolution {
  removeItemIds: string[];
  undoable: UndoableDeleteTarget[];
  applyUpdatedItem: boolean;
}

export interface EventObservation {
  forgetUndoKeys: string[];
  staleDeletion: boolean;
}

export interface BatchUndoHandle {
  key: string;
  entries: () => Array<[string, string | undefined]>;
  complete: (id: string) => void;
}

interface PendingRestore {
  kind: TrashKind;
  targetId: string;
  itemId?: string;
  deletedAt: string;
  channelId?: string;
  threadId?: string | null;
  invalidated: boolean;
  newerSeq: number;
}

interface PendingDeleteTarget {
  kind: TrashKind;
  id: string;
  itemId: string;
  baseSeq: number;
  channelId?: string;
  threadId?: string | null;
  deleteSeq?: number;
  deleteAt?: string;
  invalidated: boolean;
  liveAgain: boolean;
}

const MAX_STAMPS = 2000;

export function itemDeleteTargets(
  items: Pick<Item, 'id' | 'seq' | 'channel_id' | 'thread_id'>[],
  seqs?: Record<string, number>
): DeleteTargetInput[] {
  return items.map(item => ({
    kind: 'item',
    id: item.id,
    itemId: item.id,
    baseSeq: seqs?.[item.id] ?? item.seq,
    channelId: item.channel_id,
    threadId: item.thread_id
  }));
}

export function compareTimestamp(a?: string, b?: string): number {
  if (!a || !b || a === b) return 0;
  const msA = Date.parse(a);
  const msB = Date.parse(b);
  if (Number.isNaN(msA) || Number.isNaN(msB)) return 0;
  if (msA !== msB) return msA < msB ? -1 : 1;
  const frac = (s: string) => (s.match(/\.(\d+)/)?.[1] ?? '').slice(0, 9).padEnd(9, '0');
  const fA = frac(a);
  const fB = frac(b);
  return fA === fB ? 0 : fA < fB ? -1 : 1;
}

function isNewerStamp(seq: number, at: string | undefined, prev: RevisionStamp | undefined): boolean {
  if (!prev) return seq > 0 || Boolean(at);
  if (seq > 0 && prev.seq > 0) {
    if (seq !== prev.seq) return seq > prev.seq;
    return compareTimestamp(at, prev.at) > 0;
  }
  if (seq > 0 && prev.seq === 0) return true;
  if (seq === 0 && prev.seq > 0) return false;
  return compareTimestamp(at, prev.at) > 0;
}

function recordStamp(map: Map<string, RevisionStamp>, key: string, seq: number, at?: string) {
  if (!key) return;
  const prev = map.get(key);
  if (!isNewerStamp(seq, at, prev)) {
    if (prev && seq > 0 && prev.seq === seq && !prev.at && at) prev.at = at;
    return;
  }
  const nextAt = seq > 0 && prev && prev.seq === 0 ? (at ?? prev.at) : at;
  if (prev) map.delete(key);
  map.set(key, { seq, at: nextAt });
  if (map.size > MAX_STAMPS) {
    const oldest = map.keys().next().value;
    if (oldest !== undefined) map.delete(oldest);
  }
}

function eventItemSeq(ev: WSEvent): number {
  const payloadSeq =
    ev.payload &&
    typeof ev.payload === 'object' &&
    ev.payload.id === ev.item_id &&
    typeof ev.payload.seq === 'number'
      ? ev.payload.seq
      : 0;
  if (payloadSeq > 0) return payloadSeq;
  return typeof ev.seq === 'number' && ev.seq > 0 ? ev.seq : 0;
}

function supersededByTombstone(item: Pick<Item, 'seq' | 'updated_at'>, stamp: RevisionStamp | undefined): boolean {
  if (!stamp) return false;
  if (item.seq > 0 && stamp.seq > 0) return item.seq <= stamp.seq;
  if (item.updated_at && stamp.at) return compareTimestamp(item.updated_at, stamp.at) <= 0;
  return stamp.seq > 0 && !(item.seq > 0);
}

function strictlyOlderThanStamp(item: Pick<Item, 'seq' | 'updated_at'>, stamp: RevisionStamp | undefined): boolean {
  if (!stamp) return false;
  if (item.seq > 0 && stamp.seq > 0) return item.seq < stamp.seq;
  if (item.updated_at && stamp.at) return compareTimestamp(item.updated_at, stamp.at) < 0;
  return false;
}

function stampSupersedes(newer: RevisionStamp | undefined, older: RevisionStamp | undefined): boolean {
  if (!newer || !older) return false;
  if (newer.seq > 0 && older.seq > 0) return newer.seq >= older.seq;
  if (newer.at && older.at) return compareTimestamp(newer.at, older.at) >= 0;
  return false;
}

// Reconciles trash/restore HTTP responses against live WebSocket events so a delayed
// restore cannot resurrect a re-deleted item (#25) and a delayed delete cannot remove
// an already-restored item or present a stale Undo toast (#26).
export class TrashSync {
  private nextOpId = 0;
  private itemTombstones = new Map<string, RevisionStamp>();
  private deletedChannels = new Map<string, RevisionStamp>();
  private deletedThreads = new Map<string, RevisionStamp>();
  private latestItemSeq = new Map<string, RevisionStamp>();
  private latestLiveSeq = new Map<string, RevisionStamp>();
  private liveAttachments = new Map<string, RevisionStamp>();
  private pendingRestores = new Map<number, PendingRestore>();
  private pendingDeletes = new Map<number, PendingDeleteTarget[]>();
  private batchUndos = new Map<string, Map<string, string | undefined>>();

  reset() {
    this.itemTombstones.clear();
    this.deletedChannels.clear();
    this.deletedThreads.clear();
    this.latestItemSeq.clear();
    this.latestLiveSeq.clear();
    this.liveAttachments.clear();
    this.pendingRestores.clear();
    this.pendingDeletes.clear();
    this.batchUndos.clear();
  }

  isItemDeleted(item: Pick<Item, 'id' | 'seq' | 'updated_at' | 'channel_id' | 'thread_id'>): boolean {
    if (supersededByTombstone(item, this.itemTombstones.get(item.id))) return true;
    if (item.channel_id && supersededByTombstone(item, this.deletedChannels.get(item.channel_id))) return true;
    if (item.thread_id && supersededByTombstone(item, this.deletedThreads.get(item.thread_id))) return true;
    return false;
  }

  observeItem(item: Pick<Item, 'id' | 'seq' | 'updated_at' | 'deleted_at' | 'attachments'>) {
    if (!item?.id || item.deleted_at) return;
    recordStamp(this.latestItemSeq, item.id, item.seq || 0, item.updated_at);
    recordStamp(this.latestLiveSeq, item.id, item.seq || 0, item.updated_at);
    for (const file of item.attachments ?? []) {
      if (file?.id) recordStamp(this.liveAttachments, file.id, item.seq || 0, item.updated_at);
    }
  }

  recordRemovedItems(ids: Iterable<string>, seq = 0, at?: string) {
    for (const id of ids) {
      if (!id) continue;
      recordStamp(this.itemTombstones, id, seq, at);
      recordStamp(this.latestItemSeq, id, seq, at);
      for (const op of this.pendingRestores.values()) {
        if (op.itemId === id || (op.kind === 'item' && op.targetId === id)) {
          op.invalidated = true;
          op.newerSeq = Math.max(op.newerSeq, seq);
        }
      }
    }
  }

  beginRestore(
    kind: TrashKind,
    targetId: string,
    deletedAt: string,
    meta?: { itemId?: string; channelId?: string; threadId?: string | null }
  ): number {
    const id = ++this.nextOpId;
    this.pendingRestores.set(id, {
      kind,
      targetId,
      itemId: meta?.itemId ?? (kind === 'item' ? targetId : undefined),
      deletedAt,
      channelId: meta?.channelId,
      threadId: meta?.threadId,
      invalidated: false,
      newerSeq: 0
    });
    return id;
  }

  finishRestore(opId: number, restored?: Item): boolean {
    const op = this.pendingRestores.get(opId);
    this.pendingRestores.delete(opId);
    if (!op || !restored) return false;
    if (this.isItemDeleted(restored)) return false;
    if (strictlyOlderThanStamp(restored, this.latestItemSeq.get(restored.id))) return false;
    if (op.invalidated && !(restored.seq > 0 && op.newerSeq > 0 && restored.seq > op.newerSeq)) return false;
    this.observeItem(restored);
    return true;
  }

  async trackRestore(
    target: Pick<TrashEntry, 'kind' | 'id' | 'deleted_at'> & { item_id?: string; channel_id?: string },
    run: () => Promise<Item>,
    isCurrent: () => boolean
  ): Promise<{ restored: Item; applied: boolean } | null> {
    const op = this.beginRestore(target.kind, target.id, target.deleted_at, {
      itemId: target.item_id,
      channelId: target.channel_id
    });
    try {
      const restored = await run();
      if (!isCurrent()) {
        this.finishRestore(op);
        return null;
      }
      return { restored, applied: this.finishRestore(op, restored) };
    } catch (err) {
      this.finishRestore(op);
      throw err;
    }
  }

  beginDelete(targets: DeleteTargetInput[]): number {
    const id = ++this.nextOpId;
    this.pendingDeletes.set(
      id,
      targets.map(t => ({
        kind: t.kind,
        id: t.id,
        itemId: t.itemId,
        baseSeq: t.baseSeq ?? 0,
        channelId: t.channelId,
        threadId: t.threadId,
        invalidated: false,
        liveAgain: false
      }))
    );
    return id;
  }

  cancelDelete(opId: number) {
    this.pendingDeletes.delete(opId);
  }

  async trackDelete<T>(
    targets: DeleteTargetInput[],
    run: () => Promise<T>,
    extract: (result: T) => { versions?: Record<string, string | undefined>; updatedItem?: Item }
  ): Promise<{ result: T; resolution: DeleteResolution }> {
    const op = this.beginDelete(targets);
    try {
      const result = await run();
      const { versions, updatedItem } = extract(result);
      return { result, resolution: this.finishDelete(op, versions, updatedItem) };
    } catch (err) {
      this.cancelDelete(op);
      throw err;
    }
  }

  async restoreBatch(
    batch: BatchUndoHandle,
    restoreItem: (id: string, version: string) => Promise<Item>,
    hooks: { isCurrent: () => boolean; apply: (item: Item) => void; isChangedError: (err: unknown) => boolean }
  ): Promise<number> {
    let skipped = 0;
    for (const [id, version] of batch.entries()) {
      if (!hooks.isCurrent()) break;
      if (!version) { batch.complete(id); skipped++; continue; }
      const op = this.beginRestore('item', id, version, { itemId: id });
      try {
        const item = await restoreItem(id, version);
        batch.complete(id);
        if (!hooks.isCurrent()) { this.finishRestore(op); break; }
        if (this.finishRestore(op, item)) hooks.apply(item);
        else skipped++;
      } catch (err) {
        this.finishRestore(op);
        if (hooks.isChangedError(err)) { batch.complete(id); skipped++; }
        else throw err;
      }
    }
    return skipped;
  }

  finishDelete(
    opId: number,
    versions?: Record<string, string | undefined>,
    updatedItem?: Item
  ): DeleteResolution {
    const targets = this.pendingDeletes.get(opId);
    this.pendingDeletes.delete(opId);
    if (!targets) return { removeItemIds: [], undoable: [], applyUpdatedItem: false };

    const removeItemIds: string[] = [];
    const undoable: UndoableDeleteTarget[] = [];

    for (const target of targets) {
      const version = versions?.[target.id] ?? versions?.[target.itemId];

      if (target.kind === 'item' || !updatedItem) {
        const live = this.latestLiveSeq.get(target.itemId);
        const tombstone = this.itemTombstones.get(target.itemId);
        const liveSuperseded = stampSupersedes(tombstone, live);
        if (version && live?.at && compareTimestamp(live.at, version) > 0) {
          target.invalidated = true;
          if (!liveSuperseded) target.liveAgain = true;
        }
        if (version && tombstone?.at && compareTimestamp(tombstone.at, version) > 0) {
          target.invalidated = true;
        }
      } else {
        const liveAtt = this.liveAttachments.get(target.id);
        if (version && liveAtt?.at && compareTimestamp(liveAtt.at, version) > 0) {
          target.invalidated = true;
          target.liveAgain = true;
        }
        if (this.isItemDeleted(updatedItem)) {
          target.invalidated = true;
        }
      }

      if (!target.liveAgain) removeItemIds.push(target.itemId);
      if (!target.invalidated) {
        undoable.push({ kind: target.kind, id: target.id, itemId: target.itemId, version });
      }
    }

    let applyUpdatedItem = false;
    if (updatedItem) {
      const anyLiveAgain = targets.some(t => t.liveAgain);
      applyUpdatedItem =
        !anyLiveAgain &&
        !this.isItemDeleted(updatedItem) &&
        !strictlyOlderThanStamp(updatedItem, this.latestItemSeq.get(updatedItem.id));
      if (applyUpdatedItem) this.observeItem(updatedItem);
    }

    return { removeItemIds, undoable, applyUpdatedItem };
  }

  registerBatchUndo(targets: UndoableDeleteTarget[]): BatchUndoHandle {
    const key = `trash:tabs:${++this.nextOpId}:`;
    const remaining = new Map<string, string | undefined>(targets.map(t => [t.id, t.version]));
    this.batchUndos.set(key, remaining);
    return {
      key,
      entries: () => [...remaining.entries()],
      complete: (id: string) => {
        remaining.delete(id);
        if (remaining.size === 0) this.batchUndos.delete(key);
      }
    };
  }

  forgetUndoTarget(kind: TrashKind, id: string, version?: string): string[] {
    const keys = [version ? `trash:${kind}:${id}:${version}` : `trash:${kind}:${id}:`];
    if (kind === 'item') {
      keys.push(...this.removeFromBatchUndos(id, version));
    }
    return keys;
  }

  observePurge(entry?: Pick<TrashEntry, 'kind' | 'id' | 'item_id'>): string[] {
    if (!entry) {
      for (const targets of this.pendingDeletes.values()) {
        for (const target of targets) {
          if (target.deleteSeq !== undefined) target.invalidated = true;
        }
      }
      this.batchUndos.clear();
      return ['trash:'];
    }
    for (const targets of this.pendingDeletes.values()) {
      for (const target of targets) {
        if (
          (target.kind === entry.kind && target.id === entry.id) ||
          (entry.kind === 'item' && target.itemId === entry.id)
        ) {
          target.invalidated = true;
        }
      }
    }
    return this.forgetUndoTarget(entry.kind, entry.id);
  }

  observeEvent(ev: WSEvent): EventObservation {
    const forget = new Set<string>();
    let staleDeletion = false;
    const evSeq = eventItemSeq(ev);
    const at = ev.timestamp || (typeof ev.payload?.updated_at === 'string' ? ev.payload.updated_at : undefined);
    const itemId = ev.item_id;

    if (ev.type === 'channel.deleted') {
      const channelId = ev.channel_id || (typeof ev.payload?.id === 'string' ? ev.payload.id : '');
      if (channelId) {
        recordStamp(this.deletedChannels, channelId, ev.seq || 0, ev.timestamp);
        for (const op of this.pendingRestores.values()) {
          if (op.channelId === channelId) {
            op.invalidated = true;
            op.newerSeq = Math.max(op.newerSeq, ev.seq || 0);
          }
        }
        for (const targets of this.pendingDeletes.values()) {
          for (const target of targets) {
            if (target.channelId === channelId) target.invalidated = true;
          }
        }
      }
      return { forgetUndoKeys: [], staleDeletion: false };
    }

    if (ev.type === 'thread.deleted') {
      const threadId = ev.thread_id || (typeof ev.payload?.id === 'string' ? ev.payload.id : '');
      if (threadId) {
        recordStamp(this.deletedThreads, threadId, ev.seq || 0, ev.timestamp);
        for (const op of this.pendingRestores.values()) {
          if (op.threadId === threadId) {
            op.invalidated = true;
            op.newerSeq = Math.max(op.newerSeq, ev.seq || 0);
          }
        }
        for (const targets of this.pendingDeletes.values()) {
          for (const target of targets) {
            if (target.threadId === threadId) target.invalidated = true;
          }
        }
      }
      return { forgetUndoKeys: [], staleDeletion: false };
    }

    if (ev.type === 'trash.updated') {
      for (const targets of this.pendingDeletes.values()) {
        for (const target of targets) {
          if (target.deleteSeq !== undefined && (ev.seq === 0 || ev.seq > target.deleteSeq)) {
            target.invalidated = true;
          }
        }
      }
      return { forgetUndoKeys: [], staleDeletion: false };
    }

    if ((ev.type === 'item.deleted' || ev.type === 'item.purged') && itemId) {
      const live = this.latestLiveSeq.get(itemId);
      if (ev.type === 'item.deleted' && evSeq > 0 && live && live.seq > evSeq) {
        staleDeletion = true;
      }
      recordStamp(this.itemTombstones, itemId, evSeq, ev.timestamp);
      recordStamp(this.latestItemSeq, itemId, evSeq, ev.timestamp);

      if (ev.type === 'item.purged') {
        for (const key of this.forgetUndoTarget('item', itemId)) forget.add(key);
      }

      for (const op of this.pendingRestores.values()) {
        if (op.itemId === itemId || (op.kind === 'item' && op.targetId === itemId)) {
          const sameOriginalDelete =
            ev.type === 'item.deleted' &&
            Boolean(op.deletedAt && ev.timestamp && compareTimestamp(ev.timestamp, op.deletedAt) === 0);
          if (!sameOriginalDelete && !staleDeletion) {
            op.invalidated = true;
            op.newerSeq = Math.max(op.newerSeq, evSeq);
          }
        }
      }

      for (const targets of this.pendingDeletes.values()) {
        for (const target of targets) {
          if (target.itemId !== itemId) continue;
          if (ev.type === 'item.purged') {
            target.invalidated = true;
            continue;
          }
          if (evSeq > 0 && target.baseSeq > 0 && evSeq <= target.baseSeq) continue;
          if (target.deleteSeq === undefined) {
            target.deleteSeq = evSeq;
            target.deleteAt = ev.timestamp;
          } else {
            const distinctSeq = evSeq > 0 && evSeq > target.deleteSeq;
            const distinctUnsequenced =
              evSeq === 0 &&
              (!target.deleteAt || !ev.timestamp || compareTimestamp(ev.timestamp, target.deleteAt) !== 0);
            if (distinctSeq || distinctUnsequenced) {
              target.invalidated = true;
              target.liveAgain = false;
            }
          }
        }
      }

      return { forgetUndoKeys: [...forget], staleDeletion };
    }

    if (ev.type === 'attachment.deleted' && itemId) {
      const attId = typeof ev.payload?.attachment_id === 'string' ? ev.payload.attachment_id : '';
      if (attId) {
        for (const op of this.pendingRestores.values()) {
          if (op.kind === 'attachment' && op.targetId === attId) {
            op.invalidated = true;
            op.newerSeq = Math.max(op.newerSeq, evSeq);
          }
        }
      }
      return { forgetUndoKeys: [], staleDeletion: false };
    }

    if (itemId && (ev.type === 'item.created' || ev.type === 'item.updated' || ev.type === 'item.tagged')) {
      const prevKnown = this.latestItemSeq.get(itemId);
      const staleLiveEvent = Boolean(evSeq > 0 && prevKnown && prevKnown.seq > evSeq);
      recordStamp(this.latestItemSeq, itemId, evSeq, at);
      recordStamp(this.latestLiveSeq, itemId, evSeq, at);
      if (staleLiveEvent) return { forgetUndoKeys: [], staleDeletion: false };

      const payloadAttachments: Array<{ id?: string }> | null = Array.isArray(ev.payload?.attachments)
        ? ev.payload.attachments
        : null;

      if (ev.type === 'item.created' || ev.restored) {
        for (const key of this.forgetUndoTarget('item', itemId)) forget.add(key);
      }
      if (payloadAttachments) {
        for (const file of payloadAttachments) {
          if (file?.id) {
            forget.add(`trash:attachment:${file.id}:`);
            recordStamp(this.liveAttachments, file.id, evSeq, at);
          }
        }
      }

      for (const targets of this.pendingDeletes.values()) {
        for (const target of targets) {
          if (target.itemId !== itemId) continue;

          const afterBase = evSeq === 0 || target.baseSeq === 0 || evSeq > target.baseSeq;
          const afterDelete = target.deleteSeq !== undefined && (evSeq === 0 || evSeq > target.deleteSeq);

          if (target.kind === 'item') {
            if (ev.restored || (ev.type === 'item.created' && afterBase) || afterDelete) {
              target.invalidated = true;
              target.liveAgain = true;
            }
          } else {
            const containsAtt = payloadAttachments ? payloadAttachments.some(file => file?.id === target.id) : undefined;
            if (ev.type === 'item.created' && (ev.restored || afterBase || afterDelete)) {
              target.invalidated = true;
              target.liveAgain = true;
            } else if (ev.restored && (containsAtt === true || containsAtt === undefined)) {
              target.invalidated = true;
              target.liveAgain = true;
            } else if (containsAtt === false && target.deleteSeq === undefined && afterBase) {
              target.deleteSeq = evSeq;
              target.deleteAt = ev.timestamp;
            } else if (containsAtt === true && afterDelete) {
              target.invalidated = true;
              target.liveAgain = true;
            }
          }
        }
      }

      return { forgetUndoKeys: [...forget], staleDeletion: false };
    }

    return { forgetUndoKeys: [], staleDeletion: false };
  }

  private removeFromBatchUndos(itemId: string, version?: string): string[] {
    const expired: string[] = [];
    for (const [key, remaining] of this.batchUndos) {
      if (!remaining.has(itemId)) continue;
      const recorded = remaining.get(itemId);
      if (version && recorded && recorded !== version) continue;
      remaining.delete(itemId);
      if (remaining.size === 0) {
        this.batchUndos.delete(key);
        expired.push(key);
      }
    }
    return expired;
  }
}
