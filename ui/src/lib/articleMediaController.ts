import type { Item, LinkEmbed } from './types';

export interface CachedLinkEntry {
  link: LinkEmbed;
  fromRefresh: boolean;
  baseMarkdown: string;
  baseText: string;
}

export interface ArticleMediaDeps {
  getHubUrl: () => string;
  needsHydration: (link: LinkEmbed) => boolean;
  cacheLinkMedia: (linkId: string) => Promise<{ link: LinkEmbed; item: Item }>;
  refreshLinkArticle: (linkId: string) => Promise<{ link: LinkEmbed; item: Item }>;
  createCacheMap?: () => Map<string, CachedLinkEntry>;
}

export function articleContentRevision(link?: Partial<LinkEmbed> | null): string {
  if (!link) return '';
  const md = link.article_markdown ?? '';
  const text = link.article_text ?? '';
  const mediaKey = (link.media ?? []).map((m) => `${m.url}:${m.blob_url}`).join(',');
  const omKey = (link.omissions ?? []).map((o) => `${o.id}:${o.kind}`).join(',');
  let h = 2166136261;
  for (const s of [md, text, mediaKey, omKey]) {
    for (let i = 0; i < s.length; i++) {
      h = Math.imul(h ^ s.charCodeAt(i), 16777619) >>> 0;
    }
    h = Math.imul(h ^ 0xff, 16777619) >>> 0;
  }
  return `${link.id ?? ''}|${link.media_hydrated ? 1 : 0}|${md.length}|${text.length}|${h.toString(16)}`;
}

export function createArticleMediaController(deps: ArticleMediaDeps) {
  const hydratedByKey = deps.createCacheMap ? deps.createCacheMap() : new Map<string, CachedLinkEntry>();
  const inflightHydrate = new Map<string, Promise<{ link: LinkEmbed; item: Item } | null>>();
  const inflightRefresh = new Map<string, Promise<{ link: LinkEmbed; item: Item } | null>>();
  const attempted = new Set<string>();
  const revisionByKey = new Map<string, number>();

  const cacheKey = (linkId: string, hubUrl = deps.getHubUrl()) => `${hubUrl}|${linkId}`;
  const nextRevision = (key: string) => {
    const rev = (revisionByKey.get(key) ?? 0) + 1;
    revisionByKey.set(key, rev);
    return rev;
  };

  function resolvedLinkEmbed(link: LinkEmbed): LinkEmbed {
    const cached = hydratedByKey.get(cacheKey(link.id));
    if (!cached) return link;
    const linkMd = link.article_markdown ?? '';
    const linkText = link.article_text ?? '';
    if (cached.fromRefresh) {
      if (linkMd === cached.baseMarkdown && linkText === cached.baseText) {
        return cached.link;
      }
      return link;
    }
    if (link.media_hydrated || linkMd !== cached.baseMarkdown) return link;
    return {
      ...link,
      media: cached.link.media ?? link.media,
      media_hydrated: cached.link.media_hydrated || link.media_hydrated,
      omissions: cached.link.omissions ?? link.omissions
    };
  }

  function ensureLinkMediaCached(
    link?: LinkEmbed | null,
    onHydrated?: (item: Item, link: LinkEmbed) => void
  ): void {
    if (!link || !deps.needsHydration(link)) return;
    const hub = deps.getHubUrl();
    const key = cacheKey(link.id, hub);
    if (attempted.has(key) || hydratedByKey.has(key)) return;

    const startRev = revisionByKey.get(key) ?? 0;
    const baseMarkdown = link.article_markdown ?? '';
    const baseText = link.article_text ?? '';

    let pending = inflightHydrate.get(key);
    if (!pending) {
      pending = deps.cacheLinkMedia(link.id)
        .then((res) => {
          if (deps.getHubUrl() !== hub || (revisionByKey.get(key) ?? 0) !== startRev) {
            return null;
          }
          if (res?.link) {
            hydratedByKey.set(key, {
              link: res.link,
              fromRefresh: false,
              baseMarkdown,
              baseText
            });
          }
          attempted.add(key);
          return res;
        })
        .catch(() => {
          if (deps.getHubUrl() === hub && (revisionByKey.get(key) ?? 0) === startRev) {
            attempted.add(key);
          }
          return null;
        })
        .finally(() => {
          if (inflightHydrate.get(key) === pending) {
            inflightHydrate.delete(key);
          }
        });
      inflightHydrate.set(key, pending);
    }

    void pending.then((res) => {
      if (deps.getHubUrl() !== hub || (revisionByKey.get(key) ?? 0) !== startRev) return;
      if (res?.item && res?.link) {
        onHydrated?.(res.item, res.link);
      }
    });
  }

  async function refreshLinkEmbed(
    link: LinkEmbed,
    onRefreshed?: (item: Item, link: LinkEmbed) => void
  ): Promise<{ link: LinkEmbed; item: Item } | null> {
    const hub = deps.getHubUrl();
    const key = cacheKey(link.id, hub);
    const existing = inflightRefresh.get(key);
    if (existing) return existing;

    attempted.delete(key);
    const startRev = nextRevision(key);
    const baseMarkdown = link.article_markdown ?? '';
    const baseText = link.article_text ?? '';

    const pending = deps.refreshLinkArticle(link.id)
      .then((res) => {
        if (deps.getHubUrl() !== hub || (revisionByKey.get(key) ?? 0) !== startRev) {
          return null;
        }
        if (res?.link) {
          hydratedByKey.set(key, {
            link: res.link,
            fromRefresh: true,
            baseMarkdown,
            baseText
          });
          attempted.add(key);
        }
        if (res?.item && res?.link) {
          onRefreshed?.(res.item, res.link);
        }
        return res;
      })
      .finally(() => {
        if (inflightRefresh.get(key) === pending) {
          inflightRefresh.delete(key);
        }
      });

    inflightRefresh.set(key, pending);
    return pending;
  }

  return { resolvedLinkEmbed, ensureLinkMediaCached, refreshLinkEmbed };
}
