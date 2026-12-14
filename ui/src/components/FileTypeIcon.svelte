<script lang="ts">
  import { extractNormalizedExt, getCachedFileTypeIcon, resolveFileTypeIcon } from '../lib/fileIcons';
  import Icon from './Icon.svelte';

  let {
    filename,
    localPath = null,
    size = 36
  }: {
    filename: string;
    localPath?: string | null;
    size?: number;
  } = $props();

  const ext = $derived(extractNormalizedExt(filename));
  let iconUrl = $state<string | null>(null);
  let loadFailed = $state(false);

  $effect(() => {
    const f = filename;
    const p = localPath;
    loadFailed = false;
    const cached = getCachedFileTypeIcon(f, p);
    if (cached !== undefined) {
      iconUrl = cached;
      return;
    }
    iconUrl = null;
    let cancelled = false;
    resolveFileTypeIcon(f, p).then((url) => {
      if (!cancelled) iconUrl = url;
    });
    return () => {
      cancelled = true;
    };
  });

  const badgeLabel = $derived(ext ? ext.slice(0, 5).toUpperCase() : '');
</script>

{#if iconUrl && !loadFailed}
  <div
    data-file-type-icon={ext || 'file'}
    class="shrink-0 flex items-center justify-center select-none"
    style={`width: ${size}px; height: ${size}px;`}
  >
    <img
      src={iconUrl}
      alt=""
      draggable="false"
      onerror={() => (loadFailed = true)}
      class="w-full h-full object-contain block"
    />
  </div>
{:else}
  <div
    data-file-type-icon={ext || 'file'}
    class="relative shrink-0 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex flex-col items-center justify-center select-none overflow-hidden"
    style={`width: ${size}px; height: ${size}px;`}
  >
    {#if badgeLabel}
      <span
        class={`font-mono-meta font-semibold tracking-[-0.02em] text-[var(--ink-secondary)] leading-none ${
          size >= 44
            ? badgeLabel.length >= 5
              ? 'text-[9.5px]'
              : 'text-[11px]'
            : badgeLabel.length >= 5
              ? 'text-[8px]'
              : 'text-[9.5px]'
        }`}
      >
        {badgeLabel}
      </span>
    {:else}
      <Icon name="file-text" size={Math.round(size * 0.44)} class="text-[var(--ink-secondary)]" />
    {/if}
  </div>
{/if}
