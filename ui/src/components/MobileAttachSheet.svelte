<script lang="ts">
  import { showDialog } from '../lib/focus';
  import { isTauri } from '../lib/native';
  import { attachmentChoices } from '../lib/voiceMemo';
  import Icon from './Icon.svelte';

  let { onChoose, onClose }: {
    onChoose: (accept: string) => void;
    onClose: () => void;
  } = $props();

  let dialog: HTMLDialogElement;
  let drag = $state<{ id: number; start: number }>();
  let offset = $state(0);

  function pointerDown(e: PointerEvent) {
    if (!e.isPrimary || e.button !== 0 || e.target === dialog) return;
    if (e.pointerType === 'mouse' && isTauri() && e.target instanceof Element && e.target.closest('header')) return;
    drag = { id: e.pointerId, start: e.clientY };
  }

  function pointerMove(e: PointerEvent) {
    if (drag?.id !== e.pointerId) return;
    const distance = Math.max(0, e.clientY - drag.start);
    if (distance > 6) dialog.setPointerCapture(e.pointerId);
    offset = distance;
  }

  function endDrag(e: PointerEvent) {
    if (drag?.id !== e.pointerId) return;
    if (e.type === 'pointerup' && e.clientY - drag.start >= dialog.clientHeight * 0.22) onClose();
    drag = undefined;
    offset = 0;
  }
</script>

<dialog use:showDialog={onClose} bind:this={dialog} aria-label="Add attachments"
  class:dragging={!!drag} style:transform={`translateY(${offset}px)`}
  oncancel={e => { e.preventDefault(); onClose(); }}
  onpointerdown={pointerDown} onpointermove={pointerMove}
  onpointerup={endDrag} onpointercancel={endDrag}>
  <div class="sheet" data-wzyrm-part="attachment-sheet">
    <div class="grip"></div>
    <header data-tauri-drag-region>
      <h2>Add attachments</h2>
      <button type="button" aria-label="Close attachments" onclick={onClose}><Icon name="x" size={18} /></button>
    </header>
    <div class="tiles">
      {#each attachmentChoices as choice (choice.label)}
        <button type="button" onclick={() => { dialog.close(); onChoose(choice.accept); }}>
          <Icon name={choice.icon} size={23} />
          {choice.label}
        </button>
      {/each}
    </div>
  </div>
</dialog>

<style>
  dialog {
    position: fixed;
    inset: auto 0 0;
    margin: 0;
    width: 100%;
    max-width: none;
    height: min(42dvh, 360px);
    border: 0;
    border-radius: var(--radius-overlay) var(--radius-overlay) 0 0;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    box-shadow: var(--shadow-popover);
    overflow: hidden;
    touch-action: none;
    user-select: none;
    -webkit-user-select: none;
  }
  dialog::backdrop { background: var(--bg-overlay); }
  .sheet {
    display: flex;
    flex-direction: column;
    height: 100%;
    padding: 9px 16px max(16px, env(safe-area-inset-bottom));
    padding-inline: max(16px, env(safe-area-inset-left)) max(16px, env(safe-area-inset-right));
  }
  .grip { margin: 0 auto; width: 36px; height: 4px; border-radius: 4px; background: var(--border-strong); flex: none; }
  header { display: flex; align-items: center; justify-content: space-between; margin-block: 4px 10px; }
  h2 { font-size: 15px; font-weight: 600; letter-spacing: -.015em; }
  button {
    display: flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    border-radius: var(--radius-card);
    transition: background-color 120ms;
  }
  header button { width: 40px; height: 40px; margin-right: -9px; color: var(--ink-secondary); }
  .tiles { flex: 1; display: grid; grid-template-columns: repeat(6, 1fr); grid-template-rows: 1fr 1fr; gap: 8px; }
  .tiles button {
    grid-column: span 2;
    min-width: 0;
    flex-direction: column;
    gap: 9px;
    font-size: 13px;
    font-weight: 500;
    background: var(--bg-subtle);
  }
  .tiles button:nth-child(n+4) { grid-column: span 3; }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  button:hover, .tiles button:active { background: var(--bg-hover); }
  @media (max-height: 550px) {
    .sheet { padding-block: 6px max(8px, env(safe-area-inset-bottom)); }
    header { margin-block: 0 4px; }
    .tiles button { flex-direction: row; gap: 5px; }
  }
  @media (max-height: 460px) and (min-width: 480px) {
    .tiles { grid-template-columns: repeat(5, 1fr); grid-template-rows: 1fr; }
    .tiles button:nth-child(n) { grid-column: span 1; flex-direction: column; }
  }
  @media (prefers-reduced-motion: no-preference) {
    dialog[open] { animation: rise 150ms ease-out; }
    dialog:not(.dragging) { transition: transform 120ms ease-out; }
    dialog::backdrop { animation: dim 120ms ease-out; }
  }
  @keyframes rise { from { transform: translateY(100%); } }
  @keyframes dim { from { opacity: 0; } }
</style>
