import type { Channel } from './types';

export interface ChannelMove {
  channel_id: string;
  category_id: string | null;
  before_id?: string;
}

export interface ChannelGroup {
  id: string | null;
  channels: Channel[];
}

export function dropChannel(id: string, group: ChannelGroup, slot: number): ChannelMove | undefined {
  const rows = group.channels;
  if (slot < 0 || slot > rows.length || rows[slot]?.id === id || rows[slot - 1]?.id === id) return;
  return { channel_id: id, category_id: group.id, before_id: rows[slot]?.id };
}

export function stepChannel(id: string, groups: ChannelGroup[], direction: -1 | 1) {
  const index = groups.findIndex(group => group.channels.some(ch => ch.id === id));
  if (index < 0) return;
  const group = groups[index];
  const row = group.channels.findIndex(ch => ch.id === id);
  if (group.channels[row + direction]) return dropChannel(id, group, direction < 0 ? row - 1 : row + 2);
  const next = groups[index + direction];
  if (next) return dropChannel(id, next, direction < 0 ? next.channels.length : 0);
}

export function applyChannelMove(channels: Channel[], move: ChannelMove) {
  const fixed = (ch: Channel) => ch.kind === 'scratchpad' || ch.slug === '_';
  const source = channels.find(ch => ch.id === move.channel_id);
  if (!source || fixed(source)) return channels;
  const rows = channels.filter(ch => ch !== source && !fixed(ch));
  let at = -1;
  rows.forEach((ch, index) => {
    if ((ch.category_id ?? null) !== move.category_id) return;
    if (!move.before_id) at = index + 1;
    else if (move.before_id === ch.id) at = index;
  });
  if (at < 0 && move.before_id) return channels;
  rows.splice(at < 0 ? rows.length : at, 0, { ...source, category_id: move.category_id });
  const ordered = rows.map((ch, i) => ch.position === i + 1 ? ch : { ...ch, position: i + 1 });
  return [...channels.filter(fixed), ...ordered];
}
