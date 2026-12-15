<script lang="ts">
  import { tick, type Snippet } from 'svelte';
  import { insertFile, keyboardMove } from '../lib/stagedFiles';

  let { files = $bindable(), split = $bindable(), children }: {
    files: File[];
    split: boolean;
    children: Snippet<[file: File, index: number]>;
  } = $props();

  const dragType = 'application/x-wzyrm-staged-file';
  let strip: HTMLDivElement;
  let moving = $state<File | null>(null);
  let focused = $state<File>();
  const tabStop = $derived(focused && files.includes(focused) ? focused : files[0]);
  let gap = $state(-1);
  let announcement = $state('');

  function start(e: DragEvent, file: File) {
    if (!e.dataTransfer || files.length < 2) return;
    moving = file;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData(dragType, file.name);
  }

  function reset() {
    moving = null;
    gap = -1;
  }

  async function reorder(next: File[], file: File) {
    if (files === next) return;
    files = next;
    const index = next.indexOf(file);
    announcement = `${file.name}, ${index + 1} of ${next.length}`;
    await tick();
    const tile = strip?.children[index] as HTMLElement | undefined;
    tile?.focus({ preventScroll: true });
    tile?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  function drag(e: DragEvent) {
    if (!moving || !e.dataTransfer?.types.includes(dragType)) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = 'move';
    const from = files.indexOf(moving);
    const before = Array.from(strip.children).findIndex((tile, i) => {
      const box = tile.getBoundingClientRect();
      const middle = box.left + box.width / 2;
      return i < from ? e.clientX <= middle : e.clientX < middle;
    });
    const target = before < 0 ? files.length : before;
    gap = target === from || target === from + 1 ? -1 : target;
    if (e.type === 'drop') {
      if (gap !== -1) void reorder(insertFile(files, from, gap), moving);
      reset();
    }
  }

  function keydown(e: KeyboardEvent, i: number) {
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
    e.preventDefault();
    e.stopPropagation();
    if (e.altKey) void reorder(keyboardMove(files, i, e.key), files[i]);
    else {
      const next = i + (e.key === 'ArrowLeft' ? -1 : 1);
      (strip.children[next] as HTMLElement | undefined)?.focus();
    }
  }
</script>

<div class="staged" data-wzyrm-part="staged-attachments">
  {#if files.length >= 2}
    <div class="modes" role="group" aria-label="Save attachments as">
      <button type="button" aria-pressed={!split} onclick={() => split = false}>One post</button>
      <button type="button" aria-pressed={split} onclick={() => split = true}
        title="One file per post. Keep the note on the first and tags on every post.">Split ({files.length} posts)</button>
    </div>
  {/if}
  <div role="grid" aria-label="Staged files">
    <div class="strip" data-staged-strip role="row" tabindex="-1" bind:this={strip}
      ondragover={drag} ondrop={drag} ondragleave={(e) => {
        if (!(e.relatedTarget instanceof Node && strip.contains(e.relatedTarget))) gap = -1;
      }}>
      {#each files as file, i (file)}
        <div role="gridcell" tabindex={tabStop === file ? 0 : -1}
          onfocus={() => focused = file}
          aria-label={`${file.name}, ${i + 1} of ${files.length}`} aria-keyshortcuts="Alt+ArrowLeft Alt+ArrowRight"
          class="tile" class:moving={moving === file} class:before={gap === i} class:after={gap === files.length && i === gap - 1}
          data-staged-file={file.name} draggable={files.length > 1}
          ondragstart={(e) => start(e, file)} ondragend={reset} onkeydown={(e) => keydown(e, i)}>
          {@render children(file, i)}
        </div>
      {/each}
    </div>
  </div>
  <span class="sr-only" aria-live="polite">{announcement}</span>
</div>

<style>
  .staged { border-bottom: 1px solid var(--border-hairline); }
  .modes {
    display: flex;
    width: fit-content;
    margin: 9px 12px 0;
    padding: 2px;
    background: var(--bg-subtle);
    border-radius: var(--radius-control);
    font-size: 11.5px;
    font-weight: 500;
    font-variant-numeric: tabular-nums;
  }
  .modes button {
    padding: 3px 8px;
    border-radius: 4px;
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .modes button[aria-pressed="true"] {
    color: var(--ink-primary);
    background: var(--bg-canvas);
    box-shadow: inset 0 0 0 1px var(--border-subtle);
  }
  .strip { display: flex; gap: 8px; padding: 9px 12px; overflow-x: auto; }
  .tile { position: relative; flex: none; border-radius: var(--radius-card); }
  .tile[draggable="true"] { cursor: grab; user-select: none; }
  .tile:focus-visible, button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  .moving :global(img) { opacity: .64; }
  .moving :global(> div:not(:has(img))) {
    background: var(--bg-selected);
    outline: 1px dashed var(--ink-muted);
    outline-offset: -1px;
  }
  .before::before, .after::after {
    content: '';
    position: absolute;
    inset-block: 0;
    width: 2px;
    background: var(--accent);
    border-radius: 1px;
  }
  .before::before { left: -5px; }
  .after::after { right: -5px; }
</style>
