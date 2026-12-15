import type { Attachment } from './types';

export function fileActionLabels(kind: Attachment['kind'], desktop: boolean) {
  return {
    copy: kind === 'image' ? 'Copy this image' : desktop ? 'Copy this file' : 'Copy link to this file',
    share: 'Share this file',
    remove: 'Remove this file'
  };
}

export function postActionLabels(count: number, pinned: boolean) {
  const pin = pinned ? 'Unpin' : 'Pin';
  if (count < 2) return { move: 'Move to…', pin, archive: 'Archive', delete: 'Delete entire post' };
  return {
    move: `Move entire post (${count} files)`,
    pin: `${pin} entire post`,
    archive: 'Archive entire post',
    delete: `Delete entire post (${count} files)`
  };
}

export function editorLabels(mode: Attachment['storage_mode'], local: boolean) {
  const original = mode === 'linked' && local;
  const target = original ? 'original' : 'copy';
  return {
    original,
    menu: `Open ${target} with…`,
    inApp: (name: string) => `Open ${target} in ${name}`,
    description: original
      ? 'Edits modify the linked file on disk.'
      : 'Edits to this local copy won’t modify the original in wzyrm.'
  };
}
