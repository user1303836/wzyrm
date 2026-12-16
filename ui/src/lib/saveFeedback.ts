import { channelLabel, type ChannelIndex } from './channels.ts';
import type { Item } from './types';

export type SavedLink = { message: string; show: () => void; undo?: () => Promise<boolean> };

export function savedMessage(item: Item, channels: ChannelIndex) {
  const name = channelLabel(channels.resolve(item.channel_id) ?? item.channel_slug);
  return name ? `Saved to ${name}` : 'Saved';
}

export function saveFeedback(posts: Item[], channels: ChannelIndex, visible: (id: string) => boolean) {
  const newest = [...posts].reverse();
  const hidden = newest.find(post => !visible(post.id));
  const item = hidden ?? newest.find(post => post.routing_applied);
  if (!item) return;
  const rule = item.routing_applied;
  return {
    item,
    message: [hidden && savedMessage(item, channels), rule && `Applied ${rule.rule_name}`].filter(Boolean).join(' · '),
    actionLabel: hidden ? 'Show' : 'Undo'
  };
}

export function itemInViewport(viewport: HTMLElement | null | undefined, id: string) {
  if (!viewport) return false;
  const bounds = viewport.getBoundingClientRect();
  for (const row of viewport.querySelectorAll<HTMLElement>(`[data-item-id="${CSS.escape(id)}"]`)) {
    const rect = row.getBoundingClientRect();
    const top = Math.max(bounds.top, rect.top);
    const bottom = Math.min(bounds.bottom, rect.bottom);
    if (bottom <= top || !rect.width || getComputedStyle(row).visibility !== 'visible') continue;
    const hit = document.elementFromPoint(rect.left + rect.width / 2, (top + bottom) / 2);
    if (hit && row.contains(hit)) return true;
  }
  return false;
}
