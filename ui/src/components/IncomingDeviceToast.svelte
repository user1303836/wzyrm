<script lang="ts">
  import { copyFeedback } from '../lib/copyFeedback';
  import { channelLabel } from '../lib/channels';
  import { onDestroy } from 'svelte';
  import { fade } from 'svelte/transition';
  import { MediaQuery } from 'svelte/reactivity';
  import type { Item } from '../lib/types';
  import type { ChannelIndex } from '../lib/channels';
  import { fetchItem } from '../lib/api';
  import { copyAttachments, copyTextWithFallback } from '../lib/assetActions';
  import { addedMessage, itemDragFiles, shelfEntry, type ShelfStore } from '../lib/shelf';
  import { isMacPlatform } from '../lib/hotkeys';
  import { hasOpenModal, observeOpenModal } from '../lib/layerStack';
  import { beginNativePointerDrag, isOutboundDragActive, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import { addArrival, transfer, type ClipboardHandoff, type Transfer } from '../lib/transfers';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  const reduced = new MediaQuery('(prefers-reduced-motion: reduce)');
  let { shelf, currentChannels, accept, onShow, bottomSpace }: {
    shelf: ShelfStore;
    currentChannels: ChannelIndex;
    accept: boolean;
    onShow: (item: Item) => void;
    bottomSpace: number;
  } = $props();

  type Entry = Transfer & { copied?: boolean; shelved?: boolean; message?: string; request?: ClipboardHandoff };
  const lifetime = 12000;
  const native = isTauri();
  let queue = $state.raw<Entry[]>([]);
  let hover = $state(false);
  let focus = $state(false);
  let dragging = $state(false);
  let dragged = false;
  let busy = $state(false);
  let preparing = $state(false);
  let deferred = $state(false);
  let timerVersion = $state(0);
  let remaining = lifetime;
  let dragTimer: ReturnType<typeof setTimeout>;
  const controller = new AbortController();
  const current = $derived(queue[0] && { ...queue[0], item: currentChannels.item(queue[0].item) });
  const visible = $derived(deferred ? undefined : current);
  const interacting = $derived(hover || focus || dragging || busy || preparing);
  const paused = $derived(interacting || deferred);
  const dragFiles = $derived(current ? current.files.length ? current.files : itemDragFiles(current.item) : []);
  const sameSource = $derived(current && queue.every((entry) => entry.source === current.source));
  let clipboard = Promise.resolve();

  function resetTimer() {
    remaining = lifetime;
    timerVersion++;
  }

  function dismiss() {
    queue = [];
    focus = hover = false;
  }

  $effect(() => {
    if (!queue.length) {
      deferred = false;
      return;
    }
    const sync = (open: boolean) => {
      if (open === deferred) return;
      deferred = open;
      if (open) focus = hover = false;
      else resetTimer();
    };
    sync(hasOpenModal());
    return observeOpenModal(sync);
  });

  $effect(() => {
    if (!visible || paused) return;
    const version = timerVersion;
    const since = performance.now();
    const timer = setTimeout(dismiss, remaining);
    return () => {
      clearTimeout(timer);
      if (version === timerVersion) remaining = Math.max(0, remaining - (performance.now() - since));
    };
  });

  $effect(() => {
    if (native && !deferred && dragFiles.length) prewarmDragAttachments(dragFiles, { eager: true });
  });

  onDestroy(() => {
    controller.abort();
    clearTimeout(dragTimer);
  });

  function enqueue(entry: Entry) {
    if (hasOpenModal()) {
      deferred = true;
      focus = hover = false;
    }
    queue = addArrival(queue, entry, !deferred && interacting);
    resetTimer();
  }

  function update(id: string, changes: Partial<Entry>) {
    queue = queue.map((entry) => entry.item.id === id ? { ...entry, ...changes } : entry);
  }

  export function arrive(item: Item) {
    const next = transfer(item, item.source_device!);
    if (next) enqueue(next);
  }

  export function removeWhere(removed: (item: Item) => boolean) {
    queue = queue.filter((entry) => !removed(entry.item));
    if (!queue.length) dismiss();
  }

  export function remapChannels(index: ChannelIndex) {
    queue = queue.map((entry) => {
      const item = index.item(entry.item);
      return item === entry.item ? entry : { ...entry, item };
    });
  }

  export function reconcile(id: string, source?: Item) {
    const entry = queue.find((entry) => entry.item.id === id);
    if (!entry) return;
    const next = source && transfer(source, entry.source, entry.request);
    if (!next) {
      queue = queue.filter((entry) => entry.item.id !== id);
      if (!queue.length) dismiss();
    } else update(id, next);
  }

  export function handoff(request: ClipboardHandoff) {
    if (request.trusted !== true) return;
    clipboard = clipboard.then(async () => {
      const { signal } = controller;
      if (signal.aborted) return;
      const arrival = queue.find((entry) => entry.item.id === request.item_id && !entry.request);
      const item = arrival?.item ?? await fetchItem(request.item_id, signal);
      const next = transfer(item, request.source_device, request);
      if (!next || signal.aborted) return;
      enqueue({ ...next, request });
      if (!accept) return;
      try {
        await copy(next, true);
        if (!signal.aborted) {
          update(item.id, { copied: true });
          resetTimer();
        }
      } catch {
        update(item.id, { message: 'Couldn’t copy automatically. Try Copy.' });
      }
    }).catch(() => {});
  }

  async function copy(entry: Transfer, automatic = false) {
    if (entry.files.length) return copyAttachments(entry.files, automatic ? 'automatic' : undefined);
    if (entry.text && await copyTextWithFallback(entry.text, automatic ? undefined : entry.item.id)) return 'Copied';
    throw new Error('Could not copy this item.');
  }

  async function act(entry: Entry, action: 'shelf' | 'copy', event?: MouseEvent) {
    busy = true;
    try {
      if (action === 'shelf') {
        const { added } = await shelf.add(entry.files.length ? entry.files.map((file) => shelfEntry(entry.item, file)) : [shelfEntry(entry.item)]);
        update(entry.item.id, { shelved: true, message: addedMessage(added, entry.files.length || 1) });
      } else {
        const done = copyFeedback(event ?? null);
        const message = await copy(entry);
        done();
        update(entry.item.id, { message });
      }
    } catch (error) {
      update(entry.item.id, { message: error instanceof Error ? error.message : 'Could not complete the action.' });
    } finally {
      busy = false;
    }
  }

  function trackDrag() {
    dragged = true;
    dragging = true;
    clearTimeout(dragTimer);
    function check() {
      if (preparing || isOutboundDragActive()) dragTimer = setTimeout(check, 300);
      else dragging = false;
    }
    dragTimer = setTimeout(check, 300);
  }

  function pointer(e: PointerEvent) {
    dragged = false;
    if (!native) return;
    beginNativePointerDrag(e, () => dragFiles, {
      onDragStart: trackDrag, onPreparingChange: (value) => preparing = value,
      onError: (message) => current && update(current.item.id, { message })
    });
  }

  function browserDrag(e: DragEvent) {
    if (native || !current) return;
    setBrowserAttachmentDragData(e, dragFiles);
    if (current.text && e.dataTransfer) e.dataTransfer.setData('text/plain', current.text);
    trackDrag();
  }
</script>

{#if visible}
  {@const entry = visible}
  <section style:bottom={`calc(${bottomSpace + 38}px + var(--safe-bottom))`}
    transition:fade={{ duration: reduced.current ? 0 : 110 }} data-wzyrm-part="incoming" data-item-id-arrived={entry.item.id}
    aria-label="From another device" onpointerenter={(e) => hover = e.pointerType !== 'touch'} onpointerleave={() => hover = false}
    onfocusin={(e) => focus = (e.target as HTMLElement).matches(':focus-visible')} onfocusout={() => focus = false}>
    <button class="thumb" draggable={!native} onpointerdown={pointer} ondragstart={browserDrag}
      aria-label="Show arriving item" onclick={(e) => {
        if (dragged && e.detail) return;
        onShow(entry.item);
        dismiss();
      }}>
      <AssetThumbnail item={entry.item} attachment={entry.files[0]} size={42} />
    </button>
    <div class="content">
      <div class="heading" role="status">
        {#if entry.copied}
          <strong>Copied from {entry.source}</strong>
          <span class="paste-hint">— press <kbd>{isMacPlatform ? '⌘V' : 'Ctrl+V'}</kbd> to paste</span>
        {:else}
          <strong>From {entry.source}</strong><span>· Just now</span>
        {/if}
      </div>
      <div class="detail">{channelLabel(entry.item.channel_slug)} · {entry.label}</div>
      <div class="actions">
        <button type="button" class="drag" draggable={!native} onpointerdown={pointer}
          ondragstart={browserDrag} title="Drag to another app">
          <Icon name="grip" size={14} />{preparing ? 'Preparing…' : 'Drag'}
        </button>
        <button type="button" disabled={busy} onclick={(e) => act(entry, 'copy', e)}><Icon name="copy" size={14} />Copy</button>
        <button type="button" disabled={busy} onclick={() => act(entry, 'shelf')} aria-label="Add to Shelf">
          <Icon name={entry.shelved ? 'check' : 'plus'} size={14} />Shelf
        </button>
        <button type="button" onclick={() => { onShow(entry.item); dismiss(); }}>Show</button>
      </div>
      {#if entry.message}<div class="feedback" role="status">{entry.message}</div>{/if}
      {#if queue.length > 1}
        <button class="more" type="button" onclick={() => { queue = [...queue.slice(1), entry]; resetTimer(); }}>
          +{queue.length - 1} more{sameSource ? ' from ' + entry.source : ''}
        </button>
      {/if}
    </div>
    <button type="button" class="dismiss" onclick={dismiss} aria-label="Dismiss arrival"><Icon name="x" size={14} /></button>
  </section>
{/if}

<style>
  section { position: fixed; z-index: 52; right: 14px; width: min(374px, calc(100vw - 28px)); display: flex; align-items: flex-start; gap: 10px; padding: 12px 9px 8px 12px; background: var(--bg-elevated); color: var(--ink-primary); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover); font-size: 12px; }
  .content { min-width: 0; flex: 1; }
  .heading, .actions, button { display: flex; align-items: center; gap: 4px; }
  .heading { flex-wrap: wrap; row-gap: 1px; line-height: 18px; }
  .heading, .detail, .feedback, .more { color: var(--ink-secondary); }
  strong { font-weight: 550; color: var(--ink-primary); }
  .detail, strong, .more { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; max-width: 100%; }
  .detail { margin-top: 2px; }
  .feedback { margin: 2px 0 4px; overflow-wrap: anywhere; }
  .actions { margin: 5px 0 0 -7px; gap: 1px; flex-wrap: wrap; }
  button { padding: 5px 7px; border-radius: var(--radius-control); min-height: 28px; cursor: pointer; }
  button:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button:focus-visible { outline: 2px solid var(--accent); }
  .more { display: block; padding: 4px 0; text-align: left; }
  .thumb, .drag { cursor: grab; touch-action: none; }
  .thumb { padding: 0; }
  .dismiss { color: var(--ink-secondary); margin: -5px -2px 0 -7px; }
  kbd { font-family: var(--font-mono); color: var(--ink-primary); }
  @media (max-width: 520px) {
    section {
      right: 8px;
      width: calc(100vw - 16px);
      background: transparent;
      border-color: transparent;
      box-shadow: none;
    }
    section::before {
      content: "";
      position: absolute;
      inset: -1px 3px;
      z-index: -1;
      pointer-events: none;
      background: var(--bg-elevated);
      border: 1px solid var(--border-subtle);
      border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
      border-radius: inherit;
      box-shadow: var(--shadow-popover);
    }
    button { min-height: 40px; }
    .actions { gap: 0; }
    .drag, .paste-hint { display: none; }
  }
</style>
