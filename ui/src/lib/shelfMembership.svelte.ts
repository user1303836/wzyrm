import ShelfBadge from '../components/ShelfBadge.svelte';
import { getContext, mount, setContext, unmount, untrack, type ComponentProps } from 'svelte';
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

const badges = new Map<Element, (visible: boolean) => void>();
let observer: IntersectionObserver | undefined;

// Selecting a long Grid range should create badges only for cards near the viewport.
export function shelfBadge(props: ComponentProps<typeof ShelfBadge>) {
  return (node: HTMLElement) => {
    observer ??= new IntersectionObserver(changes => {
      for (const entry of changes) badges.get(entry.target)?.(entry.isIntersecting);
    }, { rootMargin: '100px' });
    let badge: ReturnType<typeof mount> | undefined;
    function update(visible: boolean) {
      if (visible && !badge) badge = mount(ShelfBadge, { target: node, props });
      else if (!visible && badge) {
        void unmount(badge);
        badge = undefined;
      }
    }
    badges.set(node, update);
    observer.observe(node);
    return () => {
      update(false);
      observer?.unobserve(node);
      badges.delete(node);
      if (!badges.size) {
        observer?.disconnect();
        observer = undefined;
      }
    };
  };
}
