<script module lang="ts">
  import { readable } from 'svelte/store';

  const clock = readable(Date.now(), (set) => {
    set(Date.now());
    const timer = setInterval(() => set(Date.now()), 60_000);
    return () => clearInterval(timer);
  });
</script>

<script lang="ts">
  import type { Item } from '../lib/types';
  import { formatTimeExact } from '../lib/format';

  let { item, onKeep }: { item: Item; onKeep: (item: Item) => void } = $props();
  const minutes = $derived(Math.max(1, Math.ceil((Date.parse(item.expires_at!) - $clock) / 60_000)));
  const remaining = $derived(minutes >= 1440 ? `${Math.ceil(minutes / 1440)}d` : minutes >= 60 ? `${Math.ceil(minutes / 60)}h` : `${minutes}m`);
</script>

<span class="inline-flex items-center gap-1.5 text-[11px] text-[var(--ink-muted)]">
  <time class="font-mono-meta" datetime={item.expires_at} title={formatTimeExact(item.expires_at!)}>Expires in <span>{remaining}</span></time>
  <button type="button" class="font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:underline cursor-pointer"
    onclick={(event) => { event.stopPropagation(); onKeep(item); }}>Keep</button>
</span>

<style>
  time { display: inline-flex; align-items: baseline; gap: 1ch; }
  time span {
    inline-size: 3ch;
    inline-size: round(up, 3ch, 1px);
    min-inline-size: max-content;
    text-align: end;
  }
  @container meta (width < 15rem) {
    time span { inline-size: auto; }
  }
</style>
