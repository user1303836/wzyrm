<script lang="ts">
  import { onMount } from 'svelte';
  import { isCompositionKey, comboFromKeyboardEvent, formatComboDisplay, HOTKEY_DEFS, normalizeComboString, type HotkeyMap } from '../lib/hotkeys';
  import { getQuickCaptureShortcut, getQuickFindShortcut, setQuickCaptureShortcut, setQuickFindShortcut } from '../lib/native';

  let { kind, hotkeys }: { kind: 'find' | 'capture'; hotkeys: HotkeyMap } = $props();
  const find = $derived(kind === 'find');
  const label = $derived(find ? 'Global Quick Find' : 'Global Quick Capture');
  const defaultCombo = $derived(find ? 'CommandOrControl+Shift+K' : 'CommandOrControl+Shift+Space');
  let binding = $state('');
  let recording = $state(false);
  let saving = $state(false);
  let error = $state('');

  onMount(() => {
    (find ? getQuickFindShortcut() : getQuickCaptureShortcut())
      .then((value) => binding = value)
      .catch(() => error = 'Could not load shortcut.');
  });

  async function apply(value: string) {
    recording = false;
    saving = true;
    error = '';
    try {
      binding = await (find ? setQuickFindShortcut : setQuickCaptureShortcut)(value);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      saving = false;
    }
  }

  function record(e: KeyboardEvent) {
    if (!recording || isCompositionKey(e) || e.key === 'Tab') return;
    e.preventDefault();
    e.stopPropagation();
    if (e.key === 'Escape') {
      recording = false;
      return;
    }
    const combo = e.code === 'Space'
      ? [e.metaKey || e.ctrlKey ? 'Mod' : '', e.altKey ? 'Alt' : '', e.shiftKey ? 'Shift' : '', 'Space'].filter(Boolean).join('+')
      : comboFromKeyboardEvent(e);
    if (!combo || e.repeat) return;
    if (!e.metaKey && !e.ctrlKey && !e.altKey) {
      error = 'Include Command, Control or Alt.';
      return;
    }
    const conflict = HOTKEY_DEFS.find((def) => normalizeComboString(hotkeys[def.id]) === combo);
    if (conflict) {
      error = `Already used by ${conflict.label}.`;
      return;
    }
    void apply(combo.replace(/^Mod\+/, 'CommandOrControl+'));
  }
</script>

<div>
  <div class="flex items-center gap-2 py-1">
    <span class="flex-1 text-[12.5px] font-medium">{label}</span>
    <button
      type="button"
      disabled={saving}
      aria-label={`Change ${label} shortcut`}
      class="shortcut-recorder font-mono-meta rounded-md border border-[var(--border-subtle)] bg-[var(--bg-canvas)] px-2 py-1 text-[11.5px] cursor-pointer focus-visible:border-[var(--accent)]"
      onclick={(e) => { e.currentTarget.focus(); error = ''; recording = true; }}
      onblur={() => recording = false}
      onkeydown={record}
    >
      {recording ? 'Press keys' : formatComboDisplay(binding.replace(/commandorcontrol|cmdorctrl/i, 'Mod')) || 'Off'}
    </button>
    <button type="button" disabled={!binding || saving} onclick={() => apply('')} class="cursor-pointer text-[11.5px] text-[var(--ink-secondary)] disabled:invisible">Disable</button>
    <button type="button" disabled={saving} onclick={() => apply(defaultCombo)} class="cursor-pointer text-[11.5px] text-[var(--ink-secondary)]">Reset</button>
  </div>
  {#if error}<p class="text-[11.5px] text-[var(--status-danger-ink)]" role="alert">{error}</p>{/if}
</div>
