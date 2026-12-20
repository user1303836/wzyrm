import type { Attachment } from './types';
import type { Size } from './lightboxZoom';

export type ImageTier = 'thumb' | 'display' | 'original';
export type ImageFailure = 'network' | 'timeout' | 'source_offline' | 'storage_offline' | 'unavailable';
export type PreviewSource = Pick<Attachment, 'filename' | 'content_url' | 'preview_url' | 'width' | 'height' | 'source_offline'> & {
  kind?: string;
  thumb_url?: string | null;
};

export function isSvgImage(file?: Pick<Attachment, 'kind' | 'mime_type' | 'filename'> | null) {
  return file?.kind === 'image' &&
    (/^image\/svg\+xml(?:\s*;|$)/i.test(file.mime_type) || /\.svgz?$/i.test(file.filename));
}

export function largeImage(file: Attachment) {
  return file.kind === 'image' && !/^(blob:|data:)/i.test(file.content_url) &&
    (!!file.preview_url || file.size_bytes >= 2 * 1024 ** 2 || (file.width ?? 0) * (file.height ?? 0) >= 6_000_000);
}

export function thumbnailSource(file: Attachment) {
  return file.thumb_url || (file.kind === 'image' && !file.source_offline && !largeImage(file) ? file.content_url : '');
}

export function gridPreviewSource(file: Attachment, width: number, height: number, density: number, contain = false) {
  if (file.kind !== 'image' || file.source_offline || !file.width || !file.height || isSvgImage(file)) return '';
  const edge = Math.max(file.width, file.height);
  const fit = contain ? Math.min : Math.max;
  // The hub limits the long edge of thumbnails to 800px. Cover can magnify just a narrow slice.
  if (edge <= 800 || fit(width / file.width, height / file.height) * edge * density <= 800) return '';
  return file.preview_url || (!largeImage(file) ? file.content_url : '');
}

export function initialTier(file: PreviewSource) {
  return file.preview_url && file.preview_url !== file.content_url ? 'display' : 'original';
}

export function imageSize(file: PreviewSource, tier: ImageTier, width: number, height: number): Size {
  if (tier === 'original' || !file.width || !file.height) return { width, height };
  // Older hubs stored unrotated EXIF dimensions.
  if ((file.width > file.height && width < height) || (file.width < file.height && width > height)) {
    return { width: file.height, height: file.width };
  }
  return { width: file.width, height: file.height };
}

export function needsOriginal(tier: ImageTier, size: Size, decodedWidth: number, scale: number | null, precision: boolean) {
  return tier !== 'original' && (precision || (scale !== null &&
    (scale >= 1 || (tier === 'display' && size.width * scale > decodedWidth))));
}

export function requestImage(
  url: string, tier: 'display' | 'original',
  ready: (blob: Blob, location: string | null) => void, failed: (reason: ImageFailure) => void
) {
  const controller = new AbortController();
  const { signal } = controller;
  const timer = setTimeout(() => {
    controller.abort();
    failed('timeout');
  }, tier === 'display' ? 30_000 : 300_000);

  async function load() {
    try {
      const response = await fetch(url, { signal });
      if (!response.ok) {
        const code = response.status === 503 ? (await response.json().catch(() => null))?.error : null;
        if (!signal.aborted) failed(code === 'source_offline' || code === 'storage_offline' ? code :
          response.status >= 500 ? 'network' : 'unavailable');
        return;
      }
      const blob = await response.blob();
      if (!signal.aborted) ready(blob, response.headers.get('Content-Location'));
    } catch {
      if (!signal.aborted) failed('network');
    } finally {
      clearTimeout(timer);
    }
  }

  void load();
  return () => {
    clearTimeout(timer);
    controller.abort();
  };
}
