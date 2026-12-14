<script lang="ts">
  import { tick } from 'svelte';
  import { monthGrid, monthNames, shiftDays, shiftMonths } from '../lib/dateFilter';
  import Icon from './Icon.svelte';

  let {
    cursor = $bindable(),
    pickerYear = $bindable(),
    today, from, to, activeDates, onPick, onPreview
  }: {
    cursor: string;
    pickerYear: number | null;
    today: string;
    from?: string;
    to?: string;
    activeDates?: Set<string>;
    onPick: (day: string) => void;
    onPreview: (day: string) => void;
  } = $props();

  const weekdays = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
  const dayLabel = new Intl.DateTimeFormat('en-US', { dateStyle: 'full', timeZone: 'UTC' });
  const monthKey = $derived(cursor.slice(0, 7));
  const month = $derived(Number(cursor.slice(5, 7)) - 1);
  const year = $derived(Number(cursor.slice(0, 4)));
  const weeks = $derived(monthGrid(monthKey));
  const firstYear = $derived(Math.max(1, Math.min(9995, (pickerYear ?? year) - 2)));
  const years = $derived(Array.from({ length: 5 }, (_, i) => firstYear + i));
  let calendar: HTMLDivElement;

  export async function focusDay() {
    await tick();
    const button = calendar?.querySelector<HTMLButtonElement>('[data-day][tabindex="0"]');
    button?.focus({ preventScroll: true });
    button?.scrollIntoView({ block: 'nearest' });
  }

  async function focusYear() {
    await tick();
    calendar?.querySelector<HTMLButtonElement>('.years [aria-pressed="true"]')?.focus();
  }

  function togglePicker() {
    onPreview('');
    pickerYear = pickerYear ? null : year;
    if (pickerYear) void focusYear();
    else void focusDay();
  }

  function showDay(day: string, focus = false) {
    if (day < '0001-01-01' || day > '9999-12-31') return;
    cursor = day;
    pickerYear = null;
    onPreview('');
    if (focus) void focusDay();
  }

  function step(direction: number) {
    if (pickerYear) pickerYear = Math.min(9999, Math.max(1, pickerYear + direction));
    else showDay(shiftMonths(cursor, direction));
  }

  function jump(nextYear: number, nextMonth: number) {
    showDay(shiftMonths(cursor, (nextYear - year) * 12 + nextMonth - month), true);
  }

  export function navigate(event: KeyboardEvent) {
    const key = event.key;
    if (key === 'PageUp' || key === 'PageDown') {
      event.preventDefault();
      step(key === 'PageUp' ? -1 : 1);
      if (pickerYear) void focusYear();
      else {
        void focusDay();
        onPreview(cursor);
      }
      return;
    }
    const delta = { ArrowLeft: -1, ArrowRight: 1, ArrowUp: -7, ArrowDown: 7 }[key];
    if (!delta) return;
    event.preventDefault();
    if (pickerYear) {
      const options = Array.from(calendar.querySelectorAll<HTMLButtonElement>('.picker button'));
      const index = options.indexOf(event.target as HTMLButtonElement);
      let next = index + (Math.abs(delta) === 7 ? Math.sign(delta) * 3 : delta);
      if (index < 0) next = years.indexOf(pickerYear);
      else if (index < years.length && key === 'ArrowDown') next = years.length + Math.round(index / 2);
      else if (index >= years.length && index < years.length + 3 && key === 'ArrowUp') next = (index - years.length) * 2;
      options[Math.max(0, Math.min(options.length - 1, next))].focus();
    } else {
      showDay(shiftDays(cursor, delta), true);
      onPreview(cursor);
    }
  }
</script>

<div class="calendar" bind:this={calendar}>
  <div class="navigation">
    <button type="button" class="heading" aria-expanded={!!pickerYear}
      title={pickerYear ? 'Show calendar' : 'Choose month and year'}
      onclick={togglePicker}>
      <span aria-live="polite">{monthNames[month]} {pickerYear ?? year}</span>
      <Icon name={pickerYear ? 'chevron-up' : 'chevron-down'} size={14} />
    </button>
    {#if monthKey !== today.slice(0, 7) || (pickerYear && pickerYear !== year)}
      <button type="button" class="today" aria-label="Go to today" onclick={() => showDay(today, true)}>Today</button>
    {/if}
    <button type="button" aria-label={pickerYear ? 'Previous year' : 'Previous month'}
      disabled={pickerYear ? pickerYear === 1 : monthKey === '0001-01'} onclick={() => step(-1)}>
      <Icon name="chevron-left" size={16} />
    </button>
    <button type="button" aria-label={pickerYear ? 'Next year' : 'Next month'}
      disabled={pickerYear ? pickerYear === 9999 : monthKey === '9999-12'} onclick={() => step(1)}>
      <Icon name="chevron-right" size={16} />
    </button>
  </div>

  {#if pickerYear}
    <div class="picker">
      <div class="years" role="group" aria-label="Year">
        {#each years as option (option)}
          <button type="button" aria-pressed={option === pickerYear}
            onclick={() => jump(option, month)}>{option}</button>
        {/each}
      </div>
      <div class="months" role="group" aria-label="Month">
        {#each monthNames as name, index (name)}
          <button type="button" aria-label={name} aria-pressed={index === month && year === pickerYear}
            onclick={() => jump(pickerYear ?? year, index)}>{name.slice(0, 3)}</button>
        {/each}
      </div>
    </div>
  {:else}
    <table role="grid" aria-label={`${monthNames[month]} ${year}`} aria-multiselectable="true">
      <thead>
        <tr>
          {#each weekdays as name (name)}
            <th scope="col" abbr={name}>{name.slice(0, 2)}</th>
          {/each}
        </tr>
      </thead>
      <tbody onpointerleave={() => onPreview('')}>
        {#each weeks as week}
          <tr>
            {#each week as day}
              {@const start = day === from}
              {@const end = day === to}
              {@const selected = !!(from || to) && (!from || day >= from) && (!to || day <= to)}
              {@const active = activeDates?.has(day)}
              <td aria-selected={selected}>
                <button type="button" class="day" data-day={day} tabindex={day === cursor ? 0 : -1}
                  class:outside={!day.startsWith(monthKey)} class:start class:end
                  class:band={selected && from !== to}
                  disabled={day < '0001-01-01' || day > '9999-12-31'}
                  aria-current={day === today ? 'date' : undefined}
                  aria-label={dayLabel.format(new Date(day)) + (active ? ', has saved items' : '')}
                  onpointerenter={(e) => { if (e.pointerType !== 'touch') onPreview(day); }}
                  onclick={() => { showDay(day, true); onPick(day); }}>
                  <span class:active>{Number(day.slice(-2))}</span>
                </button>
              </td>
            {/each}
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</div>

<style>
  .calendar {
    --day-size: 36px;
    --weekday-height: 26px;
    font-variant-numeric: tabular-nums;
  }
  button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  button:disabled { cursor: default; }
  .navigation { display: flex; align-items: center; gap: 2px; margin-bottom: 2px; }
  .navigation button { height: 28px; min-width: 28px; color: var(--ink-secondary); }
  .navigation .heading {
    margin-right: auto;
    padding: 0 4px;
    gap: 4px;
    color: var(--ink-primary);
    font-size: 14px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }
  .navigation .today { padding: 0 6px; font-size: 11.5px; font-weight: 500; }
  .navigation button:enabled:hover, .picker button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  table { width: 100%; table-layout: fixed; border-collapse: collapse; }
  th { height: var(--weekday-height); color: var(--ink-muted); font-size: 11px; font-weight: 500; }
  td { padding: 0; }
  .day {
    display: flex;
    position: relative;
    height: var(--day-size);
    width: 100%;
    font-size: 13px;
    color: var(--ink-primary);
  }
  .day.outside { color: color-mix(in srgb, var(--ink-faint) 38%, var(--ink-secondary)); }
  .day.band.outside { color: var(--ink-secondary); }
  .band::before {
    content: '';
    position: absolute;
    inset: 2px 0;
    background: var(--accent-soft);
  }
  .start::before { left: 50%; }
  .end::before { right: 50%; }
  td:first-child .band::before { border-radius: var(--radius-card) 0 0 var(--radius-card); }
  td:last-child .band::before { border-radius: 0 var(--radius-card) var(--radius-card) 0; }
  .day span {
    position: relative;
    display: grid;
    place-items: center;
    width: min(100%, calc(var(--day-size) - 2px));
    height: calc(var(--day-size) - 2px);
    border-radius: 50%;
  }
  .day[aria-current] span {
    outline: 1px solid var(--accent);
    outline-offset: -1px;
    font-weight: 600;
  }
  .day:enabled:not(.start, .end):hover span { background: var(--bg-hover); color: var(--ink-primary); }
  .day:is(.start, .end) span, .years button[aria-pressed="true"] {
    color: var(--accent-fg);
    background: var(--accent);
    font-weight: 500;
  }
  .day:is(.start, .end)[aria-current] span { outline-color: var(--accent-fg); outline-offset: -2px; }
  .day:focus-visible { outline: none; }
  .day:focus-visible span { outline: 2px solid var(--accent); outline-offset: 0; }
  .day:is(.start, .end):focus-visible span, .years button[aria-pressed="true"]:focus-visible {
    outline: 2px solid var(--accent-fg);
    outline-offset: -3px;
  }
  .active::after {
    content: '';
    position: absolute;
    bottom: 5px;
    width: 3px;
    height: 3px;
    border-radius: 50%;
    background: var(--ink-muted);
  }
  .day:is(.start, .end) .active::after { background: var(--accent-fg); }
  .picker {
    display: flex;
    flex-direction: column;
    height: calc(6 * var(--day-size) + var(--weekday-height));
    gap: 8px;
    padding: 8px 0 4px;
  }
  .years, .months { display: grid; gap: 4px; grid-template-columns: repeat(5, 1fr); }
  .years { padding-bottom: 12px; border-bottom: 1px solid var(--border-hairline); }
  .years button { height: 30px; }
  .months { grid-template-columns: repeat(3, 1fr); flex: 1; font-size: 13px; }
  .months button[aria-pressed="true"] {
    color: var(--accent);
    background: var(--accent-soft);
    border: 1px solid var(--accent);
    font-weight: 600;
  }
  @media (max-height: 500px), (max-width: 290px) {
    .calendar { --day-size: clamp(24px, (100dvh - 218px) / 6, 32px); --weekday-height: 20px; }
    .navigation { gap: 0; margin-bottom: 0; }
    .navigation button { height: 26px; }
    .navigation .heading { font-size: 13px; gap: 2px; padding: 0 2px; }
    .navigation .today { padding: 0 3px; }
    .day { font-size: 12px; }
    .active::after { bottom: 3px; }
    .day span { padding-bottom: 2px; }
  }
  @media (max-height: 358px) {
    .calendar { --weekday-height: 17px; }
    .navigation button { height: 24px; }
  }
  @media (max-width: 284px) {
    .calendar { --day-size: clamp(24px, (100dvh - 238px) / 6, 30px); }
    .navigation button { min-width: 24px; }
    .navigation .heading { font-size: 12px; padding: 0; }
    .navigation .today { padding: 0; }
  }
</style>
