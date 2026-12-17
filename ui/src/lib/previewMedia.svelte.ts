import type { Attachment } from './types';
import { resolveAssetUrl } from './api';
import { appendAssetQueryParam, withCorsParam } from './assetUrl';
import { imageSize, initialTier, requestImage, type ImageFailure, type ImageTier, type PreviewSource } from './imagePreview';

export type Layer = { tier: ImageTier; url: string; owned?: boolean };

function release(layer?: Layer) {
  if (layer?.owned) URL.revokeObjectURL(layer.url);
}

export class PreviewMedia<T extends PreviewSource = Attachment> {
  file: T;
  image = $state.raw<HTMLImageElement>();
  current = $state.raw<Layer>();
  pending = $state.raw<Layer>();
  loading = $state<'display' | 'original'>();
  issue = $state<ImageFailure>();
  corsMode = $state<'anonymous' | undefined>('anonymous');
  failed = $state(false);
  retry = $state(0);
  width = $state(0);
  height = $state(0);
  private cancel?: () => void;
  private target: 'display' | 'original';

  constructor(file: T) {
    this.file = file;
    this.target = initialTier(file);
  }

  private url(path: string) {
    let url = resolveAssetUrl(path);
    if (this.corsMode) url = withCorsParam(url);
    return this.retry ? appendAssetQueryParam(url, 'retry', String(this.retry)) : url;
  }

  get src() { return this.url(this.file.content_url); }
  get canUpgrade() { return this.target === 'display'; }
  get original() { return this.current?.tier === 'original' && !!this.image; }
  get dimensionsKnown() { return this.original || !!(this.file.width && this.file.height); }

  size = $derived.by(() => {
    if (!this.image || !this.current) return { width: this.file.width || 1, height: this.file.height || 1 };
    return imageSize(this.file, this.current.tier, this.image.naturalWidth, this.image.naturalHeight);
  });

  frame(peer?: PreviewMedia) {
    return {
      image: this.size, peer: peer?.image && peer.size,
      viewport: { width: this.width || 1, height: this.height || 1 }
    };
  }

  start() {
    this.load();
    return () => {
      this.cancel?.();
      release(this.current);
      release(this.pending);
      this.image = this.current = this.pending = undefined;
    };
  }

  upgrade() {
    if (this.target === 'original') return;
    this.target = 'original';
    this.load();
  }

  private load() {
    this.cancel?.();
    release(this.pending);
    this.pending = undefined;
    if (!this.current && this.file.thumb_url && this.file.thumb_url !== this.file.content_url) {
      this.current = { tier: 'thumb', url: resolveAssetUrl(this.file.thumb_url) };
    }
    this.issue = undefined;
    this.failed = false;
    this.loading = this.target;
    const url = this.target === 'display' ? this.url(this.file.preview_url!) : this.src;
    if (/^(blob:|data:)/i.test(url)) {
      this.pending = { tier: this.target, url };
      return;
    }
    this.cancel = requestImage(url, this.target, (blob, location) => {
      if (location === this.file.content_url) this.target = 'original';
      this.pending = { tier: this.target, url: URL.createObjectURL(blob), owned: true };
    }, reason => this.unavailable(reason));
  }

  get layers() {
    return [this.current, this.pending].filter((layer): layer is Layer => !!layer);
  }

  async ready(layer: Layer, image: Element) {
    if (!(image instanceof HTMLImageElement)) return;
    if (layer === this.pending) {
      try {
        await image.decode();
      } catch {
        this.decodeError(layer);
        return;
      }
      if (layer !== this.pending) return;
    }
    const previous = this.size;
    if (layer === this.pending) {
      release(this.current);
      this.current = layer;
      this.pending = undefined;
      this.loading = undefined;
    }
    if (layer === this.current) {
      this.image = image;
      this.failed = false;
      return previous;
    }
  }

  decodeError(layer: Layer) {
    if (layer === this.pending) this.unavailable('unavailable');
    else if (layer === this.current) {
      release(layer);
      this.current = undefined;
      this.image = undefined;
      this.failed = !!this.issue;
    }
  }

  private unavailable(reason: ImageFailure) {
    release(this.pending);
    this.pending = undefined;
    this.loading = undefined;
    this.issue = reason;
    this.failed = !this.image;
  }

  videoError(available: boolean) {
    if (this.corsMode && available && !this.file.source_offline) this.corsMode = undefined;
    else this.failed = true;
  }

  reload() {
    this.failed = false;
    this.corsMode = 'anonymous';
    this.retry++;
    if (this.file.kind !== 'video') this.load();
  }
}
