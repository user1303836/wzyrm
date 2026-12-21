import { fetchItem } from './api';
import { isInternalMoveDragActive, isWorkspaceDragActive, updateDragPreview, watchDragReset } from './dragPreview';
import { checkNativeOutboundDragActive, isOutboundDragActive, isTauri, onFileDragStarted, shouldIgnoreFileDrop } from './native';
import { shelfCarryType } from './shelfCarry';
import { shelfEntry, type ShelfTarget } from './shelf';
import type { Attachment, Item } from './types';

interface DragSource {
  targets: ShelfTarget[];
  names: string[];
  ids: string;
}

interface DropOptions {
  library: string;
  detached: boolean;
  show: (state: 'files' | 'items' | null, over: boolean) => void;
  receive: (targets: ShelfTarget[]) => void;
  save: (files: File[]) => void;
}

function targetsFor(files: readonly Attachment[]): DragSource {
  return {
    targets: files.map(file => ({
      item_id: file.item_id,
      attachment_id: file.id === 'note-' + file.item_id || file.id === 'region-' + file.item_id ? undefined : file.id
    })),
    names: files.map(file => file.filename),
    ids: files.map(file => file.id).join(',')
  };
}

export async function collectTargets(targets: ShelfTarget[], available: Item[], signal: AbortSignal) {
  const items = new Map(available.map(item => [item.id, item]));
  const ids = new Set(targets.map(target => target.item_id));
  const missing = [...ids].filter(id => !items.has(id)).values();
  async function fetchMissing() {
    for (const id of missing) {
      signal.throwIfAborted();
      items.set(id, await fetchItem(id, signal));
    }
  }
  await Promise.all(Array.from({ length: Math.min(4, ids.size) }, fetchMissing));
  signal.throwIfAborted();
  return targets.map(({ item_id, attachment_id }) => {
    const item = items.get(item_id);
    const file = attachment_id ? item?.attachments?.find(f => f.id === attachment_id) : undefined;
    if (!item || (attachment_id && !file)) throw new Error('A file or post is no longer available.');
    return shelfEntry(item, file);
  });
}

export function watchShelfDrops({ library, detached, show, receive, save }: DropOptions) {
  const events = new AbortController();
  const options = { signal: events.signal, capture: true };
  let source: DragSource | undefined;
  let grip: { pointer: number; id: string } | undefined;
  let inside = false;
  let external = false;
  const channel = typeof BroadcastChannel === 'undefined' ? null : new BroadcastChannel('wzyrm-shelf-drop:' + library);
  if (channel) channel.onmessage = event => { source = event.data; };
  const stop = onFileDragStarted(files => {
    if (!files.length || files.some(file => !file.item_id)) return;
    source = targetsFor(files);
    channel?.postMessage(source);
  });

  function reset() {
    grip = undefined;
    inside = external = false;
    show(null, false);
  }

  function target(el: EventTarget | null) {
    return detached || (el instanceof Element && !!el.closest('[data-shelf-drop]'));
  }

  // Post grips in the main window route through dragSurface without DOM hit tests.
  watchDragReset(reset, events);
  if (detached) {
    window.addEventListener('pointerdown', e => {
      source = undefined;
      if (e.button || !(e.target instanceof Element)) return;
      const id = e.target.closest<HTMLElement>('[data-move-item-grip]')?.dataset.moveItemGrip;
      if (id) grip = { pointer: e.pointerId, id };
    }, options);
    window.addEventListener('pointermove', e => {
      if (!e.buttons && !grip) {
        if (inside || external) reset();
        return;
      }
      if (!grip || e.pointerId !== grip.pointer || !isInternalMoveDragActive()) return;
      if (!e.buttons) return reset();
      const over = target(document.elementFromPoint(e.clientX, e.clientY));
      if (over !== inside) updateDragPreview({ subtitle: over ? 'Add to shelf' : 'Move to channel', subtitleTone: over ? 'accent' : 'default' });
      inside = over;
      show('items', over);
    }, options);
    window.addEventListener('pointerup', e => {
      if (!grip || e.pointerId !== grip.pointer) return;
      if (isInternalMoveDragActive() && target(document.elementFromPoint(e.clientX, e.clientY))) receive([{ item_id: grip.id }]);
      reset();
    }, options);
    window.addEventListener('pointercancel', e => { if (grip?.pointer === e.pointerId) reset(); }, options);
  } else {
    window.addEventListener('pointerdown', () => { source = undefined; }, options);
  }

  function over(e: DragEvent) {
    const data = e.dataTransfer;
    if (!data || data.types.includes('application/x-wzyrm-shelf-entry') || data.types.includes(shelfCarryType)) return;
    const internal = source && (data.types.includes('application/x-wzyrm-attachment') ||
      (isTauri() && data.types.includes('Files') && isOutboundDragActive()));
    external = !internal && data.types.includes('Files') && !shouldIgnoreFileDrop(e);
    if (!internal && !external) return;
    const hit = target(e.target);
    inside = hit;
    show(internal ? 'items' : 'files', hit);
    if (hit) {
      e.preventDefault();
      data.dropEffect = 'copy';
    }
  }

  window.addEventListener('dragenter', over, options);
  window.addEventListener('dragover', over, options);
  window.addEventListener('dragleave', e => {
    if (!e.relatedTarget) reset();
  }, options);
  window.addEventListener('dragend', reset, options);
  window.addEventListener('keydown', e => { if (e.key === 'Escape') reset(); }, options);
  window.addEventListener('drop', e => {
    const data = e.dataTransfer;
    reset();
    if (!data || !target(e.target) || data.types.includes('application/x-wzyrm-shelf-entry') ||
        data.types.includes(shelfCarryType)) return;
    const files = Array.from(data.files);
    const ids = data.getData('application/x-wzyrm-attachment');
    // The local workspace listener carries the original post grouping for this drag.
    if (ids && !detached && isWorkspaceDragActive()) {
      source = undefined;
      return;
    }
    const matches = source && (ids ? ids === source.ids
      : isTauri() && isOutboundDragActive() && files.length === source.names.length && files.every((f, i) => f.name === source!.names[i]));
    if (source && matches) {
      e.preventDefault();
      receive(source.targets);
      source = undefined;
    } else if (files.length && !shouldIgnoreFileDrop(e)) {
      e.preventDefault();
      void checkNativeOutboundDragActive().then(active => {
        if (!active && !events.signal.aborted) save(files);
      });
    }
  }, options);

  return () => {
    events.abort();
    channel?.close();
    stop();
  };
}
