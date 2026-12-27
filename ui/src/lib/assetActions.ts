import { canCopyBrowserImage, copyResultToast, selectionCopyLabel } from './actionLabels.ts';
import { createShare, deleteShare, fileLink, fetchAttachmentLocation, getDownloadUrl, resolveApiUrl, sameOriginAuthHeaders } from './api.ts';
import { formatBatchDownloadFeedback } from './batchDownload.ts';
import { copyNativeAttachments, copyNativePng, copyNativeText, downloadAttachments, exportWorkspaceFolder, isTauri, revealAttachmentInFileManager } from './native';
import { getStoredLibraryId } from './offline.ts';
import { recordFiles, recordUsage } from './usage.ts';
import { shareLinkUrl, type ShareReachability } from './shareReachability.ts';
import { previewText, type ShareApproval, type SharePreview } from './sharePreview.ts';
import type { Attachment } from './types';

export { canCopyBrowserImage, copyResultToast, selectionCopyLabel };

export async function copyTextWithFallback(text: string, itemId?: string, attachmentId?: string): Promise<boolean> {
  const library = getStoredLibraryId();
  const copied = await writeText(text);
  if (copied && itemId) recordUsage('copy', itemId, attachmentId, library);
  return copied;
}

async function writeText(text: string): Promise<boolean> {
  try {
    if (isTauri()) await copyNativeText(text);
    else await navigator.clipboard.writeText(text);
    return true;
  } catch {}
  const previous = document.activeElement;
  const input = document.createElement('textarea');
  input.value = text;
  input.style.cssText = 'position:fixed;opacity:0';
  (previous?.closest('dialog[open]') ?? document.querySelector('dialog[open]') ?? document.body).appendChild(input);
  try {
    input.select();
    return document.execCommand('copy');
  } catch {
    return false;
  } finally {
    input.remove();
    if (previous instanceof HTMLElement) previous.focus({ preventScroll: true });
  }
}

async function imagePng(attachment: Attachment): Promise<Blob> {
  const url = resolveApiUrl(attachment.content_url);
  const response = await fetch(url, { headers: sameOriginAuthHeaders(url) });
  if (!response.ok) throw new Error('Image unavailable');
  const blob = await response.blob();
  if (blob.type === 'image/png') return blob;
  const bitmap = await createImageBitmap(blob);
  try {
    const canvas = document.createElement('canvas');
    canvas.width = bitmap.width;
    canvas.height = bitmap.height;
    canvas.getContext('2d')!.drawImage(bitmap, 0, 0);
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob((png) => png ? resolve(png) : reject(new Error('Image conversion failed')), 'image/png')
    );
  } finally {
    bitmap.close();
  }
}

export async function copyPng(png: Promise<Blob>, source: Attachment) {
  const library = getStoredLibraryId();
  if (isTauri()) {
    await copyNativePng(await png);
  } else if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
    await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]);
  } else {
    await png;
    throw new Error('Image copy requires the desktop app or a secure browser connection.');
  }
  recordFiles('copy', [source], library);
}

export async function copyAttachments(attachments: Attachment[], mode?: 'exact' | 'automatic'): Promise<string> {
  const library = getStoredLibraryId();
  const message = await writeAttachments(attachments, !!mode);
  if (mode !== 'automatic') recordFiles('copy', attachments, library);
  return message;
}

async function writeAttachments(attachments: Attachment[], exact: boolean): Promise<string> {
  if (!attachments.length || attachments.some((att) => att.source_offline)) {
    throw new Error('The source drive is offline.');
  }
  const singleImage = attachments.length === 1 && attachments[0].kind === 'image';
  if (isTauri()) {
    await copyNativeAttachments(attachments);
    return singleImage ? 'Image copied' : attachments.length === 1 ? 'File copied' : `${attachments.length} files copied`;
  }
  if (singleImage && canCopyBrowserImage()) {
    try {
      // WebKit requires write() in the original user gesture.
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': imagePng(attachments[0]) })]);
      return 'Image copied';
    } catch {}
  }
  if (exact) throw new Error('Use the desktop app to receive files on your clipboard.');
  if (!await copyTextWithFallback(attachments.map(fileLink).join('\n'))) throw new Error('Copy failed');
  return attachments.length === 1 ? 'File link copied' : 'File links copied';
}

export async function revealAttachment(att: Attachment): Promise<string> {
  if (att.source_offline) throw new Error('Linked source is offline');
  const location = await fetchAttachmentLocation(att.id).catch(() => null);
  return revealAttachmentInFileManager({
    attachmentId: att.id,
    filename: att.filename,
    downloadUrl: getDownloadUrl(att.content_url),
    localPath: location?.exists_on_hub ? location.local_path : null
  });
}

export async function createDayShare(selection: {
  item_ids: string[];
  attachment_ids: string[];
  include_post: boolean;
  include_body: boolean;
  live: boolean;
  preview: ShareApproval[];
  expires_at: string;
}, reach: ShareReachability) {
  if (!reach.canCreateLink) throw new Error(reach.audience);
  const created = await createShare(selection);
  const url = shareLinkUrl(reach, created);
  if (!url || created.live !== selection.live || Date.parse(created.expires_at) !== Date.parse(selection.expires_at)) {
    if (created.id) await deleteShare(created.id).catch(() => {});
    throw new Error('Could not confirm this link. Check Tokens & Shares in Settings.');
  }
  return { url, expiresAt: created.expires_at, copied: await copyTextWithFallback(url) };
}

export async function exportShareSelection(preview: SharePreview) {
  const files = preview.flatMap(row => row.files);
  if (files.some(file => file.source_offline)) throw new Error('Reconnect the source drive to export these files.');
  if (isTauri()) {
    const result = await exportWorkspaceFolder('Shared selection', preview.map(row => ({
      title: '', channel_slug: 'selection', created_at: row.approval.created_at, tags: [], urls: [],
      body: previewText([row]), attachments: row.files
    })));
    if (!result) return '';
    if (result.skipped_count) throw new Error(`Skipped ${result.skipped_count} unavailable files.`);
    recordFiles('download', files);
    return 'Selection exported';
  }
  const text = previewText(preview);
  if (text) {
    const link = document.createElement('a');
    link.download = 'Shared selection.txt';
    link.href = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
    try {
      link.click();
    } finally {
      URL.revokeObjectURL(link.href);
    }
  }
  const res = await downloadAttachments(files);
  if (res.failed.length) {
    const fb = formatBatchDownloadFeedback(res);
    if (fb) throw new Error(fb.message);
  }
  return 'Download started';
}
