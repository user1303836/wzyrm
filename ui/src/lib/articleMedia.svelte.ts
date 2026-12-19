import { SvelteMap } from 'svelte/reactivity';
import { cacheLinkMedia, getEffectiveHubUrl } from './api';
import { articleNeedsMediaHydration } from './article';
import type { Item, LinkEmbed } from './types';

const hydratedByKey = new SvelteMap<string, LinkEmbed>();
const inflight = new Map<string, Promise<{ link: LinkEmbed; item: Item } | null>>();
const attempted = new Set<string>();

function cacheKey(linkId: string): string {
  return `${getEffectiveHubUrl()}|${linkId}`;
}

export function resolvedLinkEmbed(link: LinkEmbed): LinkEmbed {
  if (link.media_hydrated) return link;
  const cached = hydratedByKey.get(cacheKey(link.id));
  if (!cached) return link;
  return {
    ...link,
    media: cached.media ?? link.media,
    media_hydrated: cached.media_hydrated || link.media_hydrated
  };
}

export function ensureLinkMediaCached(
  link?: LinkEmbed | null,
  onHydrated?: (item: Item, link: LinkEmbed) => void
): void {
  if (!link || !articleNeedsMediaHydration(link)) return;
  const key = cacheKey(link.id);
  if (attempted.has(key) || hydratedByKey.has(key)) return;

  let pending = inflight.get(key);
  if (!pending) {
    pending = cacheLinkMedia(link.id)
      .then((res) => {
        if (res?.link) {
          hydratedByKey.set(key, res.link);
        }
        attempted.add(key);
        return res;
      })
      .catch(() => {
        attempted.add(key);
        return null;
      })
      .finally(() => {
        inflight.delete(key);
      });
    inflight.set(key, pending);
  }

  void pending.then((res) => {
    if (res?.item && res?.link) {
      onHydrated?.(res.item, res.link);
    }
  });
}
