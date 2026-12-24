import { SvelteMap } from 'svelte/reactivity';
import { cacheLinkMedia, getEffectiveHubUrl, refreshLinkArticle } from './api';
import { articleNeedsMediaHydration } from './article';
import { articleContentRevision, createArticleMediaController, type CachedLinkEntry } from './articleMediaController';

const controller = createArticleMediaController({
  getHubUrl: getEffectiveHubUrl,
  needsHydration: articleNeedsMediaHydration,
  cacheLinkMedia,
  refreshLinkArticle,
  createCacheMap: () => new SvelteMap<string, CachedLinkEntry>()
});

export { articleContentRevision };
export const resolvedLinkEmbed = controller.resolvedLinkEmbed;
export const ensureLinkMediaCached = controller.ensureLinkMediaCached;
export const refreshLinkEmbed = controller.refreshLinkEmbed;
