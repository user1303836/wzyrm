<script lang="ts">
  import { isPlainKey } from '../lib/hotkeys';
  import { visualViewportBounds } from '../lib/mobile';
  import { tick } from 'svelte';
  import { channelLabel } from '../lib/channels';
  import { filterChannels } from '../lib/destinations';
  import { autofocus, escape } from '../lib/focus';
  import type { Channel } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';

  let { channels, channel, onPick }: {
    channels: Channel[];
    channel?: Channel;
    onPick: (channel: Channel) => void;
  } = $props();

  const listId = $props.id();
  let root: HTMLDivElement;
  let trigger: HTMLButtonElement;
  let open = $state(false);
  let query = $state('');
  let activeId = $state<string>();
  let pickerStyle = $state<{ bottom: number; right: number; maxHeight: number }>();
  const matches = $derived(filterChannels(channels, query));
  const index = $derived(matches.findIndex(ch => ch.id === activeId));
  const label = $derived(channel ? channelLabel(channel) : 'Choose channel');

  function updateBounds() {
    if (!root) return;
    const { top } = visualViewportBounds(root);
    const rect = root.getBoundingClientRect();
    pickerStyle = {
      bottom: Math.max(8, window.innerHeight - rect.top + 8),
      right: Math.max(8, window.innerWidth - rect.right),
      maxHeight: Math.max(0, Math.floor(rect.top - 8 - (top + 8)))
    };
  }

  $effect(() => {
    if (!open) {
      pickerStyle = undefined;
      return;
    }
    updateBounds();
    const viewport = window.visualViewport;
    const frame = root?.closest<HTMLElement>('.app-viewport');
    const composer = root?.closest<HTMLElement>('[data-wzyrm-part="composer"]');
    const observer = new ResizeObserver(updateBounds);
    if (root) observer.observe(root);
    if (frame) observer.observe(frame);
    if (composer) observer.observe(composer);
    function outside(e: Event) {
      if (e.target instanceof Node && !root.contains(e.target)) open = false;
    }
    document.addEventListener('pointerdown', outside, true);
    document.addEventListener('focusin', outside);
    viewport?.addEventListener('resize', updateBounds);
    viewport?.addEventListener('scroll', updateBounds);
    window.addEventListener('resize', updateBounds);
    window.addEventListener('orientationchange', updateBounds);
    return () => {
      observer.disconnect();
      document.removeEventListener('pointerdown', outside, true);
      document.removeEventListener('focusin', outside);
      viewport?.removeEventListener('resize', updateBounds);
      viewport?.removeEventListener('scroll', updateBounds);
      window.removeEventListener('resize', updateBounds);
      window.removeEventListener('orientationchange', updateBounds);
    };
  });

  async function highlight(next: number) {
    activeId = matches.length ? matches[(next + matches.length) % matches.length].id : undefined;
    await tick();
    root?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' });
  }

  export function show() {
    open = true;
    query = '';
    updateBounds();
    void highlight(Math.max(0, channels.findIndex(ch => ch.id === channel?.id)));
  }

  function close() {
    open = false;
    trigger.focus({ preventScroll: true });
  }

  function choose(ch: Channel) {
    open = false;
    onPick(ch);
  }

  function keydown(e: KeyboardEvent) {
    if (!isPlainKey(e) || !['ArrowDown', 'ArrowUp', 'Enter'].includes(e.key)) return;
    e.preventDefault();
    if (e.key === 'Enter') {
      if (!e.repeat && matches[index]) choose(matches[index]);
    } else void highlight(e.key === 'ArrowDown' ? index + 1 : Math.max(index, 0) - 1);
  }
</script>

<div bind:this={root} class="destination" class:needed={!channel}>
  <button type="button" class="pill" bind:this={trigger} onclick={() => open ? close() : show()} aria-expanded={open}
    aria-haspopup="listbox" aria-controls={open ? listId : undefined}
    aria-label={`Destination ${label}`} title={`Change destination (${label})`}>
    <span class="truncate">{label}</span>
    <Icon name="chevron-down" size={12} />
  </button>
  {#if open}
    <div class="picker" data-wzyrm-part="channel-picker" use:escape={close}
      style:bottom={pickerStyle ? `${pickerStyle.bottom}px` : undefined}
      style:right={pickerStyle ? `${pickerStyle.right}px` : undefined}
      style:max-height={pickerStyle ? `${pickerStyle.maxHeight}px` : undefined}>
      <div class="filter">
        <Icon name="search" size={14} />
        <input use:autofocus aria-label="Find a channel" placeholder="Find a channel..." role="combobox"
          aria-autocomplete="list" aria-expanded="true" aria-controls={listId}
          aria-activedescendant={matches[index] ? `${listId}-${index}` : undefined}
          value={query} oninput={e => { query = e.currentTarget.value; void highlight(0); }} onkeydown={keydown} />
      </div>
      {#if activeId && index < 0 && matches.length}
        <p role="status">Channel unavailable. Choose another channel.</p>
      {/if}
      <div id={listId} class="options" role="listbox" aria-label="Channels">
        {#each matches as ch, i (ch.id)}
          <button type="button" id={`${listId}-${i}`} role="option" aria-selected={i === index}
            tabindex="-1" onpointermove={() => activeId = ch.id} onclick={() => choose(ch)}>
            <ChannelSymbol channel={ch} size={15} />
            <span class="truncate">{channelLabel(ch, false)}</span>
            {#if ch.id === channel?.id}<Icon name="check" size={14} class="ml-auto" />{/if}
          </button>
        {:else}
          <p>No matching channels</p>
        {/each}
      </div>
    </div>
  {/if}
</div>

<style>
  .destination { position: relative; min-width: 0; max-width: min(32%, 168px); flex: none; }
  .pill {
    display: flex;
    align-items: center;
    gap: 4px;
    height: 28px;
    margin-block: 2px;
    max-width: 100%;
    padding: 0 8px;
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 100ms;
  }
  .pill:hover, .pill[aria-expanded="true"] { color: var(--ink-primary); background: var(--bg-hover); }
  .pill:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  @media (max-width: 767px), (pointer: coarse) and (width < 64rem) and (height < 32rem) {
    .destination.needed { max-width: 48%; }
    .pill { height: 32px; margin-block: 6px; }
    .pill::after { content: ''; position: absolute; inset: 0; }
  }
  .picker {
    position: fixed;
    z-index: 45;
    display: flex;
    flex-direction: column;
    width: min(252px, 100vw - 108px);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    overflow: hidden;
    font-size: 13px;
  }
  .filter, .options button { align-items: center; gap: 8px; }
  .filter { flex: none; display: flex; padding: 0 12px; height: 38px; color: var(--ink-secondary); border-bottom: 1px solid var(--border-hairline); }
  input { flex: 1; min-width: 0; color: var(--ink-primary); outline: none; }
  input::placeholder, p { color: var(--ink-secondary); }
  p { padding: 8px; }
  .options { flex: 1 1 auto; min-height: 0; max-height: 244px; overflow-y: auto; padding: 5px; }
  .options button {
    display: grid;
    grid-template-columns: 15px minmax(0, 1fr) 14px;
    text-align: start;
    height: 32px;
    width: 100%;
    padding: 0 8px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .options button[aria-selected="true"] { background: var(--bg-selected); color: var(--ink-primary); }
</style>
