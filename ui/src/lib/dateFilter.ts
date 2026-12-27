export type DateFilterMode = 'range' | 'exact' | 'after' | 'before';
export type DateFilterPreset = 'today' | '7d' | '30d' | 'month';

export interface DateFilterValue {
  mode: DateFilterMode;
  from?: string; // YYYY-MM-DD
  to?: string; // YYYY-MM-DD
  preset?: DateFilterPreset;
}

export interface ResolvedDateParams {
  after?: string;
  before?: string;
  date?: string;
  cacheKey: string;
  searchExpr: string;
  label: string;
}

export function toLocalYMD(d: Date): string {
  const y = String(d.getFullYear()).padStart(4, '0');
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function localDayKey(now = new Date()): string {
  return toLocalYMD(now);
}

export function localYMDFromISO(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return toLocalYMD(d);
}

export const monthNames = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December'
] as const;

function parseYMD(ymd: string): Date | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(ymd) || ymd.startsWith('0000')) return null;
  const date = new Date(`${ymd}T12:00:00`);
  return toLocalYMD(date) === ymd ? date : null;
}

export function localDayDate(day: string, fallback = new Date()): Date {
  return parseYMD(day) ?? fallback;
}

function asLocalDate(now: Date | string = new Date()): Date {
  return typeof now === 'string' ? localDayDate(now) : now;
}

export function msUntilNextLocalDay(now = new Date()): number {
  const next = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 0, 0, 0, 0);
  return Math.max(1, next.getTime() - now.getTime());
}

export function isRelativeDatePreset(value: unknown): value is DateFilterPreset {
  return value === 'today' || value === '7d' || value === '30d' || value === 'month';
}

export function parseDateInput(input: string, now = new Date()): string | null {
  const text = input.trim().toLowerCase();
  if (text === 'today') return toLocalYMD(now);
  if (text === 'yesterday') return shiftDays(toLocalYMD(now), -1);

  const numeric = /^(\d{1,2})\/(\d{1,2})\/(\d{4})$/.exec(text);
  const named = /^([a-z]+)\.?\s+(\d{1,2})(?:(?:,\s*|\s+)(\d{4}))?$/.exec(text);
  let ymd = text;
  if (numeric) {
    ymd = `${numeric[3]}-${numeric[1].padStart(2, '0')}-${numeric[2].padStart(2, '0')}`;
  } else if (named) {
    const token = named[1] === 'sept' ? 'sep' : named[1];
    const month = monthNames.findIndex((name) =>
      name.toLowerCase() === token || name.slice(0, 3).toLowerCase() === token
    ) + 1;
    if (!month) return null;
    const year = named[3] ?? now.getFullYear();
    ymd = `${year}-${String(month).padStart(2, '0')}-${named[2].padStart(2, '0')}`;
  }
  return parseYMD(ymd) ? ymd : null;
}

// Use UTC for calendar arithmetic so daylight saving never changes the grid.
export function shiftDays(ymd: string, days: number): string {
  const date = new Date(ymd);
  date.setUTCDate(date.getUTCDate() + days);
  return date.toISOString().split('T')[0];
}

export function shiftMonths(ymd: string, months: number): string {
  const date = new Date(ymd);
  const day = date.getUTCDate();
  date.setUTCMonth(date.getUTCMonth() + months + 1, 0);
  date.setUTCDate(Math.min(day, date.getUTCDate()));
  return date.toISOString().split('T')[0];
}

export function monthGrid(ymd: string): string[][] {
  const first = `${ymd.slice(0, 7)}-01`;
  const offset = new Date(first).getUTCDay();
  return Array.from({ length: 6 }, (_, week) =>
    Array.from({ length: 7 }, (_, day) => shiftDays(first, week * 7 + day - offset))
  );
}

export function orderedRange(from: string, to: string): [string, string] {
  return from && to && from > to ? [to, from] : [from, to];
}

export function buildDateFilter(
  mode: DateFilterMode, first: string | null, second?: string | null
): DateFilterValue | null {
  if (!first || !parseYMD(first)) return null;
  if (mode === 'before') return { mode, to: first };
  if (mode !== 'range') return { mode, from: first };
  if (!second || !parseYMD(second)) return null;
  const [from, to] = orderedRange(first, second);
  return { mode, from, to };
}

export function localDayStartISO(ymd: string): string | undefined {
  const date = parseYMD(ymd);
  if (!date) return undefined;
  date.setHours(0, 0, 0, 0);
  return date.toISOString();
}

export function localDayEndISO(ymd: string): string | undefined {
  const date = parseYMD(ymd);
  if (!date) return undefined;
  date.setHours(23, 59, 59, 999);
  return date.toISOString();
}

function formatShortYMD(ymd: string, now = new Date()): string {
  const d = parseYMD(ymd);
  if (!d) return ymd;
  const curYear = now.getFullYear();
  return d.toLocaleDateString(undefined, {
    month: 'short',
    day: 'numeric',
    ...(d.getFullYear() !== curYear ? { year: 'numeric' } : {})
  });
}

export function buildPresetDateFilter(preset: DateFilterPreset, now = new Date()): DateFilterValue {
  const today = toLocalYMD(now);
  if (preset === 'today') {
    return { mode: 'exact', from: today, preset: 'today' };
  }
  const from = preset === 'month' ? `${today.slice(0, 7)}-01` : shiftDays(today, preset === '7d' ? -6 : -29);
  return { mode: 'range', from, to: today, preset };
}

export function refreshDateFilter(
  filter: DateFilterValue | null,
  now: Date | string = new Date()
): DateFilterValue | null {
  if (!filter || !isRelativeDatePreset(filter.preset)) return filter;
  const next = buildPresetDateFilter(filter.preset, asLocalDate(now));
  if (next.mode === filter.mode && next.from === filter.from && next.to === filter.to && next.preset === filter.preset) {
    return filter;
  }
  return next;
}

export function resolveDateFilterParams(
  filter: DateFilterValue | null,
  now: Date | string = new Date()
): ResolvedDateParams | null {
  if (!filter) return null;
  const ref = asLocalDate(now);
  const active = isRelativeDatePreset(filter.preset) ? buildPresetDateFilter(filter.preset, ref) : filter;

  if (active.mode === 'exact' && active.from) {
    const after = localDayStartISO(active.from);
    const before = localDayEndISO(active.from);
    if (!after || !before) return null;
    const today = toLocalYMD(ref);
    const label = active.from === today ? 'Today' : formatShortYMD(active.from, ref);
    return {
      after,
      before,
      cacheKey: `exact:${active.from}`,
      searchExpr: `after:${after} before:${before}`,
      label
    };
  }

  if (active.mode === 'after' && active.from) {
    const after = localDayStartISO(active.from);
    if (!after) return null;
    return {
      after,
      cacheKey: `after:${active.from}`,
      searchExpr: `after:${after}`,
      label: `After ${formatShortYMD(active.from, ref)}`
    };
  }

  if (active.mode === 'before' && active.to) {
    const before = localDayEndISO(active.to);
    if (!before) return null;
    return {
      before,
      cacheKey: `before:${active.to}`,
      searchExpr: `before:${before}`,
      label: `Before ${formatShortYMD(active.to, ref)}`
    };
  }

  if (active.mode === 'range' && (active.from || active.to)) {
    const [from, to] = orderedRange(active.from || '', active.to || '');
    const after = from ? localDayStartISO(from) : undefined;
    const before = to ? localDayEndISO(to) : undefined;
    if ((from && !after) || (to && !before)) return null;
    let label = '';
    if (active.preset === '7d') label = 'Last 7d';
    else if (active.preset === '30d') label = 'Last 30d';
    else if (active.preset === 'month') label = 'This month';
    else if (from && to) label = `${formatShortYMD(from, ref)} – ${formatShortYMD(to, ref)}`;
    else if (from) label = `After ${formatShortYMD(from, ref)}`;
    else label = `Before ${formatShortYMD(to, ref)}`;

    const exprParts: string[] = [];
    if (after) exprParts.push(`after:${after}`);
    if (before) exprParts.push(`before:${before}`);

    return {
      after,
      before,
      cacheKey: `range:${from}..${to}`,
      searchExpr: exprParts.join(' '),
      label
    };
  }

  return null;
}

export function matchesDateFilter(
  iso: string,
  params: Pick<ResolvedDateParams, 'after' | 'before'> | null
): boolean {
  if (!params) return true;
  const saved = Date.parse(iso);
  return !((params.after && saved < Date.parse(params.after)) || (params.before && saved > Date.parse(params.before)));
}

export interface WatchLocalDayTarget {
  addEventListener: (type: string, listener: EventListenerOrEventListenerObject) => void;
  removeEventListener: (type: string, listener: EventListenerOrEventListenerObject) => void;
}

export interface WatchLocalDayOptions {
  now?: () => Date;
  targetWindow?: (WatchLocalDayTarget & {
    setTimeout?: (cb: () => void, ms: number) => ReturnType<typeof setTimeout> | number;
    clearTimeout?: (id: number | undefined) => void;
  }) | null;
  targetDocument?: (WatchLocalDayTarget & { hidden?: boolean }) | null;
  maxTimerMs?: number;
}

const DEFAULT_MAX_DAY_TIMER_MS = 3_600_000;
const EARLY_WAKE_FLOOR_MS = 50;

export function watchLocalDay(
  onRollover: (day: string, at: Date) => void,
  options: WatchLocalDayOptions = {}
): () => void {
  const now = options.now ?? (() => new Date());
  const win = options.targetWindow !== undefined
    ? options.targetWindow
    : (typeof window !== 'undefined' ? window : null);
  const doc = options.targetDocument !== undefined
    ? options.targetDocument
    : (typeof document !== 'undefined' ? document : null);
  const maxTimerMs = Math.max(EARLY_WAKE_FLOOR_MS, options.maxTimerMs ?? DEFAULT_MAX_DAY_TIMER_MS);
  const schedule = (fn: () => void, ms: number): ReturnType<typeof setTimeout> | number => (
    win?.setTimeout ? win.setTimeout(fn, ms) : globalThis.setTimeout(fn, ms)
  );
  const cancel = (id: ReturnType<typeof setTimeout> | number) => {
    if (win?.clearTimeout) win.clearTimeout(id as number);
    else globalThis.clearTimeout(id as ReturnType<typeof setTimeout>);
  };

  let stopped = false;
  let timer: ReturnType<typeof setTimeout> | number | undefined;
  let lastDay = localDayKey(now());

  const clear = () => {
    if (timer !== undefined) {
      cancel(timer);
      timer = undefined;
    }
  };

  const arm = (current: Date, fromEarlyWake = false) => {
    clear();
    if (stopped) return;
    const remaining = msUntilNextLocalDay(current);
    const delay = Math.min(maxTimerMs, fromEarlyWake && remaining < EARLY_WAKE_FLOOR_MS ? EARLY_WAKE_FLOOR_MS : remaining);
    timer = schedule(onTimer, delay);
  };

  const check = (fromTimer = false) => {
    if (stopped) return;
    clear();
    const current = now();
    const nextDay = localDayKey(current);
    let rolledOver = false;
    try {
      if (nextDay !== lastDay) {
        lastDay = nextDay;
        rolledOver = true;
        onRollover(nextDay, current);
      }
    } finally {
      if (!stopped) arm(now(), fromTimer && !rolledOver);
    }
  };

  const onTimer = () => check(true);
  const onWake = () => check(false);
  const onVisibility = () => {
    if (!doc?.hidden) check(false);
  };

  win?.addEventListener('focus', onWake);
  win?.addEventListener('pageshow', onWake);
  win?.addEventListener('online', onWake);
  doc?.addEventListener('visibilitychange', onVisibility);
  arm(now());

  return () => {
    if (stopped) return;
    stopped = true;
    clear();
    win?.removeEventListener('focus', onWake);
    win?.removeEventListener('pageshow', onWake);
    win?.removeEventListener('online', onWake);
    doc?.removeEventListener('visibilitychange', onVisibility);
  };
}

export interface LocalDayRolloverOptions {
  getDay: () => string;
  setDay: (day: string) => void;
  getDateFilter: () => DateFilterValue | null;
  onDateFilterRollover: (next: DateFilterValue, resolved: ResolvedDateParams | null, at: Date) => void;
  onDayRollover?: (day: string, at: Date) => void;
}

export function createLocalDayRollover(opts: LocalDayRolloverOptions, watchOpts?: WatchLocalDayOptions) {
  function sync(at = watchOpts?.now?.() ?? new Date()): boolean {
    const day = localDayKey(at);
    if (day === opts.getDay()) return false;
    opts.setDay(day);
    opts.onDayRollover?.(day, at);
    const current = opts.getDateFilter();
    const next = refreshDateFilter(current, at);
    if (next && next !== current) {
      opts.onDateFilterRollover(next, resolveDateFilterParams(next, at), at);
    }
    return true;
  }

  return {
    sync,
    start: () => watchLocalDay((_, at) => sync(at), watchOpts)
  };
}
