import type { Item } from './types';

function standalone(item: Item) {
  return !item.pinned && !item.expires_at && !item._queued && !item.reply_thread_id && !item.reply_count &&
    item.metadata?.kind !== 'tab_dump';
}

export function continuesCapture(previous: Item | undefined, current: Item): boolean {
  if (!previous || !standalone(previous) || !standalone(current)) return false;
  if (previous.channel_id !== current.channel_id || (previous.thread_id ?? null) !== (current.thread_id ?? null) ||
      previous.author_kind !== current.author_kind || previous.author_name !== current.author_name ||
      previous.actor_id !== current.actor_id) return false;
  const device = current.source_device?.trim().toLowerCase();
  if (!device || device !== previous.source_device?.trim().toLowerCase()) return false;
  const before = new Date(previous.created_at);
  const now = new Date(current.created_at);
  const gap = now.getTime() - before.getTime();
  return gap >= 0 && gap <= 5 * 60_000 && before.toDateString() === now.toDateString();
}
