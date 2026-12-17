<script lang="ts">
  import type { Snippet } from 'svelte';
  import { showDialog } from '../lib/focus';

  let { anchor, label, busy = false, onClose, children }: {
    anchor: HTMLElement;
    label: string;
    busy?: boolean;
    onClose: () => void;
    children: Snippet;
  } = $props();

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

<dialog use:showDialog={() => { if (!busy) onClose(); }} use:position aria-label={label}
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
