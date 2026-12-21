import { isCompositionKey } from './hotkeys.ts';
import type { Item } from './types';

export interface UndoAction {
  run: () => Promise<unknown>;
  key?: string;
}

export class UndoStack {
  private actions: UndoAction[] = [];
  private busy = false;

  get current() { return this.actions.at(-1); }

  push(action: UndoAction) {
    this.actions.push(action);
    if (this.actions.length > 50) this.actions.shift();
  }

  forget(prefix: string) {
    this.actions = this.actions.filter(action => !action.key?.startsWith(prefix));
  }

  dismiss(action: UndoAction) {
    this.actions = this.actions.filter(entry => entry !== action);
  }

  clear() {
    this.actions = [];
  }

  async undo(action = this.current) {
    if (!action || this.busy || !this.actions.includes(action)) return false;
    this.busy = true;
    try {
      await action.run();
      this.dismiss(action);
      return true;
    } finally {
      this.busy = false;
    }
  }
}

export function isUndoShortcut(event: KeyboardEvent, editing: boolean) {
  return !editing && !event.defaultPrevented && !isCompositionKey(event) && !event.repeat &&
    (event.metaKey || event.ctrlKey) && !event.shiftKey && !event.altKey && event.key.toLowerCase() === 'z';
}

export function priorLocation(item: Pick<Item, 'channel_id' | 'thread_id' | 'expires_at'>) {
  return {
    channel_id: item.channel_id,
    ...(item.thread_id ? { thread_id: item.thread_id } : { clear_thread: true }),
    ...(item.expires_at ? { expires_at: item.expires_at } : { clear_expiry: true })
  };
}

export function priorRoute(item: Item) {
  const rule = item.routing_applied;
  if (!rule) return;
  const moved = rule.original_channel_id !== item.channel_id;
  return {
    ...(moved ? priorLocation({ channel_id: rule.original_channel_id, expires_at: rule.original_expires_at }) : {}),
    remove_rule_tags: rule.added_tags
  };
}

export function conditionalDelete(items: Pick<Item, 'id' | 'seq'>[]) {
  return {
    action: 'delete_if_current' as const,
    item_ids: items.map(item => item.id),
    expected_seqs: Object.fromEntries(items.map(item => [item.id, item.seq]))
  };
}

export function tabRestore(ids: string[], versions: Record<string, string> | undefined) {
  const pending = new Map(ids.map(id => [id, versions?.[id]]));
  let skipped = 0;
  return async (restore: (id: string, version: string) => Promise<boolean>) => {
    for (const [id, version] of pending) {
      if (!version || !await restore(id, version)) skipped++;
      pending.delete(id);
    }
    return skipped;
  };
}
