import type { Channel } from './types';

export function isMergeableChannel(channel: Pick<Channel, 'kind' | 'slug'>): boolean {
  return channel.kind !== 'scratchpad' && channel.slug !== '_';
}

export function normalizeChannelDisplayName(raw: string): string {
  return raw.trim().replace(/^#+/, '').trim();
}

export function slugifyMergeName(rawName: string): { slug: string; nonLatinFallback: boolean } {
  const displayName = normalizeChannelDisplayName(rawName);
  if (!displayName) return { slug: '', nonLatinFallback: false };
  const decomposed = displayName.toLowerCase().normalize('NFD');
  let out = '';
  let prevDash = false;
  for (const ch of decomposed) {
    if (/\p{Mn}/u.test(ch)) continue;
    if ((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch === '_') {
      out += ch;
      prevDash = false;
    } else if (ch === '-' || ch === ' ' || ch === '/') {
      if (!prevDash && out.length > 0) {
        out += '-';
        prevDash = true;
      }
    }
  }
  const ascii = out.replace(/^-+|-+$/g, '').slice(0, 64).replace(/-+$/g, '');
  if (ascii) return { slug: ascii, nonLatinFallback: false };
  const hasMeaningful = /[\p{L}\p{N}\p{S}]/u.test(displayName);
  return { slug: '', nonLatinFallback: hasMeaningful };
}

export interface MergeNameValidation {
  valid: boolean;
  displayName: string;
  slug: string;
  nonLatinFallback: boolean;
  error?: string;
  conflictChannel?: Channel;
  reusingChannel?: Channel;
}

export function validateMergeName(
  rawName: string,
  sources: Channel[],
  allChannels: Channel[]
): MergeNameValidation {
  if (/[\u0000-\u001F\u007F]/.test(rawName)) {
    return { valid: false, displayName: normalizeChannelDisplayName(rawName), slug: '', nonLatinFallback: false, error: 'Channel name cannot contain control characters.' };
  }
  const displayName = normalizeChannelDisplayName(rawName);
  if (!displayName) {
    return { valid: false, displayName: '', slug: '', nonLatinFallback: false, error: 'Enter a name for the merged channel.' };
  }
  const runeCount = Array.from(displayName).length;
  if (runeCount > 100) {
    return { valid: false, displayName, slug: '', nonLatinFallback: false, error: 'Channel name must be 100 characters or fewer.' };
  }
  if (displayName === '_') {
    return { valid: false, displayName, slug: '_', nonLatinFallback: false, error: 'Scratchpad slug “_” is reserved.' };
  }
  if (!/[\p{L}\p{N}\p{S}]/u.test(displayName)) {
    return { valid: false, displayName, slug: '', nonLatinFallback: false, error: 'Channel name must include at least one letter, number, or symbol.' };
  }
  const { slug, nonLatinFallback } = slugifyMergeName(displayName);
  if (slug === '_') {
    return { valid: false, displayName, slug, nonLatinFallback: false, error: 'Scratchpad slug “_” is reserved.' };
  }
  const sourceIds = new Set(sources.map((ch) => ch.id));
  const lowerSlug = slug.toLowerCase();
  const lowerName = displayName.toLowerCase();
  const matchesSlug = (ch: Channel, candidate: string) => Boolean(candidate) && ch.slug.toLowerCase() === candidate;
  const matchesName = (ch: Channel) => normalizeChannelDisplayName(ch.name).toLowerCase() === lowerName;

  let reusingChannel = sources.find((ch) => matchesSlug(ch, lowerSlug));
  if (!reusingChannel) {
    const nameMatches = sources.filter(matchesName);
    if (nameMatches.length === 1) reusingChannel = nameMatches[0];
  }

  const effectiveSlug = reusingChannel?.slug ?? slug;
  const effectiveLowerSlug = effectiveSlug.toLowerCase();
  const conflictChannel = allChannels.find(
    (ch) => !sourceIds.has(ch.id) && (matchesSlug(ch, effectiveLowerSlug) || matchesName(ch))
  );
  if (conflictChannel) {
    return {
      valid: false,
      displayName,
      slug: conflictChannel.slug,
      nonLatinFallback: false,
      conflictChannel,
      error: `Channel #${conflictChannel.slug} already exists. Include it in the merge or choose a different name.`
    };
  }
  return {
    valid: true,
    displayName,
    slug: effectiveSlug,
    nonLatinFallback: !reusingChannel && nonLatinFallback,
    reusingChannel
  };
}

export interface ChannelSelectionResult {
  selected: Set<string>;
  anchorId: string | null;
}

export function updateChannelSelection(
  current: Set<string>,
  anchorId: string | null,
  clickedId: string,
  orderedIds: string[],
  opts: { metaOrCtrl: boolean; shift: boolean; activeChannelId?: string | null }
): ChannelSelectionResult {
  if (!orderedIds.includes(clickedId)) {
    return { selected: new Set(current), anchorId };
  }
  if (opts.shift) {
    const effectiveAnchor =
      (anchorId && orderedIds.includes(anchorId) ? anchorId : null) ??
      (opts.activeChannelId && orderedIds.includes(opts.activeChannelId) ? opts.activeChannelId : null) ??
      clickedId;
    const from = orderedIds.indexOf(effectiveAnchor);
    const to = orderedIds.indexOf(clickedId);
    const next = opts.metaOrCtrl ? new Set(current) : new Set<string>();
    const [lo, hi] = from <= to ? [from, to] : [to, from];
    for (let i = lo; i <= hi; i++) next.add(orderedIds[i]);
    return { selected: next, anchorId: effectiveAnchor };
  }
  if (opts.metaOrCtrl) {
    const next = new Set(current);
    if (next.has(clickedId)) next.delete(clickedId);
    else next.add(clickedId);
    return {
      selected: next,
      anchorId: next.has(clickedId) ? clickedId : next.size > 0 ? [...next].at(-1)! : null
    };
  }
  return { selected: new Set<string>(), anchorId: clickedId };
}

export function pruneChannelSelection(selected: Set<string>, validIds: Iterable<string>): Set<string> {
  if (!selected.size) return selected;
  const valid = new Set(validIds);
  let changed = false;
  const next = new Set<string>();
  for (const id of selected) {
    if (valid.has(id)) next.add(id);
    else changed = true;
  }
  return changed ? next : selected;
}
