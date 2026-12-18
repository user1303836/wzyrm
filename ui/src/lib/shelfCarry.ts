import { channelLabel } from './channels';
import { updateDragPreview, watchDragReset } from './dragPreview';
import { isOutboundDragActive, onFileDragStarted } from './native';
import type { Attachment, Channel, Thread } from './types';

export const shelfCarryType = 'application/x-wzyrm-shelf-carry';

type Destination = { channel: Channel; thread?: Thread };

function destination(target: Element, channels: Channel[]): Destination | undefined {
  const { channelDropSlug, sidebarThread } = (target as HTMLElement).dataset;
  if (channelDropSlug) {
    const channel = channels.find(c => c.slug === channelDropSlug);
    if (channel) return { channel };
  }
  if (sidebarThread) {
    for (const channel of channels) {
      const thread = channel.threads?.find(t => t.id === sidebarThread && t.channel_id === channel.id && !t.archived);
      if (thread) return { channel, thread };
    }
  }
}

// The browser marker identifies this drag only. The ordered references never come from an external drop payload.
export function watchShelfCarry(transfer: DataTransfer | null, files: Attachment[],
  channels: () => Channel[], deliver: (target: Destination) => void) {
  const events = new AbortController();
  const options = { signal: events.signal, capture: true };
  const token = crypto.randomUUID?.() ?? String(Math.random());
  transfer?.setData(shelfCarryType, token);
  const available = files.filter(file => !file.source_offline);
  let ready = false;
  const stop = transfer ? null : onFileDragStarted(dragged => {
    ready = dragged.length === available.length && dragged.every((file, i) => file.id === available[i].id);
  });
  let marked: HTMLElement | undefined;

  function highlight(row?: HTMLElement, target?: Destination) {
    if (marked === row) return;
    marked?.removeAttribute('data-shelf-destination');
    marked = row;
    if (row && target) row.dataset.shelfDestination = '';
    if (transfer) {
      const name = target?.thread?.title || (target && channelLabel(target.channel));
      updateDragPreview({ subtitle: name ? 'Send references to ' + name : 'Drag to export', subtitleTone: name ? 'accent' : 'default' });
    }
  }

  function end() {
    highlight();
    events.abort();
    stop?.();
  }

  function drag(e: DragEvent) {
    const data = e.dataTransfer;
    if (!data || !isOutboundDragActive()) return;
    if (transfer ? !data.types.includes(shelfCarryType) : !ready || !data.types.includes('Files')) return;
    const row = e.target instanceof Element && e.target.closest<HTMLElement>('[data-channel-drop-slug], [data-sidebar-thread]');
    const target = row && destination(row, channels());
    if (!row || !target) return highlight();
    e.preventDefault();
    e.stopPropagation();
    data.dropEffect = 'copy';
    if (e.type !== 'drop') return highlight(row, target);
    const matches = transfer ? data.getData(shelfCarryType) === token :
      data.files.length === available.length && available.every((file, i) => file.filename === data.files[i].name);
    end();
    if (matches) deliver(target);
  }

  watchDragReset(end, events);
  window.addEventListener('dragover', drag, options);
  window.addEventListener('dragenter', drag, options);
  window.addEventListener('dragleave', e => { if (!e.relatedTarget) highlight(); }, options);
  window.addEventListener('drop', drag, options);
  window.addEventListener('drop', end, options);
  window.addEventListener('dragend', end, options);
  window.addEventListener('keydown', e => { if (e.key === 'Escape') end(); }, options);
  window.addEventListener('pointermove', e => { if (!e.buttons && !isOutboundDragActive()) end(); }, options);
  return end;
}
