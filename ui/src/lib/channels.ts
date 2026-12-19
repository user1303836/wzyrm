import type { Channel, ChannelMergedEvent, ChannelRedirects, Item, NavTarget, QueuedDrop } from './types';

export type ChannelUpdate = Channel & { old_slug?: string };

export function channelLabel(channel?: string | Pick<Channel, 'slug' | 'name'>, hash = true): string {
  if (!channel) return '';
  const slug = typeof channel === 'string' ? channel : channel.slug;
  if (slug === '_' || slug === '#_') return 'Scratchpad';
  const name = typeof channel === 'string' ? slug : channel.name?.trim().replace(/^#/, '') || slug;
  return hash ? `#${name}` : name;
}

export function isPermanentChannel(channel: Channel) {
  return channel.kind !== 'scratchpad' && channel.slug !== '_' && !channel.default_ttl_sec;
}

export function permanentDestination(channels: Channel[]) {
  return channels.find(c => c.slug === 'general' && isPermanentChannel(c)) ?? channels.find(isPermanentChannel);
}

export function defaultNavigation(channels: Channel[]): NavTarget {
  const target = permanentDestination(channels);
  return target ? { kind: 'channel', slug: target.slug } : { kind: 'lens', lens: 'everything' };
}

export function displayChannels(channels: Channel[]) {
  return channels.map((ch) => ch.kind === 'scratchpad' ? { ...ch, name: channelLabel(ch.slug) } : ch);
}

export function mergeChannel(channels: Channel[], update: ChannelUpdate): Channel[] {
  const previous = channels.find((ch) => ch.id === update.id);
  // PATCH and WebSocket delivery can race, including across successive renames.
  if (!previous || (update.old_slug && update.old_slug !== previous.slug)) return channels;
  const { old_slug, ...channel } = update;
  return channels.map((ch) => ch === previous ? { ...channel, threads: channel.threads ?? ch.threads } : ch);
}

export function applyChannelMerge(channels: Channel[], merged: ChannelMergedEvent): Channel[] {
  const target = merged.target_channel;
  if (!target?.id || !target.slug) return channels;
  const removed = new Set((merged.removed_channel_ids ?? []).filter((id) => id !== target.id));
  let replaced = false;
  const next: Channel[] = [];
  for (const ch of channels) {
    if (removed.has(ch.id)) continue;
    if (ch.id === target.id) {
      next.push({ ...target, threads: target.threads ?? ch.threads });
      replaced = true;
    } else {
      next.push(ch);
    }
  }
  if (!replaced) {
    const insertAt = next.findIndex(
      (ch) => ch.kind !== 'scratchpad' && (ch.position > target.position || (ch.position === target.position && ch.id > target.id))
    );
    if (insertAt < 0) next.push(target);
    else next.splice(insertAt, 0, target);
  }
  return next;
}

export function mergeChannelRedirects(
  existing: ChannelRedirects | undefined,
  merged: ChannelMergedEvent
): ChannelRedirects {
  const targetId = merged.target_channel.id;
  const targetSlug = merged.target_channel.slug.toLowerCase();
  const by_id: Record<string, string> = { ...(existing?.by_id ?? {}) };
  const by_slug: Record<string, string> = { ...(existing?.by_slug ?? {}) };
  const removedIds = new Set<string>(merged.removed_channel_ids ?? []);
  for (const src of merged.merged_channels ?? []) {
    if (src.id && src.id !== targetId) removedIds.add(src.id);
  }
  for (const [k, v] of Object.entries(by_id)) {
    if (removedIds.has(v)) by_id[k] = targetId;
  }
  for (const [k, v] of Object.entries(by_slug)) {
    if (removedIds.has(v)) by_slug[k] = targetId;
  }
  for (const id of removedIds) {
    if (id && id !== targetId) by_id[id] = targetId;
  }
  for (const src of merged.merged_channels ?? []) {
    const slug = src.slug?.toLowerCase();
    if (slug && slug !== targetSlug) by_slug[slug] = targetId;
  }
  for (const slug of merged.removed_channel_slugs ?? []) {
    const s = slug?.toLowerCase();
    if (s && s !== targetSlug) by_slug[s] = targetId;
  }
  delete by_id[targetId];
  delete by_slug[targetSlug];
  return { by_id, by_slug };
}

export function clearSlugRedirect(
  existing: ChannelRedirects | undefined,
  slug?: string
): ChannelRedirects | undefined {
  if (!existing || !slug) return existing;
  const lower = slug.toLowerCase();
  if (!(lower in existing.by_slug)) return existing;
  const by_slug = { ...existing.by_slug };
  delete by_slug[lower];
  return { by_id: existing.by_id, by_slug };
}

export function channelIndex(channels: Channel[], previous: Channel[] = [], redirects?: ChannelRedirects) {
  const byId = new Map(channels.map((ch) => [ch.id, ch]));
  const bySlug = new Map(channels.map((ch) => [ch.slug, ch]));
  const byLowerSlug = new Map(channels.map((ch) => [ch.slug.toLowerCase(), ch]));
  const remappedIds = new Map<string, string>();
  const rawById = redirects?.by_id ?? {};

  function resolveRedirectId(id: string): string | undefined {
    if (byId.has(id)) return id;
    const seen = new Set<string>([id]);
    let cur = rawById[id];
    for (let hop = 0; hop < 16 && cur; hop++) {
      if (byId.has(cur)) return cur;
      if (seen.has(cur)) return undefined;
      seen.add(cur);
      cur = rawById[cur];
    }
    return undefined;
  }

  for (const oldId of Object.keys(rawById)) {
    if (byId.has(oldId)) continue;
    const targetId = resolveRedirectId(oldId);
    if (targetId && targetId !== oldId) remappedIds.set(oldId, targetId);
  }

  const renamed = new Map<string, string>();
  for (const ch of previous) {
    const direct = byId.get(ch.id);
    if (direct && direct.slug !== ch.slug) {
      renamed.set(ch.slug, direct.slug);
      continue;
    }
    const targetId = remappedIds.get(ch.id);
    const merged = targetId ? byId.get(targetId) : undefined;
    if (merged && !byLowerSlug.has(ch.slug.toLowerCase()) && merged.slug !== ch.slug) {
      renamed.set(ch.slug, merged.slug);
    }
  }
  for (const [oldSlug, rawTargetId] of Object.entries(redirects?.by_slug ?? {})) {
    const lower = oldSlug.toLowerCase();
    if (byLowerSlug.has(lower)) continue;
    const targetId = resolveRedirectId(rawTargetId);
    const target = targetId ? byId.get(targetId) : undefined;
    if (target && lower !== target.slug.toLowerCase() && !renamed.has(oldSlug)) {
      renamed.set(oldSlug, target.slug);
    }
  }

  function lookupSlug(slug: string) {
    return renamed.get(slug) ?? renamed.get(slug.toLowerCase());
  }

  function resolve(id?: string, slug?: string) {
    if (id) {
      const direct = byId.get(id);
      if (direct) return direct;
      const mapped = remappedIds.get(id);
      return mapped ? byId.get(mapped) : undefined;
    }
    if (!slug) return undefined;
    const direct = bySlug.get(slug);
    if (direct) return direct;
    const nextSlug = lookupSlug(slug);
    return nextSlug ? bySlug.get(nextSlug) : undefined;
  }

  function resolveId(id: string): string {
    return remappedIds.get(id) ?? id;
  }

  function item(row: Item): Item {
    const target = resolve(row.channel_id, row.channel_slug);
    let next = row;
    if (target) {
      const nextId = row.channel_id && target.id !== row.channel_id ? target.id : row.channel_id;
      const nextSlug = target.slug !== row.channel_slug ? target.slug : row.channel_slug;
      if (nextId !== row.channel_id || nextSlug !== row.channel_slug) {
        next = { ...row, ...(row.channel_id ? { channel_id: nextId } : {}), channel_slug: nextSlug };
      }
    }
    if (row.refs?.length) {
      const refs = row.refs.map((ref) => {
        if (!ref.target) return ref;
        const resolved = item(ref.target);
        return resolved === ref.target ? ref : { ...ref, target: resolved };
      });
      if (refs.some((ref, i) => ref !== row.refs![i])) next = { ...next, refs };
    }
    return next;
  }

  function drop(value: QueuedDrop): QueuedDrop {
    // Early queues copied the slug into both fields. A real ID must never follow a reused slug.
    const id = value.channelId === value.channelSlug ? undefined : value.channelId;
    const channel = resolve(id, value.channelSlug);
    if (!channel) return value;
    const nextDraftKey =
      value.draftKey && value.channelId && value.draftKey === `channel:${value.channelId}` && channel.id !== value.channelId
        ? `channel:${channel.id}`
        : value.draftKey;
    if (channel.slug === value.channelSlug && channel.id === value.channelId && nextDraftKey === value.draftKey) return value;
    return {
      ...value,
      channelSlug: channel.slug,
      channelId: channel.id,
      ...(nextDraftKey !== undefined ? { draftKey: nextDraftKey } : {})
    };
  }

  function feedKey(key: string) {
    return key.replace(/^ch:([^:]+):/, (_, slug) => `ch:${lookupSlug(slug) ?? slug}:`);
  }

  function query(value: string): string {
    // Match the hub's search tokenizer, including quoted phrases and CSV scopes.
    let changed = false;
    const rewritten = value.replace(/(?:[^" \t\n]|"[^"]*"?)+/g, (token) => {
      if (!/^(in|channel):/i.test(token)) return token;
      const colon = token.indexOf(':');
      const head = token.slice(0, colon + 1);
      const list = token.slice(colon + 1);
      let tokenChanged = false;
      const replaced = list.replace(/(^["']*|,)(\s*#?)([\w-]+)(?=\s*(?:,|["']*$))/g,
        (part, start, prefix, slug) => {
          const next = lookupSlug(slug);
          if (!next) return part;
          tokenChanged = true;
          return start + prefix + next;
        });
      if (!tokenChanged) return token;
      changed = true;
      // Deduplicate repeated slugs inside the same CSV list (e.g. in:#a,#b -> in:#c).
      const leadQuote = replaced.match(/^["']+/)?.[0] ?? '';
      const tailQuote = replaced.match(/["']+$/)?.[0] ?? '';
      const inner = replaced.slice(leadQuote.length, tailQuote ? -tailQuote.length : undefined);
      if (!inner.includes(',')) return head + replaced;
      const seen = new Set<string>();
      const parts: string[] = [];
      for (const piece of inner.split(',')) {
        const match = piece.match(/^(\s*#?)([\w-]+)(\s*)$/);
        if (!match) {
          parts.push(piece);
          continue;
        }
        const key = match[2].toLowerCase();
        if (seen.has(key)) continue;
        seen.add(key);
        parts.push(piece);
      }
      return head + leadQuote + parts.join(',') + tailQuote;
    });
    if (!changed) return value;
    // Deduplicate separate single-channel scope tokens that collapsed to the same slug (e.g. in:#a in:#b -> in:#c).
    const seenSingle = new Set<string>();
    const pieces = rewritten.match(/(?:[^" \t\n]|"[^"]*"?)+|[ \t\n]+/g);
    if (!pieces) return rewritten;
    const out: string[] = [];
    for (let i = 0; i < pieces.length; i++) {
      const part = pieces[i];
      const single = part.match(/^(?:in|channel):["']?#?([\w-]+)["']?$/i);
      if (single) {
        const key = single[1].toLowerCase();
        if (seenSingle.has(key)) {
          if (out.length && /^[ \t\n]+$/.test(out[out.length - 1])) out.pop();
          continue;
        }
        seenSingle.add(key);
      }
      out.push(part);
    }
    return out.join('').trim();
  }

  function nav(target: NavTarget): NavTarget {
    if (target.kind === 'view') {
      const next = query(target.view.query);
      return next === target.view.query ? target : { ...target, view: { ...target.view, query: next } };
    }
    if (target.kind !== 'channel') return target;
    if (bySlug.has(target.slug)) return target;
    const slug = lookupSlug(target.slug);
    return slug ? { ...target, slug } : target;
  }

  const hasRemaps = renamed.size > 0 || remappedIds.size > 0;
  return { renamed, remappedIds, hasRemaps, resolve, resolveId, item, drop, feedKey, nav, query };
}

export type ChannelIndex = ReturnType<typeof channelIndex>;
