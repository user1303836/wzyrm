import type { Item, LinkEmbed } from './types';

export interface CachedLinkEntry {
  link: LinkEmbed;
  fromRefresh: boolean;
  baseMarkdown: string;
  baseText: string;
  baseBundleUrl: string;
  baseStyleUrl: string;
  itemSeq?: number;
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
  const bundleKey = `${link.archive_version ?? 0}|${link.capture_mode ?? ''}|${link.visual_bundle_url ?? ''}|${link.visual_style_url ?? ''}`;
  let h = 2166136261;
  for (const s of [md, text, mediaKey, omKey, bundleKey]) {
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
  const deferredHydration = new Map<
    string,
    { link: LinkEmbed; callbacks: Set<(item: Item, link: LinkEmbed) => void> }
  >();
  const attempted = new Set<string>();
  const revisionByKey = new Map<string, number>();
  const maxAppliedSeqByKey = new Map<string, number>();

  const cacheKey = (linkId: string, hubUrl = deps.getHubUrl()) => `${hubUrl}|${linkId}`;
  const nextRevision = (key: string) => {
    const rev = (revisionByKey.get(key) ?? 0) + 1;
    revisionByKey.set(key, rev);
    return rev;
  };
  const isStaleSeq = (key: string, seq?: number): boolean => {
    if (typeof seq !== 'number') return false;
    const prev = maxAppliedSeqByKey.get(key);
    return prev !== undefined && seq < prev;
  };
  const recordSeq = (key: string, seq?: number) => {
    if (typeof seq !== 'number') return;
    const prev = maxAppliedSeqByKey.get(key);
    if (prev === undefined || seq > prev) {
      maxAppliedSeqByKey.set(key, seq);
    }
  };

  function resolvedLinkEmbed(link: LinkEmbed): LinkEmbed {
    const cached = hydratedByKey.get(cacheKey(link.id));
    if (!cached) return link;
    const linkMd = link.article_markdown ?? '';
    const linkText = link.article_text ?? '';
    const linkBundle = link.visual_bundle_url ?? '';
    const linkStyle = link.visual_style_url ?? '';
    if (cached.fromRefresh) {
      if (
        linkMd === cached.baseMarkdown &&
        linkText === cached.baseText &&
        linkBundle === cached.baseBundleUrl &&
        linkStyle === cached.baseStyleUrl
      ) {
        return cached.link;
      }
      return link;
    }
    if (link.media_hydrated || linkMd !== cached.baseMarkdown) return link;
    return {
      ...link,
      media: cached.link.media ?? link.media,
      media_hydrated: cached.link.media_hydrated || link.media_hydrated,
      omissions: cached.link.omissions ?? link.omissions,
      archive_version: cached.link.archive_version ?? link.archive_version,
      capture_mode: cached.link.capture_mode ?? link.capture_mode,
      visual_bundle_url: cached.link.visual_bundle_url ?? link.visual_bundle_url,
      visual_style_url: cached.link.visual_style_url ?? link.visual_style_url
    };
  }

  function ensureLinkMediaCached(
    link?: LinkEmbed | null,
    onHydrated?: (item: Item, link: LinkEmbed) => void
  ): void {
    if (!link || !deps.needsHydration(link)) return;
    const hub = deps.getHubUrl();
    const key = cacheKey(link.id, hub);

    // Never race a lazy hydration fetch against an active explicit refresh on the same key.
    if (inflightRefresh.has(key)) {
      const existing = deferredHydration.get(key);
      if (existing) {
        existing.link = link;
        if (onHydrated) existing.callbacks.add(onHydrated);
      } else {
        const callbacks = new Set<(item: Item, link: LinkEmbed) => void>();
        if (onHydrated) callbacks.add(onHydrated);
        deferredHydration.set(key, { link, callbacks });
      }
      return;
    }

    if (attempted.has(key) || hydratedByKey.has(key)) return;

    const startRev = revisionByKey.get(key) ?? 0;
    const baseMarkdown = link.article_markdown ?? '';
    const baseText = link.article_text ?? '';
    const baseBundleUrl = link.visual_bundle_url ?? '';
    const baseStyleUrl = link.visual_style_url ?? '';

    let pending = inflightHydrate.get(key);
    if (!pending) {
      pending = deps.cacheLinkMedia(link.id)
        .then((res) => {
          if (
            deps.getHubUrl() !== hub ||
            inflightRefresh.has(key) ||
            (revisionByKey.get(key) ?? 0) !== startRev ||
            isStaleSeq(key, res?.item?.seq)
          ) {
            return null;
          }
          if (res?.link) {
            recordSeq(key, res?.item?.seq);
            hydratedByKey.set(key, {
              link: res.link,
              fromRefresh: false,
              baseMarkdown,
              baseText,
              baseBundleUrl,
              baseStyleUrl,
              itemSeq: res?.item?.seq
            });
          }
          attempted.add(key);
          return res;
        })
        .catch(() => {
          if (deps.getHubUrl() === hub && !inflightRefresh.has(key) && (revisionByKey.get(key) ?? 0) === startRev) {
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
      if (
        !res ||
        deps.getHubUrl() !== hub ||
        inflightRefresh.has(key) ||
        (revisionByKey.get(key) ?? 0) !== startRev ||
        isStaleSeq(key, res.item?.seq)
      ) {
        return;
      }
      if (res.item && res.link) {
        onHydrated?.(res.item, res.link);
      }
    });
  }

  function flushDeferredHydration(key: string, hub: string, latestLink?: LinkEmbed) {
    const deferred = deferredHydration.get(key);
    if (!deferred) return;
    deferredHydration.delete(key);
    if (deps.getHubUrl() !== hub) return;
    const candidate = latestLink ?? deferred.link;
    if (!deps.needsHydration(candidate)) return;
    if (deferred.callbacks.size === 0) {
      ensureLinkMediaCached(candidate);
      return;
    }
    for (const cb of deferred.callbacks) {
      ensureLinkMediaCached(candidate, cb);
    }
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
    const baseBundleUrl = link.visual_bundle_url ?? '';
    const baseStyleUrl = link.visual_style_url ?? '';
    let committedLink: LinkEmbed | undefined;

    const pending = deps.refreshLinkArticle(link.id)
      .then((res) => {
        if (
          deps.getHubUrl() !== hub ||
          (revisionByKey.get(key) ?? 0) !== startRev ||
          isStaleSeq(key, res?.item?.seq)
        ) {
          return null;
        }
        // Invalidate any hydration generation started before or during this refresh before committing.
        nextRevision(key);
        if (res?.link) {
          recordSeq(key, res?.item?.seq);
          committedLink = res.link;
          hydratedByKey.set(key, {
            link: res.link,
            fromRefresh: true,
            baseMarkdown,
            baseText,
            baseBundleUrl,
            baseStyleUrl,
            itemSeq: res?.item?.seq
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
          flushDeferredHydration(key, hub, committedLink);
        }
      });

    inflightRefresh.set(key, pending);
    return pending;
  }

  return { resolvedLinkEmbed, ensureLinkMediaCached, refreshLinkEmbed };
}
