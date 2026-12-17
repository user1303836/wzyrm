import { getContext, setContext, untrack } from 'svelte';
import { SvelteSet } from 'svelte/reactivity';
import type { ShelfEntry } from './shelf';

const context = Symbol('shelf');

export function provideShelfMembership(entries: () => ShelfEntry[]) {
  const keys = new SvelteSet<string>();
  setContext(context, keys);
  $effect(() => {
    const rows = entries();
    untrack(() => {
      if (!rows.length) return keys.clear();
      const next = new Set<string>();
      for (const entry of rows) {
        next.add(entry.key);
        next.add('parent:' + entry.item.id);
      }
      for (const key of keys) if (!next.has(key)) keys.delete(key);
      for (const key of next) keys.add(key);
    });
  });
}

export function useShelfMembership() {
  const keys = getContext<SvelteSet<string> | undefined>(context);
  return (itemId: string, fileId?: string) => fileId
    ? keys?.has('attachment:' + fileId) || keys?.has('item:' + itemId)
    : keys?.has('parent:' + itemId);
}
