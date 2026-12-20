import type { Attachment, Item, WSEvent } from './types';
import { itemTitle } from './quickFind.ts';

export type DeviceIdentity = { id?: string; name: string };
export type Transfer = { item: Item; source: string; files: Attachment[]; text: string; label: string };
export interface ClipboardHandoff {
  item_id: string;
  attachment_id?: string;
  attachment_ids?: string[];
  source_device: string;
  kind: 'image' | 'file' | 'text' | 'link';
  preview: string;
  trusted: boolean;
}

export const handoffSetting = 'wzyrm_accept_clipboard_handoffs';

export function acceptsHandoffs() {
  try { return localStorage.getItem(handoffSetting) !== 'false'; }
  catch { return true; }
}

export function fromOtherDevice(source: string | undefined, actor: string | undefined, local: DeviceIdentity) {
  const name = source?.trim().toLowerCase();
  return !!name && name !== local.name.trim().toLowerCase() && !(local.id && actor === 'device:' + local.id);
}

export function liveArrival(event: WSEvent, local: DeviceIdentity, clientId: string): boolean {
  if (event.replayed || event.restored || event.client_id === clientId || !event.item_id) return false;
  const source = event.payload?.source_device;
  return typeof source === 'string' && fromOtherDevice(source, event.actor_id, local);
}

export function transfer(item: Item, source: string, request?: ClipboardHandoff): Transfer | null {
  const attachments = item.attachments ?? [];
  let files = attachments;
  let text = item.body || item.links?.[0]?.url || '';
  if (request) {
    if (request.item_id !== item.id) return null;
    if (request.kind === 'text' || request.kind === 'link') {
      if (!text) return null;
      files = [];
      item = { ...item, attachments: files };
    } else {
      const ids = request.attachment_id ? [request.attachment_id] : request.attachment_ids;
      if (!Array.isArray(ids) || !ids.length) return null;
      const byId = new Map(attachments.map((file) => [file.id, file]));
      files = [];
      for (const id of new Set(ids)) {
        const file = byId.get(id);
        if (!file || file.item_id !== item.id) return null;
        files.push(file);
      }
    }
  }
  if (files.length) text = '';
  const label = files.length > 1 ? files.length + ' files' : itemTitle(item, files[0]);
  return { item, source, files, text, label };
}

export function addArrival<T extends { item: Item }>(queue: T[], value: T, hold: boolean): T[] {
  const rest = queue.filter((entry) => entry.item.id !== value.item.id);
  const index = hold && rest[0] && queue[0] === rest[0] ? 1 : 0;
  rest.splice(index, 0, value);
  return rest.slice(0, 10);
}
