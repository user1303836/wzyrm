<script lang="ts">
  import { extractNormalizedExt, getCachedFileTypeIcon, resolveFileTypeIcon } from '../lib/fileIcons';
  import Icon, { type IconName } from './Icon.svelte';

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
  const stampSize = $derived((size < 36 ? 9.5 : size < 52 ? 11 : size < 64 ? 12 : 14) - (badgeLabel.length === 5 ? 1 : 0));
  const glyph = $derived<IconName>(
    ['psd', 'psb', 'sketch', 'fig'].includes(ext) ? 'layers' :
    ['zip', 'rar', '7z', 'gz', 'tar'].includes(ext) ? 'archive' :
    ['xrns', 'als', 'flp', 'wav', 'mp3', 'aiff'].includes(ext) ? 'music' :
    ['jpg', 'jpeg', 'png', 'webp', 'gif'].includes(ext) ? 'image' :
    ['txt', 'md', 'rtf', 'pdf', 'doc', 'docx'].includes(ext) ? 'file-text' : 'file'
  );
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
{:else if compact}
  <div data-file-type-icon={ext || 'file'} class="flex items-center justify-center text-[var(--ink-secondary)]"
    style:width={`${size}px`} style:height={`${size}px`}>
    <Icon name={glyph} size={17} />
  </div>
{:else}
  <div
    data-file-type-icon={ext || 'file'}
    class="relative shrink-0 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex flex-col items-center justify-center select-none overflow-hidden"
    style={`width: ${size}px; height: ${size}px;`}
  >
    {#if badgeLabel}
      <span
        class="font-mono-meta font-medium tracking-normal text-[var(--ink-secondary)] leading-none"
        style:font-size={`${Math.min(stampSize, (size - 4) / (badgeLabel.length * 0.6))}px`}
        style:font-size-adjust="ch-width 0.6"
      >
        {badgeLabel}
      </span>
    {:else}
      <Icon name="file-text" size={Math.round(size * 0.44)} class="text-[var(--ink-secondary)]" />
    {/if}
  </div>
{/if}
