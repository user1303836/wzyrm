<script lang="ts">
  import { onMount } from 'svelte';
  import { connectEventSocket, setAuthToken, setHubBaseUrl } from '../lib/api';
  import {
    createFloatScrollAnchor,
    floatImageDimensions,
    type FloatScrollAnchorHandle
  } from '../lib/floatBoard';
  import type { Item } from '../lib/types';
  import { closeFloatWindow, getFloatPayload, isTauri, type FloatImage } from '../lib/native';
  import Icon from './Icon.svelte';
  import ImagePreview from './ImagePreview.svelte';

  let label = $state('');
  let items = $state<FloatImage[]>([]);
  let opacityPct = $state(100);
  let layout = $state<'auto' | '1' | '2'>('auto');
  let loading = $state(true);
  let scrollerEl = $state<HTMLDivElement | null>(null);
  let gridEl = $state<HTMLDivElement | null>(null);
  let scrollAnchor: FloatScrollAnchorHandle | null = null;

  const inTauri = isTauri();

  const gridClass = $derived.by(() => {
    if (layout === '1' || items.length <= 1) return 'grid-cols-1';
    if (layout === '2') return 'grid-cols-2';
    return items.length <= 4 ? 'grid-cols-2' : 'grid-cols-3';
  });

  const tileLayoutKey = $derived(`${gridClass}:${items.map((img) => img.id).join(',')}`);

  onMount(async () => {
    const params = new URLSearchParams(window.location.search);
    label = params.get('label') || '';

    if (inTauri && label) {
      const payload = await getFloatPayload(label);
      if (payload) {
        if (payload.hub_url) setHubBaseUrl(payload.hub_url);
        setAuthToken(payload.token ?? null);
        items = payload.items ?? [];
      }
    } else {
      const raw = params.get('items');
      if (raw) {
        try {
          items = JSON.parse(raw) as FloatImage[];
        } catch {}
      }
    }
    loading = false;
  });

  $effect(() => {
    if (loading || !items.length) return;
    let since: number | undefined;
    return connectEventSocket({
      getSinceSeq: () => since,
      onStatusChange: () => {},
      onEvent: ev => {
        if (ev.seq) since = Math.max(since ?? 0, ev.seq);
        if (ev.type !== 'item.updated') return;
        const files = (ev.payload as Item | undefined)?.attachments;
        if (!files) return;
        for (const image of items) {
          const file = files.find(att => att.id === image.id);
          if (!file) continue;
          image.filename = file.filename;
          if (!floatImageDimensions(image)) {
            const dims = floatImageDimensions(file);
            if (dims) {
              image.width = dims.width;
              image.height = dims.height;
            }
          }
        }
      }
    });
  });

  $effect(() => {
    if (loading || items.length <= 1 || !scrollerEl || !gridEl) {
      scrollAnchor = null;
      return;
    }
    void tileLayoutKey;
    const handle = createFloatScrollAnchor(scrollerEl, gridEl);
    scrollAnchor = handle;
    return () => {
      if (scrollAnchor === handle) scrollAnchor = null;
      handle.destroy();
    };
  });

  function handleMediaLayout() {
    scrollAnchor?.reconcile();
  }

  function handleClose() {
    if (inTauri && label) {
      closeFloatWindow(label);
    } else {
      window.close();
    }
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') handleClose();
  }
</script>

<svelte:window onkeydown={handleKeydown} />

<div
  data-wzyrm-part="float-board"
  class="h-screen w-screen flex flex-col overflow-hidden bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]"
  style={`opacity: ${opacityPct / 100};`}
>
  <div
    data-tauri-drag-region
    class="detached-title h-7 px-2.5 bg-[var(--bg-frame)] flex items-center justify-between gap-2 shrink-0 select-none"
  >
    <div class="flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)] font-mono-meta min-w-0">
      <Icon name="pip" size={12} />
      <span class="truncate">Float ({items.length})</span>
    </div>

    <div class="flex items-center gap-2 shrink-0">
      <label class="flex items-center gap-1.5 text-[10.5px] font-mono-meta text-[var(--ink-muted)]" title="Window opacity">
        <span>{opacityPct}%</span>
        <input
          type="range"
          min="30"
          max="100"
          step="5"
          bind:value={opacityPct}
          class="w-16 h-1 accent-[var(--accent)] cursor-pointer"
        />
      </label>

      {#if items.length > 1}
        <div class="inline-flex items-center bg-[var(--bg-subtle)] p-0.5 rounded-sm border border-[var(--border-hairline)] text-[10px] font-mono-meta">
          {#each ['1', '2', 'auto'] as mode}
            <button
              type="button"
              aria-pressed={layout === mode}
              onclick={() => (layout = mode as 'auto' | '1' | '2')}
              class={`px-1.5 py-0.2 rounded-xs uppercase cursor-pointer ${
                layout === mode
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              {mode}
            </button>
          {/each}
        </div>
      {/if}

      <button
        type="button"
        onclick={handleClose}
        class="p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer"
        title="Close (Esc)"
        aria-label="Close floating board"
      >
        <Icon name="x" size={12} />
      </button>
    </div>
  </div>

  <div
    bind:this={scrollerEl}
    data-float-scroller
    class="float-scroller flex-1 min-h-0 overflow-auto p-1.5 bg-[var(--bg-canvas)]"
  >
    {#if loading}
      <div class="h-full flex items-center justify-center text-xs text-[var(--ink-muted)]">Loading...</div>
    {:else if items.length === 0}
      <div class="h-full flex items-center justify-center text-xs text-[var(--ink-muted)]">No images floated</div>
    {:else if items.length === 1}
      <div class="relative h-full w-full flex items-center justify-center">
        <ImagePreview file={items[0]} fit="natural" />
      </div>
    {:else}
      <div bind:this={gridEl} class={`grid gap-1.5 ${gridClass}`}>
        {#each items as img (img.id)}
          <div
            data-float-tile-id={img.id}
            class="relative flex items-center justify-center min-h-24 rounded-md overflow-hidden border border-[var(--border-hairline)] bg-[var(--bg-subtle)]"
          >
            <ImagePreview file={img} fit="cover" onlayoutchange={handleMediaLayout} />
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>

<style>
  .float-scroller {
    overflow-anchor: none;
  }
</style>
