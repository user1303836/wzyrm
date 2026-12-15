<script lang="ts">
  import type { createLibraryPager } from '../lib/library';

  let { pager, label }: { pager: ReturnType<typeof createLibraryPager>; label: string } = $props();
  let more = $state<HTMLButtonElement>();
  $effect(() => {
    if (!more || $pager.loading || $pager.error || !$pager.page?.has_more || !globalThis.IntersectionObserver) return;
    const observer = new IntersectionObserver(entries => {
      if (entries.some(entry => entry.isIntersecting)) void pager.more();
    }, { root: more.closest('[data-wzyrm-part="feed"]'), rootMargin: '320px 0px' });
    observer.observe(more);
    return () => observer.disconnect();
  });
</script>

{#if $pager.loading || $pager.error || $pager.page?.has_more}
  <div class="page-status" data-library-status>
    {#if $pager.error}
      <span role="alert">Couldn’t load {label}.</span>
      <button type="button" class="header-button" onclick={() => pager.retry()}>Retry</button>
    {:else if $pager.loading}
      <span role="status">{$pager.page ? 'Loading more…' : 'Loading…'}</span>
    {:else if $pager.page}
      <span class="font-mono-meta">{$pager.page.rows.length.toLocaleString()} of {$pager.page.total_count.toLocaleString()}</span>
      <button bind:this={more} type="button" class="header-button" onclick={() => pager.more()}>Load more</button>
    {/if}
  </div>
{/if}

<style>
  .page-status { display: flex; justify-content: center; align-items: center; gap: 8px; padding: 16px; font-size: 12px; color: var(--ink-secondary); }
  .font-mono-meta { font-size: 11px; }
</style>
