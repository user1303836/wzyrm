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
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function localYMDFromISO(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  return toLocalYMD(d);
}

function parseYMD(ymd: string): [number, number, number] | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(ymd.trim());
  if (!m) return null;
  return [Number(m[1]), Number(m[2]), Number(m[3])];
}

export function localDayStartISO(ymd: string): string | undefined {
  const parts = parseYMD(ymd);
  if (!parts) return undefined;
  return new Date(parts[0], parts[1] - 1, parts[2], 0, 0, 0, 0).toISOString();
}

export function localDayEndISO(ymd: string): string | undefined {
  const parts = parseYMD(ymd);
  if (!parts) return undefined;
  return new Date(parts[0], parts[1] - 1, parts[2], 23, 59, 59, 999).toISOString();
}

function formatShortYMD(ymd: string): string {
  const parts = parseYMD(ymd);
  if (!parts) return ymd;
  const d = new Date(parts[0], parts[1] - 1, parts[2]);
  const curYear = new Date().getFullYear();
  return d.toLocaleDateString(undefined, {
    month: 'short',
    day: 'numeric',
    ...(parts[0] !== curYear ? { year: 'numeric' } : {})
  });
}

export function buildPresetDateFilter(preset: DateFilterPreset): DateFilterValue {
  const now = new Date();
  const today = toLocalYMD(now);
  if (preset === 'today') {
    return { mode: 'exact', from: today, preset: 'today' };
  }
  if (preset === '7d') {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 6);
    return { mode: 'range', from: toLocalYMD(start), to: today, preset: '7d' };
  }
  if (preset === '30d') {
    const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 29);
    return { mode: 'range', from: toLocalYMD(start), to: today, preset: '30d' };
  }
  const monthStart = new Date(now.getFullYear(), now.getMonth(), 1);
  return { mode: 'range', from: toLocalYMD(monthStart), to: today, preset: 'month' };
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
    let from = filter.from || '';
    let to = filter.to || '';
    if (from && to && from > to) {
      [from, to] = [to, from];
    }
    const after = from ? localDayStartISO(from) : undefined;
    const before = to ? localDayEndISO(to) : undefined;
    if (!after && !before) return null;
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
