<script lang="ts">
  import { isPlainEnter, isPlainKey, preventRepeatedEnter } from '../lib/hotkeys';
  import { onDestroy, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { HttpError, postShelfReference } from '../lib/api';
  import { channelIndex, channelLabel, isPermanentChannel, permanentDestination } from '../lib/channels';
  import { formatTTL } from '../lib/format';
  import { autofocus, rovingList } from '../lib/focus';
  import { shelfTargets, type ShelfEntry } from '../lib/shelf';
  import type { Channel, ChannelRedirects, Item, Thread } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';
  import ShelfPopover from './ShelfPopover.svelte';

  let { anchor, channels, channelRedirects, current, entries, onPosted, onClose }: {
    anchor: HTMLElement;
    channels: Channel[];
    channelRedirects?: ChannelRedirects;
    current?: Channel;
    entries: ShelfEntry[];
    onPosted: (item: Item) => void;
    onClose: () => void;
  } = $props();

  type Target = { id: string; channel: Channel; thread?: Thread };
  const permanent = $derived(channels.filter(isPermanentChannel));
  let destination = $state(untrack(() => current && isPermanentChannel(current) ? current.id : permanentDestination(channels)?.id ?? ''));
  const chosen = $derived(permanent.find(ch => ch.id === destination));

  $effect(() => {
    if (!destination || permanent.some(ch => ch.id === destination)) return;
    const remapped = channelIndex(channels, [], channelRedirects).resolve(destination);
    if (remapped && isPermanentChannel(remapped)) {
      destination = remapped.id;
      error = '';
    } else if (current && isPermanentChannel(current)) {
      destination = current.id;
      error = '';
    }
  });
  const keys = untrack(() => entries.map(entry => entry.key));
  const changed = $derived(keys.length !== entries.length || entries.some((entry, i) => entry.key !== keys[i]));
  let query = $state('');
  let note = $state('');
  let busy = $state(false);
  let error = $state('');
  const short = new MediaQuery('(max-height: 344px)');
  let saveMode = $state(false);
  let disposed = false;
  let attempt: { key: string; id: string } | undefined;
  let list = $state<HTMLDivElement>();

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

  async function send(target?: Target) {
    if (busy || changed || !entries.length) return;
    const channel = target?.channel ?? chosen;
    if (!channel) { error = 'Choose an available channel.'; return; }
    busy = true;
    error = '';
    const thread = target?.thread;
    const body = note.trim();
    const key = JSON.stringify([channel.id, thread?.id, body]);
    if (attempt?.key !== key) attempt = { key, id: crypto.randomUUID?.() ?? `${Date.now()}-${Math.random()}` };
    try {
      const item = await postShelfReference(channel.id, body, shelfTargets(entries), thread?.id, attempt.id);
      if (!disposed) onPosted(item);
    } catch (err) {
      error = err instanceof HttpError && err.status === 404 ? 'That destination is no longer available.'
        : err instanceof Error ? err.message : 'Could not save the collection.';
    } finally { busy = false; }
  }

  onDestroy(() => disposed = true);
</script>

<ShelfPopover {anchor} label="Save as Reference" {busy} {onClose}>
  <div class="send-panel">
    <header>
      {#if short.current}
        <div class="modes">
          <button type="button" aria-pressed={!saveMode} onclick={() => saveMode = false}>Send to</button>
          <button type="button" aria-pressed={saveMode} onclick={() => saveMode = true}>Save as Reference</button>
        </div>
        <span>{keys.length} {keys.length === 1 ? 'item' : 'items'}</span>
      {:else}
        <strong>Send to</strong>
        <span>{keys.length} {keys.length === 1 ? 'item as a reference' : 'items as references'}</span>
      {/if}
      <button type="button" class="close" disabled={busy} aria-label="Close destinations" onclick={onClose}><Icon name="x" size={14} /></button>
    </header>
    {#if !short.current || !saveMode}
      <label class="search">
        <Icon name="search" size={14} />
        <input use:autofocus type="search" placeholder="Find a channel or thread" aria-label="Find a channel or thread"
          disabled={busy} bind:value={query} onkeydown={e => {
            if (isPlainKey(e) && e.key === 'ArrowDown') { e.preventDefault(); list?.querySelector('button')?.focus(); }
            if (isPlainEnter(e)) { e.preventDefault(); if (rows.length) void send(rows[0]); }
          }} />
      </label>
      <div class="destinations" use:rovingList={'button'} bind:this={list}>
        {#each rows as row (row.id)}
          {@const name = channelLabel(row.channel)}
          <button type="button" disabled={busy || changed} class:thread={!!row.thread}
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
        <input id="shelf-note" disabled={busy} aria-label="Optional note" placeholder="Optional note" bind:value={note} onkeydown={preventRepeatedEnter} />
        <div class="footer">
          <select disabled={busy} bind:value={destination} aria-label="Destination channel">
            {#if !chosen}<option disabled value={destination}>Choose a channel</option>{/if}
            {#each permanent as channel (channel.id)}
              <option value={channel.id}>{channelLabel(channel)}</option>
            {/each}
          </select>
          <button type="submit" class="primary" disabled={busy || changed || !chosen || !entries.length} onkeydown={preventRepeatedEnter}>{busy ? 'Saving…' : 'Save'}</button>
        </div>
      </form>
    {/if}
    {#if changed || error || (!chosen && (!short.current || saveMode))}
      <p role="alert">{changed ? 'Shelf changed. Reopen Send to review the items.' : error || 'Choose a channel without automatic expiry.'}</p>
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
  @media (max-height: 344px) {
    header { padding: 7px 10px; }
    .modes { display: flex; gap: 2px; padding: 2px; background: var(--bg-subtle); border-radius: var(--radius-control); }
    .modes button { padding: 3px 7px; font-weight: 500; color: var(--ink-secondary); }
    .modes button[aria-pressed="true"] { color: var(--ink-primary); background: var(--bg-elevated); }
    .destinations { min-height: 34px; }
    .save { border: 0; padding-top: 2px; }
  }
</style>
