<script lang="ts">
  import { autofocus, escape, restoreFocus } from '../lib/focus';
  import { isTagDelimiter, parseTags } from '../lib/tags';

  let {
    variant, draft = $bindable(''), saving = false, onAdd, onApply, onClose
  }: {
    variant: 'card' | 'inspector' | 'tab' | 'batch' | 'selection';
    draft?: string;
    saving?: boolean;
    onAdd: (tags: string[]) => void;
    onApply?: (tags: string[]) => void;
    onClose: () => void;
  } = $props();

  let input: HTMLInputElement;
  const batch = $derived(variant === 'batch' || variant === 'selection');

  export function focus() {
    autofocus(input);
  }

  function submit(close = false) {
    if (saving) return;
    const tags = parseTags(draft, batch);
    if (close && tags.length && onApply) return onApply(tags);
    draft = '';
    if (tags.length) onAdd(tags);
    if (close || !tags.length) onClose();
    else focus();
  }
</script>

<form
  class="inline-flex items-center gap-1 shrink-0"
  use:restoreFocus
  use:escape={onClose}
  onsubmit={(e) => { e.preventDefault(); submit(true); }}
  onfocusout={(e) => {
    if (variant !== 'card' && !batch && !draft.trim() && !e.currentTarget.contains(e.relatedTarget as Node | null)) onClose();
  }}
>
  <input
    bind:this={input}
    bind:value={draft}
    readonly={saving}
    use:autofocus
    aria-label={variant === 'selection' ? 'Tags for selected files' : batch ? 'Tags for selected tabs' : 'Tag name'}
    placeholder={batch ? 'tag1, tag2' : variant === 'card' ? 'Add tag…' : 'tag…'}
    autocomplete="off"
    onkeydown={(e) => {
      if (!isTagDelimiter(e)) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Enter' || draft.trim()) submit();
    }}
    class={batch
      ? 'h-6 w-24 px-1.5 rounded-md bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)] placeholder:text-[var(--ink-muted)] font-mono-meta text-[11px] outline-none'
      : `font-mono-meta px-1.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-[var(--ink-primary)] outline-none ${variant === 'card' ? 'w-24' : 'w-20'} ${variant === 'tab' ? 'text-[10.5px] py-0.2' : 'text-[11px] py-0.5'}`}
  />
  {#if batch}
    <button type="submit" disabled={saving} onmousedown={(e) => e.preventDefault()}
      class="h-6 px-2 rounded-md border border-current/25 hover:bg-[var(--action-primary-hover)] font-medium cursor-pointer">
      Apply
    </button>
  {/if}
</form>
