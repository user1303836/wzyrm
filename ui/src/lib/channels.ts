import type { Channel, Item, NavTarget, QueuedDrop } from './types';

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

export function channelIndex(channels: Channel[], previous: Channel[] = []) {
  const byId = new Map(channels.map((ch) => [ch.id, ch]));
  const bySlug = new Map(channels.map((ch) => [ch.slug, ch]));
  const renamed = new Map<string, string>();
  for (const ch of previous) {
    const slug = byId.get(ch.id)?.slug;
    if (slug && slug !== ch.slug) renamed.set(ch.slug, slug);
  }

  function resolve(id?: string, slug?: string) {
    if (id) return byId.get(id);
    return slug ? bySlug.get(renamed.get(slug) ?? slug) : undefined;
  }

  function item(row: Item): Item {
    const slug = resolve(row.channel_id, row.channel_slug)?.slug;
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
    // Early queues copied the slug into both fields. A real ID must never follow a reused slug.
    const id = value.channelId === value.channelSlug ? undefined : value.channelId;
    const channel = resolve(id, value.channelSlug);
    if (!channel || (channel.slug === value.channelSlug && channel.id === value.channelId)) return value;
    return { ...value, channelSlug: channel.slug, channelId: channel.id };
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

  return { renamed, resolve, item, drop, feedKey, nav, query };
}

export type ChannelIndex = ReturnType<typeof channelIndex>;
