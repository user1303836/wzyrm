<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import { paletteChannels, palettePosition } from '../lib/destinations';
  import { watchDragReset } from '../lib/dragPreview';
  import { isMacPlatform } from '../lib/hotkeys';
  import { dismissLayer } from '../lib/layerStack';
  import { shouldIgnoreFileDrop } from '../lib/native';
  import type { Channel } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';

  let { channels, draggingFiles = $bindable(false), libraryId, destination, onStage, onSave }: {
    channels: Channel[];
    draggingFiles: boolean;
    libraryId: string | null;
    destination: string;
    onStage: (files: File[], reply: boolean) => void;
    onSave: (files: File[], channelId: string) => void;
  } = $props();

  let overSidebar = $state(false);
  let pointer: { x: number; y: number } | null = null;
  let count = $state(0);
  let anchor = $state<{ x: number; y: number } | null>(null);
  let rowIds = $state.raw<string[]>([]);
  const byId = $derived(new Map(channels.map(ch => [ch.id, ch])));
  let hover = $state('');
  let width = $state(0);
  let height = $state(0);
  let viewportWidth = $state(0);
  let viewportHeight = $state(0);
  const position = $derived(anchor && palettePosition(anchor, { width, height }, {
    width: viewportWidth, height: viewportHeight
  }));

  function reset() {
    pointer = null;
    draggingFiles = false;
    overSidebar = false;
    anchor = null;
    rowIds = [];
    hover = '';
    count = 0;
  }

  $effect(() => {
    const dispose = watchDragReset(reset, new AbortController(), true);
    return () => { dispose(); reset(); };
  });

  function showPalette() {
    if (modalOrNestedPanelActive() || !pointer || anchor) return;
    // Keep the dock still once opened so its rows can be reached.
    anchor = pointer;
    rowIds = paletteChannels(channels, libraryId).map(ch => ch.id);
  }

  function modalOrNestedPanelActive(): boolean {
    return (
      typeof document !== 'undefined' &&
      Boolean(
        document.querySelector('[data-qf-nested-panel]') ||
          document.querySelector('[role="dialog"][aria-modal="true"], dialog[open], [data-wzyrm-kind="discord-import"]')
      )
    );
  }

  function over(e: DragEvent) {
    const data = e.dataTransfer;
    if (!data) return;
    if (modalOrNestedPanelActive() || shouldIgnoreFileDrop(e)) {
      const target = e.target instanceof Element ? e.target : null;
      if (!e.defaultPrevented && !target?.closest('[data-wzyrm-dropzone]')) {
        e.preventDefault();
        data.dropEffect = 'none';
      }
      reset();
      return;
    }
    if (!data.types.includes('Files')) return;
    e.preventDefault();
    data.dropEffect = 'copy';
    const target = e.target instanceof Element ? e.target : null;
    draggingFiles = true;
    overSidebar = !!target?.closest('[data-wzyrm-part="rail"], [data-shelf-drop]');
    if (!pointer) count = Array.from(data.items ?? []).filter(item => item.kind === 'file').length || data.files.length;
    pointer = { x: e.clientX, y: e.clientY };
    if (!e.altKey) {
      anchor = null;
      hover = '';
      return;
    }
    showPalette();
    hover = target?.closest<HTMLElement>('[data-palette-id]')?.dataset.paletteId ?? '';
  }

  function drop(e: DragEvent) {
    const target = e.target instanceof Element ? e.target : null;
    const id = anchor && e.altKey && target?.closest<HTMLElement>('[data-palette-id]')?.dataset.paletteId;
    reset();
    if (modalOrNestedPanelActive()) {
      if (!e.defaultPrevented && !target?.closest('[data-wzyrm-dropzone]')) {
        e.preventDefault();
      }
      return;
    }
    if (e.defaultPrevented) return;
    if (shouldIgnoreFileDrop(e)) {
      e.preventDefault();
      return;
    }
    if (!e.dataTransfer?.files.length) return;
    e.preventDefault();
    const files = Array.from(e.dataTransfer.files);
    if (id) onSave(files, id);
    else onStage(files, !!target?.closest('[data-wzyrm-part="thread-drawer"]'));
  }
</script>

<svelte:window bind:innerWidth={viewportWidth} bind:innerHeight={viewportHeight}
  ondragenter={over} ondragover={over} ondrop={drop} ondragend={reset}
  ondragleave={(e) => { if (!e.relatedTarget) reset(); }}
  onpointermove={(e) => { if (pointer && !e.buttons) reset(); }}
  onkeydown={(e) => {
    if (draggingFiles) dismissLayer(e, [reset]);
    if (e.key === 'Alt') showPalette();
  }}
  onkeyup={(e) => { if (e.key === 'Alt') { anchor = null; hover = ''; } }} />

{#if position && rowIds.length}
  <div class="palette" data-wzyrm-part="drop-palette" bind:offsetWidth={width} bind:offsetHeight={height}
    style:left={position.left + 'px'} style:top={position.top + 'px'}>
    <div class="heading">
      <Icon name="upload" size={14} />
      {count ? `Drop ${count} ${count === 1 ? 'file' : 'files'} into...` : 'Drop files into...'}
    </div>
    <ul>
      {#each rowIds as id (id)}
        {@const channel = byId.get(id)}
        {@const scratch = channel?.kind === 'scratchpad'}
        <li data-palette-id={id} data-palette-channel={channel?.slug} class:active={hover === id} class:scratch
          title={channelLabel(channel)}>
          <ChannelSymbol channel={channel} size={16} />
          <span class="truncate">{channel ? channelLabel(channel, false) : 'Channel unavailable'}</span>
          {#if hover === id && channel}<Icon name="arrow-right" size={15} class="ml-auto" />{/if}
        </li>
      {/each}
    </ul>
  </div>
{:else if draggingFiles && !overSidebar}
  <div data-wzyrm-part="file-drop" class="pointer-events-none absolute inset-3 z-30 rounded-xl border-2 border-dashed border-[var(--accent)] bg-[var(--bg-canvas)]/95 flex flex-col items-center justify-center gap-1">
    <Icon name="upload" size={20} class="text-[var(--accent)] mb-1.5" />
    <div class="text-sm font-medium text-[var(--ink-primary)]">{destination ? `Drop into ${destination}` : 'Add to draft'}</div>
    <div class="text-xs text-[var(--ink-secondary)]">Hold {isMacPlatform ? '⌥' : 'Alt'} to choose channel</div>
  </div>
{/if}

<style>
  .palette {
    position: fixed;
    z-index: 80;
    display: flex;
    flex-direction: column;
    width: min(232px, 100vw - 16px);
    max-height: calc(100vh - 16px);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    overflow: hidden;
    user-select: none;
  }
  .heading, li { gap: 9px; align-items: center; }
  .heading {
    display: flex;
    padding: 10px 15px;
    border-bottom: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    font-variant-numeric: tabular-nums;
  }
  ul { padding: 5px; overflow-y: auto; }
  li {
    display: grid;
    grid-template-columns: 16px minmax(0, 1fr) 15px;
    position: relative;
    height: 36px;
    padding: 0 9px;
    color: var(--ink-primary);
    font-size: 13px;
    font-weight: 500;
    border: 1px solid transparent;
    border-radius: var(--radius-control);
  }
  li :global(svg) { color: var(--ink-secondary); }
  li.active { background: var(--accent-soft); border-color: var(--accent-border); }
  li.active :global(svg) { color: var(--accent); }
  li.scratch:not(:first-child) { margin-top: 9px; }
  li.scratch:not(:first-child)::before {
    content: '';
    position: absolute;
    inset: -6px 8px auto;
    border-top: 1px solid var(--border-hairline);
  }
</style>
