import { unavailableDestination } from './capture.ts';
import { channelLabel } from './channels.ts';
import { matchesHotkey } from './hotkeys.ts';
import { transferSummary } from './offline.ts';
import type { Channel, QueuedDrop } from './types';

export interface QuickCapturePickerState {
  activeId: string | null;
  notice: string | null;
  lostActive: boolean;
}

export interface TrackedSyncEntry {
  id: string;
  libraryId: string | null;
  channelId: string;
  channelSlug: string;
  channelName?: string;
  status: 'pending' | 'failed';
  lastError?: string;
}

export interface ReconciledTrackedSync {
  next: TrackedSyncEntry[];
  completed: TrackedSyncEntry[];
  pendingCount: number;
  uploadingCount: number;
  failed: TrackedSyncEntry[];
  failedDrop?: QueuedDrop;
  clearedWithoutConfirm: boolean;
}

export interface QuickCaptureOutboxSummary {
  label: string;
  tone: 'warn' | 'danger';
  count: number;
  hasUploading: boolean;
  hasQueued: boolean;
  hasFailed: boolean;
}

export function fuzzyScore(haystack: string, needle: string): number {
  if (!needle) return 1;
  const h = haystack.normalize('NFC').toLowerCase();
  const n = needle.normalize('NFC').toLowerCase();
  if (h === n) return 1000;
  if (h.startsWith(n)) return 500 - (h.length - n.length);
  const subIdx = h.indexOf(n);
  if (subIdx >= 0) return 300 - subIdx * 2 - (h.length - n.length);

  let hi = 0;
  let streak = 0;
  let score = 0;
  for (let ni = 0; ni < n.length; ni++) {
    const idx = h.indexOf(n[ni], hi);
    if (idx < 0) return -1;
    if (idx === hi) {
      streak++;
      score += 12 + streak * 4;
    } else {
      streak = 0;
      score += Math.max(1, 10 - (idx - hi));
    }
    hi = idx + 1;
  }
  return score;
}

export function filterQuickCaptureChannels(channels: Channel[], query: string): Channel[] {
  const q = query.trim().replace(/^#/, '');
  if (!q) return channels;
  return channels
    .map((ch) => ({
      ch,
      score: Math.max(fuzzyScore(ch.slug, q), fuzzyScore(channelLabel(ch.slug, false), q), fuzzyScore(ch.name, q))
    }))
    .filter((x) => x.score >= 0)
    .sort((a, b) => b.score - a.score)
    .map((x) => x.ch);
}

export function channelOptionId(channelId: string): string {
  const safe = channelId.replace(/[^a-zA-Z0-9_-]/g, (ch) => `_${ch.codePointAt(0)?.toString(16) ?? ''}_`);
  return `qc-channel-opt-${safe}`;
}

export function shouldToggleQuickCapturePicker(event: KeyboardEvent, combo: string): 'toggle' | 'consume' | 'ignore' {
  if (!matchesHotkey(event, combo, true)) return 'ignore';
  return event.repeat ? 'consume' : 'toggle';
}

export function openQuickCapturePicker(channels: Channel[], selectedId: string): QuickCapturePickerState {
  const activeId = channels.some((ch) => ch.id === selectedId) ? selectedId : (channels[0]?.id ?? null);
  return { activeId, notice: null, lostActive: false };
}

export function updatePickerQuery(
  channels: Channel[],
  query: string
): { filtered: Channel[]; state: QuickCapturePickerState } {
  const filtered = filterQuickCaptureChannels(channels, query);
  return {
    filtered,
    state: { activeId: filtered[0]?.id ?? null, notice: null, lostActive: false }
  };
}

export function stepPickerActive(
  filtered: Channel[],
  state: QuickCapturePickerState,
  delta: -1 | 1
): QuickCapturePickerState {
  if (filtered.length === 0) {
    return { activeId: null, notice: state.notice, lostActive: state.lostActive };
  }
  const idx = state.activeId ? filtered.findIndex((ch) => ch.id === state.activeId) : -1;
  const nextIdx =
    idx < 0
      ? delta > 0
        ? 0
        : filtered.length - 1
      : (idx + delta + filtered.length) % filtered.length;
  return { activeId: filtered[nextIdx].id, notice: null, lostActive: false };
}

export function activatePickerOption(channelId: string): QuickCapturePickerState {
  return { activeId: channelId, notice: null, lostActive: false };
}

export function resolvePickerCommit(filtered: Channel[], activeId: string | null): Channel | undefined {
  if (!activeId) return undefined;
  return filtered.find((ch) => ch.id === activeId);
}

export function reconcilePickerChannels(params: {
  prevChannels: Channel[];
  nextChannels: Channel[];
  query: string;
  selectedId: string;
  state: QuickCapturePickerState;
}): { filtered: Channel[]; state: QuickCapturePickerState } {
  const { prevChannels, nextChannels, query, selectedId, state } = params;
  const filtered = filterQuickCaptureChannels(nextChannels, query);
  if (state.activeId !== null) {
    if (filtered.some((ch) => ch.id === state.activeId)) {
      return { filtered, state: { activeId: state.activeId, notice: null, lostActive: false } };
    }
    const prev = prevChannels.find((ch) => ch.id === state.activeId);
    const label = prev ? channelLabel(prev) : 'Highlighted channel';
    const stillExists = nextChannels.some((ch) => ch.id === state.activeId);
    const notice = stillExists
      ? `${label} changed and left this filter — choose another channel`
      : `${label} is no longer available — choose another channel`;
    return { filtered, state: { activeId: null, notice, lostActive: true } };
  }
  if (!state.lostActive && !query.trim() && prevChannels.length === 0 && filtered.length > 0) {
    return { filtered, state: openQuickCapturePicker(filtered, selectedId) };
  }
  return { filtered, state };
}

export function trackQueuedSync(
  entries: TrackedSyncEntry[],
  drop: Pick<QueuedDrop, 'id' | 'libraryId' | 'channelId' | 'channelSlug'>,
  channel?: Pick<Channel, 'id' | 'slug' | 'name'>
): TrackedSyncEntry[] {
  const nextEntry: TrackedSyncEntry = {
    id: drop.id,
    libraryId: drop.libraryId ?? null,
    channelId: drop.channelId,
    channelSlug: drop.channelSlug,
    channelName: channel?.name,
    status: 'pending'
  };
  const existing = entries.findIndex((entry) => entry.id === drop.id);
  if (existing < 0) return [...entries, nextEntry];
  return entries.map((entry, idx) => (idx === existing ? nextEntry : entry));
}

export function failedSyncStatusText(drop: Pick<QueuedDrop, 'state' | 'lastError'>): string {
  if (drop.state === 'auth_required') return 'Sign in to retry in Transfers';
  if (drop.lastError === unavailableDestination) return 'Destination unavailable — check Transfers';
  return "Couldn't sync — check Transfers";
}

export function reconcileTrackedSync(
  entries: TrackedSyncEntry[],
  dropsByLibrary: Map<string | null, QueuedDrop[]>
): ReconciledTrackedSync {
  const next: TrackedSyncEntry[] = [];
  const completed: TrackedSyncEntry[] = [];
  const failed: TrackedSyncEntry[] = [];
  let pendingCount = 0;
  let uploadingCount = 0;
  let failedDrop: QueuedDrop | undefined;
  let clearedWithoutConfirm = false;

  for (const entry of entries) {
    const drops = dropsByLibrary.get(entry.libraryId) ?? [];
    const live = drops.find((d) => d.id === entry.id);
    if (!live) {
      if (entry.status === 'pending') completed.push(entry);
      else clearedWithoutConfirm = true;
      continue;
    }
    if (live.state === 'editing') {
      clearedWithoutConfirm = true;
      continue;
    }
    if (live.uploading || !live.state || live.state === 'queued') {
      pendingCount++;
      if (live.uploading) uploadingCount++;
      next.push({
        ...entry,
        channelId: live.channelId,
        channelSlug: live.channelSlug,
        status: 'pending',
        lastError: live.lastError
      });
      continue;
    }
    const failedEntry: TrackedSyncEntry = {
      ...entry,
      channelId: live.channelId,
      channelSlug: live.channelSlug,
      status: 'failed',
      lastError: live.lastError
    };
    failed.push(failedEntry);
    if (!failedDrop) failedDrop = live;
    next.push(failedEntry);
  }

  return { next, completed, pendingCount, uploadingCount, failed, failedDrop, clearedWithoutConfirm };
}

export function formatSyncedConfirmation(completed: TrackedSyncEntry[], channels: Channel[]): string {
  if (completed.length === 1) {
    const entry = completed[0];
    const ch = channels.find((c) => c.id === entry.channelId);
    return 'Saved to ' + channelLabel(ch ?? { slug: entry.channelSlug, name: entry.channelName ?? entry.channelSlug });
  }
  return `Saved ${completed.length} captures`;
}

export function backgroundOutboxDrops(drops: QueuedDrop[], heldId?: string): QueuedDrop[] {
  return drops.filter((drop) => drop.id !== heldId && drop.state !== 'editing');
}

export function describeQuickCaptureOutbox(drops: QueuedDrop[], heldId?: string): QuickCaptureOutboxSummary | null {
  const visible = backgroundOutboxDrops(drops, heldId);
  if (visible.length === 0) return null;
  const summary = transferSummary(visible);
  const hasUploading = visible.some((d) => Boolean(d.uploading));
  const hasFailed = visible.some((d) => !d.uploading && (d.state === 'needs_attention' || d.state === 'auth_required'));
  const hasQueued = visible.some((d) => !d.uploading && (!d.state || d.state === 'queued'));
  return {
    label: summary.label,
    tone: summary.tone === 'danger' ? 'danger' : 'warn',
    count: visible.length,
    hasUploading,
    hasQueued,
    hasFailed
  };
}
