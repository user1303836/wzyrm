import type { Channel, Item, NavTarget, QueuedDrop } from './types';

export type ChannelUpdate = Channel & { old_slug?: string };

export function channelLabel(slug?: string, hash = true): string {
  if (!slug) return '';
  if (slug === '_' || slug === '#_') return 'Scratchpad';
  return hash ? `#${slug}` : slug;
}

export function permanentDestination(channels: Channel[]) {
  const permanent = (c: Channel) => c.kind !== 'scratchpad' && c.slug !== '_' && !c.default_ttl_sec;
  return channels.find(c => c.slug === 'general' && permanent(c)) ?? channels.find(permanent);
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

export function channelIndex(channels: Channel[], previous: Channel[] = []) {
  const byId = new Map(channels.map((ch) => [ch.id, ch.slug]));
  const renamed = new Map<string, string>();
  for (const ch of previous) {
    const slug = byId.get(ch.id);
    if (slug && slug !== ch.slug) renamed.set(ch.slug, slug);
  }

  function item(row: Item): Item {
    const slug = byId.get(row.channel_id) ?? renamed.get(row.channel_slug ?? '');
    let next = slug && slug !== row.channel_slug ? { ...row, channel_slug: slug } : row;
    if (row.refs?.length) {
      const refs = row.refs.map((ref) => {
        if (!ref.target) return ref;
        const target = item(ref.target);
        return target === ref.target ? ref : { ...ref, target };
      });
      if (refs.some((ref, i) => ref !== row.refs![i])) next = { ...next, refs };
    }
    return next;
  }

  function drop(value: QueuedDrop): QueuedDrop {
    const slug = byId.get(value.channelId) ?? renamed.get(value.channelSlug);
    if (!slug || slug === value.channelSlug) return value;
    const id = channels.find((ch) => ch.slug === slug)?.id ?? value.channelId;
    return { ...value, channelSlug: slug, channelId: id };
  }

  function feedKey(key: string) {
    return key.replace(/^ch:([^:]+):/, (_, slug) => `ch:${renamed.get(slug) ?? slug}:`);
  }

  function query(value: string): string {
    // Match the hub's search tokenizer, including quoted phrases and CSV scopes.
    return value.replace(/(?:[^" \t\n]|"[^"]*"?)+/g, (token) => {
      if (!/^(in|channel):/i.test(token)) return token;
      const colon = token.indexOf(':');
      const list = token.slice(colon + 1);
      return token.slice(0, colon + 1) + list.replace(/(^["']*|,)(\s*#?)([\w-]+)(?=\s*(?:,|["']*$))/g,
        (part, start, prefix, slug) => {
          const next = renamed.get(slug.toLowerCase());
          return next ? start + prefix + next : part;
        });
    });
  }

  function nav(target: NavTarget): NavTarget {
    if (target.kind === 'view') {
      const next = query(target.view.query);
      return next === target.view.query ? target : { ...target, view: { ...target.view, query: next } };
    }
    if (target.kind !== 'channel') return target;
    const slug = renamed.get(target.slug);
    return slug ? { ...target, slug } : target;
  }

  return { renamed, item, drop, feedKey, nav, query };
}

export type ChannelIndex = ReturnType<typeof channelIndex>;
