<script lang="ts">
  import { getContext } from 'svelte';
  import { cachedFileIconsOnly, extractNormalizedExt, fileTypeSymbol, fileTypeIconVersion, getCachedFileTypeIcon, resolveFileTypeIcon } from '../lib/fileIcons';
  import Icon from './Icon.svelte';

  let {
    filename,
    localPath = null,
    size = 36,
    compact = false
  }: {
    filename: string;
    localPath?: string | null;
    size?: number;
    compact?: boolean;
  } = $props();

  const ext = $derived(extractNormalizedExt(filename));
  const symbol = $derived(fileTypeSymbol(filename));
  const cacheOnly = getContext<boolean>(cachedFileIconsOnly);
  let iconUrl = $state<string | null>(null);
  let loadFailed = $state(false);

  $effect(() => {
    if (symbol) return;
    $fileTypeIconVersion;
    const f = filename;
    const p = localPath;
    loadFailed = false;
    const cached = getCachedFileTypeIcon(f, p);
    if (cached !== undefined || cacheOnly) {
      iconUrl = cached ?? null;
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
  const stampSize = $derived((size < 36 ? 9.5 : size < 52 ? 11 : size < 64 ? 12 : 14) - (badgeLabel.length === 5 ? 1 : 0));
</script>

{#if symbol}
  <div data-file-type-icon={ext} title={badgeLabel}
    class="shrink-0 flex items-center justify-center select-none text-[var(--ink-secondary)]"
    style:width={size + 'px'} style:height={size + 'px'}>
    <Icon name={symbol} size={compact ? Math.min(size, 17) : Math.round(size * 0.72)} />
  </div>
{:else if iconUrl && !loadFailed}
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
    class="relative shrink-0 flex flex-col items-center justify-center select-none overflow-hidden"
    class:stamp={!compact}
    style={`width: ${size}px; height: ${size}px;`}
  >
    {#if badgeLabel}
      <span
        class="font-mono-meta font-medium tracking-normal text-[var(--ink-secondary)] leading-none"
        style:font-size={`${Math.min(stampSize, (size - (compact ? 0 : 4)) / (badgeLabel.length * 0.6))}px`}
        style:font-size-adjust="ch-width 0.6"
      >
        {badgeLabel}
      </span>
    {:else}
      <Icon name="file-text" size={compact ? 17 : Math.round(size * 0.44)} class="text-[var(--ink-secondary)]" />
    {/if}
  </div>
{/if}

<style>
  .stamp { border: 1px solid var(--border-subtle); background: var(--bg-canvas); border-radius: var(--radius-control); }
</style>
