<script lang="ts">
  import { tabDumpCount } from '../lib/tabResume';
  import { focusPanel, showDialog } from '../lib/focus';
  import { onMount, tick, untrack } from 'svelte';
  import { fetchItemsAround, HttpError } from '../lib/api';
  import { localDate, localTime, timelineRows, timeWindows, waveformPeaks } from '../lib/aroundTime';
  import { channelLabel, type ChannelIndex } from '../lib/channels';
  import { formatDuration, formatTimeExact } from '../lib/format';
  import { beginNativePointerDrag, isTauri, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import { itemTitle } from '../lib/quickFind';
  import { rememberOpened } from '../lib/exploreMemory';
  import { addedMessage, itemDragFiles, shelfEntry, type ShelfStore } from '../lib/shelf';
  import type { Item, ItemsAround } from '../lib/types';
  import { fromOtherDevice, type DeviceIdentity } from '../lib/transfers';
  import AssetQuickLook from './AssetQuickLook.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { anchor, shelf, currentChannels, device, floating = false, inline = false, recentRevision, onClose, onJump }: {
    anchor: Item;
    device?: DeviceIdentity;
    currentChannels: ChannelIndex;
    recentRevision: number;
    shelf: ShelfStore;
    floating?: boolean;
    inline?: boolean;
    onClose: () => void;
    onJump: (item: Item) => void | Promise<void>;
  } = $props();

  const native = isTauri();
  let dialog = $state<HTMLElement>();
  let pivot = $state.raw(untrack(() => anchor));
  let windowSec = $state(3600);
  let limit = $state(80);
  let retry = $state(0);
  let page = $state.raw<ItemsAround | null>(null);
  let preview = $state.raw<Item | null>(null);
  let error = $state('');
  let notice = $state('');
  let timer: ReturnType<typeof setTimeout>;
  let disposed = false;
  let dragged = false;
  const rows = $derived(timelineRows(page?.items.map(currentChannels.item) ?? []));
  const kept = $derived(new Set($shelf.entries.map((entry) => entry.key)));
  const current = $derived(page?.anchor ?? pivot);
  const clipped = $derived(page && (page.has_earlier || page.has_later));

  export function itemById(id: string) {
    return rows.find(row => row.item.id === id)?.item;
  }

  onMount(() => {
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  });

  let lastRequest = '';
  $effect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const key = `${pivot.id}:${windowSec}:${limit}:${retry}`;
    const refresh = key === lastRequest && untrack(() => page !== null);
    lastRequest = key;
    void recentRevision;
    if (!refresh) {
      page = null;
      notice = '';
    }
    error = '';
    void fetchItemsAround(pivot.id, windowSec, limit, signal).then(async (result) => {
      if (signal.aborted) return;
      page = result;
      if (preview) preview = result.items.find((row) => row.id === preview?.id) ?? null;
      if (refresh) return;
      await tick();
      if (signal.aborted || !dialog) return;
      const row = dialog.querySelector<HTMLElement>('[data-anchor="true"]') ?? dialog.querySelector<HTMLElement>('.row');
      row?.scrollIntoView({ block: 'center', behavior: 'instant' });
      row?.querySelector<HTMLButtonElement>('.jump')?.focus({ preventScroll: true });
    }).catch((err) => {
      if (signal.aborted) return;
      page = preview = null;
      error = err instanceof HttpError && err.status === 404
        ? 'This item is no longer available.' : 'Couldn’t load nearby saves.';
    });
    return () => controller.abort();
  });

  function notify(message: string) {
    if (disposed) return;
    clearTimeout(timer);
    notice = message;
    timer = setTimeout(() => notice = '', 3000);
  }

  function setWindow(seconds: number) {
    if (seconds === windowSec) return;
    limit = 80;
    windowSec = seconds;
  }

  async function jump(item: Item, event?: MouseEvent) {
    if (event?.detail && dragged) return;
    rememberOpened(shelf.libraryId, item.id);
    try { await onJump(item); }
    catch { notify('Couldn’t open this item.'); }
  }

  async function add(item: Item) {
    try {
      const { added } = await shelf.add([shelfEntry(item)]);
      notify(addedMessage(added, 1));
    } catch (err) { notify(err instanceof Error ? err.message : String(err)); }
  }

  function navigate(e: KeyboardEvent, index: number) {
    if (e.altKey || e.metaKey || e.ctrlKey) return;
    if (e.key === ' ') {
      e.preventDefault();
      preview = rows[index].item;
      return;
    }
    let next = index;
    if (e.key === 'ArrowUp') next--;
    else if (e.key === 'ArrowDown') next++;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = rows.length - 1;
    else return;
    e.preventDefault();
    const button = dialog?.querySelectorAll<HTMLButtonElement>('.jump')[next];
    button?.focus({ preventScroll: true });
    button?.scrollIntoView({ block: 'nearest' });
  }

  function drag(e: PointerEvent, item: Item) {
    dragged = false;
    if (!native) return;
    const files = itemDragFiles(item);
    beginNativePointerDrag(e, () => files, {
      onDragStart: () => {
        dragged = true;
        if (files.some((file) => file.source_offline)) notify('Offline files skipped');
      },
      onError: notify
    });
  }

  function browserDrag(e: DragEvent, item: Item) {
    if (native || !e.dataTransfer) return;
    dragged = true;
    const files = itemDragFiles(item);
    setBrowserAttachmentDragData(e, files);
    if (files.length === 1 && !item.attachments?.length && item.body) {
      e.dataTransfer.setData('text/plain', item.body);
    }
  }
</script>

{#if inline}
  <aside bind:this={dialog} tabindex="-1" use:focusPanel={'drawer'}
    class="workspace-drawer w-[410px]" data-wzyrm-part="around-time" aria-label="Saved around this time">
    {@render timeline()}
  </aside>
{:else}
  <dialog bind:this={dialog} use:showDialog={onClose} class:floating data-wzyrm-part="around-time" aria-labelledby="around-title"
    oncancel={(e) => { e.preventDefault(); onClose(); }}>
    {@render timeline()}
  </dialog>
{/if}

{#snippet ranges()}
  <div class="ranges" role="group" aria-label="Time window">
    {#each timeWindows as option (option.seconds)}
      <button type="button" aria-pressed={option.seconds === windowSec} onclick={() => setWindow(option.seconds)}>
        {option.label}
      </button>
    {/each}
  </div>
{/snippet}

{#snippet timeline()}
  <div class="timeline" class:compact={page && rows.length < 6} style:--rows={rows.length}>
    <header class:workspace-header={inline} data-tauri-drag-region={inline ? undefined : ''}>
      {#if pivot.id !== anchor.id}
        <button title="Return to original anchor" aria-label="Return to original anchor" onclick={() => pivot = anchor}><Icon name="arrow-left" /></button>
      {/if}
      <div class="heading" data-tauri-drag-region={inline ? undefined : ''}>
        <h2 id={inline ? undefined : "around-title"} data-tauri-drag-region={inline ? undefined : ''}>Saved around this time</h2>
        <time datetime={current.created_at} title={formatTimeExact(current.created_at)} data-tauri-drag-region={inline ? undefined : ''}>{localDate(current.created_at)} · {localTime(current.created_at)}</time>
      </div>
      {#if !inline}{@render ranges()}{/if}
      <button class="close" data-tip={floating ? 'Back to Quick Find' : 'Close timeline'} data-shortcut="Esc" aria-label="Close timeline" onclick={onClose}>
        <Icon name="x" size={16} />
      </button>
    </header>
    {#if inline}{@render ranges()}{/if}

    <div class="viewport" aria-busy={!page && !error}>
      {#if error}
        <div class="empty" role="alert">{error} <button onclick={() => retry++}>Retry</button></div>
      {:else if page}
        <ol aria-label="Saves across all channels">
          {#each rows as row, index (row.item.id)}
            {@const item = row.item}
            {@const first = item.attachments?.[0]}
            {@const peaks = first?.kind === 'audio' ? waveformPeaks(first.waveform) : []}
            {@const title = itemTitle(item, first)}
            {@const isAnchor = item.id === page.anchor.id}
            {@const onShelf = kept.has(`item:${item.id}`)}
            <li>
              {#if row.divider}<h3>{row.divider}</h3>{/if}
              <div class="row" class:anchor={isAnchor} data-anchor={isAnchor} data-around-id={item.id}>
                <time datetime={item.created_at} title={formatTimeExact(item.created_at)}>{row.time}</time>
                <button type="button" class="media" aria-label={`Preview ${title}`} title="Quick preview (Space)"
                  draggable={!native}
                  onpointerenter={() => native && first && prewarmDragAttachments(item.attachments!, { eager: true })}
                  onpointerdown={(e) => drag(e, item)} ondragstart={(e) => browserDrag(e, item)}
                  onclick={(e) => { if (!dragged || !e.detail) preview = item; }}>
                  {#if peaks.length}
                    <span class="wave">{#each peaks as height}<span style:height={`${height}px`}></span>{/each}</span>
                  {:else}
                    <AssetThumbnail {item} attachment={first} size={40} />
                  {/if}
                </button>
                <button type="button" class="jump" aria-label={`Jump to ${title} in ${channelLabel(item.channel_slug)}`}
                  title={`Jump to item in ${channelLabel(item.channel_slug)}`} onclick={(e) => jump(item, e)}
                  onkeydown={(e) => navigate(e, index)} draggable={!native}
                  onpointerdown={(e) => drag(e, item)} ondragstart={(e) => browserDrag(e, item)}>
                  <span class="title">{title}</span>
                  <span class="meta">
                    {#if isAnchor}<span class="anchor-label">Anchor item</span>{/if}
                    <span class="channel">{channelLabel(item.channel_slug)}</span>
                    {#if first && (item.attachments?.length ?? 0) > 1}
                      <span>{item.attachments!.length} files</span>
                    {:else if first?.duration_ms}
                      <span>{formatDuration(first.duration_ms)}</span>
                    {:else if item.metadata?.kind === 'tab_dump'}
                      <span>Tab dump{typeof item.metadata.total_tabs === 'number' ? ` · ${tabDumpCount(item).label}` : ''}</span>
                    {:else if item.links?.[0]}
                      <span>{item.links[0].domain}</span>
                    {/if}
                    {#if item.source_device && (!device || fromOtherDevice(item.source_device, item.actor_id, device))}
                      <span class="device" title={item.source_device}><Icon name="monitor" size={14} /><span>{item.source_device}</span></span>
                    {/if}
                  </span>
                </button>
                <button type="button" class="keep" title={onShelf ? 'On shelf' : 'Add to Shelf'} aria-label={`${onShelf ? 'On shelf' : 'Add to Shelf'} · ${title}`}
                  aria-disabled={onShelf} onclick={() => { if (!onShelf) void add(item); }}>
                  <Icon name={onShelf ? 'check' : 'plus'} size={14} /><span>{onShelf ? 'On shelf' : 'Shelf'}</span>
                </button>
              </div>
            </li>
          {/each}
        </ol>
        {#if rows.length === 1}
          <div class="empty" role="status">
            No other saves in this window.
            {#if windowSec < 86400}
              <button onclick={() => setWindow(86400)}>Expand to ±1d</button>
            {:else if windowSec < 604800}
              <button onclick={() => setWindow(604800)}>Expand to ±1w</button>
            {/if}
          </div>
        {/if}
      {:else}
        <div class="empty wzyrm-loading-delayed" role="status">Loading nearby saves…</div>
      {/if}
    </div>

    <footer>
      <span role="status">{notice || (page ? `${page.before_count} before · ${page.after_count} after` : '')}</span>
      {#if clipped && page}
        {#if limit < 200}
          <button onclick={() => limit = 200}>Show more</button>
        {:else}
          {#if page.has_earlier}<button onclick={() => pivot = rows[0].item}><Icon name="arrow-left" size={14} />Earlier</button>{/if}
          {#if page.has_later}<button onclick={() => pivot = rows[rows.length - 1].item}>Later<Icon name="arrow-right" size={14} /></button>{/if}
        {/if}
      {/if}
      <span class="keys"><kbd>Space</kbd> Preview <kbd>Enter</kbd> Jump</span>
    </footer>
  </div>
{/snippet}

{#if preview}
  <AssetQuickLook item={preview} {currentChannels} onClose={() => preview = null} />
{/if}

<style>
  dialog {
    margin: auto;
    width: min(720px, 96vw);
    max-width: none;
    max-height: 96dvh;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    overflow: hidden;
    font-size: 13px;
    user-select: none;
  }
  dialog::backdrop { background: var(--bg-overlay); }
  dialog.floating { width: 100vw; max-height: 100dvh; border: none; box-shadow: none; border-radius: 0; }
  .timeline { display: flex; flex-direction: column; height: min(624px, 90dvh); }
  .timeline.compact { height: min(90dvh, calc(220px + var(--rows) * 70px)); }
  .floating .timeline { height: 100dvh; }
  header, footer, .row, button, .ranges, .meta, .device, .keys { display: flex; align-items: center; }
  header { gap: 12px; padding: 14px 14px 13px 20px; border-bottom: 1px solid var(--border-hairline); }
  .heading { flex: 1; min-width: 0; }
  h2 { font-size: 15px; font-weight: 600; letter-spacing: -0.018em; line-height: 1.45; }
  time, .ranges, kbd, .channel, footer [role="status"] { font-family: var(--font-mono); font-variant-numeric: tabular-nums; }
  time, h3, footer, .meta { font-size: 11.5px; color: var(--ink-secondary); }
  time { white-space: nowrap; }
  button { gap: 5px; cursor: pointer; color: var(--ink-secondary); border-radius: var(--radius-control); padding: 6px 8px; }
  button:hover:not([aria-disabled="true"]) { color: var(--ink-primary); background: var(--bg-hover); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .close { padding: 6px; }
  .ranges { --mode-inset: 3px; gap: 2px; padding: var(--mode-inset); border-radius: var(--radius-card); background: var(--bg-subtle); font-size: 12px; }
  .ranges button { border-radius: max(0px, calc(var(--radius-card) - var(--mode-inset))); padding: 4px 9px; line-height: 18px; white-space: nowrap; }
  .ranges button[aria-pressed="true"] { color: var(--ink-primary); background: var(--bg-canvas); box-shadow: inset 0 0 0 1px var(--border-subtle); }
  .viewport { flex: 1; min-height: 0; display: flex; flex-direction: column; overflow-y: auto; overscroll-behavior: contain; padding: 0 8px; scroll-padding-block: 8px; }
  ol { flex: none; margin-block: auto; padding-block: 5px; }
  h3 { display: flex; align-items: center; gap: 12px; padding: 12px 11px 6px; font-weight: 500; }
  h3::after { content: ''; height: 1px; background: var(--border-hairline); flex: 1; }
  .row { padding: 6px 7px 6px 10px; gap: 10px; min-width: 0; border-inline-start: 2px solid transparent; border-radius: var(--radius-control); }
  .row:hover, .row:focus-within { background: var(--bg-subtle); }
  .anchor { position: relative; background: var(--bg-subtle); }
  .anchor::before {
    content: "";
    position: absolute;
    inset-inline-start: -2px;
    inset-block: 8px;
    width: 2px;
    background: var(--accent);
    border-radius: 1px;
    pointer-events: none;
  }
  .anchor-label { color: var(--ink-primary); font-weight: 500; flex: none; }
  .row time { font-size: 11px; }
  .media, .jump { cursor: grab; padding: 0; }
  .row .media:hover, .row .jump:hover { background: transparent; }
  .media:active, .jump:active { cursor: grabbing; }
  .jump { flex: 1; text-align: left; flex-direction: column; align-items: stretch; gap: 4px; min-width: 0; padding: 3px 4px; }
  .jump:focus-visible { outline: none; }
  .row:has(.jump:focus-visible) { outline: 1px solid var(--accent-border); outline-offset: -1px; }
  .title, .meta > span, .device > span, footer [role="status"] { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .title { color: var(--ink-primary); font-size: 13px; line-height: 18px; }
  .meta { gap: 10px; font-size: 11px; }
  .channel { border-radius: 4px; padding: 1px 5px; background: var(--bg-subtle); max-width: 40%; }
  .row:is(.anchor,:hover,:focus-within) .channel { background: var(--bg-canvas); }
  .device { gap: 5px; }
  .device :global(svg) { flex: none; }
  .wave { display: flex; align-items: center; justify-content: center; gap: 1px; width: 40px; height: 40px; background: var(--bg-subtle); color: var(--ink-secondary); border-radius: var(--radius-control); }
  .wave span { width: 2px; background: currentColor; border-radius: 1px; }
  .keep { font-size: 12px; min-width: 82px; justify-content: center; }
  .keep[aria-disabled="true"] { cursor: default; }
  .empty { display: flex; align-items: center; justify-content: center; color: var(--ink-secondary); padding: 20px; gap: 7px; flex-wrap: wrap; }
  .viewport > .empty:only-child { margin-block: auto; }
  .viewport:has(.empty) ol { margin-bottom: 0; }
  .viewport ol + .empty { margin-bottom: auto; }
  .empty button, footer button { color: var(--accent); }
  footer { flex-shrink: 0; min-height: 40px; padding: 5px 18px; gap: 10px; border-top: 1px solid var(--border-hairline); }
  .keys { gap: 5px; margin-left: auto; white-space: nowrap; }
  kbd + kbd { margin-left: 7px; }
  .timeline { container-type: inline-size; }
  aside { font-size: 13px; user-select: none; }
  aside .timeline { flex: 1; min-height: 0; height: auto; }
  aside .timeline header { flex-wrap: nowrap; padding: 0 14px; }
  aside h2 { font-size: 13.5px; line-height: 1.25; }
  aside .heading time { display: block; font-size: 10.5px; }
  aside .timeline > .ranges { order: 0; margin: 8px 12px 4px; flex: none; }
  aside .ranges button { flex: 1; justify-content: center; padding-inline: 3px; }
  aside ol { margin: 0; }
  @container (max-width: 610px) {
    header { flex-wrap: wrap; gap: 8px; padding: 10px 12px; }
    .ranges { order: 2; flex: 0 0 100%; }
    .ranges button { flex: 1; justify-content: center; }
    .row { display: grid; grid-template-columns: 52px minmax(0, 1fr) 30px; gap: 2px 7px; padding: 7px 4px; }
    .row time { grid-column: 1; grid-row: 2; font-size: 10px; text-align: center; }
    .media { grid-column: 1; grid-row: 1; justify-self: center; }
    .jump { grid-column: 2; grid-row: 1/3; }
    .keep { grid-column: 3; grid-row: 1/3; min-width: 0; }
    .keep span, .keys { display: none; }
    .meta { flex-wrap: wrap; gap: 3px 7px; }
    .channel { max-width: 65%; }
    footer { padding: 6px 12px; justify-content: space-between; }
  }
</style>
