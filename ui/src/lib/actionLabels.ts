import type { Attachment } from './types';

export function canCopyBrowserImage(): boolean {
  return typeof ClipboardItem !== 'undefined' && typeof navigator !== 'undefined' && Boolean(navigator.clipboard?.write);
}

export function selectionCopyLabel(
  files: readonly Pick<Attachment, 'kind'>[],
  desktop: boolean,
  browserImageCopy = canCopyBrowserImage()
): { label: string; buttonText: string } {
  if (desktop) return { label: 'Copy selected files', buttonText: 'Copy' };
  if (files.length === 1 && files[0].kind === 'image' && browserImageCopy) {
    return { label: 'Copy image', buttonText: 'Copy image' };
  }
  const label = files.length > 1 ? 'Copy links' : 'Copy link';
  return { label, buttonText: label };
}

export function copyResultToast(result: string): string | null {
  return result === 'File link copied' || result === 'File links copied' ? result : null;
}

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
