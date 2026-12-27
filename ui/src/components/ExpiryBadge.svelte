<script module lang="ts">
  import { createExpiryScheduler } from '../lib/expiry';

  const expiryClock = createExpiryScheduler();
</script>

<script lang="ts">
  import type { Item } from '../lib/types';
  import { describeItemExpiry } from '../lib/expiry';

  let { item, onKeep }: { item: Item; onKeep: (item: Item) => void } = $props();
  let now = $state(Date.now());

  const expiresAt = $derived(item.pinned ? null : item.expires_at ?? null);
  const expiresAtMs = $derived(expiresAt ? Date.parse(expiresAt) : Number.NaN);

  $effect(() => {
    now = Date.now();
    if (!Number.isFinite(expiresAtMs)) return;
    return expiryClock.subscribe(expiresAtMs, (tickNow) => {
      now = tickNow;
    });
  });

  const status = $derived(describeItemExpiry(expiresAt, now));
</script>

{#if status}
  <span
    class="inline-flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]"
    data-expiry-badge
    data-expiry-state={status.state}
  >
    {#if status.state === 'due'}
      <time class="font-mono-meta due" datetime={status.expiresAt} title={status.title}>{status.label}</time>
    {:else}
      <time
        class="font-mono-meta"
        class:imminent={status.state === 'imminent'}
        datetime={status.expiresAt}
        title={status.title}
      >{status.prefix} <span>{status.value}</span></time>
    {/if}
    <button
      type="button"
      class={status.state === 'due'
        ? 'font-medium text-[var(--ink-primary)] hover:underline cursor-pointer'
        : 'font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:underline cursor-pointer'}
      onclick={(event) => { event.stopPropagation(); onKeep(item); }}
    >Keep</button>
  </span>
{/if}

<style>
  time { display: inline-flex; align-items: baseline; gap: 1ch; }
  time span {
    inline-size: 3ch;
    inline-size: round(up, 3ch, 1px);
    min-inline-size: max-content;
    text-align: end;
  }
  time.imminent {
    color: var(--status-warn-ink);
  }
  time.due {
    gap: 0;
    padding: 1px 5px;
    border-radius: var(--radius-sm);
    background: var(--status-danger-soft);
    color: var(--status-danger-ink);
    font-weight: 500;
  }
  @container meta (width < 15rem) {
    time span { inline-size: auto; }
  }
</style>
