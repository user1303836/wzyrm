<script lang="ts">
  import { isPlainEnter, isPlainKey, preventRepeatedEnter } from '../lib/hotkeys';
  import { onDestroy, tick, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { getEffectiveHubUrl } from '../lib/api';
  import { createShelfReferenceSender, sharedShelfReferenceAttempts, shelfEntriesKey } from '../lib/capture';
  import { channelIndex, channelLabel, isPermanentChannel } from '../lib/channels';
  import { formatTTL } from '../lib/format';
  import { autofocus, rovingList } from '../lib/focus';
  import { shelfTargets, type ShelfEntry } from '../lib/shelf';
  import {
    captureShelfSendFocusTarget,
    initialShelfDestinationState,
    reconcileShelfDestination,
    restoreShelfSendFocus,
    selectShelfDestination,
    type ShelfSendControls,
    type ShelfSendDestinationState,
    type ShelfSendFocusTarget
  } from '../lib/shelfSend';
  import type { Channel, ChannelRedirects, Item, Thread } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';
  import ShelfPopover from './ShelfPopover.svelte';

  let { anchor, channels, channelRedirects, current, entries, libraryId = null, onPosted, onClose }: {
    anchor: HTMLElement;
    channels: Channel[];
    channelRedirects?: ChannelRedirects;
    current?: Channel;
    entries: ShelfEntry[];
    libraryId?: string | null;
    onPosted: (item: Item) => void;
    onClose: () => void;
  } = $props();

  type Target = { id: string; channel: Channel; thread?: Thread };
  const permanent = $derived(channels.filter(isPermanentChannel));
  const initialDest = untrack(() => initialShelfDestinationState(channels, current));
  let destination = $state(initialDest.destination);
  let trackedId = $state(initialDest.trackedId);
  let trackedLabel = $state(initialDest.trackedLabel);
  let missingDestination = $state(initialDest.missingMessage);
  const chosen = $derived(permanent.find(ch => ch.id === destination));

  const keys = untrack(() => entries.map(entry => entry.key));
  const changed = $derived(keys.length !== entries.length || entries.some((entry, i) => entry.key !== keys[i]));
  let query = $state('');
  let note = $state('');
  let busy = $state(false);
  let error = $state('');
  const short = new MediaQuery('(max-height: 344px)');
  let saveMode = $state(false);
  let disposed = false;
  const sendShelf = createShelfReferenceSender({
    store: sharedShelfReferenceAttempts,
    scope: untrack(() => libraryId),
    resolveChannelId: (id) => channelIndex(channels, [], channelRedirects).resolveId(id)
  });
  let panel = $state<HTMLDivElement>();
  let list = $state<HTMLDivElement>();
  let searchInput = $state<HTMLInputElement>();
  let noteInput = $state<HTMLInputElement>();
  let selectEl = $state<HTMLSelectElement>();
  let saveButton = $state<HTMLButtonElement>();
  let closeButton = $state<HTMLButtonElement>();

  function getControls(): ShelfSendControls {
    return {
      dialog: panel?.closest('dialog') as HTMLDialogElement | null,
      panel,
      search: searchInput,
      note: noteInput,
      select: selectEl,
      save: saveButton,
      close: closeButton,
      findDestination: (id) =>
        Array.from(list?.querySelectorAll<HTMLButtonElement>('button[data-target-id]') ?? [])
          .find((btn) => btn.dataset.targetId === id) ?? null
    };
  }

  function handleDestinationChange() {
    const next = selectShelfDestination(channels, destination);
    destination = next.destination;
    trackedId = next.trackedId;
    trackedLabel = next.trackedLabel;
    missingDestination = next.missingMessage;
    error = '';
  }

  $effect.pre(() => {
    const currentState: ShelfSendDestinationState = {
      destination,
      trackedId,
      trackedLabel,
      missingMessage: missingDestination
    };
    const reconciled = reconcileShelfDestination(currentState, channels, channelRedirects);
    if (!reconciled.changed) return;
    destination = reconciled.state.destination;
    trackedId = reconciled.state.trackedId;
    trackedLabel = reconciled.state.trackedLabel;
    missingDestination = reconciled.state.missingMessage;
    if (reconciled.clearedError) error = '';
  });

  const rows = $derived.by(() => {
    const matches = query.trim().toLowerCase().replace(/^#/, '');
    const result: Target[] = [];
    const ordered = current ? [current, ...channels.filter(ch => ch.id !== current?.id)] : channels;
    for (const channel of ordered) {
      const name = channelLabel(channel).toLowerCase();
      if (name.includes(matches) || channel.slug.includes(matches)) result.push({ id: channel.id, channel });
      for (const thread of channel.threads ?? []) {
        if (!thread.archived && thread.channel_id === channel.id && (name + ' ' + thread.title.toLowerCase()).includes(matches)) {
          result.push({ id: thread.id, channel, thread });
        }
      }
    }
    return result;
  });

  const alertMessage = $derived(
    changed
      ? 'Shelf changed. Reopen Send to review the items.'
      : error || (!short.current || saveMode ? missingDestination || (!chosen ? 'Choose a channel without automatic expiry.' : '') : '')
  );

  const pendingHint = $derived.by(() => {
    if (alertMessage || busy || !entries.length) return '';
    const index = channelIndex(channels, [], channelRedirects);
    const matches = sharedShelfReferenceAttempts
      .findForEntries(getEffectiveHubUrl(), libraryId ?? '', shelfEntriesKey(shelfTargets(entries)))
      .filter((attempt) => attempt.uncertain && Boolean(index.resolve(attempt.channelId)));
    const latest = matches.at(-1);
    if (!latest) return '';
    const ch = index.resolve(latest.channelId)!;
    const target = channelLabel(ch);
    return latest.body
      ? `Last send to ${target} wasn't confirmed. Retrying with the same note won't duplicate.`
      : `Last send to ${target} wasn't confirmed. Retrying won't duplicate.`;
  });

  // Rescue focus inside the open dialog if a live channel deletion or shelf change disables or unmounts the focused control.
  $effect.pre(() => {
    const active = document.activeElement;
    if (!panel || !(active instanceof HTMLElement) || !panel.contains(active) || busy) return;
    const inDisabledSave = active === saveButton && (changed || !chosen || !entries.length);
    const destBtn = active.closest<HTMLElement>('button[data-target-id]');
    const targetId = destBtn && panel.contains(destBtn) ? destBtn.dataset.targetId : undefined;
    const inVanishedDest = !!targetId && (changed || !rows.some((row) => row.id === targetId));
    if (!inDisabledSave && !inVanishedDest) return;
    const rescueTarget: ShelfSendFocusTarget = inDisabledSave
      ? { kind: 'save' }
      : { kind: 'destination', id: targetId! };
    const remappedId = targetId
      ? channelIndex(channels, [], channelRedirects).resolve(targetId)?.id
      : undefined;
    void tick().then(() => {
      if (!disposed && !busy) {
        restoreShelfSendFocus(rescueTarget, getControls(), document.activeElement, remappedId);
      }
    });
  });

  async function send(target?: Target) {
    if (busy || changed || !entries.length) return;
    const liveChannel = target
      ? channels.find((ch) => ch.id === target.channel.id)
      : chosen;
    const liveThread = target?.thread
      ? liveChannel?.threads?.find((t) => t.id === target.thread!.id && !t.archived)
      : undefined;
    if (!liveChannel || (target?.thread && !liveThread)) {
      if (!target && missingDestination) return;
      error = target ? 'That destination is no longer available.' : 'Choose an available channel.';
      return;
    }
    const controls = getControls();
    const focusTarget = captureShelfSendFocusTarget(document.activeElement, controls, target?.id);
    controls.dialog?.focus({ preventScroll: true });
    busy = true;
    error = '';
    const body = note.trim();
    let failed = false;
    try {
      const item = await sendShelf(liveChannel.id, body, shelfTargets(entries), liveThread?.id);
      if (!disposed) onPosted(item);
    } catch (err) {
      failed = true;
      error = err instanceof Error ? err.message : 'Could not save the collection.';
    } finally { busy = false; }
    if (failed && !disposed) {
      await tick();
      if (!disposed) {
        const remappedId = focusTarget.kind === 'destination'
          ? channelIndex(channels, [], channelRedirects).resolve(focusTarget.id)?.id
          : undefined;
        restoreShelfSendFocus(focusTarget, getControls(), document.activeElement, remappedId);
      }
    }
  }

  onDestroy(() => disposed = true);
</script>

<ShelfPopover {anchor} label="Save as Reference" {busy} {onClose}>
  <div class="send-panel" bind:this={panel}>
    <header>
      {#if short.current}
        <div class="modes">
          <button type="button" disabled={busy} aria-pressed={!saveMode} onclick={() => saveMode = false}>Send to</button>
          <button type="button" disabled={busy} aria-pressed={saveMode} onclick={() => saveMode = true}>Save as Reference</button>
        </div>
        <span>{keys.length} {keys.length === 1 ? 'item' : 'items'}</span>
      {:else}
        <strong>Send to</strong>
        <span>{keys.length} {keys.length === 1 ? 'item as a reference' : 'items as references'}</span>
      {/if}
      <button type="button" bind:this={closeButton} class="close" disabled={busy} aria-label="Close destinations" onclick={onClose}><Icon name="x" size={14} /></button>
    </header>
    {#if !short.current || !saveMode}
      <label class="search">
        <Icon name="search" size={14} />
        <input bind:this={searchInput} use:autofocus type="search" placeholder="Find a channel or thread" aria-label="Find a channel or thread"
          disabled={busy} bind:value={query} onkeydown={e => {
            if (isPlainKey(e) && e.key === 'ArrowDown') { e.preventDefault(); list?.querySelector('button')?.focus(); }
            if (isPlainEnter(e)) { e.preventDefault(); if (rows.length) void send(rows[0]); }
          }} />
      </label>
      <div class="destinations" use:rovingList={'button'} bind:this={list}>
        {#each rows as row (row.id)}
          {@const name = channelLabel(row.channel)}
          <button type="button" data-target-id={row.id} disabled={busy || changed} class:thread={!!row.thread}
            aria-label={`Send to ${name}${row.thread ? ' / ' + row.thread.title : ''}`}
            onkeydown={preventRepeatedEnter} onclick={() => send(row)}>
            {#if row.thread}<Icon name="reply" size={15} />{:else}<ChannelSymbol channel={row.channel} size={15} />{/if}
            <bdi>{row.thread?.title || channelLabel(row.channel, false)}</bdi>
            {#if row.thread}<span class="source">{name}</span>{/if}
            {#if row.channel.default_ttl_sec}<span>Expires in {formatTTL(row.channel.default_ttl_sec)}</span>{/if}
            <span class="arrow"><Icon name="arrow-right" size={14} /></span>
          </button>
        {:else}
          <div class="feedback">No matching destinations</div>
        {/each}
      </div>
    {/if}
    {#if !short.current || saveMode}
      <form class="save" onsubmit={e => { e.preventDefault(); void send(); }}>
        {#if !short.current}<label for="shelf-note"><Icon name="bookmark" size={14} /> Save as Reference</label>{/if}
        <input bind:this={noteInput} id="shelf-note" disabled={busy} aria-label="Optional note" placeholder="Optional note" bind:value={note} onkeydown={preventRepeatedEnter} />
        <div class="footer">
          <select bind:this={selectEl} disabled={busy} bind:value={destination} onchange={handleDestinationChange} aria-label="Destination channel">
            {#if !chosen}<option disabled value={destination}>Choose a channel</option>{/if}
            {#each permanent as channel (channel.id)}
              <option value={channel.id}>{channelLabel(channel)}</option>
            {/each}
          </select>
          <button bind:this={saveButton} type="submit" class="primary" disabled={busy || changed || !chosen || !entries.length} onkeydown={preventRepeatedEnter}>{busy ? 'Saving…' : 'Save'}</button>
        </div>
      </form>
    {/if}
    {#if alertMessage}
      <p role="alert">{alertMessage}</p>
    {:else if pendingHint}
      <p class="hint" role="status">{pendingHint}</p>
    {/if}
  </div>
</ShelfPopover>

<style>
  .send-panel { display: flex; flex-direction: column; width: min(322px, calc(100vw - 16px)); max-height: min(520px, calc(100dvh - 16px)); }
  header, label, button, .footer { display: flex; align-items: center; gap: 7px; }
  header { padding: 10px 10px 9px 14px; }
  strong { font-size: 14px; font-weight: 600; letter-spacing: -.015em; }
  span { color: var(--ink-secondary); font-size: 11.5px; white-space: nowrap; }
  .close { margin-left: auto; width: 24px; height: 24px; justify-content: center; }
  .search { margin: 0 10px 6px; padding: 0 8px; color: var(--ink-secondary); border-radius: var(--radius-control); background: var(--bg-subtle); }
  .search:focus-within { box-shadow: inset 0 0 0 1.5px var(--accent); }
  .search input:focus-visible { outline: none !important; }
  .search input { height: 30px; outline: none; width: 100%; color: var(--ink-primary); }
  .destinations { padding: 0 6px 6px; overflow: auto; min-height: 60px; }
  button { border-radius: var(--radius-control); cursor: pointer; }
  .destinations button { width: 100%; text-align: left; padding: 0 8px; height: 31px; font-size: 13px; gap: 8px; }
  .destinations button :global(svg) { color: var(--ink-secondary); }
  .destinations .thread { padding-left: 24px; }
  bdi, .source { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .source { max-width: 40%; }
  .feedback { padding: 12px; color: var(--ink-secondary); }
  button:hover, button:focus-visible { background: var(--bg-hover); }
  button:focus-visible { --focus-offset: -2px; }
  .arrow { margin-left: auto; visibility: hidden; }
  button:is(:hover,:focus-visible) .arrow { visibility: visible; }
  .save { display: grid; grid-template-columns: minmax(0, 1fr); gap: 8px; padding: 11px 12px 12px; border-top: 1px solid var(--border-hairline); }
  .save label { font-size: 12px; font-weight: 500; }
  .save input, select { padding: 5px 7px; border-radius: var(--radius-control); border: 1px solid var(--border-subtle); background: var(--bg-canvas); }
  input, select { min-width: 0; }
  select { flex: 1; }
  .primary { padding: 6px 16px; font-weight: 500; background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover, .primary:focus-visible { background: var(--action-primary-hover); }
  button:disabled { opacity: .6; cursor: default; }
  p { padding: 0 12px 10px; color: var(--status-danger-ink); }
  p.hint { color: var(--ink-secondary); }
  @media (max-height: 344px) {
    header { padding: 7px 10px; }
    .modes { display: flex; gap: 2px; padding: 2px; background: var(--bg-subtle); border-radius: var(--radius-control); }
    .modes button { padding: 3px 7px; font-weight: 500; color: var(--ink-secondary); }
    .modes button[aria-pressed="true"] { color: var(--ink-primary); background: var(--bg-elevated); }
    .destinations { min-height: 34px; }
    .save { border: 0; padding-top: 2px; }
  }
</style>
