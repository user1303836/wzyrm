import { compareTimestamp } from './trashSync.ts';
import type { RoutingRule, WSEvent } from './types';

export type RoutingRulePatch = Partial<
  Pick<
    RoutingRule,
    | 'name'
    | 'enabled'
    | 'priority'
    | 'match_channel'
    | 'match_domain'
    | 'match_kind'
    | 'match_ext'
    | 'match_contains'
    | 'action_channel_slug'
    | 'action_add_tags'
  >
>;

export interface RulesReadToken {
  readonly session: number;
  readonly version: number;
}

interface PendingCreate {
  session: number;
  seenIds: Set<string>;
  deletedIds: Set<string>;
  latestEventAt?: string;
}

interface PendingUpdate {
  id: string;
  session: number;
  patch: RoutingRulePatch;
  seenPatchMatch: boolean;
  superseded: boolean;
}

const MAX_TOMBSTONES = 2000;

function dedupeRules(list: readonly RoutingRule[]): RoutingRule[] {
  const seen = new Set<string>();
  const out: RoutingRule[] = [];
  for (const rule of list) {
    if (!rule?.id || seen.has(rule.id)) continue;
    seen.add(rule.id);
    out.push(rule);
  }
  return out;
}

function sameTags(a?: string[], b?: string[]): boolean {
  const left = a ?? [];
  const right = b ?? [];
  return left.length === right.length && left.every((tag, i) => tag === right[i]);
}

function sameRule(a: RoutingRule | undefined, b: RoutingRule | undefined): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return (
    a.id === b.id &&
    a.name === b.name &&
    a.enabled === b.enabled &&
    a.priority === b.priority &&
    (a.match_channel ?? '') === (b.match_channel ?? '') &&
    (a.match_domain ?? '') === (b.match_domain ?? '') &&
    (a.match_kind ?? '') === (b.match_kind ?? '') &&
    (a.match_ext ?? '') === (b.match_ext ?? '') &&
    (a.match_contains ?? '') === (b.match_contains ?? '') &&
    (a.action_channel_slug ?? '') === (b.action_channel_slug ?? '') &&
    sameTags(a.action_add_tags, b.action_add_tags)
  );
}

function matchesRulePatch(rule: RoutingRule, patch: RoutingRulePatch): boolean {
  if (patch.name !== undefined && rule.name !== patch.name) return false;
  if (patch.enabled !== undefined && rule.enabled !== patch.enabled) return false;
  if (patch.priority !== undefined && rule.priority !== patch.priority) return false;
  if (patch.match_channel !== undefined && (rule.match_channel ?? '') !== patch.match_channel) return false;
  if (patch.match_domain !== undefined && (rule.match_domain ?? '') !== patch.match_domain) return false;
  if (patch.match_kind !== undefined && (rule.match_kind ?? '') !== patch.match_kind) return false;
  if (patch.match_ext !== undefined && (rule.match_ext ?? '') !== patch.match_ext) return false;
  if (patch.match_contains !== undefined && (rule.match_contains ?? '') !== patch.match_contains) return false;
  if (patch.action_channel_slug !== undefined && (rule.action_channel_slug ?? '') !== patch.action_channel_slug) return false;
  if (patch.action_add_tags !== undefined && !sameTags(rule.action_add_tags, patch.action_add_tags)) return false;
  return true;
}

function insertRuleOrdered(list: readonly RoutingRule[], created: RoutingRule): RoutingRule[] {
  const next = [...list, created];
  next.sort((a, b) => (a.priority - b.priority) || compareTimestamp(a.created_at, b.created_at));
  return next;
}

function recordBounded(set: Set<string>, id: string) {
  if (!id) return;
  if (set.has(id)) set.delete(id);
  set.add(id);
  if (set.size > MAX_TOMBSTONES) {
    const oldest = set.values().next().value;
    if (oldest !== undefined) set.delete(oldest);
  }
}

export function rewriteRuleChannels(rule: RoutingRule, renamed: Map<string, string>): RoutingRule {
  let next = rule;
  if (rule.action_channel_slug) {
    const mapped = renamed.get(rule.action_channel_slug) ?? renamed.get(rule.action_channel_slug.toLowerCase());
    if (mapped && mapped !== rule.action_channel_slug) next = { ...next, action_channel_slug: mapped };
  }
  if (rule.match_channel) {
    let changed = false;
    const seen = new Set<string>();
    const out: string[] = [];
    for (const raw of rule.match_channel.split(',')) {
      const trimmed = raw.trim();
      if (!trimmed) continue;
      const prefix = trimmed.startsWith('#') ? '#' : '';
      const slug = prefix ? trimmed.slice(1) : trimmed;
      const mapped = renamed.get(slug) ?? renamed.get(slug.toLowerCase());
      const resolved = mapped ?? slug;
      if (mapped && mapped !== slug) changed = true;
      const key = resolved.toLowerCase();
      if (seen.has(key)) {
        changed = true;
        continue;
      }
      seen.add(key);
      out.push(prefix + resolved);
    }
    if (changed) next = { ...next, match_channel: out.join(',') };
  }
  return next;
}

// Reconciles routing-rule HTTP mutations and snapshot reads against live WS rules.updated events
// so delayed PATCH/POST responses cannot overwrite newer updates or resurrect deleted rules.
export class RulesSync {
  private current: RoutingRule[] = [];
  private session = 0;
  private version = 0;
  private latestSeq = 0;
  private hasLive = false;
  private deletedIds = new Set<string>();
  private pendingCreates = new Set<PendingCreate>();
  private pendingUpdates = new Set<PendingUpdate>();
  private pendingDeletes = 0;
  private publish: (rules: RoutingRule[]) => void;

  constructor(publish: (rules: RoutingRule[]) => void) {
    this.publish = publish;
  }

  get rules(): RoutingRule[] {
    return this.current;
  }

  private hasPendingWrites(): boolean {
    return this.pendingCreates.size > 0 || this.pendingUpdates.size > 0 || this.pendingDeletes > 0;
  }

  private commit(next: RoutingRule[], trackDeletions = true) {
    if (trackDeletions) {
      const nextIds = new Set(next.map(rule => rule.id));
      for (const prev of this.current) {
        if (!nextIds.has(prev.id)) recordBounded(this.deletedIds, prev.id);
      }
      for (const id of nextIds) this.deletedIds.delete(id);
    }
    this.current = next;
    this.version++;
    this.publish(next);
  }

  reset() {
    this.session++;
    this.version++;
    this.latestSeq = 0;
    this.hasLive = false;
    this.deletedIds.clear();
    this.pendingCreates.clear();
    this.pendingUpdates.clear();
    this.pendingDeletes = 0;
    this.current = [];
    this.publish(this.current);
  }

  applyOfflineCache(rules: readonly RoutingRule[] | undefined) {
    if (this.hasLive || this.hasPendingWrites() || !rules) return;
    this.current = dedupeRules(rules);
    this.publish(this.current);
  }

  beginRead(): RulesReadToken {
    return { session: this.session, version: this.version };
  }

  isReadCurrent(token: RulesReadToken): boolean {
    return token.session === this.session && token.version === this.version && !this.hasPendingWrites();
  }

  applyRead(token: RulesReadToken, list: readonly RoutingRule[] | undefined, opts?: { force?: boolean }): boolean {
    if (!list) return false;
    const force = Boolean(opts?.force);
    if (this.hasLive || !force) {
      if (!this.isReadCurrent(token)) return false;
    }
    this.hasLive = true;
    this.commit(dedupeRules(list), !force);
    return true;
  }

  remapChannels(renamed: Map<string, string>) {
    if (!renamed.size || !this.current.length) return;
    const mapped = this.current.map(rule => rewriteRuleChannels(rule, renamed));
    if (mapped.some((rule, i) => rule !== this.current[i])) {
      this.commit(mapped, false);
    }
  }

  observeEvent(ev: Pick<WSEvent, 'type' | 'seq' | 'timestamp' | 'payload'>): boolean {
    if (ev.type !== 'rules.updated' || !Array.isArray(ev.payload)) return false;
    if (ev.seq > 0 && ev.seq <= this.latestSeq) return false;
    if (ev.seq > 0) this.latestSeq = ev.seq;

    const prevById = new Map(this.current.map(rule => [rule.id, rule]));
    const next = dedupeRules(ev.payload as RoutingRule[]);
    const nextById = new Map(next.map(rule => [rule.id, rule]));

    for (const op of this.pendingCreates) {
      for (const seenId of op.seenIds) {
        if (!nextById.has(seenId)) op.deletedIds.add(seenId);
      }
      for (const id of nextById.keys()) op.seenIds.add(id);
      if (ev.timestamp && (!op.latestEventAt || compareTimestamp(ev.timestamp, op.latestEventAt) > 0)) {
        op.latestEventAt = ev.timestamp;
      }
    }

    for (const op of this.pendingUpdates) {
      const prev = prevById.get(op.id);
      const curr = nextById.get(op.id);
      if (!curr) {
        op.superseded = true;
        continue;
      }
      const changed = !sameRule(prev, curr);
      if (op.seenPatchMatch) {
        if (changed) op.superseded = true;
      } else if (changed && matchesRulePatch(curr, op.patch)) {
        op.seenPatchMatch = true;
      }
    }

    this.hasLive = true;
    this.commit(next, true);
    return true;
  }

  async create(run: () => Promise<RoutingRule>): Promise<{ rule: RoutingRule; applied: boolean }> {
    const op: PendingCreate = {
      session: this.session,
      seenIds: new Set(this.current.map(rule => rule.id)),
      deletedIds: new Set()
    };
    this.pendingCreates.add(op);
    try {
      const created = await run();
      const applied = this.finishCreate(op, created);
      return { rule: created, applied };
    } finally {
      this.pendingCreates.delete(op);
    }
  }

  private finishCreate(op: PendingCreate, created: RoutingRule): boolean {
    if (op.session !== this.session || !created?.id) return false;
    if (this.current.some(rule => rule.id === created.id)) return false;
    if (this.deletedIds.has(created.id) || op.deletedIds.has(created.id)) return false;
    if (op.latestEventAt && created.created_at && compareTimestamp(op.latestEventAt, created.created_at) > 0) {
      return false;
    }
    this.hasLive = true;
    this.commit(insertRuleOrdered(this.current, created), false);
    return true;
  }

  async update(
    id: string,
    patch: RoutingRulePatch,
    run: () => Promise<RoutingRule>
  ): Promise<{ rule: RoutingRule; applied: boolean }> {
    const op: PendingUpdate = {
      id,
      session: this.session,
      patch,
      seenPatchMatch: false,
      superseded: false
    };
    this.pendingUpdates.add(op);
    try {
      const updated = await run();
      const applied = this.finishUpdate(op, updated);
      return { rule: updated, applied };
    } finally {
      this.pendingUpdates.delete(op);
    }
  }

  private finishUpdate(op: PendingUpdate, updated: RoutingRule): boolean {
    if (op.session !== this.session || !updated?.id || updated.id !== op.id) return false;
    if (op.superseded || op.seenPatchMatch) return false;
    if (this.deletedIds.has(op.id)) return false;
    const index = this.current.findIndex(rule => rule.id === op.id);
    if (index < 0) return false;
    this.hasLive = true;
    if (sameRule(this.current[index], updated)) return false;
    this.commit(this.current.map(rule => (rule.id === op.id ? updated : rule)), false);
    return true;
  }

  async remove(id: string, run: () => Promise<void>): Promise<boolean> {
    const startSession = this.session;
    this.pendingDeletes++;
    try {
      await run();
      if (startSession !== this.session) return false;
      this.hasLive = true;
      recordBounded(this.deletedIds, id);
      if (!this.current.some(rule => rule.id === id)) return false;
      this.commit(this.current.filter(rule => rule.id !== id), false);
      return true;
    } finally {
      if (startSession === this.session && this.pendingDeletes > 0) this.pendingDeletes--;
    }
  }
}

export function createRulesSync(publish: (rules: RoutingRule[]) => void): RulesSync {
  return new RulesSync(publish);
}
