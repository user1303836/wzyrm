<script lang="ts">
  import type { Item, Attachment } from '../lib/types';
  import { beginNativePointerDrag, isTauri, setBrowserAttachmentDragData } from '../lib/native';
  import { itemDragFiles } from '../lib/shelf';
  import { itemTitle } from '../lib/quickFind';
  import AssetThumbnail from './AssetThumbnail.svelte';

  let { item, file, size, onOpen, onError }: {
    item: Item;
    file?: Attachment;
    size: number;
    onOpen: () => void;
    onError?: (message: string) => void;
  } = $props();
  const native = isTauri();
  let dragged = false;
</script>

<button type="button" title="Drag to another app" aria-label={'Open ' + itemTitle(item, file)}
  draggable={!native} onclick={(e) => { if (!dragged || !e.detail) onOpen(); }}
  onpointerdown={(e) => {
    dragged = false;
    if (native) beginNativePointerDrag(e, () => itemDragFiles(item, file), { onDragStart: () => dragged = true, onError });
  }}
  ondragstart={(e) => !native && setBrowserAttachmentDragData(e, itemDragFiles(item, file))}>
  <AssetThumbnail {item} attachment={file} {size} />
</button>

<style>
  button { display: flex; cursor: grab; flex: none; border-radius: var(--radius-control); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
</style>
