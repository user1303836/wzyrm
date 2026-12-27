import { formatTimeExact } from './format.ts';

export const MINUTE_MS = 60_000;
export const HOUR_MS = 3_600_000;
export const DAY_MS = 86_400_000;

const HOUR_ROUND_THRESHOLD_MS = 59.5 * MINUTE_MS;
const DAY_ROUND_THRESHOLD_MS = 23.5 * HOUR_MS;
const DEFAULT_MAX_TIMER_MS = HOUR_MS;
const EARLY_WAKE_FLOOR_MS = 25;

export type ExpiryState = 'upcoming' | 'imminent' | 'due';

export interface ExpiryDisplay {
  state: ExpiryState;
  expiresAt: string;
  expiresAtMs: number;
  remainingMs: number;
  prefix: string;
  value: string;
  label: string;
  title: string;
}

export function describeItemExpiry(
  expiresAt: string | null | undefined,
  nowMs = Date.now(),
  formatExact: (iso: string) => string = formatTimeExact
): ExpiryDisplay | null {
  if (!expiresAt) return null;
  const expiresAtMs = Date.parse(expiresAt);
  if (!Number.isFinite(expiresAtMs)) return null;

  const remainingMs = expiresAtMs - nowMs;
  const exact = formatExact(expiresAt);

  if (remainingMs <= 0) {
    return {
      state: 'due',
      expiresAt,
      expiresAtMs,
      remainingMs,
      prefix: '',
      value: '',
      label: 'Due for removal',
      title: `Expired ${exact} — awaiting removal`
    };
  }

  if (remainingMs < MINUTE_MS) {
    return {
      state: 'imminent',
      expiresAt,
      expiresAtMs,
      remainingMs,
      prefix: 'Expires in',
      value: '<1m',
      label: 'Expires in <1m',
      title: `Expires ${exact}`
    };
  }

  let value: string;
  if (remainingMs >= DAY_ROUND_THRESHOLD_MS) {
    value = `${Math.round(remainingMs / DAY_MS)}d`;
  } else if (remainingMs >= HOUR_ROUND_THRESHOLD_MS) {
    value = `${Math.round(remainingMs / HOUR_MS)}h`;
  } else {
    value = `${Math.round(remainingMs / MINUTE_MS)}m`;
  }

  return {
    state: 'upcoming',
    expiresAt,
    expiresAtMs,
    remainingMs,
    prefix: 'Expires in',
    value,
    label: `Expires in ${value}`,
    title: `Expires ${exact}`
  };
}

export function nextExpiryDelayMs(
  expiresAtMs: number,
  nowMs = Date.now(),
  maxDelayMs = DEFAULT_MAX_TIMER_MS
): number | null {
  if (!Number.isFinite(expiresAtMs)) return null;
  const remainingMs = expiresAtMs - nowMs;
  if (remainingMs <= 0) return null;

  let delayMs: number;
  if (remainingMs < MINUTE_MS) {
    // Wake directly at the expiry deadline so the badge flips immediately.
    delayMs = remainingMs;
  } else if (remainingMs < HOUR_ROUND_THRESHOLD_MS) {
    const minutes = Math.round(remainingMs / MINUTE_MS);
    const lowerBoundMs = minutes <= 1 ? MINUTE_MS : (minutes - 0.5) * MINUTE_MS;
    delayMs = remainingMs - lowerBoundMs + 1;
  } else if (remainingMs < DAY_ROUND_THRESHOLD_MS) {
    const hours = Math.round(remainingMs / HOUR_MS);
    const lowerBoundMs = hours <= 1 ? HOUR_ROUND_THRESHOLD_MS : (hours - 0.5) * HOUR_MS;
    delayMs = remainingMs - lowerBoundMs + 1;
  } else {
    const days = Math.round(remainingMs / DAY_MS);
    const lowerBoundMs = days <= 1 ? DAY_ROUND_THRESHOLD_MS : (days - 0.5) * DAY_MS;
    delayMs = remainingMs - lowerBoundMs + 1;
  }

  const cap = Math.max(1, maxDelayMs);
  return Math.max(1, Math.min(cap, Math.ceil(delayMs)));
}

export interface ExpiryClockTarget {
  addEventListener: (type: string, listener: EventListenerOrEventListenerObject) => void;
  removeEventListener: (type: string, listener: EventListenerOrEventListenerObject) => void;
}

export interface ExpirySchedulerOptions {
  now?: () => number;
  targetWindow?: (ExpiryClockTarget & {
    setTimeout?: (cb: () => void, ms: number) => ReturnType<typeof setTimeout> | number;
    clearTimeout?: (id: number | undefined) => void;
  }) | null;
  targetDocument?: (ExpiryClockTarget & { hidden?: boolean }) | null;
  maxTimerMs?: number;
}

export interface ExpiryScheduler {
  subscribe: (expiresAtMs: number, onTick: (nowMs: number) => void) => () => void;
  reconcile: () => void;
  destroy: () => void;
  readonly size: number;
}

interface SchedulerEntry {
  expiresAtMs: number;
  onTick: (nowMs: number) => void;
  nextWakeAt: number | null;
}

export function createExpiryScheduler(options: ExpirySchedulerOptions = {}): ExpiryScheduler {
  const now = options.now ?? (() => Date.now());
  const getWin = () => (
    options.targetWindow !== undefined
      ? options.targetWindow
      : (typeof window !== 'undefined' ? window : null)
  );
  const getDoc = () => (
    options.targetDocument !== undefined
      ? options.targetDocument
      : (typeof document !== 'undefined' ? document : null)
  );
  const maxTimerMs = Math.max(EARLY_WAKE_FLOOR_MS, options.maxTimerMs ?? DEFAULT_MAX_TIMER_MS);

  const schedule = (fn: () => void, ms: number): ReturnType<typeof setTimeout> | number => {
    const win = getWin();
    return win?.setTimeout ? win.setTimeout(fn, ms) : globalThis.setTimeout(fn, ms);
  };
  const cancel = (id: ReturnType<typeof setTimeout> | number) => {
    const win = getWin();
    if (win?.clearTimeout) win.clearTimeout(id as number);
    else globalThis.clearTimeout(id as ReturnType<typeof setTimeout>);
  };

  const entries = new Set<SchedulerEntry>();
  let timer: ReturnType<typeof setTimeout> | number | undefined;
  let listening = false;
  let destroyed = false;

  const clearTimer = () => {
    if (timer !== undefined) {
      cancel(timer);
      timer = undefined;
    }
  };

  const computeNextWake = (expiresAtMs: number, currentNow: number): number | null => {
    const delay = nextExpiryDelayMs(expiresAtMs, currentNow, maxTimerMs);
    return delay === null ? null : currentNow + delay;
  };

  const arm = (currentNow: number, fromEarlyWake = false) => {
    clearTimer();
    if (destroyed || entries.size === 0) return;

    let earliest = Infinity;
    for (const entry of entries) {
      if (entry.nextWakeAt !== null && entry.nextWakeAt < earliest) {
        earliest = entry.nextWakeAt;
      }
    }
    if (!Number.isFinite(earliest)) return;

    const rawDelay = earliest - currentNow;
    const minDelay = fromEarlyWake && rawDelay < EARLY_WAKE_FLOOR_MS ? EARLY_WAKE_FLOOR_MS : 1;
    const delay = Math.max(minDelay, Math.min(maxTimerMs, Math.ceil(rawDelay)));
    timer = schedule(onTimer, delay);
  };

  const onTimer = () => {
    clearTimer();
    if (destroyed) return;
    const currentNow = now();
    let notifiedAny = false;
    try {
      for (const entry of [...entries]) {
        if (!entries.has(entry)) continue;
        if (entry.nextWakeAt !== null && entry.nextWakeAt <= currentNow) {
          entry.nextWakeAt = computeNextWake(entry.expiresAtMs, currentNow);
          notifiedAny = true;
          entry.onTick(currentNow);
        }
      }
    } finally {
      if (!destroyed) arm(now(), !notifiedAny);
    }
  };

  const reconcile = () => {
    if (destroyed || entries.size === 0) return;
    clearTimer();
    const currentNow = now();
    try {
      for (const entry of [...entries]) {
        if (!entries.has(entry)) continue;
        entry.nextWakeAt = computeNextWake(entry.expiresAtMs, currentNow);
        entry.onTick(currentNow);
      }
    } finally {
      if (!destroyed) arm(now(), false);
    }
  };

  const onWake = () => reconcile();
  const onVisibility = () => {
    if (!getDoc()?.hidden) reconcile();
  };

  const attachListeners = () => {
    if (listening || destroyed) return;
    listening = true;
    const win = getWin();
    const doc = getDoc();
    win?.addEventListener('focus', onWake);
    win?.addEventListener('pageshow', onWake);
    win?.addEventListener('online', onWake);
    doc?.addEventListener('visibilitychange', onVisibility);
  };

  const detachListeners = () => {
    if (!listening) return;
    listening = false;
    const win = getWin();
    const doc = getDoc();
    win?.removeEventListener('focus', onWake);
    win?.removeEventListener('pageshow', onWake);
    win?.removeEventListener('online', onWake);
    doc?.removeEventListener('visibilitychange', onVisibility);
  };

  const subscribe = (expiresAtMs: number, onTick: (nowMs: number) => void): (() => void) => {
    if (destroyed || !Number.isFinite(expiresAtMs)) return () => {};
    const currentNow = now();
    const entry: SchedulerEntry = {
      expiresAtMs,
      onTick,
      nextWakeAt: computeNextWake(expiresAtMs, currentNow)
    };
    entries.add(entry);
    attachListeners();
    arm(currentNow, false);

    return () => {
      if (!entries.delete(entry)) return;
      if (entries.size === 0) {
        clearTimer();
        detachListeners();
      } else if (!destroyed) {
        arm(now(), false);
      }
    };
  };

  const destroy = () => {
    if (destroyed) return;
    destroyed = true;
    entries.clear();
    clearTimer();
    detachListeners();
  };

  return {
    subscribe,
    reconcile,
    destroy,
    get size() {
      return entries.size;
    }
  };
}
