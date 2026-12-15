import { channelLabel } from './channels.ts';
import type { ContextMenuAction, ContextMenuSubmenu } from './contextMenu';
import type { Attachment, Channel, Item, OfflinePin, OfflinePinTargetKind, StorageStatus } from './types';

export function hubLocation(host: string | undefined, localMac: boolean) {
  if (localMac) return 'this Mac';
  const name = host?.trim();
  return name && name !== 'wzyrm Hub' ? name : 'hub';
}

export function storageLocation(storage: StorageStatus, host: string, hasCopies: boolean) {
  const label = storage.volume_label?.trim();
  const fallback = storage.backend === 's3' ? 'S3' : host;
  const volume = !label || /^this (mac|computer|pc)$/i.test(label) ? fallback : label;
  if (!hasCopies) return volume;
  return volume === host ? `${host} (including offline copies)` : `${volume} (offline copies on ${host})`;
}

export interface HubPinControl {
  status?: string;
  entry: ContextMenuAction | ContextMenuSubmenu;
}

export function hubPinControl(
  host: string, pins: OfflinePin[], channel: Pick<Channel, 'id' | 'slug' | 'name'>,
  change: (kind: OfflinePinTargetKind, id: string, keep: boolean) => void,
  item?: Item, file?: Attachment
): HubPinControl | null {
  // The hub cache only contains managed blobs. Linked originals stay on their drive.
  if (item?._queued || file?.storage_mode === 'linked' ||
      (item && !file && !item.attachments?.some(a => a.storage_mode !== 'linked'))) return null;
  const kind = file ? 'attachment' : item ? 'item' : 'channel';
  const id = file?.id ?? item?.id ?? channel.id;
  const pinned = (kind: OfflinePinTargetKind, id: string) =>
    pins.some(p => p.target_kind === kind && p.target_id === id);
  const direct = pinned(kind, id);
  const fromChannel = item && pinned('channel', channel.id);
  const fromPost = file && item && pinned('item', item.id);
  const name = channel.slug ? channelLabel(channel) : 'channel';
  const action = (target: OfflinePinTargetKind, id: string, label: string, keep = false): ContextMenuAction => ({
    kind: 'action', id: 'offline-pin-' + target, label: `${label} on ${host}`, icon: 'hard-drive',
    onSelect: () => change(target, id, keep)
  });
  const status = `Kept on ${host}`;
  if (fromChannel || fromPost) {
    const items: ContextMenuAction[] = [];
    if (direct) items.push(action(kind, id, file ? 'Remove this file’s pin' : 'Remove this post’s pin'));
    if (fromPost) items.push(action('item', item.id, 'Stop keeping entire post'));
    if (fromChannel) items.push(action('channel', channel.id, `Stop keeping ${name}`));
    return { status, entry: {
      kind: 'submenu', id: 'manage-pin', icon: 'hard-drive', items,
      label: `Managed by ${fromChannel ? name : 'entire post'}`
    } };
  }
  const scope = kind !== 'item' || !item?.attachments || item.attachments.length < 2 ? ''
    : item.attachments.some(a => a.storage_mode === 'linked') ? ' managed files' : ' entire post';
  return {
    status: direct ? status : undefined,
    entry: action(kind, id, (direct ? 'Stop keeping' : 'Keep') + scope, !direct)
  };
}
