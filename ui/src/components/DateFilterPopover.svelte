<script lang="ts">
  import { isCompositionKey, isPlainKey } from '../lib/hotkeys';
  import { showDialog } from '../lib/focus';
  import { dismissLayer } from '../lib/layerStack';
  import { untrack } from 'svelte';
  import {
    buildDateFilter, buildPresetDateFilter, localDayDate, localDayKey, monthNames, orderedRange,
    parseDateInput, resolveDateFilterParams, watchLocalDay,
    type DateFilterMode, type DateFilterPreset, type DateFilterValue
  } from '../lib/dateFilter';
  import CalendarMonth from './CalendarMonth.svelte';

  let {
    value = null,
    trigger,
    onClose,
    activeDates,
    today: todayProp,
    onChange
  }: {
    value: DateFilterValue | null;
    trigger: HTMLButtonElement;
    onClose: () => void;
    activeDates?: Set<string>;
    today?: string;
    onChange: (next: DateFilterValue | null) => void;
  } = $props();

  const presets: { id: DateFilterPreset; label: string }[] = [
    { id: 'today', label: 'Today' },
    { id: '7d', label: '7d' },
    { id: '30d', label: '30d' },
    { id: 'month', label: 'This month' }
  ];
  const modes: DateFilterMode[] = ['range', 'exact', 'after', 'before'];
  const summaryId = $props.id();

  const initial = untrack(() => value);
  let calendar = $state<CalendarMonth>();
  let trackedDay = $state(localDayKey());
  $effect(() => {
    if (todayProp !== undefined) return;
    return watchLocalDay((day) => { trackedDay = day; });
  });
  const today = $derived(todayProp ?? trackedDay);
  const now = $derived(localDayDate(today));
  let mode = $state<DateFilterMode>(initial?.mode ?? 'range');
  let fields = $state([
    dateText(initial?.mode === 'before' ? initial.to : initial?.from),
    dateText(initial?.mode === 'range' ? initial.to : '')
  ]);
  let editing = $state<number | null>(null);
  let showError = $state(false);
  let cursor = $state(initial?.to ?? initial?.from ?? untrack(() => today));
  let preview = $state('');
  let pickerYear = $state<number | null>(null);

  let syncedValue = untrack(() => value);
  $effect(() => {
    const next = value;
    if (!next?.preset || !syncedValue?.preset || next.preset !== syncedValue.preset) {
      syncedValue = next;
      return;
    }
    if (next.from === syncedValue.from && next.to === syncedValue.to) return;
    const prev = syncedValue;
    syncedValue = next;
    untrack(() => {
      if (mode !== prev.mode) return;
      const prevFields = [
        dateText(prev.mode === 'before' ? prev.to : prev.from),
        dateText(prev.mode === 'range' ? prev.to : '')
      ];
      if (fields[0] !== prevFields[0] || fields[1] !== prevFields[1]) return;
      fields = [
        dateText(next.mode === 'before' ? next.to : next.from),
        dateText(next.mode === 'range' ? next.to : '')
      ];
      if (cursor === (prev.to ?? prev.from)) cursor = next.to ?? next.from ?? today;
    });
  });

  const resolved = $derived(resolveDateFilterParams(value, now));
  const first = $derived(parseDateInput(fields[0], now));
  const second = $derived(mode === 'range' ? parseDateInput(fields[1], now) : null);
  const invalid = $derived([!!fields[0].trim() && !first, mode === 'range' && !!fields[1].trim() && !second]);

  $effect(() => {
    showError = false;
    if (!invalid.some(Boolean)) return;
    const timer = window.setTimeout(() => showError = true, 400);
    return () => window.clearTimeout(timer);
  });

  const draft = $derived.by(() => {
    const next = buildDateFilter(mode, first, second);
    return next && value?.preset && mode === value.mode && next.from === value.from && next.to === value.to
      ? value : next;
  });
  const anchor = $derived.by(() => {
    if (mode !== 'range') return null;
    if (!draft) return first ?? second;
    // Focusing a field edits that endpoint. Otherwise a click starts a fresh range.
    return editing === 0 ? second : editing === 1 ? first : null;
  });
  const selection = $derived(anchor && preview ? buildDateFilter('range', anchor, preview) : draft);
  const summary = $derived.by(() => {
    if (showError) return `Try ${dateText(today)}`;
    if (!selection) return anchor ? (first ? 'Select end date' : 'Select start date') : 'Select a date';
    const { from, to } = selection;
    if (from && to && from !== to) {
      return `${dateText(from, from.slice(0, 4) !== to.slice(0, 4))} – ${dateText(to)}`;
    }
    const prefix = mode === 'before' ? 'Before' : mode === 'after' ? 'After' : 'On';
    return `${prefix} ${dateText(from ?? to)}`;
  });

  function dateText(day?: string | null, includeYear = true) {
    if (!day) return '';
    const [year, month, date] = day.split('-');
    return `${monthNames[Number(month) - 1].slice(0, 3)} ${Number(date)}${includeYear ? ', ' + year : ''}`;
  }

  function apply(next: DateFilterValue | null) {
    onClose();
    onChange(next);
  }

  function changeMode(next: DateFilterMode) {
    if (mode === next) return;
    if (mode === 'range' && (next === 'before' || !first) && second) fields[0] = fields[1];
    fields[1] = '';
    editing = null;
    mode = next;
    pickerYear = null;
    preview = '';
    if (first) cursor = first;
  }

  function focusField(index: number, input: HTMLInputElement) {
    editing = index;
    pickerYear = null;
    preview = '';
    cursor = (index ? second : first) ?? cursor;
    input.select();
  }

  function typeDate(index: number, text: string) {
    fields[index] = text;
    preview = '';
    const day = index === 0 ? first : second;
    if (day) cursor = day;
  }

  function finishTyping(index: number, event: FocusEvent) {
    if (invalid[index]) {
      showError = true;
      return;
    }
    if (draft?.mode === 'range' && !(event.relatedTarget instanceof HTMLInputElement)) {
      if (first !== draft.from) editing = 1 - index;
      fields = [dateText(draft.from), dateText(draft.to)];
    } else {
      fields[index] = dateText(index ? second : first);
    }
  }

  function pick(day: string) {
    if (anchor) {
      const [from, to] = orderedRange(anchor, day);
      fields = [dateText(from), dateText(to)];
    } else if (mode === 'range' && editing === 1) {
      fields = ['', dateText(day)];
    } else {
      fields = [dateText(day), ''];
    }
    editing = null;
    preview = '';
  }

  function keydown(event: KeyboardEvent) {
    if (isCompositionKey(event) || event.altKey || event.ctrlKey || event.metaKey) return;
    if (event.key === 'Escape') {
      dismissLayer(event, [
        pickerYear != null && (() => { pickerYear = null; void calendar?.focusDay(); }),
        onClose
      ]);
      return;
    }
    if (event.target instanceof HTMLInputElement) {
      if (!isPlainKey(event)) return;
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        void calendar?.focusDay();
      } else if (event.key === 'Enter' && !draft && anchor) {
        event.preventDefault();
        event.target.form?.querySelectorAll('input')[first ? 1 : 0].focus();
      }
      return;
    }
    if (event.key === 'Enter' && draft && !anchor && event.target instanceof HTMLButtonElement &&
      event.target.dataset.day && (cursor === first || cursor === second)) {
      event.preventDefault();
      apply(draft);
      return;
    }
    calendar?.navigate(event);
  }

  function cancel(event: Event) {
    event.preventDefault();
    if (pickerYear) {
      pickerYear = null;
      void calendar?.focusDay();
    } else {
      onClose();
    }
  }

  function position(dialog: HTMLDialogElement) {
    const viewport = window.visualViewport;
    function visibleTrigger() {
      if (trigger.getBoundingClientRect().width) return trigger;
      return Array.from(document.querySelectorAll<HTMLButtonElement>(
        '[data-date-filter-trigger], [data-utility-overflow], [data-filter-trigger]'
      )).find(button => button.getBoundingClientRect().width) ?? trigger;
    }
    function place() {
      const button = visibleTrigger();
      const rect = button.getBoundingClientRect();
      const rail = button.closest('[data-wzyrm-part="utility-rail"]');
      const left = (viewport?.offsetLeft ?? 0) + 8;
      const top = (viewport?.offsetTop ?? 0) + 8;
      const width = (viewport?.width ?? window.innerWidth) - 16;
      const height = (viewport?.height ?? window.innerHeight) - 16;
      dialog.style.maxWidth = `${width}px`;
      dialog.style.maxHeight = `${height}px`;
      const panel = dialog.getBoundingClientRect();
      const maxLeft = left + width - panel.width;
      const maxTop = top + height - panel.height;
      const x = rail ? rail.getBoundingClientRect().left - panel.width - 8 : rect.right - panel.width;
      const header = button.closest('[data-wzyrm-part="header"]');
      const y = rail ? rect.top : (header?.getBoundingClientRect().bottom ?? rect.bottom) + 4;
      dialog.style.left = `${Math.max(left, Math.min(x, maxLeft))}px`;
      dialog.style.top = `${Math.max(top, Math.min(y, maxTop))}px`;
    }
    place();
    void calendar?.focusDay();
    const observer = new ResizeObserver(place);
    observer.observe(dialog);
    observer.observe(trigger);
    window.addEventListener('resize', place);
    viewport?.addEventListener('resize', place);
    viewport?.addEventListener('scroll', place);
    return {
      destroy() {
        observer.disconnect();
        window.removeEventListener('resize', place);
        viewport?.removeEventListener('resize', place);
        viewport?.removeEventListener('scroll', place);
        visibleTrigger().focus({ preventScroll: true });
      }
    };
  }
</script>

<dialog use:showDialog={onClose} use:position data-date-filter-popover aria-label="Date filter" oncancel={cancel} onkeydown={keydown}>
  <form onsubmit={(e) => { e.preventDefault(); if (draft) apply(draft); }}>
    <div class="modes" data-tauri-drag-region role="group" aria-label="Filter mode">
      {#each modes as option (option)}
        <button type="button" aria-pressed={mode === option} onclick={() => changeMode(option)}>
          {option[0].toUpperCase() + option.slice(1)}
        </button>
      {/each}
    </div>
    <div class="presets" role="group" aria-label="Quick presets">
      {#each presets as preset (preset.id)}
        <button type="button" aria-pressed={draft?.preset === preset.id}
          onclick={() => apply(buildPresetDateFilter(preset.id))}>{preset.label}</button>
      {/each}
    </div>
    <div class="fields">
      {#each mode === 'range' ? ['From', 'To'] : ['Date'] as label, i}
        <label class:invalid={showError && invalid[i]}>
          {label}
          <input type="text" autocomplete="off" spellcheck="false"
            aria-invalid={invalid[i]} aria-describedby={showError && invalid[i] ? summaryId : undefined} value={fields[i]}
            onfocus={(e) => focusField(i, e.currentTarget)}
            oninput={(e) => typeDate(i, e.currentTarget.value)}
            onblur={(e) => finishTyping(i, e)} />
        </label>
      {/each}
    </div>

    <CalendarMonth bind:this={calendar} bind:cursor bind:pickerYear {today} {activeDates}
      from={selection?.from ?? anchor ?? undefined}
      to={mode === 'exact' ? selection?.from : selection?.to ?? anchor ?? undefined}
      onPick={pick} onPreview={(day) => preview = anchor ? day : ''} />

    <footer>
      <span id={summaryId} class:invalid={showError} aria-live="polite">{summary}</span>
      {#if resolved}
        <button type="button" onclick={() => apply(null)}>Clear</button>
      {/if}
      <button type="submit" disabled={!draft}>Apply</button>
    </footer>
  </form>
</dialog>

<style>
  button {
    display: inline-flex;
    align-items: center;
    border-radius: var(--radius-control);
    font-size: 11.5px;
    font-weight: 500;
  }
  button {
    justify-content: center;
    cursor: pointer;
  }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  dialog {
    position: fixed;
    inset: auto;
    margin: 0;
    width: min(316px, 100dvw - 16px);
    padding: 0;
    overflow: auto;
    overscroll-behavior: contain;
    scroll-padding-bottom: 52px;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
    border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-popover);
    font-size: 12px;
    font-variant-numeric: tabular-nums;
    line-height: 1.35;
  }
  dialog::backdrop { background: transparent; }
  form { --pad: 12px; display: grid; gap: 10px; padding: var(--pad) var(--pad) 0; grid-template-columns: minmax(0, 1fr); }
  .modes {
    display: grid;
    grid-template-columns: repeat(4, 1fr);
    --mode-inset: 3px;
    padding: var(--mode-inset);
    border-radius: var(--radius-card);
    background: var(--bg-hover);
  }
  .modes button { border-radius: max(0px, calc(var(--radius-card) - var(--mode-inset))); color: var(--ink-secondary); height: 26px; }
  .modes button:hover { color: var(--ink-primary); }
  .modes button[aria-pressed="true"], footer button[type="submit"] {
    color: var(--action-primary-ink);
    background: var(--action-primary-bg);
    outline-color: var(--action-primary-ink);
    outline-offset: -4px;
  }
  .presets, .fields { display: flex; gap: 6px; }
  .presets button {
    position: relative;
    height: 24px;
    padding: 0 6px;
    flex: 1 0 auto;
    color: var(--ink-secondary);
  }
  .presets button + button::before {
    content: '';
    position: absolute;
    left: -4px;
    width: 1px;
    height: 10px;
    background: var(--border-subtle);
  }
  .presets button:hover, footer button[type="button"]:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .presets button[aria-pressed="true"] { background: var(--accent-soft); color: var(--accent); }
  .fields { margin-bottom: 2px; gap: 8px; }
  label {
    display: flex;
    align-items: center;
    flex: 1;
    min-width: 0;
    height: 34px;
    gap: 8px;
    padding: 0 8px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-muted);
    border: 1px solid color-mix(in srgb, var(--ink-muted) 30%, var(--ink-faint));
    border-radius: var(--radius-card);
    cursor: text;
  }
  label:focus-within { border-color: var(--accent); color: var(--accent); }
  input {
    width: 100%;
    min-width: 0;
    height: 100%;
    color: var(--ink-primary);
    font: 400 11.5px var(--font-mono);
    outline: none;
  }
  label.invalid, footer .invalid { color: var(--status-danger-ink); border-color: var(--status-danger); }
  footer {
    position: sticky;
    bottom: 0;
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 10px var(--pad);
    margin-inline: calc(-1 * var(--pad));
    border-top: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    background: var(--bg-elevated);
  }
  footer span { margin-right: auto; font-size: 11.5px; text-wrap: balance; }
  footer button { height: 28px; padding: 0 8px; }
  footer button[type="submit"] { padding: 0 14px; }
  footer button[type="submit"]:enabled:hover { background: var(--action-primary-hover); }
  footer button[type="submit"]:disabled { background: var(--bg-subtle); color: var(--ink-muted); cursor: default; }
  @media (max-width: 330px) {
    form { --pad: 8px; }
    .fields { gap: 4px; }
    label { gap: 4px; padding: 0 5px; }
    input { font-size: 11px; }
    .presets button { padding: 0 3px; }
  }
  @media (max-width: 284px) {
    label { flex-direction: column; align-items: start; gap: 0; height: 44px; padding: 3px 6px; }
    .presets button { padding: 0 1px; }
  }
  @media (max-height: 500px) {
    form { gap: 6px; --pad: 8px; }
    .modes { --mode-inset: 2px; }
    .modes button { height: 24px; }
    .fields { margin-bottom: 0; }
    footer { padding-block: 5px; }
    footer button { height: 26px; }
  }
  @media (max-height: 500px) and (min-width: 285px) {
    label { height: 30px; }
  }
  @media (max-height: 358px) {
    form { gap: 2px; padding-top: 4px; }
    .modes { --mode-inset: 1px; }
    footer { padding-block: 2px; }
    footer button { height: 24px; }
  }
  @media (max-height: 358px) and (min-width: 285px) {
    label { height: 26px; }
  }
</style>
