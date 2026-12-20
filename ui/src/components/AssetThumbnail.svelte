<script lang="ts">
  import { isSvgImage, thumbnailSource } from '../lib/imagePreview';
  import { stripFade } from '../lib/stripFade';
  import { resolveAssetUrl } from '../lib/api';
  import { matchedLink } from '../lib/quickFind';
  import type { Attachment, Item } from '../lib/types';
  import FileTypeIcon from './FileTypeIcon.svelte';
  import Icon from './Icon.svelte';

  let { item, attachment, size = 36, fill = false, eager = false, edge }: {
    item: Item;
    attachment?: Attachment;
    size?: number;
    fill?: boolean;
    edge?: boolean;
    eager?: boolean;
  } = $props();

  const link = $derived(matchedLink(item));
  const image = $derived(attachment
    ? thumbnailSource(attachment)
    : link?.image_url || link?.favicon_url);
  let failed = $state('');
  const favicon = $derived(!attachment && !link?.image_url && !!link?.favicon_url);
  const bitmap = $derived(!!image && image !== failed && !favicon);
</script>

<span class="asset-thumbnail" class:photo={bitmap && edge === undefined} class:thumbnail-edge={bitmap && edge === true} class:fill style:--size={`${size}px`}>
  {#if image && image !== failed}
    <img class:favicon class:svg-mat={isSvgImage(attachment)} use:stripFade src={resolveAssetUrl(image)} width={size} height={size} loading={eager ? 'eager' : 'lazy'} decoding="async" alt="" draggable="false" onerror={() => failed = image ?? ''} />
  {:else if attachment?.kind === 'file' || attachment?.kind === 'document'}
    <FileTypeIcon filename={attachment.filename} localPath={attachment.linked_path}
      compact={fill && size > 52} size={fill ? Math.min(52, size) : size} />
  {:else}
    <Icon
      name={item.metadata?.kind === 'tab_dump' ? 'app-window' : attachment?.kind === 'audio' ? 'music' :
        attachment?.kind === 'video' ? 'video' : attachment ? 'image' : link ? 'link' : 'file-text'}
      size={size > 40 ? 20 : 16}
    />
  {/if}
</span>

<style>
  .asset-thumbnail {
    position: relative;
    flex: none;
    width: var(--size);
    height: var(--size);
    aspect-ratio: 1;
    contain: size;
    display: grid;
    place-items: center;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    overflow: hidden;
    pointer-events: none;
  }
  .asset-thumbnail:not(:has(> img)) { background: var(--thumb-ground, var(--bg-subtle)); }
  .fill { width: 100%; height: 100%; border-radius: var(--radius-card); }
  img { width: 100%; height: 100%; min-height: 0; }
  img:not(.favicon, .svg-mat) { object-fit: cover; }
</style>
