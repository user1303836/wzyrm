import { createShare, fetchAttachmentLocation, getDownloadUrl, getEffectiveHubUrl, resolveApiUrl, sameOriginAuthHeaders } from './api';
import { copyNativeAttachments, isTauri, revealAttachmentInFileManager } from './native';
import type { Attachment, StatusResponse } from './types';

export async function copyTextWithFallback(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {}
  const previous = document.activeElement;
  const input = document.createElement('textarea');
  input.value = text;
  input.style.cssText = 'position:fixed;opacity:0';
  document.body.appendChild(input);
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

export function fileLink(attachment: Attachment): string {
  const url = new URL(resolveApiUrl(attachment.content_url), window.location.origin);
  url.searchParams.delete('token');
  return url.href;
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

export async function copyAttachments(attachments: Attachment[]): Promise<string> {
  if (!attachments.length || attachments.some((att) => att.source_offline)) {
    throw new Error('The source drive is offline.');
  }
  const singleImage = attachments.length === 1 && attachments[0].kind === 'image';
  if (isTauri()) {
    await copyNativeAttachments(attachments);
    return singleImage ? 'Image copied' : attachments.length === 1 ? 'File copied' : `${attachments.length} files copied`;
  }
  if (singleImage && typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
    try {
      // WebKit requires write() in the original user gesture.
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': imagePng(attachments[0]) })]);
      return 'Image copied';
    } catch {}
  }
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

export async function createDayShare(ids: string[], status?: StatusResponse | null, title?: string) {
  const created = await createShare({ item_ids: [...new Set(ids)], ttl_sec: 86400, title });
  const base = status?.tailscale?.serve_active && status.tailscale.serve_url
    ? status.tailscale.serve_url
    : getEffectiveHubUrl();
  const path = created.url || `/s/${created.token}`;
  const url = path.startsWith('http') ? path : `${base.replace(/\/+$/, '')}${path}`;
  return { url, copied: await copyTextWithFallback(url) };
}
