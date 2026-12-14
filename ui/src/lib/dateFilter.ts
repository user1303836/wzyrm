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

function formatShortYMD(ymd: string): string {
  const d = parseYMD(ymd);
  if (!d) return ymd;
  const curYear = new Date().getFullYear();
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

export function resolveDateFilterParams(filter: DateFilterValue | null): ResolvedDateParams | null {
  if (!filter) return null;

  if (filter.mode === 'exact' && filter.from) {
    const after = localDayStartISO(filter.from);
    const before = localDayEndISO(filter.from);
    if (!after || !before) return null;
    const today = toLocalYMD(new Date());
    const label = filter.from === today ? 'Today' : formatShortYMD(filter.from);
    return {
      after,
      before,
      cacheKey: `exact:${filter.from}`,
      searchExpr: `after:${after} before:${before}`,
      label
    };
  }

  if (filter.mode === 'after' && filter.from) {
    const after = localDayStartISO(filter.from);
    if (!after) return null;
    return {
      after,
      cacheKey: `after:${filter.from}`,
      searchExpr: `after:${after}`,
      label: `After ${formatShortYMD(filter.from)}`
    };
  }

  if (filter.mode === 'before' && filter.to) {
    const before = localDayEndISO(filter.to);
    if (!before) return null;
    return {
      before,
      cacheKey: `before:${filter.to}`,
      searchExpr: `before:${before}`,
      label: `Before ${formatShortYMD(filter.to)}`
    };
  }

  if (filter.mode === 'range' && (filter.from || filter.to)) {
    const [from, to] = orderedRange(filter.from || '', filter.to || '');
    const after = from ? localDayStartISO(from) : undefined;
    const before = to ? localDayEndISO(to) : undefined;
    if ((from && !after) || (to && !before)) return null;
    let label = '';
    if (filter.preset === '7d') label = 'Last 7d';
    else if (filter.preset === '30d') label = 'Last 30d';
    else if (filter.preset === 'month') label = 'This month';
    else if (from && to) label = `${formatShortYMD(from)} – ${formatShortYMD(to)}`;
    else if (from) label = `After ${formatShortYMD(from)}`;
    else label = `Before ${formatShortYMD(to)}`;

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
