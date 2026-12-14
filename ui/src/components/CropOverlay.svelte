<script lang="ts">
  import { autofocus } from '../lib/focus';
  import { adjustCrop, cropPoint, type Crop, type Point } from '../lib/pieces';

  let { width, height, rect = $bindable(), adjusting = $bindable(false) }: {
    width: number; height: number; rect: Crop | null; adjusting: boolean;
  } = $props();

  let surface: HTMLButtonElement;
  let drag: { id: number; handle: string; start: Point; initial: Crop | null } | undefined;

  function point(e: PointerEvent) {
    return cropPoint({ x: e.clientX, y: e.clientY }, surface.getBoundingClientRect(), width, height);
  }

  function start(e: PointerEvent) {
    if (e.button || drag) return;
    e.preventDefault();
    surface.focus();
    surface.setPointerCapture(e.pointerId);
    const handle = (e.target as HTMLElement).dataset.handle ?? 'draw';
    drag = { id: e.pointerId, handle, start: point(e), initial: rect };
    adjusting = true;
  }

  function move(e: PointerEvent) {
    if (!drag || drag.id !== e.pointerId) return;
    rect = adjustCrop(drag.initial, drag.handle, drag.start, point(e), width, height);
  }

  function end(e: PointerEvent) {
    if (!drag || drag.id !== e.pointerId) return;
    if (e.type === 'pointerup') move(e);
    if (e.type !== 'pointerup' || !rect?.w || !rect.h) rect = drag.initial;
    drag = undefined;
    adjusting = false;
  }

  function arrow(e: KeyboardEvent) {
    if (!e.key.startsWith('Arrow') || drag) return;
    e.preventDefault();
    const step = e.shiftKey ? 10 : 1;
    const dx = e.key === 'ArrowRight' ? step : e.key === 'ArrowLeft' ? -step : 0;
    const dy = e.key === 'ArrowDown' ? step : e.key === 'ArrowUp' ? -step : 0;
    if (!rect) {
      rect = { x: Math.floor(width / 4), y: Math.floor(height / 4), w: Math.ceil(width / 2), h: Math.ceil(height / 2) };
    } else if (e.altKey) {
      rect = { ...rect, w: Math.min(width - rect.x, Math.max(1, rect.w + dx)), h: Math.min(height - rect.y, Math.max(1, rect.h + dy)) };
    } else rect = adjustCrop(rect, 'move', { x: 0, y: 0 }, { x: dx, y: dy }, width, height);
  }
</script>

<button type="button" bind:this={surface} use:autofocus class="bounds" aria-label="Crop image"
  title="Drag to select. Arrow keys move the crop. Alt and arrow keys resize."
  onkeydown={arrow} onpointerdown={start} onpointermove={move}
  onpointerup={end} onpointercancel={end} onlostpointercapture={end}>
  {#if rect && rect.w && rect.h}
    <span class="crop" data-handle="move" style:left={rect.x / width * 100 + '%'} style:top={rect.y / height * 100 + '%'}
      style:width={rect.w / width * 100 + '%'} style:height={rect.h / height * 100 + '%'}>
      {#each ['nw', 'ne', 'sw', 'se', 'n', 'e', 's', 'w'] as handle}
        <span data-handle={handle} style:cursor={handle + '-resize'}
          style:left={handle.includes('w') ? '0' : handle.includes('e') ? '100%' : '50%'}
          style:top={handle.includes('n') ? '0' : handle.includes('s') ? '100%' : '50%'}></span>
      {/each}
    </span>
  {/if}
</button>

<style>
  .bounds { padding: 0; width: 100%; height: 100%; position: absolute; inset: 0; touch-action: none; user-select: none; cursor: crosshair; overflow: hidden; }
  .bounds:focus-visible { outline: 2px solid var(--accent); }
  .crop { position: absolute; cursor: move; border: 1px solid var(--crop-line); outline: 1px solid var(--crop-outline); }
  .crop::before { content: ''; position: absolute; inset: 0; outline: 100vmax solid var(--crop-mask); pointer-events: none; }
  .crop > span { position: absolute; width: 18px; height: 18px; transform: translate(-50%, -50%); display: grid; place-items: center; }
  .crop > span::after { content: ''; background: var(--crop-line); border: 1px solid var(--crop-outline); width: 9px; height: 9px; border-radius: 2px; }
  @media (pointer: coarse) { .crop > span { width: 30px; height: 30px; } }
</style>
