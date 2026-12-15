<script lang="ts">
  import { regionFile, type NamedRegion } from '../lib/audioMetadata';
  import { beginNativePointerDrag, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import type { Attachment } from '../lib/types';
  import Icon from './Icon.svelte';

  let { file, region, active, onAudition, onRemove, onError }: {
    file: Attachment; region: NamedRegion; active: boolean;
    onAudition: () => void; onRemove?: () => void; onError: (message: string) => void;
  } = $props();
  const native = isTauri();
  const slice = $derived(regionFile(file, region));
  let dragged = false;
</script>

<span class="region-chip" class:active>
  <button type="button" draggable={!native} disabled={file.source_offline}
    title={'Audition or drag ' + region.name + ' (' + region.start_ms + ' – ' + region.end_ms + ' ms)'}
    onpointerenter={() => native && prewarmDragAttachments([slice], { eager: true })}
    onpointerdown={e => {
      dragged = false;
      if (native) beginNativePointerDrag(e, () => [slice], { onError, onDragStart: () => dragged = true });
    }}
    ondragstart={e => { dragged = true; setBrowserAttachmentDragData(e, slice); }}
    onclick={e => { if (!dragged || !e.detail) onAudition(); }}>
    <Icon name={active ? 'pause' : 'play'} size={10} />
    <span>{region.name}</span>
  </button>
  {#if onRemove}
    <button type="button" aria-label={'Remove region ' + region.name} onclick={onRemove}><Icon name="x" size={11} /></button>
  {/if}
</span>

<style>
  .region-chip { display: inline-flex; align-items: center; border-radius: 4px; background: var(--bg-subtle); color: var(--ink-secondary); flex: none; }
  button { display: inline-flex; align-items: center; gap: 4px; padding: 3px 6px; font-size: 11px; cursor: pointer; }
  button:first-child { cursor: grab; }
  button span { max-width: 150px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  button:hover { color: var(--ink-primary); }
  .active { background: var(--accent-soft); color: var(--accent-hover); }
</style>
