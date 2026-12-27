<script lang="ts">
  import type { Snippet } from 'svelte';
  import { dismissLayer } from '../lib/layerStack';
  import { restoreFocus, showDialog } from '../lib/focus';

  let { anchor, label, menu = false, busy = false, onClose, children }: {
    anchor: HTMLElement;
    label: string;
    busy?: boolean;
    menu?: boolean;
    onClose: () => void;
    children: Snippet;
  } = $props();

  function display(node: HTMLDialogElement) {
    if (!menu || typeof node.showPopover !== 'function') return showDialog(node, () => { if (!busy) onClose(); });
    const restore = restoreFocus(node);
    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    node.popover = 'manual';
    node.showPopover();
    node.open = true;
    function outside(event: Event) {
      if (!busy && !node.contains(event.target as Node) && !anchor.contains(event.target as Node)) onClose();
    }
    window.addEventListener('pointerdown', outside, options);
    window.addEventListener('focusin', outside, options);
    window.addEventListener('keydown', e => dismissLayer(e, [!busy && onClose]), options);
    queueMicrotask(() => node.querySelector<HTMLButtonElement>('button:enabled')?.focus({ preventScroll: true }));
    return { destroy() {
      events.abort();
      if (node.matches(':popover-open')) node.hidePopover();
      restore.destroy();
    } };
  }

  function position(node: HTMLDialogElement) {
    function align() {
      const target = anchor.getBoundingClientRect();
      const width = node.offsetWidth;
      const height = node.offsetHeight;
      const left = Math.max(6, Math.min(innerWidth - width - 6, target.right - width));
      const above = target.top - height - 8;
      node.style.left = left + 'px';
      node.style.top = Math.max(6, Math.min(innerHeight - height - 6, above >= 6 ? above : target.bottom + 8)) + 'px';
    }
    const observer = new ResizeObserver(align);
    observer.observe(node);
    window.addEventListener('resize', align);
    align();
    return { destroy() {
      observer.disconnect();
      window.removeEventListener('resize', align);
    } };
  }
</script>

<dialog tabindex="-1" use:display use:position aria-label={label}
  oncancel={e => { e.preventDefault(); if (!busy) onClose(); }}>
  {@render children()}
</dialog>

<style>
  dialog {
    position: fixed;
    inset: auto;
    margin: 0;
    padding: 0;
    overflow: auto;
    max-width: calc(100vw - 12px);
    max-height: calc(100dvh - 12px);
    border: 1px solid var(--border-subtle);
    border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
    font-size: 12px;
    user-select: none;
  }
  dialog::backdrop { background: transparent; }
</style>
