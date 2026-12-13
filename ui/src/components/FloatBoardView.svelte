<script lang="ts">
  import { onMount } from 'svelte';
  import { setAuthToken, setHubBaseUrl, resolveAssetUrl } from '../lib/api';
  import { closeFloatWindow, getFloatPayload, isTauri, type DragAttachment } from '../lib/native';
  import Icon from './Icon.svelte';

  let label = $state('');
  let items = $state<DragAttachment[]>([]);
  let opacityPct = $state(100);
  let layout = $state<'auto' | '1' | '2'>('auto');
  let loading = $state(true);

  const inTauri = isTauri();

  const gridClass = $derived.by(() => {
    if (layout === '1' || items.length <= 1) return 'grid-cols-1';
    if (layout === '2') return 'grid-cols-2';
    return items.length <= 4 ? 'grid-cols-2' : 'grid-cols-3';
  });

  function resolveItemSrc(att: DragAttachment): string {
    return resolveAssetUrl(att.content_url);
  }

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
          items = JSON.parse(raw) as DragAttachment[];
        } catch {}
      }
    }
    loading = false;
  });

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
    class="h-7 px-2.5 border-b border-[var(--border-hairline)] bg-[var(--bg-frame)] flex items-center justify-between gap-2 shrink-0 select-none"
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

  <div class="flex-1 min-h-0 overflow-auto p-1.5 bg-[var(--bg-canvas)]">
    {#if loading}
      <div class="h-full flex items-center justify-center text-xs text-[var(--ink-muted)]">Loading...</div>
    {:else if items.length === 0}
      <div class="h-full flex items-center justify-center text-xs text-[var(--ink-muted)]">No images floated</div>
    {:else if items.length === 1}
      <div class="h-full w-full flex items-center justify-center">
        <img
          src={resolveItemSrc(items[0])}
          alt={items[0].filename}
          draggable="false"
          class="max-w-full max-h-full object-contain rounded-md"
        />
      </div>
    {:else}
      <div class={`grid gap-1.5 ${gridClass}`}>
        {#each items as img (img.id)}
          <div class="rounded-md overflow-hidden border border-[var(--border-hairline)] bg-[var(--bg-subtle)]">
            <img
              src={resolveItemSrc(img)}
              alt={img.filename}
              draggable="false"
              class="w-full h-full object-cover block"
            />
          </div>
        {/each}
      </div>
    {/if}
  </div>
</div>
