<script lang="ts">
  import { minSize, maxSize, type SheetPreferences } from '../lib/contactSheet';
  import Icon from './Icon.svelte';

  let { preferences, onChange }: {
    preferences: SheetPreferences;
    onChange: (change: Partial<SheetPreferences>) => void;
  } = $props();
</script>

<div class="tools" data-wzyrm-part="contact-sheet-toolbar" data-browse-nav>
  <div role="group" aria-label="Layout">
    <button type="button" aria-pressed={preferences.layout === 'square'} aria-label="Square" title="Square"
      onclick={() => onChange({ layout: 'square' })}>
      <Icon name="grid" size={15} /><span>Square</span>
    </button>
    <button type="button" aria-pressed={preferences.layout === 'justified'} aria-label="Justified" title="Justified"
      onclick={() => onChange({ layout: 'justified' })}>
      <Icon name="justified" size={15} /><span>Justified</span>
    </button>
  </div>
  <div role="group" aria-label="Spacing" class="spacing">
    <button type="button" aria-pressed={preferences.spacing === 'tight'} aria-label="Tight" title="Tight spacing"
      onclick={() => onChange({ spacing: 'tight' })}>
      <Icon name="tight" size={15} /><span>Tight</span>
    </button>
    <button type="button" aria-pressed={preferences.spacing === 'comfortable'} aria-label="Comfortable" title="Comfortable spacing"
      onclick={() => onChange({ spacing: 'comfortable' })}>
      <Icon name="comfortable" size={15} /><span>Comfortable</span>
    </button>
  </div>
  <label>
    <Icon name="image" size={13} />
    <input type="range" aria-label="Thumbnail size" min={minSize} max={maxSize} value={preferences.size}
      aria-valuetext={`${preferences.size} pixels`} title={`Thumbnail size · ${preferences.size} px`}
      oninput={(e) => onChange({ size: e.currentTarget.valueAsNumber })} />
    <Icon name="image" size={18} />
  </label>
</div>

<style>
  .tools, [role="group"], button, label { display: flex; align-items: center; }
  .tools {
    height: 100%;
    padding: 0 16px;
    gap: 12px;
    background: var(--bg-canvas);
    border-bottom: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    user-select: none;
  }
  [role="group"] { gap: 2px; }
  .spacing { padding-left: 12px; border-left: 1px solid var(--border-hairline); }
  button {
    height: 26px;
    gap: 6px;
    padding-inline: 8px;
    border-radius: var(--radius-control);
    white-space: nowrap;
    font-size: 12px;
    font-weight: 500;
    cursor: pointer;
    transition: background-color 100ms;
  }
  button:hover { background: var(--bg-hover); }
  button[aria-pressed="true"] { color: var(--ink-primary); background: var(--bg-selected); }
  :is(button, input):focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  label { margin-left: auto; gap: 8px; min-width: 0; color: var(--ink-muted); }
  input {
    --track: color-mix(in srgb, var(--ink-muted) 80%, var(--bg-canvas));
    appearance: none;
    width: clamp(84px, 16cqw, 160px);
    min-width: 0;
    height: 22px;
    cursor: pointer;
  }
  input::-webkit-slider-runnable-track { height: 2px; border-radius: 2px; background: var(--track); }
  input::-moz-range-track { height: 2px; border-radius: 2px; background: var(--track); }
  input::-webkit-slider-thumb {
    appearance: none;
    margin-top: -5.5px;
    width: 13px;
    height: 13px;
    border-radius: 50%;
    background: var(--action-primary-bg);
  }
  input::-moz-range-thumb { width: 13px; height: 13px; border: none; border-radius: 50%; background: var(--action-primary-bg); }
  @container feed (width < 620px) {
    .spacing span { display: none; }
  }
  @container feed (width < 460px) {
    span { display: none; }
    button { padding-inline: 6px; }
    .tools { gap: 6px; padding-inline: 10px; }
    .spacing { padding-left: 6px; }
    label { gap: 5px; }
  }
</style>
