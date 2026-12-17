<script lang="ts">
  import { untrack } from 'svelte';
  import type { PreviewSource } from '../lib/imagePreview';
  import { PreviewMedia } from '../lib/previewMedia.svelte';
  import ImagePreviewStatus from './ImagePreviewStatus.svelte';

  let { file, fit = 'contain', draggable = false, onpointerdown, ondragstart }: {
    file: PreviewSource;
    fit?: 'contain' | 'natural' | 'cover';
    draggable?: boolean;
    onpointerdown?: (event: PointerEvent) => void;
    ondragstart?: (event: DragEvent) => void;
  } = $props();

  const media = $derived(new PreviewMedia(file));

  $effect(() => {
    const pane = media;
    return untrack(() => pane.start());
  });
</script>

{#each media.layers as layer (layer)}
  {@const visible = media.current === layer && !!media.image}
  <img src={layer.url} data-image-tier={layer.tier} alt={media.current === layer ? file.filename : ''}
    class:pending={!visible} class:cover={fit === 'cover'} class:contain={fit === 'contain'} class:grab={!!onpointerdown}
    onload={(e) => void media.ready(layer, e.currentTarget)} onerror={() => media.decodeError(layer)}
    {draggable} {onpointerdown} {ondragstart} />
{/each}
<ImagePreviewStatus {media} />

<style>
  img { max-width: 100%; max-height: 100%; object-fit: contain; border-radius: var(--radius-control); user-select: none; }
  .pending { visibility: hidden; position: absolute; }
  .contain { position: absolute; width: 100%; height: 100%; border-radius: var(--radius-card); }
  .cover { width: 100%; height: 100%; object-fit: cover; }
  .grab { cursor: grab; }
</style>
