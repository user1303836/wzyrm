<script lang="ts">
  import { onDestroy } from 'svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import Icon from './Icon.svelte';

  let { settings = false, missingPreview = false, foreground = false }: {
    settings?: boolean;
    missingPreview?: boolean;
    foreground?: boolean;
  } = $props();

  const tools = useMediaTools();
  const id = Symbol();
  let visible = $state(false);

  export function show() { tools.show(id); }
  onDestroy(() => tools.release(id));

  function watchPreview(node: HTMLElement) {
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting;
      if (!visible) tools.release(id);
    });
    observer.observe(node.parentElement!);
    return { destroy() { observer.disconnect(); visible = false; } };
  }

  $effect(() => {
    if (!tools.missing || tools.dismissed || !missingPreview || !visible || tools.passiveInstalling) return;
    if (foreground || !tools.active) show();
  });
</script>

{#if tools.missing && missingPreview && !tools.dismissed && !tools.passiveInstalling}
  <span hidden use:watchPreview></span>
{/if}
{#if settings || (tools.missing && tools.active === id)}
  <div class="media-tools" class:settings data-wzyrm-part="media-tools">
    <div class="description">
      <strong>
        {settings
          ? 'Audio & video tools'
          : tools.busy
            ? 'Setting up audio & video tools'
            : 'Enable audio and video tools'}
      </strong>
      <p>Generate waveforms, video previews, and export clips directly into other apps.</p>
      {#if tools.error && tools.missing && !tools.busy}<p role="alert">{tools.error}</p>{/if}
    </div>
    <div class="actions">
      {#if tools.busy}
        <span role="status">{tools.passiveInstalling ? 'Setting up automatically…' : 'Installing…'}</span>
      {:else if tools.enabled}
        <span class="enabled"><Icon name="check" size={14} />Enabled</span>
      {:else if tools.missing}
        <button type="button" class="enable" onclick={(e) => { e.stopPropagation(); void tools.enable(); }}>Enable</button>
      {:else}
        <span role="status">Checking…</span>
      {/if}
      {#if !settings}
        <button type="button" onclick={(e) => { e.stopPropagation(); tools.later(); }}>Later</button>
      {/if}
    </div>
  </div>
{/if}

<style>
  .media-tools, .actions, .enabled { display: flex; align-items: center; gap: 6px; }
  .media-tools {
    flex: none; flex-wrap: wrap; justify-content: space-between; gap: 8px 16px;
    padding: 10px 14px; background: var(--bg-elevated); color: var(--ink-primary);
    border-top: 1px solid var(--border-hairline); font-size: 12px; line-height: 1.4;
  }
  .media-tools.settings { padding: 16px 0 0; background: transparent; }
  :global([data-audio-id]) .media-tools { background: transparent; padding: 8px 0 0; }
  .description { flex: 1 1 230px; }
  strong { font-size: 12.5px; font-weight: 500; }
  p { font-size: 11.5px; margin-top: 2px; color: var(--ink-secondary); }
  p[role="alert"] { color: var(--status-danger-ink); }
  .actions { color: var(--ink-secondary); }
  .enabled :global(svg) { color: var(--status-ok); }
  button {
    border-radius: var(--radius-control); min-height: 28px; padding: 4px 10px;
    cursor: pointer; font-weight: 500; transition: background-color 100ms;
  }
  button:hover { background: var(--bg-hover); }
  .enable { color: var(--action-primary-ink); background: var(--action-primary-bg); }
  .enable:hover { background: var(--action-primary-hover); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
</style>
