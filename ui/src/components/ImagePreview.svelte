<script lang="ts">
  import { untrack } from 'svelte';
  import { floatImageDimensions } from '../lib/floatBoard';
  import type { PreviewSource } from '../lib/imagePreview';
  import { PreviewMedia } from '../lib/previewMedia.svelte';
  import ImagePreviewStatus from './ImagePreviewStatus.svelte';

  let { file, fit = 'contain', draggable = false, onpointerdown, ondragstart, onlayoutchange }: {
    file: PreviewSource;
    fit?: 'contain' | 'natural' | 'cover';
    draggable?: boolean;
    onpointerdown?: (event: PointerEvent) => void;
    ondragstart?: (event: DragEvent) => void;
    onlayoutchange?: () => void;
  } = $props();

  const media = $derived(new PreviewMedia(file));
  const dims = $derived(fit === 'cover' ? floatImageDimensions(file) : null);

  $effect(() => {
    const pane = media;
    return untrack(() => pane.start());
  });

  $effect(() => {
    void media.image;
    void media.failed;
    void dims;
    untrack(() => onlayoutchange?.());
  });
</script>

{#if dims && !media.image}
  <div class="cover-spacer" style:aspect-ratio={`${dims.width} / ${dims.height}`} aria-hidden="true"></div>
{/if}
{#each media.layers as layer (layer)}
  {@const visible = media.current === layer && !!media.image}
  <img src={layer.url} data-image-tier={layer.tier} alt={media.current === layer ? file.filename : ''}
    width={dims?.width} height={dims?.height}
    class:pending={!visible} class:cover={fit === 'cover'} class:contain={fit === 'contain'} class:grab={!!onpointerdown}
    onload={(e) => void media.ready(layer, e.currentTarget)} onerror={() => media.decodeError(layer)}
    {draggable} {onpointerdown} {ondragstart} />
{/each}
<ImagePreviewStatus {media} />

<style>
  img { max-width: 100%; max-height: 100%; object-fit: contain; border-radius: var(--radius-control); user-select: none; }
  .cover-spacer { width: 100%; flex: 0 0 100%; pointer-events: none; }
  .pending { visibility: hidden; position: absolute; }
  .contain { position: absolute; width: 100%; height: 100%; border-radius: var(--radius-card); }
  .cover { width: 100%; height: 100%; object-fit: cover; }
  .grab { cursor: grab; }
</style>
